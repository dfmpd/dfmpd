// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/dfmpd/dfmpd-sdk/setup"
	"github.com/dfmpd/dfmpd/internal/config"
	"github.com/dfmpd/dfmpd/internal/connector"
	"github.com/dfmpd/dfmpd/internal/credentials"
	"github.com/pelletier/go-toml/v2"
)

func TestSetupConfigLangHelper(t *testing.T) {
	if len(os.Args) < 2 || os.Args[len(os.Args)-1] != "--setup-parser" {
		return
	}
	data, e := io.ReadAll(os.Stdin)
	if e != nil {
		os.Exit(2)
	}
	var action struct {
		Operation string `json:"operation"`
	}
	json.Unmarshal(data, &action)
	var result any
	if action.Operation == "render" {
		var r config.RenderRequest
		if config.JSON(data, &r) != nil {
			os.Exit(3)
		}
		result, e = config.RenderTOML(r)
	} else {
		var req config.Request
		if config.JSON(data, &req) != nil {
			os.Exit(4)
		}
		response := config.Response{Version: 1}
		for _, p := range []struct {
			path string
			v    any
		}{{req.Plugins, &response.Registry}, {req.Daemon, &response.Daemon}} {
			data, err := config.Read(p.path)
			if err != nil || config.TOML(data, p.v) != nil {
				os.Exit(5)
			}
		}
		e = config.ParseInstanceFiles(&response, filepath.Dir(req.Plugins))
		result = response
	}
	if e != nil {
		os.Exit(6)
	}
	if json.NewEncoder(os.Stdout).Encode(result) != nil {
		os.Exit(7)
	}
	os.Exit(0)
}

type fakeStore struct {
	values                map[credentials.Reference]string
	failWrite, failDelete bool
	missingDelete         bool
}

func (s *fakeStore) Read(_ context.Context, r credentials.Reference) (string, error) {
	v, ok := s.values[r]
	if !ok {
		return "", &credentials.Error{Code: credentials.Missing}
	}
	return v, nil
}
func (s *fakeStore) Write(_ context.Context, r credentials.Reference, v string) error {
	if s.failWrite {
		return &credentials.Error{Code: credentials.Locked}
	}
	s.values[r] = v
	return nil
}
func (s *fakeStore) Delete(_ context.Context, r credentials.Reference) error {
	if s.missingDelete {
		return &credentials.Error{Code: credentials.Missing}
	}
	if s.failDelete {
		return &credentials.Error{Code: credentials.Locked}
	}
	delete(s.values, r)
	return nil
}
func (s *fakeStore) Status(context.Context, credentials.Reference) (credentials.Status, error) {
	return credentials.Status{}, nil
}
func schema() sdk.Descriptor {
	return sdk.Descriptor{Version: 1, Name: "fixture", Label: "Fixture", Forms: []sdk.Form{{ID: "password", Label: "Password", Fields: []sdk.Field{{Name: "server", Label: "Server", Type: "url", Required: true}, {Name: "username", Label: "Username", Type: "text", Required: true}, {Name: "password", Label: "Password", Type: "secret", Required: true}}}}}
}
func fixtureManager(t *testing.T) (*Manager, *fakeStore, Add) {
	t.Helper()
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	boot := config.Boot{Version: 1, ConfigLang: config.Command{Executable: exe, Args: []string{"-test.run=^TestSetupConfigLangHelper$", "--", "--setup-parser"}}}
	boot.Files.Plugins = "plugins.toml"
	boot.Files.Daemon = "dfmpd.toml"
	data, e := config.EncodeBootstrap(boot)
	if e != nil {
		t.Fatal(e)
	}
	files := map[string][]byte{"boot.toml": data, "plugins.toml": []byte(`[implementations.output]
kind="playback"
executable="./playback"
expected_name="playback"
[implementations.library]
kind="connector"
executable="./connector"
expected_name="fixture"
[implementations.library.categories]
source=1
metadata=1
[implementations.inspect]
kind="connector"
executable="./inspect"
expected_name="inspect"
[implementations.inspect.categories]
metadata=1
[instances.speaker]
implementation="output"
args=["--output","default"]
[instances.file-info]
implementation="inspect"
`), "dfmpd.toml": []byte("[playback]\ninstance='speaker'\n[queue]\npersist=true\nstate_file='queue.json'\n")}
	for name, data := range files {
		if e := os.WriteFile(filepath.Join(dir, name), data, 0600); e != nil {
			t.Fatal(e)
		}
	}
	store := &fakeStore{values: map[credentials.Reference]string{}}
	m := New(filepath.Join(dir, "boot.toml"), store, func(context.Context) (any, error) { return struct{}{}, nil })
	m.describe = func(context.Context, connector.Options) (sdk.Descriptor, error) { return schema(), nil }
	m.test = func(_ context.Context, o connector.Options) error {
		var values map[string]string
		if json.Unmarshal(o.Settings, &values) != nil || values["password"] != "PRIVATE_TEST_VALUE" {
			return errors.New("bad private initialization")
		}
		return nil
	}
	status, e := m.Status(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	return m, store, Add{Revision: status.Revision, ImplementationID: "library", InstanceID: "home", FormID: "password", Settings: map[string]string{"server": "https://fixture.invalid", "username": "user"}, Secrets: map[string]string{"password": "PRIVATE_TEST_VALUE"}, Default: true}
}
func TestApplySavesReferencesAndActivates(t *testing.T) {
	m, store, req := fixtureManager(t)
	req.MetadataProviders = []string{"file-info"}
	var activated bool
	m.reload = func(ctx context.Context) (any, error) {
		s, e := config.Load(ctx, m.path, config.Overrides{})
		if e != nil {
			return nil, e
		}
		if s.DefaultSource != "home" || len(s.Connectors) != 2 || s.MetadataProviders[0] != "file-info" {
			t.Fatal("bad reloaded selection")
		}
		if s.QueueState != filepath.Join(filepath.Dir(m.path), "queue.json") {
			t.Fatal("queue path relocated")
		}
		activated = true
		return struct{}{}, nil
	}
	result, e := m.Apply(t.Context(), req)
	if e != nil || !result.Saved || !result.Applied || !activated {
		t.Fatal(result, e)
	}
	if len(store.values) != 1 {
		t.Fatal("secret missing")
	}
	for ref, value := range store.values {
		if ref.InstanceID != "home" || value != "PRIVATE_TEST_VALUE" {
			t.Fatal("wrong secret")
		}
	}
	entries, e := filepath.Glob(filepath.Join(result.Snapshot, "*"))
	if e != nil {
		t.Fatal(e)
	}
	for _, path := range entries {
		b, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		if strings.Contains(string(b), "PRIVATE_TEST_VALUE") {
			t.Fatal("secret written into configuration")
		}
		info, _ := os.Stat(path)
		if info.Mode().Perm() != 0600 {
			t.Fatal("insecure snapshot")
		}
	}
	status, e := m.Status(t.Context())
	if e != nil || status.Revision == req.Revision || status.DefaultSource != "home" || status.PluginsFile == filepath.Join(filepath.Dir(m.path), "plugins.toml") {
		t.Fatal("status not updated", e)
	}
	req.Revision = status.Revision
	if _, e = m.Apply(t.Context(), req); e == nil || len(store.values) != 1 {
		t.Fatal("duplicate ID overwritten")
	}
	// Original files are retained and parseable, with no new account.
	original, _ := os.ReadFile(filepath.Join(filepath.Dir(m.path), "plugins.toml"))
	var registry config.Registry
	if toml.Unmarshal(original, &registry) != nil || registry.Instances["home"].Implementation != "" {
		t.Fatal("original registry overwritten")
	}
}
func TestApplyFailuresDoNotPublish(t *testing.T) {
	for _, mode := range []string{"auth", "locked", "revision", "secret-in-public", "unknown-field", "existing-id", "bad-provider", "unsupported-writer", "unsafe-writer", "conflict-during-test"} {
		t.Run(mode, func(t *testing.T) {
			m, store, req := fixtureManager(t)
			before, _ := os.ReadFile(m.path)
			switch mode {
			case "auth":
				m.test = func(context.Context, connector.Options) error { return errors.New("PRIVATE_TEST_VALUE") }
			case "locked":
				store.failWrite = true
			case "revision":
				req.Revision = "stale"
			case "secret-in-public":
				req.Settings["password"] = "PRIVATE_TEST_VALUE"
			case "unknown-field":
				req.Settings["other"] = "PRIVATE_TEST_VALUE"
			case "existing-id":
				req.InstanceID = "speaker"
			case "bad-provider":
				req.MetadataProviders = []string{"missing"}
			case "unsupported-writer", "unsafe-writer": // reject render while retaining the normal read contract
				b, _, _, e := m.read(t.Context())
				if e != nil {
					t.Fatal(e)
				}
				modeArg := "--reject-render"
				if mode == "unsafe-writer" {
					modeArg = "--unsafe-render"
				}
				b.ConfigLang.Args = []string{"-test.run=^TestSetupRejectRenderHelper$", "--", modeArg}
				data, _ := config.EncodeBootstrap(b)
				os.WriteFile(m.path, data, 0600)
				before = data
				status, _ := m.Status(t.Context())
				req.Revision = status.Revision
			case "conflict-during-test":
				m.test = func(context.Context, connector.Options) error {
					path := filepath.Join(filepath.Dir(m.path), "dfmpd.toml")
					f, e := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
					if e != nil {
						return e
					}
					_, e = f.WriteString("\n# external edit\n")
					return errors.Join(e, f.Close())
				}
			}
			result, e := m.Apply(t.Context(), req)
			if e == nil || strings.Contains(e.Error(), "PRIVATE_TEST_VALUE") || result.Saved || result.Applied {
				t.Fatal("failure accepted or disclosed", result, e)
			}
			after, _ := os.ReadFile(m.path)
			if string(before) != string(after) || len(store.values) != 0 {
				t.Fatal("failed setup published state")
			}
		})
	}
}
func TestSetupRejectRenderHelper(t *testing.T) {
	if len(os.Args) < 2 || (os.Args[len(os.Args)-1] != "--reject-render" && os.Args[len(os.Args)-1] != "--unsafe-render") {
		return
	}
	data, _ := io.ReadAll(os.Stdin)
	var action struct {
		Operation string `json:"operation"`
	}
	json.Unmarshal(data, &action)
	if action.Operation != "" {
		if os.Args[len(os.Args)-1] == "--unsafe-render" {
			json.NewEncoder(os.Stdout).Encode(config.Rendered{Version: 1, Plugins: "plugins.toml", Daemon: "dfmpd.toml", Files: map[string][]byte{"plugins.toml": {}, "dfmpd.toml": {}, "../../outside": []byte("must-not-write")}})
			os.Exit(0)
		}
		os.Exit(1)
	}
	var req config.Request
	json.Unmarshal(data, &req)
	response := config.Response{Version: 1}
	for _, p := range []struct {
		path string
		v    any
	}{{req.Plugins, &response.Registry}, {req.Daemon, &response.Daemon}} {
		data, e := config.Read(p.path)
		if e != nil || config.TOML(data, p.v) != nil {
			os.Exit(2)
		}
	}
	config.ParseInstanceFiles(&response, filepath.Dir(req.Plugins))
	json.NewEncoder(os.Stdout).Encode(response)
	os.Exit(0)
}
func TestSavedButActivationFails(t *testing.T) {
	m, store, req := fixtureManager(t)
	m.reload = func(context.Context) (any, error) { return nil, errors.New("PRIVATE_TEST_VALUE") }
	result, e := m.Apply(t.Context(), req)
	if e != nil || !result.Saved || result.Applied || result.Recovery == "" || len(store.values) != 1 {
		t.Fatal(result, e)
	}
	data, _ := json.Marshal(result)
	if strings.Contains(string(data), "PRIVATE_TEST_VALUE") {
		t.Fatal("activation error leaked")
	}
}
func TestCleanupFailureIsReported(t *testing.T) {
	m, store, req := fixtureManager(t)
	store.failWrite = true
	store.failDelete = true
	result, e := m.Apply(t.Context(), req)
	if e == nil || !result.CleanupPending || result.Recovery == "" {
		t.Fatal("cleanup failure hidden", result, e)
	}
	if _, e := os.Stat(filepath.Join(result.Snapshot, "credential-refs.json")); e != nil {
		t.Fatal("missing recovery manifest", e)
	}
}

func TestReloadWaitsForSetupPublication(t *testing.T) {
	m, _, req := fixtureManager(t)
	started, release, reloaded := make(chan struct{}), make(chan struct{}), make(chan struct{})
	m.test = func(context.Context, connector.Options) error {
		close(started)
		<-release
		return errors.New("validation canceled")
	}
	m.reload = func(context.Context) (any, error) { close(reloaded); return struct{}{}, nil }
	applied := make(chan error, 1)
	go func() { _, e := m.Apply(t.Context(), req); applied <- e }()
	<-started
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := m.Reload(canceled); !errors.Is(e, context.Canceled) {
		t.Fatal("reload did not honor cancellation", e)
	}
	select {
	case <-reloaded:
		t.Fatal("reload entered during setup")
	default:
	}
	close(release)
	if e := <-applied; e == nil {
		t.Fatal("expected test failure")
	}
	if _, e := m.Reload(t.Context()); e != nil {
		t.Fatal(e)
	}
	<-reloaded
}

func TestMissingAttemptedSecretIsAlreadyClean(t *testing.T) {
	m, store, req := fixtureManager(t)
	store.failWrite = true
	store.missingDelete = true
	result, e := m.Apply(t.Context(), req)
	if e == nil || result.CleanupPending || result.Saved {
		t.Fatal("missing rollback item was not clean", result, e)
	}
	if _, e := os.Stat(result.Snapshot); !os.IsNotExist(e) {
		t.Fatal("unpublished snapshot retained", e)
	}
}
func TestSetupCanceledBeforeAdmission(t *testing.T) {
	m := New("/must-not-create-setup-lock", nil, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := m.Apply(ctx, Add{}); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}
