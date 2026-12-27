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
	"github.com/dfmpd/dfmpd/internal/delivery"
	"github.com/dfmpd/dfmpd/internal/media"
	resolver "github.com/dfmpd/dfmpd/internal/source"
)

type Library struct {
	sessions   map[string]*slot
	mu         sync.Mutex
	all        map[*slot]bool
	closed     bool
	selected   string
	revision   uint64
	reloadGate chan struct{}
	lifetime   context.Context
	cancel     context.CancelFunc
	loader     Loader
	relay      *delivery.Relay
	once       sync.Once
	closeErr   error
}

func Open(ctx context.Context, options []connector.Options) (*Library, error) {
	lifetime, cancel := context.WithCancel(context.Background())
	l := &Library{sessions: map[string]*slot{}, all: map[*slot]bool{}, reloadGate: make(chan struct{}, 1), lifetime: lifetime, cancel: cancel, revision: 1}
	if len(options) > 16 {
		cancel()
		return nil, errors.New("connector instance limit exceeded")
	}
	for _, o := range options {
		if l.sessions[o.InstanceID] != nil {
			_ = l.Close()
			return nil, errors.New("duplicate connector instance")
		}
		s, e := connector.Open(ctx, o)
		if e != nil {
			_ = l.Close()
			return nil, errors.New("connector initialization failed")
		}
		entry := &slot{session: s, options: copyOptions(o), done: make(chan struct{})}
		l.sessions[o.InstanceID] = entry
		l.all[entry] = true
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
	Selected   bool                           `json:"selected"`
	Revision   uint64                         `json:"revision"`
	ID         string                         `json:"id"`
	Name       string                         `json:"name"`
	Healthy    bool                           `json:"healthy"`
	Categories map[string]protocol.Capability `json:"categories"`
}

func (l *Library) Instances() []Instance {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []Instance{}
	for id, s := range l.sessions {
		c := s.session.Capabilities()
		out = append(out, Instance{ID: id, Name: c.Name, Selected: id == l.selected, Revision: l.revision, Healthy: s.session.Healthy(), Categories: c.Categories})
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
	s, ctx, release, e := l.acquire(ctx, r.InstanceID)
	if e != nil {
		return connector.MetadataObservation{}, e
	}
	defer release()
	return s.Metadata(ctx, r)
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
		if entry.session.Capabilities().Categories["source"].Version == source.Version {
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
