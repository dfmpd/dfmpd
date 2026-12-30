// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package connector

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/dfmpd/dfmpd-sdk/artwork"
	"github.com/dfmpd/dfmpd-sdk/media"
)

// Live credentials are opt-in environment inputs, never diagnostics or fixture
// files tracked in Git. Default tests remain independent of Navidrome/network.
func TestLiveNavidromeConnector(t *testing.T) {
	executable := os.Getenv("DFMPD_TEST_NAVIDROME_PLUGIN")
	if executable == "" {
		t.Skip("independent Navidrome plugin not specified")
	}
	settings := struct {
		Server   string `json:"server"`
		Username string `json:"username,omitempty"`
		Password string `json:"password,omitempty"`
		APIKey   string `json:"api_key,omitempty"`
	}{os.Getenv("NAVIDROME_URL"), os.Getenv("NAVIDROME_USERNAME"), os.Getenv("NAVIDROME_PASSWORD"), os.Getenv("NAVIDROME_API_KEY")}
	track := os.Getenv("DFMPD_TEST_NAVIDROME_TRACK")
	if settings.Server == "" || track == "" {
		t.Fatal("live connection inputs missing")
	}
	raw, _ := json.Marshal(settings)
	s, e := Open(t.Context(), Options{Executable: executable, ExpectedName: "dfmpd-navidrome", InstanceID: "live-navidrome", Settings: raw, Required: map[string]int{"metadata": 1, "artwork": 1}})
	if e != nil {
		t.Fatal("live initialization failed")
	}
	defer s.Close()
	ref := media.Reference{InstanceID: "live-navidrome", Kind: "track", ID: track}
	observation, e := s.Metadata(t.Context(), ref)
	if e != nil || observation.Document.Subject != ref || observation.ProviderInstance != "live-navidrome" {
		t.Fatal("live Metadata lookup failed")
	}
	listing, e := s.Artwork(t.Context(), ref)
	if e != nil {
		t.Fatal("live Artwork lookup failed")
	}
	var total int64
	if len(listing.Items) > 0 {
		var offset int64
		var mime string
		for {
			chunk, e := s.ReadArtwork(t.Context(), artwork.Read{ID: listing.Items[0].ID, Offset: offset, Limit: artwork.MaxChunk})
			if e != nil {
				t.Fatal("live Artwork chunk read failed")
			}
			if total != 0 && (total != chunk.Total || mime != chunk.MIME) {
				t.Fatal("live Artwork changed during transfer")
			}
			total = chunk.Total
			mime = chunk.MIME
			offset += int64(len(chunk.Data))
			if offset == total {
				break
			}
		}
	}
	if e := s.Close(); e != nil {
		t.Fatal("live plugin shutdown failed")
	}
	t.Logf("Metadata verified; Artwork items=%d bytes=%d; child reaped", len(listing.Items), total)
}
