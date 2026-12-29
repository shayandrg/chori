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
	"time"

	"github.com/choriconnect/chori-core/pkg/geodata"
	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/warpclient"
	"github.com/choriconnect/chori-core/pkg/xraywrap"
)

const (
	warpID = "managed-warp"
	// The mark tun_linux.go routes around the TUN.
	linuxBypassMark = 255
)

func startWarp(ctx context.Context, opts warpclient.Options) (*warpclient.Client, error) {
	exe, err := warpclient.Executable()
	if err != nil {
		return nil, err
	}
	opts.Exe = exe
	opts.Dir = filepath.Join(filepath.Dir(geodata.DefaultDataDir()), "warp")
	opts.OnLog = xraywrap.LogInfo
	return warpclient.Start(ctx, opts)
}

// prepareWarp brings a WARP tunnel up and points req's hop at it. The caller
// holds connectMu and passes the client to settleWarp afterwards.
func (e *Engine) prepareWarp(ctx context.Context, req *model.ConnectRequest) (*warpclient.Client, error) {
	if req.Direct {
		return nil, errors.New("WARP needs an exit server")
	}
	e.endRouteTest()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	e.startMu.Lock()
	e.warpCancel = cancel
	e.startMu.Unlock()
	defer func() {
		e.startMu.Lock()
		e.warpCancel = nil
		e.startMu.Unlock()
	}()

	mark := 0
	if runtime.GOOS == "linux" && req.Mode == model.ModeTun {
		mark = linuxBypassMark
	}
	client := e.warp
	if client == nil || client.Mark != mark ||
		(req.WarpVariant != "" && req.WarpVariant != client.Variant) ||
		client.Check(ctx, 5*time.Second) != nil {
		var err error
		client, err = e.startWarp(ctx, warpclient.Options{
			Mark: mark, Variant: req.WarpVariant, OnStage: e.connectStage,
		})
		if err != nil {
			return nil, err
		}
	}
	req.Hop = warpNode(client)
	req.WarpRoute = &model.WarpRoute{Variant: client.Variant, Endpoint: client.Endpoint()}
	return client, nil
}

// publishWarpCountry puts where the gateway in use is into the status.
func (e *Engine) publishWarpCountry() {
	e.mu.Lock()
	route := e.status.WarpRoute
	if route == nil {
		e.mu.Unlock()
		return
	}
	ip, _, _ := net.SplitHostPort(route.Endpoint)
	next := *route
	next.Country = e.placeOf(ip, e.publishWarpCountry).Country
	e.status.WarpRoute = &next
	e.mu.Unlock()
	if next != *route {
		e.broadcast(model.EventEnvelope{Type: "status", Payload: e.Status()})
	}
}

func warpNode(client *warpclient.Client) model.ConfigNode {
	return model.ConfigNode{
		ID:       warpID,
		Protocol: "socks",
		Remark:   "WARP " + client.Transport,
		Address:  "127.0.0.1",
		Port:     client.Port,
	}
}

// settleWarp keeps next if the connection now runs over it, and stops every
// WARP client that carries nothing.
func (e *Engine) settleWarp(next *warpclient.Client, st model.EngineStatus, err error) {
	inUse := st.Connected && st.ActiveChainID == warpID
	if next != nil && next != e.warp {
		if err == nil && inUse {
			e.stopWarp()
			e.warp = next
			go next.Watch()
		} else {
			next.Stop()
		}
	}
	if !inUse {
		e.stopWarp()
		return
	}
	if err == nil && st.Mode == model.ModeTun {
		// The VPN just took over the connection that WARP already had.
		go e.warp.Revive()
	}
	e.publishWarpCountry()
}

func (e *Engine) stopWarp() {
	if e.warp != nil {
		e.warp.Stop()
		e.warp = nil
	}
}

// warpLanes are the variants a test covers. Those in one lane share a WARP
// device, so they run one after the other.
var warpLanes = [][]string{
	{warpclient.HTTP2, warpclient.HTTP3, warpclient.HTTP2IPv6, warpclient.HTTP3IPv6},
	{warpclient.WireGuard, warpclient.WireGuardIPv6},
}

// How long each variant gets. HTTP/2 and HTTP/3 need time for every disguise.
// WireGuard connects in a few seconds, but a lost first try
// costs Aether twelve.
var warpTimeouts = map[string]time.Duration{
	warpclient.HTTP3:         55 * time.Second,
	warpclient.HTTP2:         45 * time.Second,
	warpclient.WireGuard:     45 * time.Second,
	warpclient.HTTP3IPv6:     40 * time.Second,
	warpclient.HTTP2IPv6:     40 * time.Second,
	warpclient.WireGuardIPv6: 30 * time.Second,
}

// TestWarp tries every way to run WARP and measures the ones that connect,
// through the exit server. Each result is broadcast as soon as it is known. A
// connected WARP is measured as it is and left running. With req.Warp it tests
// only that variant.
func (e *Engine) TestWarp(ctx context.Context, req model.RouteTestRequest) ([]model.WarpResult, error) {
	exit, err := parseExit(req.MainConfigURI)
	if err != nil {
		return nil, err
	}
	var live *warpclient.Client
	ctx, linuxTun, end, err := e.beginRouteTest(ctx, "WARP", func() { live = e.warp })
	if err != nil {
		return nil, err
	}
	defer end()

	opts := warpclient.Options{}
	if linuxTun {
		opts.Mark = linuxBypassMark
	}
	var (
		mu        sync.Mutex
		running   []string
		results   []model.WarpResult
		measuring sync.Mutex
	)
	report := func(change func()) {
		mu.Lock()
		defer mu.Unlock()
		change()
		e.broadcast(model.EventEnvelope{Type: "warp_test", Payload: map[string]any{
			"testing": slices.Clone(running), "results": slices.Clone(results),
		}})
	}
	try := func(variant string) model.WarpResult {
		result := model.WarpResult{WarpRoute: model.WarpRoute{Variant: variant}}
		client := live
		if live == nil || live.Variant != variant {
			opts := opts
			opts.Variant, opts.Timeout = variant, warpTimeouts[variant]
			if req.Warp != nil {
				opts.Gateway = req.Warp.Endpoint
			}
			started, err := e.startWarp(ctx, opts)
			if err != nil {
				result.Error = err.Error()
				return result
			}
			defer started.Stop()
			client = started
		}
		result.Endpoint = client.Endpoint()
		ip, _, _ := net.SplitHostPort(result.Endpoint)
		result.Country = xraywrap.PlaceOf(ctx, ip, e.tunMgr.PhysicalInterfaceIndex(), e.tunMgr.DirectSocketMark()).Country
		// Two downloads at once would halve both speeds.
		measuring.Lock()
		defer measuring.Unlock()
		speed, err := chainSpeed(ctx, warpNode(client), exit, req)
		if err != nil {
			result.Error = "Connected, but the exit server did not answer"
			xraywrap.LogInfo(fmt.Sprintf("WARP test over %s: %v", client.Transport, err))
			return result
		}
		result.Speed = speed
		return result
	}

	var wg sync.WaitGroup
	for _, lane := range warpLanes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, variant := range lane {
				if ctx.Err() != nil {
					return
				}
				if req.Warp != nil && req.Warp.Variant != variant {
					continue
				}
				var result model.WarpResult
				switch {
				case live != nil && live.Variant != variant && slices.Contains(lane, live.Variant):
					// A second tunnel on this device would cut the live one off.
					result = model.WarpResult{Skipped: true, Error: "Disconnect to test this one"}
				default:
					report(func() { running = append(running, variant) })
					result = try(variant)
				}
				if ctx.Err() != nil {
					return
				}
				result.Variant, result.TestedAt = variant, time.Now().UnixMilli()
				report(func() {
					running = slices.DeleteFunc(running, func(v string) bool { return v == variant })
					results = append(results, result)
				})
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return results, nil
}
