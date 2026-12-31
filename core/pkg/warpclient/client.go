// Package warpclient runs Aether, a userspace Cloudflare WARP client, as a
// child process and exposes its tunnel as a local SOCKS5 address.
package warpclient

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/choriconnect/chori-core/pkg/applog"
)

const (
	registerTimeout = 25 * time.Second
	raceTimeout     = 75 * time.Second
	// WireGuard needs a second WARP device, so it only joins when HTTP/3 and
	// HTTP/2 have not connected by then.
	wireguardDelay = 15 * time.Second
	// Most networks have no IPv6 or work without it, so it joins a little later.
	ipv6Delay = 8 * time.Second
	// How long the transport that worked last time runs before the others join.
	headStart = 10 * time.Second

	defaultProbeURL = "https://1.1.1.1/cdn-cgi/trace"
)

// Ways to run WARP.
const (
	HTTP3         = "h3"
	HTTP2         = "h2"
	WireGuard     = "wg"
	HTTP3IPv6     = "h3-6"
	HTTP2IPv6     = "h2-6"
	WireGuardIPv6 = "wg-6"
)

type transport struct {
	id       string
	carrier  string // HTTP3, HTTP2 or WireGuard
	ipv6     bool
	label    string
	args     []string
	identity string // what --register calls it
	file     string // the identity file it needs
}

const masqueFile = "aether-masque.toml"

var transports = []transport{
	{HTTP3, HTTP3, false, "HTTP/3", []string{"--masque", "--h3", "-4"}, "masque", masqueFile},
	{HTTP2, HTTP2, false, "HTTP/2", []string{"--masque", "--h2", "-4"}, "masque", masqueFile},
	{WireGuard, WireGuard, false, "WireGuard", []string{"--wg", "-4"}, "wg", "aether.toml"},
	{HTTP3IPv6, HTTP3, true, "HTTP/3 IPv6", []string{"--masque", "--h3", "-6"}, "masque", masqueFile},
	{HTTP2IPv6, HTTP2, true, "HTTP/2 IPv6", []string{"--masque", "--h2", "-6"}, "masque", masqueFile},
	// Aether itself only talks to the relay, which is on IPv4.
	{WireGuardIPv6, WireGuard, true, "WireGuard IPv6", []string{"--wg", "-4"}, "wg", "aether.toml"},
}

type Options struct {
	Exe string
	Dir string // holds the WARP identity, private to the user
	// Mark is the SO_MARK that keeps Aether's own traffic out of a Linux TUN.
	Mark    int
	OnStage func(string)
	OnLog   func(string)
	// ProbeURL is requested through a tunnel before it is trusted.
	ProbeURL string
	// Variant runs only this way of reaching WARP. Empty races them all.
	Variant string
	// Timeout limits connecting, on top of any registration.
	Timeout time.Duration
	// Gateway is the only address to connect to, as ip:port. It needs Variant.
	Gateway string
	// FindGateways returns gateways for variant that answer now, best first.
	// serverName is the name to ask them for.
	FindGateways func(ctx context.Context, variant, serverName string) []string
	// WireGuardGateway returns an address to try for WireGuard.
	WireGuardGateway func(ipv6 bool) string
	// HasIPv6 says whether this device can reach IPv6 addresses.
	HasIPv6 func() bool

	wireguardDelay time.Duration
	ipv6Delay      time.Duration
	headStart      time.Duration
	raceTimeout    time.Duration
	watchEvery     time.Duration
	watchPatience  time.Duration
}

// Client is a running WARP tunnel. Aether reconnects by itself when the path
// drops, and Client restarts it on the same port if the process dies.
type Client struct {
	Port      int
	Variant   string
	Transport string
	Mark      int

	opts   Options
	args   []string
	stop   chan struct{}
	once   sync.Once
	done   chan struct{}
	childM sync.Mutex
	child  *process
	revive sync.Mutex // one check that may restart Aether at a time
	relay  *relay     // only for WireGuard
}

// Executable returns the bundled Aether binary.
func Executable() (string, error) {
	var path string
	if runtime.GOOS == "android" {
		// Android only runs programs from the app's native library folder.
		path = filepath.Join(os.Getenv("CHORI_NATIVE_DIR"), "libaether.so")
	} else {
		self, err := os.Executable()
		if err != nil {
			return "", err
		}
		name := "aether"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		path = filepath.Join(filepath.Dir(self), "aether", name)
	}
	if _, err := os.Stat(path); err != nil {
		return "", errors.New("WARP files are missing. Reinstall chori to use WARP")
	}
	return path, nil
}

// Start registers with WARP if needed, then runs the transports side by side
// and keeps the first one that carries a real request.
func Start(ctx context.Context, opts Options) (*Client, error) {
	if opts.OnStage == nil {
		opts.OnStage = func(string) {}
	}
	if opts.OnLog == nil {
		opts.OnLog = func(string) {}
	}
	if opts.FindGateways == nil {
		opts.FindGateways = func(ctx context.Context, variant, serverName string) []string {
			return findGateways(ctx, variant, serverName, opts.Mark)
		}
	}
	if opts.HasIPv6 == nil {
		opts.HasIPv6 = func() bool { return hasIPv6(opts.Mark) }
	}
	if opts.Gateway != "" {
		if _, err := netip.ParseAddrPort(opts.Gateway); err != nil || opts.Variant == "" {
			return nil, fmt.Errorf("cannot use WARP gateway %q", opts.Gateway)
		}
		opts.WireGuardGateway = func(bool) string { return opts.Gateway }
	}
	if opts.WireGuardGateway == nil {
		opts.WireGuardGateway = randomWireGuardGateway
	}
	if opts.ProbeURL == "" {
		opts.ProbeURL = defaultProbeURL
	}
	if opts.wireguardDelay == 0 {
		opts.wireguardDelay = wireguardDelay
	}
	if opts.ipv6Delay == 0 {
		opts.ipv6Delay = ipv6Delay
	}
	if opts.headStart == 0 {
		opts.headStart = headStart
	}
	if opts.raceTimeout == 0 {
		opts.raceTimeout = raceTimeout
	}
	if opts.Timeout != 0 {
		opts.raceTimeout = opts.Timeout
	}
	entrants := transports
	if opts.Variant != "" {
		i := slices.IndexFunc(transports, func(t transport) bool { return t.id == opts.Variant })
		if i < 0 {
			return nil, fmt.Errorf("unknown WARP variant %q", opts.Variant)
		}
		entrants = transports[i : i+1]
	}
	if err := os.MkdirAll(opts.Dir, 0o700); err != nil {
		return nil, fmt.Errorf("create WARP folder: %w", err)
	}

	limit := opts.raceTimeout
	if slices.ContainsFunc(entrants, func(t transport) bool { return !registered(opts.Dir, t) }) {
		limit += registerTimeout
	}
	raceCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	type result struct {
		client *Client
		err    error
	}
	results := make(chan result)
	delays := map[string]time.Duration{}
	if opts.Variant == "" {
		delays = startDelays(lastTransport(opts.Dir), opts)
	}
	reg := &registrar{opts: opts, done: map[string]*registration{}, ports: map[int]bool{}}
	for _, t := range entrants {
		go func() {
			client, err := reg.attempt(raceCtx, t, delays[t.id])
			results <- result{client, err}
		}()
	}

	var winner *Client
	var registerErr, lastErr error
	for range entrants {
		r := <-results
		switch {
		case r.client != nil && winner == nil && ctx.Err() == nil:
			winner = r.client
			cancel()
		case r.client != nil:
			r.client.Stop()
		case errors.Is(r.err, errRegister) && registerErr == nil && raceCtx.Err() == nil:
			registerErr = r.err
		default:
			lastErr = r.err
		}
	}
	if winner != nil {
		_ = os.WriteFile(lastTransportFile(opts.Dir), []byte(winner.Variant), 0o600)
		return winner, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if registerErr != nil {
		return nil, registerErr
	}
	if opts.Variant != "" && lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("WARP is not reachable on this network. HTTP/3, HTTP/2 and WireGuard all failed")
}

func startDelays(last string, opts Options) map[string]time.Duration {
	delays := map[string]time.Duration{}
	for _, t := range transports {
		delays[t.id] = 0
		if t.carrier == WireGuard {
			delays[t.id] += opts.wireguardDelay
		}
		if t.ipv6 {
			delays[t.id] += opts.ipv6Delay
		}
	}
	if _, known := delays[last]; known {
		for id := range delays {
			delays[id] = max(delays[id], opts.headStart)
		}
		delays[last] = 0
	}
	return delays
}

func lastTransportFile(dir string) string { return filepath.Join(dir, "last-transport") }

func lastTransport(dir string) string {
	raw, _ := os.ReadFile(lastTransportFile(dir))
	return strings.TrimSpace(string(raw))
}

var (
	errRegister  = errors.New("Could not register with WARP")
	errNoGateway = errors.New("No WARP gateway answered")
	errNoIPv6    = errors.New("This network has no IPv6")
)

type registration struct {
	ready chan struct{}
	err   error
}

// registrar makes each WARP identity once, however many transports share it.
type registrar struct {
	opts  Options
	mu    sync.Mutex
	done  map[string]*registration
	ports map[int]bool // given to a transport
}

// port returns a free port that no other transport got. Aether opens its port
// a little later, and until then the system may hand out the same one.
func (r *registrar) port() (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for {
		port, err := freePort()
		if err != nil {
			return 0, err
		}
		if !r.ports[port] {
			r.ports[port] = true
			return port, nil
		}
	}
}

func (r *registrar) attempt(ctx context.Context, t transport, delay time.Duration) (*Client, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(delay):
	}
	if t.ipv6 && !r.opts.HasIPv6() {
		return nil, errNoIPv6
	}
	if err := r.register(ctx, t); err != nil {
		return nil, err
	}
	r.opts.OnStage("Trying WARP over " + t.label)
	if r.opts.Timeout != 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.opts.Timeout)
		defer cancel()
	}
	if t.carrier == WireGuard {
		return r.connect(ctx, t, disguise{}, r.opts.Gateway)
	}
	looks := disguisesFor(r.opts.Dir, t)
	if t.ipv6 && r.opts.Gateway == "" {
		return r.attemptIPv6(ctx, t, looks)
	}
	// Gateways come and go within seconds on a filtered network, so look for
	// new ones instead of waiting on these.
	for try := 0; ; try++ {
		look := looks[try%len(looks)]
		gateway := cmp.Or(r.opts.Gateway, look.gateway)
		limit := http3Attempt
		if gateway != "" {
			limit = gatewayAttempt
		} else if t.carrier == HTTP2 {
			limit = http2Attempt
		}
		if gateway == "" {
			prepareGateways(ctx, t, r.opts, look)
		}
		attempt, cancel := context.WithTimeout(ctx, limit)
		client, err := r.connect(attempt, t, look, gateway)
		cancel()
		if err == nil {
			rememberDisguise(r.opts.Dir, t, look)
			if gateway == "" {
				rememberGateway(r.opts.Dir, t)
			}
			return client, nil
		}
		if ctx.Err() != nil || attempt.Err() == nil && look.gateway == "" {
			return nil, err
		}
	}
}

// attemptIPv6 goes through the gateways one by one. Aether's own scan mostly
// tries addresses at random there, and only on port 443.
func (r *registrar) attemptIPv6(ctx context.Context, t transport, looks []disguise) (*Client, error) {
	last := errNoGateway
	for try := 0; ctx.Err() == nil; try++ {
		look := looks[try%len(looks)]
		gateways := withRemembered(r.opts.FindGateways(ctx, t.id, look.serverName), r.opts.Dir, t)
		for _, gateway := range gateways[:min(len(gateways), 2)] {
			attempt, cancel := context.WithTimeout(ctx, gatewayAttempt)
			client, err := r.connect(attempt, t, look, gateway)
			cancel()
			if err == nil {
				rememberDisguise(r.opts.Dir, t, look)
				_ = os.WriteFile(rememberedFile(r.opts.Dir, t), fmt.Appendf(nil, "peer = %q\n", gateway), 0o600)
				return client, nil
			}
			if ctx.Err() == nil && attempt.Err() == nil {
				return nil, err
			}
			if !errors.Is(err, context.Canceled) {
				last = err
			}
		}
		if len(gateways) == 0 {
			select {
			case <-ctx.Done():
			case <-time.After(300 * time.Millisecond):
			}
		}
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, ctx.Err()
	}
	return nil, last
}

func (r *registrar) register(ctx context.Context, t transport) error {
	r.mu.Lock()
	reg, started := r.done[t.identity]
	if !started {
		reg = &registration{ready: make(chan struct{})}
		r.done[t.identity] = reg
	}
	r.mu.Unlock()
	if started {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-reg.ready:
			return reg.err
		}
	}
	defer close(reg.ready)
	if registered(r.opts.Dir, t) {
		f, err := os.Open(filepath.Join(r.opts.Dir, t.file))
		if err != nil {
			reg.err = fmt.Errorf("%w: its files belong to an administrator. Run chori as administrator once", errRegister)
			return reg.err
		}
		f.Close()
		return nil
	}
	r.opts.OnStage("Registering with WARP")
	// Some filters reset the plain handshake to the WARP API, so the second
	// try splits it.
	for _, extra := range [][]string{nil, {"--fragment"}} {
		reg.err = r.runRegister(ctx, t, extra)
		if reg.err == nil || ctx.Err() != nil {
			break
		}
	}
	return reg.err
}

func (r *registrar) runRegister(ctx context.Context, t transport, extra []string) error {
	ctx, cancel := context.WithTimeout(ctx, registerTimeout/2)
	defer cancel()
	defer keepReadable(r.opts.Dir)
	args := append([]string{"--register", t.identity, "--config", configPath(r.opts.Dir)}, extra...)
	p, err := spawn(r.opts, args)
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		p.kill()
		return fmt.Errorf("%w: the WARP server did not answer", errRegister)
	case <-p.exited:
	}
	if _, err := os.Stat(filepath.Join(r.opts.Dir, t.file)); err != nil {
		return fmt.Errorf("%w: %s", errRegister, p.lastLine())
	}
	return nil
}

func configPath(dir string) string { return filepath.Join(dir, "aether.toml") }

// connect runs Aether over t, over gateway alone if there is one.
func (r *registrar) connect(ctx context.Context, t transport, look disguise, gateway string) (client *Client, err error) {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, errNoGateway
	} else if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	opts := r.opts
	port, err := r.port()
	if err != nil {
		return nil, err
	}
	var way *relay
	args := append(slices.Clone(t.args),
		"--bind", fmt.Sprintf("127.0.0.1:%d", port), "--config", configPath(opts.Dir))
	switch {
	case t.carrier == WireGuard:
		if way, err = newRelay(opts.Mark, func() string { return opts.WireGuardGateway(t.ipv6) }); err != nil {
			return nil, err
		}
		defer func() {
			if client == nil {
				way.close()
			}
		}()
		// The relay hides the handshake, so Aether has nothing to add.
		args = append(args, "--wg-peer", way.addr(), "--noize", "off", "--no-profile-retry")
	case gateway != "":
		// Aether scans other gateways as well with --h2-peer.
		args = append(args, "--peer", gateway, "--turbo", "--no-quick-reconnect")
	default:
		args = append(args, "--turbo", "--quick-reconnect")
	}
	args = append(args, look.args(t)...)
	defer keepReadable(opts.Dir)
	if opts.Mark != 0 {
		args = append(args, "--mark", fmt.Sprint(opts.Mark))
	}
	p, err := spawn(opts, args)
	if err != nil {
		return nil, err
	}
	c := &Client{
		Port:      port,
		Variant:   t.id,
		Transport: t.label,
		Mark:      opts.Mark,
		opts:      opts,
		args:      args,
		stop:      make(chan struct{}),
		done:      make(chan struct{}),
		child:     p,
		relay:     way,
	}
	for {
		if c.Check(ctx, 5*time.Second) == nil {
			opts.OnLog("WARP connected over " + t.label)
			go c.supervise(p)
			return c, nil
		}
		select {
		case <-ctx.Done():
			p.kill()
			if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, ctx.Err()
			}
			if edge := c.Endpoint(); edge != "" {
				return nil, fmt.Errorf("Found %s, but no data came through", edge)
			}
			return nil, errNoGateway
		case <-p.exited:
			return nil, fmt.Errorf("WARP over %s stopped: %s", t.label, p.lastLine())
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// Check sends one request through the tunnel.
func (c *Client) Check(ctx context.Context, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tr := &http.Transport{
		Proxy:             http.ProxyURL(&url.URL{Scheme: "socks5", Host: fmt.Sprintf("127.0.0.1:%d", c.Port)}),
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.opts.ProbeURL, nil)
	if err != nil {
		return err
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10)); err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("WARP check returned %s", resp.Status)
	}
	return nil
}

const (
	reviveTries   = 3
	reviveTimeout = 3 * time.Second
	reviveStart   = 10 * time.Second

	watchEvery    = 20 * time.Second
	watchPatience = 12 * time.Second // a busy tunnel can miss a check or two
	watchPause    = 2 * time.Minute  // between restarts that did not help
)

// Watch checks the tunnel until Stop and restarts Aether when it carries
// nothing any more. Aether can sit on a dead connection without a word.
func (c *Client) Watch() {
	every, patience := c.opts.watchEvery, c.opts.watchPatience
	if every == 0 {
		every, patience = watchEvery, watchPatience
	}
	for pause := every; ; {
		select {
		case <-c.stop:
			return
		case <-time.After(pause):
		}
		if c.reviveAfter(patience) {
			pause = every
		} else {
			pause = min(pause*2, watchPause)
		}
	}
}

// Revive is Watch's check right now, for when the VPN just took over.
func (c *Client) Revive() { c.reviveAfter(reviveTimeout) }

// reviveAfter restarts Aether if no check succeeds within wait, and reports
// whether the tunnel works in the end.
func (c *Client) reviveAfter(wait time.Duration) bool {
	c.revive.Lock()
	defer c.revive.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-c.stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	began := time.Now()
	var last error
	carries := func(limit time.Duration) bool {
		for deadline := time.Now().Add(limit); ctx.Err() == nil; {
			err := c.Check(ctx, reviveTimeout)
			if err == nil {
				if last != nil {
					applog.Logf("WARP check: works again after %v", time.Since(began).Round(time.Millisecond))
				}
				return true
			}
			if last == nil && ctx.Err() == nil {
				applog.Logf("WARP check: no answer through WARP: %v", err)
			}
			last = err
			if time.Now().After(deadline) {
				return false
			}
			select {
			case <-ctx.Done():
			case <-time.After(300 * time.Millisecond):
			}
		}
		return true // stopped, so there is nothing to revive
	}
	for range reviveTries {
		if carries(wait) {
			return true
		}
		c.opts.OnLog("WARP carries nothing over " + c.Transport + " and will reconnect")
		c.childM.Lock()
		child := c.child
		c.childM.Unlock()
		_ = child.cmd.Process.Kill()
		wait = reviveStart
	}
	return carries(wait)
}

func (c *Client) supervise(p *process) {
	defer close(c.done)
	if c.relay != nil {
		defer c.relay.close()
	}
	backoff := time.Second
	for {
		started := time.Now()
		select {
		case <-c.stop:
			p.kill()
			return
		case <-p.exited:
		}
		c.opts.OnLog("WARP stopped and will restart: " + p.lastLine())
		if time.Since(started) > time.Minute {
			backoff = time.Second
		}
		for {
			select {
			case <-c.stop:
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 30*time.Second)
			next, err := spawn(c.opts, c.args)
			if err == nil {
				p = next
				c.childM.Lock()
				c.child = p
				c.childM.Unlock()
				break
			}
			c.opts.OnLog("WARP could not restart: " + err.Error())
		}
	}
}

// Endpoint is the Cloudflare address the tunnel runs to. It can change when
// Aether or the relay moves to another gateway.
func (c *Client) Endpoint() string {
	if c.relay != nil {
		return c.relay.endpoint()
	}
	c.childM.Lock()
	defer c.childM.Unlock()
	return c.child.log.gateway()
}

// Stop ends the tunnel and waits until its process is gone.
func (c *Client) Stop() {
	c.once.Do(func() { close(c.stop) })
	<-c.done
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}
