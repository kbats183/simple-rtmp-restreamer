package quality

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestFreezeDetection(t *testing.T) {
	t.Parallel()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("requires ffmpeg")
	}
	// A short pause, motion, a long freeze on a non-black frame, then motion.
	const video = "testsrc2=s=160x90:r=8:d=3,tpad=stop_mode=clone:stop_duration=5[a];" +
		"testsrc2=s=160x90:r=8:d=3,tpad=stop_mode=clone:stop_duration=46[b];" +
		"testsrc2=s=160x90:r=8:d=9[c];[a][b][c]concat=n=3:v=1:a=0"
	// Compression across successive GOPs can slightly change a still picture.
	input := filepath.Join(t.TempDir(), "lecture.ts")
	encode := exec.CommandContext(t.Context(), ffmpeg, "-v", "error", "-f", "lavfi", "-i", video,
		"-c:v", "libx265", "-threads", "1", "-g", "48", "-bf", "0", "-preset", "ultrafast",
		"-tune", "zerolatency", "-x265-params", "pools=1:log-level=error:scenecut=0:open-gop=0", input)
	if msg, encodeErr := encode.CombinedOutput(); encodeErr != nil {
		t.Fatalf("encode H.265: %v: %s", encodeErr, msg)
	}
	recording, err := os.Open(input)
	if err != nil {
		t.Fatal(err)
	}
	defer recording.Close()
	cmd := exec.CommandContext(t.Context(), ffmpeg, videoDecoderArgs()...)
	cmd.Stdin = recording
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	watchdog := time.NewTimer(time.Hour)
	defer watchdog.Stop()
	var states []float64
	var history []float64
	var frozen float64
	err = readVideoQuality(bytes.NewReader(out), func(black float64) {
		history = append(history, frozen)
		if black != 0 {
			t.Errorf("unexpected black screen in test pattern")
		}
	}, func(v float64) {
		frozen = v
		states = append(states, v)
	}, slog.Default(), watchdog)
	// A 66-second recording with a fixed six-second GOP has eleven keyframes.
	if len(history) != 11 {
		t.Fatalf("analyzed %d frames, want 11 keyframes", len(history))
	}
	if history[9] != 1 || history[10] != 0 {
		t.Errorf("freeze state at 54s (still) and 60s (motion): %v", history[9:])
	}
	if err != nil || !slices.Equal(states, []float64{0, 1, 0}) {
		t.Fatalf("freeze transitions %v, error %v", states, err)
	}
}

func TestFreezeEndingOnConfirmationFrame(t *testing.T) {
	t.Parallel()
	var data strings.Builder
	for second := 0; second <= freezeSeconds; second += 6 {
		fmt.Fprintf(&data, "frame:%d pts_time:%d\n", second/6, second)
		if second == freezeSeconds {
			data.WriteString("lavfi.freezedetect.freeze_start=0\nlavfi.freezedetect.freeze_end=30\n")
		}
		data.WriteString("lavfi.blackframe.pblack=0\n")
	}
	watchdog := time.NewTimer(time.Hour)
	defer watchdog.Stop()
	var states []float64
	err := readVideoQuality(strings.NewReader(data.String()), func(float64) {}, func(v float64) {
		states = append(states, v)
	}, slog.Default(), watchdog)
	if err != nil || !slices.Equal(states, []float64{0}) {
		t.Fatalf("freeze transitions %v on a moving frame, error %v", states, err)
	}
}

func TestFreezeConfirmationAcrossTimestampGap(t *testing.T) {
	t.Parallel()
	var data strings.Builder
	for i := range 36 {
		second := i
		if i >= 2 {
			second += 60
		}
		fmt.Fprintf(&data, "frame:%d pts_time:%d\n", i, second)
		if i == 2 {
			data.WriteString("lavfi.freezedetect.freeze_start=0\n")
		}
		if i == 34 {
			data.WriteString("lavfi.freezedetect.freeze_end=94\n")
		}
		data.WriteString("lavfi.blackframe.pblack=0\n")
	}
	watchdog := time.NewTimer(time.Hour)
	defer watchdog.Stop()
	var state float64
	var samples []float64
	err := readVideoQuality(strings.NewReader(data.String()), func(float64) {
		samples = append(samples, state)
	}, func(v float64) { state = v }, slog.Default(), watchdog)
	if err != nil || len(samples) != 36 {
		t.Fatalf("samples %d, error %v", len(samples), err)
	}
	// The jump at frame 2 cannot confirm a freeze. Only 30 seconds of
	// subsequent samples can, and motion at frame 34 clears it.
	if samples[31] != 0 || samples[33] != 1 || samples[34] != 0 {
		t.Fatalf("freeze history %v", samples)
	}
}

func TestVideoWatchdogWithSparseKeyframes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		watchdog := startDecoderWatchdog(cancel, videoKeyframeTimeout, "missing keyframe")
		defer watchdog.Stop()
		reader, writer := io.Pipe()
		defer writer.Close()
		done := make(chan error, 1)
		go func() {
			done <- readVideoQuality(reader, func(float64) {}, func(float64) {}, slog.Default(), watchdog)
		}()
		for i := range 3 {
			time.Sleep(6 * time.Second)
			if _, err := fmt.Fprintf(writer, "frame:%d pts_time:%d\nlavfi.blackframe.pblack=0\n", i, i*6); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			if ctx.Err() != nil {
				t.Fatal("decoder timed out between keyframes")
			}
		}
		time.Sleep(videoKeyframeTimeout)
		synctest.Wait()
		if ctx.Err() == nil {
			t.Fatal("decoder kept running without keyframes")
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}
