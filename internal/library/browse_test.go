// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package library

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	ref "github.com/dfmpd/dfmpd-sdk/media"
	"github.com/dfmpd/dfmpd-sdk/metadata"
	"github.com/dfmpd/dfmpd-sdk/protocol"
	"github.com/dfmpd/dfmpd-sdk/source"
	"github.com/dfmpd/dfmpd/internal/connector"
)

func TestBrowseHelper(t *testing.T) {
	if len(os.Args) < 2 || os.Args[len(os.Args)-1] != "--browse-helper" {
		return
	}
	e := protocol.Serve(context.Background(), os.Stdin, os.Stdout, "browse-fixture", func(context.Context, json.RawMessage) (*protocol.Backend, error) {
		return &protocol.Backend{Categories: map[string]protocol.Capability{"source": {Version: 1, Operations: []string{"children"}}}, Handlers: map[string]protocol.Handler{
			"source.children": func(ctx context.Context, raw json.RawMessage) (any, error) {
				var q source.BrowseQuery
				if e := json.Unmarshal(raw, &q); e != nil {
					return nil, e
				}
				if q.Parent.ID == "fail" && q.Offset > 0 {
					return nil, &protocol.Error{Code: protocol.Unavailable, Message: "second page failed"}
				}
				page := source.Page{Offset: q.Offset, Items: []source.Item{}}
				count := 2
				if q.Offset > 0 {
					count = 1
				} else {
					next := 2
					page.NextOffset = &next
				}
				for range count {
					r := ref.Reference{InstanceID: q.InstanceID, Kind: "track", ID: "duplicate"}
					page.Items = append(page.Items, source.Item{Reference: r, Metadata: metadata.Document{Subject: r}})
				}
				return page, nil
			},
		}}, nil
	})
	if e != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestCollectionBoundedAndNoPartialResult(t *testing.T) {
	l, e := Open(t.Context(), []connector.Options{{Executable: os.Args[0], Args: []string{"-test.run=^TestBrowseHelper$", "--", "--browse-helper"}, ExpectedName: "browse-fixture", InstanceID: "home", Settings: json.RawMessage(`{}`), Required: map[string]int{"source": 1}}})
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	parent := ref.Reference{InstanceID: "home", Kind: "playlist", ID: "good"}
	items, e := l.Collection(t.Context(), parent, 10)
	if e != nil || len(items) != 3 || items[0] != items[1] || items[0].SourceID != "home" {
		t.Fatal(items, e)
	}
	items, e = l.Collection(t.Context(), parent, 2)
	if e == nil || items != nil {
		t.Fatal("oversized collection returned partial items")
	}
	parent.ID = "fail"
	items, e = l.Collection(t.Context(), parent, 10)
	if e == nil || items != nil {
		t.Fatal("failed page returned partial items")
	}
}
