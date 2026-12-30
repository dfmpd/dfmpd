// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"encoding/json"
	"github.com/dfmpd/dfmpd/internal/config"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	dir := t.TempDir()
	plugins := filepath.Join(dir, "plugins.toml")
	daemon := filepath.Join(dir, "dfmpd.toml")
	registry := "[implementations.mpv]\nkind='playback'\nexecutable='./mpv'\nexpected_name='dfmpd-playback-mpv'\n[instances.speakers]\nimplementation='mpv'\nargs=['two words', '$literal']\n"
	os.WriteFile(plugins, []byte(registry), 0600)
	os.WriteFile(daemon, []byte("[playback]\ninstance='speakers'"), 0600)
	req, _ := json.Marshal(config.Request{Version: 1, Plugins: plugins, Daemon: daemon})
	var output bytes.Buffer
	if err := run(bytes.NewReader(req), &output); err != nil {
		t.Fatal(err)
	}
	var response config.Response
	if err := config.JSON(output.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	selected, err := response.Select(dir, config.Overrides{})
	if err != nil || selected.Command.Args[1] != "$literal" {
		t.Fatal(selected, err)
	}
	for _, bad := range []string{registry + "unknown='PRIVATE_SENTINEL'", registry + "args=[]", "[instances.x]\nargs=[1]"} {
		os.WriteFile(plugins, []byte(bad), 0600)
		output.Reset()
		err := run(bytes.NewReader(req), &output)
		if err == nil || strings.Contains(err.Error(), "PRIVATE_SENTINEL") || output.Len() != 0 {
			t.Fatal("bad TOML accepted or source leaked", err)
		}
	}
	for _, bad := range []string{"null", "{}", "[]", string(req) + " {}"} {
		if err := run(strings.NewReader(bad), &output); err == nil {
			t.Fatal("invalid request accepted")
		}
	}
}

func TestRenderRoundTripUsesPrivateSettingsAndExactNumbers(t *testing.T) {
	r := config.Response{Version: 1, Registry: config.Registry{Implementations: map[string]config.Implementation{"library": {Kind: "connector", Executable: "/bin/plugin", ExpectedName: "fixture", Categories: map[string]int{"source": 1}}}, Instances: map[string]config.Instance{"home": {Implementation: "library", Credentials: map[string]string{"password": "ref-only"}, Settings: json.RawMessage(`{"large":9007199254740993,"server":"https://example.invalid","enabled":true}`)}}}}
	input, _ := json.Marshal(config.RenderRequest{Version: 1, Operation: "render", Model: r})
	var output bytes.Buffer
	if e := run(bytes.NewReader(input), &output); e != nil {
		t.Fatal(e)
	}
	var rendered config.Rendered
	if e := config.JSON(output.Bytes(), &rendered); e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	for name, data := range rendered.Files {
		if filepath.Base(name) != name {
			t.Fatal("unsafe path")
		}
		if e := os.WriteFile(filepath.Join(dir, name), data, 0600); e != nil {
			t.Fatal(e)
		}
	}
	var registry config.Registry
	if e := config.TOML(rendered.Files[rendered.Plugins], &registry); e != nil {
		t.Fatal(e)
	}
	parsed := config.Response{Version: 1, Registry: registry}
	if e := config.ParseInstanceFiles(&parsed, dir); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(string(parsed.Registry.Instances["home"].Settings), "9007199254740993") || parsed.Registry.Instances["home"].Credentials["password"] != "ref-only" {
		t.Fatal("render lost exact values or credential reference")
	}
	if strings.Contains(string(rendered.Files[rendered.Plugins]), "https://") {
		t.Fatal("private settings in public registry")
	}
	for _, bad := range []string{`{"version":1,"operation":"render","model":null}`, `{"version":99,"operation":"render","model":{}}`, string(input) + ` {}`} {
		output.Reset()
		if e := run(strings.NewReader(bad), &output); e == nil {
			t.Fatal("invalid render request accepted")
		}
	}
}
