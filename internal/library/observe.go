// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package library

import (
	"context"
	"github.com/dfmpd/dfmpd-sdk/media"
	"github.com/dfmpd/dfmpd/internal/core"
	coremedia "github.com/dfmpd/dfmpd/internal/media"
	"time"
)

// ObserveCurrent coalesces information work outside Core's playback actor. A
// track or source-registry change cancels older reads; adoption checks both.
func (l *Library) ObserveCurrent(parent context.Context, c *core.Core) func() {
	ctx, cancel := context.WithCancel(parent)
	events, unsubscribe := c.Subscribe()
	go func() {
		defer func() { unsubscribe() }()
		defer cancel()
		var stop context.CancelFunc
		defer func() {
			if stop != nil {
				stop()
			}
		}()
		var generation, revision uint64
		var identity coremedia.Identity
		for {
			select {
			case <-ctx.Done():
				return
			case state, ok := <-events:
				if !ok {
					unsubscribe()
					if stop != nil {
						stop()
						stop = nil
					}
					identity = coremedia.Identity{}
					select {
					case <-ctx.Done():
						return
					case <-l.lifetime.Done():
						return
					case <-time.After(100 * time.Millisecond):
					}
					events, unsubscribe = c.Subscribe()
					continue
				}
				if state.Current == nil {
					if stop != nil {
						stop()
						stop = nil
					}
					identity = coremedia.Identity{}
					continue
				}
				current := state.Current.Identity
				if current == identity && state.Generation == generation && state.SourceRevision == revision {
					continue
				}
				if stop != nil {
					stop()
				}
				identity, generation, revision = current, state.Generation, state.SourceRevision
				work, done := context.WithTimeout(ctx, 10*time.Second)
				stop = done
				go func(s core.Snapshot) {
					defer done()
					ref := media.Reference{InstanceID: s.Current.Identity.SourceID, Kind: "track", ID: s.Current.Identity.ItemID}
					observation, e := l.Metadata(work, ref)
					if e != nil {
						return
					}
					d := observation.Document
					_ = c.AdoptInformation(work, s.Current.Identity, s.Generation, s.SourceRevision, observation.InformationID, coremedia.Metadata{Title: d.Title, Artists: d.Artists, Album: d.Album, DurationSeconds: d.DurationSeconds})
				}(state)
			}
		}
	}()
	return cancel
}
