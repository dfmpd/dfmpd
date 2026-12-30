// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package ipc

import (
	"context"
	"encoding/json"

	"github.com/dfmpd/dfmpd/internal/core"
	"github.com/dfmpd/dfmpd/internal/media"
)

func dispatchQueue(ctx context.Context, c *core.Core, id json.RawMessage, method string, params json.RawMessage) *response {
	// Leave room for at least one maximum-sized identity after JSON escaping.
	if len(id) > 1024 {
		return failure(nil, -32600, "Queue request ID exceeds 1024 bytes")
	}
	command := core.Command{Operation: core.Operation(method)}
	switch method {
	case "queue.add_many":
		var p struct {
			Identities       []json.RawMessage `json:"identities"`
			BeforeID         string            `json:"before_id"`
			ExpectedRevision *uint64           `json:"expected_revision"`
		}
		if !parameters(params, &p, "identities", "before_id", "expected_revision") {
			return failure(id, -32602, "Invalid params")
		}
		for _, raw := range p.Identities {
			var identity media.Identity
			if !parameters(raw, &identity, "source_id", "item_id") {
				return failure(id, -32602, "Invalid identity")
			}
			command.Identities = append(command.Identities, identity)
		}
		command.BeforeID, command.ExpectedRevision = p.BeforeID, p.ExpectedRevision
	case "queue.move":
		var p struct {
			EntryID          string  `json:"entry_id"`
			BeforeID         string  `json:"before_id"`
			ExpectedRevision *uint64 `json:"expected_revision"`
		}
		if !parameters(params, &p, "entry_id", "before_id", "expected_revision") || p.EntryID == "" {
			return failure(id, -32602, "entry_id is required")
		}
		command.EntryID, command.BeforeID, command.ExpectedRevision = p.EntryID, p.BeforeID, p.ExpectedRevision
	case "queue.configure":
		var p struct {
			Repeat           *string `json:"repeat"`
			Shuffle          *bool   `json:"shuffle"`
			ExpectedRevision *uint64 `json:"expected_revision"`
		}
		if !parameters(params, &p, "repeat", "shuffle", "expected_revision") {
			return failure(id, -32602, "Invalid params")
		}
		command.Repeat, command.Shuffle, command.ExpectedRevision = p.Repeat, p.Shuffle, p.ExpectedRevision
	case "queue.clear":
		var p struct {
			ExpectedRevision *uint64 `json:"expected_revision"`
		}
		if !parameters(params, &p, "expected_revision") {
			return failure(id, -32602, "Invalid params")
		}
		command.ExpectedRevision = p.ExpectedRevision
	case "queue.add":
		var p struct {
			Identity         json.RawMessage `json:"identity"`
			ExpectedRevision *uint64         `json:"expected_revision"`
		}
		if !parameters(params, &p, "identity", "expected_revision") {
			return failure(id, -32602, "Invalid params")
		}
		var identity media.Identity
		if !parameters(p.Identity, &identity, "source_id", "item_id") {
			return failure(id, -32602, "Invalid identity")
		}
		command.Identity = identity
		command.ExpectedRevision = p.ExpectedRevision
	case "queue.list":
		var p struct {
			Offset           int     `json:"offset"`
			Limit            *int    `json:"limit"`
			ExpectedRevision *uint64 `json:"expected_revision"`
		}
		if !parameters(params, &p, "offset", "limit", "expected_revision") {
			return failure(id, -32602, "Invalid params")
		}
		command.Offset, command.Limit = p.Offset, core.DefaultPageLimit
		command.ExpectedRevision = p.ExpectedRevision
		if p.Limit != nil {
			command.Limit = *p.Limit
		}
	case "queue.remove", "queue.play":
		var p struct {
			EntryID          string  `json:"entry_id"`
			ExpectedRevision *uint64 `json:"expected_revision"`
		}
		if !parameters(params, &p, "entry_id", "expected_revision") || p.EntryID == "" {
			return failure(id, -32602, "entry_id is required")
		}
		command.EntryID = p.EntryID
		command.ExpectedRevision = p.ExpectedRevision
	case "queue.next", "queue.previous":
		var p struct {
			ExpectedRevision *uint64 `json:"expected_revision"`
		}
		if !parameters(params, &p, "expected_revision") {
			return failure(id, -32602, "Invalid params")
		}
		command.ExpectedRevision = p.ExpectedRevision
	default:
		return failure(id, -32601, "Method not found")
	}
	page, err := c.Queue(ctx, command)
	if err != nil {
		return operationError(id, err)
	}
	out := &response{JSONRPC: "2.0", ID: id, Result: page}
	if method == "queue.list" {
		// limit is a maximum, not a promise: shorten a page to fit the wire budget.
		for {
			data, err := json.Marshal(out)
			if err != nil {
				return failure(id, -32603, "Internal error")
			}
			if len(data)+1 <= MaxMessageBytes {
				break
			}
			if len(page.Entries) <= 1 {
				return failure(id, -32603, "Queue entry exceeds response budget")
			}
			page.Entries = page.Entries[:len(page.Entries)-1]
			next := page.Offset + len(page.Entries)
			page.NextOffset = &next
			out.Result = page
		}
	}
	return out
}
