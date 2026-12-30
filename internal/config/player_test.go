// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import "testing"

func TestPlayerSelection(t *testing.T) {
	r := sample()
	r.Registry.Implementations["mpris"] = Implementation{Kind: "player", Executable: "./bin/mpris", ExpectedName: "dfmpd-mpris"}
	r.Registry.Instances["desktop"] = Instance{Implementation: "mpris", Args: []string{"-name", "org.mpris.MediaPlayer2.dfmpd"}}
	r.Daemon.Players = []string{"desktop"}
	s, e := r.Select("/config", Overrides{})
	if e != nil || len(s.Players) != 1 || s.Players[0].ID != "desktop" || s.Players[0].Command.Executable != "/config/bin/mpris" {
		t.Fatal(s, e)
	}
	r.Daemon.Players = []string{"desktop", "desktop"}
	if _, e := r.Select("/config", Overrides{}); e == nil {
		t.Fatal("duplicate activation")
	}
	r.Daemon.Players = []string{"speakers"}
	if _, e := r.Select("/config", Overrides{}); e == nil {
		t.Fatal("Playback used as Player")
	}
	r.Daemon.Players = []string{"missing"}
	if _, e := r.Select("/config", Overrides{}); e == nil {
		t.Fatal("missing Player")
	}
}
