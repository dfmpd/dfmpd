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
