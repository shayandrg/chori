package engine

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/transport"
	"github.com/xtls/xray-core/transport/pipe"
)

func newTestLink() *transport.Link {
	upR, upW := pipe.New()
	_, downW := pipe.New()
	_ = upW
	return &transport.Link{Reader: upR, Writer: downW}
}

func TestDialGateCapsPendingSetupsUntilFirstReply(t *testing.T) {
	g := newDialGate()
	var inFlight, peak atomic.Int32
	reply := make(chan struct{})
	var wg sync.WaitGroup
	for range maxPendingSetups * 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g.dispatch(context.Background(), newTestLink(), func(_ context.Context, l *transport.Link) {
				n := inFlight.Add(1)
				for {
					p := peak.Load()
					if n <= p || peak.CompareAndSwap(p, n) {
						break
					}
				}
				<-reply
				inFlight.Add(-1)
				_ = l.Writer.WriteMultiBuffer(buf.MultiBuffer{buf.FromBytes([]byte("hi"))})
			})
		}()
	}
	time.Sleep(200 * time.Millisecond)
	if got := peak.Load(); got != maxPendingSetups {
		t.Fatalf("expected %d connections setting up at once, got %d", maxPendingSetups, got)
	}
	close(reply)
	wg.Wait()
	if len(g.slots) != 0 {
		t.Fatalf("slots leaked: %d", len(g.slots))
	}
}

func TestDialGateRestsAfterAFailureRunAndRecoversOnSuccess(t *testing.T) {
	g := newDialGate()
	fail := func(context.Context, *transport.Link) {}
	for range failuresBeforeRest {
		g.dispatch(context.Background(), newTestLink(), fail)
	}
	called := false
	g.dispatch(context.Background(), newTestLink(), func(context.Context, *transport.Link) { called = true })
	if called {
		t.Fatal("expected new connections to fail fast while resting")
	}

	g.mu.Lock()
	g.restUntil = time.Time{}
	g.mu.Unlock()
	ok := func(_ context.Context, l *transport.Link) {
		_ = l.Writer.WriteMultiBuffer(buf.MultiBuffer{buf.FromBytes([]byte("hi"))})
	}
	for range failuresBeforeRest - 1 {
		g.dispatch(context.Background(), newTestLink(), fail)
	}
	g.dispatch(context.Background(), newTestLink(), ok)
	g.dispatch(context.Background(), newTestLink(), fail)
	if g.resting() {
		t.Fatal("a success in between should reset the failure run")
	}
}

func TestDialGateFirstReplyWriterKeepsCloseAndInterrupt(t *testing.T) {
	_, downW := pipe.New()
	w := &firstReplyWriter{Writer: downW, onReply: func() {}}
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	w.Interrupt()
}
