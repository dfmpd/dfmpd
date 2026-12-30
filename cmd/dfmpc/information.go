// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/dfmpd/dfmpd-sdk/artwork"
	"github.com/dfmpd/dfmpd-sdk/lyrics"
	"github.com/dfmpd/dfmpd-sdk/media"
	"github.com/dfmpd/dfmpd/internal/i18n"
	"github.com/dfmpd/dfmpd/internal/ipc"
	"io"
	"os"
)

func informationParams(args []string) (map[string]any, error) {
	p := map[string]any{}
	if len(args) == 0 {
		return p, nil
	}
	if len(args) != 2 {
		return nil, errors.New("use no arguments for current item, or INSTANCE ITEM")
	}
	ref := media.Reference{InstanceID: args[0], Kind: "track", ID: args[1]}
	if e := ref.Validate(); e != nil {
		return nil, e
	}
	p["subject"] = ref
	return p, nil
}
func fetchLyrics(ctx context.Context, socket string, args []string, out io.Writer, compact bool, catalog i18n.Catalog) error {
	p, e := informationParams(args)
	if e != nil {
		return e
	}
	p["offset"] = 0
	p["limit"] = lyrics.MaxChunk
	var data []byte
	var id string
	var total int
	for {
		var chunk lyrics.Chunk
		if e := ipc.Call(ctx, socket, "media.lyrics", p, &chunk); e != nil {
			return e
		}
		if chunk.Offset != len(data) || id != "" && (chunk.DocumentID != id || chunk.Total != total) {
			return errors.New("lyrics changed during transfer")
		}
		id = chunk.DocumentID
		total = chunk.Total
		data = append(data, chunk.Data...)
		if len(data) == total {
			break
		}
		if len(data) > lyrics.MaxDocument || len(chunk.Data) == 0 {
			return errors.New("invalid lyrics document")
		}
		p["subject"] = chunk.Subject
		p["document_id"] = id
		p["offset"] = len(data)
	}
	var doc lyrics.Document
	if json.Unmarshal(data, &doc) != nil {
		return errors.New("invalid lyrics document")
	}
	return writeResult(out, "media.lyrics", doc, compact, catalog)
}
func saveArtwork(ctx context.Context, socket, path string) error {
	var listing artwork.Listing
	if e := ipc.Call(ctx, socket, "media.artwork", nil, &listing); e != nil {
		return e
	}
	if len(listing.Items) == 0 {
		return errors.New("current item has no artwork")
	}
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	success := false
	defer func() {
		f.Close()
		if !success {
			os.Remove(path)
		}
	}()
	var offset, total int64
	var mime string
	for {
		var chunk artwork.Chunk
		p := map[string]any{"instance_id": listing.Subject.InstanceID, "id": listing.Items[0].ID, "offset": offset, "limit": artwork.MaxChunk}
		if e := ipc.Call(ctx, socket, "artwork.read", p, &chunk); e != nil {
			return e
		}
		if chunk.Offset != offset || chunk.ID != listing.Items[0].ID || total != 0 && (chunk.Total != total || chunk.MIME != mime) {
			return errors.New("artwork changed during transfer")
		}
		total = chunk.Total
		mime = chunk.MIME
		if _, e := f.Write(chunk.Data); e != nil {
			return e
		}
		offset += int64(len(chunk.Data))
		if offset == total {
			break
		}
		if offset > artwork.MaxImage || len(chunk.Data) == 0 {
			return errors.New("invalid artwork chunk")
		}
	}
	if e := f.Close(); e != nil {
		return e
	}
	success = true
	return nil
}
