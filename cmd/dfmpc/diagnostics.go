package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/dfmpd/dfmpd/internal/core"
	"github.com/dfmpd/dfmpd/internal/ipc"
)

// doctor inspects the existing daemon; it never starts a process or reads secrets.
func doctor(ctx context.Context, socket string, out io.Writer, compact bool) error {
	report := struct {
		Socket            string `json:"socket"`
		Connected         bool   `json:"connected"`
		Playback          string `json:"playback"`
		Connectors        int    `json:"connectors"`
		HealthyConnectors int    `json:"healthy_connectors"`
		Advice            string `json:"advice,omitempty"`
	}{Socket: socket, Playback: "unknown"}
	failure := error(nil)
	var info json.RawMessage
	if e := ipc.Call(ctx, socket, "daemon.info", nil, &info); e != nil {
		report.Advice = "systemctl --user status dfmpd.service; journalctl --user -u dfmpd.service -n 50"
		failure = errors.New("daemon unavailable; start it with systemctl --user start dfmpd.service")
	} else {
		report.Connected = true
		var state core.Snapshot
		if e := ipc.Call(ctx, socket, "player.state", nil, &state); e != nil {
			report.Advice = "cannot read player state"
			failure = errors.New("player state unavailable")
		} else {
			report.Playback = string(state.State)
			if state.State == "failed" || state.Outcome == "unknown" || time.Since(state.ObservedAt) > 10*time.Second {
				failure = errors.New("playback unavailable or state uncertain")
				report.Advice = "inspect daemon logs; explicit play or stop is needed after an unknown outcome"
			}
		}
		var instances []struct {
			Healthy bool `json:"healthy"`
		}
		if e := ipc.Call(ctx, socket, "connector.list", nil, &instances); e != nil {
			failure = errors.New("connector state unavailable")
		} else {
			report.Connectors = len(instances)
			for _, v := range instances {
				if v.Healthy {
					report.HealthyConnectors++
				}
			}
			if report.Connectors != report.HealthyConnectors {
				failure = errors.New("some connectors are unavailable")
				report.Advice = "inspect instances and trusted configuration; reconnect explicitly with dfmpc reload"
			}
		}
	}
	if compact {
		if e := json.NewEncoder(out).Encode(report); e != nil {
			return e
		}
	} else {
		if _, e := fmt.Fprintf(out, "Daemon: %t\nSocket: %s\nPlayback: %s\nConnectors: %d/%d healthy\n", report.Connected, report.Socket, report.Playback, report.HealthyConnectors, report.Connectors); e != nil {
			return e
		}
		if report.Advice != "" {
			fmt.Fprintln(out, report.Advice)
		}
	}
	return failure
}
func printState(out io.Writer, s core.Snapshot) error {
	title := "(no selected track)"
	if s.Current != nil {
		title = s.Current.Metadata.Title
		if title == "" {
			title = s.Current.Identity.ItemID
		}
	} else if s.SessionActive {
		title = "(direct playback)"
	}
	_, e := fmt.Fprintf(out, "%s  %s\n", s.State, title)
	if e != nil {
		return e
	}
	if s.Current != nil {
		fmt.Fprintf(out, "Source: %s  Queue entry: %s\n", s.Current.Identity.SourceID, s.Current.EntryID)
	}
	if s.Position != nil {
		fmt.Fprintf(out, "Position: %.1fs", *s.Position)
		if s.Duration != nil {
			fmt.Fprintf(out, " / %.1fs", *s.Duration)
		}
		fmt.Fprintln(out)
	}
	if s.Volume != nil {
		fmt.Fprintf(out, "Volume: %.0f%%\n", *s.Volume)
	}
	if s.Transition != "" {
		fmt.Fprintf(out, "Transition: %s\n", s.Transition)
	}
	if s.StopReason != "" {
		fmt.Fprintf(out, "Reason: %s\n", s.StopReason)
	}
	return nil
}
