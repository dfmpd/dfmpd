// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package library

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"sync"

	"github.com/dfmpd/dfmpd-sdk/protocol"
	"github.com/dfmpd/dfmpd/internal/connector"
	"github.com/dfmpd/dfmpd/internal/credentials"
	resolver "github.com/dfmpd/dfmpd/internal/source"
)

type slot struct {
	errorKind string
	session   *connector.Session
	options   connector.Options
	users     sync.WaitGroup
	once      sync.Once
	done      chan struct{}
	closeErr  error
}

func (s *slot) hasSource() bool {
	if s.session != nil {
		return s.session.Capabilities().Categories["source"].Version == 1
	}
	return s.options.Required["source"] == 1
}

// Loader rereads only the daemon's trusted startup configuration. Public IPC
// cannot supply executable paths or credentials to this callback.
type Loader func(context.Context) ([]connector.Options, string, []string, error)

// Apply installs a registry inside Core's command worker, after checking that
// replaced/removed identities are not referenced by its queue/current item.
// install must be called at most once and performs no I/O or process cleanup.
type Apply func(context.Context, map[string]resolver.Resolver, []string, func() error) error
type ReloadResult struct {
	Revision uint64   `json:"revision"`
	Added    []string `json:"added"`
	Replaced []string `json:"replaced"`
	Removed  []string `json:"removed"`
	Selected string   `json:"selected"`
}

func copyOptions(o connector.Options) connector.Options {
	refs := map[string]string{}
	for k, v := range o.SecretRefs {
		refs[k] = v
	}
	o.SecretRefs = refs
	o.Args = append([]string{}, o.Args...)
	if len(o.Settings) == 0 {
		o.Settings = json.RawMessage(`{}`)
	}
	var settings any
	decoder := json.NewDecoder(bytes.NewReader(o.Settings))
	decoder.UseNumber()
	if decoder.Decode(&settings) == nil {
		if b, e := json.Marshal(settings); e == nil {
			o.Settings = b
		}
	}
	o.Settings = append(json.RawMessage(nil), o.Settings...)
	required := map[string]int{}
	for k, v := range o.Required {
		required[k] = v
	}
	o.Required = required
	return o
}
func (l *Library) SetLoader(loader Loader) { l.mu.Lock(); defer l.mu.Unlock(); l.loader = loader }
func (l *Library) Default() string         { l.mu.Lock(); defer l.mu.Unlock(); return l.selected }
func (l *Library) chooseDefaultLocked(preferred string) {
	if preferred != "" {
		l.selected = preferred
		return
	}
	if entry := l.sessions[l.selected]; entry != nil && entry.hasSource() {
		return
	}
	ids := []string{}
	for id, entry := range l.sessions {
		if entry.hasSource() {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	l.selected = ""
	if len(ids) > 0 {
		l.selected = ids[0]
	}
}
func (l *Library) Select(id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return errors.New("library closed")
	}
	entry := l.sessions[id]
	if entry == nil || !entry.hasSource() {
		return &protocol.Error{Code: protocol.NotFound, Message: "source instance not configured"}
	}
	if !l.allowUnavailable && (entry.session == nil || !entry.session.Healthy()) {
		return &protocol.Error{Code: protocol.Unavailable, Message: "source instance unavailable"}
	}
	if l.selected != id {
		l.selected = id
		l.revision++
	}
	return nil
}
func (l *Library) retire(entry *slot) {
	entry.once.Do(func() {
		go func() {
			entry.users.Wait()
			if entry.session != nil {
				entry.closeErr = entry.session.Close()
			}
			close(entry.done)
			l.mu.Lock()
			delete(l.all, entry)
			l.mu.Unlock()
		}()
	})
}
func (l *Library) ReloadConfigured(ctx context.Context, apply Apply) (ReloadResult, error) {
	l.mu.Lock()
	loader := l.loader
	l.mu.Unlock()
	if loader == nil {
		return ReloadResult{}, &protocol.Error{Code: protocol.Unsupported, Message: "configuration reload unavailable"}
	}
	options, selected, providers, e := loader(ctx)
	if e != nil {
		return ReloadResult{}, e
	}
	return l.reload(ctx, options, selected, providers, true, apply)
}
func (l *Library) Reload(ctx context.Context, options []connector.Options, selected string, apply Apply) (ReloadResult, error) {
	return l.reload(ctx, options, selected, nil, false, apply)
}
func (l *Library) reload(ctx context.Context, options []connector.Options, selected string, providers []string, updateProviders bool, apply Apply) (result ReloadResult, err error) {
	select {
	case l.reloadGate <- struct{}{}:
		defer func() { <-l.reloadGate }()
	case <-ctx.Done():
		return result, ctx.Err()
	case <-l.lifetime.Done():
		return result, errors.New("library closed")
	}
	if len(options) > 16 {
		return result, errors.New("connector instance limit exceeded")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(l.lifetime, cancel)
	defer stop()
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return result, errors.New("library closed")
	}
	previous := make(map[string]*slot, len(l.sessions))
	for id, entry := range l.sessions {
		previous[id] = entry
	}
	l.mu.Unlock()
	result.Added = []string{}
	result.Replaced = []string{}
	result.Removed = []string{}
	desired := map[string]*slot{}
	newOptions := []connector.Options{}
	seen := map[string]bool{}
	for _, input := range options {
		o := copyOptions(input)
		if o.InstanceID == "" || o.InstanceID == "local" || seen[o.InstanceID] {
			return result, errors.New("duplicate or reserved connector instance")
		}
		seen[o.InstanceID] = true
		old := previous[o.InstanceID]
		if old != nil && old.session != nil && reflect.DeepEqual(old.options, o) && old.session.Healthy() && len(o.SecretRefs) == 0 {
			desired[o.InstanceID] = old
			continue
		}
		newOptions = append(newOptions, o)
		if old == nil {
			result.Added = append(result.Added, o.InstanceID)
		} else {
			result.Replaced = append(result.Replaced, o.InstanceID)
		}
	}
	for id := range previous {
		if !seen[id] {
			result.Removed = append(result.Removed, id)
		}
	}
	type opened struct {
		entry *slot
		err   error
	}
	ready := make(chan opened, len(newOptions))
	for _, o := range newOptions {
		go func() {
			s, e := l.openSession(ctx, o)
			if e != nil {
				ready <- opened{err: e}
				return
			}
			ready <- opened{entry: &slot{session: s, options: o, done: make(chan struct{})}}
		}()
	}
	staged := []*slot{}
	for range newOptions {
		r := <-ready
		if r.err != nil {
			// Preserve safe credential kinds without exposing backend diagnostics.
			// A sibling canceled after the first failure must not replace it.
			if err == nil {
				var credential *credentials.Error
				if errors.As(r.err, &credential) {
					err = credential
				} else if ctx.Err() != nil {
					err = ctx.Err()
				} else {
					err = errors.New("replacement connector initialization failed")
				}
			}
			cancel()
		} else {
			staged = append(staged, r.entry)
			desired[r.entry.options.InstanceID] = r.entry
		}
	}
	installed := false
	defer func() {
		if !installed {
			var wg sync.WaitGroup
			for _, entry := range staged {
				wg.Add(1)
				go func() { defer wg.Done(); _ = entry.session.Close() }()
			}
			wg.Wait()
		}
	}()
	if err != nil {
		return result, err
	}
	if e := ctx.Err(); e != nil {
		return result, e
	}
	if selected != "" {
		entry := desired[selected]
		if entry == nil || entry.session.Capabilities().Categories["source"].Version != 1 {
			return result, errors.New("default source is not an active Source instance")
		}
	}
	if updateProviders {
		seen := map[string]bool{}
		if len(providers) > 8 {
			return result, errors.New("metadata provider limit exceeded")
		}
		for _, id := range providers {
			entry := desired[id]
			if seen[id] || entry == nil || entry.options.Required["metadata"] != 1 {
				return result, errors.New("invalid metadata provider selection")
			}
			seen[id] = true
		}
	}
	changed := append([]string{}, result.Removed...)
	for _, id := range result.Replaced {
		// Reopening a dead session with identical trusted configuration keeps
		// its identity namespace. Changed settings remain reference-protected.
		if !reflect.DeepEqual(previous[id].options, desired[id].options) {
			changed = append(changed, id)
		}
	}
	install := func() error {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.closed {
			return errors.New("library closed")
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		l.sessions = desired
		if updateProviders {
			l.metadataProviders = append([]string(nil), providers...)
		}
		for _, entry := range staged {
			l.all[entry] = true
		}
		l.chooseDefaultLocked(selected)
		l.revision++
		result.Revision = l.revision
		result.Selected = l.selected
		installed = true
		return nil
	}
	if apply == nil {
		return result, errors.New("registry transaction required")
	}
	// Apply must acknowledge its small in-memory transaction even if ctx expires
	// after admission; otherwise the caller could destroy an installed session.
	if e := apply(ctx, l.resolvers(desired), changed, install); e != nil {
		return result, e
	}
	if !installed {
		return result, errors.New("registry transaction did not install")
	}
	for _, entry := range previous {
		if desired[entry.options.InstanceID] != entry {
			l.retire(entry)
		}
	}
	sort.Strings(result.Added)
	sort.Strings(result.Replaced)
	sort.Strings(result.Removed)
	return result, nil
}
