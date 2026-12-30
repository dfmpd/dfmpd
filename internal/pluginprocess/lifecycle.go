// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package pluginprocess owns Linux child/group cleanup independently of RPC categories.
package pluginprocess

import (
	"errors"
	"os/exec"
	"time"
)

const (
	terminationGrace = time.Second
	reapTimeout      = time.Second
)

// Supervise is the sole group-signaling owner. reap must call cmd.Wait once and
// close wait. It must not signal the group after reaping its reserved leader.
func Supervise(cmd *exec.Cmd, broken, readerDone, wait <-chan struct{}, fail func(error), reap func()) (cleanupErr error) {
	exited := make(chan error, 1)
	go func() { exited <- ObserveExit(cmd) }()
	var exitErr error
	observed := false
	select {
	case exitErr = <-exited:
		observed = true
	case <-broken:
		cleanupErr = SignalGroup(cmd, false)
		select {
		case exitErr = <-exited:
			observed = true
		case <-time.After(terminationGrace):
		}
	}
	// Even a cleanly exited leader may have left descendants running or holding
	// stdout open. Kill the remaining group before reaping the leader.
	if !observed || exitErr == nil {
		cleanupErr = errors.Join(cleanupErr, SignalGroup(cmd, true))
	} else {
		// An unexpected waitid failure means ownership could not be established.
		// Do not risk signaling an unowned/reused process group.
		cleanupErr = errors.Join(cleanupErr, exitErr)
		_ = cmd.Process.Kill() // direct child handle, never a possibly reused PGID
	}
	if !observed {
		select {
		case exitErr = <-exited:
		case <-time.After(reapTimeout):
			cleanupErr = errors.Join(cleanupErr, errors.New("plugin reap deadline exceeded"))
			fail(errors.New("plugin process did not exit after SIGKILL"))
			// Uninterruptible kernel sleep can outlast any deadline. Eventually
			// reap the child without blocking daemon shutdown or signaling again.
			go func() { <-exited; reap() }()
			return
		}
	}
	cleanupErr = errors.Join(cleanupErr, exitErr)
	go reap()
	select {
	case <-wait:
	case <-time.After(reapTimeout):
		cleanupErr = errors.Join(cleanupErr, errors.New("plugin Wait deadline exceeded"))
		fail(errors.New("plugin reaping did not complete"))
		return
	}
	// Drain the final shutdown response before marking the stream unavailable.
	// This is bounded even if a descendant escaped the group with stdout open.
	select {
	case <-readerDone:
	case <-time.After(reapTimeout):
	}
	fail(errors.New("plugin exited"))
	return cleanupErr
}
