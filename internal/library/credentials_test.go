// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package library

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/dfmpd/dfmpd/internal/connector"
	"github.com/dfmpd/dfmpd/internal/credentials"
	resolver "github.com/dfmpd/dfmpd/internal/source"
	"strings"
	"testing"
)

type credentialFixture struct{ locked bool }

func (s *credentialFixture) Read(context.Context, credentials.Reference) (string, error) {
	if s.locked {
		return "", &credentials.Error{Code: credentials.Locked}
	}
	return "fixture-secret", nil
}
func (s *credentialFixture) Write(context.Context, credentials.Reference, string) error { return nil }
func (s *credentialFixture) Delete(context.Context, credentials.Reference) error        { return nil }
func (s *credentialFixture) Status(context.Context, credentials.Reference) (credentials.Status, error) {
	return credentials.Status{}, nil
}
func TestCredentialInitializationAndRecovery(t *testing.T) {
	ctx := t.Context()
	option := fixture(t, "account", `{"require_secret":true}`)
	option.SecretRefs = map[string]string{"password": "login"}
	store := &credentialFixture{locked: true}
	l, e := OpenWithAvailability(ctx, []connector.Options{option}, true, store)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	before := l.Instances()
	if len(before) != 1 || before[0].Healthy || before[0].Error != string(credentials.Locked) {
		t.Fatal("locked startup status lost")
	}
	store.locked = false
	apply := func(_ context.Context, _ map[string]resolver.Resolver, _ []string, install func() error) error {
		return install()
	}
	if _, e = l.Reload(ctx, []connector.Options{option}, "", apply); e != nil {
		t.Fatal(e)
	}
	after := l.Instances()
	if len(after) != 1 || !after[0].Healthy {
		t.Fatal("explicit recovery failed")
	}
	wire, e := json.Marshal(after)
	if e != nil || strings.Contains(string(wire), "fixture-secret") {
		t.Fatal("secret exposed in instance status")
	}
	store.locked = true
	_, e = l.Reload(ctx, []connector.Options{option}, "", apply)
	var credentialError *credentials.Error
	if !errors.As(e, &credentialError) || credentialError.Code != credentials.Locked || !l.Instances()[0].Healthy {
		t.Fatal("failed credential reload did not preserve safe kind and old session")
	}
	l.mu.Lock()
	retained := string(l.sessions["account"].options.Settings)
	l.mu.Unlock()
	if strings.Contains(retained, "fixture-secret") {
		t.Fatal("injected secret retained in registry")
	}
}
