// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dfmpd/dfmpd/internal/media"
	"github.com/dfmpd/dfmpd/internal/playback"
	"github.com/dfmpd/dfmpd/internal/source"
)

func TestTransportStopResumeAndStart(t *testing.T) {
	p := &queuePlayer{state: playback.Status{State: playback.Idle, Idle: true}}
	c := NewObserved(t.Context(), p, nil)
	defer c.Close()
	call := func(op Operation) {
		t.Helper()
		if _, e := c.Execute(t.Context(), Command{Operation: op}); e != nil {
			t.Fatal(op, e)
		}
	}
	call(Resume)
	call(Start)
	call(Toggle)
	if len(p.inputs) != 0 || c.Snapshot().SessionActive {
		t.Fatal("idle operation started a session")
	}
	if _, e := c.Execute(t.Context(), Command{Operation: Play, Input: playback.Input{Location: "private-input"}}); e != nil {
		t.Fatal(e)
	}
	if s := c.Snapshot(); !s.SessionActive || !s.Controls.CanPlay || s.Current != nil {
		t.Fatal("direct playback has no control", s)
	}
	call(Start)
	if len(p.inputs) != 1 {
		t.Fatal("Play restarted playing input")
	}
	call(Pause)
	call(Pause)
	call(Resume)
	call(Stop)
	call(Stop)
	call(Resume)
	s := c.Snapshot()
	if s.SessionActive || s.StopReason != "stopped" || s.State != playback.Idle || len(p.inputs) != 1 {
		t.Fatal("Resume undid Stop", s)
	}
	call(Start)
	if len(p.inputs) != 2 || !c.Snapshot().SessionActive {
		t.Fatal("Play did not reload stopped input")
	}
	call(Stop)
	call(Toggle)
	if len(p.inputs) != 3 {
		t.Fatal("stopped toggle did not start")
	}
}
func TestTransportObservationsCannotResurrectStoppedSession(t *testing.T) {
	c := &Core{transport: transport{reason: "stopped"}}
	q := &queueState{outcome: "none"}
	stale := playback.Status{State: playback.Playing}
	if s := c.observe(stale, q); !s.Idle || s.State != playback.Idle || c.transport.active {
		t.Fatal("late observation undid Stop")
	}
	c.transport = transport{active: true, advancing: true}
	eof := playback.Status{State: playback.Idle, Idle: true, EndReason: "eof"}
	if s := c.observe(eof, q); s.State != playback.Loading || !c.transport.active || c.transport.transition != "advancing" {
		t.Fatal("curve between tracks ended session")
	}
	c.transport.advancing = false
	c.observe(eof, q)
	if c.transport.active || c.transport.reason != "ended" {
		t.Fatal("final eof kept session alive")
	}
	c.transport = transport{active: true}
	q.outcome = "unknown"
	c.observe(stale, q)
	if c.transport.active || c.transport.reason != "unknown" {
		t.Fatal("unknown result kept publication active")
	}
}

func TestLoadingIdleDoesNotEndAcceptedSession(t *testing.T) {
	c := &Core{transport: transport{active: true}}
	q := &queueState{outcome: "accepted"}
	loading := playback.Status{State: playback.Loading, Idle: true}
	if s := c.observe(loading, q); s.State != playback.Loading || !c.transport.active || c.transport.reason != "" {
		t.Fatal("initial Idle ended accepted load")
	}
	c.observe(playback.Status{State: playback.Playing}, q)
	if !c.transport.active {
		t.Fatal("loaded media did not retain session")
	}
	c.transport.reason = "stopped"
	if s := c.observe(loading, q); s.State != playback.Idle {
		t.Fatal("loading resurrected explicit Stop")
	}
}

type volumeQueuePlayer struct{ queuePlayer }

func (p *volumeQueuePlayer) SetVolume(context.Context, float64) error { return nil }

func TestVolumeDuringResolveDoesNotCancelPlaybackIntent(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	c := NewObserved(t.Context(), &volumeQueuePlayer{}, map[string]source.Resolver{"home": resolverFunc(func(ctx context.Context, _ string) (media.Descriptor, error) {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
			return media.Descriptor{}, ctx.Err()
		}
		return media.Descriptor{Location: "private"}, nil
	})})
	defer c.Close()
	id := queueCall(t, c, Command{Operation: QueueAdd, Identity: media.Identity{SourceID: "home", ItemID: "one"}}).Entries[0].EntryID
	done := make(chan error, 1)
	go func() { _, e := c.Queue(t.Context(), Command{Operation: QueuePlay, EntryID: id}); done <- e }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("resolve not entered")
	}
	if _, e := c.Execute(t.Context(), Command{Operation: Volume, Percent: 25}); e != nil {
		t.Fatal(e)
	}
	close(release)
	select {
	case e := <-done:
		if e != nil {
			t.Fatal("volume canceled resolve", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("resolve did not commit")
	}
}
func TestPauseWhileResolvingAndStopWins(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	p := &queuePlayer{state: playback.Status{State: playback.Idle, Idle: true}}
	c := NewObserved(t.Context(), p, map[string]source.Resolver{"home": resolverFunc(func(ctx context.Context, _ string) (media.Descriptor, error) {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
			return media.Descriptor{}, ctx.Err()
		}
		return media.Descriptor{Location: "private"}, nil
	})})
	defer c.Close()
	id := queueCall(t, c, Command{Operation: QueueAdd, Identity: media.Identity{SourceID: "home", ItemID: "track"}}).Entries[0].EntryID
	done := make(chan error, 1)
	go func() { _, e := c.Queue(t.Context(), Command{Operation: QueuePlay, EntryID: id}); done <- e }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("resolve did not start")
	}
	if s := c.Snapshot(); !s.SessionActive || s.Transition != "resolving" {
		t.Fatal("loading session not exposed", s)
	}
	if _, e := c.Execute(t.Context(), Command{Operation: Pause}); e != nil {
		t.Fatal(e)
	}
	close(release)
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("resolve did not complete")
	}
	if s := c.Snapshot(); s.State != playback.Paused || !s.SessionActive {
		t.Fatal("pause intent lost", s)
	}
}

type stopFailurePlayer struct{ queuePlayer }

func (*stopFailurePlayer) Stop(context.Context) error { return context.DeadlineExceeded }
func TestStopTimeoutRemainsUnknown(t *testing.T) {
	p := &stopFailurePlayer{}
	c := NewObserved(t.Context(), p, nil)
	defer c.Close()
	_, e := c.Execute(t.Context(), Command{Operation: Play, Input: playback.Input{Location: "private"}})
	if e != nil {
		t.Fatal(e)
	}
	_, e = c.Execute(t.Context(), Command{Operation: Stop})
	if !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
	s := c.Snapshot()
	if s.Outcome != "unknown" || s.SessionActive || s.StopReason != "unknown" {
		t.Fatal("stop failure fabricated success", s)
	}
}
func TestSeekBootIdentityAndRevision(t *testing.T) {
	position := 1.0
	p := &queuePlayer{state: playback.Status{State: playback.Playing, Position: &position}}
	c := NewObserved(t.Context(), p, nil)
	defer c.Close()
	if _, e := c.Execute(t.Context(), Command{Operation: Seek, BootID: "old-daemon", Seconds: 2}); e == nil {
		t.Fatal("stale daemon seek accepted")
	}
	if _, e := c.Execute(t.Context(), Command{Operation: Seek, BootID: c.Snapshot().BootID, Seconds: 2}); e != nil {
		t.Fatal(e)
	}
	if c.Snapshot().SeekRevision != 1 {
		t.Fatal("seek not identified")
	}
}

func TestLegacyConstructorCanStartAfterStop(t *testing.T) {
	p := &queuePlayer{state: playback.Status{State: playback.Idle, Idle: true}}
	c := New(t.Context(), p)
	defer c.Close()
	for _, cmd := range []Command{{Operation: Play, Input: playback.Input{Location: "private"}}, {Operation: Stop}, {Operation: Resume}, {Operation: Start}} {
		if _, e := c.Execute(t.Context(), cmd); e != nil {
			t.Fatal(cmd.Operation, e)
		}
	}
	if len(p.inputs) != 2 {
		t.Fatal("stopped legacy constructor cannot restart")
	}
}
