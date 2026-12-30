// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"context"
	"github.com/dfmpd/dfmpd/internal/playback"
)

// transport is actor-owned intent and lifetime, separate from queue selection
// and backend observations. A late backend observation cannot undo Stop.
type transport struct {
	active, stopping, advancing, pauseIntent bool
	pending                                  uint64
	reason, transition                       string
	seekRevision                             uint64
	direct                                   *playback.Input // private input, never part of a snapshot
}

func (t *transport) played(err error) {
	t.stopping = false
	t.advancing = false
	if err != nil {
		t.active = false
		t.reason = "unknown"
		return
	}
	t.active = true
	t.reason = ""
}
func (c *Core) pauseResume(ctx context.Context, a playback.Adapter, op Operation) error {
	t := &c.transport
	if (t.reason == "unknown" || t.reason == "failed") && t.pending == 0 {
		return queueError("outcome_unknown", "explicit play or stop is required")
	}
	if t.stopping || t.reason == "stopped" || t.reason == "ended" || t.reason == "unknown" || t.reason == "failed" {
		if t.pending == 0 {
			return nil
		}
	}
	s, e := a.Status(ctx)
	if e != nil {
		return e
	}
	if t.pending != 0 {
		t.pauseIntent = op == Pause
	}
	if s.Idle && s.State != playback.Loading {
		return nil
	}
	if op == Pause {
		if s.State == playback.Paused {
			return nil
		}
		return a.Pause(ctx)
	}
	if s.State == playback.Paused {
		return a.Resume(ctx)
	}
	return nil
}
func (c *Core) observe(s playback.Status, q *queueState) playback.Status {
	t := &c.transport
	t.transition = ""
	if q.outcome == "unknown" {
		t.active = false
		t.reason = "unknown"
		return s
	}
	if s.State == playback.Failed {
		t.active = false
		t.reason = "failed"
		return s
	}
	if t.stopping {
		if s.Idle {
			t.stopping = false
			t.active = false
			t.reason = "stopped"
		} else {
			t.transition = "stopping"
		}
		return s
	}
	if t.pending != 0 || t.advancing {
		t.transition = "resolving"
		if t.advancing {
			t.transition = "advancing"
		}
		if s.Idle {
			s.State = playback.Loading
		}
		return s
	}
	if t.reason == "stopped" || t.reason == "ended" {
		s.State = playback.Idle
		s.Idle = true
		s.Paused = false
		s.Position = nil
		return s
	}
	if s.Idle && t.active && s.State != playback.Loading {
		t.active = false
		t.reason = "ended"
		if s.EndReason != "eof" {
			t.reason = "stopped"
		}
	}
	if s.State == playback.Loading {
		t.transition = "loading"
	}
	return s
}
