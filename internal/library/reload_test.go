package library

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/dfmpd/dfmpd-sdk/protocol"
	"github.com/dfmpd/dfmpd/internal/connector"
	resolver "github.com/dfmpd/dfmpd/internal/source"
)

func TestReloadHelper(t *testing.T) {
	if len(os.Args) < 2 || os.Args[len(os.Args)-1] != "--reload-helper" {
		return
	}
	e := protocol.Serve(context.Background(), os.Stdin, os.Stdout, "reload-fixture", func(ctx context.Context, settings json.RawMessage) (*protocol.Backend, error) {
		var p struct {
			Fail          bool   `json:"fail"`
			RequireSecret bool   `json:"require_secret"`
			Password      string `json:"password"`
		}
		if json.Unmarshal(settings, &p) != nil || p.Fail || p.RequireSecret && p.Password != "fixture-secret" {
			return nil, errors.New("initialization refused")
		}
		return &protocol.Backend{Categories: map[string]protocol.Capability{"source": {Version: 1, Operations: []string{"search"}}}, Handlers: map[string]protocol.Handler{"source.search": func(context.Context, json.RawMessage) (any, error) { return struct{}{}, nil }}}, nil
	})
	if e != nil {
		os.Exit(1)
	}
	os.Exit(0)
}
func fixture(t *testing.T, id string, settings string) connector.Options {
	t.Helper()
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	return connector.Options{Executable: exe, Args: []string{"-test.run=^TestReloadHelper$", "--", "--reload-helper"}, ExpectedName: "reload-fixture", InstanceID: id, Settings: json.RawMessage(settings), Required: map[string]int{"source": 1}}
}
func TestReloadAtomicityAndSelection(t *testing.T) {
	ctx := context.Background()
	home := fixture(t, "home", `{}`)
	l, e := Open(ctx, []connector.Options{home})
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	apply := func(_ context.Context, _ map[string]resolver.Resolver, _ []string, install func() error) error {
		return install()
	}
	if l.Default() != "home" {
		t.Fatal(l.Default())
	}
	personal := fixture(t, "personal", `{}`)
	result, e := l.Reload(ctx, []connector.Options{home, personal}, "", apply)
	if e != nil || !reflect.DeepEqual(result.Added, []string{"personal"}) {
		t.Fatal(result, e)
	}
	if e = l.Select("personal"); e != nil {
		t.Fatal(e)
	}
	before := l.Instances()
	if _, e = l.Reload(ctx, []connector.Options{fixture(t, "personal", `{"fail":true}`)}, "", apply); e == nil {
		t.Fatal("accepted failing connector")
	}
	if !reflect.DeepEqual(before, l.Instances()) || l.Default() != "personal" {
		t.Fatal("failed initialization changed registry")
	}
	rejected := errors.New("in use")
	if _, e = l.Reload(ctx, []connector.Options{home}, "", func(_ context.Context, _ map[string]resolver.Resolver, protected []string, _ func() error) error {
		if !reflect.DeepEqual(protected, []string{"personal"}) {
			t.Fatal(protected)
		}
		return rejected
	}); !errors.Is(e, rejected) {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(before, l.Instances()) {
		t.Fatal("rejected transaction changed registry")
	}
	if _, e = l.Reload(ctx, []connector.Options{home}, "", apply); e != nil || l.Default() != "home" {
		t.Fatal(e, l.Default())
	}
	if e = l.Select("missing"); e == nil {
		t.Fatal("accepted missing source")
	}
}

func TestUnavailableStartupKeepsConfiguredSourceAndExplicitRecovery(t *testing.T) {
	broken := fixture(t, "offline", `{"fail":true}`)
	good := fixture(t, "home", `{}`)
	l, e := OpenWithAvailability(t.Context(), []connector.Options{broken, good}, true)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	instances := l.Instances()
	if len(instances) != 2 || !instances[0].Healthy || instances[1].Healthy || instances[1].Error == "" || len(instances[1].Categories) != 0 {
		t.Fatal("unavailable instance hidden or advertised as healthy", instances)
	}
	if _, ok := l.Resolvers()["offline"]; !ok {
		t.Fatal("configured identity namespace lost")
	}
	if e := l.Select("offline"); e != nil {
		t.Fatal("cannot select configured unavailable source", e)
	}
	if _, _, _, e := l.acquire(t.Context(), "offline"); e == nil {
		t.Fatal("unavailable session acquired")
	}
	apply := func(_ context.Context, _ map[string]resolver.Resolver, _ []string, install func() error) error {
		return install()
	}
	if _, e := l.Reload(t.Context(), []connector.Options{fixture(t, "offline", `{}`), good}, "offline", apply); e != nil {
		t.Fatal("explicit recovery failed", e)
	}
	for _, instance := range l.Instances() {
		if !instance.Healthy {
			t.Fatal("recovered instance not healthy")
		}
	}
}

func TestIdenticalSessionRecoveryDoesNotInvalidateReferences(t *testing.T) {
	options := fixture(t, "home", `{}`)
	l, e := Open(t.Context(), []connector.Options{options})
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	old := l.sessions["home"].session
	if e := old.Close(); e != nil {
		t.Fatal(e)
	}
	called := false
	apply := func(_ context.Context, _ map[string]resolver.Resolver, protected []string, install func() error) error {
		called = true
		if len(protected) != 0 {
			t.Fatal("identical session recovery blocked queue references", protected)
		}
		return install()
	}
	if _, e := l.Reload(t.Context(), []connector.Options{options}, "home", apply); e != nil {
		t.Fatal(e)
	}
	if !called || l.sessions["home"].session == old || !l.sessions["home"].session.Healthy() {
		t.Fatal("dead session not replaced")
	}
}

func TestReloadDrainsOldSessionLease(t *testing.T) {
	ctx := context.Background()
	l, e := Open(ctx, []connector.Options{fixture(t, "home", `{}`)})
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	l.mu.Lock()
	old := l.sessions["home"]
	l.mu.Unlock()
	_, _, release, e := l.acquire(ctx, "home")
	if e != nil {
		t.Fatal(e)
	}
	released := false
	defer func() {
		if !released {
			release()
		}
	}()
	apply := func(_ context.Context, _ map[string]resolver.Resolver, _ []string, install func() error) error {
		return install()
	}
	if _, e = l.Reload(ctx, []connector.Options{fixture(t, "home", `{"label":"changed"}`)}, "", apply); e != nil {
		t.Fatal(e)
	}
	select {
	case <-old.done:
		t.Fatal("old process closed while leased")
	default:
	}
	if !old.session.Healthy() {
		t.Fatal("old session invalidated while leased")
	}
	release()
	released = true
	select {
	case <-old.done:
	case <-time.After(5 * time.Second):
		t.Fatal("old session did not retire")
	}
}
