// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"github.com/dfmpd/dfmpd/internal/i18n"
	"testing"
)

func TestChapterInputErrorUsesClientLocale(t *testing.T) {
	e := playChapter(context.Background(), "unused", "0")
	if e == nil || e.Error() != "chapter number must be >= 1" {
		t.Fatal("invalid input did not fail before IPC")
	}
	if (i18n.Catalog{Language: "ja"}).Error(e).Error() == e.Error() {
		t.Fatal("chapter input error was not localized")
	}
}
