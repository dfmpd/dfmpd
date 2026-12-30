// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dfmpd/dfmpd/internal/i18n"
)

func TestHumanResultsAndJSONContract(t *testing.T) {
	cases := []struct {
		name, method, raw string
		contains          []string
	}{
		{"accepted", "playback.pause", `{"accepted":true}`, []string{"Request accepted."}},
		{"search", "source.search", `{"items":[{"reference":{"instance_id":"home","kind":"track","id":"song-42"},"metadata":{"title":"テスト曲","artists":["Fixture Artist"],"album":"Fixture Album","duration_seconds":183.25}}],"offset":0,"next_offset":1}`, []string{"song-42", "テスト曲", "Fixture Artist", "Fixture Album", "3:03.25", "Next page: --offset 1"}},
		{"queue", "queue.list", `{"entries":[{"entry_id":"2","identity":{"source_id":"home","item_id":"same-song"}},{"entry_id":"3","identity":{"source_id":"home","item_id":"same-song"}}],"total":2,"offset":0,"next_offset":null,"selected_entry_id":"2","attempted_entry_id":"3","outcome":"unknown","repeat":"queue","shuffle":false}`, []string{"same-song", "Selected entry: 2", "Attempted entry: 3", "outcome unknown", "Operation outcome: unknown", "Shuffle: no"}},
		{"instances", "connector.list", `[{"id":"home","name":"fixture","selected":true,"healthy":false,"categories":{},"configured_categories":{"source":1,"metadata":1},"error":"unavailable"}]`, []string{"home", "fixture", "metadata, source", "unavailable", "selected"}},
		{"players", "player.instances", `[{"instance_id":"desktop","state":"running"}]`, []string{"desktop", "running"}},
		{"metadata", "media.metadata", `{"document":{"subject":{"instance_id":"home","kind":"track","id":"track"},"title":"Fixture Title","artists":["Fixture Artist"],"album":"Fixture Album","credits":[{"name":"Fixture Person","role":"vocal"}]},"provider_instance":"home"}`, []string{"Metadata:", "Title: Fixture Title", "Artists: Fixture Artist", "Fixture Person", "Provider: home"}},
		{"chapters", "media.chapters", `{"state":"value","subject":{"instance_id":"home","kind":"track","id":"track"},"chapters":[{"start_seconds":0,"end_seconds":65.5,"title":"Part A"},{"start_seconds":65.5,"title":"Part B"}]}`, []string{"0:00", "1:05.5", "Part A", "Part B"}},
		{"lyrics", "media.lyrics", `{"subject":{"instance_id":"home","kind":"track","id":"track"},"layers":[{"kind":"main","language":"en","synced":true,"offset_ms":0,"lines":[{"value":"fixture line","start":1234}]},{"kind":"translation","language":"ja","synced":false,"lines":[{"value":"翻訳テスト"}]}]}`, []string{"Kind: main", "Language: en", "[0:01.234] fixture line", "translation", "翻訳テスト"}},
		{"setup", "setup.add", `{"instance_id":"home","saved":true,"applied":false,"cleanup_pending":true,"recovery":"run dfmpc reload"}`, []string{"Instance: home", "Saved: yes", "Applied: no", "Cleanup pending: yes", "Recovery: run dfmpc reload"}},
		{"credential", "credentials.status", `{"configured":false,"locked":true,"backend":"secret-service"}`, []string{"Configured: no", "Locked: yes", "Backend: secret-service"}},
		{"extensions", "daemon.info", `{"api_version":1,"future_extension":{"enabled":false,"large":9007199254740993}}`, []string{"Future extension:", "Enabled: no", "Large: 9007199254740993"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := json.RawMessage(tc.raw)
			var human, machine bytes.Buffer
			if e := writeResult(&human, tc.method, raw, false, i18n.Catalog{Language: "en"}); e != nil {
				t.Fatal(e)
			}
			if json.Valid(human.Bytes()) {
				t.Fatal("default output is JSON")
			}
			for _, text := range tc.contains {
				if !strings.Contains(human.String(), text) {
					t.Fatalf("missing %q in %q", text, human.String())
				}
			}
			if e := writeResult(&machine, tc.method, raw, true, i18n.Catalog{Language: "ja"}); e != nil {
				t.Fatal(e)
			}
			var expected, actual any
			decode := func(data []byte, target *any) {
				d := json.NewDecoder(bytes.NewReader(data))
				d.UseNumber()
				if e := d.Decode(target); e != nil {
					t.Fatal(e)
				}
			}
			decode([]byte(tc.raw), &expected)
			decode(machine.Bytes(), &actual)
			if !reflect.DeepEqual(expected, actual) || strings.Count(machine.String(), "\n") != 1 {
				t.Fatal("JSON contract changed")
			}
		})
	}
}
func TestHumanOutputIsSafeLocalizedAndDeterministic(t *testing.T) {
	raw := json.RawMessage(`{"saved":true,"applied":false,"recovery":"inspect","extra\u001b[31m":"unsafe\n\t\u001b[31m"}`)
	var first, second bytes.Buffer
	for _, out := range []*bytes.Buffer{&first, &second} {
		if e := writeResult(out, "setup.add", raw, false, i18n.Catalog{Language: "ja"}); e != nil {
			t.Fatal(e)
		}
	}
	if first.String() != second.String() || !strings.Contains(first.String(), "設定保存: はい") || !strings.Contains(first.String(), "稼働環境への反映: いいえ") {
		t.Fatal("nondeterministic or unlocalized result")
	}
	if strings.ContainsAny(first.String(), "\x1b\t") {
		t.Fatal("terminal control injection")
	}
	var state bytes.Buffer
	e := writeResult(&state, "player.changed", json.RawMessage(`{"state":"playing","observed_at":"2026-12-30T12:34:56Z","position_seconds":1.5,"duration_seconds":120,"current":{"entry_id":"1","identity":{"source_id":"home","item_id":"id"},"metadata":{"title":"title\nforged\u001b[31m"}}}`), false, i18n.Catalog{Language: "ja"})
	if e != nil || !strings.Contains(state.String(), "再生中") || !strings.Contains(state.String(), `title\nforged\u001b[31m`) || strings.Count(state.String(), "\n") != 1 {
		t.Fatal("unsafe or unreadable watch", e, state.String())
	}
}
func TestEmptyAndWriterFailure(t *testing.T) {
	for _, tc := range []struct{ method, raw string }{{"source.search", `{"items":[],"offset":0,"next_offset":null}`}, {"queue.list", `{"entries":[],"total":0}`}, {"source.list", `[]`}, {"media.lyrics", `{"layers":[]}`}, {"media.chapters", `{"state":"unsupported","chapters":[]}`}} {
		var out bytes.Buffer
		if e := writeResult(&out, tc.method, json.RawMessage(tc.raw), false, i18n.Catalog{Language: "en"}); e != nil || !strings.Contains(out.String(), "(none)") {
			t.Fatal("empty result unclear", e, out.String())
		}
	}
	failure := errors.New("broken pipe")
	for _, machine := range []bool{false, true} {
		if e := writeResult(errorWriter{failure}, "playback.pause", map[string]bool{"accepted": true}, machine, i18n.Catalog{}); !errors.Is(e, failure) {
			t.Fatal("write error hidden", e)
		}
	}
	if e := writeResult(shortWriter{}, "playback.pause", map[string]bool{"accepted": true}, false, i18n.Catalog{}); !errors.Is(e, io.ErrShortWrite) {
		t.Fatal("short write hidden", e)
	}
}

type errorWriter struct{ err error }

func (w errorWriter) Write([]byte) (int, error) { return 0, w.err }

type shortWriter struct{}

func (shortWriter) Write([]byte) (int, error) { return 0, nil }

// Run real command dispatch through a mock Unix server: formatting must not
// add requests for metadata, mutate a queue again or retry successful operations.
func TestCLIFormatsDefaultAndPreservesExplicitJSON(t *testing.T) {
	for _, tc := range []struct {
		args        []string
		method, raw string
	}{
		{[]string{"search", "home", "fixture"}, "source.search", `{"items":[],"offset":0,"next_offset":null}`},
		{[]string{"queue"}, "queue.list", `{"entries":[],"total":0}`},
		{[]string{"queue", "list"}, "queue.list", `{"entries":[],"total":0}`},
		{[]string{"pause"}, "playback.pause", `{"accepted":true}`},
		{[]string{"info"}, "daemon.info", `{"api_version":1,"subscriptions":true}`},
		{[]string{"credential", "status", "home", "test-ref"}, "credentials.status", `{"configured":false,"locked":false,"backend":"fixture"}`},
	} {
		for _, machine := range []bool{false, true} {
			t.Run(strings.Join(tc.args, "-")+strconvBool(machine), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "cli.sock")
				listener, e := net.Listen("unix", path)
				if e != nil {
					t.Fatal(e)
				}
				defer listener.Close()
				done := make(chan error, 1)
				go func() {
					conn, e := listener.Accept()
					if e != nil {
						done <- e
						return
					}
					defer conn.Close()
					conn.SetDeadline(time.Now().Add(5 * time.Second))
					var request struct {
						ID     json.RawMessage `json:"id"`
						Method string          `json:"method"`
					}
					e = json.NewDecoder(bufio.NewReader(conn)).Decode(&request)
					if e == nil && request.Method != tc.method {
						e = errors.New("unexpected extra or changed RPC")
					}
					if e == nil {
						e = json.NewEncoder(conn).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": json.RawMessage(tc.raw)})
					}
					done <- e
				}()
				args := []string{"--socket", path, "--lang", "en"}
				if machine {
					args = append(args, "--json")
				}
				args = append(args, tc.args...)
				var out, stderr bytes.Buffer
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				if e := run(ctx, args, &out, &stderr); e != nil {
					t.Fatal(e)
				}
				if e := <-done; e != nil {
					t.Fatal(e)
				}
				if json.Valid(out.Bytes()) != machine {
					t.Fatalf("wrong output mode: %s", out.String())
				}
			})
		}
	}
}
func strconvBool(v bool) string {
	if v {
		return "-json"
	}
	return "-human"
}

func TestWatchUsesHumanSummaryUnlessJSONIsExplicit(t *testing.T) {
	for _, machine := range []bool{false, true} {
		t.Run(strconvBool(machine), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "watch.sock")
			listener, e := net.Listen("unix", path)
			if e != nil {
				t.Fatal(e)
			}
			defer listener.Close()
			state := json.RawMessage(`{"state":"idle","observed_at":"2026-12-30T12:34:56Z","outcome":"none"}`)
			done := make(chan error, 1)
			go func() {
				conn, e := listener.Accept()
				if e != nil {
					done <- e
					return
				}
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(5 * time.Second))
				var req struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				e = json.NewDecoder(conn).Decode(&req)
				if e == nil && req.Method != "player.subscribe" {
					e = errors.New("unexpected watch method")
				}
				if e == nil {
					e = json.NewEncoder(conn).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]bool{"subscribed": true}})
				}
				if e == nil {
					e = json.NewEncoder(conn).Encode(map[string]any{"jsonrpc": "2.0", "method": "player.changed", "params": state})
				}
				done <- e
			}()
			args := []string{"--socket", path, "--lang", "en"}
			if machine {
				args = append(args, "--json")
			}
			args = append(args, "watch")
			var out, stderr bytes.Buffer
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if e := run(ctx, args, &out, &stderr); !errors.Is(e, io.EOF) {
				t.Fatal("stream close was not reported", e)
			}
			if e := <-done; e != nil {
				t.Fatal(e)
			}
			if json.Valid(out.Bytes()) != machine || strings.Count(out.String(), "\n") != 1 {
				t.Fatal("wrong watch presentation", out.String())
			}
			if !machine && !strings.Contains(out.String(), "12:34:56  idle") {
				t.Fatal("watch summary missing")
			}
		})
	}
}
