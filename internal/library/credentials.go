// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package library

import (
	"context"
	"github.com/dfmpd/dfmpd/internal/connector"
	"github.com/dfmpd/dfmpd/internal/credentials"
)

func (l *Library) openSession(ctx context.Context, o connector.Options) (*connector.Session, error) {
	settings, e := credentials.Resolve(ctx, l.credentials, o.InstanceID, o.Settings, o.SecretRefs)
	if e != nil {
		return nil, e
	}
	runtime := copyOptions(o)
	runtime.Settings = settings
	return connector.Open(ctx, runtime)
}
