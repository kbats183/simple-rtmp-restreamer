// Package quality analyzes the media content of incoming streams.
package quality

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/kbats183/simple-rtmp-restreamer/pkg/metrics"
	"github.com/yapingcat/gomedia/go-codec"
)

type mediaPacket struct {
	cid      codec.CodecID
	pts, dts uint32
	seq      uint64
	data     []byte
}

type analyzer struct {
	frames chan mediaPacket
	seq    uint64
	cancel context.CancelFunc
	done   chan struct{}
}

type AudioAnalyzer struct {
	*analyzer
}

func NewAudioAnalyzer(stream string) *AudioAnalyzer {
	const queueSize = 128
	silence, noise := metrics.NewAudioQualityGauges(stream)
	logger := slog.Default().With("stream", stream)
	start := func(ctx context.Context, cid codec.CodecID) (*decoder, error) {
		return startAudioDecoder(ctx, cid, logger, silence.Set, noise.Set)
	}
	return &AudioAnalyzer{newAnalyzer(queueSize, logger, "audio_analysis_unavailable", start, func() {
		silence.Set(-1)
		noise.Set(-1)
	})}
}

func (a *AudioAnalyzer) Offer(cid codec.CodecID, data []byte) {
	a.offer(mediaPacket{cid: cid, data: data})
}

type VideoAnalyzer struct {
	*analyzer
}

func NewVideoAnalyzer(stream string) *VideoAnalyzer {
	const queueSize = 16
	black, frozen := metrics.NewVideoQualityGauges(stream)
	logger := slog.Default().With("stream", stream)
	start := func(ctx context.Context, cid codec.CodecID) (*decoder, error) {
		return startVideoDecoder(ctx, cid, logger, black.Set, frozen.Set)
	}
	return &VideoAnalyzer{newAnalyzer(queueSize, logger, "video_analysis_unavailable", start, func() {
		black.Set(-1)
		frozen.Set(-1)
	})}
}

func (a *VideoAnalyzer) Offer(cid codec.CodecID, pts, dts uint32, data []byte, key bool) {
	if !key {
		return
	}
	// GoMedia supplies Annex B keyframes with the RTMP sequence header's
	// parameter sets. Queue the whole access unit so a fresh decoder can start
	a.offer(mediaPacket{cid: cid, pts: pts, dts: dts, data: data})
}

type startDecoderFunc func(context.Context, codec.CodecID) (*decoder, error)

func newAnalyzer(queueSize int, logger *slog.Logger, unavailableEvent string, start startDecoderFunc, unavailable func()) *analyzer {
	ctx, cancel := context.WithCancel(context.Background())
	a := &analyzer{frames: make(chan mediaPacket, queueSize), cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(a.done)
		a.run(ctx, logger, unavailableEvent, start, unavailable)
	}()
	return a
}

// The publisher has a single writer. A full analysis queue must never block delivery
func (a *analyzer) offer(frame mediaPacket) {
	a.seq++
	if len(a.frames) < cap(a.frames) {
		frame.seq = a.seq
		frame.data = bytes.Clone(frame.data)
		a.frames <- frame
	}
}

func (a *analyzer) Close() {
	a.cancel()
	<-a.done
}

func (a *analyzer) run(ctx context.Context, logger *slog.Logger, unavailableEvent string, start startDecoderFunc, unavailable func()) {
	var active *decoder
	var cid codec.CodecID
	var lastSeq uint64
	var retryAfter time.Time

	// Join the readers before resetting gauges so a late result cannot overwrite -1
	stop := func(reason error) {
		if active != nil {
			active.cancel(nil)
			<-active.done
			if reason != nil {
				reason = errors.Join(reason, active.err)
			}
			active = nil
		}
		unavailable()
		if reason != nil && ctx.Err() == nil {
			logger.Warn(unavailableEvent, "reason", reason)
			retryAfter = time.Now().Add(time.Second)
		}
	}
	defer stop(nil)
	for ctx.Err() == nil {
		var exited <-chan struct{}
		if active != nil {
			exited = active.done
		}
		select {
		case <-ctx.Done():
			return
		case <-exited:
			stop(errors.New("decoder exited"))
		case frame := <-a.frames:
			if active != nil && frame.cid != cid {
				stop(nil)
			}
			if active == nil {
				if time.Now().Before(retryAfter) {
					continue
				}
				started, err := start(ctx, frame.cid)
				if err != nil {
					stop(err)
					continue
				}
				active = started
				cid = frame.cid
			} else if frame.seq != lastSeq+1 {
				stop(errors.New("analysis queue dropped frames"))
				continue
			}
			if err := active.write(frame); err != nil {
				stop(err)
				continue
			}
			lastSeq = frame.seq
		}
	}
}
