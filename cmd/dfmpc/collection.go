package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/dfmpd/dfmpd/internal/core"
	"github.com/dfmpd/dfmpd/internal/i18n"
	"github.com/dfmpd/dfmpd/internal/ipc"
)

func playCollection(ctx context.Context, socket, kind, instance, id string, out io.Writer, compact bool) error {
	var added core.QueueResult
	params := map[string]any{"subject": map[string]string{"instance_id": instance, "kind": kind, "id": id}}
	if e := ipc.Call(ctx, socket, "queue.add_collection", params, &added); e != nil {
		return e
	}
	if len(added.AddedEntryIDs) == 0 {
		return fmt.Errorf("collection added no playable entries")
	}
	var result json.RawMessage
	if e := ipc.Call(ctx, socket, "queue.play", map[string]string{"entry_id": added.AddedEntryIDs[0]}, &result); e != nil {
		return &i18n.QueuedError{Cause: e}
	}
	encoder := json.NewEncoder(out)
	if !compact {
		encoder.SetIndent("", "  ")
	}
	return encoder.Encode(result)
}

func playURI(ctx context.Context, socket, instance, uri string, out io.Writer, compact bool) error {
	var added core.QueueResult
	if e := ipc.Call(ctx, socket, "queue.import_uri", map[string]string{"instance_id": instance, "uri": uri}, &added); e != nil {
		return e
	}
	if len(added.Entries) != 1 {
		return fmt.Errorf("URI import returned no entry")
	}
	var result json.RawMessage
	if e := ipc.Call(ctx, socket, "queue.play", map[string]string{"entry_id": added.Entries[0].EntryID}, &result); e != nil {
		return &i18n.QueuedError{Cause: e}
	}
	encoder := json.NewEncoder(out)
	if !compact {
		encoder.SetIndent("", "  ")
	}
	return encoder.Encode(result)
}
