// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package media contains provisional internal media values, not a plugin schema.
package media

// Identity names an item within a configured Source instance. ItemID is opaque
// to Core. It is never a resolved delivery URL.
type Identity struct {
	SourceID string `json:"source_id"`
	ItemID   string `json:"item_id"`
}

type Metadata struct {
	Title           string   `json:"title,omitempty"`
	Artists         []string `json:"artists,omitempty"`
	Album           string   `json:"album,omitempty"`
	DurationSeconds *float64 `json:"duration_seconds,omitempty"`
}

// Descriptor is transient and private to the Source -> Playback path. It must
// never be stored in a queue or serialized into public client state.
// Local-file and HTTP are supported; Release is an internal resource callback,
// never serialized into a plugin or client contract.
type Descriptor struct {
	Release  func()
	Kind     string
	Location string
	Metadata Metadata
}
