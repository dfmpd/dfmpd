// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/dfmpd/dfmpd/internal/media"
)

func queueMemoryOperation(op Operation) bool {
	switch op {
	case QueueAdd, QueueList, QueueRemove, QueueAddMany, QueueMove, QueueClear, QueueConfigure:
		return true
	}
	return false
}

func (q *queueState) repeatMode() string {
	if q.repeat == "" {
		return "off"
	}
	return q.repeat
}

func (q *queueState) validateIdentity(id media.Identity) error {
	if id.SourceID == "" || id.ItemID == "" || len(id.SourceID) > MaxSourceIDBytes || len(id.ItemID) > MaxItemIDBytes || !utf8.ValidString(id.SourceID) || !utf8.ValidString(id.ItemID) {
		return queueError("invalid_input", "invalid or oversized media identity")
	}
	if q.sources[id.SourceID] == nil {
		return queueError("source_unavailable", "source is not configured")
	}
	return nil
}

func (q *queueState) edit(cmd Command) (QueueResult, error) {
	added := []string(nil)
	switch cmd.Operation {
	case QueueAddMany:
		if len(cmd.Identities) == 0 || len(cmd.Identities) > MaxBatchEntries {
			return QueueResult{}, queueError("invalid_input", "batch must contain 1 to 1024 identities")
		}
		if len(q.entries)+len(cmd.Identities) > MaxQueueEntries {
			return QueueResult{}, queueError("queue_full", "queue entry limit reached")
		}
		index := len(q.entries)
		if cmd.BeforeID != "" {
			index = q.index(cmd.BeforeID)
			if index < 0 {
				return QueueResult{}, queueError("not_found", "insertion entry does not exist")
			}
		}
		for _, id := range cmd.Identities {
			if e := q.validateIdentity(id); e != nil {
				return QueueResult{}, e
			}
		}
		entries := make([]Entry, 0, len(cmd.Identities))
		for _, id := range cmd.Identities {
			q.nextID++
			entry := Entry{EntryID: strconv.FormatUint(q.nextID, 10), Identity: id}
			entries = append(entries, entry)
			added = append(added, entry.EntryID)
		}
		q.entries = slices.Insert(q.entries, index, entries...)
		q.insertOrder(entries)
	case QueueMove:
		index := q.index(cmd.EntryID)
		if index < 0 {
			return QueueResult{}, queueError("not_found", "entry does not exist")
		}
		before := len(q.entries)
		if cmd.BeforeID != "" {
			before = q.index(cmd.BeforeID)
			if before < 0 {
				return QueueResult{}, queueError("not_found", "destination does not exist")
			}
		}
		if index == before || index+1 == before {
			return q.snapshot(0, 0), nil
		}
		entry := q.entries[index]
		q.entries = slices.Delete(q.entries, index, index+1)
		if before > index {
			before--
		}
		q.entries = slices.Insert(q.entries, before, entry)
	case QueueClear:
		if q.index(q.attempted) >= 0 {
			return QueueResult{}, queueError("entry_in_use", "uncertain playback attempt still references the queue")
		}
		q.selected = ""
		q.entries = nil
		q.order = nil
		q.history = nil
	case QueueConfigure:
		if cmd.Repeat != nil && *cmd.Repeat != "off" && *cmd.Repeat != "track" && *cmd.Repeat != "queue" {
			return QueueResult{}, queueError("invalid_input", "invalid repeat mode")
		}
		if cmd.Repeat == nil && cmd.Shuffle == nil {
			return q.snapshot(0, 0), nil
		}
		if cmd.Repeat != nil {
			q.repeat = *cmd.Repeat
		}
		if cmd.Shuffle != nil && q.shuffle != *cmd.Shuffle {
			q.shuffle = *cmd.Shuffle
			q.order = nil
			if q.shuffle {
				for _, i := range rand.Perm(len(q.entries)) {
					if q.entries[i].EntryID != q.selected {
						q.order = append(q.order, q.entries[i].EntryID)
					}
				}
				if q.index(q.selected) >= 0 {
					q.order = append([]string{q.selected}, q.order...)
				}
			}
		}
	}
	q.revision++
	out := q.snapshot(0, 0)
	out.AddedEntryIDs = added
	return out, nil
}

func (q *queueState) insertOrder(entries []Entry) {
	if !q.shuffle {
		return
	}
	// New entries join after the current position; the relative order of existing
	// entries stays unchanged. Queue display order is independent of this order.
	start := slices.Index(q.order, q.selected) + 1
	for _, e := range entries {
		index := start + rand.IntN(len(q.order)-start+1)
		q.order = slices.Insert(q.order, index, e.EntryID)
	}
}

func (q *queueState) pruneOrder() {
	q.order = slices.DeleteFunc(q.order, func(id string) bool { return q.index(id) < 0 })
	q.history = slices.DeleteFunc(q.history, func(id string) bool { return q.index(id) < 0 })
}

func (q *queueState) neighbor(op Operation) string {
	if q.index(q.selected) < 0 {
		return ""
	}
	if op == QueuePrevious && len(q.history) > 0 {
		return q.history[len(q.history)-1]
	}
	order := q.order
	if !q.shuffle {
		order = make([]string, len(q.entries))
		for i, e := range q.entries {
			order[i] = e.EntryID
		}
	}
	index := slices.Index(order, q.selected)
	if index < 0 {
		return ""
	}
	if op == QueuePrevious {
		index--
	} else {
		index++
	}
	if index < 0 || index >= len(order) {
		if q.repeatMode() != "queue" || len(order) == 0 {
			return ""
		}
		index = (index + len(order)) % len(order)
	}
	return order[index]
}

func (q *queueState) recordNavigation(previous, current string, op Operation) {
	if op == QueuePrevious && len(q.history) > 0 && q.history[len(q.history)-1] == current {
		q.history = q.history[:len(q.history)-1]
	} else if previous != "" && previous != current && q.index(previous) >= 0 {
		q.history = append(q.history, previous)
		if len(q.history) > MaxQueueEntries {
			q.history = append([]string(nil), q.history[len(q.history)-MaxQueueEntries:]...)
		}
	}
}

func (q *queueState) autoNext() string {
	if q.index(q.selected) < 0 {
		return ""
	}
	if q.repeatMode() == "track" {
		return q.selected
	}
	return q.neighbor(QueueNext)
}
