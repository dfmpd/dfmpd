// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package playerprocess owns daemon-launched public-IPC clients. It does not
// implement OS media APIs, backend RPC, restart policies or media operations.
package playerprocess

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/dfmpd/dfmpd/internal/config"
	"github.com/dfmpd/dfmpd/internal/pluginprocess"
)

type Status struct {
	InstanceID string `json:"instance_id"`
	State      string `json:"state"` // starting, running, exited, start_failed, cleanup_failed, stopped
}

type child struct {
	status Status
	broken chan struct{}
	done   chan struct{}
	err    error
	stop   sync.Once
}

type Group struct {
	mu          sync.Mutex
	children    []*child
	once        sync.Once
	err         error
	definitions []config.Player
	socket      string
	closed      bool
	restart     chan struct{}
}

// Start retains failed statuses rather than stopping unrelated playback. Running
// means the OS process started, not that an OS integration handshake succeeded.
// DFMPD_SOCKET explicitly identifies this daemon, independent of default paths.
func Start(players []config.Player, socket string) *Group {
	g := &Group{socket: socket, restart: make(chan struct{}, 1)}
	for _, p := range players {
		p.Command.Args = append([]string(nil), p.Command.Args...)
		g.definitions = append(g.definitions, p)
		c := newChild(p.ID)
		g.children = append(g.children, c)
		_ = g.start(context.Background(), c, p)
	}
	return g
}

func newChild(id string) *child {
	return &child{status: Status{InstanceID: id, State: "starting"}, broken: make(chan struct{}), done: make(chan struct{})}
}
func (c *child) terminate() { c.stop.Do(func() { close(c.broken) }) }
func (g *Group) start(ctx context.Context, c *child, p config.Player) error {
	if ctx.Err() != nil {
		g.mu.Lock()
		c.status.State = "stopped"
		g.mu.Unlock()
		close(c.done)
		return ctx.Err()
	}
	select {
	case <-c.broken:
		g.mu.Lock()
		c.status.State = "stopped"
		g.mu.Unlock()
		close(c.done)
		return errors.New("Player group is closing")
	default:
	}
	cmd := exec.Command(p.Command.Executable, p.Command.Args...)
	cmd.WaitDelay = time.Second
	cmd.Env = append(os.Environ(), "DFMPD_SOCKET="+g.socket)
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if pluginprocess.Isolate(cmd) != nil || cmd.Start() != nil {
		g.mu.Lock()
		c.status.State = "start_failed"
		g.mu.Unlock()
		close(c.done)
		return errors.New("Player could not start")
	}
	g.mu.Lock()
	c.status.State = "running"
	g.mu.Unlock()
	go g.supervise(c, cmd)
	return ctx.Err()
}

// Restart uses only the trusted startup definition, reaps the old owned group
// first, and never replays a media command. Concurrent requests are serialized.
func (g *Group) Restart(ctx context.Context, id string) error {
	select {
	case g.restart <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-g.restart }()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return errors.New("Player group is closing")
	}
	index := -1
	for i, c := range g.children {
		if c.status.InstanceID == id {
			index = i
			break
		}
	}
	if index < 0 {
		g.mu.Unlock()
		return os.ErrNotExist
	}
	old, definition := g.children[index], g.definitions[index]
	g.mu.Unlock()
	old.terminate()
	select {
	case <-old.done:
	case <-ctx.Done():
		return ctx.Err()
	}
	g.mu.Lock()
	if g.closed || old.err != nil {
		g.mu.Unlock()
		return errors.New("Player cleanup incomplete")
	}
	next := newChild(id)
	g.children[index] = next
	g.mu.Unlock()
	return g.start(ctx, next, definition)
}

func (g *Group) supervise(c *child, cmd *exec.Cmd) {
	wait, readerDone := make(chan struct{}), make(chan struct{})
	close(readerDone) // no captured pipes can keep shutdown waiting
	err := pluginprocess.Supervise(cmd, c.broken, readerDone, wait, func(error) {}, func() { _ = cmd.Wait(); close(wait) })
	g.mu.Lock()
	c.err = err
	c.status.State = "exited"
	if err != nil {
		c.status.State = "cleanup_failed"
	}
	g.mu.Unlock()
	close(c.done)
}

func (g *Group) List() []Status {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]Status, 0, len(g.children))
	for _, c := range g.children {
		out = append(out, c.status)
	}
	return out
}

// Close is idempotent and starts all shutdowns before waiting. Supervise owns
// group signaling and reserves each leader PID until final signaling/reaping.
func (g *Group) Close() error {
	g.once.Do(func() {
		g.mu.Lock()
		g.closed = true
		children := append([]*child(nil), g.children...)
		g.mu.Unlock()
		for _, c := range children {
			c.terminate()
		}
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		for _, c := range children {
			select {
			case <-c.done:
				g.mu.Lock()
				g.err = errors.Join(g.err, c.err)
				if c.status.State != "start_failed" && c.err == nil {
					c.status.State = "stopped"
				}
				g.mu.Unlock()
			case <-deadline.C:
				g.err = errors.Join(g.err, errors.New("Player cleanup deadline exceeded"))
				return
			}
		}
	})
	return g.err
}
