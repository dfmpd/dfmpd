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
	b, err := LoadBoot(bootPath)
	if err != nil {
		return Selection{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	input, _ := json.Marshal(Request{Version: Version, Plugins: b.Files.Plugins, Daemon: b.Files.Daemon})
	cmd := exec.CommandContext(ctx, b.ConfigLang.Executable, b.ConfigLang.Args...)
	cmd.Dir = filepath.Dir(b.ConfigLang.Executable)
	cmd.Stdin = bytes.NewReader(input)
	cmd.WaitDelay = time.Second
	if err := contain(cmd); err != nil {
		return Selection{}, err
	}
	var output limitedBuffer
	cmd.Stdout = &output
	// Parser stderr may contain source fragments/secrets; never forward it automatically.
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return Selection{}, ctx.Err()
		}
		return Selection{}, errors.New("ConfigLang failed or exceeded output limit")
	}
	var r Response
	if err = JSON(output.Bytes(), &r); err != nil {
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
	return selected, e
}
