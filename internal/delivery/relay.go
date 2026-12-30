// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package delivery privately relays Source HTTP descriptors to local Playback.
// It has no provider-specific authentication or API knowledge.
package delivery

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dfmpd/dfmpd-sdk/source"
)

type route struct {
	maxBytes int64
	lifetime context.Context
	location string
	headers  map[string]string
}
type Relay struct {
	listener  net.Listener
	server    *http.Server
	client    *http.Client
	transport *http.Transport
	mu        sync.RWMutex
	routes    map[string]route
	slots     chan struct{}
	once      sync.Once
	closed    bool
	closeErr  error
}

func New() (r *Relay, err error) {
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		return nil, errors.New("open private delivery relay failed")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 10 * time.Second
	r = &Relay{listener: listener, transport: transport, client: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, routes: map[string]route{}, slots: make(chan struct{}, 8)}
	r.server = &http.Server{Handler: r, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	go r.server.Serve(listener)
	return r, nil
}
func (r *Relay) Publish(d source.Descriptor) (string, error) { return r.publish(d, 0, nil) }

// PublishInspection grants one prefix read; no original URL/header is exposed.
func (r *Relay) PublishInspection(ctx context.Context, d source.Descriptor, max int64) (string, error) {
	if max < 4 || max > 16*1024*1024 || d.Kind != "http" {
		return "", errors.New("invalid inspection resource")
	}
	if e := ctx.Err(); e != nil {
		return "", e
	}
	return r.publish(d, max, ctx)
}
func (r *Relay) publish(d source.Descriptor, max int64, lifetime context.Context) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return "", errors.New("delivery relay closed")
	}
	if len(r.routes) >= 128 {
		return "", errors.New("delivery route limit reached")
	}
	var b [32]byte
	if _, e := rand.Read(b[:]); e != nil {
		return "", errors.New("create delivery token failed")
	}
	token := hex.EncodeToString(b[:])
	headers := map[string]string{}
	for k, v := range d.Headers {
		headers[k] = v
	}
	r.routes[token] = route{location: d.Location, headers: headers, maxBytes: max, lifetime: lifetime}
	return "http://" + r.listener.Addr().String() + "/" + token, nil
}
func (r *Relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != "GET" && req.Method != "HEAD" {
		http.Error(w, "method not allowed", 405)
		return
	}
	if len(req.URL.Path) < 2 {
		http.NotFound(w, req)
		return
	}
	r.mu.Lock()
	route, ok := r.routes[req.URL.Path[1:]]
	if ok && route.maxBytes > 0 && req.Method == "GET" && req.Header.Get("Range") == "" {
		delete(r.routes, req.URL.Path[1:])
	}
	r.mu.Unlock()
	if !ok {
		http.NotFound(w, req)
		return
	}
	if route.maxBytes > 0 {
		if req.Method != "GET" || req.Header.Get("Range") != "" {
			http.Error(w, "inspection requires one GET", 405)
			return
		}
		if route.lifetime.Err() != nil {
			http.Error(w, "resource expired", 410)
			return
		}
	}
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	default:
		http.Error(w, "busy", 503)
		return
	}
	ctx, cancel := context.WithTimeout(req.Context(), 6*time.Hour)
	defer cancel()
	if route.lifetime != nil {
		stop := context.AfterFunc(route.lifetime, cancel)
		defer stop()
	}
	upstream, e := http.NewRequestWithContext(ctx, req.Method, route.location, nil)
	if e != nil {
		http.Error(w, "delivery unavailable", 502)
		return
	}
	for k, v := range route.headers {
		upstream.Header.Set(k, v)
	}
	for _, name := range []string{"Range", "If-Range"} {
		if v := req.Header.Get(name); v != "" {
			upstream.Header.Set(name, v)
		}
	}
	if route.maxBytes > 0 {
		upstream.Header.Set("Accept-Encoding", "identity")
		upstream.Header.Set("Range", fmt.Sprintf("bytes=0-%d", route.maxBytes-1))
	}
	response, e := r.client.Do(upstream)
	if e != nil {
		http.Error(w, "delivery unavailable", 502)
		return
	}
	defer response.Body.Close()
	if response.StatusCode != 200 && response.StatusCode != 206 && response.StatusCode != 416 {
		http.Error(w, "delivery unavailable", 502)
		return
	}
	if route.maxBytes > 0 {
		if response.StatusCode != 200 && response.StatusCode != 206 {
			http.Error(w, "inspection unavailable", 502)
			return
		}
		if response.StatusCode == 206 && !strings.HasPrefix(response.Header.Get("Content-Range"), "bytes 0-") {
			http.Error(w, "inspection range unavailable", 502)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		n := route.maxBytes
		if response.ContentLength >= 0 && response.ContentLength < n {
			n = response.ContentLength
		}
		w.Header().Set("Content-Length", strconv.FormatInt(n, 10))
		w.WriteHeader(200)
		_, _ = io.CopyN(w, response.Body, n)
		return
	}
	for _, name := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified"} {
		if v := response.Header.Get(name); v != "" {
			w.Header().Set(name, v)
		}
	}
	w.WriteHeader(response.StatusCode)
	if req.Method != "HEAD" {
		_, _ = io.Copy(w, response.Body)
	}
}
func (r *Relay) Close() error {
	r.once.Do(func() {
		r.closeErr = r.server.Close()
		r.transport.CloseIdleConnections()
		r.mu.Lock()
		r.routes = map[string]route{}
		r.closed = true
		r.mu.Unlock()
	})
	return r.closeErr
}

func (r *Relay) Revoke(location string) {
	prefix := "http://" + r.listener.Addr().String() + "/"
	if !strings.HasPrefix(location, prefix) {
		return
	}
	r.mu.Lock()
	delete(r.routes, strings.TrimPrefix(location, prefix))
	r.mu.Unlock()
}
