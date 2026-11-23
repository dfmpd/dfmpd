//go:build !linux

package config

import (
	"errors"
	"os/exec"
)

func contain(*exec.Cmd) error {
	return errors.New("ConfigLang process supervision currently requires Linux")
}
