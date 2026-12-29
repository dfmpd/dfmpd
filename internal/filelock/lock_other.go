//go:build !linux

package filelock

import (
	"errors"
	"os"
)

func Acquire(string) (*os.File, error) {
	return nil, errors.New("file ownership currently requires Linux")
}
