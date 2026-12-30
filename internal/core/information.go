// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package core

import (
	"context"
	"github.com/dfmpd/dfmpd/internal/media"
)

type informationUpdate struct {
	id       string
	metadata media.Metadata
}

// AdoptInformation serializes a host-observed result without advancing playback
// generation, replaying an operation or making a network call inside the actor.
func (c *Core) AdoptInformation(ctx context.Context, identity media.Identity, generation, sourceRevision uint64, id string, value media.Metadata) error {
	value.Artists = append([]string(nil), value.Artists...)
	if value.DurationSeconds != nil {
		v := *value.DurationSeconds
		value.DurationSeconds = &v
	}
	return c.submit(ctx, Command{Operation: adoptInformation, information: &informationUpdate{id, value}, Identity: identity, Generation: generation, SourceRevision: &sourceRevision}).err
}
