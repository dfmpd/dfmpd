// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package ipc

import (
	"context"
	"encoding/json"
	"github.com/dfmpd/dfmpd-sdk/control"
)

type RPCError = control.RPCError

func Call(ctx context.Context, socket, method string, params, result any) error {
	return control.Call(ctx, socket, method, params, result)
}
func Watch(ctx context.Context, socket string, consume func(json.RawMessage) error) error {
	return control.Watch(ctx, socket, consume)
}
