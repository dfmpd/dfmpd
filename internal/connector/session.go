// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package connector hosts multi-capability sessions independently of Core and
// Playback v1. A Session owns the process; category clients only borrow it.
package connector

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dfmpd/dfmpd-sdk/protocol"
	"github.com/dfmpd/dfmpd-sdk/setup"
	"github.com/dfmpd/dfmpd/internal/pluginprocess"
)

type Options struct {
	SecretRefs   map[string]string
	Executable   string
	Args         []string
	ExpectedName string
	InstanceID   string
	Settings     json.RawMessage
	Required     map[string]int
}
type pending struct {
	reply chan protocol.Response
}
type Session struct {
	cmd                           *exec.Cmd
	in, out                       *os.File
	writeGate                     chan struct{}
	admission                     chan struct{}
	mu                            sync.Mutex
	pending                       map[string]*pending
	next                          uint64
	broken                        chan struct{}
	breakOnce                     sync.Once
	breakErr                      error
	closed                        atomic.Bool
	closeOnce                     sync.Once
	closeErr                      error
	readerDone, cleanupDone, wait chan struct{}
	cleanupErr, waitErr           error
	caps                          protocol.Capabilities
	instanceID                    string
}

func Open(ctx context.Context, o Options) (*Session, error) { return openSession(ctx, o, nil) }

// DescribeSetup uses the same bounded process supervision as normal sessions,
// without invoking initialization or sending credentials.
func DescribeSetup(ctx context.Context, o Options) (setup.Descriptor, error) {
	var d setup.Descriptor
	_, e := openSession(ctx, o, &d)
	if e == nil {
		e = d.Validate()
	}
	if e == nil && d.Name != o.ExpectedName {
		e = errors.New("setup plugin identity mismatch")
	}
	return d, e
}
func openSession(ctx context.Context, o Options, description *setup.Descriptor) (*Session, error) {
	if !strings.ContainsRune(o.Executable, os.PathSeparator) || o.ExpectedName == "" || o.InstanceID == "" || strings.ContainsAny(o.InstanceID, "/\\\x00") || o.InstanceID == "." || o.InstanceID == ".." {
		return nil, errors.New("invalid connector registration")
	}
	if o.Settings == nil {
		o.Settings = json.RawMessage(`{}`)
	}
	if protocol.Decode(o.Settings, &struct{}{}) != nil {
		return nil, errors.New("invalid instance settings")
	}
	path, e := filepath.Abs(o.Executable)
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, protocol.StartupTimeout)
	defer cancel()
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	childIn, in, e := os.Pipe()
	if e != nil {
		return nil, e
	}
	defer childIn.Close()
	out, childOut, e := os.Pipe()
	if e != nil {
		in.Close()
		return nil, e
	}
	defer childOut.Close()
	s := &Session{in: in, out: out, writeGate: make(chan struct{}, 1), admission: make(chan struct{}, protocol.MaxConcurrent), pending: map[string]*pending{}, broken: make(chan struct{}), readerDone: make(chan struct{}), cleanupDone: make(chan struct{}), wait: make(chan struct{}), instanceID: o.InstanceID}
	s.cmd = exec.Command(path, o.Args...)
	s.cmd.Stdin = childIn
	s.cmd.Stdout = childOut
	// Connector stderr is untrusted and may contain credentials. Do not inherit
	// the daemon's diagnostics stream until an explicit sanitized logger exists.
	s.cmd.Stderr = io.Discard
	if e = pluginprocess.Isolate(s.cmd); e == nil {
		e = s.cmd.Start()
	}
	if e != nil {
		in.Close()
		out.Close()
		return nil, errors.New("start connector failed")
	}
	childIn.Close()
	childOut.Close()
	go s.read()
	go func() {
		defer close(s.cleanupDone)
		s.cleanupErr = pluginprocess.Supervise(s.cmd, s.broken, s.readerDone, s.wait, s.fail, func() { s.waitErr = s.cmd.Wait(); close(s.wait) })
	}()
	if description != nil {
		e = s.call(ctx, "plugin.describe_setup", map[string]int{"version": setup.Version}, description, false)
		// A descriptor is a one-shot exchange. Retire even an uncooperative peer.
		s.fail(errors.New("setup descriptor complete"))
		<-s.cleanupDone
		return nil, e
	}
	e = s.call(ctx, "plugin.initialize", protocol.Initialization{Version: protocol.Version, Settings: o.Settings}, &s.caps, false)
	if e == nil && s.caps.Name != o.ExpectedName {
		e = errors.New("connector identity mismatch")
	}
	if e == nil {
		for category, version := range o.Required {
			if !s.supportsCategory(category, version) {
				e = errors.New("required connector capability missing or incompatible")
				break
			}
		}
	}
	if e != nil {
		s.fail(e)
		_ = s.Close()
		return nil, e
	}
	return s, nil
}
func (s *Session) Capabilities() protocol.Capabilities {
	copy := protocol.Capabilities{Version: s.caps.Version, Name: s.caps.Name, Categories: map[string]protocol.Capability{}}
	for k, v := range s.caps.Categories {
		v.Operations = append([]string(nil), v.Operations...)
		copy.Categories[k] = v
	}
	return copy
}
func (s *Session) fail(e error) {
	s.breakOnce.Do(func() { s.breakErr = e; close(s.broken); s.in.Close(); s.out.Close() })
}
func (s *Session) read() {
	defer close(s.readerDone)
	reader := bufio.NewReaderSize(s.out, protocol.MaxFrame)
	for {
		line, e := reader.ReadSlice('\n')
		if e != nil {
			if e == io.EOF && len(line) == 0 && s.closed.Load() {
				return
			}
			s.fail(errors.New("connector response stream closed"))
			return
		}
		var r protocol.Response
		if protocol.Decode(line, &r) != nil {
			s.fail(errors.New("invalid connector response"))
			return
		}
		s.mu.Lock()
		p, ok := s.pending[r.ID]
		if ok {
			delete(s.pending, r.ID)
		}
		s.mu.Unlock()
		if !ok {
			s.fail(errors.New("unknown or duplicate connector response ID"))
			return
		}
		p.reply <- r
	}
}

// Call never retries. A response timeout leaves a bounded tombstone so a late
// reply is consumed without being mistaken for another request. If no reply
// arrives within CancellationGrace, the whole unresponsive session is retired.
func (s *Session) Call(ctx context.Context, method string, params, result any) error {
	if !s.caps.Supports(method) {
		return &protocol.Error{Code: protocol.Unsupported, Message: "unsupported connector method"}
	}
	ctx, done := context.WithTimeout(ctx, protocol.RequestTimeout)
	defer done()
	return s.call(ctx, method, params, result, false)
}
func (s *Session) call(ctx context.Context, method string, params, result any, closing bool) error {
	if !closing {
		select {
		case s.admission <- struct{}{}:
			defer func() { <-s.admission }()
		default:
			return &protocol.Error{Code: protocol.Busy, Message: "connector admission capacity exceeded"}
		}
	}
	if s.closed.Load() && !closing {
		return errors.New("connector session closed")
	}
	select {
	case s.writeGate <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	case <-s.broken:
		return s.breakErr
	}
	release := func() { <-s.writeGate }
	if s.closed.Load() && !closing {
		release()
		return errors.New("connector session closed")
	}
	if e := ctx.Err(); e != nil {
		release()
		return e
	}
	select {
	case <-s.broken:
		release()
		return s.breakErr
	default:
	}
	raw, e := json.Marshal(params)
	if e != nil {
		release()
		return errors.New("encode connector parameters failed")
	}
	if protocol.Decode(raw, &struct{}{}) != nil {
		release()
		return errors.New("connector parameters must be an object")
	}
	s.mu.Lock()
	if len(s.pending) >= protocol.MaxConcurrent && !closing {
		s.mu.Unlock()
		release()
		return &protocol.Error{Code: protocol.Busy, Message: "connector request capacity exceeded"}
	}
	s.next++
	id := strconv.FormatUint(s.next, 10)
	p := &pending{reply: make(chan protocol.Response, 1)}
	s.pending[id] = p
	s.mu.Unlock()
	deadline, _ := ctx.Deadline()
	line, e := protocol.Frame(protocol.Request{JSONRPC: "2.0", ID: id, Method: method, Params: raw, Deadline: deadline.Add(time.Millisecond - 1).UnixMilli()})
	if e != nil {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
		release()
		return e
	}
	written := make(chan error, 1)
	go func() {
		data := line
		for len(data) > 0 {
			n, e := s.in.Write(data)
			if e != nil {
				written <- e
				return
			}
			if n <= 0 {
				written <- io.ErrShortWrite
				return
			}
			data = data[n:]
		}
		written <- nil
	}()
	select {
	case e = <-written:
	case <-ctx.Done():
		s.fail(errors.New("connector write interrupted; outcome unknown"))
		e = ctx.Err()
	}
	release()
	if e != nil {
		s.fail(errors.New("connector write failed; outcome unknown"))
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return s.breakErr
	}
	select {
	case reply := <-p.reply:
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if reply.Error != nil {
			return reply.Error.Data
		}
		if protocol.Decode(reply.Result, result) != nil {
			s.fail(errors.New("invalid connector result"))
			return s.breakErr
		}
		return nil
	case <-ctx.Done():
		// No operation is sent again, including reads. Keep admission bounded by
		// pending entries until a response or session retirement removes them.
		go func() {
			timer := time.NewTimer(protocol.CancellationGrace + protocol.CancellationGrace)
			defer timer.Stop()
			select {
			case <-p.reply:
			case <-s.broken:
			case <-timer.C:
				s.fail(errors.New("connector ignored request deadline"))
			}
		}()
		return ctx.Err()
	case <-s.broken:
		// Preserve a final shutdown acknowledgement already queued before EOF.
		select {
		case reply := <-p.reply:
			if reply.Error != nil {
				return reply.Error.Data
			}
			if protocol.Decode(reply.Result, result) == nil {
				return nil
			}
		default:
		}
		return s.breakErr
	}
}

func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		ctx, done := context.WithTimeout(context.Background(), protocol.ShutdownTimeout)
		defer done()
		var accepted protocol.Accepted
		e := s.call(ctx, "plugin.shutdown", struct{}{}, &accepted, true)
		s.in.Close()
		if e != nil {
			s.fail(errors.New("connector shutdown failed"))
		}
		select {
		case <-s.cleanupDone:
		case <-ctx.Done():
			s.fail(errors.New("connector shutdown expired"))
			<-s.cleanupDone
			if e == nil {
				e = ctx.Err()
			}
		}
		s.closeErr = errors.Join(e, s.cleanupErr)
		select {
		case <-s.wait:
			s.closeErr = errors.Join(s.closeErr, s.waitErr)
		default:
		}
	})
	return s.closeErr
}

// Legacy configured category requirements are explicitly bridged to the new
// Metadata facets. Old plugins still advertise and use the old methods.
func (s *Session) supportsCategory(category string, version int) bool {
	if cap, ok := s.caps.Categories[category]; ok && cap.Version == version {
		return true
	}
	if version != 1 || s.caps.Categories["metadata"].Version != 1 {
		return false
	}
	switch category {
	case "artwork":
		return s.caps.Supports("metadata.artwork_list") && s.caps.Supports("metadata.artwork_read")
	case "lyrics":
		return s.caps.Supports("metadata.lyrics_get")
	}
	return false
}
func (s *Session) informationMethod(legacy, unified string) string {
	if s.caps.Categories["metadata"].Version == 1 && s.caps.Supports(unified) {
		return unified
	}
	return legacy
}
