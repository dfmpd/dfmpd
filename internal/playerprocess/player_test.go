// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package playerprocess

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dfmpd/dfmpd/internal/config"
)

func TestPlayerHelper(t *testing.T) {
	path := os.Getenv("DFMPD_PLAYER_TEST_PEER")
	if path == "" {
		return
	}
	c, e := net.Dial("unix", path)
	if e != nil {
		os.Exit(3)
	}
	defer c.Close()
	io.WriteString(c, os.Getenv("DFMPD_SOCKET")+"\n")
	var command [1]byte
	_, _ = io.ReadFull(c, command[:])
	if command[0] == 'x' {
		os.Exit(7)
	}
	os.Exit(0)
}

func TestPlayerLifecycle(t *testing.T) {
	for _, crash := range []bool{false, true} {
		t.Run(map[bool]string{false: "shutdown", true: "crash"}[crash], func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "peer")
			listener, e := net.Listen("unix", path)
			if e != nil {
				t.Fatal(e)
			}
			defer listener.Close()
			t.Setenv("DFMPD_PLAYER_TEST_PEER", path)
			g := Start([]config.Player{{ID: "mpris", Command: config.Command{Executable: os.Args[0], Args: []string{"-test.run=^TestPlayerHelper$"}}}}, "/private/daemon.sock")
			defer g.Close()
			listener.(*net.UnixListener).SetDeadline(time.Now().Add(5 * time.Second))
			conn, e := listener.Accept()
			if e != nil {
				t.Fatal(e)
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(5 * time.Second))
			line, e := bufio.NewReader(conn).ReadString('\n')
			if e != nil || line != "/private/daemon.sock\n" {
				t.Fatalf("socket routing: %q %v", line, e)
			}
			if got := g.List(); len(got) != 1 || got[0].State != "running" {
				t.Fatal(got)
			}
			if crash {
				if _, e := conn.Write([]byte{'x'}); e != nil {
					t.Fatal(e)
				}
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				select {
				case <-g.children[0].done:
				case <-ctx.Done():
					t.Fatal("crashed Player not reaped")
				}
				if got := g.List()[0].State; got != "exited" {
					t.Fatal(got)
				}
			}
			if e := g.Close(); e != nil {
				t.Fatal(e)
			}
			if e := g.Close(); e != nil {
				t.Fatal(e)
			}
			if got := g.List()[0].State; got != "stopped" {
				t.Fatal(got)
			}
		})
	}
}

func TestStartFailureDoesNotLoseStatus(t *testing.T) {
	g := Start([]config.Player{{ID: "missing", Command: config.Command{Executable: "/nonexistent/dfmpd-player"}}}, "/ipc")
	if got := g.List(); len(got) != 1 || got[0].State != "start_failed" {
		t.Fatal(got)
	}
	if e := g.Close(); e != nil {
		t.Fatal(e)
	}
}

func TestExplicitPlayerRestartAndClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "peer")
	listener, e := net.Listen("unix", path)
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	t.Setenv("DFMPD_PLAYER_TEST_PEER", path)
	listener.(*net.UnixListener).SetDeadline(time.Now().Add(8 * time.Second))
	g := Start([]config.Player{{ID: "mpris", Command: config.Command{Executable: os.Args[0], Args: []string{"-test.run=^TestPlayerHelper$"}}}}, "/ipc")
	defer g.Close()
	first, e := listener.Accept()
	if e != nil {
		t.Fatal(e)
	}
	defer first.Close()
	first.SetDeadline(time.Now().Add(8 * time.Second))
	if _, e := bufio.NewReader(first).ReadString('\n'); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	if e := g.Restart(ctx, "mpris"); e != nil {
		t.Fatal(e)
	}
	second, e := listener.Accept()
	if e != nil {
		t.Fatal(e)
	}
	defer second.Close()
	second.SetDeadline(time.Now().Add(8 * time.Second))
	if _, e := bufio.NewReader(second).ReadString('\n'); e != nil {
		t.Fatal(e)
	}
	var b [1]byte
	if _, e := first.Read(b[:]); e == nil {
		t.Fatal("old Player remained connected")
	}
	if e := g.Restart(ctx, "missing"); !errors.Is(e, os.ErrNotExist) {
		t.Fatal(e)
	}
	if e := g.Close(); e != nil {
		t.Fatal(e)
	}
	if e := g.Restart(ctx, "mpris"); e == nil {
		t.Fatal("closed group restarted")
	}
}
