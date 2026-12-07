package medias

import (
	"net"
	"net/url"
	"runtime"
	"testing"
	"time"

	"github.com/kbats183/simple-rtmp-restreamer/pkg/api"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestPushConsumerPlayCountsDroppedBatches(t *testing.T) {
	t.Parallel()
	cn := &PushConsumer{
		frameCome: make(chan struct{}, 1),
		metrics:   newPushMetrics("test-push-overflow", "target"),
	}
	cn.isReady.Store(true)

	// The queue holds up to 90 batches; the 91st Play trims it to 45 and
	// appends, so after 100 batches 45 are dropped and 55 are queued.
	for range 100 {
		cn.Play(&MediaFrameBatch{})
	}

	if got := len(cn.framesBatches); got != 55 {
		t.Errorf("queued batches = %d, want 55", got)
	}
	if got := testutil.ToFloat64(cn.metrics.dropped); got != 45 {
		t.Errorf("dropped batches metric = %v, want 45", got)
	}
}

func TestPushConsumerPlayDoesNotCountDropsWhileDisconnected(t *testing.T) {
	t.Parallel()
	cn := &PushConsumer{
		frameCome: make(chan struct{}, 1),
		metrics:   newPushMetrics("test-push-overflow-disconnected", "target"),
	}

	for range 100 {
		cn.Play(&MediaFrameBatch{})
	}

	if got := testutil.ToFloat64(cn.metrics.dropped); got != 0 {
		t.Errorf("dropped batches metric = %v, want 0 while the target is not connected", got)
	}
}

//nolint:paralleltest // counts process-wide goroutines, so it must not run alongside other tests
func TestPushConnectionDoesNotLeakGoroutinesOnFailedHandshake(t *testing.T) {
	// A target that accepts TCP connections and closes them immediately,
	// so every session ends before the publish is accepted.
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			_ = c.Close()
		}
	}()

	u, err := url.Parse("rtmp://" + ln.Addr().String() + "/live/key")
	if err != nil {
		t.Fatal(err)
	}
	cn := &PushConsumer{
		url:       u,
		onReady:   make(chan struct{}),
		quit:      make(chan struct{}),
		frameCome: make(chan struct{}, 1),
		metrics:   newPushMetrics("test-push-leak", "target"),
	}

	before := runtime.NumGoroutine()
	for range 5 {
		_ = cn.connection()
	}

	// Goroutines exit asynchronously after the session ends.
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before {
		t.Errorf("goroutines: %d before 5 failed sessions, %d after; want no growth", before, after)
	}
}

func TestPushConsumerCloseBeforeFirstConnection(t *testing.T) {
	t.Parallel()
	// A port nobody listens on: every dial fails, so the consumer never gets a connection.
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	u, err := url.Parse("rtmp://" + addr + "/live/key")
	if err != nil {
		t.Fatal(err)
	}

	cn, err := NewPushConsumer((*api.PushTargetURL)(u), "target", "test-push-close-unconnected")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for testutil.ToFloat64(cn.metrics.connectFailures) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	// Used to panic with a nil pointer dereference, crashing the whole server.
	if err := cn.Close(); err != nil {
		t.Errorf("Close() = %v, want nil", err)
	}
	if !cn.IsClosed() {
		t.Error("IsClosed() = false after Close()")
	}
}
