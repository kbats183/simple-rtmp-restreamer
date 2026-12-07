package rtmpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kbats183/simple-rtmp-restreamer/pkg/metrics"
	"github.com/kbats183/simple-rtmp-restreamer/pkg/registry"
)

// Exercise the actual RTMP publish callback and GoMedia framing for both audio codecs.
//
//nolint:paralleltest // The registry reads from the working directory and the session uses the default logger.
func TestAudioQualityOnLiveStream(t *testing.T) {
	for _, encoder := range []string{"aac", "libmp3lame"} {
		t.Run(encoder, func(t *testing.T) {
			testAudioQualityOnLiveStream(t, encoder)
		})
	}
}

func testAudioQualityOnLiveStream(t *testing.T, encoder string) {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("requires ffmpeg on PATH")
	}
	t.Chdir(t.TempDir())
	reg := registry.NewRegistry()
	const stream = "quality-test"
	if err = reg.Update(&registry.ExternalStream{Name: stream}); err != nil {
		t.Fatal(err)
	}
	entry, err := reg.GetInternalStream(stream)
	if err != nil {
		t.Fatal(err)
	}
	defer entry.Quit()

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	events, err := os.CreateTemp(t.TempDir(), "events")
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(events, nil)))
	defer slog.SetDefault(previous)

	server := NewMediaServer(MediaServerConfig{}, reg)
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, acceptErr := listener.Accept()
		if acceptErr == nil {
			session := server.newMediaSession(conn)
			session.init()
			session.start()
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	const audio = "sine=frequency=440:duration=25,volume=0:enable='between(t,10,25)'[intro];" +
		"anoisesrc=color=white:amplitude=0.25:seed=42:sample_rate=44100:duration=7[noise];" +
		"sine=frequency=440:duration=3[outro];[intro][noise][outro]concat=n=3:v=0:a=1"
	cmd := exec.CommandContext(ctx, ffmpeg, "-loglevel", "error", "-re", "-f", "lavfi",
		"-i", audio, "-re", "-f", "lavfi", "-i", "color=size=32x32:rate=5",
		"-c:a", encoder, "-b:a", "128k", "-c:v", "libx264",
		"-tune", "zerolatency", "-flush_packets", "1", "-t", "35", "-f", "flv", "rtmp://"+listener.Addr().String()+"/live/"+stream)
	published := make(chan struct{})
	var output []byte
	var publishErr error
	go func() {
		defer close(published)
		output, publishErr = cmd.CombinedOutput()
	}()
	qualityStates := func() map[string]string {
		states := make(map[string]string)
		rec := httptest.NewRecorder()
		metrics.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		for line := range strings.SplitSeq(rec.Body.String(), "\n") {
			name, value, ok := strings.Cut(line, `{stream="quality-test"} `)
			if ok {
				states[name] = value
			}
		}
		return states
	}
	history := map[string][]string{"restreamer_ingest_audio_silence": nil, "restreamer_ingest_audio_white_noise": nil}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
sample:
	for {
		select {
		case <-published:
			break sample
		case <-ticker.C:
			current := qualityStates()
			for name, states := range history {
				state := current[name]
				if (state == "0" || state == "1") && (len(states) == 0 || state != states[len(states)-1]) {
					history[name] = append(states, state)
				}
			}
		}
	}
	_ = listener.Close()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("publish session did not stop")
	}
	if publishErr != nil {
		t.Fatalf("publish: %v: %s", publishErr, output)
	}
	final := qualityStates()
	for name, states := range history {
		if !slices.Equal(states, []string{"0", "1", "0"}) || final[name] != "-1" {
			t.Fatalf("unexpected %s: live states %v, final state %q", name, states, final[name])
		}
	}
	snapshot, err := os.Open(events.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	decoder := json.NewDecoder(snapshot)
	var started, ended, noiseStarted, noiseEnded int
	for {
		var event struct {
			Message  string  `json:"msg"`
			Stream   string  `json:"stream"`
			Offset   float64 `json:"audio_offset_seconds"`
			Duration float64 `json:"duration_seconds"`
			Reason   string  `json:"reason"`
		}
		if err = decoder.Decode(&event); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if event.Stream != stream {
			continue
		}
		switch event.Message {
		case "audio_white_noise_started":
			noiseStarted++
			if math.Abs(event.Offset-25) > 0.5 {
				t.Errorf("unexpected white noise start: %+v", event)
			}
		case "audio_white_noise_ended":
			noiseEnded++
			if noiseStarted != 1 || math.Abs(event.Offset-32) > 0.5 || math.Abs(event.Duration-7) > 0.5 {
				t.Errorf("unexpected white noise end: %+v", event)
			}
		case "audio_silence_started":
			started++
			if math.Abs(event.Offset-10) > 0.25 {
				t.Errorf("unexpected silence start: %+v", event)
			}
		case "audio_silence_ended":
			ended++
			if started != 1 || math.Abs(event.Offset-25) > 0.25 || math.Abs(event.Duration-15) > 0.25 {
				t.Errorf("unexpected silence end: %+v", event)
			}
		case "audio_analysis_unavailable":
			t.Errorf("audio analysis unavailable during a valid %s stream: %s", encoder, event.Reason)
		}
	}
	if started != 1 || ended != 1 {
		t.Fatalf("expected one silence episode, got %d starts and %d ends", started, ended)
	}
	if noiseStarted != 1 || noiseEnded != 1 {
		t.Fatalf("expected one white noise episode, got %d starts and %d ends", noiseStarted, noiseEnded)
	}
}
