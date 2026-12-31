// Package warpclient runs Aether, a userspace Cloudflare WARP client, as a
// child process and exposes its tunnel as a local SOCKS5 address.
package warpclient

import (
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
)

const (
	registerTimeout = 25 * time.Second
	raceTimeout     = 75 * time.Second
	// WireGuard needs a second WARP device, so it only joins when HTTP/3 and
	// HTTP/2 have not connected by then.
	wireguardDelay = 15 * time.Second
	// How long the transport that worked last time runs before the others join.
	headStart = 10 * time.Second

	defaultProbeURL = "https://1.1.1.1/cdn-cgi/trace"
)

// Ways to run WARP.
const (
	HTTP3     = "h3"
	HTTP2     = "h2"
	WireGuard = "wg"
)

type transport struct {
	id       string
	label    string
	args     []string
	identity string // what --register calls it
	file     string // the identity file it needs
}

const masqueFile = "aether-masque.toml"

var transports = []transport{
	{HTTP3, "HTTP/3", []string{"--masque", "--h3"}, "masque", masqueFile},
	{HTTP2, "HTTP/2", []string{"--masque", "--h2"}, "masque", masqueFile},
	{WireGuard, "WireGuard", []string{"--wg"}, "wg", "aether.toml"},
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
	// FindGateways returns HTTP/2 gateways that answer now, best first.
	FindGateways func(ctx context.Context) []string
	// WireGuardGateway returns an address to try for WireGuard.
	WireGuardGateway func() string

	wireguardDelay time.Duration
	headStart      time.Duration
	raceTimeout    time.Duration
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
	relay  *relay // only for WireGuard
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
		opts.FindGateways = func(ctx context.Context) []string { return findGateways(ctx, opts.Mark) }
	}
	if opts.Gateway != "" {
		if _, err := netip.ParseAddrPort(opts.Gateway); err != nil || opts.Variant == "" {
			return nil, fmt.Errorf("cannot use WARP gateway %q", opts.Gateway)
		}
		opts.WireGuardGateway = func() string { return opts.Gateway }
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
	delays := map[string]time.Duration{"h3": 0, "h2": 0, "wg": opts.wireguardDelay}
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

var errRegister = errors.New("Could not register with WARP")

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
	if err := r.register(ctx, t); err != nil {
		return nil, err
	}
	r.opts.OnStage("Trying WARP over " + t.label)
	if r.opts.Timeout != 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.opts.Timeout)
		defer cancel()
	}
	if t.id != HTTP2 {
		return r.connect(ctx, t)
	}
	// Gateways come and go within seconds on a filtered network, so look for
	// new ones instead of waiting on these.
	limit := http2Attempt
	if r.opts.Gateway != "" {
		limit = http2AttemptOne
	}
	for {
		attempt, cancel := context.WithTimeout(ctx, limit)
		client, err := r.connect(attempt, t)
		cancel()
		if err == nil || ctx.Err() != nil || attempt.Err() == nil {
			return client, err
		}
	}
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

func (r *registrar) connect(ctx context.Context, t transport) (client *Client, err error) {
	opts := r.opts
	port, err := r.port()
	if err != nil {
		return nil, err
	}
	var way *relay
	args := append(slices.Clone(t.args), "-4",
		"--bind", fmt.Sprintf("127.0.0.1:%d", port), "--config", configPath(opts.Dir))
	switch {
	case t.id == WireGuard:
		if way, err = newRelay(opts); err != nil {
			return nil, err
		}
		defer func() {
			if client == nil {
				way.close()
			}
		}()
		// The relay hides the handshake, so Aether has nothing to add.
		args = append(args, "--wg-peer", way.addr(), "--noize", "off", "--no-profile-retry")
	case opts.Gateway != "":
		// Aether scans other gateways as well with --h2-peer.
		args = append(args, "--peer", opts.Gateway, "--turbo", "--no-quick-reconnect")
	default:
		prepareGateways(ctx, t, opts)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		args = append(args, "--turbo", "--quick-reconnect")
	}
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
			if opts.Gateway == "" {
				rememberGateway(opts.Dir, t)
			}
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
			return nil, errors.New("No WARP gateway answered")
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
