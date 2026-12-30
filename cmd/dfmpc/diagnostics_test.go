// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"
	"time"
)

func TestDoctorHealthReport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ipc")
	listener, e := net.Listen("unix", path)
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	done := make(chan error, 1)
	go func() {
		for range 3 {
			conn, e := listener.Accept()
			if e != nil {
				done <- e
				return
			}
			conn.SetDeadline(time.Now().Add(5 * time.Second))
			line, e := bufio.NewReader(conn).ReadBytes('\n')
			if e != nil {
				conn.Close()
				done <- e
				return
			}
			var r struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			if e = json.Unmarshal(line, &r); e != nil {
				conn.Close()
				done <- e
				return
			}
			var result any = map[string]bool{"player": true}
			switch r.Method {
			case "player.state":
				result = map[string]any{"state": "idle", "observed_at": time.Now()}
			case "connector.list":
				result = []map[string]bool{{"healthy": true}, {"healthy": true}}
			}
			e = json.NewEncoder(conn).Encode(map[string]any{"jsonrpc": "2.0", "id": r.ID, "result": result})
			conn.Close()
			if e != nil {
				done <- e
				return
			}
		}
		done <- nil
	}()
	var out bytes.Buffer
	if e = doctor(t.Context(), path, &out, true); e != nil {
		t.Fatal(e)
	}
	if e = <-done; e != nil {
		t.Fatal(e)
	}
	var report struct {
		Connected bool `json:"connected"`
		Healthy   int  `json:"healthy_connectors"`
	}
	if e = json.Unmarshal(out.Bytes(), &report); e != nil || !report.Connected || report.Healthy != 2 {
		t.Fatal("incorrect health report", e)
	}
}
