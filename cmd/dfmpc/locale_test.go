// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/dfmpd/dfmpd/internal/core"
	"github.com/dfmpd/dfmpd/internal/i18n"
	"github.com/dfmpd/dfmpd/internal/media"
	"github.com/dfmpd/dfmpd/internal/playback"
)

func TestJapaneseStateKeepsProviderText(t *testing.T) {
	var out bytes.Buffer
	s := core.Snapshot{State: playback.Playing, Current: &core.Current{Metadata: media.Metadata{Title: "Provider Original"}}}
	if e := printStateLocale(&out, s, i18n.Catalog{Language: "ja"}); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(out.String(), "再生中") || !strings.Contains(out.String(), "Provider Original") {
		t.Fatal(out.String())
	}
}

func TestLanguageHelpAndInvalidCommand(t *testing.T) {
	var out, stderr bytes.Buffer
	if e := run(t.Context(), []string{"--lang", "ja", "--help"}, &out, &stderr); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(stderr.String(), "クライアント") {
		t.Fatal("help not localized")
	}
	if e := run(t.Context(), []string{"--lang", "ja", "--socket", "/nonexistent", "invalid-command"}, &out, &stderr); e == nil || !strings.Contains(e.Error(), "コマンド") {
		t.Fatal(e)
	}
}
