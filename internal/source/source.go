// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package source defines only the resolution capability needed by M3.
package source

import (
	"context"
	"github.com/dfmpd/dfmpd/internal/media"
)

type Resolver interface {
	Resolve(context.Context, string) (media.Descriptor, error)
}
