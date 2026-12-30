// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"path/filepath"
	"testing"
)

func TestStateLocation(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_STATE_HOME", root)
	if p, e := DefaultState(); e != nil || p != filepath.Join(root, "dfmpd/queue.json") {
		t.Fatal(p, e)
	}
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", root)
	if p, e := DefaultState(); e != nil || p != filepath.Join(root, ".local/state/dfmpd/queue.json") {
		t.Fatal(p, e)
	}
	t.Setenv("XDG_STATE_HOME", "relative")
	if _, e := DefaultState(); e == nil {
		t.Fatal("relative state home accepted")
	}
}
