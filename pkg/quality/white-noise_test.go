package quality

import (
	"bytes"
	"encoding/binary"
	"log/slog"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

func TestWhiteNoiseTransitions(t *testing.T) {
	t.Parallel()
	watchdog := time.NewTimer(time.Hour)
	defer watchdog.Stop()
	random := rand.New(rand.NewPCG(4, 17))
	var pcm bytes.Buffer
	appendWindows := func(count int, signal func(int) float64) {
		var sample [2]byte
		for i := range count * noiseWindowSamples {
			binary.LittleEndian.PutUint16(sample[:], uint16(int16(32767*signal(i))))
			pcm.Write(sample[:])
		}
	}
	white := func(_ int) float64 { return 0.3 * (2*random.Float64() - 1) }
	// Each negative control lasts long enough to trigger a false episode.
	appendWindows(24, func(_ int) float64 { return 0 })
	appendWindows(24, func(i int) float64 { return white(i) * 0.001 })
	appendWindows(24, func(i int) float64 { return 0.3 * math.Sin(2*math.Pi*440*float64(i)/noiseSampleRate) })
	// A tone carrying about 30% of the power gives moderate correlation at many lags.
	appendWindows(24, func(i int) float64 {
		return white(i) + 0.16*math.Sin(2*math.Pi*440*float64(i)/noiseSampleRate)
	})
	var previous float64
	appendWindows(24, func(i int) float64 {
		previous = 0.85*previous + 0.15*white(i)
		return previous
	})
	appendWindows(noiseConfirmWindows-1, white)
	appendWindows(2, func(_ int) float64 { return 0 })

	var states []float64
	record := func(state float64) { states = append(states, state) }
	if err := detectWhiteNoise(&pcm, slog.Default(), record, watchdog); err != nil || !slices.Equal(states, []float64{0}) {
		t.Fatalf("negative controls: states %v, error %v", states, err)
	}
	appendWindows(noiseConfirmWindows, white)
	appendWindows(2, func(_ int) float64 { return 0 })
	states = nil
	if err := detectWhiteNoise(&pcm, slog.Default(), record, watchdog); err != nil || !slices.Equal(states, []float64{0, 1, 0}) {
		t.Fatalf("white noise and recovery: states %v, error %v", states, err)
	}
	// Mixing in the previous sample mimics hiss with correlated neighbors.
	previous = 0
	appendWindows(noiseConfirmWindows, func(i int) float64 {
		current := white(i)
		hiss := current + 0.38*previous
		previous = current
		return hiss
	})
	appendWindows(2, func(_ int) float64 { return 0 })
	states = nil
	if err := detectWhiteNoise(&pcm, slog.Default(), record, watchdog); err != nil || !slices.Equal(states, []float64{0, 1, 0}) {
		t.Fatalf("filtered hiss and recovery: states %v, error %v", states, err)
	}
}
