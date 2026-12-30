// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package i18n

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/dfmpd/dfmpd-sdk/control"
)

func TestLocalePrecedenceAndFallback(t *testing.T) {
	for _, tc := range []struct {
		explicit string
		env      map[string]string
		want     string
		invalid  bool
	}{
		{"", map[string]string{"LANG": "ja_JP.UTF-8"}, "ja", false},
		{"en", map[string]string{"LC_ALL": "ja_JP"}, "en", false},
		{"", map[string]string{"LC_ALL": "C.UTF-8", "LANG": "ja_JP"}, "en", false},
		{"", map[string]string{"LC_MESSAGES": "ja", "LANG": "en_US"}, "ja", false},
		{"", map[string]string{"LANG": "unknown"}, "en", false},
		{"unknown", nil, "en", true},
	} {
		c, e := Resolve(tc.explicit, func(k string) string { return tc.env[k] })
		if c.Language != tc.want || (e != nil) != tc.invalid {
			t.Fatal(tc, c, e)
		}
	}
}

func TestErrorsRetainContracts(t *testing.T) {
	c := Catalog{"ja"}
	if e := c.Error(context.DeadlineExceeded); !errors.Is(e, context.DeadlineExceeded) || !strings.Contains(e.Error(), "実行済み") {
		t.Fatal(e)
	}
	rpc := &control.RPCError{Code: -32001, Data: json.RawMessage(`{"kind":"timed_out"}`)}
	e := c.Error(&QueuedError{Cause: rpc})
	var got *control.RPCError
	if !errors.As(e, &got) || got != rpc || !strings.Contains(e.Error(), "追加は完了") || !strings.Contains(e.Error(), "実行済み") {
		t.Fatal("lost partial/unknown result", e)
	}
	if (Catalog{"en"}).Error(rpc) != rpc {
		t.Fatal("English wire diagnostic changed")
	}
}
