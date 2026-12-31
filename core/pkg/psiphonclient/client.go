// Package psiphonclient runs Psiphon's own console client as a child process
// and exposes its tunnel as a local SOCKS5 address.
package psiphonclient

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/choriconnect/chori-core/pkg/childproc"
)

const startTimeout = 90 * time.Second

type Options struct {
	Exe string
	Dir string // private to the user
	// RelayOnly sends everything through the relay and gives up the protocols
	// that need UDP. A Linux VPN would route traffic that Psiphon sends itself
	// back into the tunnel.
	RelayOnly bool
	// Dial connects outside the VPN.
	Dial  DialFunc
	OnLog func(string)
	// OnIP is called when Client.IP changes. Without it the IP is not looked up.
	OnIP func()
	// IPURLs replaces the pages that report the IP, for tests.
	IPURLs []string

	timeout time.Duration
	trace   func(client string, notice []byte) // for tests
}

// Client is a running Psiphon tunnel. Psiphon finds another server by itself
// when one stops working, and Client restarts it on the same port if it dies.
type Client struct {
	Port      int
	RelayOnly bool

	name     string
	opts     Options
	args     []string
	relay    *relay
	tunnels  atomic.Int32
	protocol atomic.Value
	ip       atomic.Value
	moved    chan struct{} // the tunnel now runs to another server
	ready    chan struct{}
	readied  sync.Once
	stop     chan struct{}
	stopped  sync.Once
	done     chan struct{}
}

// Executable returns the bundled Psiphon client.
func Executable() (string, error) {
	var path string
	if runtime.GOOS == "android" {
		// Android only runs programs from the app's native library folder.
		path = filepath.Join(os.Getenv("CHORI_NATIVE_DIR"), "libpsiphon.so")
	} else {
		self, err := os.Executable()
		if err != nil {
			return "", err
		}
		name := "psiphon-tunnel-core"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		path = filepath.Join(filepath.Dir(self), "psiphon", name)
	}
	if _, err := os.Stat(path); err != nil {
		return "", errors.New("Psiphon files are missing. Reinstall chori to use Psiphon")
	}
	return path, nil
}

// Start runs two Psiphon clients side by side and keeps the first that has a
// tunnel. One only tries the few servers behind a CDN, through CDN addresses
// that work on this network. The other tries every server and protocol. In one
// client the CDN servers would wait behind hundreds of blocked ones.
func Start(ctx context.Context, opts Options) (*Client, error) {
	if opts.OnLog == nil {
		opts.OnLog = func(string) {}
	}
	if opts.timeout == 0 {
		opts.timeout = startTimeout
	}
	if err := os.MkdirAll(opts.Dir, 0o700); err != nil {
		return nil, fmt.Errorf("create Psiphon folder: %w", err)
	}
	servers, entries, err := writeServers(opts.Dir)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, opts.timeout)
	defer cancel()

	ports, err := freePorts(2)
	if err != nil {
		return nil, err
	}
	relay, err := startRelay(opts, fastlyHost(entries))
	if err != nil {
		return nil, fmt.Errorf("start Psiphon relay: %w", err)
	}

	cdn, err := newClient("cdn", ports[0], opts, servers, relay)
	if err != nil {
		relay.close()
		return nil, err
	}
	clients := []*Client{cdn}
	if all, err := newClient("all", ports[1], opts, servers, relay); err == nil {
		clients = append(clients, all)
	} else {
		opts.OnLog(err.Error())
	}

	results := make(chan *Client, len(clients))
	for _, c := range clients {
		go func() {
			select {
			case <-c.ready:
				results <- c
			case <-c.done:
				results <- nil
			case <-ctx.Done():
				results <- nil
			}
		}()
	}
	var winner *Client
	for range clients {
		if winner = <-results; winner != nil {
			break
		}
	}
	for _, c := range clients {
		if c != winner {
			c.halt() // the winner may share its relay
		}
	}
	if winner == nil || winner.relay == nil {
		relay.close()
	}
	switch {
	case winner != nil && ctx.Err() == nil:
		opts.OnLog(fmt.Sprintf("Psiphon connected over %s (%s)", winner.Protocol(), winner.name))
		if opts.OnIP != nil {
			go winner.watchIP()
		}
		return winner, nil
	case winner != nil:
		winner.Stop()
	case ctx.Err() == nil:
		return nil, errors.New("Psiphon stopped while starting. See the log for details")
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, errors.New("Psiphon could not find a working server on this network")
	}
	return nil, ctx.Err()
}

func newClient(name string, port int, opts Options, servers string, relay *relay) (*Client, error) {
	dir := filepath.Join(opts.Dir, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	conf := config(dir, port)
	if name == "cdn" {
		conf["LimitTunnelProtocols"] = []string{"FRONTED-MEEK-OSSH", "FRONTED-MEEK-HTTP-OSSH"}
		// Tactics from Psiphon's servers would override that choice.
		conf["DisableTactics"] = true
		// Otherwise half the attempts name a blocked Fastly host in the handshake.
		conf["TransformHostNameProbability"] = 1.0
	} else if !opts.RelayOnly {
		// The relay carries TCP only.
		relay = nil
	}
	if relay != nil {
		conf["UpstreamProxyURL"] = relay.URL()
	}
	raw, err := json.MarshalIndent(conf, "", "  ")
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return nil, err
	}
	c := &Client{
		Port:      port,
		RelayOnly: opts.RelayOnly,
		name:      name,
		opts:      opts,
		args:      []string{"-config", path, "-serverList", servers},
		relay:     relay,
		ready:     make(chan struct{}),
		moved:     make(chan struct{}, 1),
		stop:      make(chan struct{}),
		done:      make(chan struct{}),
	}
	p, err := c.spawn()
	if err != nil {
		return nil, err
	}
	go c.supervise(p)
	return c, nil
}

// config uses the IDs from Psiphon's public builds. They only label the client
// in Psiphon's statistics.
func config(dir string, port int) map[string]any {
	platform := map[string]string{"windows": "Windows", "android": "Android"}[runtime.GOOS]
	if platform == "" {
		platform = "Linux"
	}
	return map[string]any{
		"PropagationChannelId":               "FFFFFFFFFFFFFFFF",
		"SponsorId":                          "FFFFFFFFFFFFFFFF",
		"ClientPlatform":                     platform,
		"ClientVersion":                      "1",
		"DataRootDirectory":                  dir,
		"RemoteServerListURLs":               []any{map[string]any{"URL": base64.StdEncoding.EncodeToString([]byte(serverListURL))}},
		"RemoteServerListSignaturePublicKey": serverListKey,
		"ServerEntrySignaturePublicKey":      serverEntryKey,
		"LocalSocksProxyPort":                port,
		"DisableLocalHTTPProxy":              true,
		// Never give up. Client decides when to stop.
		"EstablishTunnelTimeoutSeconds": 0,
		// ConnectedServer, which names the protocol, is a diagnostic notice.
		"EmitDiagnosticNotices": true,
	}
}

func (c *Client) spawn() (*childproc.Process, error) {
	cmd := exec.Command(c.opts.Exe, c.args...)
	cmd.Dir = c.opts.Dir
	r, w := io.Pipe()
	cmd.Stderr = w
	p, err := childproc.Start(cmd)
	if err != nil {
		_ = w.Close()
		return nil, fmt.Errorf("start Psiphon: %w", err)
	}
	go c.readNotices(r)
	go func() {
		<-p.Exited()
		_ = w.Close()
	}()
	return p, nil
}

func (c *Client) readNotices(r *io.PipeReader) {
	defer func() { _, _ = io.Copy(io.Discard, r) }()
	lines := bufio.NewScanner(r)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		if c.opts.trace != nil {
			c.opts.trace(c.name, lines.Bytes())
		}
		var n struct {
			Type string `json:"noticeType"`
			Data struct {
				Count    int32  `json:"count"`
				Protocol string `json:"protocol"`
				Message  string `json:"message"`
			} `json:"data"`
		}
		if json.Unmarshal(lines.Bytes(), &n) != nil {
			continue
		}
		switch n.Type {
		case "ConnectedServer":
			c.protocol.Store(n.Data.Protocol)
		case "Tunnels":
			before := c.tunnels.Swap(n.Data.Count)
			if n.Data.Count > 0 {
				select {
				case c.moved <- struct{}{}:
				default:
				}
				c.readied.Do(func() { close(c.ready) })
			} else if before > 0 {
				c.opts.OnLog("Psiphon lost its server and is looking for another")
			}
		case "Error":
			c.opts.OnLog("Psiphon: " + n.Data.Message)
		}
	}
}

func (c *Client) supervise(p *childproc.Process) {
	defer close(c.done)
	backoff := time.Second
	for {
		started := time.Now()
		select {
		case <-c.stop:
			p.Kill()
			return
		case <-p.Exited():
		}
		c.tunnels.Store(0)
		select {
		case <-c.ready:
		default:
			// It never worked, so another try will not either.
			return
		}
		c.opts.OnLog("Psiphon stopped and will restart")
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
			next, err := c.spawn()
			if err == nil {
				p = next
				break
			}
			c.opts.OnLog(err.Error())
		}
	}
}

// Connected reports whether Psiphon has a tunnel right now.
func (c *Client) Connected() bool {
	select {
	case <-c.done:
		return false
	default:
		return c.tunnels.Load() > 0
	}
}

// Protocol names what Psiphon uses to reach its server.
func (c *Client) Protocol() string {
	name, _ := c.protocol.Load().(string)
	if name == "" {
		return "an unknown protocol"
	}
	return name
}

// Stop ends the tunnel and waits until its process is gone.
func (c *Client) Stop() {
	c.halt()
	if c.relay != nil {
		c.relay.close()
	}
}

func (c *Client) halt() {
	c.stopped.Do(func() { close(c.stop) })
	<-c.done
}

// freePorts holds every port until it has them all, so they differ.
func freePorts(count int) ([]int, error) {
	var ports []int
	for range count {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		defer ln.Close()
		ports = append(ports, ln.Addr().(*net.TCPAddr).Port)
	}
	return ports, nil
}
