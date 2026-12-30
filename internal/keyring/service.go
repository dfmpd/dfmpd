// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package keyring adapts OS credential services to Core-owned references. The
// initial backend is Linux Secret Service (GNOME Keyring/KWallet compatible).
package keyring

import (
	"context"
	"errors"
	"runtime"
	"time"
	"unicode/utf8"

	"github.com/dfmpd/dfmpd/internal/credentials"
	"github.com/godbus/dbus/v5"
)

const destination = "org.freedesktop.secrets"
const service = "org.freedesktop.Secret.Service"
const itemInterface = "org.freedesktop.Secret.Item"
const collectionInterface = "org.freedesktop.Secret.Collection"
const servicePath = dbus.ObjectPath("/org/freedesktop/secrets")

type secret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

type Store struct {
	dial func(context.Context) (*dbus.Conn, error)
}

func New() *Store {
	return &Store{dial: func(ctx context.Context) (*dbus.Conn, error) {
		if runtime.GOOS != "linux" {
			return nil, &credentials.Error{Code: credentials.Unavailable}
		}
		return dbus.ConnectSessionBus(dbus.WithContext(ctx))
	}}
}
func coded(ctx context.Context, e error) error {
	if e == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var native dbus.Error
	var pointer *dbus.Error
	if errors.As(e, &pointer) {
		native = *pointer
	}
	if pointer != nil || errors.As(e, &native) {
		switch native.Name {
		case "org.freedesktop.Secret.Error.IsLocked":
			return &credentials.Error{Code: credentials.Locked}
		case "org.freedesktop.DBus.Error.AccessDenied", "org.freedesktop.DBus.Error.AuthFailed":
			return &credentials.Error{Code: credentials.Denied}
		case "org.freedesktop.Secret.Error.NoSuchObject":
			return &credentials.Error{Code: credentials.Missing}
		}
	}
	var known *credentials.Error
	if errors.As(e, &known) {
		return known
	}
	return &credentials.Error{Code: credentials.Unavailable}
}
func (s *Store) connect(parent context.Context, r credentials.Reference) (*dbus.Conn, context.Context, func(), error) {
	if e := r.Validate(); e != nil {
		return nil, nil, nil, e
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	conn, e := s.dial(ctx)
	if e != nil {
		result := coded(ctx, e)
		cancel()
		return nil, nil, nil, result
	}
	return conn, ctx, func() { conn.Close(); cancel() }, nil
}
func attributes(r credentials.Reference) map[string]string {
	return map[string]string{"application": "dfmpd", "instance": r.InstanceID, "credential_ref": r.ID}
}
func search(ctx context.Context, conn *dbus.Conn, r credentials.Reference) (dbus.ObjectPath, bool, error) {
	var unlocked, locked []dbus.ObjectPath
	e := conn.Object(destination, servicePath).CallWithContext(ctx, service+".SearchItems", 0, attributes(r)).Store(&unlocked, &locked)
	if e != nil {
		return "", false, coded(ctx, e)
	}
	if len(unlocked)+len(locked) > 1 {
		return "", false, &credentials.Error{Code: credentials.Conflict}
	}
	if len(locked) == 1 {
		return locked[0], true, nil
	}
	if len(unlocked) == 1 {
		return unlocked[0], false, nil
	}
	return "", false, nil
}
func session(ctx context.Context, conn *dbus.Conn) (dbus.ObjectPath, error) {
	var output dbus.Variant
	var path dbus.ObjectPath
	// Standard local Secret Service plain sessions; no cryptography is
	// implemented here. Keyring-at-rest policy remains owned by the OS service.
	e := conn.Object(destination, servicePath).CallWithContext(ctx, service+".OpenSession", 0, "plain", dbus.MakeVariant("")).Store(&output, &path)
	if e != nil {
		return "", coded(ctx, e)
	}
	if path == "/" || !path.IsValid() {
		return "", &credentials.Error{Code: credentials.Unavailable}
	}
	return path, nil
}
func closeSession(ctx context.Context, conn *dbus.Conn, path dbus.ObjectPath) {
	_ = conn.Object(destination, path).CallWithContext(ctx, "org.freedesktop.Secret.Session.Close", 0).Err
}
func lockedCollection(ctx context.Context, conn *dbus.Conn, path dbus.ObjectPath) (bool, error) {
	var value dbus.Variant
	e := conn.Object(destination, path).CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, collectionInterface, "Locked").Store(&value)
	if e != nil {
		return false, coded(ctx, e)
	}
	locked, ok := value.Value().(bool)
	if !ok {
		return false, &credentials.Error{Code: credentials.Unavailable}
	}
	return locked, nil
}
func dismiss(ctx context.Context, conn *dbus.Conn, path dbus.ObjectPath) {
	if path != "/" && path.IsValid() {
		_ = conn.Object(destination, path).CallWithContext(ctx, "org.freedesktop.Secret.Prompt.Dismiss", 0).Err
	}
}

func (s *Store) Status(parent context.Context, r credentials.Reference) (credentials.Status, error) {
	conn, ctx, close, e := s.connect(parent, r)
	if e != nil {
		return credentials.Status{}, e
	}
	defer close()
	path, locked, e := search(ctx, conn, r)
	if e != nil {
		return credentials.Status{}, e
	}
	return credentials.Status{Configured: path != "", Locked: locked, Backend: "secret-service"}, nil
}
func (s *Store) Read(parent context.Context, r credentials.Reference) (string, error) {
	conn, ctx, close, e := s.connect(parent, r)
	if e != nil {
		return "", e
	}
	defer close()
	path, locked, e := search(ctx, conn, r)
	if e != nil {
		return "", e
	}
	if path == "" {
		return "", &credentials.Error{Code: credentials.Missing}
	}
	if locked {
		return "", &credentials.Error{Code: credentials.Locked}
	}
	sess, e := session(ctx, conn)
	if e != nil {
		return "", e
	}
	defer closeSession(ctx, conn, sess)
	var value secret
	if e := conn.Object(destination, path).CallWithContext(ctx, itemInterface+".GetSecret", 0, sess).Store(&value); e != nil {
		return "", coded(ctx, e)
	}
	if value.Session != sess || len(value.Parameters) != 0 || len(value.Value) == 0 || len(value.Value) > credentials.MaxSecret || !utf8.Valid(value.Value) {
		return "", &credentials.Error{Code: credentials.Unavailable}
	}
	return string(value.Value), nil
}
func (s *Store) Write(parent context.Context, r credentials.Reference, value string) error {
	if value == "" || len(value) > credentials.MaxSecret || !utf8.ValidString(value) {
		return &credentials.Error{Code: credentials.Invalid}
	}
	conn, ctx, close, e := s.connect(parent, r)
	if e != nil {
		return e
	}
	defer close()
	path, locked, e := search(ctx, conn, r)
	if e != nil {
		return e
	}
	if locked {
		return &credentials.Error{Code: credentials.Locked}
	}
	sess, e := session(ctx, conn)
	if e != nil {
		return e
	}
	defer closeSession(ctx, conn, sess)
	content := secret{Session: sess, Parameters: []byte{}, Value: []byte(value), ContentType: "text/plain; charset=utf-8"}
	if path != "" {
		return coded(ctx, conn.Object(destination, path).CallWithContext(ctx, itemInterface+".SetSecret", 0, content).Err)
	}
	var collection dbus.ObjectPath
	if e := conn.Object(destination, servicePath).CallWithContext(ctx, service+".ReadAlias", 0, "default").Store(&collection); e != nil {
		return coded(ctx, e)
	}
	if collection == "/" || !collection.IsValid() {
		return &credentials.Error{Code: credentials.Interaction}
	}
	locked, e = lockedCollection(ctx, conn, collection)
	if e != nil {
		return e
	}
	if locked {
		return &credentials.Error{Code: credentials.Locked}
	}
	props := map[string]dbus.Variant{itemInterface + ".Attributes": dbus.MakeVariant(attributes(r)), itemInterface + ".Label": dbus.MakeVariant("DFMPD " + r.InstanceID)}
	var created, prompt dbus.ObjectPath
	if e := conn.Object(destination, collection).CallWithContext(ctx, collectionInterface+".CreateItem", 0, props, content, true).Store(&created, &prompt); e != nil {
		return coded(ctx, e)
	}
	if prompt != "/" {
		dismiss(ctx, conn, prompt)
		return &credentials.Error{Code: credentials.Interaction}
	}
	if created == "/" || !created.IsValid() {
		return &credentials.Error{Code: credentials.Unavailable}
	}
	return nil
}
func (s *Store) Delete(parent context.Context, r credentials.Reference) error {
	conn, ctx, close, e := s.connect(parent, r)
	if e != nil {
		return e
	}
	defer close()
	path, locked, e := search(ctx, conn, r)
	if e != nil {
		return e
	}
	if path == "" {
		return &credentials.Error{Code: credentials.Missing}
	}
	if locked {
		return &credentials.Error{Code: credentials.Locked}
	}
	var prompt dbus.ObjectPath
	if e := conn.Object(destination, path).CallWithContext(ctx, itemInterface+".Delete", 0).Store(&prompt); e != nil {
		return coded(ctx, e)
	}
	if prompt != "/" {
		dismiss(ctx, conn, prompt)
		return &credentials.Error{Code: credentials.Interaction}
	}
	return nil
}

// Keep application attributes separate from native paths and arbitrary error
// bodies; services may include sensitive values in diagnostic strings.
var _ credentials.Store = (*Store)(nil)
