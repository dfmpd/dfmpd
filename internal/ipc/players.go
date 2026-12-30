// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/dfmpd/dfmpd-sdk/protocol"
	"github.com/dfmpd/dfmpd/internal/core"
	"github.com/dfmpd/dfmpd/internal/library"
	"github.com/dfmpd/dfmpd/internal/playerprocess"
	"os"
	"time"
)

func handlePlayers(ctx context.Context, c *core.Core, l *library.Library, players *playerprocess.Group, frame []byte) *response {
	var r struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if json.Unmarshal(frame, &r) != nil || r.JSONRPC != "2.0" || (r.Method != "player.instances" && r.Method != "player.restart") || len(r.ID) > 0 && !validID(r.ID) {
		return handleLibrary(ctx, c, l, frame)
	}
	if r.Method == "player.restart" {
		var p struct {
			InstanceID string `json:"instance_id"`
		}
		var out *response
		if !parameters(r.Params, &p, "instance_id") || p.InstanceID == "" {
			out = failure(r.ID, -32602, "instance_id is required")
		} else if players == nil {
			out = operationError(r.ID, &protocol.Error{Code: protocol.Unavailable, Message: "Player management unavailable"})
		} else {
			call, cancel := context.WithTimeout(ctx, 8*time.Second)
			e := players.Restart(call, p.InstanceID)
			cancel()
			if e != nil {
				if errors.Is(e, os.ErrNotExist) {
					e = &protocol.Error{Code: protocol.NotFound, Message: "Player not configured"}
				} else if !errors.Is(e, context.Canceled) && !errors.Is(e, context.DeadlineExceeded) {
					e = &protocol.Error{Code: protocol.Unavailable, Message: "Player restart failed"}
				}
				out = operationError(r.ID, e)
			} else {
				out = &response{JSONRPC: "2.0", ID: r.ID, Result: struct {
					Accepted bool `json:"accepted"`
				}{true}}
			}
		}
		if len(r.ID) == 0 {
			return nil
		}
		return out
	}
	if len(r.ID) == 0 {
		return nil
	}
	if !parameters(r.Params, &struct{}{}) {
		return failure(r.ID, -32602, "Invalid params")
	}
	result := []playerprocess.Status{}
	if players != nil {
		result = players.List()
	}
	return &response{JSONRPC: "2.0", ID: r.ID, Result: result}
}
