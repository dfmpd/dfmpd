// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dfmpd/dfmpd/internal/ipc"
)

func TestQueuePlayWithoutIDStartsFirstWithRevision(t *testing.T) {
	for _, mode := range []string{"human", "json", "empty", "conflict", "disconnect", "cancel", "read-error", "explicit-id"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "queue.sock")
			listener, e := net.Listen("unix", path)
			if e != nil {
				t.Fatal(e)
			}
			defer listener.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			// The server keeps counting requests until the caller finishes. Cancellation
			// closes Accept, so a spurious third call cannot be hidden or block the test.
			stop := context.AfterFunc(ctx, func() { listener.Close() })
			defer stop()
			done := make(chan []string, 1)
			go func() {
				methods := []string{}
				defer func() { done <- methods }()
				for {
					conn, e := listener.Accept()
					if e != nil {
						return
					}
					conn.SetDeadline(time.Now().Add(5 * time.Second))
					var req struct {
						ID     json.RawMessage            `json:"id"`
						Method string                     `json:"method"`
						Params map[string]json.RawMessage `json:"params"`
					}
					e = json.NewDecoder(conn).Decode(&req)
					if e != nil {
						conn.Close()
						return
					}
					methods = append(methods, req.Method)
					var result any
					var rpcErr any
					switch req.Method {
					case "queue.list":
						if string(req.Params["offset"]) != "0" || string(req.Params["limit"]) != "1" {
							t.Error("implicit play did not query the first entry")
						}
						total := 3
						entries := []any{map[string]any{"entry_id": "8", "identity": map[string]string{"source_id": "home", "item_id": "first"}}}
						if mode == "empty" {
							total = 0
							entries = []any{}
						}
						result = map[string]any{"entries": entries, "total": total, "revision": 42, "selected_entry_id": "10", "repeat": "queue", "shuffle": true}
						if mode == "read-error" {
							rpcErr = map[string]any{"code": -32020, "message": "unavailable", "data": map[string]string{"kind": "unavailable"}}
						}
					case "queue.play":
						var id string
						json.Unmarshal(req.Params["entry_id"], &id)
						if mode == "explicit-id" {
							if id != "10" || req.Params["expected_revision"] != nil {
								t.Error("explicit ID behavior changed")
							}
						} else if id != "8" || string(req.Params["expected_revision"]) != "42" {
							t.Error("wrong first entry or missing revision guard")
						}
						result = map[string]any{"entries": []any{}, "total": 3, "selected_entry_id": id, "outcome": "accepted", "repeat": "queue", "shuffle": true}
						if mode == "conflict" {
							rpcErr = map[string]any{"code": -32010, "message": "queue changed", "data": map[string]string{"kind": "revision_conflict"}}
						}
						if mode == "cancel" {
							cancel()
							conn.Close()
							continue
						}
						if mode == "disconnect" {
							conn.Close()
							continue
						} // Accepted/read interruption: never retry the mutation.
					default:
						t.Error("unexpected mutation", req.Method)
						conn.Close()
						return
					}
					response := map[string]any{"jsonrpc": "2.0", "id": req.ID}
					if rpcErr != nil {
						response["error"] = rpcErr
					} else {
						response["result"] = result
					}
					_ = json.NewEncoder(conn).Encode(response)
					conn.Close()
				}
			}()
			args := []string{"--socket", path, "--lang", "en"}
			if mode == "json" {
				args = append(args, "--json")
			}
			args = append(args, "queue", "play")
			if mode == "explicit-id" {
				args = append(args, "10")
			}
			var out, stderr bytes.Buffer
			e = run(ctx, args, &out, &stderr)
			cancel()
			methods := <-done
			expected := []string{"queue.list", "queue.play"}
			if mode == "empty" || mode == "read-error" {
				expected = []string{"queue.list"}
			}
			if mode == "explicit-id" {
				expected = []string{"queue.play"}
			}
			if strings.Join(methods, ",") != strings.Join(expected, ",") {
				t.Fatal("request sequence changed or retried", methods)
			}
			switch mode {
			case "empty":
				if e == nil || !strings.Contains(e.Error(), "queue is empty") || out.Len() != 0 {
					t.Fatal("empty queue not explained", e)
				}
			case "conflict":
				var rpc *ipc.RPCError
				if !errors.As(e, &rpc) || !bytes.Contains(rpc.Data, []byte("revision_conflict")) {
					t.Fatal("conflict contract changed", e)
				}
			case "cancel":
				if !errors.Is(e, context.Canceled) || out.Len() != 0 {
					t.Fatal("cancel after accepted request reported success or changed error", e)
				}
			case "disconnect":
				if e == nil || out.Len() != 0 {
					t.Fatal("transport failure reported success")
				}
			case "read-error":
				if e == nil || out.Len() != 0 {
					t.Fatal("read failure reported success")
				}
			default:
				if e != nil {
					t.Fatal(e)
				}
				if json.Valid(out.Bytes()) != (mode == "json") {
					t.Fatal("wrong output mode", out.String())
				}
				if mode != "explicit-id" && !strings.Contains(out.String(), "8") {
					t.Fatal("first selection missing")
				}
			}
		})
	}
}

func TestBareQueueListsInsteadOfMutating(t *testing.T) {
	method, params, e := command([]string{"queue"})
	if e != nil || method != "queue.list" {
		t.Fatal(method, e)
	}
	raw, _ := json.Marshal(params)
	if !bytes.Contains(raw, []byte(`"offset":0`)) || !bytes.Contains(raw, []byte(`"limit":20`)) {
		t.Fatal(string(raw))
	}
	// Incomplete destructive commands remain invalid, never inferred.
	for _, args := range [][]string{{"queue", "remove"}, {"queue", "move"}, {"queue", "add"}} {
		if _, _, e := command(args); e == nil {
			t.Fatal("destructive target guessed", args)
		}
	}
}
