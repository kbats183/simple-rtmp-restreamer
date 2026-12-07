package quality

import (
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"math"
	"time"
)

// FFmpeg supplies mono signed 16-bit PCM at 8 kHz. A quarter-second window
// contains enough samples to estimate correlations while keeping recovery fast
const (
	noiseSampleRate     = 8000
	noiseWindowSamples  = noiseSampleRate / 4
	noiseWindowSeconds  = float64(noiseWindowSamples) / noiseSampleRate
	noiseConfirmWindows = 20 // five seconds of decoded audio
)

// White noise has little correlation between nearby samples. Test multiple
// lags: a tone can have zero correlation at a single lag. Subtract the DC
// offset before measuring both level and correlation
func resemblesWhiteNoise(samples []float64) bool {
	var mean, energy float64
	for _, sample := range samples {
		mean += sample
	}
	mean /= float64(len(samples))
	for i := range samples {
		samples[i] -= mean
		energy += samples[i] * samples[i]
	}
	const minPower = 0.0000316228 // -45 dBFS, normalized mean-square level
	if energy < minPower*float64(len(samples)) {
		return false
	}
	// Filtered hiss can have correlated neighbors. A tone stays correlated
	// across multiple lags, which raises its RMS correlation
	const (
		lags               = 16
		maxPeakCorrelation = 0.45
		maxRMSCorrelation  = 0.15
	)
	var sumSquares float64
	for lag := 1; lag <= lags; lag++ {
		var correlation float64
		for i, sample := range samples[lag:] {
			correlation += sample * samples[i]
		}
		correlation /= energy
		if math.Abs(correlation) > maxPeakCorrelation {
			return false
		}
		sumSquares += correlation * correlation
	}
	return math.Sqrt(sumSquares/lags) <= maxRMSCorrelation
}

func detectWhiteNoise(pcm io.Reader, logger *slog.Logger, setState func(float64), watchdog *time.Timer) error {
	var raw [2 * noiseWindowSamples]byte
	var samples [noiseWindowSamples]float64
	var windows, consecutive int
	for {
		_, err := io.ReadFull(pcm, raw[:])
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil
		}
		if err != nil {
			return err
		}
		watchdog.Reset(audioDecoderTimeout)
		if windows == 0 {
			setState(0)
		}
		for i := range samples {
			samples[i] = float64(int16(binary.LittleEndian.Uint16(raw[2*i:]))) / 32768
		}
		if resemblesWhiteNoise(samples[:]) {
			consecutive++
			if consecutive == noiseConfirmWindows {
				setState(1)
				logger.Info("audio_white_noise_started", "audio_offset_seconds", float64(windows+1-consecutive)*noiseWindowSeconds)
			}
		} else {
			if consecutive >= noiseConfirmWindows {
				setState(0)
				logger.Info("audio_white_noise_ended", "audio_offset_seconds", float64(windows)*noiseWindowSeconds,
					"duration_seconds", float64(consecutive)*noiseWindowSeconds)
			}
			consecutive = 0
		}
		windows++
	}
}
