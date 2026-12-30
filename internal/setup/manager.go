// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package setup orchestrates plugin-defined account registration. It owns no
// service-specific schema or authentication logic; those belong to the plugin.
package setup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"sort"
	"time"

	"github.com/dfmpd/dfmpd-sdk/protocol"
	sdk "github.com/dfmpd/dfmpd-sdk/setup"
	"github.com/dfmpd/dfmpd/internal/config"
	"github.com/dfmpd/dfmpd/internal/connector"
	"github.com/dfmpd/dfmpd/internal/credentials"
	"github.com/dfmpd/dfmpd/internal/filelock"
)

type Implementation struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type Status struct {
	Revision          string           `json:"revision"`
	Implementations   []Implementation `json:"implementations"`
	Instances         []string         `json:"instances"`
	MetadataProviders []string         `json:"metadata_providers"`
	DefaultSource     string           `json:"default_source"`
	PluginsFile       string           `json:"plugins_file"`
	DaemonFile        string           `json:"daemon_file"`
}
type Description struct {
	Revision string         `json:"revision"`
	Schema   sdk.Descriptor `json:"schema"`
}
type Add struct {
	Revision          string            `json:"revision"`
	ImplementationID  string            `json:"implementation_id"`
	InstanceID        string            `json:"instance_id"`
	FormID            string            `json:"form_id"`
	Settings          map[string]string `json:"settings"`
	Secrets           map[string]string `json:"secrets"`
	Default           bool              `json:"default"`
	MetadataProviders []string          `json:"metadata_providers,omitempty"` // explicitly add supplementary providers
}
type Result struct {
	Saved          bool   `json:"saved"`
	Applied        bool   `json:"applied"`
	InstanceID     string `json:"instance_id"`
	Revision       string `json:"revision,omitempty"`
	Recovery       string `json:"recovery,omitempty"`
	CleanupPending bool   `json:"cleanup_pending,omitempty"`
	Snapshot       string `json:"snapshot,omitempty"`
}
type Manager struct {
	path   string
	store  credentials.Store
	reload func(context.Context) (any, error)
	gate   chan struct{}
	// Internal seams for deterministic tests; production always uses connector supervision.
	describe func(context.Context, connector.Options) (sdk.Descriptor, error)
	test     func(context.Context, connector.Options) error
}

func New(path string, store credentials.Store, reload func(context.Context) (any, error)) *Manager {
	m := &Manager{path: path, store: store, reload: reload, gate: make(chan struct{}, 1), describe: connector.DescribeSetup}
	m.test = func(ctx context.Context, o connector.Options) error {
		s, e := connector.Open(ctx, o)
		if e != nil {
			return e
		}
		return s.Close()
	}
	return m
}
func fault(code protocol.Code, message string) error {
	return &protocol.Error{Code: code, Message: message}
}
func (m *Manager) acquire(ctx context.Context) (func(), error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	select {
	case m.gate <- struct{}{}:
		return func() { <-m.gate }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (m *Manager) read(ctx context.Context) (config.Boot, config.Response, string, error) {
	b, r, e := config.LoadModel(ctx, m.path)
	if e != nil {
		if ctx.Err() != nil {
			return b, r, "", ctx.Err()
		}
		return b, r, "", fault(protocol.Unavailable, "cannot read trusted configuration")
	}
	rev, e := config.Revision(m.path, b, r)
	if e != nil {
		return b, r, "", fault(protocol.Unavailable, "cannot read configuration revision")
	}
	// Parse again across a content-revision barrier. A concurrent editor must
	// never cause us to save stale parsed values under a newer file revision.
	nextB, nextR, e := config.LoadModel(ctx, m.path)
	if e != nil {
		if ctx.Err() != nil {
			return b, r, "", ctx.Err()
		}
		return b, r, "", fault(protocol.Unavailable, "configuration changed while reading")
	}
	nextRev, e := config.Revision(m.path, nextB, nextR)
	before, _ := json.Marshal(struct {
		Boot  config.Boot
		Model config.Response
	}{b, r})
	after, _ := json.Marshal(struct {
		Boot  config.Boot
		Model config.Response
	}{nextB, nextR})
	if e != nil || rev != nextRev || string(before) != string(after) {
		return b, r, "", fault(protocol.Busy, "configuration changed while reading")
	}

	return b, r, rev, nil
}
func (m *Manager) Status(ctx context.Context) (Status, error) {
	release, e := m.acquire(ctx)
	if e != nil {
		return Status{}, e
	}
	defer release()
	b, r, rev, e := m.read(ctx)
	if e != nil {
		return Status{}, e
	}
	out := Status{Revision: rev, Implementations: []Implementation{}, Instances: []string{}, MetadataProviders: []string{}, DefaultSource: r.Daemon.SourceInstance, PluginsFile: b.Files.Plugins, DaemonFile: b.Files.Daemon}
	for id, impl := range r.Registry.Implementations {
		if impl.Kind == "connector" {
			out.Implementations = append(out.Implementations, Implementation{id, impl.ExpectedName})
		}
	}
	sort.Slice(out.Implementations, func(i, j int) bool { return out.Implementations[i].ID < out.Implementations[j].ID })
	for id, in := range r.Registry.Instances {
		out.Instances = append(out.Instances, id)
		impl := r.Registry.Implementations[in.Implementation]
		if impl.Categories["metadata"] == 1 && impl.Categories["source"] == 0 {
			out.MetadataProviders = append(out.MetadataProviders, id)
		}
	}
	sort.Strings(out.Instances)
	sort.Strings(out.MetadataProviders)
	return out, nil
}
func options(b config.Boot, r config.Response, id, instance string) (connector.Options, error) {
	impl, ok := r.Registry.Implementations[id]
	if !ok || impl.Kind != "connector" {
		return connector.Options{}, fault(protocol.InvalidInput, "unknown connector implementation")
	}
	executable := impl.Executable
	if !filepath.IsAbs(executable) {
		executable = filepath.Join(filepath.Dir(b.Files.Plugins), executable)
	}
	return connector.Options{Executable: executable, ExpectedName: impl.ExpectedName, InstanceID: instance, Required: impl.Categories}, nil
}
func (m *Manager) Describe(ctx context.Context, id string) (Description, error) {
	release, e := m.acquire(ctx)
	if e != nil {
		return Description{}, e
	}
	defer release()
	b, r, rev, e := m.read(ctx)
	if e != nil {
		return Description{}, e
	}
	o, e := options(b, r, id, "setup-probe")
	if e != nil {
		return Description{}, e
	}
	d, e := m.describe(ctx, o)
	if e != nil {
		return Description{}, fault(protocol.Unsupported, "plugin does not provide a compatible setup form")
	}
	return Description{rev, d}, nil
}

// Reload serializes ordinary daemon.reload against configuration publication.
func (m *Manager) Reload(ctx context.Context) (any, error) {
	release, e := m.acquire(ctx)
	if e != nil {
		return nil, e
	}
	defer release()
	if m.reload == nil {
		return nil, fault(protocol.Unsupported, "configuration activation unavailable")
	}
	return m.reload(ctx)
}
func (m *Manager) Apply(ctx context.Context, req Add) (result Result, err error) {
	result.InstanceID = req.InstanceID
	release, e := m.acquire(ctx)
	if e != nil {
		return result, e
	}
	defer release()
	if !sdk.ValidID(req.InstanceID) || req.InstanceID == "local" || len(req.MetadataProviders) > 8 {
		return result, fault(protocol.InvalidInput, "invalid setup instance or provider selection")
	}
	lock, e := filelock.Acquire(m.path + ".setup.lock")
	if e != nil {
		return result, fault(protocol.Busy, "another setup writer holds the configuration lock")
	}
	defer lock.Close()
	b, r, rev, e := m.read(ctx)
	if e != nil {
		return result, e
	}
	if req.Revision == "" || req.Revision != rev {
		return result, fault(protocol.Busy, "configuration changed; inspect setup status")
	}
	if _, ok := r.Registry.Instances[req.InstanceID]; ok {
		return result, fault(protocol.InvalidInput, "instance ID already exists")
	}
	o, e := options(b, r, req.ImplementationID, req.InstanceID)
	if e != nil {
		return result, e
	}
	d, e := m.describe(ctx, o)
	if e != nil {
		return result, fault(protocol.Unsupported, "plugin setup unsupported")
	}
	values, e := d.Values(req.FormID, req.Settings, req.Secrets)
	if e != nil {
		return result, fault(protocol.InvalidInput, "invalid setup fields (required, unknown or secret input)")
	}
	o.Settings, _ = json.Marshal(values)
	if e = m.test(ctx, o); e != nil {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		var peer *protocol.Error
		if errors.As(e, &peer) && peer.Validate() == nil {
			return result, fault(peer.Code, "connection validation failed; nothing saved")
		}
		return result, fault(protocol.Unavailable, "connection validation failed; nothing saved")
	}
	// Never mutate the old canonical model used for revision checking.
	encoded, _ := json.Marshal(r)
	var next config.Response
	_ = json.Unmarshal(encoded, &next)
	refs := map[string]string{}
	newRefs := []credentials.Reference{}
	for field, value := range req.Secrets {
		if value == "" {
			continue
		}
		random := make([]byte, 16)
		if _, e := rand.Read(random); e != nil {
			return result, errors.New("cannot allocate credential reference")
		}
		id := "setup-" + hex.EncodeToString(random)
		refs[field] = id
		newRefs = append(newRefs, credentials.Reference{InstanceID: req.InstanceID, ID: id})
	}
	settings, _ := json.Marshal(req.Settings)
	if req.Settings == nil {
		settings = json.RawMessage(`{}`)
	}
	next.Registry.Instances[req.InstanceID] = config.Instance{Implementation: req.ImplementationID, Settings: settings, Credentials: refs, Args: []string{}}
	next.Daemon.Connectors = append(next.Daemon.Connectors, req.InstanceID)
	if req.Default || next.Daemon.SourceInstance == "" {
		if o.Required["source"] != 1 {
			return result, fault(protocol.InvalidInput, "default requires Source capability")
		}
		next.Daemon.SourceInstance = req.InstanceID
	}
	for _, id := range req.MetadataProviders {
		in, ok := next.Registry.Instances[id]
		impl := next.Registry.Implementations[in.Implementation]
		if !ok || impl.Kind != "connector" || impl.Categories["metadata"] != 1 {
			return result, fault(protocol.InvalidInput, "invalid metadata provider")
		}
		if !contains(next.Daemon.Connectors, id) {
			next.Daemon.Connectors = append(next.Daemon.Connectors, id)
		}
		if !contains(next.Daemon.MetadataProviders, id) {
			next.Daemon.MetadataProviders = append(next.Daemon.MetadataProviders, id)
		}
	}
	if _, e = next.Select(filepath.Dir(b.Files.Plugins), config.Overrides{}); e != nil {
		return result, fault(protocol.InvalidInput, "proposed configuration is invalid")
	}
	snapshot, e := config.Prepare(ctx, m.path, b, r, next, rev)
	if e != nil {
		return result, fault(protocol.Unavailable, "configuration preparation failed; selected ConfigLang must support saving")
	}
	result.Snapshot = snapshot.Directory
	written := []credentials.Reference{}
	defer func() {
		if result.Saved {
			return
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, ref := range written {
			if e := m.store.Delete(cleanup, ref); e != nil {
				var missing *credentials.Error
				if !errors.As(e, &missing) || missing.Code != credentials.Missing {
					result.CleanupPending = true
				}
			}
		}
		if result.CleanupPending {
			result.Recovery = "credential cleanup required; inspect private snapshot manifest"
			return
		}
		if e := snapshot.Discard(); e != nil {
			result.CleanupPending = true
			result.Recovery = "snapshot cleanup required"
		}
	}()
	if e = snapshot.Manifest(newRefs); e != nil {
		return result, fault(protocol.Unavailable, "cannot save recovery manifest")
	}
	for _, ref := range newRefs {
		if m.store == nil {
			return result, &credentials.Error{Code: credentials.Unavailable}
		}
		var value string
		for field, id := range refs {
			if id == ref.ID {
				value = req.Secrets[field]
			}
		}
		// Include attempted writes: an interrupted OS store operation may have executed.
		written = append(written, ref)
		if e = m.store.Write(ctx, ref, value); e != nil {
			return result, e
		}
	}
	result.Saved, e = snapshot.Publish(ctx)
	if !result.Saved {
		return result, fault(protocol.Unavailable, "configuration changed or publication failed; nothing activated")
	}
	if e != nil {
		result.Recovery = "configuration published but durability uncertain; inspect setup status before reload"
		return result, nil
	}
	_, _, result.Revision, _ = m.read(ctx)
	if ctx.Err() != nil {
		result.Recovery = "saved; run dfmpc reload and inspect instances"
		return result, nil
	}
	if m.reload == nil {
		result.Recovery = "saved; activation unavailable"
		return result, nil
	}
	if _, e = m.reload(ctx); e != nil {
		result.Recovery = "saved; old runtime retained; run dfmpc reload after resolving connector errors"
		return result, nil
	}
	result.Applied = true
	return result, nil
}
func contains(v []string, id string) bool {
	for _, s := range v {
		if s == id {
			return true
		}
	}
	return false
}
