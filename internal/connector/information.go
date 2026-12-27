package connector

import (
	"context"
	"errors"
	"github.com/dfmpd/dfmpd-sdk/artwork"
	"github.com/dfmpd/dfmpd-sdk/media"
	"github.com/dfmpd/dfmpd-sdk/metadata"
	"github.com/dfmpd/dfmpd-sdk/protocol"
	"time"
)

// MetadataObservation is a provider result, not adopted Core state. Provenance
// is assigned by the host rather than accepted from a plugin's response.
type MetadataObservation struct {
	ProviderInstance string            `json:"provider_instance"`
	ObservedAt       time.Time         `json:"observed_at"`
	Document         metadata.Document `json:"document"`
}

func (s *Session) checkReference(ref media.Reference, category string, version int) error {
	if ref.Validate() != nil || ref.InstanceID != s.instanceID {
		return &protocol.Error{Code: protocol.InvalidInput, Message: "reference belongs to another instance"}
	}
	if s.caps.Categories[category].Version != version {
		return &protocol.Error{Code: protocol.Unsupported, Message: "unsupported category version"}
	}
	return nil
}
func (s *Session) Metadata(ctx context.Context, ref media.Reference) (MetadataObservation, error) {
	if e := s.checkReference(ref, "metadata", metadata.Version); e != nil {
		return MetadataObservation{}, e
	}
	var result metadata.Document
	if e := s.Call(ctx, "metadata.get", metadata.Query{Subject: ref}, &result); e != nil {
		return MetadataObservation{}, e
	}
	if result.Subject != ref {
		s.fail(errors.New("metadata response subject mismatch"))
		return MetadataObservation{}, s.breakErr
	}
	return MetadataObservation{ProviderInstance: s.instanceID, ObservedAt: time.Now(), Document: result}, nil
}
func (s *Session) Artwork(ctx context.Context, ref media.Reference) (artwork.Listing, error) {
	if e := s.checkReference(ref, "artwork", artwork.Version); e != nil {
		return artwork.Listing{}, e
	}
	var result artwork.Listing
	if e := s.Call(ctx, "artwork.list", artwork.Query{Subject: ref}, &result); e != nil {
		return artwork.Listing{}, e
	}
	if result.Subject != ref {
		s.fail(errors.New("artwork response subject mismatch"))
		return artwork.Listing{}, s.breakErr
	}
	return result, nil
}
func (s *Session) ReadArtwork(ctx context.Context, query artwork.Read) (artwork.Chunk, error) {
	if s.caps.Categories["artwork"].Version != artwork.Version {
		return artwork.Chunk{}, &protocol.Error{Code: protocol.Unsupported, Message: "unsupported artwork version"}
	}
	var result artwork.Chunk
	if e := s.Call(ctx, "artwork.read", query, &result); e != nil {
		return artwork.Chunk{}, e
	}
	if result.ID != query.ID || result.Offset != query.Offset || len(result.Data) > query.Limit {
		s.fail(errors.New("artwork response range mismatch"))
		return artwork.Chunk{}, s.breakErr
	}
	return result, nil
}
