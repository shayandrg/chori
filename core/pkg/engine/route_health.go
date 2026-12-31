package engine

import (
	"context"
	"fmt"
	"time"

	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/outbound"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/xraywrap"
)

// healthRules says when a route is checked and what it has to deliver.
type healthRules struct {
	silent    time.Duration // apps wait this long for a first byte
	weak      time.Duration // and this long for a normal amount
	ask       time.Duration // time for one small request
	hurry     time.Duration // a healthy route answers within this
	pull      time.Duration // time for the test download
	pullURL   string
	pullBytes int64
	recheck   time.Duration // while something is wrong
	offline   time.Duration // the same while the line is down
}

var defaultHealthRules = healthRules{
	silent:    6 * time.Second,
	weak:      15 * time.Second,
	ask:       5 * time.Second,
	hurry:     2 * time.Second,
	pull:      10 * time.Second,
	pullURL:   "https://speed.cloudflare.com/__down?bytes=204800",
	pullBytes: 200 << 10,
	recheck:   15 * time.Second,
	offline:   5 * time.Second,
}

const (
	weakMinConns     = 4
	weakBytesPerConn = 1 << 10 // the certificate of a site alone is more
	aliveBytes       = 4 << 10 // apps that get this much are being served
	silentPause      = 30 * time.Second
	weakPause        = 5 * time.Minute // this check downloads through the exit server
	siteTimeout      = 4 * time.Second
)

// homeSites open on a working line in Iran, also when everything foreign is
// cut. The addresses are for when the name can't be looked up.
var homeSites = map[string][]string{
	"time.ir":      {"185.192.112.122", "185.192.114.192"},
	"digikala.com": {"185.188.104.12", "185.188.106.12"},
}

// usage is what apps asked of a route and what came back.
type usage struct {
	conns uint64
	tcp   uint64
	down  int64
}

// demand finds the moments when apps get nothing, or next to nothing.
type demand struct {
	route      uint64
	base       usage
	since      time.Time
	nextSilent time.Time
	nextWeak   time.Time
}

// due reports whether the route needs a check, and whether that is because of
// too little traffic instead of none.
func (d *demand) due(now time.Time, rules healthRules, route uint64, u usage) (check, weak bool) {
	if route != d.route {
		*d = demand{route: route, base: usage{d.base.conns, d.base.tcp, u.down}}
	}
	if d.since.IsZero() {
		if u.conns == d.base.conns {
			d.base = u
			return false, false
		}
		d.since = now
	}
	age, got, tcp := now.Sub(d.since), u.down-d.base.down, u.tcp-d.base.tcp
	if got == 0 {
		if age < rules.silent || now.Before(d.nextSilent) {
			return false, false
		}
		d.nextSilent = now.Add(silentPause)
		check = true
	} else {
		if age < rules.weak {
			return false, false
		}
		if tcp >= weakMinConns && got < int64(tcp)*weakBytesPerConn && !now.Before(d.nextWeak) {
			d.nextWeak = now.Add(weakPause)
			check, weak = true, true
		}
	}
	d.base, d.since = u, time.Time{}
	return check, weak
}

// ownRequest marks connections of the check, which are not a sign of use.
type ownRequest struct{}

func isTCP(ctx context.Context) bool {
	obs := session.OutboundsFromContext(ctx)
	return len(obs) > 0 && obs[len(obs)-1].Target.Network == net.Network_TCP
}

func proxySlot(inst *core.Instance) *swappableOutboundHandler {
	ohm, ok := inst.GetFeature(outbound.ManagerType()).(outbound.Manager)
	if !ok || ohm == nil {
		return nil
	}
	slot, _ := ohm.GetHandler("proxy").(*swappableOutboundHandler)
	return slot
}

// watchTrouble checks a route that looks bad, reports what is wrong and keeps
// checking until the route works or is replaced.
func (e *Engine) watchTrouble(ctx context.Context, inst *core.Instance, route uint64, weak bool, received func() int64) {
	for {
		trouble, why := e.judgeRoute(ctx, inst, weak, received)
		if ctx.Err() != nil || !e.reportTrouble(inst, route, trouble, why) || trouble == "" {
			return
		}
		weak = weak || trouble == model.TroubleWeak
		e.waitToRecheck(ctx, trouble, received)
	}
}

func (e *Engine) waitToRecheck(ctx context.Context, trouble string, received func() int64) {
	wait := e.health.recheck
	if trouble == model.TroubleOffline {
		wait = e.health.offline
	}
	before := received()
	end := time.After(wait)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-end:
			return
		case <-t.C:
			if received()-before >= aliveBytes {
				return
			}
		}
	}
}

// judgeRoute says what is wrong, or nothing if the route works. The sites are
// asked only when the route does not answer, and the route once more after
// them, so a line that was gone for a moment is not blamed on the route.
func (e *Engine) judgeRoute(ctx context.Context, inst *core.Instance, weak bool, received func() int64) (trouble, why string) {
	ctx, cancel := context.WithCancel(context.WithValue(ctx, ownRequest{}, true))
	defer cancel()
	before := received()
	const tries = 3
	answers := make(chan error, tries)
	ask := func(limit time.Duration) {
		go func() { answers <- xraywrap.AskThrough(ctx, inst, "proxy", limit) }()
	}
	works := func() (string, string) {
		if weak && !e.carriesLoad(ctx, inst) {
			if site := e.openSite(ctx); site != "" {
				return model.TroubleWeak, site + " opens"
			}
			return model.TroubleOffline, ""
		}
		return "", ""
	}

	ask(e.health.hurry + 2*siteTimeout + e.health.ask)
	failed := 0
	select {
	case err := <-answers:
		if err == nil {
			return works()
		}
		failed++
	case <-time.After(e.health.hurry):
	case <-ctx.Done():
		return "", ""
	}

	site := e.openSite(ctx)
	if site == "" {
		select {
		case err := <-answers:
			if err == nil {
				return works()
			}
		default:
		}
		if received()-before >= aliveBytes {
			return "", ""
		}
		return model.TroubleOffline, ""
	}

	ask(e.health.ask)
	again := time.After(e.health.ask / 3)
	end := time.After(e.health.ask + e.health.ask/3)
	for failed < tries {
		select {
		case err := <-answers:
			if err == nil {
				return works()
			}
			failed++
		case <-again:
			ask(e.health.ask)
		case <-end:
			failed = tries
		case <-ctx.Done():
			return "", ""
		}
	}
	if received()-before >= aliveBytes {
		return "", ""
	}
	return model.TroubleDead, site + " opens"
}

// carriesLoad reports whether a small download gets through. A server that
// refuses it says nothing about the route.
func (e *Engine) carriesLoad(ctx context.Context, inst *core.Instance) bool {
	ctx, cancel := context.WithTimeout(ctx, e.health.pull)
	defer cancel()
	got, err := xraywrap.PullThrough(ctx, inst, "proxy", e.health.pullURL)
	return err != nil && ctx.Err() == nil || got >= e.health.pullBytes
}

// openHomeSite returns the first of homeSites that opens past the VPN, or
// nothing. Both get a second try.
func (e *Engine) openHomeSite(ctx context.Context) string {
	hints := e.directBypassHints()
	for range 2 {
		if site := firstOpen(ctx, homeSites, func(ctx context.Context, host string, ips []string) error {
			return xraywrap.OpenSite(ctx, host, ips, hints)
		}); site != "" {
			return site
		}
	}
	return ""
}

func firstOpen(ctx context.Context, sites map[string][]string, open func(context.Context, string, []string) error) string {
	ctx, cancel := context.WithTimeout(ctx, siteTimeout)
	defer cancel()
	opened := make(chan string, len(sites))
	for host, ips := range sites {
		go func() {
			if open(ctx, host, ips) != nil {
				host = ""
			}
			opened <- host
		}()
	}
	for range sites {
		if host := <-opened; host != "" {
			return host
		}
	}
	return ""
}

// reportTrouble returns false when the route is no longer the one in use.
func (e *Engine) reportTrouble(inst *core.Instance, route uint64, trouble, why string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.xrayInst != inst || !e.status.Connected || e.routeSeq != route {
		return false
	}
	if e.status.Trouble == trouble {
		return true
	}
	e.status.Trouble = trouble
	label := e.status.ActiveLabel
	switch trouble {
	case model.TroubleOffline:
		xraywrap.LogInfo("Route check: this internet is down, neither time.ir nor digikala.com opens")
	case model.TroubleDead:
		xraywrap.LogInfo(fmt.Sprintf("Route check: nothing comes back through %s, %s", label, why))
	case model.TroubleWeak:
		xraywrap.LogInfo(fmt.Sprintf("Route check: almost nothing comes back through %s, %s", label, why))
	default:
		xraywrap.LogInfo(fmt.Sprintf("Route check: %s works again", label))
	}
	e.broadcast(model.EventEnvelope{Type: "status", Payload: e.status})
	return true
}

// PickRoute returns the first of the given routes that carries a request now.
func (e *Engine) PickRoute(ctx context.Context, req model.RoutePickRequest) (model.RoutePickResult, error) {
	return xraywrap.PickRoute(ctx, req, e.directBypassHints())
}
