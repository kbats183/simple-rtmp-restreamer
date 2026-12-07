package quality

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"
)

func TestAudioWatchdogRequiresCompletePCMWindows(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		watchdog := startDecoderWatchdog(cancel, audioDecoderTimeout, "no PCM")
		defer watchdog.Stop()
		reader, writer := io.Pipe()
		defer writer.Close()
		done := make(chan error, 1)
		go func() {
			done <- detectWhiteNoise(reader, slog.Default(), func(float64) {}, watchdog)
		}()

		silence := make([]byte, 2*noiseWindowSamples)
		for range 3 {
			time.Sleep(4 * time.Second)
			if _, err := writer.Write(silence); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			if ctx.Err() != nil {
				t.Fatal("watchdog expired while receiving complete silent windows")
			}
		}
		time.Sleep(4 * time.Second)
		if _, err := writer.Write(silence[:len(silence)-1]); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if ctx.Err() == nil {
			t.Fatal("a partial PCM window kept the decoder alive")
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}
