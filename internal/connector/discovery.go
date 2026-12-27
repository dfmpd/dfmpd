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
	if e := s.Call(ctx, "lyrics.get", q, &c); e != nil {
		return c, e
	}
	if c.Subject != q.Subject || c.Offset != q.Offset || len(c.Data) > q.Limit || q.DocumentID != "" && c.DocumentID != q.DocumentID {
		return lyrics.Chunk{}, errors.New("lyrics response mismatch")
	}
	return c, nil
}
