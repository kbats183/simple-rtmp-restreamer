package quality

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"github.com/yapingcat/gomedia/go-codec"
	"github.com/yapingcat/gomedia/go-mpeg2"
)

// A decoder reads one continuous stream of a single codec
type decoder struct {
	write  func(mediaPacket) error
	cancel context.CancelCauseFunc
	done   chan struct{}
	err    error
}

type decoderConfig struct {
	args           []string
	startupTimeout time.Duration
	timeoutReason  string
	writeFrame     func(io.Writer, mediaPacket) error
	readOutput     func(io.Reader, *time.Timer) error
	readMetadata   func(io.Reader) error // audio silence events on stderr
}

func startAudioDecoder(ctx context.Context, cid codec.CodecID, logger *slog.Logger, setSilence, setNoise func(float64)) (*decoder, error) {
	var format string
	switch cid {
	case codec.CODECID_AUDIO_AAC:
		format = "aac"
	case codec.CODECID_AUDIO_MP3:
		format = "mp3"
	default:
		return nil, fmt.Errorf("unsupported audio codec %d", cid)
	}
	cfg := decoderConfig{
		args:           audioDecoderArgs(format),
		startupTimeout: audioDecoderTimeout,
		timeoutReason:  "no decoded PCM windows for five seconds",
		writeFrame: func(w io.Writer, frame mediaPacket) error {
			_, err := w.Write(frame.data)
			return err
		},
		readOutput: func(r io.Reader, watchdog *time.Timer) error {
			return detectWhiteNoise(r, logger, setNoise, watchdog)
		},
		readMetadata: func(r io.Reader) error {
			return logSilenceEvents(r, logger, setSilence)
		},
	}
	return cfg.start(ctx)
}

func startVideoDecoder(ctx context.Context, cid codec.CodecID, logger *slog.Logger, setBlack, setFrozen func(float64)) (*decoder, error) {
	var format mpeg2.TS_STREAM_TYPE
	switch cid {
	case codec.CODECID_VIDEO_H264:
		format = mpeg2.TS_STREAM_H264
	case codec.CODECID_VIDEO_H265:
		format = mpeg2.TS_STREAM_H265
	default:
		return nil, fmt.Errorf("unsupported video codec %d", cid)
	}
	// MPEG-TS carries the publisher's presentation times into FFmpeg
	mux := mpeg2.NewTSMuxer()
	pid := mux.AddStream(format)
	var buffer bytes.Buffer
	mux.OnPacket = func(packet []byte) { buffer.Write(packet) }
	cfg := decoderConfig{
		args: videoDecoderArgs(),
		// The TS parser and decoder can buffer several sparse frames before
		// emitting the first picture. Subsequent samples use videoKeyframeTimeout
		startupTimeout: 4 * videoKeyframeTimeout,
		timeoutReason:  "timed out waiting for a decoded video keyframe",
		writeFrame: func(w io.Writer, frame mediaPacket) error {
			if err := mux.Write(pid, frame.data, uint64(frame.pts), uint64(frame.dts)); err != nil {
				return err
			}
			_, err := buffer.WriteTo(w)
			return err
		},
		readOutput: func(r io.Reader, watchdog *time.Timer) error {
			return readVideoQuality(r, setBlack, setFrozen, logger, watchdog)
		},
	}
	return cfg.start(ctx)
}

func decoderInputArgs(format, probeSize, analyzeDuration string) []string {
	return []string{"-nostdin", "-loglevel", "error", "-xerror", "-threads", "1",
		"-f", format, "-probesize", probeSize, "-analyzeduration", analyzeDuration}
}

func audioDecoderArgs(format string) []string {
	return append(decoderInputArgs(format, "32", "0"), "-i", "pipe:0",
		"-af", silenceMetadataFilter, "-ar", strconv.Itoa(noiseSampleRate), "-ac", "1", "-f", "s16le", "pipe:1")
}

func videoDecoderArgs() []string {
	// Input is known MPEG-TS with timestamped keyframes. Probing for FPS can
	// consume several GOPs. Keep parsing enabled to assemble large pictures
	return append(decoderInputArgs("mpegts", "32", "1"),
		"-fpsprobesize", "0", "-flags", "low_delay",
		"-skip_frame", "nokey", "-i", "pipe:0",
		"-filter_threads", "1", "-vf", videoQualityFilter, "-f", "null", "-")
}

func (cfg decoderConfig) start(parent context.Context) (*decoder, error) {
	ctx, cancel := context.WithCancelCause(parent)
	cmd := exec.CommandContext(ctx, "ffmpeg", cfg.args...)
	input, err := cmd.StdinPipe()
	if err != nil {
		cancel(nil)
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		cancel(nil)
		_ = input.Close()
		return nil, err
	}
	var metadata io.ReadCloser
	if cfg.readMetadata != nil {
		metadata, err = cmd.StderrPipe()
		if err != nil {
			cancel(nil)
			_ = input.Close()
			_ = output.Close()
			return nil, err
		}
	}
	if err = cmd.Start(); err != nil {
		cancel(nil)
		return nil, err
	}
	d := &decoder{
		write:  func(p mediaPacket) error { return cfg.writeFrame(input, p) },
		cancel: cancel,
		done:   make(chan struct{}),
	}
	watchdog := startDecoderWatchdog(cancel, cfg.startupTimeout, cfg.timeoutReason)
	var readers sync.WaitGroup
	readers.Go(func() {
		cancel(cfg.readOutput(output, watchdog))
	})
	if metadata != nil {
		readers.Go(func() {
			cancel(cfg.readMetadata(metadata))
		})
	}
	go func() {
		defer close(d.done)
		readers.Wait()
		watchdog.Stop()
		d.err = cmd.Wait()
		if cause := context.Cause(ctx); !errors.Is(cause, context.Canceled) {
			d.err = errors.Join(cause, d.err)
		}
	}()
	return d, nil
}
