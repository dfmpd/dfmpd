// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package ipc

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dfmpd/dfmpd/internal/setup"
)

func TestSetupAPIRequiresTrustedBootstrapAndReply(t *testing.T) {
	for _, method := range []string{"setup.status", "setup.describe", "setup.add"} {
		raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": map[string]any{"secrets": map[string]string{"password": "PRIVATE_VALUE"}}})
		out := handleSetup(t.Context(), nil, Services{}, raw)
		if out == nil || out.Error == nil {
			t.Fatal("unavailable setup accepted")
		}
		data, _ := json.Marshal(out)
		if strings.Contains(string(data), "PRIVATE_VALUE") {
			t.Fatal("secret in error")
		}
	}
	// No manager method can run for a mutation notification, even when a manager
	// is present; its invalid path would otherwise cause a filesystem operation.
	manager := setup.New("/must-not-read-or-write", nil, nil)
	if out := handleSetup(t.Context(), nil, Services{Setup: manager}, []byte(`{"jsonrpc":"2.0","method":"setup.add","params":{}}`)); out != nil {
		t.Fatal("notification returned response")
	}
	out := handleSetup(t.Context(), nil, Services{Setup: manager}, []byte(`{"jsonrpc":"2.0","id":1,"method":"setup.add","params":{"executable":"PRIVATE_VALUE"}}`))
	if out == nil || out.Error == nil || out.Error.Code != -32602 {
		t.Fatal("arbitrary setup executable accepted")
	}
}
