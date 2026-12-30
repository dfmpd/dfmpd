// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestCompositeInstanceSettingsAndIsolation(t *testing.T) {
	r := sample()
	r.Registry.Implementations["service"] = Implementation{Kind: "connector", Executable: "./connector", ExpectedName: "test", Categories: map[string]int{"source": 1, "metadata": 1, "artwork": 1, "lyrics": 1}}
	directory := t.TempDir()
	for _, id := range []string{"one", "two"} {
		path := filepath.Join(directory, id+".toml")
		if e := os.WriteFile(path, []byte("server='https://example.invalid'\nusername='"+id+"'\npassword='test-secret'\n"), 0600); e != nil {
			t.Fatal(e)
		}
		r.Registry.Instances[id] = Instance{Implementation: "service", Config: path}
	}
	r.Daemon.Connectors = []string{"one", "two"}
	if e := ParseInstanceFiles(&r, directory); e != nil {
		t.Fatal(e)
	}
	selection, e := r.Select(directory, Overrides{})
	if e != nil || len(selection.Connectors) != 2 {
		t.Fatal("composite selection failed", e)
	}
	for i, id := range r.Daemon.Connectors {
		var s map[string]string
		if json.Unmarshal(selection.Connectors[i].Settings, &s) != nil || s["username"] != id || selection.Connectors[i].InstanceID != id {
			t.Fatal("instance settings mixed")
		}
	}
	r.Daemon.SourceInstance = "two"
	if selected, e := r.Select(directory, Overrides{}); e != nil || selected.DefaultSource != "two" {
		t.Fatal("default source selection failed", e)
	}
	r.Daemon.SourceInstance = "missing"
	if _, e := r.Select(directory, Overrides{}); e == nil {
		t.Fatal("inactive default source accepted")
	}
	r.Daemon.SourceInstance = ""
	r.Daemon.Connectors = []string{"one", "one"}
	if _, e := r.Select(directory, Overrides{}); e == nil {
		t.Fatal("duplicate activation accepted")
	}
	path := r.Registry.Instances["one"].Config
	if e := os.Chmod(path, 0644); e != nil {
		t.Fatal(e)
	}
	if e := ParseInstanceFiles(&r, directory); e == nil {
		t.Fatal("public secret file accepted")
	}
}
