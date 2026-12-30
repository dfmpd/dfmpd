// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !linux

package plugin

import (
	"github.com/dfmpd/dfmpd/internal/pluginprocess"
	"os/exec"
)

func isolateProcess(cmd *exec.Cmd) error          { return pluginprocess.Isolate(cmd) }
func observeExit(cmd *exec.Cmd) error             { return pluginprocess.ObserveExit(cmd) }
func signalGroup(cmd *exec.Cmd, force bool) error { return pluginprocess.SignalGroup(cmd, force) }
