package quality

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os/exec"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yapingcat/gomedia/go-codec"
)

func TestAnalyzerRetriesOnNextDecodablePacket(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var attempts int
		var written []uint64
		start := func(parent context.Context, _ codec.CodecID) (*decoder, error) {
			attempts++
			if attempts == 1 {
				return nil, exec.ErrNotFound
			}
			ctx, cancel := context.WithCancelCause(parent)
			d := &decoder{cancel: cancel, done: make(chan struct{}), write: func(p mediaPacket) error {
				written = append(written, p.seq)
				if p.seq == 3 {
					return errors.New("broken pipe")
				}
				return nil
			}}
			go func() { <-ctx.Done(); close(d.done) }()
			return d, nil
		}
		var unavailable int
		a := newAnalyzer(16, slog.New(slog.NewTextHandler(io.Discard, nil)), "unavailable", start, func() { unavailable++ })
		defer a.Close()
		offer := func() {
			a.offer(mediaPacket{})
			synctest.Wait()
		}
		offer() // FFmpeg is unavailable.
		offer() // Retry delay.
		time.Sleep(time.Second)
		offer() // Decoder starts, but the write fails.
		time.Sleep(time.Second)
		offer()
		offer()
		if attempts != 3 || unavailable != 2 || !slices.Equal(written, []uint64{3, 4, 5}) {
			t.Fatalf("attempts %d, unavailable %d, written %v", attempts, unavailable, written)
		}
	})
}

func TestVideoAnalyzerQueuesOnlyKeyframes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		cid   codec.CodecID
		frame []byte
	}{
		{codec.CODECID_VIDEO_H264, []byte{0, 0, 1, 0x67, 0, 0, 1, 0x68, 0, 0, 1, 0x65}},
		{codec.CODECID_VIDEO_H265, []byte{0, 0, 1, 0x40, 1, 0, 0, 1, 0x42, 1, 0, 0, 1, 0x44, 1, 0, 0, 1, 0x26, 1}},
	} {
		video := VideoAnalyzer{&analyzer{frames: make(chan mediaPacket, 2)}}
		data := bytes.Clone(tc.frame)
		for i := range 120 {
			video.Offer(tc.cid, uint32(i+1), uint32(i), data, i%60 == 0)
		}
		clear(data) // The publisher can reuse its buffer as soon as Offer returns.
		if len(video.frames) != 2 || video.seq != 2 {
			t.Fatalf("codec %v: queue length %d, sequence %d", tc.cid, len(video.frames), video.seq)
		}
		for i := range 2 {
			p := <-video.frames
			if p.cid != tc.cid || p.seq != uint64(i+1) || p.dts != uint32(i*60) || p.pts != p.dts+1 || !bytes.Equal(p.data, tc.frame) {
				t.Fatalf("codec %v: unexpected queued keyframe %+v", tc.cid, p)
			}
		}
	}
}
