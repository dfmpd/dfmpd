//go:build !linux

package pluginprocess

import (
	"errors"
	"os/exec"
)

func Isolate(*exec.Cmd) error {
	return errors.New("external Playback process supervision requires Linux")
}
func ObserveExit(*exec.Cmd) error       { return errors.New("unsupported process supervision") }
func SignalGroup(*exec.Cmd, bool) error { return errors.New("unsupported process supervision") }
