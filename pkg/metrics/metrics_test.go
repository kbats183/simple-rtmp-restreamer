package metrics

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

// hasSeries reports whether the collector currently exports a series whose
// labels include all of the given label pairs.
func hasSeries(t *testing.T, c prometheus.Collector, labels prometheus.Labels) bool {
	t.Helper()
	ch := make(chan prometheus.Metric)
	go func() {
		c.Collect(ch)
		close(ch)
	}()
	found := false
	for m := range ch {
		var pb dto.Metric
		if err := m.Write(&pb); err != nil {
			t.Fatalf("write metric: %v", err)
		}
		matched := 0
		for _, lp := range pb.GetLabel() {
			if v, ok := labels[lp.GetName()]; ok && v == lp.GetValue() {
				matched++
			}
		}
		if matched == len(labels) {
			found = true
		}
	}
	return found
}

func TestHandlerExposesRuntimeAndServiceMetrics(t *testing.T) {
	t.Parallel()
	IngestActive.WithLabelValues("test-handler").Set(1)

	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	body, _ := io.ReadAll(rec.Body)
	for _, want := range []string{
		"go_goroutines",
		"go_memstats_heap_alloc_bytes",
		`restreamer_ingest_active{stream="test-handler"} 1`,
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("metrics output does not contain %q", want)
		}
	}
}

func TestDeletePushTargetRemovesOnlyThatTarget(t *testing.T) {
	t.Parallel()
	const stream = "test-delete-target"
	PushConnected.With(PushLabels(stream, "youtube")).Set(1)
	PushErrors.With(prometheus.Labels{labelStream: stream, labelTarget: "youtube", labelCode: "NetStream.Publish.BadName"}).Inc()
	PushConnected.With(PushLabels(stream, "twitch")).Set(1)

	DeletePushTarget(stream, "youtube")

	if hasSeries(t, PushConnected, PushLabels(stream, "youtube")) {
		t.Error("push_connected series of the deleted target still exported")
	}
	if hasSeries(t, PushErrors, PushLabels(stream, "youtube")) {
		t.Error("push_errors_total series of the deleted target still exported")
	}
	if !hasSeries(t, PushConnected, PushLabels(stream, "twitch")) {
		t.Error("push_connected series of another target was deleted")
	}
}

func TestDeleteStreamRemovesAllStreamSeries(t *testing.T) {
	t.Parallel()
	const stream = "test-delete-stream"
	IngestFrames.WithLabelValues(stream, "video", "h264").Inc()
	PushErrors.With(prometheus.Labels{labelStream: stream, labelTarget: "vk", labelCode: "NetConnection.Connect.Rejected"}).Inc()
	IngestActive.WithLabelValues("test-delete-stream-other").Set(1)

	DeleteStream(stream)

	streamLabels := prometheus.Labels{labelStream: stream}
	if hasSeries(t, IngestFrames, streamLabels) {
		t.Error("ingest_frames_total series of the deleted stream still exported")
	}
	if hasSeries(t, PushErrors, streamLabels) {
		t.Error("push_errors_total series of the deleted stream still exported")
	}
	if !hasSeries(t, IngestActive, prometheus.Labels{labelStream: "test-delete-stream-other"}) {
		t.Error("series of another stream was deleted")
	}
}
