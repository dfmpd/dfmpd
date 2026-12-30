// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"context"
	"errors"
	"github.com/dfmpd/dfmpd/internal/media"
	"github.com/dfmpd/dfmpd/internal/source"
	"testing"
)

func TestUpdateSourcesProtectsQueue(t *testing.T) {
	ctx := context.Background()
	resolver := resolverFunc(func(context.Context, string) (media.Descriptor, error) { return media.Descriptor{}, nil })
	c := NewWithSources(ctx, &queuePlayer{}, map[string]source.Resolver{"home": resolver, "local": resolver})
	defer c.Close()
	queueCall(t, c, Command{Operation: QueueAdd, Identity: media.Identity{SourceID: "home", ItemID: "track"}})
	installed := false
	e := c.UpdateSources(ctx, map[string]source.Resolver{}, []string{"home"}, func() error { installed = true; return nil })
	queueKind(t, e, "instance_in_use")
	if installed {
		t.Fatal("registry installed despite queue reference")
	}
	if e = c.UpdateSources(ctx, map[string]source.Resolver{"home": resolver, "personal": resolver}, nil, func() error { installed = true; return nil }); e != nil || !installed {
		t.Fatal(e)
	}
	queueCall(t, c, Command{Operation: QueueAdd, Identity: media.Identity{SourceID: "personal", ItemID: "track"}})
	queueCall(t, c, Command{Operation: QueueAdd, Identity: media.Identity{SourceID: "local", ItemID: "track"}})
	if q := queueCall(t, c, Command{Operation: QueueList, Limit: 20}); q.Total != 3 {
		t.Fatal(q.Total)
	}
}
func TestUpdateSourcesInstallFailureAndCancellation(t *testing.T) {
	ctx := context.Background()
	c := New(ctx, &queuePlayer{})
	defer c.Close()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	called := false
	if e := c.UpdateSources(canceled, nil, nil, func() error { called = true; return nil }); e == nil || called {
		t.Fatal("canceled transaction installed")
	}
}

func TestUpdateSourcesAcknowledgesAdmittedTransaction(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := New(context.Background(), &queuePlayer{})
	defer c.Close()
	installed := false
	e := c.UpdateSources(ctx, nil, nil, func() error { installed = true; cancel(); return nil })
	if e != nil || !installed {
		t.Fatalf("installed=%v err=%v", installed, e)
	}
}
func TestUpdateSourcesFailedInstallKeepsResolvers(t *testing.T) {
	c := New(context.Background(), &queuePlayer{})
	defer c.Close()
	failure := errors.New("install rejected")
	resolver := resolverFunc(func(context.Context, string) (media.Descriptor, error) { return media.Descriptor{}, nil })
	if e := c.UpdateSources(context.Background(), map[string]source.Resolver{"personal": resolver}, nil, func() error { return failure }); !errors.Is(e, failure) {
		t.Fatal(e)
	}
	_, e := c.Queue(context.Background(), Command{Operation: QueueAdd, Identity: media.Identity{SourceID: "personal", ItemID: "track"}})
	queueKind(t, e, "source_unavailable")
}
