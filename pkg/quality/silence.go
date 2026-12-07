package quality

import (
	"bufio"
	"io"
	"log/slog"
	"strconv"
	"strings"
)

const silenceMetadataFilter = `ametadata=mode=add:key=audio_ready:value=1:enable='eq(n,0)',silencedetect=n=-50dB:d=5,ametadata=mode=print:file='pipe\:2':direct=1`

func logSilenceEvents(output io.Reader, logger *slog.Logger, setState func(float64)) error {
	scanner := bufio.NewScanner(output)
	var start float64
	for scanner.Scan() {
		line := scanner.Text()
		if line == "audio_ready=1" {
			setState(0)
			continue
		}
		key, raw, ok := strings.Cut(line, "=")
		if !ok || !strings.HasPrefix(key, "lavfi.silence_") {
			continue
		}
		value, parseErr := strconv.ParseFloat(raw, 64)
		if parseErr != nil {
			continue
		}
		switch key {
		case "lavfi.silence_start":
			setState(1)
			start = value
			logger.Info("audio_silence_started", "audio_offset_seconds", start)
		case "lavfi.silence_end":
			setState(0)
			logger.Info("audio_silence_ended", "audio_offset_seconds", value, "duration_seconds", value-start)
		}
	}
	return scanner.Err()
}
