// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"encoding/json"
	"github.com/dfmpd/dfmpd/internal/media"
	"github.com/dfmpd/dfmpd/internal/playback"
	"sync"
	"time"
)

type Current struct {
	EntryID  string         `json:"entry_id"`
	Identity media.Identity `json:"identity"`
	Metadata media.Metadata `json:"metadata"`
}
type Controls struct {
	CanPlay     bool `json:"can_play"`
	CanPause    bool `json:"can_pause"`
	CanSeek     bool `json:"can_seek"`
	CanNext     bool `json:"can_next"`
	CanPrevious bool `json:"can_previous"`
	CanVolume   bool `json:"can_volume"`
}
type Snapshot struct {
	InformationRevision uint64             `json:"information_revision"`
	SourceRevision      uint64             `json:"source_revision"`
	Persistence         *PersistenceStatus `json:"persistence,omitempty"`
	QueueRevision       uint64             `json:"queue_revision"`
	Repeat              string             `json:"repeat"`
	Shuffle             bool               `json:"shuffle"`
	SessionActive       bool               `json:"session_active"`
	Transition          string             `json:"transition,omitempty"`
	StopReason          string             `json:"stop_reason,omitempty"`
	SeekRevision        uint64             `json:"seek_revision"`
	BootID              string             `json:"boot_id"`
	Revision            uint64             `json:"revision"`
	Generation          uint64             `json:"generation"`
	State               playback.State     `json:"state"`
	Current             *Current           `json:"current,omitempty"`
	Position            *float64           `json:"position_seconds,omitempty"`
	Duration            *float64           `json:"duration_seconds,omitempty"`
	Volume              *float64           `json:"volume_percent,omitempty"`
	ObservedAt          time.Time          `json:"observed_at"`
	Rate                float64            `json:"rate"`
	Outcome             string             `json:"outcome"`
	Controls            Controls           `json:"controls"`
}

func cloneSnapshot(s Snapshot) Snapshot {
	b, _ := json.Marshal(s)
	var out Snapshot
	_ = json.Unmarshal(b, &out)
	return out
}
func (c *Core) Snapshot() Snapshot {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return cloneSnapshot(c.snapshot)
}
func (c *Core) publish(s playback.Status, q *queueState) {
	s = c.observe(s, q)
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	out := Snapshot{SessionActive: c.transport.active || c.transport.pending != 0 || c.transport.advancing, Transition: c.transport.transition, StopReason: c.transport.reason, SeekRevision: c.transport.seekRevision, BootID: c.snapshot.BootID, Revision: c.snapshot.Revision + 1, Generation: c.generation, State: s.State, Position: s.Position, Duration: s.Duration, Volume: s.Volume, ObservedAt: time.Now(), Rate: 1, Outcome: q.outcome}
	out.InformationRevision = c.informationRevision
	out.SourceRevision = c.sourceRevision
	out.QueueRevision, out.Repeat, out.Shuffle = q.revision, q.repeatMode(), q.shuffle
	if q.persistence != nil {
		state := q.persistence.status()
		out.Persistence = &state
	}
	if out.State == "" {
		out.State = playback.Idle
	}
	index := q.index(q.selected)
	if index >= 0 && q.outcome != "unknown" {
		entry := q.entries[index]
		out.Current = &Current{EntryID: entry.EntryID, Identity: entry.Identity, Metadata: q.metadata}
		if out.Duration == nil {
			out.Duration = q.metadata.DurationSeconds
		}
	} else if q.current != nil && q.outcome != "unknown" {
		out.Current = &Current{Identity: q.current.Identity, Metadata: q.metadata}
		if out.Duration == nil {
			out.Duration = q.metadata.DurationSeconds
		}
	}
	known := q.outcome != "unknown" && out.State != playback.Failed
	if !known {
		out.SessionActive = false
	}
	known = known && !c.transport.stopping
	navigationState := s.State == playback.Playing || s.State == playback.Paused && c.pausedLoad || s.State == playback.Idle
	out.Controls = Controls{CanPlay: known && (out.Current != nil || c.transport.direct != nil || c.transport.active), CanPause: known && !s.Idle, CanSeek: known && !s.Idle && s.Position != nil, CanNext: known && navigationState && q.neighbor(QueueNext) != "", CanPrevious: known && navigationState && q.neighbor(QueuePrevious) != "", CanVolume: known && s.Volume != nil}
	c.snapshot = cloneSnapshot(out)
	for id, ch := range c.subscribers {
		select {
		case ch <- cloneSnapshot(out):
		default:
			close(ch)
			delete(c.subscribers, id)
		}
	}
}

// Subscribe atomically queues the initial snapshot before future revisions.
// Slow consumers are disconnected and must obtain a fresh snapshot on reconnect.
func (c *Core) Subscribe() (<-chan Snapshot, func()) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	ch := make(chan Snapshot, 16)
	select {
	case <-c.ctx.Done():
		close(ch)
		return ch, func() {}
	default:
	}
	// Reserve room for the daemon information observer plus 16 public IPC clients.
	if len(c.subscribers) >= 17 {
		close(ch)
		return ch, func() {}
	}
	c.nextSubscriber++
	id := c.nextSubscriber
	c.subscribers[id] = ch
	ch <- cloneSnapshot(c.snapshot)
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			c.stateMu.Lock()
			defer c.stateMu.Unlock()
			if _, ok := c.subscribers[id]; ok {
				delete(c.subscribers, id)
				close(ch)
			}
		})
	}
}
func (c *Core) closeSubscribers() {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	for id, ch := range c.subscribers {
		close(ch)
		delete(c.subscribers, id)
	}
}
