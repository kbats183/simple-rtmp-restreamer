package quality

import (
	"bufio"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

// Sample decoded keyframes at most twice a second, even for all-intra video
// A -48 dB tolerance admits about one 8-bit level of mean absolute difference
var videoQualityFilter = `select='isnan(prev_selected_t)+gte(abs(t-prev_selected_t),0.5)',` +
	`scale=160:90:flags=area:out_range=full,format=yuv420p,` +
	`freezedetect=n=-48dB:d=` + strconv.Itoa(freezeSeconds) +
	// Keep amount=0 so even a frame with no dark pixels emits pblack
	// The watchdog uses each pblack result to confirm that decoding is progressing
	`,blackframe=amount=0:threshold=26,metadata=mode=print:file='pipe\:1':direct=1`

func readVideoQuality(output io.Reader, setBlack, setFrozen func(float64), logger *slog.Logger, watchdog *time.Timer) error {
	scanner := bufio.NewScanner(output)
	black := blackScreen{start: -1}
	frozen := frozenScreen{lastState: -1}
	var timestamp float64
	for scanner.Scan() {
		line := scanner.Text()
		if _, raw, ok := strings.Cut(line, "pts_time:"); ok {
			next, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
			if err != nil {
				return err
			}
			first := strings.HasPrefix(line, "frame:0 ")
			if first || next < timestamp || next-timestamp >= videoKeyframeTimeout.Seconds() {
				black = blackScreen{start: -1}
				frozen.resetContinuity(next, first)
			}
			timestamp = next
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "lavfi.blackframe.pblack":
			percent, err := strconv.Atoi(value)
			if err != nil {
				return err
			}
			watchdog.Reset(videoKeyframeTimeout)
			// blackframe runs after freezedetect. Commit the state once per sample:
			// a returning motion frame may carry both freeze_start and freeze_end
			frozen.observe(timestamp, logger, setFrozen)
			black.observe(timestamp, percent, logger, setBlack)
		case "lavfi.freezedetect.freeze_start":
			frozen.still = true
		case "lavfi.freezedetect.freeze_end":
			frozen.still = false
		}
	}
	return scanner.Err()
}
