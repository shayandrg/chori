package vpngate

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

const (
	attemptTime = 18 * time.Second
	// The next relay is tried after this long, without giving up on the first.
	attemptStagger = 1500 * time.Millisecond
	maxAttempts    = 12 // at once

	checkEvery  = 45 * time.Second
	checkTime   = 10 * time.Second
	checkMisses = 2
	checkHost   = "www.gstatic.com"
)

// ErrNoRelay says that none of the endpoints works.
var ErrNoRelay = errors.New("No VPN Gate server works on this network")

type Options struct {
	// Endpoints are tried in this order. The first that works is used, and the
	// others take over when it fails later.
	Endpoints []Endpoint
	Dial      DialFunc
	// Check decides whether a relay is good enough, given a SOCKS5 port that
	// runs through it. Without it, being online is enough.
	Check func(ctx context.Context, e Endpoint, port int) error
	// PreferFirst makes Start wait for the first endpoint until it has failed.
	PreferFirst bool
	// OnFallback is called when that has happened and the others are next.
	OnFallback func()
	OnLog      func(string)
	// OnChange is called when another endpoint has taken over.
	OnChange func()
}

// Client is a tunnel to one relay at a time, reachable through SOCKS5 on Port.
type Client struct {
	Port int

	opts     Options
	ln       net.Listener
	ctx      context.Context
	cancel   context.CancelFunc
	finished chan struct{}

	mu       sync.Mutex
	net      *network      // nil while no relay is connected
	endpoint Endpoint      // the last one connected
	changed  chan struct{} // closed when net changes
}

// Start connects to the first endpoint that works.
func Start(ctx context.Context, opts Options) (*Client, error) {
	if opts.OnLog == nil {
		opts.OnLog = func(string) {}
	}
	n, e, err := preferred(ctx, opts)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		n.close()
		return nil, err
	}
	c := &Client{
		Port: ln.Addr().(*net.TCPAddr).Port,
		opts: opts, ln: ln, net: n, endpoint: e,
		changed: make(chan struct{}), finished: make(chan struct{}),
	}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	opts.OnLog("VPN Gate connected to " + e.String())
	go serveSOCKS(ln, c.network)
	go c.supervise(n)
	return c, nil
}

// Endpoint is the relay in use.
func (c *Client) Endpoint() Endpoint {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.endpoint
}

// Connected reports whether a relay is connected right now.
func (c *Client) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.net != nil
}

// Stop ends the tunnel and waits until it is gone.
func (c *Client) Stop() {
	c.cancel()
	c.ln.Close()
	<-c.finished
}

// network returns the connected network and waits for one if there is none.
func (c *Client) network(ctx context.Context) (*network, error) {
	for {
		c.mu.Lock()
		n, changed := c.net, c.changed
		c.mu.Unlock()
		if n != nil && n.alive() {
			return n, nil
		}
		select {
		case <-changed:
		case <-c.ctx.Done():
			return nil, c.ctx.Err()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (c *Client) set(n *network, e Endpoint) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.net = n
	if n != nil {
		c.endpoint = e
	}
	close(c.changed)
	c.changed = make(chan struct{})
}

func (c *Client) supervise(n *network) {
	defer close(c.finished)
	for {
		c.watch(n)
		n.close()
		c.set(nil, Endpoint{})
		if c.ctx.Err() != nil {
			return
		}
		last := c.Endpoint()
		c.opts.OnLog("VPN Gate lost " + last.String())
		// The same relay often works again, over a new connection.
		order := append([]Endpoint{last}, slices.DeleteFunc(slices.Clone(c.opts.Endpoints), func(e Endpoint) bool { return e == last })...)
		for wait := time.Second; ; wait = min(2*wait, 30*time.Second) {
			next, e, err := race(c.ctx, c.opts, order)
			if err == nil {
				n = next
				c.set(n, e)
				c.opts.OnLog("VPN Gate connected again, to " + e.String())
				if e != last && c.opts.OnChange != nil {
					c.opts.OnChange()
				}
				break
			}
			select {
			case <-c.ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}
}

// watch returns when n has stopped working. A relay can stay connected and
// lose its own internet access, so it is asked for something now and then.
func (c *Client) watch(n *network) {
	t := time.NewTicker(checkEvery)
	defer t.Stop()
	misses := 0
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-n.done:
			return
		case <-t.C:
		}
		if n.check(c.ctx) == nil {
			misses = 0
		} else if misses++; misses == checkMisses {
			return
		}
	}
}

// check makes sure that the relay itself is online.
func (n *network) check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, checkTime)
	defer cancel()
	_, err := n.resolve(ctx, checkHost)
	return err
}

func preferred(ctx context.Context, opts Options) (*network, Endpoint, error) {
	endpoints := opts.Endpoints
	if opts.PreferFirst && len(endpoints) > 0 {
		n, e, err := race(ctx, opts, endpoints[:1])
		if endpoints = endpoints[1:]; err == nil || ctx.Err() != nil || len(endpoints) == 0 {
			return n, e, err
		}
		if opts.OnFallback != nil {
			opts.OnFallback()
		}
	}
	return race(ctx, opts, endpoints)
}

// race tries endpoints side by side, each a little later than the one before,
// and returns the first that works.
func race(ctx context.Context, opts Options, endpoints []Endpoint) (*network, Endpoint, error) {
	if len(endpoints) == 0 {
		return nil, Endpoint{}, ErrNoRelay
	}
	var closed atomic.Int32
	var reason atomic.Pointer[error]
	n, i, err := hedge(ctx, len(endpoints), maxAttempts, attemptStagger, func(ctx context.Context, i int) (*network, error) {
		n, err := open(ctx, opts, endpoints[i])
		switch {
		case err == nil || ctx.Err() != nil:
		case len(endpoints) > 1 && errors.Is(err, ErrUnreachable):
			closed.Add(1)
			reason.Store(&err)
		default:
			opts.OnLog(fmt.Sprintf("VPN Gate: %s: %v", endpoints[i], err))
		}
		return n, err
	}, (*network).close)
	// Without a network the whole list fails at once, and a line for each server
	// would push everything else out of the log.
	if last := reason.Load(); last != nil {
		opts.OnLog(fmt.Sprintf("VPN Gate: could not connect to %d servers. The last one: %v", closed.Load(), *last))
	}
	if err != nil {
		if ctx.Err() == nil && len(endpoints) > 1 {
			err = ErrNoRelay
		}
		return nil, Endpoint{}, err
	}
	return n, endpoints[i], nil
}

// open connects to one relay and checks that it is online.
func open(ctx context.Context, opts Options, e Endpoint) (*network, error) {
	attempt, cancel := context.WithTimeout(ctx, attemptTime)
	defer cancel()
	n, err := func() (*network, error) {
		l, err := connect(attempt, opts.Dial, e)
		if err != nil {
			return nil, err
		}
		n, err := newNetwork(l)
		if err != nil {
			return nil, err
		}
		if err := n.check(attempt); err != nil {
			n.close()
			return nil, errors.New("the relay is not online")
		}
		if opts.Check != nil {
			if err := n.expose(attempt, func(ctx context.Context, port int) error { return opts.Check(ctx, e, port) }); err != nil {
				n.close()
				return nil, err
			}
		}
		return n, nil
	}()
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return nil, errors.New("no answer")
	}
	return n, err
}

// expose opens a SOCKS5 port for as long as check runs.
func (n *network) expose(ctx context.Context, check func(context.Context, int) error) error {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	go serveSOCKS(ln, func(context.Context) (*network, error) {
		if !n.alive() {
			return nil, net.ErrClosed
		}
		return n, nil
	})
	return check(ctx, ln.Addr().(*net.TCPAddr).Port)
}
