// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package connector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/dfmpd/dfmpd-sdk/artwork"
	"github.com/dfmpd/dfmpd-sdk/media"
	"github.com/dfmpd/dfmpd-sdk/metadata"
	"github.com/dfmpd/dfmpd-sdk/protocol"
	"time"
)

// MetadataObservation is a provider result at the session boundary. The library
// may add host-owned field provenance when returning an adopted aggregate.
// Provider/session provenance is never accepted from a plugin response.
type MetadataObservation struct {
	InformationID    string            `json:"information_id,omitempty"`
	Fields           map[string]string `json:"field_providers,omitempty"`
	Providers        []ProviderStatus  `json:"providers,omitempty"`
	ProviderInstance string            `json:"provider_instance"`
	ObservedAt       time.Time         `json:"observed_at"`
	Document         metadata.Document `json:"document"`
}

func (s *Session) checkReference(ref media.Reference, category string, version int) error {
	if ref.Validate() != nil || ref.InstanceID != s.instanceID {
		return &protocol.Error{Code: protocol.InvalidInput, Message: "reference belongs to another instance"}
	}
	if !s.supportsCategory(category, version) {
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
	if e := s.Call(ctx, s.informationMethod("artwork.list", "metadata.artwork_list"), artwork.Query{Subject: ref}, &result); e != nil {
		return artwork.Listing{}, e
	}
	if result.Subject != ref {
		s.fail(errors.New("artwork response subject mismatch"))
		return artwork.Listing{}, s.breakErr
	}
	return result, nil
}
func (s *Session) ReadArtwork(ctx context.Context, query artwork.Read) (artwork.Chunk, error) {
	if !s.supportsCategory("artwork", artwork.Version) {
		return artwork.Chunk{}, &protocol.Error{Code: protocol.Unsupported, Message: "unsupported artwork version"}
	}
	var result artwork.Chunk
	if e := s.Call(ctx, s.informationMethod("artwork.read", "metadata.artwork_read"), query, &result); e != nil {
		return artwork.Chunk{}, e
	}
	if result.ID != query.ID || result.Offset != query.Offset || len(result.Data) > query.Limit {
		s.fail(errors.New("artwork response range mismatch"))
		return artwork.Chunk{}, s.breakErr
	}
	return result, nil
}

func (s *Session) InspectMetadata(ctx context.Context, q metadata.Inspection) (MetadataObservation, error) {
	if q.Subject.Validate() != nil || s.caps.Categories["metadata"].Version != metadata.Version {
		return MetadataObservation{}, &protocol.Error{Code: protocol.InvalidInput, Message: "invalid inspection"}
	}
	var d metadata.Document
	if e := s.Call(ctx, "metadata.inspect", q, &d); e != nil {
		return MetadataObservation{}, e
	}
	encoded, _ := json.Marshal(d)
	if d.Subject != q.Subject || bytes.Contains(encoded, []byte(q.ResourceURL)) {
		s.fail(errors.New("inspection metadata mismatch"))
		return MetadataObservation{}, s.breakErr
	}
	return MetadataObservation{ProviderInstance: s.instanceID, ObservedAt: time.Now(), Document: d}, nil
}

type ProviderStatus struct {
	InstanceID string `json:"instance_id"`
	Status     string `json:"status"`
}
