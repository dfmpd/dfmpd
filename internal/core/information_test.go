// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"context"
	"github.com/dfmpd/dfmpd/internal/media"
	"github.com/dfmpd/dfmpd/internal/playback"
	"github.com/dfmpd/dfmpd/internal/source"
	"testing"
)

func TestInformationAdoptionIsGenerationGuardedAndDoesNotReload(t *testing.T) {
	p := &queuePlayer{}
	c := NewObserved(t.Context(), p, map[string]source.Resolver{"test": resolverFunc(func(_ context.Context, id string) (media.Descriptor, error) {
		return media.Descriptor{Location: id}, nil
	})})
	defer c.Close()
	a := queueCall(t, c, Command{Operation: QueueAdd, Identity: media.Identity{SourceID: "test", ItemID: "a"}}).Entries[0]
	b := queueCall(t, c, Command{Operation: QueueAdd, Identity: media.Identity{SourceID: "test", ItemID: "b"}}).Entries[0]
	queueCall(t, c, Command{Operation: QueuePlay, EntryID: a.EntryID})
	before := c.Snapshot()
	if e := c.AdoptInformation(t.Context(), a.Identity, before.Generation, before.SourceRevision, "observation-a", media.Metadata{Title: "adopted"}); e != nil {
		t.Fatal(e)
	}
	after := c.Snapshot()
	if after.Generation != before.Generation || after.InformationRevision != before.InformationRevision+1 || after.Current.Metadata.Title != "adopted" || len(p.inputs) != 1 || after.State != playback.Playing {
		t.Fatal("information changed playback intent")
	}
	if e := c.AdoptInformation(t.Context(), a.Identity, before.Generation, before.SourceRevision, "observation-a", media.Metadata{Title: "adopted"}); e != nil || c.Snapshot().InformationRevision != after.InformationRevision {
		t.Fatal("same observation notified twice")
	}
	queueCall(t, c, Command{Operation: QueuePlay, EntryID: b.EntryID})
	e := c.AdoptInformation(t.Context(), a.Identity, before.Generation, before.SourceRevision, "late-a", media.Metadata{Title: "stale"})
	queueKind(t, e, "stale_state")
	if c.Snapshot().Current.Identity != b.Identity || c.Snapshot().Current.Metadata.Title == "stale" {
		t.Fatal("late adoption corrupted current")
	}
}

func TestInformationObserverDoesNotConsumePublicSubscriberCapacity(t *testing.T) {
	c := NewObserved(t.Context(), &queuePlayer{}, nil)
	defer c.Close()
	for range 1 + 16 {
		events, stop := c.Subscribe()
		defer stop()
		if _, ok := <-events; !ok {
			t.Fatal("internal observer reduced the 16-client subscription capacity")
		}
	}
	events, stop := c.Subscribe()
	defer stop()
	if _, ok := <-events; ok {
		t.Fatal("subscriber cap exceeded")
	}
}
