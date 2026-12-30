// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package ipc

import (
	"context"
	"encoding/json"
	"github.com/dfmpd/dfmpd/internal/core"
	"github.com/dfmpd/dfmpd/internal/credentials"
	"time"
)

// There is deliberately no credential-read method on the public socket.
func handleCredentials(ctx context.Context, c *core.Core, s Services, frame []byte) *response {
	var r struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if json.Unmarshal(frame, &r) != nil || r.JSONRPC != "2.0" || len(r.ID) > 0 && !validID(r.ID) || (r.Method != "credentials.status" && r.Method != "credentials.write" && r.Method != "credentials.delete") {
		return handlePlayers(ctx, c, s.Library, s.Players, frame)
	}
	var p struct {
		InstanceID string `json:"instance_id"`
		Ref        string `json:"ref"`
		Value      string `json:"value"`
	}
	fields := []string{"instance_id", "ref"}
	if r.Method == "credentials.write" {
		fields = append(fields, "value")
	}
	var out *response
	ref := credentials.Reference{}
	if !parameters(r.Params, &p, fields...) {
		out = failure(r.ID, -32602, "Invalid params")
	} else {
		ref = credentials.Reference{InstanceID: p.InstanceID, ID: p.Ref}
		var e error
		var result any
		if e = ref.Validate(); e == nil {
			if s.Credentials == nil {
				e = &credentials.Error{Code: credentials.Unavailable}
			} else {
				call, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				switch r.Method {
				case "credentials.status":
					result, e = s.Credentials.Status(call, ref)
				case "credentials.write":
					e = s.Credentials.Write(call, ref, p.Value)
					result = map[string]bool{"stored": true, "reload_required": true}
				case "credentials.delete":
					e = s.Credentials.Delete(call, ref)
					result = map[string]bool{"deleted": true, "reload_required": true}
				}
			}
		}
		if e != nil {
			out = operationError(r.ID, e)
		} else {
			out = &response{JSONRPC: "2.0", ID: r.ID, Result: result}
		}
	}
	if len(r.ID) == 0 {
		return nil
	}
	return out
}
