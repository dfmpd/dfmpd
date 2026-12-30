// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"github.com/dfmpd/dfmpd/internal/ipc"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func configFixture(t *testing.T, dir, executable, identity string, args []string) string {
	t.Helper()
	parser := filepath.Join(dir, "parser")
	build := exec.Command("go", "build", "-o", parser, "../dfmpd-configlang-toml")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("parser build: %v %s", err, out)
	}
	q := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	if args == nil {
		args = []string{}
	}
	plugins := "[implementations.test]\nkind='playback'\nexecutable=" + q(executable) + "\nexpected_name=" + q(identity) + "\n[instances.primary]\nimplementation='test'\nargs=" + q(args) + "\n"
	boot := "version=1\n[configlang]\nexecutable='./parser'\n[files]\nplugins='./plugins.toml'\ndaemon='./dfmpd.toml'\n"
	for name, body := range map[string]string{"boot.toml": boot, "plugins.toml": plugins, "dfmpd.toml": "[playback]\ninstance='primary'\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "boot.toml")
}
func TestConfiguredStartup(t *testing.T) {
	dir, err := os.MkdirTemp("", "dfmpd-config-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	configDir := filepath.Join(dir, "config", "dfmpd")
	if err := os.MkdirAll(configDir, 0700); err != nil {
		t.Fatal(err)
	}
	configFixture(t, configDir, os.Args[0], "test-playback", []string{"-test.run=^TestSDKPluginHelper$", "--", "two words", "$literal"})
	cmd := exec.Command(os.Args[0], "-test.run=^TestDaemonHelper$")
	cmd.Env = append(os.Environ(), "DFMPD_TEST_HELPER=1", "DFMPD_FAKE_PLUGIN=1", "DFMPD_TEST_CLI=[]", "XDG_CONFIG_HOME="+filepath.Join(dir, "config"), "XDG_RUNTIME_DIR="+dir)
	// Capture logs only after Wait publishes completion.
	var logs strings.Builder
	cmd.Stdout = &logs
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	waited := false
	defer func() {
		if !waited {
			cmd.Process.Kill()
			<-done
		}
	}()
	deadline := time.Now().Add(8 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		err := ipc.Call(ctx, filepath.Join(dir, "dfmpd/control.sock"), "playback.status", nil, nil)
		cancel()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("configured daemon did not become ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		waited = true
		if err != nil {
			t.Fatalf("%v %s", err, logs.String())
		}
	case <-time.After(6 * time.Second):
		t.Fatal("configured daemon shutdown hung")
	}
	if _, err := os.Stat(filepath.Join(dir, "dfmpd/control.sock")); !os.IsNotExist(err) {
		t.Fatal("socket remains")
	}
}

func TestCLIRequiresConfiguration(t *testing.T) {
	dir := t.TempDir()
	args, _ := json.Marshal([]string{"-boot", filepath.Join(dir, "missing.toml"), "-playback-plugin", os.Args[0]})
	cmd := exec.Command(os.Args[0], "-test.run=^TestDaemonHelper$")
	cmd.Env = append(os.Environ(), "DFMPD_TEST_HELPER=1", "DFMPD_TEST_CLI="+string(args), "XDG_RUNTIME_DIR="+dir)
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "read configuration") {
		t.Fatalf("config bypassed: %v %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "dfmpd")); !os.IsNotExist(err) {
		t.Fatal("runtime resources created before config validation")
	}
}
