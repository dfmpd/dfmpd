// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/dfmpd/dfmpd/internal/i18n"
)

func TestSubcommandHelpWorksOffline(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	for _, topic := range []string{"queue", "queue play", "queue list", "queue add", "setup add", "credential set", "player restart", "search", "play album", "artwork save", "lyrics", "watch"} {
		for _, form := range []string{"flag", "short", "help"} {
			t.Run(topic+"/"+form, func(t *testing.T) {
				args := []string{"--lang", "ja"}
				words := strings.Fields(topic)
				if form == "help" {
					args = append(args, "help")
					args = append(args, words...)
				} else {
					args = append(args, words...)
					if form == "short" {
						args = append(args, "-h")
					} else {
						args = append(args, "--help")
					}
				}
				var out, stderr bytes.Buffer
				if e := run(t.Context(), args, &out, &stderr); e != nil {
					t.Fatal("offline help failed", e)
				}
				if !strings.Contains(out.String(), "usage: dfmpc") || !strings.Contains(out.String(), commandHelp[topic].usage) || !strings.Contains(out.String(), "グローバルオプション") || !strings.Contains(out.String(), commandHelp[topic].ja) {
					t.Fatal(out.String())
				}
			})
		}
	}
	for _, args := range [][]string{nil, {"help"}, {"credential"}, {"player"}, {"--json", "queue", "play", "--help"}} {
		var out, stderr bytes.Buffer
		if e := run(t.Context(), args, &out, &stderr); e != nil || out.Len() == 0 {
			t.Fatal("friendly help missing", args, e)
		}
	}
}
func TestEveryCommandHasUsableHelp(t *testing.T) {
	for topic, entry := range commandHelp {
		var out bytes.Buffer
		if entry.usage == "" || entry.en == "" || entry.ja == "" {
			t.Fatal("incomplete help", topic)
		}
		if e := writeCommandHelp(&out, topic, i18n.Catalog{Language: "en"}); e != nil || !strings.Contains(out.String(), entry.en) {
			t.Fatal(topic, e)
		}
	}
	var out bytes.Buffer
	if e := writeCommandHelp(&out, "queue play", i18n.Catalog{Language: "en"}); e != nil || !strings.Contains(out.String(), "first queue entry") {
		t.Fatal(e, out.String())
	}
	if e := writeCommandHelp(errorWriter{errors.New("broken")}, "queue", i18n.Catalog{}); e == nil {
		t.Fatal("help write failure ignored")
	}
}
func TestHelpDoesNotConsumeLiteralFieldValues(t *testing.T) {
	for _, args := range [][]string{{"setup", "add", "library", "--set", "username=--help"}, {"play", "--", "--help"}, {"search", "--", "--help"}} {
		var out bytes.Buffer
		if handled, _ := handleCommandHelp(args, &out, i18n.Catalog{}); handled {
			t.Fatal("literal value treated as help", args)
		}
	}
	var out bytes.Buffer
	if handled, e := handleCommandHelp([]string{"help", "missing"}, &out, i18n.Catalog{}); !handled || e == nil {
		t.Fatal("unknown help topic accepted")
	}
}
