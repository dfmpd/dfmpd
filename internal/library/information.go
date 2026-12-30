// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/dfmpd/dfmpd-sdk/media"
	"github.com/dfmpd/dfmpd-sdk/metadata"
	"github.com/dfmpd/dfmpd-sdk/protocol"
	"github.com/dfmpd/dfmpd/internal/connector"
	"slices"
	"time"
)

type informationKey struct {
	subject  media.Reference
	revision uint64
}
type cachedInformation struct {
	value   connector.MetadataObservation
	expires time.Time
}

func (l *Library) SetMetadataProviders(ids []string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	seen := map[string]bool{}
	if len(ids) > 8 {
		return errors.New("metadata provider limit")
	}
	for _, id := range ids {
		entry := l.sessions[id]
		if seen[id] || entry == nil || entry.options.Required["metadata"] != 1 {
			return errors.New("invalid metadata provider selection")
		}
		seen[id] = true
	}
	l.metadataProviders = append([]string(nil), ids...)
	return nil
}
func cloneInformation(v connector.MetadataObservation) connector.MetadataObservation {
	raw, _ := json.Marshal(v)
	var copy connector.MetadataObservation
	_ = json.Unmarshal(raw, &copy)
	return copy
}
func statusKind(e error) string {
	if e == nil {
		return "value"
	}
	if errors.Is(e, context.DeadlineExceeded) {
		return "timed_out"
	}
	if errors.Is(e, context.Canceled) {
		return "canceled"
	}
	var p *protocol.Error
	if errors.As(e, &p) {
		return string(p.Code)
	}
	return "unavailable"
}
func (l *Library) information(ctx context.Context, subject media.Reference, refresh bool) (connector.MetadataObservation, error) {
	if subject.Validate() != nil {
		return connector.MetadataObservation{}, &protocol.Error{Code: protocol.InvalidInput, Message: "invalid metadata subject"}
	}
	select {
	case l.informationGate <- struct{}{}:
		defer func() { <-l.informationGate }()
	case <-ctx.Done():
		return connector.MetadataObservation{}, ctx.Err()
	case <-l.lifetime.Done():
		return connector.MetadataObservation{}, &protocol.Error{Code: protocol.Unavailable, Message: "library closed"}
	}
	l.mu.Lock()
	key := informationKey{subject, l.revision}
	cached, ok := l.informationCache[key]
	providers := append([]string(nil), l.metadataProviders...)
	l.mu.Unlock()
	if ok && !refresh && time.Now().Before(cached.expires) {
		return cloneInformation(cached.value), nil
	}
	origin, call, release, e := l.acquire(ctx, subject.InstanceID)
	if e != nil {
		return connector.MetadataObservation{}, e
	}
	defer release()
	primaryContext, primaryCancel := context.WithTimeout(call, 3*time.Second)
	primary, primaryErr := origin.Metadata(primaryContext, subject)
	primaryCancel()
	result := connector.MetadataObservation{ProviderInstance: subject.InstanceID, ObservedAt: time.Now(), Document: metadata.Document{Subject: subject}, Fields: map[string]string{}}
	result.Providers = append(result.Providers, connector.ProviderStatus{InstanceID: subject.InstanceID, Status: statusKind(primaryErr)})
	valid := primaryErr == nil
	if valid {
		mergeInformation(&result, primary)
	}
	if len(providers) > 0 && subject.Kind == "track" {
		inspectContext, inspectCancel := context.WithTimeout(call, 6*time.Second)
		defer inspectCancel()
		for _, id := range providers {
			if id == subject.InstanceID {
				continue
			}
			supplemental, work, done, e := l.acquire(inspectContext, id)
			if e != nil {
				result.Providers = append(result.Providers, connector.ProviderStatus{InstanceID: id, Status: statusKind(e)})
				continue
			}
			func() {
				defer done()
				if !supplemental.Capabilities().Supports("metadata.inspect") || !origin.Capabilities().Supports("source.inspect") {
					result.Providers = append(result.Providers, connector.ProviderStatus{InstanceID: id, Status: "unsupported"})
					return
				}
				resource, e := origin.Inspection(work, subject)
				if e != nil {
					result.Providers = append(result.Providers, connector.ProviderStatus{InstanceID: id, Status: statusKind(e)})
					return
				}
				location, e := l.relay.PublishInspection(work, resource, metadata.MaxInspectionBytes)
				if e != nil {
					result.Providers = append(result.Providers, connector.ProviderStatus{InstanceID: id, Status: "unavailable"})
					return
				}
				defer l.relay.Revoke(location)
				observation, e := supplemental.InspectMetadata(work, metadata.Inspection{Subject: subject, ResourceURL: location, MaxBytes: metadata.MaxInspectionBytes})
				result.Providers = append(result.Providers, connector.ProviderStatus{InstanceID: id, Status: statusKind(e)})
				if e == nil {
					mergeInformation(&result, observation)
					valid = true
				}
			}()
		}
	}
	if e := ctx.Err(); e != nil {
		return connector.MetadataObservation{}, e
	}
	if !valid {
		if primaryErr != nil {
			return connector.MetadataObservation{}, primaryErr
		}
		return connector.MetadataObservation{}, &protocol.Error{Code: protocol.NotFound, Message: "information not found"}
	}
	data, e := json.Marshal(result)
	if e != nil || len(data) > 48*1024 {
		return connector.MetadataObservation{}, &protocol.Error{Code: protocol.Unavailable, Message: "information exceeds size limit"}
	}
	digest := sha256.Sum256(data)
	result.InformationID = hex.EncodeToString(digest[:])
	l.mu.Lock()
	defer l.mu.Unlock()
	if key.revision != l.revision {
		return connector.MetadataObservation{}, &protocol.Error{Code: protocol.Unavailable, Message: "information provider registry changed"}
	}
	if _, ok := l.informationCache[key]; !ok {
		if len(l.informationOrder) >= 16 {
			delete(l.informationCache, l.informationOrder[0])
			l.informationOrder = l.informationOrder[1:]
		}
		l.informationOrder = append(l.informationOrder, key)
	}
	l.informationCache[key] = cachedInformation{cloneInformation(result), time.Now().Add(5 * time.Minute)}
	return result, nil
}
func mergeInformation(out *connector.MetadataObservation, observation connector.MetadataObservation) {
	d := observation.Document
	for _, facet := range d.Evaluated {
		if !slices.Contains(out.Document.Evaluated, facet) {
			out.Document.Evaluated = append(out.Document.Evaluated, facet)
		}
	}
	target := &out.Document
	provider := observation.ProviderInstance
	if target.Title == "" && d.Title != "" {
		target.Title = d.Title
		out.Fields["title"] = provider
	}
	if len(target.Artists) == 0 && len(d.Artists) > 0 {
		target.Artists = append([]string(nil), d.Artists...)
		out.Fields["artists"] = provider
	}
	if target.Album == "" && d.Album != "" {
		target.Album = d.Album
		out.Fields["album"] = provider
	}
	if target.DurationSeconds == nil && d.DurationSeconds != nil {
		v := *d.DurationSeconds
		target.DurationSeconds = &v
		out.Fields["duration_seconds"] = provider
	}
	// A chapter set is adopted atomically from the exact inspected Source bytes;
	// never mix timelines or infer an equivalent release from track names.
	if len(target.Chapters) == 0 && len(d.Chapters) > 0 {
		target.Chapters = append([]metadata.Chapter(nil), d.Chapters...)
		out.Fields["chapters"] = provider
	}
	if len(target.Credits) == 0 && len(d.Credits) > 0 {
		target.Credits = append([]metadata.Credit(nil), d.Credits...)
		out.Fields["credits"] = provider
	}
	if len(target.ExternalIDs) == 0 && len(d.ExternalIDs) > 0 {
		target.ExternalIDs = append([]media.ExternalID(nil), d.ExternalIDs...)
		out.Fields["external_ids"] = provider
	}
}

// RefreshMetadata is a bounded explicit read, never a replay of a mutation.
func (l *Library) RefreshMetadata(ctx context.Context, subject media.Reference) (connector.MetadataObservation, error) {
	return l.information(ctx, subject, true)
}
