// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package ipc

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/dfmpd/dfmpd/internal/filelock"
)

// Socket owns only the socket inode it created, not the runtime directory.
type Socket struct {
	*net.UnixListener
	path string
	info os.FileInfo
	lock *os.File
	once sync.Once
	err  error
}

func privateDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode().Perm() != 0700 || !ok || stat.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("runtime directory must be a real directory owned by this user with mode 0700: %s", path)
	}
	return nil
}

// Listen requires an explicit valid XDG runtime directory. Existing paths are
// never unlinked to make startup succeed, including stale sockets.
func Listen(runtimeDir string) (*Socket, error) {
	return listen(runtimeDir, false)
}

// ListenRecover additionally permits recovery of a dead, same-user socket only
// under an exclusive runtime lock. Files, symlinks and active listeners survive.
func ListenRecover(runtimeDir string) (*Socket, error) { return listen(runtimeDir, true) }

func listen(runtimeDir string, recoverStale bool) (_ *Socket, err error) {
	if !filepath.IsAbs(runtimeDir) {
		return nil, errors.New("XDG_RUNTIME_DIR must be an absolute path")
	}
	if err := privateDirectory(runtimeDir); err != nil {
		return nil, err
	}
	dir := filepath.Join(runtimeDir, "dfmpd")
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	if err := privateDirectory(dir); err != nil {
		return nil, err
	}
	lock, err := filelock.Acquire(filepath.Join(dir, "daemon.lock"))
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = lock.Close()
		}
	}()
	path := filepath.Join(dir, "control.sock")
	if info, e := os.Lstat(path); e == nil {
		if !recoverStale {
			return nil, fmt.Errorf("socket path already exists; refusing to remove it: %s", path)
		}
		if e := recoverSocket(path, info); e != nil {
			return nil, e
		}
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	listener.SetUnlinkOnClose(false)
	info, err := os.Lstat(path)
	if err != nil {
		listener.Close()
		return nil, err
	}
	s := &Socket{UnixListener: listener, path: path, info: info, lock: lock}
	if err := os.Chmod(path, 0600); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}
func (s *Socket) Path() string { return s.path }
func (s *Socket) Close() error {
	s.once.Do(func() {
		defer func() {
			if s.lock != nil {
				s.err = errors.Join(s.err, s.lock.Close())
			}
		}()
		err := s.UnixListener.Close()
		if err != nil && !errors.Is(err, net.ErrClosed) {
			s.err = err
		}
		info, err := os.Lstat(s.path)
		if os.IsNotExist(err) {
			return
		}
		if err != nil {
			s.err = errors.Join(s.err, err)
			return
		}
		if !os.SameFile(s.info, info) {
			s.err = errors.Join(s.err, errors.New("socket path was replaced; refusing to remove it"))
			return
		}
		s.err = errors.Join(s.err, os.Remove(s.path))
	})
	return s.err
}

func recoverSocket(path string, before os.FileInfo) error {
	stat, ok := before.Sys().(*syscall.Stat_t)
	if before.Mode()&os.ModeSocket == 0 || !ok || stat.Uid != uint32(os.Geteuid()) {
		return errors.New("existing IPC path is not an owned Unix socket")
	}
	conn, e := net.DialTimeout("unix", path, 250*time.Millisecond)
	if e == nil {
		conn.Close()
		return errors.New("an active listener owns the IPC socket")
	}
	if !errors.Is(e, syscall.ECONNREFUSED) {
		return errors.New("cannot confirm stale socket; refusing recovery")
	}
	after, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !os.SameFile(before, after) {
		return errors.New("IPC socket changed during recovery")
	}
	return os.Remove(path)
}
