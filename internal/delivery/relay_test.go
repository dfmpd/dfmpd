// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package delivery

import (
	"bytes"
	"context"
	"github.com/dfmpd/dfmpd-sdk/source"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestPrivateRangeDeliveryAndRevocation(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != "secret" || r.Header.Get("Authorization") != "Bearer private" {
			t.Error("private descriptor not applied")
		}
		http.ServeContent(w, r, "test", time.Time{}, bytes.NewReader([]byte("0123456789")))
	}))
	defer upstream.Close()
	relay, e := New()
	if e != nil {
		t.Fatal(e)
	}
	defer relay.Close()
	address, e := relay.Publish(source.Descriptor{Location: upstream.URL + "?token=secret", Headers: map[string]string{"Authorization": "Bearer private"}})
	if e != nil {
		t.Fatal(e)
	}
	request, _ := http.NewRequest("GET", address, nil)
	request.Header.Set("Range", "bytes=2-4")
	response, e := http.DefaultClient.Do(request)
	if e != nil {
		t.Fatal(e)
	}
	data, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != 206 || string(data) != "234" || response.Header.Get("Authorization") != "" {
		t.Fatal("range or privacy mismatch")
	}
	relay.Revoke(address)
	response, e = http.Get(address)
	if e != nil {
		t.Fatal(e)
	}
	response.Body.Close()
	if response.StatusCode != 404 {
		t.Fatal("retired delivery still accessible")
	}
	if e := relay.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e := relay.Publish(source.Descriptor{Location: upstream.URL}); e == nil {
		t.Fatal("closed relay reused")
	}
}
func TestRelayTLSAndRedirects(t *testing.T) {
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("private")) }))
	defer tls.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, tls.URL, 302) }))
	defer redirect.Close()
	relay, e := New()
	if e != nil {
		t.Fatal(e)
	}
	defer relay.Close()
	for _, location := range []string{tls.URL, redirect.URL} {
		address, e := relay.Publish(source.Descriptor{Location: location})
		if e != nil {
			t.Fatal(e)
		}
		r, e := http.Get(address)
		if e != nil {
			t.Fatal(e)
		}
		r.Body.Close()
		if r.StatusCode != 502 {
			t.Fatal("TLS or redirect protection bypassed")
		}
	}
}

func TestInspectionIsOneUseBoundedAndRevocable(t *testing.T) {
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Range") != "bytes=0-15" {
			t.Error("range bound missing")
		}
		w.Write([]byte("0123456789abcdefghijklmnop"))
	}))
	defer upstream.Close()
	relay, e := New()
	if e != nil {
		t.Fatal(e)
	}
	defer relay.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	location, e := relay.PublishInspection(ctx, source.Descriptor{Kind: "http", Location: upstream.URL}, 16)
	if e != nil {
		t.Fatal(e)
	}
	response, e := http.Get(location)
	if e != nil {
		t.Fatal(e)
	}
	data, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if len(data) != 16 || response.StatusCode != 200 {
		t.Fatal("prefix not bounded")
	}
	response, e = http.Get(location)
	if e != nil {
		t.Fatal(e)
	}
	response.Body.Close()
	if response.StatusCode != 404 || requests.Load() != 1 {
		t.Fatal("resource replayed")
	}
	location, e = relay.PublishInspection(ctx, source.Descriptor{Kind: "http", Location: upstream.URL}, 16)
	if e != nil {
		t.Fatal(e)
	}
	cancel()
	response, e = http.Get(location)
	if e != nil {
		t.Fatal(e)
	}
	response.Body.Close()
	if response.StatusCode != 410 || requests.Load() != 1 {
		t.Fatal("expired resource read")
	}
	relay.Revoke(location)
}
