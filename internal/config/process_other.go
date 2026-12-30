// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !linux

package config

import (
	"errors"
	"os/exec"
)

func contain(*exec.Cmd) error {
	return errors.New("ConfigLang process supervision currently requires Linux")
}
