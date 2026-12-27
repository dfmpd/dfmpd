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
			Fail bool `json:"fail"`
		}
		if json.Unmarshal(settings, &p) != nil || p.Fail {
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
