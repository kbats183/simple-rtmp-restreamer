package quality

import "log/slog"

type blackScreen struct {
	start     float64
	confirmed bool
}

func (b *blackScreen) observe(timestamp float64, percent int, logger *slog.Logger, setState func(float64)) {
	const confirmSeconds = 10
	switch {
	case percent < 98:
		if b.confirmed {
			logger.Info("video_black_screen_ended", "duration_seconds", timestamp-b.start)
		}
		b.start = -1
		b.confirmed = false
	case b.start < 0:
		b.start = timestamp
	case !b.confirmed && timestamp-b.start >= confirmSeconds:
		logger.Info("video_black_screen_started", "video_offset_seconds", b.start)
		b.confirmed = true
	}
	if b.confirmed {
		setState(1)
	} else {
		setState(0)
	}
}
