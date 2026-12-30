// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package connector

import (
	"context"
	"errors"
	"github.com/dfmpd/dfmpd-sdk/lyrics"
	"github.com/dfmpd/dfmpd-sdk/media"
	"github.com/dfmpd/dfmpd-sdk/protocol"
	"github.com/dfmpd/dfmpd-sdk/source"
)

func (s *Session) Healthy() bool {
	select {
	case <-s.broken:
		return false
	default:
		return !s.closed.Load()
	}
}
func (s *Session) Search(ctx context.Context, q source.Query) (source.Page, error) {
	if q.InstanceID != s.instanceID || s.caps.Categories["source"].Version != source.Version {
		return source.Page{}, &protocol.Error{Code: protocol.InvalidInput, Message: "source instance unavailable"}
	}
	var p source.Page
	if e := s.Call(ctx, "source.search", q, &p); e != nil {
		return p, e
	}
	if p.Offset != q.Offset || len(p.Items) > q.Limit {
		return p, errors.New("invalid source pagination")
	}
	for _, item := range p.Items {
		if item.Reference.InstanceID != s.instanceID {
			return source.Page{}, errors.New("source result instance mismatch")
		}
	}
	return p, nil
}

func (s *Session) Browse(ctx context.Context, q source.BrowseQuery) (source.Page, error) {
	if q.Validate() != nil || q.InstanceID != s.instanceID {
		return source.Page{}, &protocol.Error{Code: protocol.InvalidInput, Message: "invalid browse instance"}
	}
	if !s.caps.Supports("source.children") {
		return source.Page{}, &protocol.Error{Code: protocol.Unsupported, Message: "hierarchical browse unsupported"}
	}
	var page source.Page
	if e := s.Call(ctx, "source.children", q, &page); e != nil {
		return page, e
	}
	if page.Offset != q.Offset || len(page.Items) > q.Limit || page.NextOffset != nil && *page.NextOffset <= q.Offset {
		return source.Page{}, errors.New("invalid browse pagination")
	}
	for _, item := range page.Items {
		if item.Reference.InstanceID != s.instanceID {
			return source.Page{}, errors.New("browse instance mismatch")
		}
	}
	return page, nil
}

func (s *Session) Import(ctx context.Context, q source.ImportQuery) (source.Item, error) {
	if q.InstanceID != s.instanceID {
		return source.Item{}, &protocol.Error{Code: protocol.InvalidInput, Message: "invalid import instance"}
	}
	if !s.caps.Supports("source.import") {
		return source.Item{}, &protocol.Error{Code: protocol.Unsupported, Message: "URI import unsupported"}
	}
	var item source.Item
	if e := s.Call(ctx, "source.import", q, &item); e != nil {
		return item, e
	}
	if item.Reference.InstanceID != q.InstanceID || item.Reference.Kind != "track" || item.Metadata.Subject != item.Reference {
		return source.Item{}, errors.New("import reference mismatch")
	}
	return item, nil
}
func (s *Session) Resolve(ctx context.Context, ref media.Reference) (source.Descriptor, error) {
	if e := s.checkReference(ref, "source", source.Version); e != nil {
		return source.Descriptor{}, e
	}
	var d source.Descriptor
	if e := s.Call(ctx, "source.resolve", source.Resolve{Subject: ref}, &d); e != nil {
		return d, e
	}
	if d.Subject != ref {
		s.fail(errors.New("source descriptor reference mismatch"))
		return source.Descriptor{}, s.breakErr
	}
	return d, nil
}
func (s *Session) Lyrics(ctx context.Context, q lyrics.Query) (lyrics.Chunk, error) {
	if e := s.checkReference(q.Subject, "lyrics", lyrics.Version); e != nil {
		return lyrics.Chunk{}, e
	}
	var c lyrics.Chunk
	if e := s.Call(ctx, s.informationMethod("lyrics.get", "metadata.lyrics_get"), q, &c); e != nil {
		return c, e
	}
	if c.Subject != q.Subject || c.Offset != q.Offset || len(c.Data) > q.Limit || q.DocumentID != "" && c.DocumentID != q.DocumentID {
		return lyrics.Chunk{}, errors.New("lyrics response mismatch")
	}
	return c, nil
}

func (s *Session) Inspection(ctx context.Context, ref media.Reference) (source.Descriptor, error) {
	if e := s.checkReference(ref, "source", source.Version); e != nil {
		return source.Descriptor{}, e
	}
	var d source.Descriptor
	if e := s.Call(ctx, "source.inspect", source.Resolve{Subject: ref}, &d); e != nil {
		return d, e
	}
	if d.Subject != ref || d.Kind != "http" {
		s.fail(errors.New("inspection subject mismatch"))
		return source.Descriptor{}, s.breakErr
	}
	return d, nil
}
