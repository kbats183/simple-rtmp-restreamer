package quality

import "log/slog"

const freezeSeconds = 30

type frozenScreen struct {
	continuousSince float64
	still           bool // latest freeze_start or freeze_end from FFmpeg
	lastState       int
}

func (f *frozenScreen) resetContinuity(timestamp float64, newFilterGraph bool) {
	f.continuousSince = timestamp
	// FFmpeg keeps the reference image across a PTS gap and loses it on restart
	if newFilterGraph {
		f.still = false
	}
}

func (f *frozenScreen) observe(timestamp float64, logger *slog.Logger, setState func(float64)) {
	state := 0
	if f.still && timestamp-f.continuousSince >= freezeSeconds {
		state = 1
	}
	if state == f.lastState {
		return
	}
	if state == 1 {
		logger.Info("video_freeze_detected", "video_offset_seconds", timestamp)
	} else if f.lastState == 1 {
		logger.Info("video_freeze_cleared", "video_offset_seconds", timestamp)
	}
	setState(float64(state))
	f.lastState = state
}
