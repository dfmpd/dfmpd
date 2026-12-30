// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package plugin

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/dfmpd/dfmpd-sdk/playback"
	"github.com/dfmpd/dfmpd/internal/core"
	"github.com/dfmpd/dfmpd/internal/media"
	"github.com/dfmpd/dfmpd/internal/playback"
	"github.com/dfmpd/dfmpd/internal/source"
	"github.com/dfmpd/dfmpd/internal/source/local"
)

type testAdapter struct {
	paused   bool
	idle     bool
	position float64
	log      string
}

func (a *testAdapter) record(op string) {
	f, err := os.OpenFile(a.log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	fmt.Fprintln(f, op)
}
func (a *testAdapter) Play(_ context.Context, in playback.Input) error {
	if in.Location == "" {
		return &playback.Error{Code: playback.InvalidInput, Message: "invalid parameters"}
	}
	a.record("play")
	a.idle = false
	a.paused = false
	return nil
}
func (a *testAdapter) Pause(context.Context) error  { a.record("pause"); a.paused = true; return nil }
func (a *testAdapter) Resume(context.Context) error { a.record("resume"); a.paused = false; return nil }
func (a *testAdapter) Stop(context.Context) error   { a.record("stop"); a.idle = true; return nil }
func (a *testAdapter) Seek(_ context.Context, seconds float64) error {
	a.record("seek")
	a.position = seconds
	return nil
}
func (a *testAdapter) Status(context.Context) (playback.Status, error) {
	a.record("status")
	state := playback.Playing
	if a.idle {
		state = playback.Idle
	} else if a.paused {
		state = playback.Paused
	}
	p := a.position
	return playback.Status{State: state, Idle: a.idle, Paused: a.paused, Position: &p}, nil
}
func (a *testAdapter) Close() error { a.record("close"); return nil }

// A real child process exercises pipes, EOF and Wait, without requiring mpv.
func TestPluginProcess(t *testing.T) {
	args := os.Args
	if len(args) < 4 || args[len(args)-3] != "--plugin-test" {
		return
	}
	mode, log := args[len(args)-2], args[len(args)-1]
	if mode == "serve" || mode == "open-error" {
		err := sdk.Serve(context.Background(), os.Stdin, os.Stdout, "fake", func(context.Context) (sdk.Backend, error) {
			if mode == "open-error" {
				return nil, errors.New("backend startup failed")
			}
			return NewBackend(&testAdapter{idle: true, log: log}), nil
		})
		if err != nil {
			os.Exit(2)
		}
		os.Exit(0)
	}
	if mode == "stall-init" {
		io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	r := bufio.NewReader(os.Stdin)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			os.Exit(0)
		}
		var req request
		if json.Unmarshal(line, &req) != nil {
			os.Exit(3)
		}
		if mode == "stall-shutdown" && req.Method == "plugin.shutdown" {
			io.Copy(io.Discard, os.Stdin)
			os.Exit(0)
		}
		f, _ := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		fmt.Fprintln(f, req.Method)
		f.Close()
		var result any = accepted{Accepted: true}
		if req.Method == "plugin.initialize" {
			c := sdk.DefaultCapabilities("fake")
			switch mode {
			case "version":
				c.Version++
			case "kind":
				c.Kind = "source"
			case "operations":
				c.Operations = []string{"play"}
			case "inputs":
				c.Inputs = []string{"url"}
			}
			result = c
		} else if req.Method != "plugin.shutdown" {
			switch mode {
			case "crash":
				os.Exit(7)
			case "malformed":
				fmt.Fprintln(os.Stdout, "not JSON")
				continue
			case "wrong-id":
				req.ID = "9999"
			case "both":
				fmt.Fprintf(os.Stdout, "{\"jsonrpc\":\"2.0\",\"id\":%q,\"result\":{},\"error\":null}\n", req.ID)
				continue
			case "oversized":
				fmt.Fprintln(os.Stdout, strings.Repeat("x", MaxFrame))
				continue
			}
			if req.Method == "playback.status" {
				result = playback.Status{State: playback.Idle, Idle: true}
			}
		}
		data, _ := json.Marshal(result)
		var resultFields map[string]any
		json.Unmarshal(data, &resultFields)
		if mode == "extended" {
			resultFields["future"] = map[string]any{"nested": true}
		}
		if req.Method == "playback.status" {
			switch mode {
			case "missing-status":
				delete(resultFields, "idle")
			case "null-idle":
				resultFields["idle"] = nil
			case "bad-status":
				resultFields["paused"] = "false"
			}
		}
		if mode == "missing-ack" && req.Method == "playback.stop" {
			delete(resultFields, "accepted")
		}
		data, _ = json.Marshal(resultFields)
		reply := response{JSONRPC: "2.0", ID: req.ID, Result: data}
		if mode == "backend-error" && req.Method == "playback.stop" {
			reply.Result = nil
			reply.Error = &sdk.RPCError{Code: -32000, Message: "rejected", Data: &sdk.Error{Code: sdk.Rejected, Message: "backend rejected stop"}}
		}
		wire, _ := json.Marshal(reply)
		var envelope map[string]any
		json.Unmarshal(wire, &envelope)
		if mode == "extended" {
			envelope["future"] = []any{true, nil}
		}
		json.NewEncoder(os.Stdout).Encode(envelope)
		if req.Method == "plugin.shutdown" {
			os.Exit(0)
		}
	}
}

func startTestPlugin(t *testing.T, mode string) (*Proxy, string) {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "operations")
	p, err := Open(context.Background(), path, "-test.run=^TestPluginProcess$", "--", "--plugin-test", mode, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p, log
}
func TestProxyOperations(t *testing.T) {
	p, log := startTestPlugin(t, "serve")
	ctx := context.Background()
	for _, op := range []func() error{
		func() error { return p.Play(ctx, playback.Input{Location: "/test.flac"}) },
		func() error { return p.Pause(ctx) },
		func() error {
			s, e := p.Status(ctx)
			if !s.Paused {
				t.Errorf("not paused: %+v", s)
			}
			return e
		},
		func() error { return p.Resume(ctx) },
		func() error { return p.Seek(ctx, 12) },
		func() error {
			s, e := p.Status(ctx)
			if s.State != playback.Playing || s.Position == nil || *s.Position != 12 {
				t.Errorf("status=%+v", s)
			}
			return e
		},
		func() error { return p.Stop(ctx) },
	} {
		if err := op(); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.wait:
	default:
		t.Fatal("child not reaped")
	}
	data, _ := os.ReadFile(log)
	if strings.Count(string(data), "close\n") != 1 {
		t.Fatalf("close count: %s", data)
	}
	if err := p.Stop(ctx); !errors.Is(err, &playback.Error{Code: playback.Closed}) {
		t.Fatalf("closed=%v", err)
	}
}
func TestProxyInitializationFailure(t *testing.T) {
	path, _ := os.Executable()
	for _, mode := range []string{"version", "kind", "operations", "inputs", "open-error", "stall-init"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			p, err := Open(ctx, path, "-test.run=^TestPluginProcess$", "--", "--plugin-test", mode, filepath.Join(t.TempDir(), "log"))
			if err == nil {
				p.Close()
				t.Fatal("invalid initialization succeeded")
			}
			if mode == "stall-init" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
		})
	}
	if _, err := Open(context.Background(), "plugin"); err == nil {
		t.Fatal("PATH lookup allowed")
	}
	if _, err := Open(context.Background(), filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing executable accepted")
	}
}
func TestProxyBrokenResponse(t *testing.T) {
	for _, mode := range []string{"crash", "malformed", "wrong-id", "both", "oversized"} {
		t.Run(mode, func(t *testing.T) {
			p, _ := startTestPlugin(t, mode)
			if err := p.Stop(context.Background()); !errors.Is(err, &playback.Error{Code: playback.Unavailable}) {
				t.Fatalf("error=%v", err)
			}
			if _, err := p.Status(context.Background()); err == nil {
				t.Fatal("broken session reused")
			}
		})
	}
}

func TestPluginCrashPreservesCoreQueue(t *testing.T) {
	p, _ := startTestPlugin(t, "crash")
	c := core.NewWithSources(context.Background(), p, map[string]source.Resolver{local.ID: local.Resolver{}})
	defer c.Close()
	path := filepath.Join(t.TempDir(), "audio.flac")
	if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	page, err := c.Queue(context.Background(), core.Command{Operation: core.QueueAdd, Identity: media.Identity{SourceID: local.ID, ItemID: path}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Queue(context.Background(), core.Command{Operation: core.QueuePlay, EntryID: page.Entries[0].EntryID})
	if err == nil {
		t.Fatal("crash not reported")
	}
	page, err = c.Queue(context.Background(), core.Command{Operation: core.QueueList, Limit: 20})
	if err != nil || len(page.Entries) != 1 || page.Outcome != "unknown" {
		t.Fatalf("queue=%+v err=%v", page, err)
	}
}

func TestProxyShutdownDeadline(t *testing.T) {
	p, _ := startTestPlugin(t, "stall-shutdown")
	start := time.Now()
	if err := p.Close(); err == nil {
		t.Fatal("unacknowledged shutdown succeeded")
	}
	if time.Since(start) > ShutdownTimeout+2*time.Second {
		t.Fatal("shutdown exceeded bounded cleanup time")
	}
	select {
	case <-p.wait:
	default:
		t.Fatal("unresponsive child was not reaped")
	}
}

func TestSDKCompatibilityBoundary(t *testing.T) {
	t.Run("extensions", func(t *testing.T) {
		p, _ := startTestPlugin(t, "extended")
		if err := p.Play(context.Background(), playback.Input{Location: "/test.flac"}); err != nil {
			t.Fatal(err)
		}
		s, err := p.Status(context.Background())
		if err != nil || s.State != playback.Idle || !s.Idle || s.Paused {
			t.Fatalf("status=%+v err=%v", s, err)
		}
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
	})
	for _, mode := range []string{"missing-status", "null-idle", "bad-status", "missing-ack"} {
		t.Run(mode, func(t *testing.T) {
			p, _ := startTestPlugin(t, mode)
			var err error
			if mode == "missing-ack" {
				err = p.Stop(context.Background())
			} else {
				_, err = p.Status(context.Background())
			}
			if !errors.Is(err, &playback.Error{Code: playback.Unavailable}) {
				t.Fatalf("invalid result accepted: %v", err)
			}
		})
	}
	t.Run("portable-error", func(t *testing.T) {
		p, _ := startTestPlugin(t, "backend-error")
		if err := p.Stop(context.Background()); !errors.Is(err, &playback.Error{Code: playback.Rejected}) {
			t.Fatalf("conversion=%v", err)
		}
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestExpectedImplementation(t *testing.T) {
	for _, expected := range []string{"fake", "different"} {
		t.Run(expected, func(t *testing.T) {
			path, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			p, err := OpenExpected(t.Context(), path, expected, "-test.run=^TestPluginProcess$", "--", "--plugin-test", "serve", filepath.Join(t.TempDir(), "log"))
			if expected == "fake" {
				if err != nil {
					t.Fatal(err)
				}
				if err := p.Close(); err != nil {
					t.Fatal(err)
				}
			} else if err == nil {
				p.Close()
				t.Fatal("mismatched implementation accepted")
			}
		})
	}
}
