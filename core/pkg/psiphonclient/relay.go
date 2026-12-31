package psiphonclient

import (
	"context"
	"net"
	"strings"

	"github.com/choriconnect/chori-core/pkg/socksrelay"
)

type DialFunc = socksrelay.DialFunc

// relay sends connections to Fastly to an edge that works here.
type relay struct {
	*socksrelay.Server
	dial  DialFunc
	edges *edgeScan
	ctx   context.Context
	stop  context.CancelFunc
}

// startRelay scans for Fastly edges in the background when Psiphon has a
// fastlyHost to reach through them.
func startRelay(opts Options, fastlyHost string) (*relay, error) {
	r := &relay{dial: opts.Dial}
	r.ctx, r.stop = context.WithCancel(context.Background())
	if fastlyHost != "" {
		r.edges = &edgeScan{
			ctx:        r.ctx,
			dial:       opts.Dial,
			host:       fastlyHost,
			candidates: fastlyCandidates,
			onLog:      opts.OnLog,
		}
	}
	var err error
	if r.Server, err = socksrelay.Start(r.connect, nil); err != nil {
		r.stop()
		return nil, err
	}
	if r.edges != nil {
		r.edges.start()
	}
	return r, nil
}

func (r *relay) close() {
	r.stop()
	r.Server.Close()
}

func (r *relay) connect(ctx context.Context, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if r.edges != nil && isFastly(host) {
		if edge := r.edges.pick(ctx); edge != "" {
			conn, err := r.dial(ctx, net.JoinHostPort(edge, port))
			if err != nil {
				r.edges.drop(edge)
			}
			return conn, err
		}
	}
	return r.dial(ctx, addr)
}

func isFastly(host string) bool {
	return strings.HasSuffix(strings.ToLower(host), ".fastly.net")
}
