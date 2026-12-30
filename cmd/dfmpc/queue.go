// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/dfmpd/dfmpd/internal/core"
	"github.com/dfmpd/dfmpd/internal/i18n"
	"github.com/dfmpd/dfmpd/internal/ipc"
)

// playQueue starts the first entry in the current queue, irrespective of the
// previous selection. Natural advancement and configured repeat/shuffle remain
// daemon-owned; the CLI never rebuilds the queue or sends the rest of its tracks.
func playQueue(ctx context.Context, socket string, out io.Writer, asJSON bool, catalog i18n.Catalog) error {
	var page core.QueueResult
	if e := ipc.Call(ctx, socket, "queue.list", map[string]int{"offset": 0, "limit": 1}, &page); e != nil {
		return e
	}
	if len(page.Entries) == 0 {
		if page.Total == 0 {
			return i18n.MessageError("error.queue_empty")
		}
		return errors.New("invalid queue page; inspect dfmpc queue list")
	}
	if len(page.Entries) != 1 || page.Entries[0].EntryID == "" || page.Offset != 0 || page.Total < 1 {
		return errors.New("invalid queue page; inspect dfmpc queue list")
	}
	// A concurrent edit must not quietly change which queue the user starts. On
	// conflict or timeout, return the original error; never choose again or retry.
	params := struct {
		EntryID  string `json:"entry_id"`
		Revision uint64 `json:"expected_revision"`
	}{page.Entries[0].EntryID, page.Revision}
	var result json.RawMessage
	if e := ipc.Call(ctx, socket, "queue.play", params, &result); e != nil {
		return e
	}
	return writeResult(out, "queue.play", result, asJSON, catalog)
}
