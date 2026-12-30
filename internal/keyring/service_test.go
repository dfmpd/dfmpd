// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package keyring

import (
	"bufio"
	"context"
	"errors"
	"github.com/dfmpd/dfmpd/internal/credentials"
	"github.com/godbus/dbus/v5"
	"os/exec"
	"sync"
	"testing"
)

type fixture struct {
	mu        sync.Mutex
	value     []byte
	locked    bool
	duplicate bool
}

const itemPath = dbus.ObjectPath("/fixture/item")
const sessionPath = dbus.ObjectPath("/fixture/session")

func (f *fixture) SearchItems(attrs map[string]string) ([]dbus.ObjectPath, []dbus.ObjectPath, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if attrs["application"] != "dfmpd" || attrs["instance"] != "test" || attrs["credential_ref"] != "login" {
		return nil, nil, nil
	}
	if f.duplicate {
		return []dbus.ObjectPath{itemPath, itemPath}, nil, nil
	}
	if f.value == nil {
		return nil, nil, nil
	}
	if f.locked {
		return nil, []dbus.ObjectPath{itemPath}, nil
	}
	return []dbus.ObjectPath{itemPath}, nil, nil
}
func (f *fixture) OpenSession(algorithm string, input dbus.Variant) (dbus.Variant, dbus.ObjectPath, *dbus.Error) {
	if algorithm != "plain" {
		return dbus.MakeVariant(""), "/", dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", nil)
	}
	return dbus.MakeVariant(""), sessionPath, nil
}
func (f *fixture) GetSecret(path dbus.ObjectPath) (secret, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return secret{path, []byte{}, append([]byte{}, f.value...), "text/plain"}, nil
}
func (f *fixture) SetSecret(s secret) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.value = append([]byte{}, s.Value...)
	return nil
}
func (f *fixture) Delete() (dbus.ObjectPath, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.value = nil
	return "/", nil
}
func (f *fixture) ReadAlias(name string) (dbus.ObjectPath, *dbus.Error) {
	return "/fixture/collection", nil
}
func (f *fixture) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return dbus.MakeVariant(f.locked), nil
}
func (f *fixture) CreateItem(properties map[string]dbus.Variant, value secret, replace bool) (dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.value = append([]byte{}, value.Value...)
	return itemPath, "/", nil
}
func (f *fixture) Close() *dbus.Error { return nil }
func TestPrivateSecretService(t *testing.T) {
	binary, e := exec.LookPath("dbus-daemon")
	if e != nil {
		t.Skip("dbus-daemon unavailable")
	}
	cmd := exec.Command(binary, "--session", "--nofork", "--print-address=1")
	pipe, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	scanner := bufio.NewScanner(pipe)
	if !scanner.Scan() {
		t.Fatal("private bus address missing")
	}
	address := scanner.Text()
	host, e := dbus.Connect(address)
	if e != nil {
		t.Fatal(e)
	}
	defer host.Close()
	if _, e = host.RequestName(destination, dbus.NameFlagDoNotQueue); e != nil {
		t.Fatal(e)
	}
	fixture := &fixture{value: []byte("private-test-value")}
	for _, entry := range []struct {
		path  dbus.ObjectPath
		iface string
	}{{servicePath, service}, {itemPath, itemInterface}, {sessionPath, "org.freedesktop.Secret.Session"}, {"/fixture/collection", collectionInterface}, {"/fixture/collection", "org.freedesktop.DBus.Properties"}} {
		if e = host.Export(fixture, entry.path, entry.iface); e != nil {
			t.Fatal(e)
		}
	}
	store := &Store{dial: func(ctx context.Context) (*dbus.Conn, error) { return dbus.Connect(address, dbus.WithContext(ctx)) }}
	ctx := context.Background()
	ref := credentials.Reference{InstanceID: "test", ID: "login"}
	status, e := store.Status(ctx, ref)
	if e != nil || !status.Configured || status.Locked {
		t.Fatal("status failed", e)
	}
	value, e := store.Read(ctx, ref)
	if e != nil || value != "private-test-value" {
		t.Fatal("read failed", e)
	}
	if e = store.Write(ctx, ref, "updated-test-value"); e != nil {
		t.Fatal(e)
	}
	value, e = store.Read(ctx, ref)
	if e != nil || value != "updated-test-value" {
		t.Fatal("write failed", e)
	}
	fixture.mu.Lock()
	fixture.locked = true
	fixture.mu.Unlock()
	for _, call := range []func() error{func() error { _, e := store.Read(ctx, ref); return e }, func() error { return store.Write(ctx, ref, "blocked") }, func() error { return store.Delete(ctx, ref) }} {
		var ce *credentials.Error
		if e = call(); !errors.As(e, &ce) || ce.Code != credentials.Locked {
			t.Fatal("locked operation accepted", e)
		}
	}
	fixture.mu.Lock()
	fixture.locked = false
	fixture.duplicate = true
	fixture.mu.Unlock()
	var ce *credentials.Error
	if _, e = store.Read(ctx, ref); !errors.As(e, &ce) || ce.Code != credentials.Conflict {
		t.Fatal("duplicate not rejected", e)
	}
	fixture.mu.Lock()
	fixture.duplicate = false
	fixture.mu.Unlock()
	if e = store.Delete(ctx, ref); e != nil {
		t.Fatal(e)
	}
	if _, e = store.Read(ctx, ref); !errors.As(e, &ce) || ce.Code != credentials.Missing {
		t.Fatal("missing not distinguished", e)
	}
	if e = store.Write(ctx, ref, "created-test-value"); e != nil {
		t.Fatal("create", e)
	}
	value, e = store.Read(ctx, ref)
	if e != nil || value != "created-test-value" {
		t.Fatal("created item not readable", e)
	}

}
