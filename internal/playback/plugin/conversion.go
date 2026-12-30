// SPDX-FileCopyrightText: 2026 dot-1245
// SPDX-License-Identifier: AGPL-3.0-or-later

package plugin

import (
	sdk "github.com/dfmpd/dfmpd-sdk/playback"
	"github.com/dfmpd/dfmpd/internal/playback"
)

func fromSDKError(e *sdk.Error) *playback.Error {
	if e == nil {
		return nil
	}
	return &playback.Error{Code: playback.Code(e.Code), Message: e.Message}
}
func fromSDKStatus(s sdk.Status) playback.Status {
	return playback.Status{Duration: s.Duration, Volume: s.Volume, EndReason: s.EndReason, State: playback.State(s.State), Idle: s.Idle, Paused: s.Paused, Position: s.Position, Failure: fromSDKError(s.Failure)}
}
