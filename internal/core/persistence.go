// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/dfmpd/dfmpd/internal/filelock"
)

const maxStateFile = 16 * 1024 * 1024

type PersistenceStatus struct {
	SavedRevision uint64 `json:"saved_revision"`
	Pending       bool   `json:"pending"`
	Error         string `json:"error,omitempty"`
}
type storedQueue struct {
	Version  int      `json:"version"`
	Entries  []Entry  `json:"entries"`
	Current  *Entry   `json:"current,omitempty"`
	Selected string   `json:"selected_entry_id,omitempty"`
	NextID   uint64   `json:"next_id"`
	Revision uint64   `json:"revision"`
	Repeat   string   `json:"repeat"`
	Shuffle  bool     `json:"shuffle"`
	Order    []string `json:"order,omitempty"`
	History  []string `json:"history,omitempty"`
}
type queuePersistence struct {
	path          string
	lock          *os.File
	updates       chan storedQueue
	done          chan struct{}
	mu            sync.Mutex
	saved, latest uint64
	err           error
}

func validStoredIdentity(e Entry, next uint64) bool {
	id, err := strconv.ParseUint(e.EntryID, 10, 64)
	return err == nil && id > 0 && id <= next && strconv.FormatUint(id, 10) == e.EntryID && e.Identity.SourceID != "" && e.Identity.ItemID != "" && len(e.Identity.SourceID) <= MaxSourceIDBytes && len(e.Identity.ItemID) <= MaxItemIDBytes && utf8.ValidString(e.Identity.SourceID) && utf8.ValidString(e.Identity.ItemID)
}
func (v storedQueue) validate() error {
	invalid := errors.New("invalid persisted queue")
	if v.Version != 1 || v.NextID > math.MaxUint64-MaxQueueEntries || v.Revision == math.MaxUint64 || len(v.Entries) > MaxQueueEntries || len(v.History) > MaxQueueEntries || (v.Repeat != "off" && v.Repeat != "track" && v.Repeat != "queue") {
		return invalid
	}
	ids := map[string]bool{}
	for _, e := range v.Entries {
		if !validStoredIdentity(e, v.NextID) || ids[e.EntryID] {
			return invalid
		}
		ids[e.EntryID] = true
	}
	if v.Selected != "" && (!ids[v.Selected] || v.Current == nil || v.Current.EntryID != v.Selected) {
		return invalid
	}
	if v.Current != nil {
		if !validStoredIdentity(*v.Current, v.NextID) {
			return invalid
		}
		if ids[v.Current.EntryID] {
			if v.Selected != v.Current.EntryID {
				return invalid
			}
			for _, e := range v.Entries {
				if e.EntryID == v.Current.EntryID && e != *v.Current {
					return invalid
				}
			}
		}
	}
	if v.Shuffle {
		if len(v.Order) != len(v.Entries) {
			return invalid
		}
		seen := map[string]bool{}
		for _, id := range v.Order {
			if !ids[id] || seen[id] {
				return invalid
			}
			seen[id] = true
		}
	} else if len(v.Order) != 0 {
		return invalid
	}
	for _, id := range v.History {
		if !ids[id] {
			return invalid
		}
	}
	return nil
}

func secureStateFile(path string) error {
	info, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || !ok || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
		return errors.New("queue state must be an owned regular 0600 file")
	}
	return nil
}

func openPersistence(path string) (q *queueState, err error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("queue state path must be absolute")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode().Perm() != 0700 || !ok || stat.Uid != uint32(os.Geteuid()) {
		return nil, errors.New("queue state directory must be owned with mode 0700")
	}
	lock, err := filelock.Acquire(path + ".lock")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			lock.Close()
		}
	}()
	if err := secureStateFile(path); err != nil {
		return nil, err
	}
	v := storedQueue{Version: 1, Repeat: "off"}
	f, err := os.Open(path)
	if err == nil {
		defer f.Close()
		data, e := io.ReadAll(io.LimitReader(f, maxStateFile+1))
		if e != nil {
			return nil, e
		}
		if len(data) > maxStateFile {
			return nil, errors.New("queue state exceeds size limit")
		}
		d := json.NewDecoder(bytes.NewReader(data))
		d.DisallowUnknownFields()
		if d.Decode(&v) != nil || d.Decode(new(any)) != io.EOF || v.validate() != nil {
			return nil, errors.New("invalid persisted queue; file preserved")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	p := &queuePersistence{path: path, lock: lock, updates: make(chan storedQueue, 1), done: make(chan struct{}), saved: v.Revision, latest: v.Revision}
	q = &queueState{entries: v.Entries, current: v.Current, selected: v.Selected, nextID: v.NextID, revision: v.Revision, repeat: v.Repeat, shuffle: v.Shuffle, order: v.Order, history: v.History, outcome: "none", persistence: p}
	go p.run()
	return q, nil
}

func (q *queueState) stored() storedQueue {
	v := storedQueue{Version: 1, Entries: slices.Clone(q.entries), Selected: q.selected, NextID: q.nextID, Revision: q.revision, Repeat: q.repeatMode(), Shuffle: q.shuffle, Order: slices.Clone(q.order), History: slices.Clone(q.history)}
	if q.current != nil {
		current := *q.current
		v.Current = &current
	}
	return v
}

// Only the Core actor produces updates. Slow disk I/O cannot block playback;
// a bounded slot coalesces snapshots and exposes pending durability explicitly.
func (p *queuePersistence) enqueue(v storedQueue, force bool) {
	p.mu.Lock()
	changed := v.Revision != p.latest
	p.latest = v.Revision
	p.mu.Unlock()
	if !changed && !force {
		return
	}
	select {
	case p.updates <- v:
		return
	default:
	}
	select {
	case <-p.updates:
	default:
	}
	p.updates <- v
}
func (p *queuePersistence) status() PersistenceStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := PersistenceStatus{SavedRevision: p.saved, Pending: p.latest != p.saved}
	if p.err != nil {
		s.Error = "write_failed"
	}
	return s
}
func (p *queuePersistence) run() {
	defer close(p.done)
	defer p.lock.Close()
	for v := range p.updates {
		err := p.write(v)
		p.mu.Lock()
		p.err = err
		if err == nil {
			p.saved = v.Revision
		}
		p.mu.Unlock()
	}
}
func (p *queuePersistence) write(v storedQueue) (err error) {
	if err := secureStateFile(p.path); err != nil {
		return err
	}
	data, err := json.Marshal(v)
	if err != nil || len(data) > maxStateFile {
		return errors.New("queue serialization failed")
	}
	f, err := os.CreateTemp(filepath.Dir(p.path), ".dfmpd-queue-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), p.path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(p.path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
func (p *queuePersistence) close() error {
	close(p.updates)
	select {
	case <-p.done:
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.err != nil {
			return errors.New("queue persistence failed")
		}
		return nil
	case <-time.After(3 * time.Second):
		return errors.New("queue persistence flush deadline exceeded")
	}
}
