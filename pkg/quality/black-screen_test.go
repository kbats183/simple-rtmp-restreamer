package quality

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestBlackScreenConfirmation(t *testing.T) {
	t.Parallel()
	// A bright frame and a gap in input must both interrupt confirmation.
	samples := []struct{ second, blackPercent int }{
		{0, 100}, {3, 100}, {4, 97},
		{5, 98}, {20, 100}, {26, 98}, {30, 98}, {31, 0},
	}
	var metadata strings.Builder
	for i, s := range samples {
		fmt.Fprintf(&metadata, "frame:%d pts:0 pts_time:%d\nlavfi.blackframe.pblack=%d\n", i, s.second, s.blackPercent)
	}
	watchdog := time.NewTimer(time.Hour)
	defer watchdog.Stop()
	var states []float64
	err := readVideoQuality(strings.NewReader(metadata.String()), func(v float64) {
		states = append(states, v)
	}, func(float64) {}, slog.Default(), watchdog)
	if err != nil || !slices.Equal(states, []float64{0, 0, 0, 0, 0, 0, 1, 0}) {
		t.Fatalf("states %v, error %v", states, err)
	}
}
