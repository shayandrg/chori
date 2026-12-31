package engine

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/xraywrap"
)

// routeTest is a running speed test over WARP, Psiphon or VPN Gate. startMu
// guards it.
type routeTest struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// beginRouteTest registers a test, so that a connection can end it, and runs
// read while no connection is being changed. linuxTun says a Linux VPN is
// running that the test has to avoid.
func (e *Engine) beginRouteTest(ctx context.Context, name string, read func()) (_ context.Context, linuxTun bool, end func(), err error) {
	if !e.connectMu.TryLock() {
		return nil, false, nil, fmt.Errorf("A connection is being changed. Test %s again when it is done", name)
	}
	defer e.connectMu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	test := &routeTest{cancel: cancel, done: make(chan struct{})}
	e.startMu.Lock()
	defer e.startMu.Unlock()
	if e.routeTest != nil {
		cancel()
		return nil, false, nil, errors.New("Another route test is already running")
	}
	e.routeTest = test
	read()
	st := e.Status()
	return ctx, runtime.GOOS == "linux" && st.Connected && st.Mode == model.ModeTun, func() {
		cancel()
		e.startMu.Lock()
		e.routeTest = nil
		e.startMu.Unlock()
		close(test.done)
	}, nil
}

// chainSpeed downloads through hop and then the exit server.
func chainSpeed(ctx context.Context, hop, exit model.ConfigNode, req model.RouteTestRequest) (int64, error) {
	timeout := time.Duration(req.SpeedTimeoutMs) * time.Millisecond
	if timeout < 1500*time.Millisecond || timeout > 30*time.Second {
		timeout = 10 * time.Second
	}
	probe, err := xraywrap.NewProberWithURLs("", req.SpeedTestURL)
	if err != nil {
		return 0, err
	}
	defer probe.Close()
	first, err := xraywrap.BuildOutboundDetour(hop, "hop", "", "", 0, "")
	if err != nil {
		return 0, err
	}
	main, err := xraywrap.BuildOutboundDetour(exit, "main-exit", "", "", 0, "")
	if err != nil {
		return 0, err
	}
	// Both tries share this limit.
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var mirrors []string
	if req.SpeedTestURL != "" {
		mirrors = []string{req.SpeedTestURL}
	}
	speed, err := probe.MeasureChainSpeedParallel(ctx, first, main, mirrors, timeout)
	if err != nil && ctx.Err() == nil {
		// One connection has more patience with a very slow route.
		return probe.MeasureChainSpeed(ctx, first, main, max(timeout, 10*time.Second))
	}
	return speed, err
}

// endRouteTest stops a running test and waits for it, because two clients
// must not share a WARP identity or a Psiphon data folder.
func (e *Engine) endRouteTest() {
	e.startMu.Lock()
	test := e.routeTest
	e.startMu.Unlock()
	if test != nil {
		test.cancel()
		<-test.done
	}
}

// beginStart lets CancelStart end a connection attempt. Call the returned
// function when the attempt is over.
func (e *Engine) beginStart(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	e.startMu.Lock()
	e.cancelStart = cancel
	e.startMu.Unlock()
	return ctx, func() {
		cancel()
		e.startMu.Lock()
		e.cancelStart = nil
		e.startMu.Unlock()
	}
}

// CancelStart ends a connection attempt or a WARP, Psiphon, VPN Gate or Tor
// test that is still running. An established connection is left alone.
func (e *Engine) CancelStart() {
	e.StopTorScan()
	e.startMu.Lock()
	defer e.startMu.Unlock()
	if e.cancelStart != nil {
		e.cancelStart()
	}
	if e.routeTest != nil {
		e.routeTest.cancel()
	}
}

func (e *Engine) connectStage(stage string) {
	e.broadcast(model.EventEnvelope{Type: "connect_stage", Payload: map[string]string{"stage": stage}})
}
