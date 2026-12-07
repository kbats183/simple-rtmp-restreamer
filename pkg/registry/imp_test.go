package registry

import (
	"fmt"
	"io"
	"log"
	"net"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kbats183/simple-rtmp-restreamer/pkg/api"
	"github.com/kbats183/simple-rtmp-restreamer/pkg/rtmpserver/medias"
)

// fakeConsumer stands in for a player connected to the stream.
type fakeConsumer struct {
	id     string
	closed atomic.Bool
}

func (c *fakeConsumer) Play(*medias.MediaFrameBatch) {}
func (c *fakeConsumer) ID() string                   { return c.id }
func (c *fakeConsumer) IsClosed() bool               { return c.closed.Load() }
func (c *fakeConsumer) Close() error                 { c.closed.Store(true); return nil }

// closedPortURL returns an RTMP URL on a local port nobody listens on,
// so push consumers fail to connect immediately, like an unreachable platform.
func closedPortURL(t *testing.T, key string) *api.PushTargetURL {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	u, err := url.Parse("rtmp://" + addr + "/live/" + key)
	if err != nil {
		t.Fatal(err)
	}
	return (*api.PushTargetURL)(u)
}

// TestRegistryConcurrentAccess runs API calls, frame dispatch and player
// connections at the same time, the way they happen during a live broadcast.
// Run it with -race.
//
//nolint:paralleltest // uses t.Chdir and the global logger, so it cannot run in parallel
func TestRegistryConcurrentAccess(t *testing.T) {
	t.Chdir(t.TempDir()) // the registry persists itself to a file in the working directory
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(io.Discard) })

	r := NewRegistry()
	if err := r.Update(&ExternalStream{Name: "live"}); err != nil {
		t.Fatal(err)
	}
	stream, err := r.GetInternalStream("live")
	if err != nil {
		t.Fatal(err)
	}
	targets := []*api.PushTargetURL{closedPortURL(t, "key-1"), closedPortURL(t, "key-2")}

	done := make(chan struct{})
	var wg sync.WaitGroup
	loop := func(f func(i int)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-done:
					return
				default:
				}
				f(i)
			}
		}()
	}

	// Publisher: frame batches drive Stream.dispatch -> updateConsumers.
	loop(func(int) {
		stream.OnFrameBatch(&medias.MediaFrameBatch{StartTime: time.Now()})
		time.Sleep(time.Millisecond)
	})
	// Web UI polling and API reads.
	loop(func(int) { _, _ = r.GetStreamsStatus() })
	loop(func(int) { _, _ = r.GetStreams() })
	// Adding and removing push targets during the broadcast.
	loop(func(i int) {
		target := targets[i%len(targets)]
		_ = r.AddStreamTarget("live", target, "")
		_ = r.DeleteStreamTarget("live", target.String())
	})
	// Creating and deleting other streams.
	loop(func(i int) {
		name := fmt.Sprintf("other-%d", i%3)
		_ = r.Update(&ExternalStream{Name: name})
		_ = r.DeleteStream(name)
	})
	// Players connecting.
	loop(func(i int) {
		stream.AddConsumer(&fakeConsumer{id: fmt.Sprintf("player-%d", i)})
		time.Sleep(time.Millisecond)
	})

	time.Sleep(time.Second)
	close(done)
	wg.Wait()
	_ = r.DeleteStream("live")
}
