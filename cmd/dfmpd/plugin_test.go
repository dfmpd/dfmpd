// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	sdk "github.com/dfmpd/dfmpd-sdk/playback"
	"github.com/dfmpd/dfmpd/internal/ipc"
)

type fakePlayback struct{ sdk.Backend }

func (*fakePlayback) Status(context.Context) (sdk.Status, error) {
	return sdk.Status{State: sdk.Idle, Idle: true}, nil
}
func (*fakePlayback) Close() error { return nil }
func TestSDKPluginHelper(t *testing.T) {
	if os.Getenv("DFMPD_FAKE_PLUGIN") != "1" {
		return
	}
	if !reflect.DeepEqual(os.Args[len(os.Args)-3:], []string{"--", "two words", "$literal"}) {
		os.Exit(3)
	}
	err := sdk.Serve(context.Background(), os.Stdin, os.Stdout, "test-playback", func(context.Context) (sdk.Backend, error) { return &fakePlayback{}, nil })
	if err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}
func TestExternalDaemon(t *testing.T) {
	dir, err := os.MkdirTemp("", "dfmpd-external-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("DFMPD_FAKE_PLUGIN", "1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- runWithPlugin(ctx, os.Args[0], "-test.run=^TestSDKPluginHelper$", "--", "two words", "$literal")
	}()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(6 * time.Second):
			t.Error("shutdown hung")
		}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		callCtx, stop := context.WithTimeout(ctx, time.Second)
		err := ipc.Call(callCtx, filepath.Join(dir, "dfmpd/control.sock"), "playback.status", nil, nil)
		stop()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
func TestRequiredPlugin(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "absent")
	t.Setenv("XDG_RUNTIME_DIR", dir)
	if err := runWithPlugin(t.Context(), ""); err == nil {
		t.Fatal("missing plugin accepted")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("runtime path touched before validation")
	}
	var args pluginArgs
	args.Set("two words")
	args.Set("$literal")
	if !reflect.DeepEqual([]string(args), []string{"two words", "$literal"}) {
		t.Fatal(args)
	}
}
