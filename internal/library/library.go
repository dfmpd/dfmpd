// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package library routes information/discovery operations outside Core's
// playback worker. It knows capabilities and instances, never provider APIs.
package library

import (
	"context"
	"errors"
	"sort"
	"sync"

	"github.com/dfmpd/dfmpd-sdk/artwork"
	"github.com/dfmpd/dfmpd-sdk/lyrics"
	ref "github.com/dfmpd/dfmpd-sdk/media"
	"github.com/dfmpd/dfmpd-sdk/protocol"
	"github.com/dfmpd/dfmpd-sdk/source"
	"github.com/dfmpd/dfmpd/internal/connector"
	"github.com/dfmpd/dfmpd/internal/credentials"
	"github.com/dfmpd/dfmpd/internal/delivery"
	"github.com/dfmpd/dfmpd/internal/media"
	resolver "github.com/dfmpd/dfmpd/internal/source"
)

type Library struct {
	informationGate   chan struct{}
	metadataProviders []string
	informationCache  map[informationKey]cachedInformation
	informationOrder  []informationKey
	sessions          map[string]*slot
	mu                sync.Mutex
	all               map[*slot]bool
	closed            bool
	selected          string
	revision          uint64
	reloadGate        chan struct{}
	lifetime          context.Context
	cancel            context.CancelFunc
	loader            Loader
	relay             *delivery.Relay
	once              sync.Once
	closeErr          error
	allowUnavailable  bool
	credentials       credentials.Store
}

func Open(ctx context.Context, options []connector.Options) (*Library, error) {
	return OpenWithAvailability(ctx, options, false)
}

// OpenWithAvailability optionally retains failed configured instances as
// unavailable, so a network/account failure need not take down the daemon.
// Initial attempts are parallel and bounded; retries remain explicit reloads.
func OpenWithAvailability(ctx context.Context, options []connector.Options, allowUnavailable bool, stores ...credentials.Store) (*Library, error) {
	lifetime, cancel := context.WithCancel(context.Background())
	l := &Library{informationGate: make(chan struct{}, 1), informationCache: map[informationKey]cachedInformation{}, sessions: map[string]*slot{}, all: map[*slot]bool{}, reloadGate: make(chan struct{}, 1), lifetime: lifetime, cancel: cancel, revision: 1}
	l.allowUnavailable = allowUnavailable
	if len(stores) > 0 {
		l.credentials = stores[0]
	}
	if len(options) > 16 {
		cancel()
		return nil, errors.New("connector instance limit exceeded")
	}
	seen := map[string]bool{}
	for _, o := range options {
		if o.InstanceID == "" || seen[o.InstanceID] {
			_ = l.Close()
			return nil, errors.New("duplicate connector instance")
		}
		seen[o.InstanceID] = true
	}
	type opened struct {
		options connector.Options
		session *connector.Session
		err     error
	}
	ready := make(chan opened, len(options))
	for _, o := range options {
		go func() { s, e := l.openSession(ctx, o); ready <- opened{o, s, e} }()
	}
	failed := false
	for range options {
		r := <-ready
		if r.err != nil {
			failed = true
		}
		entry := &slot{session: r.session, options: copyOptions(r.options), done: make(chan struct{})}
		if r.err != nil {
			entry.errorKind = "unavailable"
			var e *protocol.Error
			if errors.As(r.err, &e) {
				entry.errorKind = string(e.Code)
			}
			var credential *credentials.Error
			if errors.As(r.err, &credential) {
				entry.errorKind = string(credential.Code)
			}
		}
		o := r.options
		l.sessions[o.InstanceID] = entry
		l.all[entry] = true
	}
	if ctx.Err() != nil {
		_ = l.Close()
		return nil, ctx.Err()
	}
	if failed && !allowUnavailable {
		_ = l.Close()
		return nil, errors.New("connector initialization failed")
	}
	{
		r, e := delivery.New()
		if e != nil {
			_ = l.Close()
			return nil, e
		}
		l.relay = r
	}
	l.chooseDefaultLocked("")
	return l, nil
}

type Instance struct {
	Error                string                         `json:"error,omitempty"`
	ConfiguredCategories map[string]int                 `json:"configured_categories,omitempty"`
	Selected             bool                           `json:"selected"`
	Revision             uint64                         `json:"revision"`
	ID                   string                         `json:"id"`
	Name                 string                         `json:"name"`
	Healthy              bool                           `json:"healthy"`
	Categories           map[string]protocol.Capability `json:"categories"`
}

func (l *Library) Instances() []Instance {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []Instance{}
	for id, s := range l.sessions {
		c := protocol.Capabilities{Name: s.options.ExpectedName, Categories: map[string]protocol.Capability{}}
		healthy := false
		if s.session != nil {
			c = s.session.Capabilities()
			healthy = s.session.Healthy()
		}
		kind := s.errorKind
		if !healthy && kind == "" {
			kind = "unavailable"
		}
		required := map[string]int{}
		for name, version := range s.options.Required {
			required[name] = version
		}
		out = append(out, Instance{ID: id, Name: c.Name, Selected: id == l.selected, Revision: l.revision, Healthy: healthy, Categories: c.Categories, ConfiguredCategories: required, Error: kind})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
func (l *Library) acquire(ctx context.Context, id string) (*connector.Session, context.Context, func(), error) {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil, nil, nil, &protocol.Error{Code: protocol.Unavailable, Message: "library closed"}
	}
	entry := l.sessions[id]
	if entry == nil {
		l.mu.Unlock()
		return nil, nil, nil, &protocol.Error{Code: protocol.NotFound, Message: "connector instance not configured"}
	}
	if entry.session == nil {
		l.mu.Unlock()
		if entry.errorKind == string(credentials.Missing) || entry.errorKind == string(credentials.Locked) || entry.errorKind == string(credentials.Unavailable) || entry.errorKind == string(credentials.Denied) || entry.errorKind == string(credentials.Interaction) || entry.errorKind == string(credentials.Conflict) || entry.errorKind == string(credentials.Invalid) {
			return nil, nil, nil, &credentials.Error{Code: credentials.Code(entry.errorKind)}
		}
		return nil, nil, nil, &protocol.Error{Code: protocol.Unavailable, Message: "configured connector is unavailable; reload explicitly after recovery"}
	}
	entry.users.Add(1)
	l.mu.Unlock()
	call, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(l.lifetime, cancel)
	return entry.session, call, func() { stop(); cancel(); entry.users.Done() }, nil
}

func (l *Library) Search(ctx context.Context, q source.Query) (source.Page, error) {
	if q.InstanceID == "" {
		q.InstanceID = l.Default()
	}
	s, ctx, release, e := l.acquire(ctx, q.InstanceID)
	if e != nil {
		return source.Page{}, e
	}
	defer release()
	return s.Search(ctx, q)
}
func (l *Library) Metadata(ctx context.Context, r ref.Reference) (connector.MetadataObservation, error) {
	return l.information(ctx, r, false)
}
func (l *Library) Artwork(ctx context.Context, r ref.Reference) (artwork.Listing, error) {
	s, ctx, release, e := l.acquire(ctx, r.InstanceID)
	if e != nil {
		return artwork.Listing{}, e
	}
	defer release()
	return s.Artwork(ctx, r)
}
func (l *Library) ReadArtwork(ctx context.Context, instance string, q artwork.Read) (artwork.Chunk, error) {
	s, ctx, release, e := l.acquire(ctx, instance)
	if e != nil {
		return artwork.Chunk{}, e
	}
	defer release()
	return s.ReadArtwork(ctx, q)
}
func (l *Library) Lyrics(ctx context.Context, q lyrics.Query) (lyrics.Chunk, error) {
	s, ctx, release, e := l.acquire(ctx, q.Subject.InstanceID)
	if e != nil {
		return lyrics.Chunk{}, e
	}
	defer release()
	return s.Lyrics(ctx, q)
}

type adapter struct {
	library *Library
	id      string
}

func (a adapter) Resolve(ctx context.Context, id string) (media.Descriptor, error) {
	s, ctx, releaseLease, e := a.library.acquire(ctx, a.id)
	if e != nil {
		return media.Descriptor{}, e
	}
	defer releaseLease()
	r := ref.Reference{InstanceID: a.id, Kind: "track", ID: id}
	d, e := s.Resolve(ctx, r)
	if e != nil {
		return media.Descriptor{}, e
	}
	location := d.Location
	if d.Kind == "http" {
		location, e = a.library.relay.Publish(d)
		if e != nil {
			return media.Descriptor{}, e
		}
	}
	var release func()
	if d.Kind == "http" {
		release = func() { a.library.relay.Revoke(location) }
	}
	return media.Descriptor{Release: release, Kind: d.Kind, Location: location, Metadata: media.Metadata{Title: d.Metadata.Title, Artists: d.Metadata.Artists, Album: d.Metadata.Album, DurationSeconds: d.Metadata.DurationSeconds}}, nil
}
func (l *Library) Resolvers() map[string]resolver.Resolver {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.resolvers(l.sessions)
}
func (l *Library) resolvers(entries map[string]*slot) map[string]resolver.Resolver {
	out := map[string]resolver.Resolver{}
	for id, entry := range entries {
		if entry.hasSource() {
			out[id] = adapter{l, id}
		}
	}
	return out
}
func (l *Library) Close() error {
	l.once.Do(func() {
		l.cancel()
		l.mu.Lock()
		l.closed = true
		entries := make([]*slot, 0, len(l.all))
		for entry := range l.all {
			entries = append(entries, entry)
		}
		l.mu.Unlock()
		if l.relay != nil {
			l.closeErr = l.relay.Close()
		}
		for _, entry := range entries {
			l.retire(entry)
		}
		for _, entry := range entries {
			<-entry.done
			l.closeErr = errors.Join(l.closeErr, entry.closeErr)
		}
	})
	return l.closeErr
}

// Sources excludes information-only connectors while retaining unavailable
// configured Source accounts for recovery and stable queue references.
func (l *Library) Sources() []Instance {
	all := l.Instances()
	out := []Instance{}
	for _, entry := range all {
		if entry.Categories["source"].Version == 1 || entry.ConfiguredCategories["source"] == 1 {
			out = append(out, entry)
		}
	}
	return out
}
