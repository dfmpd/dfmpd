// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package credentials

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

type memory struct {
	value string
	err   error
}

func (m *memory) Read(context.Context, Reference) (string, error)   { return m.value, m.err }
func (m *memory) Write(context.Context, Reference, string) error    { return nil }
func (m *memory) Delete(context.Context, Reference) error           { return nil }
func (m *memory) Status(context.Context, Reference) (Status, error) { return Status{}, nil }
func TestResolveBindings(t *testing.T) {
	ctx := context.Background()
	m := &memory{value: "fixture-password"}
	got, e := Resolve(ctx, m, "account", json.RawMessage(`{"username":"public"}`), map[string]string{"password": "login"})
	if e != nil {
		t.Fatal(e)
	}
	var fields map[string]string
	if json.Unmarshal(got, &fields) != nil || fields["password"] != m.value || fields["username"] != "public" {
		t.Fatal("binding lost")
	}
	_, e = Resolve(ctx, m, "account", json.RawMessage(`{"password":"plain"}`), map[string]string{"password": "login"})
	var ce *Error
	if !errors.As(e, &ce) || ce.Code != Conflict {
		t.Fatal("expected conflict")
	}
	m.err = &Error{Locked}
	_, e = Resolve(ctx, m, "account", nil, map[string]string{"password": "login"})
	if !errors.As(e, &ce) || ce.Code != Locked {
		t.Fatal("locked error lost")
	}
	_, e = Resolve(ctx, nil, "account", nil, map[string]string{"password": "login"})
	if !errors.As(e, &ce) || ce.Code != Unavailable {
		t.Fatal("missing backend must fail")
	}
}
