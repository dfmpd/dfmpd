// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/dfmpd/dfmpd/internal/media"
	"github.com/dfmpd/dfmpd/internal/playback"
	"github.com/dfmpd/dfmpd/internal/source"
)

func editCore(t *testing.T) *Core {
	t.Helper()
	c := NewWithSources(t.Context(), &queuePlayer{}, map[string]source.Resolver{"test": resolverFunc(nil)})
	t.Cleanup(func() { c.Close() })
	return c
}

func TestDetachedCurrentKeepsPlaybackAndSourceProtection(t *testing.T) {
	releases := 0
	p := &queuePlayer{}
	c := NewObserved(t.Context(), p, map[string]source.Resolver{"test": resolverFunc(func(context.Context, string) (media.Descriptor, error) {
		return media.Descriptor{Location: "private", Release: func() { releases++ }}, nil
	})})
	defer c.Close()
	id := queueCall(t, c, Command{Operation: QueueAdd, Identity: media.Identity{SourceID: "test", ItemID: "one"}}).Entries[0].EntryID
	queueCall(t, c, Command{Operation: QueuePlay, EntryID: id})
	queueCall(t, c, Command{Operation: QueueClear})
	s := c.Snapshot()
	if p.state.State != playback.Playing || releases != 0 || s.Current == nil || s.Current.EntryID != "" || s.Current.Identity.ItemID != "one" || s.Controls.CanNext || s.Controls.CanPrevious {
		t.Fatal("clear changed current playback", s, releases)
	}
	if e := c.UpdateSources(t.Context(), nil, []string{"test"}, func() error { return nil }); e == nil {
		t.Fatal("detached source replaced")
	}
	if _, e := c.Execute(t.Context(), Command{Operation: Stop}); e != nil {
		t.Fatal(e)
	}
	if releases != 1 {
		t.Fatal("delivery not released on stop", releases)
	}
	if _, e := c.Execute(t.Context(), Command{Operation: Start}); e != nil {
		t.Fatal("detached current cannot restart", e)
	}
	if len(p.inputs) != 2 || c.Snapshot().Current == nil {
		t.Fatal("detached restart failed")
	}
}

func TestPausedAndStoppedNavigation(t *testing.T) {
	p := &queuePlayer{}
	resolves := 0
	c := NewObserved(t.Context(), p, map[string]source.Resolver{"test": resolverFunc(func(context.Context, string) (media.Descriptor, error) {
		resolves++
		return media.Descriptor{Location: "private"}, nil
	})})
	defer c.Close()
	batch := queueCall(t, c, Command{Operation: QueueAddMany, Identities: []media.Identity{{SourceID: "test", ItemID: "one"}, {SourceID: "test", ItemID: "two"}}})
	queueCall(t, c, Command{Operation: QueuePlay, EntryID: batch.AddedEntryIDs[0]})
	c.Execute(t.Context(), Command{Operation: Pause})
	queueCall(t, c, Command{Operation: QueueNext})
	if p.state.State != playback.Paused || c.Snapshot().Current.EntryID != batch.AddedEntryIDs[1] {
		t.Fatal("paused navigation resumed")
	}
	c.Execute(t.Context(), Command{Operation: Stop})
	queueCall(t, c, Command{Operation: QueuePrevious})
	if resolves != 2 || p.state.State != playback.Idle || c.Snapshot().Current.EntryID != batch.AddedEntryIDs[0] || c.Snapshot().SessionActive {
		t.Fatal("stopped navigation played input")
	}
}

func TestQueueBatchAtomicityAndRevision(t *testing.T) {
	c := editCore(t)
	ids := []media.Identity{{SourceID: "test", ItemID: "one"}, {SourceID: "test", ItemID: "one"}}
	out := queueCall(t, c, Command{Operation: QueueAddMany, Identities: ids})
	if out.Total != 2 || len(out.AddedEntryIDs) != 2 || out.AddedEntryIDs[0] == out.AddedEntryIDs[1] {
		t.Fatal(out)
	}
	revision := out.Revision
	_, e := c.Queue(t.Context(), Command{Operation: QueueAddMany, Identities: []media.Identity{ids[0], {SourceID: "missing", ItemID: "two"}}})
	queueKind(t, e, "source_unavailable")
	page := queueCall(t, c, Command{Operation: QueueList, Limit: 100})
	if page.Total != 2 || page.Revision != revision {
		t.Fatal("partial batch", page)
	}
	before := page.Entries[0].EntryID
	out = queueCall(t, c, Command{Operation: QueueAddMany, Identities: ids[:1], BeforeID: before, ExpectedRevision: &revision})
	page = queueCall(t, c, Command{Operation: QueueList, Limit: 100})
	if page.Entries[0].EntryID != out.AddedEntryIDs[0] {
		t.Fatal("insertion order", page)
	}
	_, e = c.Queue(t.Context(), Command{Operation: QueueList, Limit: 100, ExpectedRevision: &revision})
	queueKind(t, e, "revision_conflict")
	queueCall(t, c, Command{Operation: QueueMove, EntryID: page.Entries[0].EntryID})
	page = queueCall(t, c, Command{Operation: QueueList, Limit: 100})
	if page.Entries[2].EntryID != out.AddedEntryIDs[0] {
		t.Fatal("move order", page)
	}
	page = queueCall(t, c, Command{Operation: QueueClear})
	if page.Total != 0 {
		t.Fatal(page)
	}
	newEntry := queueCall(t, c, Command{Operation: QueueAdd, Identity: ids[0]}).Entries[0].EntryID
	if slices.Contains(out.AddedEntryIDs, newEntry) {
		t.Fatal("reused entry ID")
	}
}

func TestQueueConcurrentCompareAndSwap(t *testing.T) {
	c := editCore(t)
	revision := uint64(0)
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := c.Queue(t.Context(), Command{Operation: QueueAddMany, ExpectedRevision: &revision, Identities: []media.Identity{{SourceID: "test", ItemID: "one"}}})
			results <- e
		}()
	}
	wg.Wait()
	close(results)
	success, conflict := 0, 0
	for e := range results {
		if e == nil {
			success++
		} else {
			var q *QueueError
			if !errors.As(e, &q) || q.Kind != "revision_conflict" {
				t.Fatal(e)
			}
			conflict++
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatal(success, conflict)
	}
}

func TestCollectionCannotCommitAcrossAccountReload(t *testing.T) {
	c := editCore(t)
	revision := c.SourceRevision()
	if e := c.UpdateSources(t.Context(), map[string]source.Resolver{"test": resolverFunc(nil)}, nil, func() error { return nil }); e != nil {
		t.Fatal(e)
	}
	_, e := c.Queue(t.Context(), Command{Operation: QueueAddMany, Identities: []media.Identity{{SourceID: "test", ItemID: "old-account-item"}}, SourceRevision: &revision})
	queueKind(t, e, "stale_state")
	if page := queueCall(t, c, Command{Operation: QueueList, Limit: 10}); page.Total != 0 {
		t.Fatal("old account collection was committed")
	}
}

func TestQueueModesHistoryAndAtomicValidation(t *testing.T) {
	q := queueState{entries: []Entry{{EntryID: "1"}, {EntryID: "2"}, {EntryID: "3"}}, selected: "1"}
	track := "track"
	if _, e := q.edit(Command{Operation: QueueConfigure, Repeat: &track}); e != nil {
		t.Fatal(e)
	}
	if q.autoNext() != "1" || q.neighbor(QueueNext) != "2" {
		t.Fatal("track repeat changed Next")
	}
	queue := "queue"
	q.edit(Command{Operation: QueueConfigure, Repeat: &queue})
	q.selected = "3"
	if q.autoNext() != "1" {
		t.Fatal("queue did not wrap")
	}
	on := true
	q.edit(Command{Operation: QueueConfigure, Shuffle: &on})
	if len(q.order) != 3 || q.order[0] != "3" {
		t.Fatal("shuffle changed current", q.order)
	}
	order := append([]string(nil), q.order...)
	slices.Sort(order)
	if !reflect.DeepEqual(order, []string{"1", "2", "3"}) {
		t.Fatal("invalid permutation", order)
	}
	q.insertOrder([]Entry{{EntryID: "4"}})
	if q.order[0] != "3" || len(q.order) != 4 {
		t.Fatal("insert revisited current", q.order)
	}
	q.history = []string{"2", "1"}
	if q.neighbor(QueuePrevious) != "1" {
		t.Fatal("Previous ignored actual history")
	}
	q.recordNavigation("3", "1", QueuePrevious)
	if !reflect.DeepEqual(q.history, []string{"2"}) {
		t.Fatal(q.history)
	}
	bad := "invalid"
	off := false
	revision := q.revision
	if _, e := q.edit(Command{Operation: QueueConfigure, Repeat: &bad, Shuffle: &off}); e == nil || !q.shuffle || q.revision != revision {
		t.Fatal("partial configure")
	}
}

func TestNavigationDoesNotTreatLoadingIdleAsStopped(t *testing.T) {
	q := queueState{entries: []Entry{{EntryID: "1"}, {EntryID: "2"}}, selected: "1"}
	p := &queuePlayer{state: playback.Status{State: playback.Loading, Idle: true}}
	_, mode, e := q.prepare(t.Context(), p, Command{Navigation: QueueNext})
	queueKind(t, e, "unsupported_state")
	if mode == playback.Idle || q.selected != "1" || len(p.inputs) != 0 {
		t.Fatal("loading navigation was treated as stopped")
	}
}
