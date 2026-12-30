// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !linux

package filelock

import (
	"errors"
	"os"
)

func Acquire(string) (*os.File, error) {
	return nil, errors.New("file ownership currently requires Linux")
}
