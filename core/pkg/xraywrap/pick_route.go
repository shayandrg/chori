package xraywrap

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/xtls/xray-core/core"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/parser"
)

const (
	pickWorkers = 4 // the exit server gets this many handshakes at once
	pickTimeout = 7 * time.Second
)

var liveProber = &Prober{
	testURLs: defaultRealPingMirrors,
	probeClient: &http.Client{
		Transport:     newSharedTaggedTransport(),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	},
}

// AskThrough sends one small request through an outbound of a running instance.
func AskThrough(ctx context.Context, inst *core.Instance, tag string, timeout time.Duration) error {
	_, err := liveProber.httpProbeViaTag(ctx, inst, tag, timeout, false)
	return err
}

// PickRoute tests CDN, fragment and bridge routes in the given order, a few at
// a time, and stops at the first that carries a request.
func PickRoute(ctx context.Context, req model.RoutePickRequest, hints FetchHints) (model.RoutePickResult, error) {
	mainNode, reason, ok := parser.ParseURI(strings.TrimSpace(req.MainConfigURI))
	if !ok {
		return model.RoutePickResult{}, fmt.Errorf("invalid main config (%s)", reason)
	}
	// One URL only. A second try would double the wait for every dead route.
	probers, err := NewProberPool(min(pickWorkers, max(1, len(req.Items))), defaultStr(req.TestURL, DefaultRealPingURL))
	if err != nil {
		return model.RoutePickResult{}, err
	}
	defer CloseProbers(probers)

	nodes := make([]model.ConfigNode, len(req.Items))
	for i, it := range req.Items {
		nodes[i] = it.Hop
	}
	ips := resolveHostnamesBatchWithHints(ctx, nodes, 8, 2*time.Second, hints)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var mu sync.Mutex
	result := model.RoutePickResult{Failed: []string{}}
	next := 0
	var wg sync.WaitGroup
	for _, p := range probers {
		wg.Go(func() {
			for {
				mu.Lock()
				if next >= len(nodes) || ctx.Err() != nil {
					mu.Unlock()
					return
				}
				node := nodes[next]
				next++
				mu.Unlock()

				err := askRoute(ctx, p, node, ips[node.Address], mainNode, hints.DirectSockMark)
				mu.Lock()
				switch {
				case err == nil && result.ID == "":
					result.ID = node.ID
					cancel()
				case err != nil && ctx.Err() == nil:
					result.Failed = append(result.Failed, node.ID)
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return result, nil
}

func askRoute(ctx context.Context, p *Prober, node model.ConfigNode, ip string, mainNode model.ConfigNode, mark int32) error {
	if ip == "" && net.ParseIP(node.Address) != nil {
		ip = node.Address
	}
	if node.Fragment != nil {
		hop, main, wrap, err := buildFragmentProbeOutboundsWithMark(fragmentCandidate{node: node, resolvedIP: ip}, mark)
		if err != nil {
			return err
		}
		_, err = p.MeasureChainDelayWithHopWrapper(ctx, hop, main, wrap, pickTimeout)
		return err
	}
	hop, err := BuildOutboundDetour(node, "hop", "", ip, mark, "")
	if err != nil {
		return err
	}
	if strings.HasPrefix(node.ID, "cdn-") {
		_, err = p.MeasureRealDelay(ctx, hop, pickTimeout)
		return err
	}
	main, err := BuildOutboundDetour(mainNode, "main-exit", "", "", 0, "")
	if err != nil {
		return err
	}
	_, err = p.MeasureChainDelay(ctx, hop, main, pickTimeout)
	return err
}
