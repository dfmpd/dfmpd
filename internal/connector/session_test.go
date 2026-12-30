// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package connector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dfmpd/dfmpd-sdk/media"
	"github.com/dfmpd/dfmpd-sdk/metadata"
	"github.com/dfmpd/dfmpd-sdk/protocol"
	"github.com/dfmpd/dfmpd-sdk/setup"
)

// Test executable doubles as an independent plugin. Synchronization between
// requests uses channels and RPC barriers rather than short sleeps.
func TestConnectorHelper(t *testing.T) {
	args := os.Args
	if len(args) < 3 || args[len(args)-2] != "--connector" {
		return
	}
	mode := args[len(args)-1]
	if mode == "crash-init" {
		os.Exit(7)
	}
	if mode == "setup" || mode == "setup-invalid" {
		d := setup.Descriptor{Version: 1, Name: "fixture", Label: "Fixture", Forms: []setup.Form{{ID: "password", Label: "Password", Fields: []setup.Field{{Name: "password", Label: "Password", Type: "secret", Required: true}}}}}
		if mode == "setup-invalid" {
			d.Forms = nil
		}
		e := protocol.ServeDescribed(context.Background(), os.Stdin, os.Stdout, "fixture", d, func(context.Context, json.RawMessage) (*protocol.Backend, error) { os.Exit(8); return nil, nil })
		if e != nil {
			os.Exit(9)
		}
		os.Exit(0)
	}
	var count atomic.Int64
	release := make(chan struct{})
	started := make(chan struct{})
	var didStart atomic.Bool
	err := protocol.Serve(context.Background(), os.Stdin, os.Stdout, "fixture", func(ctx context.Context, settings json.RawMessage) (*protocol.Backend, error) {
		var cfg struct {
			Label string `json:"label"`
		}
		if protocol.Decode(settings, &cfg) != nil {
			return nil, errors.New("invalid settings")
		}
		if mode == "auth" {
			return nil, &protocol.Error{Code: protocol.Unauthorized, Message: "authentication failed"}
		}
		b := &protocol.Backend{Categories: map[string]protocol.Capability{"metadata": {Version: 1, Operations: []string{"get", "barrier"}}, "artwork": {Version: 1, Operations: []string{"list"}}}, Handlers: map[string]protocol.Handler{}}
		b.Handlers["metadata.get"] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			count.Add(1)
			var q metadata.Query
			if protocol.Decode(raw, &q) != nil {
				return nil, &protocol.Error{Code: protocol.InvalidInput, Message: "invalid query"}
			}
			switch q.Subject.ID {
			case "wait":
				if didStart.CompareAndSwap(false, true) {
					close(started)
				}
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			case "timeout":
				if didStart.CompareAndSwap(false, true) {
					close(started)
				}
				<-ctx.Done()
				return nil, ctx.Err()
			case "late":
				if didStart.CompareAndSwap(false, true) {
					close(started)
				}
				<-ctx.Done()
				return metadata.Document{Subject: q.Subject, Title: "late"}, nil
			case "crash":
				os.Exit(9)
			case "wrong-id":
				fmt.Fprintln(os.Stdout, `{"jsonrpc":"2.0","id":"999999","result":{}}`)
				<-ctx.Done()
				return nil, ctx.Err()
			case "uncooperative":
				<-release
			case "malformed":
				fmt.Fprintln(os.Stdout, "not JSON")
				<-ctx.Done()
				return nil, ctx.Err()
			case "missing":
				return nil, &protocol.Error{Code: protocol.NotFound, Message: "item missing"}
			}
			return metadata.Document{Subject: q.Subject, Title: cfg.Label}, nil
		}
		b.Handlers["metadata.barrier"] = func(ctx context.Context, _ json.RawMessage) (any, error) {
			select {
			case <-started:
				return struct{}{}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		b.Handlers["artwork.list"] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			var q struct {
				Release bool `json:"release"`
			}
			_ = protocol.Decode(raw, &q)
			if q.Release {
				close(release)
			}
			return struct {
				Count int64 `json:"count"`
			}{count.Load()}, nil
		}
		if mode == "shutdown-stall" {
			b.Close = func(context.Context) error { <-release; return nil }
		}
		return b, nil
	})
	if err != nil {
		os.Exit(3)
	}
	os.Exit(0)
}

func options(t *testing.T, mode, label string) Options {
	t.Helper()
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	settings, _ := json.Marshal(map[string]string{"label": label})
	return Options{Executable: exe, Args: []string{"-test.run=^TestConnectorHelper$", "--", "--connector", mode}, ExpectedName: "fixture", InstanceID: label, Settings: settings, Required: map[string]int{"metadata": 1, "artwork": 1}}
}
func open(t *testing.T, mode, label string) *Session {
	t.Helper()
	s, e := Open(t.Context(), options(t, mode, label))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}
func ref(instance, item string) media.Reference {
	return media.Reference{InstanceID: instance, Kind: "track", ID: item}
}
func barrier(t *testing.T, s *Session) {
	t.Helper()
	var v struct{}
	if e := s.Call(t.Context(), "metadata.barrier", struct{}{}, &v); e != nil {
		t.Fatal(e)
	}
}

func TestInitializationAndIsolation(t *testing.T) {
	a := open(t, "normal", "account-a")
	b := open(t, "normal", "account-b")
	for _, s := range []*Session{a, b} {
		v, e := s.Metadata(t.Context(), ref(s.instanceID, "same-id"))
		if e != nil || v.Document.Title != s.instanceID || v.ProviderInstance != s.instanceID || v.ObservedAt.IsZero() {
			t.Fatal(v, e)
		}
	}
	if _, e := a.Metadata(t.Context(), ref("account-b", "same-id")); e == nil {
		t.Fatal("cross-instance reference accepted")
	}
	c := a.Capabilities()
	delete(c.Categories, "metadata")
	if !a.Capabilities().Supports("metadata.get") {
		t.Fatal("capabilities leaked mutable state")
	}
	for _, change := range []func(*Options){func(o *Options) { o.ExpectedName = "wrong" }, func(o *Options) { o.Required["metadata"] = 2 }, func(o *Options) { o.Required["lyrics"] = 1 }, func(o *Options) { o.Settings = json.RawMessage(`{"secret":1,"secret":2}`) }, func(o *Options) { o.Executable = "no-explicit-path" }} {
		o := options(t, "normal", "bad")
		change(&o)
		if s, e := Open(t.Context(), o); e == nil {
			_ = s.Close()
			t.Fatal("invalid initialization accepted")
		}
	}
	for _, mode := range []string{"auth", "crash-init"} {
		if s, e := Open(t.Context(), options(t, mode, "bad")); e == nil {
			_ = s.Close()
			t.Fatal("failed initialization accepted")
		}
	}
}

func TestOutOfOrderResponses(t *testing.T) {
	s := open(t, "normal", "home")
	done := make(chan error, 1)
	go func() { _, e := s.Metadata(t.Context(), ref("home", "wait")); done <- e }()
	barrier(t, s)
	var count struct {
		Count int64 `json:"count"`
	}
	if e := s.Call(t.Context(), "artwork.list", map[string]bool{"release": true}, &count); e != nil || count.Count != 1 {
		t.Fatal(count, e)
	}
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waiting request not released")
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	select {
	case <-s.wait:
	default:
		t.Fatal("child not reaped")
	}
}

func TestDeadlineAndLateResponseNoRetry(t *testing.T) {
	for _, item := range []string{"timeout", "late"} {
		t.Run(item, func(t *testing.T) {
			s := open(t, "normal", "home")
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { _, e := s.Metadata(ctx, ref("home", item)); done <- e }()
			barrier(t, s)
			cancel()
			select {
			case e := <-done:
				if !errors.Is(e, context.Canceled) {
					t.Fatal(e)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("cancellation blocked")
			}
			// The remote operation uses its transmitted deadline, not the caller's
			// later cancellation. A short explicit deadline tests cooperative reuse.
			_ = s.Close()
			s = open(t, "normal", "home")
			deadline, end := context.WithTimeout(t.Context(), time.Second)
			defer end()
			_, e := s.Metadata(deadline, ref("home", item))
			if !errors.Is(e, context.DeadlineExceeded) {
				t.Fatalf("deadline: %v", e)
			}
			var count struct {
				Count int64 `json:"count"`
			}
			if e := s.Call(t.Context(), "artwork.list", struct{}{}, &count); e != nil || count.Count != 1 {
				t.Fatalf("late reply misrouted or request repeated: %+v %v", count, e)
			}
		})
	}
}

func TestRequestFailureDoesNotRetireSession(t *testing.T) {
	s := open(t, "normal", "home")
	_, e := s.Metadata(t.Context(), ref("home", "missing"))
	var portable *protocol.Error
	if !errors.As(e, &portable) || portable.Code != protocol.NotFound {
		t.Fatal(e)
	}
	if _, e := s.Metadata(t.Context(), ref("home", "good")); e != nil {
		t.Fatal(e)
	}
	if e := s.Call(t.Context(), "lyrics.get", struct{}{}, &struct{}{}); !errors.As(e, &portable) || portable.Code != protocol.Unsupported {
		t.Fatal(e)
	}
}

func TestBrokenSessionAndCleanup(t *testing.T) {
	for _, item := range []string{"crash", "malformed", "wrong-id"} {
		t.Run(item, func(t *testing.T) {
			s := open(t, "normal", "home")
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			_, e := s.Metadata(ctx, ref("home", item))
			if e == nil || strings.Contains(e.Error(), "secret") {
				t.Fatal(e)
			}
			select {
			case <-s.cleanupDone:
			case <-ctx.Done():
				t.Fatal("cleanup blocked")
			}
			if _, e := s.Metadata(t.Context(), ref("home", "good")); e == nil {
				t.Fatal("broken session reused")
			}
		})
	}
}

func TestUncooperativeHandlerAndShutdown(t *testing.T) {
	s := open(t, "normal", "home")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, e := s.Metadata(ctx, ref("home", "uncooperative")); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
	select {
	case <-s.cleanupDone:
	case <-time.After(6 * time.Second):
		t.Fatal("uncooperative handler left child alive")
	}
	s = open(t, "shutdown-stall", "home")
	if e := s.Close(); e == nil {
		t.Fatal("stalled cleanup reported success")
	}
	select {
	case <-s.wait:
	default:
		t.Fatal("stalled shutdown child not reaped")
	}
}

func TestCrashReleasesOtherCategoryWaiters(t *testing.T) {
	s := open(t, "normal", "home")
	waiting := make(chan error, 1)
	go func() { _, e := s.Metadata(t.Context(), ref("home", "wait")); waiting <- e }()
	barrier(t, s)
	if _, e := s.Metadata(t.Context(), ref("home", "crash")); e == nil {
		t.Fatal("crash reported success")
	}
	select {
	case e := <-waiting:
		if e == nil {
			t.Fatal("pending request reported success")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("pending request not released")
	}
}

func TestDescribeSetupProcess(t *testing.T) {
	for _, mode := range []string{"setup", "setup-invalid", "auth"} {
		t.Run(mode, func(t *testing.T) {
			o := options(t, mode, "probe")
			d, e := DescribeSetup(t.Context(), o)
			if mode == "setup" {
				if e != nil || d.Name != "fixture" {
					t.Fatal("descriptor failed", e)
				}
			} else if e == nil {
				t.Fatal("accepted unsupported or invalid descriptor")
			}
		})
	}
}
