// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func sample() Response {
	r := Response{Version: Version, Registry: Registry{Implementations: map[string]Implementation{"mpv": {Kind: "playback", Executable: "./bin/mpv", ExpectedName: "dfmpd-playback-mpv"}}, Instances: map[string]Instance{"speakers": {Implementation: "mpv", Args: []string{"speaker", "two words"}}, "headphones": {Implementation: "mpv", Args: []string{"headphone"}}}}}
	r.Daemon.Playback.Instance = "speakers"
	return r
}
func TestSelect(t *testing.T) {
	r := sample()
	other := "headphones"
	s, err := r.Select("/config", Overrides{Instance: &other})
	if err != nil || s.Instance != other || s.Command.Executable != "/config/bin/mpv" || !reflect.DeepEqual(s.Command.Args, []string{"headphone"}) {
		t.Fatalf("%+v %v", s, err)
	}
	empty := []string{}
	s, err = r.Select("/config", Overrides{Args: &empty})
	if err != nil || len(s.Command.Args) != 0 {
		t.Fatal(s, err)
	}
	path := "./candidate"
	s, err = r.Select("/config", Overrides{Executable: &path})
	want, _ := filepath.Abs(path)
	if err != nil || s.Command.Executable != want || !reflect.DeepEqual(s.Command.Args, r.Registry.Instances["speakers"].Args) {
		t.Fatal(s, err)
	}
	for _, change := range []func(*Response){func(r *Response) { r.Version = 2 }, func(r *Response) { r.Daemon.Playback.Instance = "missing" }, func(r *Response) { r.Registry.Instances["bad"] = Instance{Implementation: "missing"} }, func(r *Response) {
		i := r.Registry.Instances["speakers"]
		i.Config = "secret.toml"
		r.Registry.Instances["speakers"] = i
	}, func(r *Response) {
		i := r.Registry.Implementations["mpv"]
		i.Kind = "source"
		r.Registry.Implementations["mpv"] = i
	}} {
		r := sample()
		change(&r)
		if _, err := r.Select("/config", Overrides{}); err == nil {
			t.Fatal("invalid config accepted")
		}
	}
}
func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}
func TestBoot(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "boot.toml")
	valid := "version=1\n[configlang]\nexecutable='./parser'\nargs=['literal words']\n[files]\nplugins='./plugins.toml'\ndaemon='./daemon.toml'\n"
	write(t, path, valid)
	b, err := LoadBoot(path)
	if err != nil || b.ConfigLang.Executable != filepath.Join(dir, "parser") || b.Files.Plugins != filepath.Join(dir, "plugins.toml") {
		t.Fatal(b, err)
	}
	for _, body := range []string{strings.Replace(valid, "version=1", "version=2", 1), valid + "unknown=1", strings.Replace(valid, "version=1", "version=1\nversion=1", 1), strings.Replace(valid, "executable='./parser'", "executable=1", 1), "", strings.Repeat("x", MaxSize+1)} {
		write(t, path, body)
		if _, err := LoadBoot(path); err == nil {
			t.Fatal("invalid boot accepted")
		}
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	got, err := DefaultBoot()
	if err != nil || got != filepath.Join(dir, "dfmpd/boot.toml") {
		t.Fatal(got, err)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", dir)
	got, err = DefaultBoot()
	if err != nil || got != filepath.Join(dir, ".config/dfmpd/boot.toml") {
		t.Fatal(got, err)
	}
	t.Setenv("XDG_CONFIG_HOME", "relative")
	if _, err := DefaultBoot(); err == nil {
		t.Fatal("relative XDG accepted")
	}
}
func TestParserHelper(t *testing.T) {
	mode := os.Getenv("CONFIG_TEST_MODE")
	if mode == "" {
		return
	}
	var req Request
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		os.Exit(3)
	}
	switch mode {
	case "good":
		json.NewEncoder(os.Stdout).Encode(sample())
	case "bad":
		os.Stdout.WriteString("not json")
	case "large":
		os.Stdout.WriteString(strings.Repeat("x", MaxSize+1))
	case "exit":
		os.Exit(2)
	case "stall":
		var b [1]byte
		os.Stdin.Read(b[:])
		<-time.NewTimer(time.Hour).C
	}
	os.Exit(0)
}
func TestParserProcess(t *testing.T) {
	for _, mode := range []string{"good", "bad", "large", "exit", "stall"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("CONFIG_TEST_MODE", mode)
			dir := t.TempDir()
			path := filepath.Join(dir, "boot.toml")
			execJSON, _ := json.Marshal(os.Args[0])
			write(t, path, "version=1\n[configlang]\nexecutable="+string(execJSON)+"\nargs=['-test.run=^TestParserHelper$']\n[files]\nplugins='plugins.toml'\ndaemon='dfmpd.toml'\n")
			ctx := t.Context()
			var cancel context.CancelFunc
			if mode == "stall" {
				ctx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
			}
			s, err := Load(ctx, path, Overrides{})
			if mode == "good" {
				if err != nil || s.Instance != "speakers" {
					t.Fatal(s, err)
				}
			} else if err == nil {
				t.Fatal("bad parser accepted")
			}
			if mode == "stall" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("deadline=%v", err)
			}
		})
	}
}

func TestJSONBoundary(t *testing.T) {
	for _, s := range []string{`{"version":1,"version":2}`, `{"version":1,"registry":{"instances":{"x":{},"x":{}}}}`, `{"version":"1"}`, `{"unknown":true}`, `{} {}`} {
		var r Response
		if err := JSON([]byte(s), &r); err == nil {
			t.Fatal("malformed envelope accepted")
		}
	}
}
