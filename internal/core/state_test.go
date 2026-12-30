// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"context"
	"github.com/dfmpd/dfmpd/internal/media"
	"github.com/dfmpd/dfmpd/internal/playback"
	"github.com/dfmpd/dfmpd/internal/source"
	"sync/atomic"
	"testing"
	"time"
)

type volumePlayer struct{ queuePlayer }

func (p *volumePlayer) SetVolume(_ context.Context, v float64) error { p.state.Volume = &v; return nil }
func TestObservedStateAndSlowSubscriber(t *testing.T) {
	var released atomic.Int32
	c := NewObserved(t.Context(), &volumePlayer{}, map[string]source.Resolver{"home": resolverFunc(func(context.Context, string) (media.Descriptor, error) {
		return media.Descriptor{Location: "private://not-public", Metadata: media.Metadata{Title: "Song", Artists: []string{"Artist"}}, Release: func() { released.Add(1) }}, nil
	})})
	defer c.Close()
	events, cancel := c.Subscribe()
	defer cancel()
	initial := <-events
	first := queueCall(t, c, Command{Operation: QueueAdd, Identity: media.Identity{SourceID: "home", ItemID: "track"}}).Entries[0].EntryID
	queueCall(t, c, Command{Operation: QueuePlay, EntryID: first})
	state := c.Snapshot()
	if state.BootID == "" || state.BootID != initial.BootID || state.Generation == 0 || state.Current == nil || state.Current.Metadata.Title != "Song" || state.State != playback.Playing {
		t.Fatal("invalid current state", state.State)
	}
	state.Current.Metadata.Artists[0] = "changed"
	if c.Snapshot().Current.Metadata.Artists[0] != "Artist" {
		t.Fatal("snapshot aliases mutable data")
	}
	if _, e := c.Execute(t.Context(), Command{Operation: Volume, Percent: 25}); e != nil {
		t.Fatal(e)
	}
	if v := c.Snapshot().Volume; v == nil || *v != 25 {
		t.Fatal("volume not observed")
	}
	generation := c.Snapshot().Generation
	if _, e := c.Execute(t.Context(), Command{Operation: Seek, Seconds: 1, Generation: generation + 1}); e == nil {
		t.Fatal("stale seek accepted")
	}
	for range 20 {
		queueCall(t, c, Command{Operation: QueueAdd, Identity: media.Identity{SourceID: "home", ItemID: "duplicate"}})
	}
	drained := false
	for range 17 {
		select {
		case _, ok := <-events:
			if !ok {
				drained = true
			}
		default:
		}
	}
	if !drained {
		t.Fatal("slow subscriber was not disconnected")
	}
	if _, e := c.Execute(t.Context(), Command{Operation: Stop}); e != nil {
		t.Fatal(e)
	}
	if released.Load() != 1 {
		t.Fatal("delivery reference not retired")
	}
}
func TestResolveDoesNotBlockStopAndCannotOverrideIt(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var retired atomic.Int32
	player := &queuePlayer{}
	c := NewWithSources(t.Context(), player, map[string]source.Resolver{"home": resolverFunc(func(ctx context.Context, _ string) (media.Descriptor, error) {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
			return media.Descriptor{}, ctx.Err()
		}
		return media.Descriptor{Location: "private", Release: func() { retired.Add(1) }}, nil
	})})
	defer c.Close()
	id := queueCall(t, c, Command{Operation: QueueAdd, Identity: media.Identity{SourceID: "home", ItemID: "track"}}).Entries[0].EntryID
	pending := make(chan error, 1)
	go func() { _, e := c.Queue(t.Context(), Command{Operation: QueuePlay, EntryID: id}); pending <- e }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("resolver did not start")
	}
	if _, e := c.Execute(t.Context(), Command{Operation: Stop}); e != nil {
		t.Fatal("resolve blocked stop", e)
	}
	close(release)
	select {
	case e := <-pending:
		queueKind(t, e, "stale_state")
	case <-time.After(3 * time.Second):
		t.Fatal("resolve commit blocked")
	}
	if len(player.inputs) != 0 || retired.Load() != 1 {
		t.Fatal("stale resolution was played or leaked")
	}
}
