package engine

import (
	"context"
	"sync"
	"time"

	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/transport"
)

// Without mux every proxied connection is its own TLS handshake to the server.
// When the network starts cutting those handshakes, browsers and Xray retry at
// once, hundreds of handshakes pile up, the core runs out of CPU and even
// direct traffic stalls. dialGate bounds that: only a few connections may be
// setting up at a time, and a run of failures pauses new attempts briefly.
const (
	maxPendingSetups   = 16
	setupWindow        = 10 * time.Second
	failuresBeforeRest = 8
	restAfterFailures  = 3 * time.Second
)

type dialGate struct {
	slots chan struct{}

	mu         sync.Mutex
	failStreak int
	restUntil  time.Time
}

func newDialGate() *dialGate {
	return &dialGate{slots: make(chan struct{}, maxPendingSetups)}
}

// resting reports whether new connections should fail fast for now.
func (g *dialGate) resting() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return time.Now().Before(g.restUntil)
}

func (g *dialGate) record(ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if ok {
		g.failStreak = 0
		return
	}
	g.failStreak++
	if g.failStreak >= failuresBeforeRest {
		g.failStreak = 0
		g.restUntil = time.Now().Add(restAfterFailures)
	}
}

// dispatch runs inner while holding a setup slot until the first byte comes
// back from the server, or setupWindow passes, or the connection ends.
func (g *dialGate) dispatch(ctx context.Context, link *transport.Link, inner func(context.Context, *transport.Link)) {
	if g.resting() {
		interruptLink(link)
		return
	}
	select {
	case g.slots <- struct{}{}:
	case <-ctx.Done():
		interruptLink(link)
		return
	}

	var once sync.Once
	answered := false
	release := func(ok bool) {
		once.Do(func() {
			<-g.slots
			answered = ok
			if ok {
				g.record(true)
			}
		})
	}
	timer := time.AfterFunc(setupWindow, func() { release(false) })
	defer timer.Stop()

	wrapped := *link
	if link.Writer != nil {
		wrapped.Writer = &firstReplyWriter{Writer: link.Writer, onReply: func() { release(true) }}
	}
	inner(ctx, &wrapped)

	timedOut := !timer.Stop()
	release(false)
	if !answered && !timedOut {
		g.record(false)
	}
}

func interruptLink(link *transport.Link) {
	if link == nil {
		return
	}
	common.Interrupt(link.Reader)
	common.Interrupt(link.Writer)
}

// firstReplyWriter calls onReply when the first downlink data arrives.
type firstReplyWriter struct {
	buf.Writer
	once    sync.Once
	onReply func()
}

func (w *firstReplyWriter) WriteMultiBuffer(mb buf.MultiBuffer) error {
	if !mb.IsEmpty() {
		w.once.Do(w.onReply)
	}
	return w.Writer.WriteMultiBuffer(mb)
}

func (w *firstReplyWriter) Close() error {
	return common.Close(w.Writer)
}

func (w *firstReplyWriter) Interrupt() {
	common.Interrupt(w.Writer)
}
