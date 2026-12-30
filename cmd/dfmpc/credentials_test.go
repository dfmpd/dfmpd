// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"github.com/dfmpd/dfmpd/internal/credentials"
	"strings"
	"testing"
)

func TestReadSecret(t *testing.T) {
	for _, s := range []string{" spaces ", " spaces \n", " spaces \r\n"} {
		v, e := readSecret(strings.NewReader(s))
		if e != nil || v != " spaces " {
			t.Fatal("whitespace contract")
		}
	}
	for _, s := range []string{"", "\n", strings.Repeat("x", credentials.MaxSecret+1), string([]byte{255})} {
		if _, e := readSecret(strings.NewReader(s)); e == nil {
			t.Fatal("invalid secret accepted")
		}
	}
}
