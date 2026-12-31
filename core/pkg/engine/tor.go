package engine

import (
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/choriconnect/chori-core/pkg/geodata"
	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/torclient"
	"github.com/choriconnect/chori-core/pkg/xraywrap"
)

const torID = "managed-tor"

// torOptions says where Tor keeps its data and how it reaches the network.
func (e *Engine) torOptions() torclient.Options {
	if runtime.GOOS == "windows" {
		dir, _ := os.UserConfigDir()
		return torclient.Options{Dir: filepath.Join(dir, "Chori")}
	}
	// Tor cannot mark its sockets, which would send them into its own tunnel.
	var mark int32
	if e.tunMgr.IsElevated() {
		mark = linuxBypassMark
	}
	return torclient.Options{
		Dir: filepath.Dir(geodata.DefaultDataDir()),
		Dial: func(ctx context.Context, addr string) (net.Conn, error) {
			return xraywrap.DialDirect(ctx, "tcp", addr, 0, mark, 15*time.Second)
		},
		Listen: func(ctx context.Context) (net.PacketConn, error) {
			return xraywrap.ListenDirect(ctx, 0, mark)
		},
	}
}

// torExit returns the exit server if Tor can carry traffic to it.
func torExit(uri string) (model.ConfigNode, error) {
	exit, err := parseExit(uri)
	if err != nil {
		return exit, err
	}
	if exit.Protocol == "hysteria" || exit.Network == "quic" || exit.Network == "kcp" {
		return exit, fmt.Errorf("Tor requires a TCP exit. Choose PL4 Cloudflare")
	}
	if exit.Protocol == "vless" && (exit.TLS == "" || exit.TLS == "none") {
		return exit, fmt.Errorf("Tor requires encrypted VLESS. Choose PL4 Cloudflare")
	}
	return exit, nil
}

// claimTor gives one scan or startup at a time the use of Tor's data folders,
// which two Tor processes cannot share. Connecting takes over from a scan.
func (e *Engine) claimTor(parent context.Context, takeOver bool) (context.Context, func(), error) {
	for {
		e.torScanMu.Lock()
		if e.torCancel == nil {
			ctx, cancel := context.WithCancel(parent)
			done := make(chan struct{})
			e.torCancel, e.torDone = cancel, done
			e.torScanMu.Unlock()
			return ctx, func() {
				cancel()
				e.torScanMu.Lock()
				e.torCancel, e.torDone = nil, nil
				e.torScanMu.Unlock()
				close(done)
			}, nil
		}
		running := e.torDone
		if takeOver {
			e.torCancel()
		}
		e.torScanMu.Unlock()
		if !takeOver {
			return nil, nil, fmt.Errorf("A Tor scan is already running")
		}
		select {
		case <-running:
		case <-parent.Done():
			return nil, nil, parent.Err()
		}
	}
}

// ScanTor finds the fastest way to reach Tor and leaves the connection alone.
func (e *Engine) ScanTor(parent context.Context, req model.ConnectRequest) (*model.TorResult, error) {
	if !torclient.Supported() {
		return nil, fmt.Errorf("Tor is not available on this system")
	}
	exit, err := torExit(req.MainConfigURI)
	if err != nil {
		return nil, err
	}
	e.connectMu.Lock()
	ctx, release, err := e.claimTor(parent, false)
	active := e.tor
	e.connectMu.Unlock()
	if err != nil {
		return nil, err
	}
	defer release()
	client, _, result, err := e.scanTor(ctx, req, exit, active)
	if err != nil {
		return nil, err
	}
	if client != active {
		client.Stop()
	}
	return result, nil
}

// Called under connectMu. Never use a caller-supplied SOCKS endpoint for Tor.
func (e *Engine) prepareTor(parent context.Context, req *model.ConnectRequest) error {
	exit, err := torExit(req.MainConfigURI)
	if err != nil {
		return err
	}
	ctx, release, err := e.claimTor(parent, true)
	if err != nil {
		return err
	}
	defer release()
	if req.TorScanLimit > 0 {
		client, hop, result, err := e.scanTor(ctx, *req, exit, e.tor)
		if err != nil {
			return err
		}
		e.pendingTor, req.Hop, req.TorResult = client, hop, result
		return nil
	}
	if e.tor != nil && (req.TorMethod == "" || req.TorMethod == e.tor.Method) {
		req.TorResult = e.Status().TorResult
		req.Hop, err = workingCircuit(ctx, e.torHop, exit)
		return err
	}
	method := req.TorMethod
	if method == "" {
		method = torclient.Direct
	}
	client, err := torclient.Start(ctx, method, e.torOptions())
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		xraywrap.LogInfo(fmt.Sprintf("Tor over %s: %v", method, err))
		return fmt.Errorf("Could not reach Tor over %s. Rescan Tor to find a method that works", method)
	}
	e.pendingTor = client
	req.TorResult = &model.TorResult{Method: method}
	req.Hop, err = workingCircuit(ctx, isolate(torNode(client)), exit)
	return err
}

// scanTor measures every method and returns the winner still running. The
// caller owns it, unless it is the active client. All others are stopped.
func (e *Engine) scanTor(ctx context.Context, req model.ConnectRequest, exit model.ConfigNode, active *torclient.Client) (winner *torclient.Client, hop model.ConfigNode, result *model.TorResult, err error) {
	limit := req.TorScanLimit
	if limit < 1 || limit > 20 {
		return nil, hop, nil, fmt.Errorf("Tor scan limit must be between 1 and 20")
	}
	limit = max(limit, len(torclient.Methods))
	timeout := time.Duration(req.TorSpeedTimeoutMs) * time.Millisecond
	if timeout < 1500*time.Millisecond || timeout > 30*time.Second {
		timeout = 10 * time.Second
	}
	e.torProgress("baseline", 0, limit, 0, 0)
	baseline, err := e.torBaseline(ctx, timeout)
	if err != nil {
		return nil, hop, nil, err
	}
	clients := e.bootstrapTor(ctx, active, baseline)
	defer func() {
		for _, c := range clients {
			if c != winner && c != active {
				c.Stop()
			}
		}
	}()
	if ctx.Err() != nil {
		return nil, hop, nil, ctx.Err()
	}
	if len(clients) == 0 {
		return nil, hop, nil, fmt.Errorf("Tor is unreachable on this network, directly and over every bridge type")
	}

	probe, err := xraywrap.NewProber("")
	if err != nil {
		return nil, hop, nil, err
	}
	defer probe.Close()
	main, err := xraywrap.BuildOutboundDetour(exit, "proxy", "hop", "", 0, "")
	if err != nil {
		return nil, hop, nil, err
	}
	byPort := map[int]*torclient.Client{}
	var hops []model.ConfigNode
	for _, c := range clients {
		byPort[c.Port] = c
		hops = append(hops, torNode(c))
	}
	hop, best, err := pickTorHop(ctx, hops, baseline, limit, func(candidate model.ConfigNode) (int64, error) {
		h, err := xraywrap.BuildOutboundDetour(candidate, "hop", "", "", 0, "")
		if err != nil {
			return 0, err
		}
		c := byPort[candidate.Port]
		speed, err := probe.MeasureTorSpeed(ctx, h, main, timeout)
		if err != nil {
			xraywrap.LogInfo(fmt.Sprintf("Tor over %s: speed test failed: %v", c.Method, err))
			return 0, err
		}
		xraywrap.LogInfo(fmt.Sprintf("Tor over %s: %d KB/s", c.Method, speed/1024))
		if ctx.Err() == nil && speed > 0 && (result == nil || speed > result.Speed) {
			result = &model.TorResult{Method: c.Method, Speed: speed, TestedAt: time.Now().UnixMilli(), Circuits: c.Circuits(ctx, candidate.Username)}
		}
		return speed, nil
	}, func(attempt int, candidate model.ConfigNode, best int64) {
		e.torProgress(byPort[candidate.Port].Method, attempt, limit, baseline, best)
	})
	if err != nil {
		return nil, hop, nil, err
	}
	fastest := byPort[hop.Port]
	select {
	case <-fastest.Done:
		return nil, hop, nil, fmt.Errorf("Tor stopped during the scan. Try again")
	default:
	}
	winner = fastest
	e.torProgress("selected", 0, limit, baseline, best)
	return winner, hop, result, nil
}

func torNode(c *torclient.Client) model.ConfigNode {
	return model.ConfigNode{ID: torID, Protocol: "socks", Remark: "Tor " + c.Method, Address: "127.0.0.1", Port: c.Port}
}

// IsolateSOCKSAuth gives each set of credentials its own circuits.
func isolate(hop model.ConfigNode) model.ConfigNode {
	hop.Username, hop.Password = "chori-"+rand.Text(), "tor"
	return hop
}

// Bootstrap in parallel. The speed tests run one at a time afterwards so the
// methods never compete for bandwidth.
func (e *Engine) bootstrapTor(ctx context.Context, active *torclient.Client, baseline int64) []*torclient.Client {
	type started struct {
		index  int
		client *torclient.Client
	}
	methods := torclient.Methods
	ready := make(chan started, len(methods))
	e.torProgress("bootstrap", 0, len(methods), baseline, 0)
	// Snowflake is slow enough that downloading Tor's relay list over it can
	// use up its time. Start it once another method has a list to copy.
	seeded, seed := context.WithTimeout(ctx, 30*time.Second)
	defer seed()
	for i, method := range methods {
		if active != nil && active.Method == method {
			ready <- started{i, active}
			continue
		}
		go func() {
			if method == torclient.Snowflake {
				<-seeded.Done()
			}
			c, err := torclient.Start(ctx, method, e.torOptions())
			if err != nil && ctx.Err() == nil {
				xraywrap.LogInfo(fmt.Sprintf("Tor over %s is unavailable: %v", method, err))
			}
			ready <- started{i, c}
		}()
	}
	slots := make([]*torclient.Client, len(methods))
	for i := range methods {
		r := <-ready
		slots[r.index] = r.client
		if r.client != nil {
			seed()
		}
		e.torProgress("bootstrap", i+1, len(methods), baseline, 0)
	}
	return slices.DeleteFunc(slots, func(c *torclient.Client) bool { return c == nil })
}

// workingCircuit returns hop, or the same Tor client on new circuits when the
// ones it has cannot carry traffic to the exit server. Many cannot.
func workingCircuit(ctx context.Context, hop, exit model.ConfigNode) (model.ConfigNode, error) {
	main, err := xraywrap.BuildOutboundDetour(exit, "proxy", "hop", "", 0, "")
	if err != nil {
		return hop, err
	}
	probe, err := xraywrap.NewProber("https://www.gstatic.com/generate_204")
	if err != nil {
		return hop, err
	}
	defer probe.Close()
	return firstWorking(ctx, hop, func(candidate model.ConfigNode) error {
		h, err := xraywrap.BuildOutboundDetour(candidate, "hop", "", "", 0, "")
		if err != nil {
			return err
		}
		_, err = probe.MeasureChainDelay(ctx, h, main, 15*time.Second)
		return err
	})
}

func firstWorking(ctx context.Context, hop model.ConfigNode, check func(model.ConfigNode) error) (model.ConfigNode, error) {
	for range 4 {
		err := check(hop)
		if ctx.Err() != nil {
			return hop, ctx.Err()
		}
		if err == nil {
			return hop, nil
		}
		xraywrap.LogInfo(fmt.Sprintf("Tor circuit could not reach the exit server: %v", err))
		hop = isolate(hop)
	}
	return hop, fmt.Errorf("Tor connected, but could not reach the exit server. Try again or rescan Tor")
}

// TorCircuits refreshes a live result without waiting behind a new scan.
func (e *Engine) TorCircuits(ctx context.Context) []model.TorCircuit {
	if !e.connectMu.TryLock() {
		return nil
	}
	client, hop := e.tor, e.torHop
	e.connectMu.Unlock()
	if client == nil || hop.Username == "" {
		return nil
	}
	return client.Circuits(ctx, hop.Username)
}

func (e *Engine) stopTor() {
	client := e.tor
	if client == nil {
		return
	}
	// A scan may be measuring this client.
	e.StopTorScan()
	e.tor = nil
	e.torHop = model.ConfigNode{}
	client.Stop()
}

// publishTorCircuit puts the circuit that Tor uses now into the status. Tor
// moves to a new one every few minutes.
func (e *Engine) publishTorCircuit() {
	circuits := e.TorCircuits(context.Background())
	if len(circuits) == 0 {
		return
	}
	e.mu.Lock()
	old := e.status.TorResult
	changed := e.status.Connected && e.status.ActiveChainID == torID && old != nil &&
		(len(old.Circuits) == 0 || !slices.Equal(old.Circuits[0].Relays, circuits[0].Relays))
	if changed {
		next := *old
		next.Circuits = circuits[:1]
		e.status.TorResult = &next
	}
	e.mu.Unlock()
	if changed {
		e.broadcast(model.EventEnvelope{Type: "status", Payload: e.Status()})
	}
}

func (e *Engine) watchTor(client *torclient.Client) {
	for wait, running := time.Second, true; running; wait = 5 * time.Second {
		select {
		case <-client.Done:
			running = false
		case <-time.After(wait):
			e.publishTorCircuit()
		}
	}
	if e.torDied(client) {
		e.startRecovery()
	}
}

// torDied blocks traffic if the connection ran over client. It reports whether
// that was a VPN, which has to come back by itself.
func (e *Engine) torDied(client *torclient.Client) bool {
	e.connectMu.Lock()
	defer e.connectMu.Unlock()
	if e.tor != client {
		return false
	}
	e.tor = nil
	e.torHop = model.ConfigNode{}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.status.Connected || e.status.ActiveChainID != torID {
		return false
	}
	vpn, reason := e.status.Mode == model.ModeTun, "Tor stopped unexpectedly. Reconnect to restore traffic."
	if vpn {
		reason = "Tor stopped unexpectedly, app proxy traffic blocked until it is back"
	}
	e.enterAppKillSwitchLocked(e.status.Mode, e.status.HttpPort, e.status.AllowLan, reason)
	e.tunnelDropped = vpn
	return vpn
}

func (e *Engine) StopTorScan() {
	e.torScanMu.Lock()
	defer e.torScanMu.Unlock()
	if e.torCancel != nil {
		e.torCancel()
	}
}

func (e *Engine) torProgress(phase string, attempt, limit int, baseline, best int64) {
	e.broadcast(model.EventEnvelope{Type: "tor_scan", Payload: map[string]any{
		"phase": phase, "attempt": attempt, "limit": limit, "direct": baseline, "best": best,
	}})
}

// Wait for this specific direct test, never a cached or previously running test.
func (e *Engine) torBaseline(ctx context.Context, timeout time.Duration) (int64, error) {
	done := make(chan int64, 1)
	hints := xraywrap.FetchHints{DirectBindIfIndex: e.tunMgr.PhysicalInterfaceIndex(), DirectSockMark: e.tunMgr.DirectSocketMark()}
	err := e.directSpeed.Start(ctx, model.DirectSpeedRequest{SpeedTimeoutMs: int(timeout.Milliseconds())}, hints, func(st model.DirectSpeedStatus) {
		e.broadcast(model.EventEnvelope{Type: "direct_speed", Payload: st})
		if !st.Running {
			done <- max(st.SpeedBytesPerSec, 0)
		}
	})
	if err != nil {
		return 0, err
	}
	speed := <-done
	return speed, ctx.Err()
}

// pickTorHop tries the hops in turn, each time on new circuits. Every hop gets
// a test before one that matches the direct speed can end the scan early. The
// winner keeps its credentials so the live tunnel can reuse its circuit.
func pickTorHop(ctx context.Context, hops []model.ConfigNode, baseline int64, limit int, measure func(model.ConfigNode) (int64, error), progress func(int, model.ConfigNode, int64)) (model.ConfigNode, int64, error) {
	var winner model.ConfigNode
	var best int64
	for i := 0; i < limit; i++ {
		if ctx.Err() != nil {
			break
		}
		hop := isolate(hops[i%len(hops)])
		progress(i+1, hop, best)
		speed, err := measure(hop)
		if ctx.Err() != nil {
			break
		}
		if err == nil && speed > best {
			best, winner = speed, hop
		}
		if i+1 >= len(hops) && baseline > 0 && best >= baseline {
			break
		}
	}
	if ctx.Err() != nil {
		return model.ConfigNode{}, 0, ctx.Err()
	}
	if best == 0 {
		return model.ConfigNode{}, 0, fmt.Errorf("Tor connected, but no route reached the exit server in %d attempts", limit)
	}
	return winner, best, nil
}
