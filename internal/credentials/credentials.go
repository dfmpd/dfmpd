// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package credentials defines host-owned secret references and lifecycle. It
// exposes no OS object paths and grants plugins no arbitrary secret-read API.
package credentials

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

const MaxSecret = 16 * 1024

type Code string

const (
	Missing     Code = "credential_missing"
	Locked      Code = "credential_locked"
	Unavailable Code = "credential_unavailable"
	Denied      Code = "credential_denied"
	Interaction Code = "credential_interaction_required"
	Conflict    Code = "credential_conflict"
	Invalid     Code = "credential_invalid_input"
)

type Error struct{ Code Code }

func (e *Error) Error() string { return string(e.Code) }

type Reference struct {
	InstanceID string `json:"instance_id"`
	ID         string `json:"ref"`
}

func (r Reference) Validate() error {
	for i, s := range []string{r.InstanceID, r.ID} {
		max := 128
		if i == 0 {
			max = 64
		}
		if s == "" || len(s) > max || !utf8.ValidString(s) || strings.ContainsAny(s, "/\\\x00\r\n") || s == "." || s == ".." {
			return &Error{Invalid}
		}
	}
	return nil
}

type Status struct {
	Configured bool   `json:"configured"`
	Locked     bool   `json:"locked"`
	Backend    string `json:"backend"`
}
type Store interface {
	Read(context.Context, Reference) (string, error) // host configuration only, never public IPC
	Write(context.Context, Reference, string) error
	Delete(context.Context, Reference) error
	Status(context.Context, Reference) (Status, error)
}

func ValidateBindings(instance string, refs map[string]string) error {
	if len(refs) > 8 {
		return &Error{Invalid}
	}
	for field, id := range refs {
		if field == "" {
			return &Error{Invalid}
		}
		for _, c := range field {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
				return &Error{Invalid}
			}
		}
		if e := (Reference{InstanceID: instance, ID: id}).Validate(); e != nil {
			return e
		}
	}
	return nil
}

// Resolve injects explicitly bound top-level fields into a private, temporary
// initialization object. Plain values and references for the same field conflict.
func Resolve(ctx context.Context, store Store, instance string, settings json.RawMessage, refs map[string]string) (json.RawMessage, error) {
	if e := ValidateBindings(instance, refs); e != nil {
		return nil, e
	}
	if len(settings) == 0 {
		settings = json.RawMessage(`{}`)
	}
	if len(refs) == 0 {
		return settings, nil
	}
	if store == nil {
		return nil, &Error{Unavailable}
	}
	values := map[string]json.RawMessage{}
	if json.Unmarshal(settings, &values) != nil || values == nil {
		return nil, &Error{Invalid}
	}
	for field, id := range refs {
		if _, exists := values[field]; exists {
			return nil, &Error{Conflict}
		}
		value, e := store.Read(ctx, Reference{InstanceID: instance, ID: id})
		if e != nil {
			return nil, e
		}
		if value == "" || len(value) > MaxSecret || !utf8.ValidString(value) {
			return nil, &Error{Invalid}
		}
		values[field], e = json.Marshal(value)
		if e != nil {
			return nil, &Error{Invalid}
		}
	}
	data, e := json.Marshal(values)
	if e != nil || len(data) > 60*1024 {
		return nil, &Error{Invalid}
	}
	return data, nil
}
