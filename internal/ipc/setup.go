// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package ipc

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/dfmpd/dfmpd-sdk/protocol"
	"github.com/dfmpd/dfmpd/internal/core"
	"github.com/dfmpd/dfmpd/internal/setup"
)

func handleSetup(ctx context.Context, c *core.Core, s Services, frame []byte) *response {
	var r struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if json.Unmarshal(frame, &r) != nil || r.JSONRPC != "2.0" || len(r.ID) > 0 && !validID(r.ID) || (!strings.HasPrefix(r.Method, "setup.") && (r.Method != "daemon.reload" || s.Setup == nil)) {
		return handleCredentials(ctx, c, s, frame)
	}
	// Setup mutations require a reply ID. Reject notifications before any action.
	if len(r.ID) == 0 && r.Method != "daemon.reload" {
		return nil
	}
	if s.Setup == nil {
		return operationError(r.ID, &protocol.Error{Code: protocol.Unsupported, Message: "setup unavailable without trusted bootstrap"})
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var value any
	var err error
	invalid := func() *response { return failure(r.ID, -32602, "Invalid params") }
	switch r.Method {
	case "setup.status":
		if !parameters(r.Params, &struct{}{}) {
			return invalid()
		}
		value, err = s.Setup.Status(ctx)
	case "setup.describe":
		var p struct {
			ImplementationID string `json:"implementation_id"`
		}
		if !parameters(r.Params, &p, "implementation_id") {
			return invalid()
		}
		value, err = s.Setup.Describe(ctx, p.ImplementationID)
	case "setup.add":
		var p setup.Add
		if !parameters(r.Params, &p, "revision", "implementation_id", "instance_id", "form_id", "settings", "secrets", "default", "metadata_providers") {
			return invalid()
		}
		v, e := s.Setup.Apply(ctx, p)
		value, err = v, e
		// Preserve safe recovery details if rollback itself failed. Never return inputs.
		if v.CleanupPending {
			err = nil
		}
	case "daemon.reload":
		if !parameters(r.Params, &struct{}{}) {
			return invalid()
		}
		reload, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		value, err = s.Setup.Reload(reload)
	default:
		return failure(r.ID, -32601, "Method not found")
	}
	if len(r.ID) == 0 {
		return nil
	}
	if err != nil {
		return operationError(r.ID, err)
	}
	return &response{JSONRPC: "2.0", ID: r.ID, Result: value}
}
