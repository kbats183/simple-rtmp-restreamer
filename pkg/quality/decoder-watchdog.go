package quality

import (
	"context"
	"errors"
	"time"
)

const (
	audioDecoderTimeout = 5 * time.Second
	// Video output follows the encoder's keyframe interval, which can exceed five seconds
	videoKeyframeTimeout = 15 * time.Second
)

// Each decoder resets its watchdog after reading a complete output sample
// Cancellation must also work while the writer is blocked in the process's stdin
func startDecoderWatchdog(cancel context.CancelCauseFunc, timeout time.Duration, reason string) *time.Timer {
	return time.AfterFunc(timeout, func() {
		cancel(errors.New(reason))
	})
}
