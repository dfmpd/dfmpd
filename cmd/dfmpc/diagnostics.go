// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/dfmpd/dfmpd/internal/core"
	"github.com/dfmpd/dfmpd/internal/i18n"
	"github.com/dfmpd/dfmpd/internal/ipc"
)

// doctor inspects the existing daemon; it never starts a process or reads secrets.
func doctor(ctx context.Context, socket string, out io.Writer, compact bool) error {
	return doctorLocale(ctx, socket, out, compact, i18n.Catalog{Language: "en"})
}
func doctorLocale(ctx context.Context, socket string, out io.Writer, compact bool, catalog i18n.Catalog) error {
	report := struct {
		Socket            string `json:"socket"`
		Connected         bool   `json:"connected"`
		Playback          string `json:"playback"`
		Connectors        int    `json:"connectors"`
		HealthyConnectors int    `json:"healthy_connectors"`
		Advice            string `json:"advice,omitempty"`
	}{Socket: socket, Playback: "unknown"}
	failure := error(nil)
	adviceKey := ""
	var info json.RawMessage
	if e := ipc.Call(ctx, socket, "daemon.info", nil, &info); e != nil {
		report.Advice = "systemctl --user status dfmpd.service; journalctl --user -u dfmpd.service -n 50"
		failure = i18n.MessageError("doctor.unavailable")
	} else {
		report.Connected = true
		var state core.Snapshot
		if e := ipc.Call(ctx, socket, "player.state", nil, &state); e != nil {
			report.Advice = "cannot read player state"
			adviceKey = "doctor.state"
			failure = i18n.MessageError("doctor.player_state")
		} else {
			report.Playback = string(state.State)
			if state.State == "failed" || state.Outcome == "unknown" || time.Since(state.ObservedAt) > 10*time.Second {
				failure = i18n.MessageError("doctor.playback_failed")
				report.Advice = "inspect daemon logs; explicit play or stop is needed after an unknown outcome"
				adviceKey = "doctor.uncertain"
			}
		}
		var instances []struct {
			Healthy bool `json:"healthy"`
		}
		if e := ipc.Call(ctx, socket, "connector.list", nil, &instances); e != nil {
			failure = i18n.MessageError("doctor.connector_state")
		} else {
			report.Connectors = len(instances)
			for _, v := range instances {
				if v.Healthy {
					report.HealthyConnectors++
				}
			}
			if report.Connectors != report.HealthyConnectors {
				failure = i18n.MessageError("doctor.connector_failed")
				report.Advice = "inspect instances and trusted configuration; reconnect explicitly with dfmpc reload"
				adviceKey = "doctor.connectors"
			}
		}
	}
	if compact {
		if e := json.NewEncoder(out).Encode(report); e != nil {
			return e
		}
	} else {
		if _, e := fmt.Fprintf(out, catalog.Text("doctor.header"), report.Connected, report.Socket, catalog.Code("state", report.Playback), report.HealthyConnectors, report.Connectors); e != nil {
			return e
		}
		if report.Advice != "" {
			advice := report.Advice
			if adviceKey != "" {
				advice = catalog.Text(adviceKey)
			}
			fmt.Fprintln(out, advice)
		}
	}
	return failure
}
func printState(out io.Writer, s core.Snapshot) error {
	return printStateLocale(out, s, i18n.Catalog{Language: "en"})
}
func printStateLocale(out io.Writer, s core.Snapshot, catalog i18n.Catalog) error {
	title := catalog.Text("no_track")
	if s.Current != nil {
		title = s.Current.Metadata.Title
		if title == "" {
			title = s.Current.Identity.ItemID
		}
	} else if s.SessionActive {
		title = catalog.Text("direct")
	}
	_, e := fmt.Fprintf(out, "%s  %s\n", catalog.Code("state", string(s.State)), title)
	if e != nil {
		return e
	}
	if s.Current != nil {
		fmt.Fprintf(out, "%s: %s  %s: %s\n", catalog.Text("source"), s.Current.Identity.SourceID, catalog.Text("entry"), s.Current.EntryID)
	}
	if s.Position != nil {
		fmt.Fprintf(out, "%s: %.1fs", catalog.Text("position"), *s.Position)
		if s.Duration != nil {
			fmt.Fprintf(out, " / %.1fs", *s.Duration)
		}
		fmt.Fprintln(out)
	}
	if s.Volume != nil {
		fmt.Fprintf(out, "%s: %.0f%%\n", catalog.Text("volume"), *s.Volume)
	}
	if s.Transition != "" {
		fmt.Fprintf(out, "%s: %s\n", catalog.Text("transition"), catalog.Code("transition", s.Transition))
	}
	if s.StopReason != "" {
		fmt.Fprintf(out, "%s: %s\n", catalog.Text("reason"), catalog.Code("reason", s.StopReason))
	}
	return nil
}
