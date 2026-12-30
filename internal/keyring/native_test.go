// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package keyring

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"github.com/dfmpd/dfmpd/internal/credentials"
	"os"
	"testing"
	"time"
)

// Explicit opt-in, never searches a pre-existing personal account: a random
// test-only scope is created and removed without prompts or collection unlock.
func TestNativeSecretServiceRoundTrip(t *testing.T) {
	if os.Getenv("DFMPD_TEST_OS_KEYRING") != "1" {
		t.Skip("set DFMPD_TEST_OS_KEYRING=1 for a temporary native test item")
	}
	var random [16]byte
	if _, e := rand.Read(random[:]); e != nil {
		t.Fatal(e)
	}
	ref := credentials.Reference{InstanceID: "e2e-" + hex.EncodeToString(random[:]), ID: "temporary-roundtrip"}
	store := New()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	status, e := store.Status(ctx, ref)
	if e != nil {
		t.Skip("native service unavailable (no credential diagnostics)")
	}
	if status.Configured {
		t.Fatal("unexpected random item collision")
	}
	// A write timeout could still have stored the item; cleanup is registered first.
	cleanupNeeded := true
	t.Cleanup(func() {
		if !cleanupNeeded {
			return
		}
		cleanup, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		e := store.Delete(cleanup, ref)
		var missing *credentials.Error
		if e != nil && (!errors.As(e, &missing) || missing.Code != credentials.Missing) {
			t.Error("temporary native item cleanup failed; inspect the e2e DFMPD item")
		}
	})
	if e = store.Write(ctx, ref, "temporary-nonpersonal-test-value"); e != nil {
		var known *credentials.Error
		if errors.As(e, &known) && (known.Code == credentials.Locked || known.Code == credentials.Interaction || known.Code == credentials.Unavailable) {
			if known.Code == credentials.Locked || known.Code == credentials.Interaction {
				cleanupNeeded = false
			}
			t.Skip("native keyring requires desktop setup/unlock; no prompt attempted")
		}
		t.Fatal("native write failed")
	}
	value, e := store.Read(ctx, ref)
	if e != nil || value != "temporary-nonpersonal-test-value" {
		t.Fatal("native roundtrip failed")
	}
	if e = store.Delete(ctx, ref); e != nil {
		t.Fatal("native delete failed")
	}
	status, e = store.Status(ctx, ref)
	if e != nil || status.Configured {
		t.Fatal("temporary item retained")
	}
}
