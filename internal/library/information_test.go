// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package library

import (
	"github.com/dfmpd/dfmpd-sdk/media"
	"github.com/dfmpd/dfmpd-sdk/metadata"
	"github.com/dfmpd/dfmpd/internal/connector"
	"testing"
	"time"
)

func TestFieldComplementPreservesSourceAndWholeTimeline(t *testing.T) {
	ref := media.Reference{InstanceID: "source", Kind: "track", ID: "same"}
	out := connector.MetadataObservation{Document: metadata.Document{Subject: ref}, Fields: map[string]string{}}
	mergeInformation(&out, connector.MetadataObservation{ProviderInstance: "source", ObservedAt: time.Now(), Document: metadata.Document{Subject: ref, Title: "source title"}})
	mergeInformation(&out, connector.MetadataObservation{ProviderInstance: "file", Document: metadata.Document{Subject: ref, Title: "other title", Album: "album", Evaluated: []string{"chapters"}, Chapters: []metadata.Chapter{{Start: 0, Title: "whole set"}, {Start: 10}}}})
	mergeInformation(&out, connector.MetadataObservation{ProviderInstance: "other-file", Document: metadata.Document{Subject: ref, Chapters: []metadata.Chapter{{Start: 0, Title: "different timeline"}}}})
	if out.Document.Title != "source title" || out.Document.Album != "album" || len(out.Document.Chapters) != 2 || out.Document.Chapters[0].Title != "whole set" || out.Fields["chapters"] != "file" || out.Fields["title"] != "source" {
		t.Fatal("unsafe metadata merge")
	}
	copied := cloneInformation(out)
	copied.Document.Chapters[0].Title = "changed"
	copied.Fields["title"] = "changed"
	if out.Document.Chapters[0].Title != "whole set" || out.Fields["title"] != "source" {
		t.Fatal("cached information aliased")
	}
}

func TestSourceListExcludesInformationOnlyInstances(t *testing.T) {
	l := &Library{sessions: map[string]*slot{
		"account":   {options: connector.Options{InstanceID: "account", Required: map[string]int{"source": 1, "metadata": 1}}},
		"inspector": {options: connector.Options{InstanceID: "inspector", Required: map[string]int{"metadata": 1}}},
	}}
	if len(l.Instances()) != 2 {
		t.Fatal("connector listing incomplete")
	}
	sources := l.Sources()
	if len(sources) != 1 || sources[0].ID != "account" || sources[0].Healthy {
		t.Fatal("Source selection mixed categories or lost unavailable account")
	}
}
