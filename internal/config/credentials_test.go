// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"encoding/json"
	"testing"
)

func TestCredentialReferenceConflictsAreCaughtBeforeStartup(t *testing.T) {
	r := sample()
	r.Registry.Implementations["library"] = Implementation{Kind: "connector", Executable: "/bin/fixture", ExpectedName: "fixture", Categories: map[string]int{"source": 1}}
	r.Registry.Instances["home"] = Instance{Implementation: "library", Settings: json.RawMessage(`{"password":"fixture"}`), Credentials: map[string]string{"password": "login"}}
	r.Daemon.Connectors = []string{"home"}
	if _, e := r.Select("/config", Overrides{}); e == nil {
		t.Fatal("value/reference conflict passed configuration check")
	}
	instance := r.Registry.Instances["home"]
	instance.Settings = json.RawMessage(`{"username":"public"}`)
	r.Registry.Instances["home"] = instance
	selected, e := r.Select("/config", Overrides{})
	if e != nil || selected.Connectors[0].SecretRefs["password"] != "login" {
		t.Fatal("reference-only configuration rejected", e)
	}
}
