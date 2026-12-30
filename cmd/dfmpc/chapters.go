// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	sdkmedia "github.com/dfmpd/dfmpd-sdk/media"
	"github.com/dfmpd/dfmpd-sdk/metadata"
	"github.com/dfmpd/dfmpd/internal/core"
	"github.com/dfmpd/dfmpd/internal/i18n"
	"github.com/dfmpd/dfmpd/internal/ipc"
	"strconv"
)

func playChapter(ctx context.Context, socket string, index string) error {
	number, e := strconv.Atoi(index)
	if e != nil || number < 1 {
		return i18n.MessageError("error.chapter_number")
	}
	var state core.Snapshot
	if e = ipc.Call(ctx, socket, "player.state", nil, &state); e != nil {
		return e
	}
	if state.Current == nil {
		return i18n.MessageError("error.no_current_item")
	}
	ref := sdkmedia.Reference{InstanceID: state.Current.Identity.SourceID, Kind: "track", ID: state.Current.Identity.ItemID}
	var result struct {
		State    string             `json:"state"`
		Chapters []metadata.Chapter `json:"chapters"`
	}
	if e = ipc.Call(ctx, socket, "media.chapters", map[string]any{"subject": ref}, &result); e != nil {
		return e
	}
	if result.State != "value" {
		return i18n.MessageError("error.no_chapters")
	}
	if number > len(result.Chapters) {
		return i18n.MessageError("error.chapter_range")
	}
	return ipc.Call(ctx, socket, "player.set_position", map[string]any{"seconds": result.Chapters[number-1].Start, "boot_id": state.BootID, "generation": state.Generation}, nil)
}
