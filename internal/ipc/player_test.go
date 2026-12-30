// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/dfmpd/dfmpd/internal/core"
	"net"
	"path/filepath"
	"testing"
	"time"
)

func TestPlayerSubscriptionAndIndependentClients(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := core.NewObserved(ctx, &fakePlayer{}, nil)
	defer c.Close()
	path := filepath.Join(runtimeDir(t), "events.sock")
	listener, e := net.Listen("unix", path)
	if e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, listener, c) }()
	watchCtx, stop := context.WithCancel(ctx)
	defer stop()
	events := make(chan core.Snapshot, 8)
	watchDone := make(chan error, 1)
	go func() {
		watchDone <- Watch(watchCtx, path, func(raw json.RawMessage) error {
			var state core.Snapshot
			if e := json.Unmarshal(raw, &state); e != nil {
				return e
			}
			events <- state
			return nil
		})
	}()
	receive := func() core.Snapshot {
		select {
		case s := <-events:
			return s
		case <-time.After(4 * time.Second):
			t.Fatal("subscription event missing")
			return core.Snapshot{}
		}
	}
	first := receive()
	if first.BootID == "" {
		t.Fatal("initial snapshot missing")
	}
	if e := Call(ctx, path, "playback.pause", nil, nil); e != nil {
		t.Fatal(e)
	}
	next := receive()
	if next.Revision <= first.Revision || next.BootID != first.BootID {
		t.Fatal("event order invalid")
	}
	stop()
	select {
	case e := <-watchDone:
		if !errors.Is(e, context.Canceled) {
			t.Fatal(e)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("subscription cancel blocked")
	}
	if e := Call(ctx, path, "playback.resume", nil, nil); e != nil {
		t.Fatal("subscriber disconnect affected commands", e)
	}
	cancel()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("server shutdown blocked")
	}
}
func TestInformationParameterErrors(t *testing.T) {
	c := core.New(t.Context(), &fakePlayer{})
	defer c.Close()
	for _, frame := range []string{`{"jsonrpc":"2.0","id":1,"method":"player.state","params":{"unknown":true}}`, `{"jsonrpc":"2.0","id":1,"method":"playback.volume","params":{}}`, `{"jsonrpc":"2.0","id":1,"method":"player.set_position","params":{"seconds":null}}`} {
		out := handleLibrary(t.Context(), c, nil, []byte(frame))
		if out == nil || out.Error == nil {
			t.Fatal("invalid parameters accepted")
		}
	}
}
