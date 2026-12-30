// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package core owns one playback session and serializes access to its adapter.
package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math"
	"sync"
	"time"

	"github.com/dfmpd/dfmpd/internal/media"
	"github.com/dfmpd/dfmpd/internal/playback"
	"github.com/dfmpd/dfmpd/internal/source"
)

const RequestTimeout = 3 * time.Second

type Operation string

const (
	Play          Operation = "play"
	Pause         Operation = "pause"
	Resume        Operation = "resume"
	Stop          Operation = "stop"
	Seek          Operation = "seek"
	Status        Operation = "status"
	Volume        Operation = "volume"
	Start         Operation = "start"
	Toggle        Operation = "toggle"
	RelativeSeek  Operation = "relative_seek"
	prepareQueue  Operation = "_prepare_queue"
	commitQueue   Operation = "_commit_queue"
	finishResolve Operation = "_finish_resolve"
)

const replaceSources Operation = "_replace_sources"
const adoptInformation Operation = "_adopt_information"

type Command struct {
	information      *informationUpdate
	target           *Entry // private detached-current restart, never supplied by public IPC
	sources          map[string]source.Resolver
	protected        []string
	install          func() error
	Operation        Operation
	Input            playback.Input
	Seconds          float64
	Percent          float64
	BootID           string
	Generation       uint64
	IntentToken      uint64
	Descriptor       *media.Descriptor
	Navigation       Operation
	Identity         media.Identity
	EntryID          string
	Offset           int
	Limit            int
	Identities       []media.Identity
	BeforeID         string
	ExpectedRevision *uint64
	SourceRevision   *uint64
	Repeat           *string
	Shuffle          *bool
}
type result struct {
	selectionOnly bool
	detached      bool
	entry         Entry
	token         uint64
	queue         QueueResult
	status        playback.Status
	err           error
}
type request struct {
	ctx     context.Context
	command Command
	reply   chan result
}

// Core takes exclusive ownership of the adapter. NewObserved aggregates state;
// legacy constructors still fetch backend status only on demand.
// Requests are executed in acceptance order; simultaneous senders have no fixed
// precedence. Close cancels work, then closes the adapter exactly once.
type Core struct {
	ctx                   context.Context
	cancel                context.CancelFunc
	requests              chan request
	done                  chan struct{}
	closeErr              error // published by closing done
	sourceMu              sync.RWMutex
	sources               map[string]source.Resolver
	sourceRevision        uint64 // sourceMu protects external readers; actor is sole writer
	stateMu               sync.Mutex
	snapshot              Snapshot
	subscribers           map[uint64]chan Snapshot
	nextSubscriber        uint64
	generation            uint64
	mutation              uint64
	informationRevision   uint64
	informationID         string
	informationGeneration uint64
	transport             transport
	observed              bool
	pausedLoad            bool
}

func New(parent context.Context, adapter playback.Adapter) *Core {
	return NewWithSources(parent, adapter, nil)
}

func NewWithSources(parent context.Context, adapter playback.Adapter, sources map[string]source.Resolver) *Core {
	return newCore(parent, adapter, sources, false)
}
func NewObserved(parent context.Context, adapter playback.Adapter, sources map[string]source.Resolver) *Core {
	return newCore(parent, adapter, sources, true)
}

// NewPersistent restores identities/modes only. Playback always starts stopped;
// failed/corrupt state is preserved and reported instead of silently discarded.
func NewPersistent(parent context.Context, adapter playback.Adapter, sources map[string]source.Resolver, path string) (*Core, error) {
	if path == "" {
		return NewObserved(parent, adapter, sources), nil
	}
	q, e := openPersistence(path)
	if e != nil {
		return nil, e
	}
	return newCore(parent, adapter, sources, true, q), nil
}
func newCore(parent context.Context, adapter playback.Adapter, sources map[string]source.Resolver, observed bool, restored ...*queueState) *Core {
	resolvers := make(map[string]source.Resolver, len(sources))
	for id, resolver := range sources {
		resolvers[id] = resolver
	}
	ctx, cancel := context.WithCancel(parent)
	var boot [16]byte
	_, _ = rand.Read(boot[:])
	c := &Core{ctx: ctx, cancel: cancel, requests: make(chan request), done: make(chan struct{}), sources: resolvers, observed: observed, pausedLoad: canLoadPaused(adapter), subscribers: map[uint64]chan Snapshot{}, snapshot: Snapshot{BootID: hex.EncodeToString(boot[:]), State: playback.Idle, Repeat: "off", ObservedAt: time.Now()}}
	q := &queueState{sources: resolvers, outcome: "none"}
	if len(restored) > 0 {
		q = restored[0]
		q.sources = resolvers
	}
	if q.current != nil {
		c.transport.reason = "stopped"
	}
	if observed && (q.current != nil || q.persistence != nil) {
		c.publish(playback.Status{State: playback.Idle, Idle: true}, q)
	}
	go c.run(adapter, q)
	return c
}
func (c *Core) Execute(ctx context.Context, command Command) (playback.Status, error) {
	out := c.submit(ctx, command)
	if out.err == nil && out.entry.EntryID != "" {
		cmd := Command{Operation: QueuePlay, EntryID: out.entry.EntryID, IntentToken: out.token}
		if out.detached {
			cmd.target = &out.entry
		}
		_, e := c.Queue(ctx, cmd)
		return playback.Status{}, e
	}
	return out.status, out.err
}
func (c *Core) submit(ctx context.Context, command Command) result {
	ctx, cancel := context.WithTimeout(ctx, RequestTimeout)
	defer cancel()
	stop := context.AfterFunc(c.ctx, cancel)
	defer stop()
	r := request{ctx: ctx, command: command, reply: make(chan result, 1)}
	select {
	case <-c.ctx.Done():
		return result{err: &playback.Error{Code: playback.Closed, Message: "core is shutting down"}}
	case <-ctx.Done():
		return result{err: ctx.Err()}
	case c.requests <- r:
	}
	if command.Operation == replaceSources {
		select {
		case reply := <-r.reply:
			return reply
		case <-c.done:
			select {
			case reply := <-r.reply:
				return reply
			default:
				return result{err: context.Canceled}
			}
		}
	}
	select {
	case reply := <-r.reply:
		return reply
	case <-ctx.Done():
		return result{err: ctx.Err()}
	}
}
func (c *Core) run(adapter playback.Adapter, q *queueState) {
	var tick <-chan time.Time
	if c.observed {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		tick = ticker.C
	}
	var status playback.Status
	var autoGeneration uint64
	persistedRevision := q.revision
	defer func() {
		c.closeErr = adapter.Close()
		q.releaseAll()
		if q.persistence != nil {
			q.persistence.enqueue(q.stored(), true)
			c.closeErr = errors.Join(c.closeErr, q.persistence.close())
		}
		c.closeSubscribers()
		close(c.done)
	}()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-tick:
			ctx, cancel := context.WithTimeout(c.ctx, RequestTimeout)
			var e error
			status, e = adapter.Status(ctx)
			cancel()
			if e != nil {
				status = playback.Status{State: playback.Failed, Failure: &playback.Error{Code: playback.Unavailable, Message: "playback backend unavailable"}}
			}
			if status.State == playback.Idle && status.Idle && status.EndReason == "eof" && q.outcome == "accepted" && autoGeneration != c.generation {
				autoGeneration = c.generation
				if id := q.autoNext(); id != "" {
					generation := c.generation
					token := c.mutation
					c.transport.advancing = true
					go func() {
						_, _ = c.Queue(c.ctx, Command{Operation: QueuePlay, EntryID: id, Generation: generation, IntentToken: token})
					}()
				}
			}
			c.publish(status, q)
		case r := <-c.requests:
			if c.ctx.Err() != nil {
				return
			}
			if err := r.ctx.Err(); err != nil {
				r.reply <- result{err: err}
				continue
			}
			var out result
			if r.command.SourceRevision != nil && *r.command.SourceRevision != c.sourceRevision {
				r.reply <- result{err: queueError("stale_state", "source registry changed during collection expansion")}
				continue
			}
			if r.command.BootID != "" && r.command.BootID != c.snapshot.BootID {
				r.reply <- result{err: queueError("stale_state", "daemon instance changed")}
				continue
			}
			if r.command.Operation != adoptInformation && r.command.Operation != Pause && r.command.Operation != Resume && r.command.Operation != Volume && r.command.Operation != Start && r.command.Operation != Toggle && r.command.Operation != finishResolve && r.command.Operation != replaceSources && r.command.Operation != prepareQueue && r.command.Operation != commitQueue && r.command.Operation != Status && !queueMemoryOperation(r.command.Operation) {
				c.mutation++
			}
			switch r.command.Operation {
			case adoptInformation:
				update := r.command.information
				if update == nil || c.generation != r.command.Generation || q.current == nil || q.current.Identity != r.command.Identity || q.outcome == "unknown" {
					out.err = queueError("stale_state", "information target changed")
					break
				}
				if c.informationID != update.id || c.informationGeneration != c.generation {
					q.metadata = update.metadata
					c.informationID = update.id
					c.informationGeneration = c.generation
					c.informationRevision++
				}
			case replaceSources:
				protectedEntries := append([]Entry(nil), q.entries...)
				if q.current != nil {
					protectedEntries = append(protectedEntries, *q.current)
				}
				for _, entry := range protectedEntries {
					for _, id := range r.command.protected {
						if entry.Identity.SourceID == id {
							out.err = queueError("instance_in_use", "connector is referenced by the queue")
							break
						}
					}
					if out.err != nil {
						break
					}
				}
				if out.err == nil {
					out.err = r.command.install()
					if out.err == nil {
						c.sourceMu.Lock()
						c.sources = r.command.sources
						c.sourceRevision++
						c.mutation++
						q.sources = r.command.sources
						c.sourceMu.Unlock()
					}
				}
			case Play:
				c.generation++
				c.transport.pending = 0
				c.transport.advancing = false
				out.err = q.directPlay(r.ctx, adapter, r.command.Input)
				c.transport.played(out.err)
				if out.err == nil {
					input := r.command.Input
					c.transport.direct = &input
				}
			case Pause, Resume:
				out.err = c.pauseResume(r.ctx, adapter, r.command.Operation)
			case Stop:
				c.transport.pending = 0
				c.transport.advancing = false
				c.transport.pauseIntent = false
				out.err = adapter.Stop(r.ctx)
				if out.err == nil && r.ctx.Err() != nil {
					out.err = r.ctx.Err()
				}
				if out.err == nil {
					c.transport.stopping = true
					c.transport.reason = "stopped"
					q.attempted = ""
					q.outcome = "none"
					q.revision++
					q.releaseAll()
				} else {
					q.uncertain(q.selected)
					c.transport.reason = "unknown"
					c.transport.active = false
				}
			case Seek, RelativeSeek:
				if r.command.Generation != 0 && r.command.Generation != c.generation {
					out.err = queueError("stale_state", "current track changed")
					break
				}
				seconds := r.command.Seconds
				if r.command.Operation == RelativeSeek {
					s, e := adapter.Status(r.ctx)
					if e != nil {
						out.err = e
						break
					}
					if s.Position == nil {
						out.err = queueError("unsupported_state", "position unavailable")
						break
					}
					seconds += *s.Position
					if seconds < 0 {
						seconds = 0
					}
				}
				out.err = adapter.Seek(r.ctx, seconds)
				if out.err == nil {
					c.transport.seekRevision++
				}
			case Volume:
				v, ok := adapter.(playback.VolumeAdapter)
				if !ok {
					out.err = queueError("unsupported", "volume unsupported")
					break
				}
				if r.command.Percent < 0 || r.command.Percent > 100 || math.IsNaN(r.command.Percent) || math.IsInf(r.command.Percent, 0) {
					out.err = queueError("invalid_input", "invalid volume")
					break
				}
				out.err = v.SetVolume(r.ctx, r.command.Percent)
			case Start, Toggle:
				if c.transport.stopping {
					s, e := adapter.Status(r.ctx)
					if e != nil {
						out.err = e
						break
					}
					c.observe(s, q)
					if c.transport.stopping {
						out.err = queueError("busy", "stop has not been observed yet")
						break
					}
				}
				if q.outcome == "unknown" || c.transport.reason == "failed" {
					out.err = queueError("outcome_unknown", "explicit play or stop is required")
					break
				}
				if c.transport.pending != 0 {
					if r.command.Operation == Toggle {
						op := Pause
						if c.transport.pauseIntent {
							op = Resume
						}
						out.err = c.pauseResume(r.ctx, adapter, op)
					}
					break
				}
				s, e := adapter.Status(r.ctx)
				if e != nil {
					out.err = e
					break
				}
				if r.command.Operation == Toggle && s.State == playback.Playing && c.transport.reason != "stopped" {
					out.err = c.pauseResume(r.ctx, adapter, Pause)
				} else if !s.Idle && !c.transport.stopping && c.transport.reason != "stopped" && c.transport.reason != "ended" {
					if s.State == playback.Paused {
						out.err = c.pauseResume(r.ctx, adapter, Resume)
					}
				} else if c.transport.direct != nil {
					c.generation++
					out.err = q.directPlay(r.ctx, adapter, *c.transport.direct)
					c.transport.played(out.err)
				} else if index := q.index(q.selected); index >= 0 {
					out.entry = q.entries[index]
					out.token = c.mutation
				} else if q.current != nil {
					out.entry = *q.current
					out.token = c.mutation
					out.detached = true
				}
			case finishResolve:
				if c.transport.pending == r.command.IntentToken {
					c.transport.pending = 0
					c.transport.advancing = false
					c.transport.pauseIntent = false
				}
			case prepareQueue:
				if r.command.IntentToken != 0 && r.command.IntentToken != c.mutation {
					out.err = queueError("stale_state", "playback intent changed")
					break
				}
				if r.command.Generation != 0 && r.command.Generation != c.generation {
					out.err = queueError("stale_state", "current track changed")
					break
				}
				entry, mode, e := q.prepare(r.ctx, adapter, r.command)
				out.err = e
				if e == nil {
					c.mutation++
					if mode == playback.Idle {
						q.recordNavigation(q.selected, entry.EntryID, r.command.Navigation)
						q.selected = entry.EntryID
						current := entry
						q.current = &current
						q.metadata = media.Metadata{}
						q.outcome = "none"
						q.revision++
						c.generation++
						c.transport = transport{reason: "stopped", seekRevision: c.transport.seekRevision}
						out.selectionOnly = true
						out.queue = q.snapshot(0, 0)
						break
					}
					out.entry = entry
					out.token = c.mutation
					c.transport.pending = c.mutation
					c.transport.pauseIntent = mode == playback.Paused
				}
			case commitQueue:
				validDetached := r.command.target != nil && q.current != nil && *r.command.target == *q.current
				if r.command.Generation != c.mutation || q.index(r.command.EntryID) < 0 && !validDetached {
					if r.command.Descriptor != nil && r.command.Descriptor.Release != nil {
						r.command.Descriptor.Release()
					}
					out.err = queueError("stale_state", "playback intent changed during resolution")
					break
				}
				c.generation++
				c.transport.pending = 0
				c.transport.advancing = false
				entry := Entry{}
				if index := q.index(r.command.EntryID); index >= 0 {
					entry = q.entries[index]
				} else {
					entry = *r.command.target
				}
				pausedLoad := c.transport.pauseIntent && canLoadPaused(adapter)
				out.err = q.playEntry(r.ctx, adapter, entry, *r.command.Descriptor, r.command.Navigation, pausedLoad)
				c.transport.played(out.err)
				if out.err == nil {
					c.transport.direct = nil
					if c.transport.pauseIntent && !pausedLoad {
						out.err = adapter.Pause(r.ctx)
						if out.err != nil {
							q.uncertain(q.selected)
						}
					}
				}
				c.transport.pauseIntent = false
				out.queue = q.snapshot(0, 0)
			case Status:
				out.status, out.err = adapter.Status(r.ctx)
			case QueueAdd, QueueList, QueueRemove, QueuePlay, QueueNext, QueuePrevious, QueueAddMany, QueueMove, QueueClear, QueueConfigure:
				out.queue, out.err = q.execute(r.ctx, adapter, r.command)
			default:
				out.err = &playback.Error{Code: playback.InvalidInput, Message: "unknown playback operation"}
			}
			if (r.command.Operation == Pause || r.command.Operation == Resume || r.command.Operation == Toggle || r.command.Operation == Seek || r.command.Operation == RelativeSeek) && (errors.Is(out.err, context.DeadlineExceeded) || errors.Is(out.err, context.Canceled)) {
				q.uncertain(q.selected)
				c.transport.active = false
				c.transport.reason = "unknown"
			}
			if q.persistence != nil && q.revision != persistedRevision {
				q.persistence.enqueue(q.stored(), false)
				persistedRevision = q.revision
			}
			if c.observed && r.command.Operation != replaceSources {
				if r.command.Operation != adoptInformation && r.command.Operation != prepareQueue && r.command.Operation != finishResolve && !queueMemoryOperation(r.command.Operation) && r.command.Operation != Status {
					var e error
					status, e = adapter.Status(r.ctx)
					if e != nil {
						status = playback.Status{State: playback.Failed}
					}
				}
				if r.command.Operation == Status {
					status = out.status
				}
				c.publish(status, q)
			}
			r.reply <- out
		}
	}
}
func (c *Core) Close() error { c.cancel(); <-c.done; return c.closeErr }

// SourceRevision lets a read/expand workflow bind its later queue mutation to
// the registry it started with, without holding library locks across the actor.
func (c *Core) SourceRevision() uint64 {
	c.sourceMu.RLock()
	defer c.sourceMu.RUnlock()
	return c.sourceRevision
}

// UpdateSources serializes a bounded registry swap with queue mutations.
func (c *Core) UpdateSources(ctx context.Context, sources map[string]source.Resolver, protected []string, install func() error) error {
	copied := make(map[string]source.Resolver, len(sources))
	for id, r := range sources {
		copied[id] = r
	}
	// Keep the built-in local resolver across connector-only reloads.
	c.sourceMu.RLock()
	if r := c.sources["local"]; r != nil {
		copied["local"] = r
	}
	c.sourceMu.RUnlock()
	return c.submit(ctx, Command{Operation: replaceSources, sources: copied, protected: append([]string(nil), protected...), install: install}).err
}
