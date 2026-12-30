// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package ipc

import (
	"context"
	"encoding/json"
	"github.com/dfmpd/dfmpd/internal/credentials"
	"strings"
	"testing"
)

type secretFixture struct {
	value  string
	writes int
}

func (s *secretFixture) Read(context.Context, credentials.Reference) (string, error) {
	panic("public credential read forbidden")
}
func (s *secretFixture) Write(_ context.Context, _ credentials.Reference, v string) error {
	s.value = v
	s.writes++
	return nil
}
func (s *secretFixture) Delete(context.Context, credentials.Reference) error {
	s.value = ""
	return nil
}
func (s *secretFixture) Status(context.Context, credentials.Reference) (credentials.Status, error) {
	return credentials.Status{Configured: s.value != "", Backend: "fixture"}, nil
}
func TestCredentialPublicAPI(t *testing.T) {
	store := &secretFixture{}
	services := Services{Credentials: store}
	ctx := context.Background()
	frame := []byte(`{"jsonrpc":"2.0","id":1,"method":"credentials.write","params":{"instance_id":"test","ref":"login","value":"private-fixture-value"}}`)
	out := handleCredentials(ctx, nil, services, frame)
	data, e := json.Marshal(out)
	if e != nil || out.Error != nil || strings.Contains(string(data), "private-fixture-value") || store.writes != 1 {
		t.Fatal("write contract")
	}
	out = handleCredentials(ctx, nil, services, []byte(`{"jsonrpc":"2.0","id":2,"method":"credentials.status","params":{"instance_id":"test","ref":"login"}}`))
	data, e = json.Marshal(out)
	if e != nil || out.Error != nil || strings.Contains(string(data), "private-fixture-value") {
		t.Fatal("status leaked value")
	}
	out = handleCredentials(ctx, nil, services, []byte(`{"jsonrpc":"2.0","id":3,"method":"credentials.read","params":{"instance_id":"test","ref":"login"}}`))
	if out.Error == nil || out.Error.Code != -32601 {
		t.Fatal("read method must not exist")
	}
	if out = handleCredentials(ctx, nil, services, []byte(`{"jsonrpc":"2.0","method":"credentials.delete","params":{"instance_id":"test","ref":"login"}}`)); out != nil || store.value != "" {
		t.Fatal("notification semantics")
	}
}
