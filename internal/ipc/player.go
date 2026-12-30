// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"slices"
	"time"

	"github.com/dfmpd/dfmpd-sdk/artwork"
	"github.com/dfmpd/dfmpd-sdk/lyrics"
	"github.com/dfmpd/dfmpd-sdk/media"
	"github.com/dfmpd/dfmpd-sdk/metadata"
	"github.com/dfmpd/dfmpd-sdk/protocol"
	"github.com/dfmpd/dfmpd-sdk/source"
	"github.com/dfmpd/dfmpd/internal/connector"
	"github.com/dfmpd/dfmpd/internal/core"
	"github.com/dfmpd/dfmpd/internal/library"
	coremedia "github.com/dfmpd/dfmpd/internal/media"
)

func handleLibrary(ctx context.Context, c *core.Core, l *library.Library, frame []byte) *response {
	var r struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	var envelope map[string]json.RawMessage
	if json.Unmarshal(frame, &envelope) != nil || envelope == nil {
		return handle(ctx, c, frame)
	}
	if json.Unmarshal(frame, &r) != nil || r.JSONRPC != "2.0" || len(envelope["jsonrpc"]) == 0 || len(envelope["method"]) == 0 || len(r.ID) > 0 && !validID(r.ID) {
		return handle(ctx, c, frame)
	}
	result, handled, e := dispatchLibrary(ctx, c, l, r.Method, r.Params)
	if !handled {
		return handle(ctx, c, frame)
	}
	if len(r.ID) == 0 {
		return nil
	}
	if e != nil {
		return operationError(r.ID, e)
	}
	return &response{JSONRPC: "2.0", ID: r.ID, Result: result}
}
func dispatchLibrary(ctx context.Context, c *core.Core, l *library.Library, method string, params json.RawMessage) (any, bool, error) {
	timeout := 10 * time.Second
	if method == "daemon.reload" || method == "queue.add_collection" {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	invalid := func() (any, bool, error) {
		return nil, true, &protocol.Error{Code: protocol.InvalidInput, Message: "invalid query parameters"}
	}
	subject := func(value *media.Reference) (media.Reference, error) {
		if value != nil {
			if e := value.Validate(); e != nil {
				return media.Reference{}, &protocol.Error{Code: protocol.InvalidInput, Message: "invalid subject"}
			}
			return *value, nil
		}
		s := c.Snapshot()
		if s.Current == nil {
			return media.Reference{}, &protocol.Error{Code: protocol.NotFound, Message: "no current item"}
		}
		return media.Reference{InstanceID: s.Current.Identity.SourceID, Kind: "track", ID: s.Current.Identity.ItemID}, nil
	}
	switch method {
	case "source.import", "queue.import_uri":
		if l == nil {
			return nil, true, &protocol.Error{Code: protocol.Unavailable, Message: "library unavailable"}
		}
		var p struct {
			InstanceID       string  `json:"instance_id"`
			URI              string  `json:"uri"`
			ExpectedRevision *uint64 `json:"expected_revision"`
		}
		if !parameters(params, &p, "instance_id", "uri", "expected_revision") || p.URI == "" || len(p.URI) > 4096 {
			return invalid()
		}
		revision := c.SourceRevision()
		item, e := l.Import(ctx, source.ImportQuery{InstanceID: p.InstanceID, URI: p.URI})
		if e != nil {
			return nil, true, e
		}
		if method == "source.import" {
			return item, true, nil
		}
		v, e := c.Queue(ctx, core.Command{Operation: core.QueueAdd, Identity: coremedia.Identity{SourceID: item.Reference.InstanceID, ItemID: item.Reference.ID}, ExpectedRevision: p.ExpectedRevision, SourceRevision: &revision})
		return v, true, e
	case "source.children":
		if l == nil {
			return nil, true, &protocol.Error{Code: protocol.Unavailable, Message: "library unavailable"}
		}
		type publicBrowse source.BrowseQuery
		q := publicBrowse{Limit: 20}
		if !parameters(params, &q, "instance_id", "collection", "parent", "offset", "limit") {
			return invalid()
		}
		if q.InstanceID == "" {
			q.InstanceID = l.Default()
		}
		validated := source.BrowseQuery(q)
		if validated.Validate() != nil {
			return invalid()
		}
		v, e := l.Browse(ctx, validated)
		return v, true, e
	case "queue.add_collection":
		if l == nil {
			return nil, true, &protocol.Error{Code: protocol.Unavailable, Message: "library unavailable"}
		}
		var p struct {
			Subject          media.Reference `json:"subject"`
			ExpectedRevision *uint64         `json:"expected_revision"`
		}
		if !parameters(params, &p, "subject", "expected_revision") || p.Subject.Validate() != nil || p.Subject.Kind != "album" && p.Subject.Kind != "playlist" {
			return invalid()
		}
		revision := c.SourceRevision()
		identities, e := l.Collection(ctx, p.Subject, core.MaxQueueEntries)
		if e != nil {
			return nil, true, e
		}
		v, e := c.Queue(ctx, core.Command{Operation: core.QueueAddMany, Identities: identities, ExpectedRevision: p.ExpectedRevision, SourceRevision: &revision})
		return v, true, e
	case "daemon.reload":
		if !parameters(params, &struct{}{}) {
			return invalid()
		}
		if l == nil {
			return nil, true, &protocol.Error{Code: protocol.Unavailable, Message: "library unavailable"}
		}
		result, e := l.ReloadConfigured(ctx, c.UpdateSources)
		return result, true, e
	case "source.select":
		var p struct {
			InstanceID string `json:"instance_id"`
		}
		if !parameters(params, &p, "instance_id") || p.InstanceID == "" {
			return invalid()
		}
		if l == nil {
			return nil, true, &protocol.Error{Code: protocol.Unavailable, Message: "library unavailable"}
		}
		e := l.Select(p.InstanceID)
		return struct {
			Selected string `json:"selected"`
		}{l.Default()}, true, e
	case "player.state":
		if !parameters(params, &struct{}{}) {
			return invalid()
		}
		return c.Snapshot(), true, nil
	case "player.start", "player.toggle", "player.seek_relative", "player.set_position", "playback.volume":
		cmd := core.Command{}
		switch method {
		case "player.start", "player.toggle":
			if !parameters(params, &struct{}{}) {
				return invalid()
			}
			cmd.Operation = core.Start
			if method == "player.toggle" {
				cmd.Operation = core.Toggle
			}
		case "playback.volume":
			var p struct {
				Percent *float64 `json:"percent"`
			}
			if !parameters(params, &p, "percent") || p.Percent == nil {
				return invalid()
			}
			cmd.Operation = core.Volume
			cmd.Percent = *p.Percent
		default:
			var p struct {
				Seconds    *float64 `json:"seconds"`
				Generation uint64   `json:"generation"`
				BootID     string   `json:"boot_id"`
			}
			if !parameters(params, &p, "seconds", "generation", "boot_id") || p.Seconds == nil {
				return invalid()
			}
			cmd.Seconds = *p.Seconds
			cmd.Generation = p.Generation
			cmd.BootID = p.BootID
			cmd.Operation = core.Seek
			if method == "player.seek_relative" {
				cmd.Operation = core.RelativeSeek
			}
		}
		_, e := c.Execute(ctx, cmd)
		return struct {
			Accepted bool `json:"accepted"`
		}{e == nil}, true, e
	case "source.list", "connector.list":
		if !parameters(params, &struct{}{}) {
			return invalid()
		}
		if l == nil {
			return []library.Instance{}, true, nil
		}
		if method == "source.list" {
			return l.Sources(), true, nil
		}
		return l.Instances(), true, nil
	case "source.search", "source.browse":
		if l == nil {
			return nil, true, &protocol.Error{Code: protocol.Unavailable, Message: "library unavailable"}
		}
		type publicQuery source.Query
		q := publicQuery{Limit: 20}
		if !parameters(params, &q, "instance_id", "query", "offset", "limit") {
			return invalid()
		}
		if q.InstanceID == "" {
			q.InstanceID = l.Default()
		}
		raw, _ := json.Marshal(q)
		var validated source.Query
		if protocol.Decode(raw, &validated) != nil {
			return invalid()
		}
		v, e := l.Search(ctx, validated)
		return v, true, e
	case "media.metadata", "media.artwork", "media.chapters":
		if l == nil {
			return nil, true, &protocol.Error{Code: protocol.Unavailable, Message: "library unavailable"}
		}
		var p struct {
			Subject *media.Reference `json:"subject"`
			Refresh bool             `json:"refresh"`
		}
		fields := []string{"subject"}
		if method != "media.artwork" {
			fields = append(fields, "refresh")
		}
		if !parameters(params, &p, fields...) {
			return invalid()
		}
		ref, e := subject(p.Subject)
		if e != nil {
			return nil, true, e
		}
		if method == "media.metadata" || method == "media.chapters" {
			snapshot := c.Snapshot()
			var v connector.MetadataObservation
			var e error
			if p.Refresh {
				v, e = l.RefreshMetadata(ctx, ref)
			} else {
				v, e = l.Metadata(ctx, ref)
			}
			if e == nil && snapshot.Current != nil && snapshot.Current.Identity.SourceID == ref.InstanceID && snapshot.Current.Identity.ItemID == ref.ID {
				d := v.Document
				_ = c.AdoptInformation(ctx, snapshot.Current.Identity, snapshot.Generation, snapshot.SourceRevision, v.InformationID, coremedia.Metadata{Title: d.Title, Artists: d.Artists, Album: d.Album, DurationSeconds: d.DurationSeconds})
			}
			if method == "media.chapters" && e == nil {
				state := "unsupported"
				if slices.Contains(v.Document.Evaluated, "chapters") {
					state = "empty"
				}
				if state == "unsupported" {
					for _, provider := range v.Providers {
						if provider.InstanceID != ref.InstanceID && provider.Status != "value" && provider.Status != "unsupported" && provider.Status != "not_found" {
							state = "unavailable"
						}
					}
				}
				if len(v.Document.Chapters) > 0 {
					state = "value"
				}
				return struct {
					State         string             `json:"state"`
					Subject       media.Reference    `json:"subject"`
					InformationID string             `json:"information_id"`
					Chapters      []metadata.Chapter `json:"chapters"`
					Provider      string             `json:"provider_instance,omitempty"`
				}{state, ref, v.InformationID, append([]metadata.Chapter{}, v.Document.Chapters...), v.Fields["chapters"]}, true, nil
			}
			return v, true, e
		}
		v, e := l.Artwork(ctx, ref)
		return v, true, e
	case "artwork.read":
		if l == nil {
			return nil, true, &protocol.Error{Code: protocol.Unavailable, Message: "library unavailable"}
		}
		var p struct {
			InstanceID string `json:"instance_id"`
			ID         string `json:"id"`
			Offset     int64  `json:"offset"`
			Limit      int    `json:"limit"`
		}
		p.Limit = artwork.MaxChunk
		if !parameters(params, &p, "instance_id", "id", "offset", "limit") {
			return invalid()
		}
		q := artwork.Read{ID: p.ID, Offset: p.Offset, Limit: p.Limit}
		raw, _ := json.Marshal(q)
		var checked artwork.Read
		if protocol.Decode(raw, &checked) != nil {
			return invalid()
		}
		v, e := l.ReadArtwork(ctx, p.InstanceID, q)
		return v, true, e
	case "media.lyrics":
		if l == nil {
			return nil, true, &protocol.Error{Code: protocol.Unavailable, Message: "library unavailable"}
		}
		var p struct {
			Subject    *media.Reference `json:"subject"`
			DocumentID string           `json:"document_id"`
			Offset     int              `json:"offset"`
			Limit      int              `json:"limit"`
		}
		p.Limit = lyrics.MaxChunk
		if !parameters(params, &p, "subject", "document_id", "offset", "limit") {
			return invalid()
		}
		ref, e := subject(p.Subject)
		if e != nil {
			return nil, true, e
		}
		q := lyrics.Query{Subject: ref, DocumentID: p.DocumentID, Offset: p.Offset, Limit: p.Limit}
		raw, _ := json.Marshal(q)
		var checked lyrics.Query
		if protocol.Decode(raw, &checked) != nil {
			return invalid()
		}
		v, e := l.Lyrics(ctx, q)
		return v, true, e
	}
	return nil, false, nil
}

// A subscribed connection is dedicated to notifications. Closing it cancels
// only the subscription. Accepted playback on other connections continues.
func serveSubscription(ctx context.Context, conn net.Conn, c *core.Core, frame []byte) bool {
	var r struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if json.Unmarshal(frame, &r) != nil || r.Method != "player.subscribe" {
		return false
	}
	if r.JSONRPC != "2.0" || len(r.ID) == 0 || !validID(r.ID) || !parameters(r.Params, &struct{}{}) {
		_ = writeResponse(conn, failure(r.ID, -32600, "Invalid subscription request"))
		return true
	}
	events, unsubscribe := c.Subscribe()
	defer unsubscribe()
	if writeResponse(conn, &response{JSONRPC: "2.0", ID: r.ID, Result: struct {
		Subscribed bool `json:"subscribed"`
	}{true}}) != nil {
		return true
	}
	_ = conn.SetReadDeadline(time.Time{})
	disconnected := make(chan struct{})
	go func() { defer close(disconnected); var b [1]byte; _, _ = conn.Read(b[:]) }()
	for {
		select {
		case <-ctx.Done():
			return true
		case <-disconnected:
			return true
		case state, ok := <-events:
			if !ok {
				return true
			}
			if writeNotification(conn, state) != nil {
				return true
			}
		}
	}
}
func writeNotification(conn net.Conn, s core.Snapshot) error {
	data, e := json.Marshal(struct {
		JSONRPC string        `json:"jsonrpc"`
		Method  string        `json:"method"`
		Params  core.Snapshot `json:"params"`
	}{"2.0", "player.changed", s})
	if e != nil || len(data)+1 > MaxMessageBytes {
		return errors.New("event exceeds size limit")
	}
	if e := conn.SetWriteDeadline(time.Now().Add(WriteTimeout)); e != nil {
		return e
	}
	data = append(data, '\n')
	for len(data) > 0 {
		n, e := conn.Write(data)
		if e != nil {
			return e
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}
