// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package ipc

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestRecoverOwnedStaleSocket(t *testing.T) {
	runtime := runtimeDir(t)
	dir := filepath.Join(runtime, "dfmpd")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "control.sock")
	old, e := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if e != nil {
		t.Fatal(e)
	}
	old.SetUnlinkOnClose(false)
	old.Close()
	s, e := ListenRecover(runtime)
	if e != nil {
		t.Fatal(e)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Lstat(path); !os.IsNotExist(e) {
		t.Fatal("new socket not cleaned up", e)
	}
	s, e = ListenRecover(runtime)
	if e != nil {
		t.Fatal("lock not released", e)
	}
	s.Close()
}

func TestRecoveryPreservesFilesAndActiveLegacySocket(t *testing.T) {
	for _, kind := range []string{"file", "symlink", "active"} {
		t.Run(kind, func(t *testing.T) {
			runtime := runtimeDir(t)
			dir := filepath.Join(runtime, "dfmpd")
			os.Mkdir(dir, 0700)
			path := filepath.Join(dir, "control.sock")
			switch kind {
			case "file":
				os.WriteFile(path, []byte("preserve"), 0600)
			case "symlink":
				os.Symlink("missing", path)
			case "active":
				l, e := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
				if e != nil {
					t.Fatal(e)
				}
				defer l.Close()
			}
			before, e := os.Lstat(path)
			if e != nil {
				t.Fatal(e)
			}
			if _, e := ListenRecover(runtime); e == nil {
				t.Fatal("unsafe recovery accepted")
			}
			after, e := os.Lstat(path)
			if e != nil || !os.SameFile(before, after) {
				t.Fatal("existing IPC path changed")
			}
		})
	}
}

func TestRuntimeLockCannotBeSymlink(t *testing.T) {
	runtime := runtimeDir(t)
	dir := filepath.Join(runtime, "dfmpd")
	os.Mkdir(dir, 0700)
	target := filepath.Join(runtime, "target")
	os.WriteFile(target, []byte("preserve"), 0600)
	os.Symlink(target, filepath.Join(dir, "daemon.lock"))
	if _, e := ListenRecover(runtime); e == nil {
		t.Fatal("symlink lock accepted")
	}
	b, e := os.ReadFile(target)
	if e != nil || string(b) != "preserve" {
		t.Fatal("target modified")
	}
}
