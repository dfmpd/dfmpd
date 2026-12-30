// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package ipc

import (
	"context"
	"testing"
)

func TestPlayerInstancesEnvelope(t *testing.T) {
	for _, tc := range []struct {
		input        string
		code         int
		notification bool
	}{
		{`{"jsonrpc":"2.0","id":1,"method":"player.instances"}`, 0, false},
		{`{"jsonrpc":"2.0","id":1,"method":"player.instances","params":{"secret":true}}`, -32602, false},
		{`{"jsonrpc":"1.0","id":1,"method":"player.instances"}`, -32600, false},
		{`[{"jsonrpc":"2.0","id":1,"method":"player.instances"}]`, -32600, false},
		{`{"jsonrpc":"2.0","method":"player.instances"}`, 0, true},
	} {
		out := handlePlayers(context.Background(), nil, nil, nil, []byte(tc.input))
		if tc.notification {
			if out != nil {
				t.Fatal(out)
			}
			continue
		}
		if out == nil {
			t.Fatal("missing response")
		}
		if tc.code == 0 {
			if out.Error != nil {
				t.Fatal(out.Error)
			}
		} else if out.Error == nil || out.Error.Code != tc.code {
			t.Fatal(out)
		}
	}
}
