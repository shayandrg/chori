package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/proxy"

	"github.com/choriconnect/chori-core/pkg/geodata"
	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/vpngate"
	"github.com/choriconnect/chori-core/pkg/xraywrap"
)

const (
	vpnGateID           = "managed-vpngate"
	vpnGateDialTimeout  = 6 * time.Second
	vpnGateStartTimeout = 3 * time.Minute

	vpnGateTesters        = 24 // relays tested at once
	vpnGateMeters         = 3  // speed tests at once
	vpnGateMeter          = 4 * time.Second
	vpnGateReport         = 300 * time.Millisecond
	vpnGateDefaultResults = 10  // default fastest relays kept in the list
	vpnGateMaxResultsCap  = 100 // upper bound on configurable list limit

	// The exit server is shared by every route and small. It gets few requests
	// at once, and none once this many relays in a row got no answer from it.
	exitChecks  = 2
	exitSilence = 4
)

// Most relays are in East Asia, and the exit server is another trip away.
var vpnGateReplyTimeout = 9 * time.Second

var errExitSilent = errors.New("VPN Gate works, but the exit server does not answer. Try again in a few minutes")

// vpnGateRoute holds the VPN Gate tunnel that the connection runs over.
type vpnGateRoute struct {
	helperRoute[*vpnGateClient]
	start func(ctx context.Context, opts vpngate.Options) (*vpngate.Client, error)
	list  func(ctx context.Context) ([]vpngate.Relay, error)
	stage func(string) // tells the app what the start is doing
	moved func()       // the tunnel now runs to another relay
}

type vpnGateClient struct {
	*vpngate.Client
	mark int32
	exit *exitProbe
}

func (c *vpnGateClient) Stop() {
	c.Client.Stop()
	_ = c.exit.Close()
}

func (e *Engine) newVPNGateRoute() *vpnGateRoute {
	r := &vpnGateRoute{stage: e.connectStage, moved: e.publishVPNGateRoute}
	r.start = func(ctx context.Context, opts vpngate.Options) (*vpngate.Client, error) {
		opts.OnLog = xraywrap.LogInfo
		return vpngate.Start(ctx, opts)
	}
	r.list = func(ctx context.Context) ([]vpngate.Relay, error) {
		dials := []vpngate.DialFunc{e.directDial(e.tunMgr.DirectSocketMark())}
		if st := e.Status(); st.Connected && st.SocksPort > 0 {
			dials = append(dials, proxyDial(st.SocksPort))
		}
		return vpngate.Relays(ctx, filepath.Join(filepath.Dir(geodata.DefaultDataDir()), "vpngate"), dials...)
	}
	return r
}

// directDial connects outside the VPN.
func (e *Engine) directDial(mark int32) vpngate.DialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		return xraywrap.DialDirect(ctx, network, addr, e.tunMgr.PhysicalInterfaceIndex(), mark, vpnGateDialTimeout)
	}
}

// proxyDial connects through the running connection.
func proxyDial(port int) vpngate.DialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		d, err := proxy.SOCKS5("tcp", fmt.Sprintf("127.0.0.1:%d", port), nil, proxy.Direct)
		if err != nil {
			return nil, err
		}
		return d.(proxy.ContextDialer).DialContext(ctx, "tcp", addr)
	}
}

func vpnGateMark(linuxTun bool) int32 {
	if linuxTun {
		return linuxBypassMark
	}
	return 0
}

func vpnGateNode(port int) model.ConfigNode {
	return model.ConfigNode{ID: vpnGateID, Protocol: "socks", Remark: "VPN Gate", Address: "127.0.0.1", Port: port}
}

func toEndpoints(relays []model.Relay) []vpngate.Endpoint {
	var out []vpngate.Endpoint
	for _, r := range relays {
		if net.ParseIP(r.IP).To4() != nil && slices.Contains(vpngate.Methods, vpngate.Method(r.Method)) {
			out = append(out, vpngate.Endpoint{Host: r.Host, IP: r.IP, Country: r.Country, Method: vpngate.Method(r.Method), Port: r.Port})
		}
	}
	return out
}

func toRelay(e vpngate.Endpoint) model.Relay {
	return model.Relay{Host: e.Host, IP: e.IP, Country: e.Country, Method: string(e.Method), Port: e.Port}
}

// allEndpoints orders the whole list so that the first few differ as much as
// possible: one protocol of each relay, then the next one.
func allEndpoints(relays []vpngate.Relay) []vpngate.Endpoint {
	var out []vpngate.Endpoint
	for turn := range vpngate.Methods {
		for i, r := range relays {
			if ways := r.Endpoints(); turn < len(ways) {
				out = append(out, ways[(turn+i)%len(ways)])
			}
		}
	}
	return out
}

// prepare brings a tunnel up and points req's hop at it. Pass the returned
// client to settle once the connection attempt is over.
func (r *vpnGateRoute) prepare(ctx context.Context, dial func(int32) vpngate.DialFunc, req *model.ConnectRequest, exit model.ConfigNode) (*vpnGateClient, error) {
	if req.Direct {
		return nil, errors.New("VPN Gate needs an exit server")
	}
	mark := vpnGateMark(runtime.GOOS == "linux" && req.Mode == model.ModeTun)
	wanted := toEndpoints(req.Relays)
	if c := r.client; c != nil && c.mark == mark && c.Connected() &&
		(len(wanted) == 0 || wanted[0] == c.Endpoint()) {
		c.exit.use(exit)
		if _, err := c.exit.delay(ctx, c.Endpoint().IP, c.Port); err == nil {
			req.Hop = vpnGateNode(c.Port)
			return c, nil
		}
	}

	probe, err := newExitProbe(exit)
	if err != nil {
		return nil, err
	}
	var used atomic.Bool
	check := func(ctx context.Context, e vpngate.Endpoint, port int) error {
		_, err := probe.delay(ctx, e.IP, port)
		if err != nil && used.Load() && probe.silent() {
			// No relay can pass this now, and the tunnel must not stay down.
			return nil
		}
		return err
	}
	defer func() {
		if !used.Load() {
			_ = probe.Close()
		}
	}()
	start := func(ctx context.Context, opts vpngate.Options) (*vpnGateClient, error) {
		ctx, stop := context.WithCancel(ctx)
		defer stop()
		defer probe.whenSilent(stop)()
		opts.Dial, opts.Check, opts.OnChange = dial(mark), check, r.moved
		c, err := r.start(ctx, opts)
		if err != nil {
			if probe.silent() {
				err = errExitSilent
			}
			return nil, err
		}
		used.Store(true)
		req.Hop = vpnGateNode(c.Port)
		return &vpnGateClient{Client: c, mark: mark, exit: probe}, nil
	}
	if len(wanted) > 0 {
		opts := vpngate.Options{Endpoints: wanted, PreferFirst: req.RelayPicked}
		if req.RelayPicked {
			name := strings.TrimSuffix(wanted[0].Host, ".opengw.net")
			r.stage("Connecting to " + name)
			opts.OnFallback = func() { r.stage(name + " did not connect, trying others") }
		} else {
			r.stage("Connecting to a VPN Gate server")
		}
		c, err := start(ctx, opts)
		if err == nil || ctx.Err() != nil || err == errExitSilent {
			return c, err
		}
	}
	r.stage("Loading the VPN Gate server list")
	relays, err := r.list(ctx)
	if err != nil {
		xraywrap.LogInfo(err.Error())
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	r.stage("Finding a VPN Gate server")
	search, stop := context.WithTimeout(ctx, vpnGateStartTimeout)
	defer stop()
	c, err := start(search, vpngate.Options{Endpoints: allEndpoints(relays)})
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		err = vpngate.ErrNoRelay
	}
	return c, err
}

func (r *vpnGateRoute) settle(next *vpnGateClient, st model.EngineStatus, err error) {
	r.keep(next, st.Connected && st.ActiveChainID == vpnGateID, err)
}

// publishVPNGateRoute puts the relay in use into the status.
func (e *Engine) publishVPNGateRoute() {
	e.mu.Lock()
	var relay *model.Relay
	if c := e.vpnGate.inUse(); c != nil && e.status.Connected && e.status.ActiveChainID == vpnGateID {
		r := toRelay(c.Endpoint())
		relay = &r
	}
	old := e.status.VPNGateRelay
	changed := (old == nil) != (relay == nil) || old != nil && *old != *relay
	e.status.VPNGateRelay = relay
	e.mu.Unlock()
	if changed {
		e.broadcast(model.EventEnvelope{Type: "status", Payload: e.Status()})
	}
}

var exitProbeURL = "https://www.gstatic.com/generate_204" // replaced in tests

// exitProbe loads a page through a local SOCKS port and then the exit server,
// and notices when the exit server itself has stopped answering.
type exitProbe struct {
	*xraywrap.Prober
	slots chan struct{}

	mu       sync.Mutex
	exit     model.ConfigNode
	failed   map[string]bool // relays without an answer since the last success
	onSilent func()
}

func newExitProbe(exit model.ConfigNode) (*exitProbe, error) {
	p, err := xraywrap.NewProber(exitProbeURL)
	if err != nil {
		return nil, err
	}
	return &exitProbe{Prober: p, exit: exit, slots: make(chan struct{}, exitChecks), failed: map[string]bool{}}, nil
}

// use switches to another exit server.
func (p *exitProbe) use(exit model.ConfigNode) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.exit = exit
}

func (p *exitProbe) silent() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.failed) >= exitSilence
}

// whenSilent calls f once the exit server is silent, until the returned
// function is called.
func (p *exitProbe) whenSilent(f func()) func() {
	set := func(f func()) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.onSilent = f
	}
	set(f)
	return func() { set(nil) }
}

// delay measures the answer through the relay behind port.
func (p *exitProbe) delay(ctx context.Context, relay string, port int) (int, error) {
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	ms, err := p.request(ctx, port)
	p.mu.Lock()
	defer p.mu.Unlock()
	if err == nil {
		clear(p.failed)
	} else if !errors.Is(ctx.Err(), context.Canceled) {
		p.failed[relay] = true
		if len(p.failed) >= exitSilence && p.onSilent != nil {
			p.onSilent()
		}
	}
	return ms, err
}

func (p *exitProbe) request(ctx context.Context, port int) (int, error) {
	p.mu.Lock()
	exit := p.exit
	p.mu.Unlock()
	main, err := xraywrap.BuildOutboundDetour(exit, "proxy", "hop", "", 0, "")
	if err != nil {
		return 0, err
	}
	first, err := xraywrap.BuildOutboundDetour(vpnGateNode(port), "hop", "", "", 0, "")
	if err != nil {
		return 0, err
	}
	return p.MeasureChainDelay(ctx, first, main, vpnGateReplyTimeout)
}

// TestVPNGate tries every protocol of every relay on the list. It measures the
// relays themselves and asks each one for a single page from the exit server,
// which could not carry a speed test of all of them. Results are broadcast
// while it runs. With req.Relay it tests only that one.
func (e *Engine) TestVPNGate(ctx context.Context, req model.RouteTestRequest) (*model.VPNGateTest, error) {
	exit, err := parseExit(req.MainConfigURI)
	if err != nil {
		return nil, err
	}
	var live *vpnGateClient
	ctx, linuxTun, end, err := e.beginRouteTest(ctx, "VPN Gate", func() { live = e.vpnGate.client })
	if err != nil {
		return nil, err
	}
	defer end()

	maxResults := req.MaxResults
	if maxResults <= 0 {
		maxResults = vpnGateDefaultResults
	} else if maxResults > vpnGateMaxResultsCap {
		maxResults = vpnGateMaxResultsCap
	}

	var (
		mu    sync.Mutex
		test  model.VPNGateTest
		dirty = make(chan struct{}, 1)
	)
	update := func(change func(*model.VPNGateTest)) {
		mu.Lock()
		change(&test)
		mu.Unlock()
		select {
		case dirty <- struct{}{}:
		default:
		}
	}
	snapshot := func() model.VPNGateTest {
		mu.Lock()
		defer mu.Unlock()
		out := test
		out.Results = slices.Clone(test.Results)
		return out
	}
	reporting, stopReporting := context.WithCancel(ctx)
	defer stopReporting()
	go func() {
		for {
			select {
			case <-reporting.Done():
				return
			case <-dirty:
			}
			e.broadcast(model.EventEnvelope{Type: "vpngate_test", Payload: snapshot()})
			time.Sleep(vpnGateReport)
		}
	}()

	var servers [][]vpngate.Endpoint // the ways into each relay
	if req.Relay != nil {
		servers = append(servers, toEndpoints([]model.Relay{*req.Relay}))
	} else {
		update(func(t *model.VPNGateTest) { t.Stage = "Loading the server list" })
		relays, err := e.vpnGate.list(ctx)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			xraywrap.LogInfo(err.Error())
		}
		if len(relays) == 0 {
			return nil, errors.New("VPN Gate's server list did not load")
		}
		for _, r := range relays {
			servers = append(servers, r.Endpoints())
		}
	}
	probe, err := newExitProbe(exit)
	if err != nil {
		return nil, err
	}
	defer probe.Close()
	meter, err := xraywrap.NewProberWithURLs("", req.SpeedTestURL)
	if err != nil {
		return nil, err
	}
	defer meter.Close()
	testing, stopTesting := context.WithCancel(ctx)
	defer stopTesting()
	probe.whenSilent(stopTesting)
	update(func(t *model.VPNGateTest) {
		t.Stage = ""
		for _, ways := range servers {
			t.Total += len(ways)
		}
	})

	dial := e.directDial(vpnGateMark(linuxTun))
	meters := make(chan struct{}, vpnGateMeters)
	// delay is what an earlier protocol of the same relay took to the exit
	// server, or zero.
	try := func(ctx context.Context, p vpngate.Endpoint, delay int) (result model.VPNGateResult, err error) {
		port := 0
		if live != nil && live.Connected() && live.Endpoint() == p {
			port = live.Port
		} else {
			c, err := e.vpnGate.start(ctx, vpngate.Options{Endpoints: []vpngate.Endpoint{p}, Dial: dial})
			if err != nil {
				return result, err
			}
			defer c.Stop()
			port = c.Port
		}
		result.Relay = toRelay(p)
		if result.DelayMs = delay; delay == 0 {
			if result.DelayMs, err = probe.delay(ctx, p.IP, port); err != nil {
				return result, fmt.Errorf("no answer from the exit server: %w", err)
			}
		}
		select {
		case meters <- struct{}{}:
			defer func() { <-meters }()
		case <-ctx.Done():
			return result, ctx.Err()
		}
		relay, err := xraywrap.BuildOutboundDetour(vpnGateNode(port), "relay", "", "", 0, "")
		if err != nil {
			return result, err
		}
		result.Speed, err = meter.MeasureOutboundSpeed(ctx, relay, vpnGateMeter)
		result.TestedAt = time.Now().UnixMilli()
		return result, err
	}

	var wg sync.WaitGroup
	testers := make(chan struct{}, vpnGateTesters)
	for _, ways := range servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			testers <- struct{}{}
			defer func() { <-testers }()
			closed := map[int]bool{} // TCP ports that did not open
			delay := 0
			// One relay is asked for one session at a time.
			for _, p := range ways {
				if testing.Err() != nil {
					return
				}
				var result model.VPNGateResult
				err := vpngate.ErrUnreachable
				if !p.Method.TCP() || !closed[p.Port] {
					result, err = try(testing, p, delay)
					delay = max(delay, result.DelayMs)
				}
				if testing.Err() != nil && err != nil {
					return
				}
				if errors.Is(err, vpngate.ErrUnreachable) && p.Method.TCP() {
					closed[p.Port] = true
				} else if err != nil {
					xraywrap.LogInfo(fmt.Sprintf("VPN Gate test: %s: %v", p, err))
				}
				update(func(t *model.VPNGateTest) {
					t.Checked++
					if err == nil && result.Speed > 0 {
						t.Results = append(t.Results, result)
						slices.SortStableFunc(t.Results, func(a, b model.VPNGateResult) int { return cmp.Compare(b.Speed, a.Speed) })
						if len(t.Results) > maxResults {
							t.Results = t.Results[:maxResults]
						}
					}
				})
			}
		}()
	}
	wg.Wait()
	out := snapshot()
	if ctx.Err() == nil && probe.silent() {
		out.Error = "The scan stopped, because the exit server does not answer. Try again in a few minutes"
	}
	// What a cancelled test has found is still good.
	if ctx.Err() != nil && len(out.Results) == 0 {
		return nil, ctx.Err()
	}
	return &out, nil
}
