// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package library

import (
	"context"
	ref "github.com/dfmpd/dfmpd-sdk/media"
	"github.com/dfmpd/dfmpd-sdk/protocol"
	"github.com/dfmpd/dfmpd-sdk/source"
	"github.com/dfmpd/dfmpd/internal/media"
)

func (l *Library) Browse(ctx context.Context, q source.BrowseQuery) (source.Page, error) {
	if q.InstanceID == "" {
		q.InstanceID = l.Default()
	}
	s, ctx, release, e := l.acquire(ctx, q.InstanceID)
	if e != nil {
		return source.Page{}, e
	}
	defer release()
	if q.Validate() != nil {
		return source.Page{}, &protocol.Error{Code: protocol.InvalidInput, Message: "invalid browse query"}
	}
	return s.Browse(ctx, q)
}

func (l *Library) Import(ctx context.Context, q source.ImportQuery) (source.Item, error) {
	if q.InstanceID == "" {
		l.mu.Lock()
		if current := l.sessions[l.selected]; current != nil && current.session != nil && current.session.Healthy() && current.session.Capabilities().Supports("source.import") {
			q.InstanceID = l.selected
		} else {
			for id, entry := range l.sessions {
				if entry.session != nil && entry.session.Healthy() && entry.session.Capabilities().Supports("source.import") {
					if q.InstanceID != "" {
						l.mu.Unlock()
						return source.Item{}, &protocol.Error{Code: protocol.InvalidInput, Message: "multiple URI import instances; select one explicitly"}
					}
					q.InstanceID = id
				}
			}
		}
		l.mu.Unlock()
		if q.InstanceID == "" {
			return source.Item{}, &protocol.Error{Code: protocol.Unsupported, Message: "no URI import instance is configured"}
		}
	}
	s, ctx, release, e := l.acquire(ctx, q.InstanceID)
	if e != nil {
		return source.Item{}, e
	}
	defer release()
	return s.Import(ctx, q)
}

// Collection fully validates bounded remote pages before the caller mutates the
// queue. The remote API may not offer a snapshot revision: no such guarantee is
// claimed. No delivery URL is resolved during expansion.
func (l *Library) Collection(ctx context.Context, parent ref.Reference, max int) ([]media.Identity, error) {
	if parent.Validate() != nil || parent.Kind != "album" && parent.Kind != "playlist" {
		return nil, &protocol.Error{Code: protocol.InvalidInput, Message: "invalid collection"}
	}
	query := source.BrowseQuery{InstanceID: parent.InstanceID, Parent: &parent, Limit: source.MaxLimit}
	identities := []media.Identity{}
	// Keep one session lease across pagination so a concurrent reload cannot mix
	// pages from different accounts or connector sessions.
	s, ctx, release, e := l.acquire(ctx, parent.InstanceID)
	if e != nil {
		return nil, e
	}
	defer release()
	for {
		page, e := s.Browse(ctx, query)
		if e != nil {
			return nil, e
		}
		if len(identities)+len(page.Items) > max {
			return nil, &protocol.Error{Code: protocol.InvalidInput, Message: "collection exceeds queue capacity"}
		}
		for _, item := range page.Items {
			if item.Reference.Kind != "track" || item.Reference.InstanceID != parent.InstanceID {
				return nil, &protocol.Error{Code: protocol.Unavailable, Message: "invalid collection item"}
			}
			identities = append(identities, media.Identity{SourceID: item.Reference.InstanceID, ItemID: item.Reference.ID})
		}
		if page.NextOffset == nil {
			break
		}
		if len(page.Items) == 0 || *page.NextOffset <= query.Offset || len(identities) >= max {
			return nil, &protocol.Error{Code: protocol.InvalidInput, Message: "collection pagination exceeds limits"}
		}
		query.Offset = *page.NextOffset
		if query.Validate() != nil {
			return nil, &protocol.Error{Code: protocol.InvalidInput, Message: "invalid collection pagination"}
		}
	}
	if len(identities) == 0 {
		return nil, &protocol.Error{Code: protocol.NotFound, Message: "collection is empty"}
	}
	return identities, nil
}
