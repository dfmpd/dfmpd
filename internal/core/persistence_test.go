// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dfmpd/dfmpd/internal/media"
	"github.com/dfmpd/dfmpd/internal/playback"
	"github.com/dfmpd/dfmpd/internal/source"
)

func TestQueuePersistenceRestoresStoppedIdentities(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "queue.json")
	resolvers := map[string]source.Resolver{"test": resolverFunc(func(context.Context, string) (media.Descriptor, error) {
		return media.Descriptor{Location: "NEVER_PERSIST_DELIVERY"}, nil
	})}
	c, e := NewPersistent(t.Context(), &queuePlayer{}, resolvers, path)
	if e != nil {
		t.Fatal(e)
	}
	batch := queueCall(t, c, Command{Operation: QueueAddMany, Identities: []media.Identity{{SourceID: "test", ItemID: "one"}, {SourceID: "test", ItemID: "one"}}})
	queueCall(t, c, Command{Operation: QueuePlay, EntryID: batch.AddedEntryIDs[0]})
	repeat := "queue"
	shuffle := true
	queueCall(t, c, Command{Operation: QueueConfigure, Repeat: &repeat, Shuffle: &shuffle})
	if _, e := NewPersistent(t.Context(), &queuePlayer{}, resolvers, path); e == nil {
		t.Fatal("two state writers accepted")
	}
	if e := c.Close(); e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(data), "NEVER_PERSIST_DELIVERY") || strings.Contains(string(data), "location") {
		t.Fatal("private descriptor persisted")
	}
	p := &queuePlayer{state: playback.Status{State: playback.Idle, Idle: true}}
	c, e = NewPersistent(t.Context(), p, resolvers, path)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	page := queueCall(t, c, Command{Operation: QueueList, Limit: 10})
	if page.Total != 2 || page.Repeat != "queue" || !page.Shuffle || page.Entries[0].EntryID != batch.AddedEntryIDs[0] || len(p.inputs) != 0 || c.Snapshot().SessionActive || c.Snapshot().State != playback.Idle {
		t.Fatal("restore replayed or lost queue", page)
	}
	if _, e := c.Execute(t.Context(), Command{Operation: Start}); e != nil {
		t.Fatal(e)
	}
	if len(p.inputs) != 1 {
		t.Fatal("restored selection cannot start")
	}
}

func TestPersistenceDoesNotOverwriteInvalidOrLinkedState(t *testing.T) {
	for _, kind := range []string{"corrupt", "symlink", "public-mode"} {
		t.Run(kind, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "state")
			if e := os.Mkdir(dir, 0700); e != nil {
				t.Fatal(e)
			}
			path := filepath.Join(dir, "queue.json")
			data := []byte("invalid fixture")
			switch kind {
			case "corrupt":
				os.WriteFile(path, data, 0600)
			case "public-mode":
				os.WriteFile(path, data, 0644)
			case "symlink":
				target := filepath.Join(dir, "target")
				os.WriteFile(target, data, 0600)
				os.Symlink(target, path)
			}
			if _, e := openPersistence(path); e == nil {
				t.Fatal("invalid state accepted")
			}
			after, e := os.ReadFile(path)
			if e != nil || string(after) != string(data) {
				t.Fatal("invalid state modified")
			}
		})
	}
}

func TestDetachedCurrentPersistsWithoutQueue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "queue.json")
	resolvers := map[string]source.Resolver{"test": resolverFunc(func(context.Context, string) (media.Descriptor, error) {
		return media.Descriptor{Location: "private"}, nil
	})}
	c, e := NewPersistent(t.Context(), &queuePlayer{}, resolvers, path)
	if e != nil {
		t.Fatal(e)
	}
	id := queueCall(t, c, Command{Operation: QueueAdd, Identity: media.Identity{SourceID: "test", ItemID: "one"}}).Entries[0].EntryID
	queueCall(t, c, Command{Operation: QueuePlay, EntryID: id})
	queueCall(t, c, Command{Operation: QueueClear})
	if e := c.Close(); e != nil {
		t.Fatal(e)
	}
	c, e = NewPersistent(t.Context(), &queuePlayer{}, resolvers, path)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	if page := queueCall(t, c, Command{Operation: QueueList, Limit: 10}); page.Total != 0 {
		t.Fatal(page)
	}
	if s := c.Snapshot(); s.Current == nil || s.Current.EntryID != "" || s.Current.Identity.ItemID != "one" || s.SessionActive {
		t.Fatal("detached current lost", s)
	}
}
