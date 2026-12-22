package engine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/choriconnect/chori-core/pkg/geodata"
	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/psiphonclient"
	"github.com/choriconnect/chori-core/pkg/tun"
	"github.com/choriconnect/chori-core/pkg/xraywrap"
)

const (
	psiphonID = "managed-psiphon"
	// The first bytes through Psiphon and the exit server can take 14 seconds.
	psiphonReplyTimeout   = 15 * time.Second
	psiphonSpeedTimeoutMs = 8_000
)

var errNeedsUDP = errors.New("Psiphon carries TCP only, and this exit server needs UDP")

// psiphonRoute holds the Psiphon tunnel that the connection runs over. The
// caller holds connectMu for everything except cancel.
type psiphonRoute struct {
	client *psiphonclient.Client
	active atomic.Pointer[psiphonclient.Client] // client, readable without connectMu
	start  func(ctx context.Context, relayOnly bool) (*psiphonclient.Client, error)
	check  func(ctx context.Context, hop, exit model.ConfigNode) error
	stage  func(string) // tells the app what the start is doing

	mu       sync.Mutex
	starting context.CancelFunc
}

func newPsiphonRoute(tunMgr tun.Manager, stage func(string), onIP func()) *psiphonRoute {
	return &psiphonRoute{
		stage: stage,
		start: func(ctx context.Context, relayOnly bool) (*psiphonclient.Client, error) {
			exe, err := psiphonclient.Executable()
			if err != nil {
				return nil, err
			}
			return psiphonclient.Start(ctx, psiphonclient.Options{
				Exe:       exe,
				Dir:       filepath.Join(filepath.Dir(geodata.DefaultDataDir()), "psiphon"),
				RelayOnly: relayOnly,
				Dial: func(ctx context.Context, addr string) (net.Conn, error) {
					mark := tunMgr.DirectSocketMark()
					if relayOnly {
						// The TUN comes up after Psiphon has connected.
						mark = linuxBypassMark
					}
					return xraywrap.DialDirect(ctx, addr, tunMgr.PhysicalInterfaceIndex(), mark, 10*time.Second)
				},
				OnLog: xraywrap.LogInfo,
				OnIP:  onIP,
			})
		},
		check: reachesExit,
	}
}

// prepare brings a Psiphon tunnel up and points req's hop at it. Pass the
// returned client to settle once the connection attempt is over.
func (r *psiphonRoute) prepare(ctx context.Context, req *model.ConnectRequest, exit model.ConfigNode) (*psiphonclient.Client, error) {
	if req.Direct {
		return nil, errors.New("Psiphon needs an exit server")
	}
	if needsUDP(exit) {
		return nil, errNeedsUDP
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r.mu.Lock()
	r.starting = cancel
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.starting = nil
		r.mu.Unlock()
	}()

	relayOnly := runtime.GOOS == "linux" && req.Mode == model.ModeTun
	if c := r.client; c != nil && c.RelayOnly == relayOnly && c.Connected() && r.check(ctx, psiphonNode(c), exit) == nil {
		req.Hop = psiphonNode(c)
		return c, nil
	}
	r.stage("Finding a Psiphon server")
	c, err := r.start(ctx, relayOnly)
	if err != nil {
		return nil, err
	}
	r.stage("Checking the exit server")
	if err := r.check(ctx, psiphonNode(c), exit); err != nil {
		c.Stop()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("Psiphon connected but could not reach the exit server: %w", err)
	}
	req.Hop = psiphonNode(c)
	return c, nil
}

func psiphonNode(c *psiphonclient.Client) model.ConfigNode {
	return model.ConfigNode{ID: psiphonID, Protocol: "socks", Remark: "Psiphon", Address: "127.0.0.1", Port: c.Port}
}

// TestPsiphon measures the speed through Psiphon and the exit server. It uses
// the connected Psiphon tunnel, or starts one of its own and stops it
// afterwards.
func (e *Engine) TestPsiphon(ctx context.Context, req model.RouteTestRequest) (*model.RouteTestResult, error) {
	exit, err := parseExit(req.MainConfigURI)
	if err != nil {
		return nil, err
	}
	if needsUDP(exit) {
		return nil, errNeedsUDP
	}
	var client *psiphonclient.Client
	ctx, linuxTun, end, err := e.beginRouteTest(ctx, "Psiphon", func() { client = e.psiphon.client })
	if err != nil {
		return nil, err
	}
	defer end()

	if client == nil {
		e.connectStage("Finding a Psiphon server")
		if client, err = e.psiphon.start(ctx, linuxTun); err != nil {
			return nil, err
		}
		defer client.Stop()
	}
	e.connectStage("Checking the exit server")
	if err = e.psiphon.check(ctx, psiphonNode(client), exit); err == nil {
		e.connectStage("Testing speed")
		var speed int64
		req.SpeedTimeoutMs = max(req.SpeedTimeoutMs, psiphonSpeedTimeoutMs)
		speedCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		// Psiphon can lose its server mid-test and find another within seconds.
		for wait := time.Duration(0); ; wait = time.Second {
			select {
			case <-speedCtx.Done():
			case <-time.After(wait):
			}
			if speedCtx.Err() != nil {
				break
			}
			if speed, err = chainSpeed(speedCtx, psiphonNode(client), exit, req); err == nil {
				return &model.RouteTestResult{Transport: client.Protocol(), Speed: speed, TestedAt: time.Now().UnixMilli()}, nil
			}
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	err = fmt.Errorf("Psiphon connected, but the exit server did not answer: %w", err)
	xraywrap.LogInfo(err.Error())
	return nil, err
}

// publishPsiphonRoute puts the server in use into the status.
func (e *Engine) publishPsiphonRoute() {
	e.mu.Lock()
	var route *model.PsiphonRoute
	if c := e.psiphon.active.Load(); c != nil && e.status.Connected && e.status.ActiveChainID == psiphonID {
		route = &model.PsiphonRoute{Transport: c.Protocol(), IP: c.IP()}
	}
	old := e.status.PsiphonRoute
	changed := (old == nil) != (route == nil) || old != nil && *old != *route
	e.status.PsiphonRoute = route
	e.mu.Unlock()
	if changed {
		e.broadcast(model.EventEnvelope{Type: "status", Payload: e.Status()})
	}
}

// settle keeps next if the connection now runs over it, and stops every
// Psiphon client that carries nothing.
func (r *psiphonRoute) settle(next *psiphonclient.Client, st model.EngineStatus, err error) {
	inUse := st.Connected && st.ActiveChainID == psiphonID
	if next != nil && next != r.client {
		if err == nil && inUse {
			r.stop()
			r.client = next
			r.active.Store(next)
		} else {
			next.Stop()
		}
	}
	if !inUse {
		r.stop()
	}
}

func (r *psiphonRoute) stop() {
	if r.client != nil {
		r.client.Stop()
		r.client = nil
		r.active.Store(nil)
	}
}

// cancel ends a connection attempt that is still running.
func (r *psiphonRoute) cancel() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.starting != nil {
		r.starting()
	}
}

func needsUDP(exit model.ConfigNode) bool {
	return slices.Contains([]string{"hysteria", "hysteria2", "tuic", "wireguard"}, exit.Protocol) ||
		slices.Contains([]string{"kcp", "mkcp", "quic", "hysteria"}, exit.Network)
}

// reachesExit loads a page through hop and exit. The first request on a new
// tunnel can be slow, so it gets a second try.
func reachesExit(ctx context.Context, hop, exit model.ConfigNode) error {
	main, err := xraywrap.BuildOutboundDetour(exit, "proxy", "hop", "", 0, "")
	if err != nil {
		return err
	}
	first, err := xraywrap.BuildOutboundDetour(hop, "hop", "", "", 0, "")
	if err != nil {
		return err
	}
	probe, err := xraywrap.NewProber("https://www.gstatic.com/generate_204")
	if err != nil {
		return err
	}
	defer probe.Close()
	for range 2 {
		if _, err = probe.MeasureChainDelay(ctx, first, main, psiphonReplyTimeout); err == nil {
			return nil
		}
	}
	return err
}
