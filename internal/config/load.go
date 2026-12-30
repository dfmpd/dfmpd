// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"time"
)

// limitedBuffer terminates a misbehaving parser instead of retaining unbounded output.
type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > MaxSize {
		return 0, errors.New("ConfigLang output exceeds limit")
	}
	return b.Buffer.Write(p)
}
func Load(ctx context.Context, bootPath string, o Overrides) (Selection, error) {
	b, r, err := LoadModel(ctx, bootPath)
	if err != nil {
		return Selection{}, err
	}
	selected, e := r.Select(filepath.Dir(b.Files.Plugins), o)
	if e != nil {
		return selected, e
	}
	if r.Daemon.Queue.Persist {
		if r.Daemon.Queue.StateFile == "" {
			selected.QueueState, e = DefaultState()
		} else {
			selected.QueueState = relative(filepath.Dir(b.Files.Daemon), r.Daemon.Queue.StateFile)
		}
	}
	selected.BootPath, _ = filepath.Abs(bootPath)
	return selected, e
}

// Exchange invokes only the ConfigLang selected by the trusted bootstrap.
func Exchange(ctx context.Context, b Boot, request, result any) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	input, e := json.Marshal(request)
	if e != nil || len(input) > MaxSize {
		return errors.New("ConfigLang input exceeds limit")
	}
	cmd := exec.CommandContext(ctx, b.ConfigLang.Executable, b.ConfigLang.Args...)
	cmd.Dir = filepath.Dir(b.ConfigLang.Executable)
	cmd.Stdin = bytes.NewReader(input)
	cmd.WaitDelay = time.Second
	if e := contain(cmd); e != nil {
		return e
	}
	var output limitedBuffer
	cmd.Stdout = &output
	if e := cmd.Run(); e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("ConfigLang operation failed (parser may not support saving)")
	}
	return JSON(output.Bytes(), result)
}
func LoadModel(ctx context.Context, path string) (Boot, Response, error) {
	b, e := LoadBoot(path)
	var r Response
	if e == nil {
		e = Exchange(ctx, b, Request{Version: Version, Plugins: b.Files.Plugins, Daemon: b.Files.Daemon}, &r)
	}
	return b, r, e
}
