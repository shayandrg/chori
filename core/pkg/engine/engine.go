package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/choriconnect/chori-core/pkg/geodata"
	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/parser"
	"github.com/choriconnect/chori-core/pkg/portproc"
	"github.com/choriconnect/chori-core/pkg/psiphonclient"
	"github.com/choriconnect/chori-core/pkg/realcard"
	"github.com/choriconnect/chori-core/pkg/sysproxy"
	"github.com/choriconnect/chori-core/pkg/torclient"
	"github.com/choriconnect/chori-core/pkg/tun"
	"github.com/choriconnect/chori-core/pkg/warpclient"
	"github.com/choriconnect/chori-core/pkg/xraywrap"
	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/dns"
	"github.com/xtls/xray-core/features/outbound"
	"github.com/xtls/xray-core/features/stats"
	"github.com/xtls/xray-core/infra/conf"
	"github.com/xtls/xray-core/proxy"
	"github.com/xtls/xray-core/transport"
)

// Engine coordinates config scanning, active Xray tunnel instances, system proxy, VPN, and live stats.
type Engine struct {
	connectMu       sync.Mutex
	tor             *torclient.Client
	pendingTor      *torclient.Client
	torScanMu       sync.Mutex
	torCancel       context.CancelFunc
	torDone         chan struct{}
	torHop          model.ConfigNode
	warp            helperRoute[*warpclient.Client]
	startWarp       func(ctx context.Context, opts warpclient.Options) (*warpclient.Client, error)
	startMu         sync.Mutex // guards cancelStart and routeTest
	cancelStart     context.CancelFunc
	psiphon         *psiphonRoute
	vpnGate         *vpnGateRoute
	routeTest       *routeTest
	lastReqMu       sync.Mutex
	lastReq         *model.ConnectRequest
	preDisconnect   func()
	tunnelLost      func()
	recoveryDelay   time.Duration
	health          healthRules
	openSite        func(ctx context.Context) string // a site that opens past the VPN, or ""
	hopIPs          map[string]string
	mu              sync.Mutex
	scanner         *xraywrap.Scanner
	cdnScanner      *xraywrap.CdnScanner
	fragmentScanner *xraywrap.FragmentScanner
	directSpeed     *xraywrap.DirectSpeedTester
	savedRetester   *xraywrap.SavedRetester
	sysProxy        sysproxy.Manager
	tunMgr          tun.Manager
	geoMgr          *geodata.Manager
	geoCtx          context.Context
	geoCancel       context.CancelFunc
	geoWG           sync.WaitGroup

	xrayInst          *core.Instance
	status            model.EngineStatus
	lastProxyPort     int
	stopStat          chan struct{}
	routeSeq          uint64 // counts route changes
	tunnelDropped     bool
	released          atomic.Bool // the user ended the session
	activeSockMark    int32
	activeBindIface   string
	activeDNS         string
	activeTunName     string
	activeRoutingHash string

	subMu sync.Mutex
	subs  map[int]chan model.EventEnvelope
	subID int
}

func New() *Engine {
	tm := tun.New()
	geoCtx, geoCancel := context.WithCancel(context.Background())
	eng := &Engine{
		scanner:         xraywrap.NewScanner(),
		cdnScanner:      xraywrap.NewCdnScanner(),
		fragmentScanner: xraywrap.NewFragmentScanner(),
		directSpeed:     xraywrap.NewDirectSpeedTester(),
		savedRetester:   xraywrap.NewSavedRetester(),
		startWarp:       startWarp,
		recoveryDelay:   2 * time.Second,
		health:          defaultHealthRules,
		hopIPs:          make(map[string]string),
		sysProxy:        sysproxy.New(),
		tunMgr:          tm,
		geoCtx:          geoCtx,
		geoCancel:       geoCancel,
		subs:            make(map[int]chan model.EventEnvelope),
		status: model.EngineStatus{
			Platform:   runtime.GOOS,
			IsElevated: tm.IsElevated(),
		},
	}
	eng.openSite = eng.openHomeSite
	eng.adoptBlock()
	eng.psiphon = newPsiphonRoute(tm, eng.connectStage, eng.publishPsiphonRoute)
	eng.vpnGate = eng.newVPNGateRoute()
	eng.geoMgr = geodata.NewManager("", func(st model.GeoDataStatus) {
		eng.broadcast(model.EventEnvelope{Type: "geodata_status", Payload: st})
	})
	eng.geoMgr.StartAutoUpdater(eng.geodataDownloadHints)
	return eng
}

// adoptBlock takes over the block of a VPN session whose process died, so the
// app shows it and Disconnect can lift it.
func (e *Engine) adoptBlock() {
	const why = "chori stopped while the VPN was on"
	if e.tunMgr.Blocked() {
		e.showBlockLocked(why)
	} else if other, ok := e.tunMgr.(tun.BlockSettler); ok {
		go func() {
			if other.SettleBlock(e.geoCtx) {
				e.adoptLateBlock(why)
			}
		}()
	}
}

// adoptLateBlock takes over the block of a copy that ended while this one was
// already running.
func (e *Engine) adoptLateBlock(why string) {
	e.connectMu.Lock()
	defer e.connectMu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.geoCtx.Err() != nil || e.status.Mode == model.ModeTun || !e.tunMgr.Blocked() {
		return
	}
	if e.status.Connected { // over a proxy, which never cuts the internet
		_ = e.releaseAppsLocked()
		return
	}
	e.showBlockLocked(why)
	e.broadcast(model.EventEnvelope{Type: "status", Payload: e.status})
}

// showBlockLocked puts a block without a VPN into the status, where Disconnect
// can lift it.
func (e *Engine) showBlockLocked(why string) {
	e.status.Connected = false
	e.status.Mode = model.ModeTun
	e.status.KillSwitchActive = true
	e.status.KillSwitchLocked = true
	e.status.SelectedAppsOnly = e.blocksSelectedOnly()
	covered := "all traffic is blocked"
	if e.status.SelectedAppsOnly {
		covered = "your selected apps are blocked"
	}
	e.status.Error = why + ", so " + covered
}

// releaseAppsLocked ends the VPN and gives apps their direct network back. It
// returns an error only if they are still blocked.
func (e *Engine) releaseAppsLocked() error {
	for try := 1; ; try++ {
		err := e.tunMgr.Teardown()
		if err == nil {
			return nil
		}
		xraywrap.LogInfo(fmt.Sprintf("Ending the VPN: %v", err))
		if try == 3 {
			if !e.tunMgr.Blocked() {
				return nil
			}
			return fmt.Errorf("The VPN did not end cleanly (%w)", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (e *Engine) blocksSelectedOnly() bool {
	s, ok := e.tunMgr.(tun.AppSelector)
	return ok && s.SelectedOnly()
}

func (e *Engine) geodataDownloadHints() geodata.DownloadHints {
	e.mu.Lock()
	var selfProxyURL string
	if e.status.Connected && e.status.HttpPort > 0 {
		selfProxyURL = fmt.Sprintf("http://127.0.0.1:%d", e.status.HttpPort)
	}
	e.mu.Unlock()
	return geodata.DownloadHints{
		SelfProxyURL:      selfProxyURL,
		SystemProxyForURL: e.sysProxy.SystemProxyForURL,
	}
}

func (e *Engine) GeoDataStatus() model.GeoDataStatus {
	return e.geoMgr.Status()
}

func (e *Engine) SetGeoDataConfig(cfg model.GeoDataConfig) model.GeoDataStatus {
	return e.geoMgr.SetConfig(cfg)
}

func (e *Engine) UpdateGeoData(ctx context.Context) (model.GeoDataStatus, error) {
	return e.geoMgr.UpdateNow(ctx, e.geodataDownloadHints())
}

func (e *Engine) ListApps() ([]model.RunningProcess, error) {
	return portproc.ListApps(knownPrograms(), memoryFile(portproc.SavedAppsFile))
}

func (e *Engine) ValidateRouting(routingCfg *model.RoutingConfig, mode model.TunnelMode) error {
	if routingCfg == nil {
		d := xraywrap.DefaultIranDirectRoutingConfig()
		routingCfg = &d
	}
	if mode == "" {
		mode = model.ModeLocalProxy
	}
	mainNode, _, _ := parser.ParseURI(model.PlaceholderConfigURI)
	hopNode := model.ConfigNode{
		ID:       "validate-hop",
		Protocol: "socks",
		Address:  "127.0.0.1",
		Port:     1080,
	}
	e.geoMgr.ConfigureXrayAssetEnv()
	cfgBytes, err := xraywrap.BuildRuntimeConfigJSONWithGeo(model.ConnectRequest{
		ChainID: "validate",
		Hop:     hopNode,
		Mode:    mode,
		Direct:  true,
		Routing: routingCfg,
	}, mainNode, "127.0.0.1", 0, "", e.geoMgr)
	if err != nil {
		return err
	}
	if _, err := xraywrap.LoadConfig(cfgBytes); err != nil {
		return fmt.Errorf("invalid routing rule: %w", err)
	}
	return nil
}

func (e *Engine) Subscribe() (int, <-chan model.EventEnvelope) {
	e.subMu.Lock()
	defer e.subMu.Unlock()
	e.subID++
	id := e.subID
	ch := make(chan model.EventEnvelope, 256)
	e.subs[id] = ch
	return id, ch
}

func (e *Engine) Unsubscribe(id int) {
	e.subMu.Lock()
	defer e.subMu.Unlock()
	if ch, ok := e.subs[id]; ok {
		delete(e.subs, id)
		close(ch)
	}
}

func (e *Engine) broadcast(ev model.EventEnvelope) {
	e.subMu.Lock()
	defer e.subMu.Unlock()
	for id, ch := range e.subs {
		select {
		case ch <- ev:
		default:
			// Skipping one event could hide a dropped VPN from the app for good.
			// It opens a new stream when this one ends, and gets everything again.
			delete(e.subs, id)
			close(ch)
		}
	}
}

func (e *Engine) StartScan(ctx context.Context, req model.ScanRequest) error {
	e.mu.Lock()
	var selfProxyURL string
	if e.status.Connected && e.status.HttpPort > 0 {
		selfProxyURL = fmt.Sprintf("http://127.0.0.1:%d", e.status.HttpPort)
	}
	e.mu.Unlock()

	hints := xraywrap.FetchHints{
		SelfProxyURL:      selfProxyURL,
		SystemProxyForURL: e.sysProxy.SystemProxyForURL,
		DirectBindIfIndex: e.tunMgr.PhysicalInterfaceIndex(),
		DirectSockMark:    e.tunMgr.DirectSocketMark(),
		ThroughVPN:        realcard.Marking(),
	}

	return e.scanner.StartWithHints(ctx, req, hints, xraywrap.ScanCallbacks{
		OnProgress: func(p model.ScanProgress) {
			e.broadcast(model.EventEnvelope{Type: "progress", Payload: p})
		},
		OnChain: func(item model.ProxyChainItem) {
			e.broadcast(model.EventEnvelope{Type: "chain_found", Payload: item})
		},
		OnChains: func(items []model.ProxyChainItem) {
			e.broadcast(model.EventEnvelope{Type: "chains_snapshot", Payload: items})
		},
	})
}

// ShareMarker is for the VPN service on Linux. The core that scans has no right
// to mark its own sockets, so its tests would go through the VPN.
func (e *Engine) ShareMarker() (realcard.Marker, error) {
	if !e.tunMgr.IsElevated() {
		return realcard.Marker{}, errors.New("this core cannot mark sockets")
	}
	return realcard.ShareMarker(linuxBypassMark)
}

func (e *Engine) StopScan() {
	e.scanner.Stop()
}

func (e *Engine) ScanSnapshot() (model.ScanProgress, []model.ProxyChainItem) {
	return e.scanner.Progress(), e.scanner.Chains()
}

func (e *Engine) directBypassHints() xraywrap.FetchHints {
	return xraywrap.FetchHints{
		DirectBindIfIndex: e.tunMgr.PhysicalInterfaceIndex(),
		DirectSockMark:    e.tunMgr.DirectSocketMark(),
	}
}

func (e *Engine) StartCdnScan(ctx context.Context, req model.CdnScanRequest) error {
	return e.cdnScanner.StartWithHints(ctx, req, e.directBypassHints(), xraywrap.ScanCallbacks{
		OnProgress: func(p model.ScanProgress) {
			e.broadcast(model.EventEnvelope{Type: "cdn_progress", Payload: p})
		},
		OnChain: func(item model.ProxyChainItem) {
			e.broadcast(model.EventEnvelope{Type: "cdn_found", Payload: item})
		},
		OnChains: func(items []model.ProxyChainItem) {
			e.broadcast(model.EventEnvelope{Type: "cdn_snapshot", Payload: items})
		},
	})
}

func (e *Engine) StopCdnScan() {
	e.cdnScanner.Stop()
}

func (e *Engine) CdnScanSnapshot() (model.ScanProgress, []model.ProxyChainItem) {
	return e.cdnScanner.Progress(), e.cdnScanner.Items()
}

func (e *Engine) StartFragmentScan(ctx context.Context, req model.FragmentScanRequest) error {
	return e.fragmentScanner.StartWithHints(ctx, req, e.directBypassHints(), xraywrap.ScanCallbacks{
		OnProgress: func(p model.ScanProgress) {
			e.broadcast(model.EventEnvelope{Type: "fragment_progress", Payload: p})
		},
		OnChain: func(item model.ProxyChainItem) {
			e.broadcast(model.EventEnvelope{Type: "fragment_found", Payload: item})
		},
		OnChains: func(items []model.ProxyChainItem) {
			e.broadcast(model.EventEnvelope{Type: "fragment_snapshot", Payload: items})
		},
	})
}

func (e *Engine) StopFragmentScan() {
	e.fragmentScanner.Stop()
}

func (e *Engine) FragmentScanSnapshot() (model.ScanProgress, []model.ProxyChainItem) {
	return e.fragmentScanner.Progress(), e.fragmentScanner.Items()
}

func (e *Engine) StartDirectSpeedTest(ctx context.Context, req model.DirectSpeedRequest) error {
	return e.directSpeed.Start(ctx, req, e.directBypassHints(), func(st model.DirectSpeedStatus) {
		e.broadcast(model.EventEnvelope{Type: "direct_speed", Payload: st})
	})
}

func (e *Engine) StopDirectSpeedTest() {
	e.directSpeed.Stop()
}

func (e *Engine) DirectSpeedSnapshot() model.DirectSpeedStatus {
	return e.directSpeed.Status()
}

func (e *Engine) StartSavedRetest(ctx context.Context, req model.SavedRetestRequest) error {
	return e.savedRetester.StartWithHints(ctx, req, e.directBypassHints(), xraywrap.SavedRetesterCallbacks{
		OnProgress: func(p model.ScanProgress) {
			e.broadcast(model.EventEnvelope{Type: "saved_progress", Payload: p})
		},
		OnItem: func(res model.SavedRetestResult) {
			e.replaceRoute(res.Item.Hop.ID, &res.Item)
			e.broadcast(model.EventEnvelope{Type: "saved_item_tested", Payload: res})
		},
	})
}

// ForgetRoute drops a route from the scan results.
func (e *Engine) ForgetRoute(id string) {
	e.replaceRoute(id, nil)
}

// replaceRoute keeps the scan results current, because an app that reconnects
// gets them again.
func (e *Engine) replaceRoute(id string, newer *model.ProxyChainItem) {
	e.scanner.Replace(id, newer)
	e.cdnScanner.Replace(id, newer)
	e.fragmentScanner.Replace(id, newer)
}

func (e *Engine) StopSavedRetest() {
	e.savedRetester.Stop()
}

func (e *Engine) SavedRetestSnapshot() model.ScanProgress {
	return e.savedRetester.Progress()
}

// errNeedsSessionFD rejects a request that would tear down the running VPN with
// nothing to rebuild it on. The app matches this text and restarts the VPN.
var errNeedsSessionFD = errors.New("this change needs a new VPN interface")

func (e *Engine) Status() model.EngineStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.status
	st.IsElevated = e.tunMgr.IsElevated()
	return st
}

// Connect starts or switches the Xray tunnel in Local Proxy, System Proxy, or System VPN (NDIS/TUN) mode.
func (e *Engine) Connect(req model.ConnectRequest) (model.EngineStatus, error) {
	return e.ConnectContext(context.Background(), req)
}

func (e *Engine) ConnectContext(ctx context.Context, req model.ConnectRequest) (model.EngineStatus, error) {
	st, err := e.connect(ctx, req, false)
	if err == nil && st.Connected {
		e.lastReqMu.Lock()
		r := req
		if r.ChainID == torID && st.TorResult != nil {
			// Reconnect over the method in use instead of scanning again.
			r.TorScanLimit, r.TorMethod = 0, st.TorResult.Method
		}
		e.lastReq = &r
		e.lastReqMu.Unlock()
	}
	return st, err
}

// ReconnectLast ends the tunnel and brings it back up with the last successful
// connect request, inside the same process. VPN mode stays blocked in between.
func (e *Engine) ReconnectLast() (model.EngineStatus, error) {
	e.lastReqMu.Lock()
	var req model.ConnectRequest
	ok := e.lastReq != nil
	if ok {
		req = *e.lastReq
	}
	e.lastReqMu.Unlock()
	if !ok {
		return e.Status(), fmt.Errorf("no previous connect request")
	}
	if !e.BlockVPN("Reconnecting the VPN") {
		e.disconnect()
	}
	return e.Connect(req)
}

// BlockVPN ends a VPN session but leaves its block in place. It reports false
// when there is no VPN session.
func (e *Engine) BlockVPN(reason string) bool {
	e.connectMu.Lock()
	defer e.connectMu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.status.Mode != model.ModeTun || !(e.status.Connected || e.status.KillSwitchLocked) {
		return false
	}
	e.enterAppKillSwitchLocked(model.ModeTun, e.status.HttpPort, e.status.AllowLan, reason)
	return true
}

// HoldVPN is BlockVPN for a caller that blocks apps itself, as Android's VPN
// service does while it brings back a session that died with the process.
func (e *Engine) HoldVPN(reason string) {
	if e.BlockVPN(reason) {
		return
	}
	e.connectMu.Lock()
	defer e.connectMu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.disconnectLocked(true, true)
	e.enterAppKillSwitchLocked(model.ModeTun, e.lastProxyPort, false, reason)
}

// liftVPNBlock ends a VPN that is down and only blocks apps. A proxy mode must
// never cut off the whole system, even while it still connects.
func (e *Engine) liftVPNBlock() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.status.Mode != model.ModeTun || !e.status.KillSwitchLocked {
		return
	}
	e.disconnectLocked(true, false)
	e.tunnelDropped = false
	e.broadcast(model.EventEnvelope{Type: "status", Payload: e.status})
}

// SetTunnelLostHook registers f to run after the health check locks a dropped
// VPN session. It must be set before serving.
func (e *Engine) SetTunnelLostHook(f func()) {
	e.tunnelLost = f
}

// TunnelLost reports whether a VPN session dropped and has not come back.
func (e *Engine) TunnelLost() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.tunnelDropped
}

// RecoverTunnel repeats the last connection, on Android with a new TUN
// descriptor. A failed try leaves traffic blocked, so it can be called again.
func (e *Engine) RecoverTunnel(tunFD int) (model.EngineStatus, error) {
	e.lastReqMu.Lock()
	last := e.lastReq
	e.lastReqMu.Unlock()
	if last == nil {
		return e.Status(), errNotDropped
	}
	req := *last
	req.TunFD = tunFD
	st, err := e.connect(context.Background(), req, true)
	if errors.Is(err, errNotDropped) {
		return st, err
	}
	if err != nil {
		xraywrap.LogInfo(fmt.Sprintf("VPN recovery failed: %v", err))
	} else {
		xraywrap.LogInfo("VPN recovered")
	}
	return st, err
}

var errNotDropped = errors.New("no dropped VPN session to recover")

// recoverDropped reconnects a dropped VPN until it works or the user
// disconnects. Android does this in its VPN service instead.
func (e *Engine) recoverDropped() {
	for delay := e.recoveryDelay; ; delay = min(delay*2, 30*time.Second) {
		select {
		case <-time.After(delay):
		case <-e.geoCtx.Done():
			return
		}
		if _, err := e.RecoverTunnel(0); err == nil || errors.Is(err, errNotDropped) {
			return
		}
	}
}

func parseExit(uri string) (model.ConfigNode, error) {
	uri = strings.TrimSpace(uri)
	if uri == "" {
		return model.ConfigNode{}, fmt.Errorf("no exit config: activate the app first")
	}
	node, reason, ok := parser.ParseURI(uri)
	if !ok {
		return model.ConfigNode{}, fmt.Errorf("invalid main config URI: %s", reason)
	}
	return node, nil
}

func (e *Engine) connect(ctx context.Context, req model.ConnectRequest, recovering bool) (result model.EngineStatus, connectErr error) {
	e.connectMu.Lock()
	defer e.connectMu.Unlock()
	ctx, endStart := e.beginStart(ctx)
	defer endStart()
	if !recovering {
		e.released.Store(false)
	}
	// Disconnect ends a recovery that is still waiting for the lock.
	if recovering && !e.TunnelLost() {
		return e.Status(), errNotDropped
	}
	if req.Mode != model.ModeTun {
		e.liftVPNBlock()
	}

	var nextWarp *warpclient.Client
	defer func() {
		e.settleWarp(nextWarp, result, connectErr)
		e.publishWarpRoute()
		if connectErr == nil {
			result.WarpRoute = e.Status().WarpRoute
		}
	}()
	var nextPsiphon *psiphonclient.Client
	defer func() {
		e.psiphon.settle(nextPsiphon, result, connectErr)
		e.publishPsiphonRoute()
		if connectErr == nil {
			result.PsiphonRoute = e.Status().PsiphonRoute
		}
	}()
	var nextVPNGate *vpnGateClient
	defer func() {
		e.vpnGate.settle(nextVPNGate, result, connectErr)
		e.publishVPNGateRoute()
		if connectErr == nil {
			result.VPNGateRelay = e.Status().VPNGateRelay
		}
	}()
	defer func() {
		// Preserve the active client until Xray successfully swaps to the winner.
		if next := e.pendingTor; next != nil {
			e.pendingTor = nil
			if connectErr == nil && result.Connected && result.ActiveChainID == torID {
				if next != e.tor {
					e.stopTor()
					e.tor = next
					go e.watchTor(next)
				}
			} else if next != e.tor {
				next.Stop()
			}
		}
		if !result.Connected || result.ActiveChainID != torID {
			e.stopTor()
		} else if connectErr == nil && req.ChainID == torID {
			e.torHop = req.Hop
		}
	}()
	if req.ChainID == torID && req.Direct {
		return e.Status(), fmt.Errorf("Tor needs an exit server")
	}
	if req.Mode != model.ModeSystemProxy && req.Mode != model.ModeLocalProxy && req.Mode != model.ModeTun {
		req.Mode = model.ModeLocalProxy
	}
	proxyPort := xraywrap.ResolveProxyPort(req)
	allowLan := xraywrap.ResolveAllowLan(req)
	req.HttpPort = proxyPort
	req.SocksPort = proxyPort
	if req.TunName == "" {
		req.TunName = "chori0"
	}
	dnsServer := xraywrap.SanitizeTunnelDNSServer(req.DNSServer)
	req.DNSServer = dnsServer
	if req.Routing == nil {
		d := xraywrap.DefaultIranDirectRoutingConfig()
		req.Routing = &d
	}
	routingKey := xraywrap.RoutingConfigHash(req.Routing) + ":" + fmt.Sprintf("%v", req.Mode == model.ModeTun)
	if req.SelectedApps != nil {
		routingKey += fmt.Sprintf(":%q", *req.SelectedApps)
	}

	var mainNode model.ConfigNode
	if !req.Direct {
		var err error
		if mainNode, err = parseExit(req.MainConfigURI); err != nil {
			return e.Status(), err
		}
	}

	// A route, or one proxy mode for the other, can change while the port stays
	// open. The routing key keeps a VPN and a proxy mode apart.
	canHotSwapLocked := func() bool {
		return e.xrayInst != nil &&
			(e.status.Connected || (e.status.KillSwitchLocked && e.hasSwappableSlotsLocked())) &&
			// A fresh Android VpnService descriptor needs a new inbound even
			// when Android recycles the same descriptor number.
			req.TunFD == 0 &&
			e.status.HttpPort == proxyPort &&
			e.status.AllowLan == allowLan &&
			e.activeTunName == req.TunName &&
			e.activeDNS == dnsServer &&
			e.activeRoutingHash == routingKey
	}
	fdMgr, _ := e.tunMgr.(tun.SessionFDManager)
	missingFD := req.Mode == model.ModeTun && req.TunFD == 0 && fdMgr != nil && fdMgr.NeedsSessionFD()
	if missingFD {
		e.mu.Lock()
		swappable, st := canHotSwapLocked(), e.status
		e.mu.Unlock()
		if !swappable {
			return st, errNeedsSessionFD
		}
	}

	if w, ok := e.tunMgr.(tun.NetworkWaiter); ok && req.Mode == model.ModeTun && !e.hasTunnel() {
		if err := w.WaitForNetwork(ctx); err != nil {
			return e.Status(), err
		}
	}

	if req.ChainID == torID {
		if err := e.prepareTor(ctx, &req); err != nil {
			return e.Status(), err
		}
	}

	if req.ChainID == warpID {
		var err error
		if nextWarp, err = e.prepareWarp(ctx, &req); err != nil {
			return e.startFailed(req, e.warp.client == nil, err)
		}
	}
	if req.ChainID == psiphonID {
		e.endRouteTest()
		var err error
		if nextPsiphon, err = e.psiphon.prepare(ctx, &req, mainNode); err != nil {
			return e.startFailed(req, e.psiphon.client == nil, err)
		}
	}
	if req.ChainID == vpnGateID {
		e.endRouteTest()
		var err error
		if nextVPNGate, err = e.vpnGate.prepare(ctx, e.directDial, &req, mainNode); err != nil {
			return e.Status(), err
		}
	}

	// Linux runs this check in the desktop user's daemon, before handing
	// the connection to the separately privileged tunnel service.
	if (runtime.GOOS == "windows" || runtime.GOOS == "darwin") && req.Mode == model.ModeTun {
		if err := e.disableProxyForVPN(); err != nil {
			return e.Status(), err
		}
	}

	// Pre-resolve hop address before acquiring e.mu or bringing up VPN / hot-swapping to avoid DNS loops and lock contention.
	hopIP := req.Hop.Address
	if net.ParseIP(req.Hop.Address) == nil && req.Hop.Address != "" {
		rCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		hopIP = xraywrap.ResolveIPv4Resilient(
			rCtx,
			req.Hop.Address,
			e.tunMgr.PhysicalInterfaceIndex(),
			e.tunMgr.DirectSocketMark(),
		)
		cancel()
		// The system resolver is blocked while a VPN reconnects.
		if hopIP == "" {
			hopIP = e.hopIPs[req.Hop.Address]
		} else {
			e.hopIPs[req.Hop.Address] = hopIP
		}
	}
	if err := ctx.Err(); err != nil {
		return e.Status(), err
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.lastProxyPort = proxyPort
	if s, ok := e.tunMgr.(tun.AppSelector); ok && req.Mode == model.ModeTun {
		s.SelectApps(req.SelectedApps)
	}

	if canHotSwapLocked() {
		return e.hotSwapModeAndOutboundsLocked(req, mainNode, hopIP, proxyPort, allowLan)
	}
	// The session can drop while a WARP or Psiphon route starts above.
	if missingFD {
		return e.status, errNeedsSessionFD
	}

	// If switching to a different port while already connected, verify the target port
	// before tearing down the existing tunnel.
	if e.xrayInst != nil && e.status.HttpPort != proxyPort {
		if err := checkPortAvailable(proxyPort, allowLan); err != nil {
			return e.status, err
		}
	}

	wasActiveSession := e.status.Connected || e.status.KillSwitchLocked
	prevMode := e.status.Mode
	prevPort := e.status.HttpPort
	if prevPort <= 0 {
		prevPort = proxyPort
	}
	prevAllowLan := e.status.AllowLan

	_, isUserspaceCapture := e.tunMgr.(tun.UserspaceCaptureManager)
	keepCard := e.xrayInst != nil &&
		prevMode == model.ModeTun &&
		req.Mode == model.ModeTun &&
		isUserspaceCapture

	if e.xrayInst != nil {
		if keepCard {
			if e.stopStat != nil {
				close(e.stopStat)
				e.stopStat = nil
			}
			// Reset active TCP/UDP sockets BEFORE closing old Xray so gVisor emits
			// RST / ICMP Port Unreachable before DispatchLink teardown clears flow maps.
			if na, ok := e.tunMgr.(tun.UserspaceCaptureManager); ok {
				na.ResetActiveConnections()
			}
			ohm, _ := e.xrayInst.GetFeature(outbound.ManagerType()).(outbound.Manager)
			_ = xraywrap.CloseInstance(e.xrayInst)
			if ohm != nil {
				xraywrap.UnbindTunnelSystemDialer(ohm)
			}
			e.xrayInst = nil
			e.activeSockMark = 0
			e.activeBindIface = ""
			e.activeDNS = ""
			e.activeTunName = ""
			e.activeRoutingHash = ""
		} else {
			// Preserve the OS system proxy across restarts when staying in ModeSystemProxy
			// so Windows/apps never observe a ProxyEnable=0 flash and leak to direct IP.
			clearSysProxy := prevMode == model.ModeSystemProxy && req.Mode != model.ModeSystemProxy
			e.disconnectLocked(clearSysProxy, true)
		}
		if prevPort == proxyPort {
			_ = waitForPortAvailable(proxyPort, allowLan, 1500*time.Millisecond)
		}
	}

	setFailureStatus := func(err error) (model.EngineStatus, error) {
		leavingVPN := prevMode == model.ModeTun && req.Mode != model.ModeTun
		var stuck error
		if leavingVPN || req.Mode == model.ModeTun && !(wasActiveSession && prevMode == model.ModeTun) {
			// Only a VPN that was up and is still wanted keeps apps blocked.
			stuck = e.releaseAppsLocked()
		}
		if wasActiveSession && !leavingVPN {
			e.enterAppKillSwitchLocked(
				prevMode,
				prevPort,
				prevAllowLan,
				fmt.Sprintf("Tunnel reconnect failed (%v), app proxy traffic blocked to prevent direct leaks", err),
			)
		} else {
			e.status.Connected = false
			e.status.ConnectedAtMs = 0
			e.status.KillSwitchActive = false
			e.status.KillSwitchLocked = false
			e.status.Error = err.Error()
		}
		if stuck != nil {
			e.showBlockLocked(stuck.Error())
		}
		st := e.status
		e.broadcast(model.EventEnvelope{Type: "status", Payload: st})
		return st, err
	}

	if err := checkPortAvailable(proxyPort, allowLan); err != nil {
		return setFailureStatus(err)
	}

	var sockMark int32
	var bindIface string
	if req.Mode == model.ModeTun && !keepCard {
		var err error
		sockMark, bindIface, err = e.tunMgr.PrepareBeforeStart(req.TunName, req.TunFD)
		if err != nil {
			return setFailureStatus(err)
		}
	}

	e.geoMgr.ConfigureXrayAssetEnv()
	built := req
	if req.Mode == model.ModeTun {
		var err error
		if built.Routing, err = tunnelRules(req.Routing); err != nil {
			return setFailureStatus(err)
		}
	}
	cfgBytes, err := xraywrap.BuildRuntimeConfigJSONWithGeo(built, mainNode, hopIP, sockMark, bindIface, e.geoMgr)
	if err != nil {
		return setFailureStatus(err)
	}

	coreCfg, err := xraywrap.LoadConfig(cfgBytes)
	if err != nil {
		return setFailureStatus(fmt.Errorf("load xray config: %w", err))
	}
	inst, err := xraywrap.NewCoreWithSharedDialer(coreCfg)
	if err != nil {
		return setFailureStatus(fmt.Errorf("create xray instance: %w", err))
	}
	if ohm, ok := inst.GetFeature(outbound.ManagerType()).(outbound.Manager); ok && ohm != nil {
		if req.Direct && req.Hop.Fragment != nil && strings.EqualFold(req.Hop.Fragment.Layer, "tls") {
			if hopH := ohm.GetHandler("hop"); hopH != nil {
				wrapped, err := xraywrap.WrapFragmentHop(hopH, req.Hop)
				if err != nil {
					_ = xraywrap.CloseInstance(inst)
					return setFailureStatus(fmt.Errorf("invalid fragment hop: %w", err))
				}
				_ = ohm.RemoveHandler(context.Background(), "hop")
				_ = ohm.AddHandler(context.Background(), wrapped)
			}
		}
		wrapInstalledOutbounds(inst, ohm, "proxy", "hop", "direct")
		dc, _ := inst.GetFeature(dns.ClientType()).(dns.Client)
		xraywrap.BindTunnelSystemDialer(dc, ohm)
	}
	if req.Mode == model.ModeTun {
		xraywrap.IdentifyPrograms(inst, built.Routing)
	}
	if err := inst.Start(); err != nil {
		_ = xraywrap.CloseInstance(inst)
		if ohm, ok := inst.GetFeature(outbound.ManagerType()).(outbound.Manager); ok && ohm != nil {
			xraywrap.UnbindTunnelSystemDialer(ohm)
		}
		friendlyErr := normalizeBindError(err, proxyPort)
		return setFailureStatus(friendlyErr)
	}

	if req.Mode == model.ModeTun {
		_ = e.sysProxy.Clear()
		e.clearSystemProxyForPortLocked(proxyPort)
		if na, ok := e.tunMgr.(tun.UserspaceCaptureManager); ok {
			var attachErr error
			if keepCard {
				attachErr = na.SwapCore(inst)
			} else {
				attachErr = na.AttachCore(inst)
			}
			if attachErr != nil {
				_ = xraywrap.CloseInstance(inst)
				if ohm, ok := inst.GetFeature(outbound.ManagerType()).(outbound.Manager); ok && ohm != nil {
					xraywrap.UnbindTunnelSystemDialer(ohm)
				}
				return setFailureStatus(fmt.Errorf("start VPN: %w", attachErr))
			}
		}
		err = e.tunMgr.ConfigureAfterStart(req.TunName, hopIP, req.DNSServer)
		if err == nil && runtime.GOOS == "android" {
			if probeErr := checkVPNStartup(proxyPort); probeErr != nil {
				err = fmt.Errorf("local VPN listener unavailable: %w", probeErr)
			}
		}
		if err != nil {
			_ = xraywrap.CloseInstance(inst)
			if ohm, ok := inst.GetFeature(outbound.ManagerType()).(outbound.Manager); ok && ohm != nil {
				xraywrap.UnbindTunnelSystemDialer(ohm)
			}
			return setFailureStatus(fmt.Errorf("start VPN: %w", err))
		}
	} else if req.Mode == model.ModeSystemProxy {
		if err := e.sysProxy.Set(proxyPort, proxyPort); err != nil {
			_ = xraywrap.CloseInstance(inst)
			if ohm, ok := inst.GetFeature(outbound.ManagerType()).(outbound.Manager); ok && ohm != nil {
				xraywrap.UnbindTunnelSystemDialer(ohm)
			}
			_ = e.sysProxy.Clear()
			return setFailureStatus(fmt.Errorf("set system proxy: %w", err))
		}
	} else {
		if prevMode == model.ModeSystemProxy {
			_ = e.sysProxy.Clear()
		}
		e.clearSystemProxyForPortLocked(proxyPort)
	}
	if prevMode == model.ModeTun && req.Mode != model.ModeTun {
		if err := e.releaseAppsLocked(); err != nil {
			_ = xraywrap.CloseInstance(inst)
			if ohm, ok := inst.GetFeature(outbound.ManagerType()).(outbound.Manager); ok && ohm != nil {
				xraywrap.UnbindTunnelSystemDialer(ohm)
			}
			if req.Mode == model.ModeSystemProxy {
				_ = e.sysProxy.Clear()
			}
			return setFailureStatus(err)
		}
	}

	activeLabel := req.Hop.Remark
	if activeLabel == "" {
		activeLabel = req.Hop.Address
	}

	e.xrayInst = inst
	e.routeSeq++
	e.tunnelDropped = false
	e.activeSockMark = sockMark
	e.activeBindIface = bindIface
	e.activeDNS = dnsServer
	e.activeTunName = req.TunName
	e.activeRoutingHash = routingKey
	e.status = model.EngineStatus{
		Connected:        true,
		ConnectedAtMs:    time.Now().UnixMilli(),
		Mode:             req.Mode,
		ActiveChainID:    req.ChainID,
		TorResult:        req.TorResult,
		WarpRoute:        req.WarpRoute,
		ActiveLabel:      activeLabel,
		ActiveHopAddr:    fmt.Sprintf("%s:%d", req.Hop.Address, req.Hop.Port),
		SocksPort:        proxyPort,
		HttpPort:         proxyPort,
		AllowLan:         allowLan,
		DNSThroughProxy:  true,
		KillSwitchActive: true,
		KillSwitchLocked: false,
		IsElevated:       e.tunMgr.IsElevated(),
		Platform:         runtime.GOOS,
	}

	e.startStatsLoopLocked()
	st := e.status
	e.broadcast(model.EventEnvelope{Type: "status", Payload: st})
	if e.geoMgr.ShouldAutoUpdate(time.Now()) && e.geoCtx.Err() == nil {
		e.geoWG.Add(1)
		go func() {
			defer e.geoWG.Done()
			ctx, cancel := context.WithTimeout(e.geoCtx, 2*time.Minute)
			defer cancel()
			_, _ = e.UpdateGeoData(ctx)
		}()
	}
	return st, nil
}

// hasTunnel reports whether a VPN session is up or still holds its place.
func (e *Engine) hasTunnel() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.xrayInst != nil && e.status.Mode == model.ModeTun
}

// startFailed ends a connect whose WARP or Psiphon did not start. With gone,
// the old one had to stop first, and a connection that ran over it is over.
func (e *Engine) startFailed(req model.ConnectRequest, gone bool, err error) (model.EngineStatus, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !gone || !e.status.Connected || e.status.ActiveChainID != req.ChainID {
		return e.status, err
	}
	if e.status.Mode == model.ModeTun && req.Mode != model.ModeTun {
		e.disconnectLocked(true, false)
		if e.status.Error == "" {
			e.status.Error = err.Error()
		}
		e.broadcast(model.EventEnvelope{Type: "status", Payload: e.status})
		return e.status, err
	}
	e.enterAppKillSwitchLocked(e.status.Mode, e.status.HttpPort, e.status.AllowLan,
		fmt.Sprintf("Tunnel reconnect failed (%v), app proxy traffic blocked to prevent direct leaks", err))
	return e.status, err
}

func (e *Engine) hotSwapModeAndOutboundsLocked(req model.ConnectRequest, mainNode model.ConfigNode, hopIP string, proxyPort int, allowLan bool) (model.EngineStatus, error) {
	prevMode := e.status.Mode
	st, err := e.hotSwapOutboundsLocked(req, mainNode, hopIP)
	if err != nil {
		return st, err
	}

	if prevMode != req.Mode {
		if req.Mode == model.ModeSystemProxy {
			if err := e.sysProxy.Set(proxyPort, proxyPort); err != nil {
				_ = e.sysProxy.Clear()
				e.enterAppKillSwitchLocked(prevMode, proxyPort, allowLan, fmt.Sprintf("Failed to set system proxy (%v), app proxy traffic blocked to prevent direct leaks", err))
				return e.status, fmt.Errorf("set system proxy: %w", err)
			}
		} else {
			_ = e.sysProxy.Clear()
			e.clearSystemProxyForPortLocked(proxyPort)
		}

		e.status.Mode = req.Mode
		st = e.status
		e.broadcast(model.EventEnvelope{Type: "status", Payload: st})
	} else if req.Mode != model.ModeSystemProxy {
		e.clearSystemProxyForPortLocked(proxyPort)
	}
	return st, nil
}

func (e *Engine) hasSwappableSlotsLocked() bool {
	if e.xrayInst == nil {
		return false
	}
	ohm, ok := e.xrayInst.GetFeature(outbound.ManagerType()).(outbound.Manager)
	if !ok || ohm == nil {
		return false
	}
	_, hasProxy := ohm.GetHandler("proxy").(*swappableOutboundHandler)
	_, hasHop := ohm.GetHandler("hop").(*swappableOutboundHandler)
	return hasProxy && hasHop
}

func (e *Engine) hotSwapOutboundsLocked(req model.ConnectRequest, mainNode model.ConfigNode, hopIP string) (model.EngineStatus, error) {
	var hopHandler outbound.Handler
	var proxyDetour *conf.OutboundDetourConfig
	var err error
	if req.Direct && req.Hop.Fragment != nil {
		hopDetour, err := xraywrap.BuildFragmentFreedomOutbound("hop", req.Hop.Fragment, e.activeSockMark, e.activeBindIface)
		if err != nil {
			return e.status, fmt.Errorf("invalid fragment hop: %w", err)
		}
		rawHopHandler, err := buildRawOutbound(e.xrayInst, hopDetour)
		if err != nil {
			return e.status, fmt.Errorf("build fragment hop outbound: %w", err)
		}
		wrappedHop, err := xraywrap.WrapFragmentHop(rawHopHandler, req.Hop)
		if err != nil {
			_ = rawHopHandler.Close()
			return e.status, fmt.Errorf("invalid fragment hop: %w", err)
		}
		hopHandler = newClosingOutboundHandler(wrappedHop)
		proxyDetour, err = xraywrap.BuildOutboundDetour(xraywrap.ExitNode(req, mainNode), "proxy", "hop", hopIP, 0, "")
		if err != nil {
			_ = hopHandler.Close()
			return e.status, fmt.Errorf("invalid fragment proxy node: %w", err)
		}
	} else if req.Direct {
		hopHandler, err = buildBlackholeOutboundWithTag(e.xrayInst, "hop")
		if err != nil {
			return e.status, fmt.Errorf("build placeholder hop outbound: %w", err)
		}
		proxyDetour, err = xraywrap.BuildOutboundDetour(xraywrap.ExitNode(req, mainNode), "proxy", "", hopIP, e.activeSockMark, e.activeBindIface)
		if err != nil {
			_ = hopHandler.Close()
			return e.status, fmt.Errorf("invalid CDN node: %w", err)
		}
	} else {
		hopDetour, err := xraywrap.BuildOutboundDetour(req.Hop, "hop", "", hopIP, e.activeSockMark, e.activeBindIface)
		if err != nil {
			return e.status, fmt.Errorf("invalid hop node: %w", err)
		}
		hopHandler, err = buildWrappedOutbound(e.xrayInst, hopDetour)
		if err != nil {
			return e.status, fmt.Errorf("build hop outbound: %w", err)
		}
		proxyDetour, err = xraywrap.BuildOutboundDetour(xraywrap.ExitNode(req, mainNode), "proxy", "hop", "", 0, "")
		if err != nil {
			_ = hopHandler.Close()
			return e.status, fmt.Errorf("invalid main config: %w", err)
		}
	}
	proxyHandler, err := buildWrappedOutbound(e.xrayInst, proxyDetour)
	if err != nil {
		_ = hopHandler.Close()
		return e.status, fmt.Errorf("build main outbound: %w", err)
	}

	ohmFeat := e.xrayInst.GetFeature(outbound.ManagerType())
	ohm, ok := ohmFeat.(outbound.Manager)
	if !ok || ohm == nil {
		_ = proxyHandler.Close()
		_ = hopHandler.Close()
		return e.status, fmt.Errorf("outbound manager unavailable")
	}

	hopSlot, okHop := ohm.GetHandler("hop").(*swappableOutboundHandler)
	proxySlot, okProxy := ohm.GetHandler("proxy").(*swappableOutboundHandler)
	if !okHop || !okProxy || hopSlot == nil || proxySlot == nil {
		_ = proxyHandler.Close()
		_ = hopHandler.Close()
		return e.status, fmt.Errorf("swappable outbound slots unavailable")
	}

	// Start both replacement handlers before mutating the live slots so any failure
	// leaves the active tunnel completely undisturbed.
	if err := hopHandler.Start(); err != nil {
		_ = proxyHandler.Close()
		_ = hopHandler.Close()
		return e.status, fmt.Errorf("start hop outbound: %w", err)
	}
	if err := proxyHandler.Start(); err != nil {
		_ = proxyHandler.Close()
		_ = hopHandler.Close()
		return e.status, fmt.Errorf("start main outbound: %w", err)
	}

	if req.Mode == model.ModeTun {
		if err := e.tunMgr.UpdateHopRoute(hopIP); err != nil {
			_ = proxyHandler.Close()
			_ = hopHandler.Close()
			return e.status, fmt.Errorf("update TUN hop route: %w", err)
		}
	}

	// Atomically swap "hop" then "proxy" in-place without ever removing either tag from
	// outbound.Manager, eliminating any dispatch/dialerProxy lookup gap.
	oldHop, ok := hopSlot.Swap(hopHandler)
	if !ok {
		_ = proxyHandler.Close()
		_ = hopHandler.Close()
		return e.status, fmt.Errorf("hop outbound slot closed")
	}
	oldProxy, ok := proxySlot.Swap(proxyHandler)
	if !ok {
		hopSlot.Swap(oldHop)
		_ = proxyHandler.Close()
		_ = hopHandler.Close()
		return e.status, fmt.Errorf("proxy outbound slot closed")
	}

	dc, _ := e.xrayInst.GetFeature(dns.ClientType()).(dns.Client)
	xraywrap.BindTunnelSystemDialer(dc, ohm)

	if oldProxy != nil {
		_ = oldProxy.Close()
	}
	if oldHop != nil {
		_ = oldHop.Close()
	}

	activeLabel := req.Hop.Remark
	if activeLabel == "" {
		activeLabel = req.Hop.Address
	}

	if !e.status.Connected {
		e.status.ConnectedAtMs = time.Now().UnixMilli()
	}
	e.routeSeq++
	e.status.Trouble = ""
	e.status.Connected = true
	e.status.ActiveChainID = req.ChainID
	e.status.TorResult = req.TorResult
	e.status.WarpRoute = req.WarpRoute
	e.status.ActiveLabel = activeLabel
	e.status.ActiveHopAddr = fmt.Sprintf("%s:%d", req.Hop.Address, req.Hop.Port)
	e.status.DNSThroughProxy = true
	e.status.KillSwitchActive = true
	e.status.KillSwitchLocked = false
	e.status.SelectedAppsOnly = false
	e.status.Error = ""
	if e.stopStat == nil {
		e.startStatsLoopLocked()
	}
	st := e.status
	e.broadcast(model.EventEnvelope{Type: "status", Payload: st})
	return st, nil
}

// swappableOutboundHandler keeps a fixed tag registered in Xray's outbound.Manager
// while allowing atomic, zero-gap replacement of the underlying outbound handler.
type swappableOutboundHandler struct {
	tag    string
	conns  atomic.Uint64 // connections apps opened through it
	tcp    atomic.Uint64 // those of them over TCP
	mu     sync.RWMutex
	closed bool
	inner  outbound.Handler
}

func newSwappableOutboundHandler(tag string, inner outbound.Handler) *swappableOutboundHandler {
	return &swappableOutboundHandler{
		tag:   tag,
		inner: inner,
	}
}

func (s *swappableOutboundHandler) Start() error {
	s.mu.RLock()
	inner := s.inner
	closed := s.closed
	s.mu.RUnlock()
	if closed || inner == nil {
		return nil
	}
	return inner.Start()
}

func (s *swappableOutboundHandler) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	inner := s.inner
	s.inner = nil
	s.mu.Unlock()
	if inner != nil {
		return inner.Close()
	}
	return nil
}

func (s *swappableOutboundHandler) Tag() string {
	return s.tag
}

func (s *swappableOutboundHandler) Dispatch(ctx context.Context, link *transport.Link) {
	if ctx.Value(ownRequest{}) == nil {
		s.conns.Add(1)
		if isTCP(ctx) {
			s.tcp.Add(1)
		}
	}
	s.mu.RLock()
	inner := s.inner
	closed := s.closed
	s.mu.RUnlock()
	if closed || inner == nil {
		if link != nil {
			common.Interrupt(link.Reader)
			common.Close(link.Writer)
		}
		return
	}
	inner.Dispatch(ctx, link)
}

func (s *swappableOutboundHandler) SenderSettings() *serial.TypedMessage {
	s.mu.RLock()
	inner := s.inner
	s.mu.RUnlock()
	if inner == nil {
		return nil
	}
	return inner.SenderSettings()
}

func (s *swappableOutboundHandler) ProxySettings() *serial.TypedMessage {
	s.mu.RLock()
	inner := s.inner
	s.mu.RUnlock()
	if inner == nil {
		return nil
	}
	return inner.ProxySettings()
}

func (s *swappableOutboundHandler) GetOutbound() proxy.Outbound {
	s.mu.RLock()
	inner := s.inner
	s.mu.RUnlock()
	if goh, ok := inner.(proxy.GetOutbound); ok {
		return goh.GetOutbound()
	}
	return nil
}

func (s *swappableOutboundHandler) Swap(next outbound.Handler) (outbound.Handler, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, false
	}
	old := s.inner
	s.inner = next
	return old, true
}

type trackedDispatch struct {
	cancel context.CancelFunc
	link   *transport.Link
}

// closingOutboundHandler wraps an outbound.Handler so Close() actively interrupts
// all in-flight streams and pooled tunnels routed through the previous bridge.
type closingOutboundHandler struct {
	inner  outbound.Handler
	gate   *dialGate
	mu     sync.Mutex
	closed bool
	seq    uint64
	active map[uint64]trackedDispatch
}

func newClosingOutboundHandler(inner outbound.Handler) *closingOutboundHandler {
	return &closingOutboundHandler{
		inner:  inner,
		active: make(map[uint64]trackedDispatch),
	}
}

func (h *closingOutboundHandler) Start() error {
	return h.inner.Start()
}

func (h *closingOutboundHandler) Close() error {
	h.mu.Lock()
	var entries []trackedDispatch
	if !h.closed {
		h.closed = true
		if len(h.active) > 0 {
			entries = make([]trackedDispatch, 0, len(h.active))
			for _, e := range h.active {
				entries = append(entries, e)
			}
			clear(h.active)
		}
	}
	h.mu.Unlock()

	for _, e := range entries {
		e.cancel()
		if e.link != nil {
			common.Interrupt(e.link.Reader)
			common.Interrupt(e.link.Writer)
		}
	}
	return h.inner.Close()
}

func (h *closingOutboundHandler) Tag() string {
	return h.inner.Tag()
}

func (h *closingOutboundHandler) Dispatch(ctx context.Context, link *transport.Link) {
	connCtx, cancel := context.WithCancel(ctx)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		cancel()
		if link != nil {
			common.Interrupt(link.Reader)
			common.Interrupt(link.Writer)
		}
		return
	}
	h.seq++
	id := h.seq
	h.active[id] = trackedDispatch{cancel: cancel, link: link}
	h.mu.Unlock()

	defer func() {
		cancel()
		h.mu.Lock()
		delete(h.active, id)
		h.mu.Unlock()
	}()

	if h.gate != nil {
		h.gate.dispatch(connCtx, link, h.inner.Dispatch)
		return
	}
	h.inner.Dispatch(connCtx, link)
}

// newGatedOutboundHandler is newClosingOutboundHandler with the setup limit
// for the "proxy" outbound, the one that opens a handshake per connection.
func newGatedOutboundHandler(tag string, inner outbound.Handler) *closingOutboundHandler {
	h := newClosingOutboundHandler(inner)
	if tag == "proxy" {
		h.gate = newDialGate()
	}
	return h
}

func (h *closingOutboundHandler) SenderSettings() *serial.TypedMessage {
	return h.inner.SenderSettings()
}

func (h *closingOutboundHandler) ProxySettings() *serial.TypedMessage {
	return h.inner.ProxySettings()
}

func (h *closingOutboundHandler) GetOutbound() proxy.Outbound {
	if goh, ok := h.inner.(proxy.GetOutbound); ok {
		return goh.GetOutbound()
	}
	return nil
}

func wrapInstalledOutbounds(inst *core.Instance, ohm outbound.Manager, tags ...string) {
	for _, tag := range tags {
		h := ohm.GetHandler(tag)
		if h == nil {
			continue
		}
		if _, already := h.(*swappableOutboundHandler); already {
			continue
		}
		_ = ohm.RemoveHandler(context.Background(), tag)
		isolated := xraywrap.WrapIsolatedTunnelOutbound(inst, h)
		_ = ohm.AddHandler(context.Background(), newSwappableOutboundHandler(tag, newGatedOutboundHandler(tag, isolated)))
	}
}

func buildRawOutbound(inst *core.Instance, detour *conf.OutboundDetourConfig) (outbound.Handler, error) {
	built, err := xraywrap.BuildOutbound(detour)
	if err != nil {
		return nil, err
	}
	raw, err := core.CreateObject(inst, built)
	if err != nil {
		return nil, err
	}
	h, ok := raw.(outbound.Handler)
	if !ok {
		return nil, fmt.Errorf("created object is not an outbound.Handler")
	}
	return h, nil
}

func buildWrappedOutbound(inst *core.Instance, detour *conf.OutboundDetourConfig) (outbound.Handler, error) {
	h, err := buildRawOutbound(inst, detour)
	if err != nil {
		return nil, err
	}
	return newGatedOutboundHandler(detour.Tag, xraywrap.WrapIsolatedTunnelOutbound(inst, h)), nil
}

func (e *Engine) IsPortAvailable(port int, allowLan bool) bool {
	return checkPortAvailable(port, allowLan) == nil
}

func (e *Engine) FreePort(req model.PortFreeRequest) model.PortFreeResult {
	return portproc.FreePort(req, e.IsPortAvailable)
}

func waitForPortAvailable(port int, allowLan bool, maxWait time.Duration) error {
	deadline := time.Now().Add(maxWait)
	for {
		err := checkPortAvailable(port, allowLan)
		if err == nil || time.Now().After(deadline) {
			return err
		}
		time.Sleep(40 * time.Millisecond)
	}
}

func checkPortAvailable(port int, allowLan bool) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("port %d is out of range (1-65535)", port)
	}
	addrs := []string{fmt.Sprintf("127.0.0.1:%d", port)}
	if allowLan {
		addrs = append(addrs, fmt.Sprintf("0.0.0.0:%d", port))
	}
	for _, addr := range addrs {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return fmt.Errorf("port %d can't be used because it is already in use", port)
		}
		_ = ln.Close()
	}
	return nil
}

func normalizeBindError(err error, port int) error {
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "address already in use") ||
		strings.Contains(lower, "only one usage of each socket address") {
		return fmt.Errorf("port %d can't be used because it is already in use", port)
	}
	return fmt.Errorf("start xray instance: %w", err)
}

func (e *Engine) clearSystemProxyForPortLocked(proxyPort int) {
	if r, ok := e.sysProxy.(sysproxy.Reconciler); ok {
		_ = r.ReconcileStartup(false, proxyPort)
	}
}

// SetPreDisconnectHook registers f to run at the start of every user-requested
// Disconnect, before the tunnel is torn down. It must be set before serving.
func (e *Engine) SetPreDisconnectHook(f func()) {
	e.preDisconnect = f
}

func (e *Engine) Disconnect() model.EngineStatus {
	if e.preDisconnect != nil {
		e.preDisconnect()
	}
	return e.disconnect()
}

func (e *Engine) disconnect() model.EngineStatus {
	e.StopTorScan()
	e.CancelStart()
	e.connectMu.Lock()
	defer e.connectMu.Unlock()
	return e.endSession(0, false)
}

// endSession stops the connection and then the clients it ran over. The caller
// holds connectMu. A client that is moving to another server needs mu before
// it can stop, so mu must be free by then.
func (e *Engine) endSession(proxyPort int, keepBlock bool) model.EngineStatus {
	e.mu.Lock()
	if proxyPort < 1 || proxyPort > 65535 {
		if proxyPort = e.status.HttpPort; proxyPort <= 0 {
			proxyPort = e.lastProxyPort
		}
	}
	e.disconnectLocked(true, keepBlock)
	e.tunnelDropped = false
	e.clearSystemProxyForPortLocked(proxyPort)
	st := e.status
	e.broadcast(model.EventEnvelope{Type: "status", Payload: st})
	e.mu.Unlock()

	e.stopTor()
	e.warp.stop()
	e.psiphon.stop()
	e.vpnGate.stop()
	return st
}

// DisableProxyForVPN runs in the desktop user's session.
func (e *Engine) DisableProxyForVPN() error {
	e.connectMu.Lock()
	defer e.connectMu.Unlock()
	return e.disableProxyForVPN()
}

func (e *Engine) disableProxyForVPN() error {
	if desktop, ok := e.sysProxy.(interface{ DisableForVPN() error }); ok {
		if err := desktop.DisableForVPN(); err != nil {
			return fmt.Errorf("disable system proxy before VPN: %w", err)
		}
	}
	return nil
}

// ReconcileStartupProxy cleans up any orphaned OS system proxy left from an
// unclean exit, or re-applies Chori's system proxy when starting in System Proxy mode.
func (e *Engine) ReconcileStartupProxy(expectSystemProxy bool, proxyPort int) error {
	e.connectMu.Lock()
	defer e.connectMu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if proxyPort >= 1 && proxyPort <= 65535 {
		e.lastProxyPort = proxyPort
	}
	if e.status.Connected && (expectSystemProxy || e.status.Mode == model.ModeSystemProxy) {
		return nil
	}
	if r, ok := e.sysProxy.(sysproxy.Reconciler); ok {
		return r.ReconcileStartup(expectSystemProxy, proxyPort)
	}
	return nil
}

// disconnectLocked stops the running core. With keepBlock, a VPN session leaves
// other apps blocked instead of giving them their direct network back.
func (e *Engine) disconnectLocked(clearSysProxy, keepBlock bool) {
	if e.stopStat != nil {
		close(e.stopStat)
		e.stopStat = nil
	}
	var stuck error
	if e.status.Mode == model.ModeTun {
		if !keepBlock {
			stuck = e.releaseAppsLocked()
		} else if err := e.tunMgr.Block(); err != nil {
			xraywrap.LogInfo(fmt.Sprintf("Blocking traffic: %v", err))
		}
	}
	if clearSysProxy && e.status.Mode == model.ModeSystemProxy {
		_ = e.sysProxy.Clear()
	}
	if e.xrayInst != nil {
		ohm, _ := e.xrayInst.GetFeature(outbound.ManagerType()).(outbound.Manager)
		_ = xraywrap.CloseInstance(e.xrayInst)
		if ohm != nil {
			xraywrap.UnbindTunnelSystemDialer(ohm)
		}
		e.xrayInst = nil
	}
	e.activeSockMark = 0
	e.activeBindIface = ""
	e.activeDNS = ""
	e.activeTunName = ""
	e.activeRoutingHash = ""
	e.status = model.EngineStatus{
		Connected:        false,
		KillSwitchActive: false,
		KillSwitchLocked: false,
		IsElevated:       e.tunMgr.IsElevated(),
		Platform:         runtime.GOOS,
	}
	if stuck != nil {
		e.showBlockLocked(stuck.Error())
	}
}

func buildBlackholeOutbound(inst *core.Instance) (outbound.Handler, error) {
	return buildBlackholeOutboundWithTag(inst, "proxy")
}

func buildBlackholeOutboundWithTag(inst *core.Instance, tag string) (outbound.Handler, error) {
	var detour conf.OutboundDetourConfig
	raw, err := json.Marshal(map[string]string{
		"tag":      tag,
		"protocol": "blackhole",
	})
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &detour); err != nil {
		return nil, err
	}
	return buildWrappedOutbound(inst, &detour)
}

// enterAppKillSwitchLocked blocks traffic until the next connect or disconnect:
// everything in VPN mode, and only what uses chori's proxy in the other modes.
func (e *Engine) enterAppKillSwitchLocked(prevMode model.TunnelMode, proxyPort int, allowLan bool, reason string) {
	if e.stopStat != nil {
		close(e.stopStat)
		e.stopStat = nil
	}
	if proxyPort < 1 || proxyPort > 65535 {
		proxyPort = 2020
	}
	e.lastProxyPort = proxyPort

	// For proxy-only modes on a live swappable instance, swap "proxy" to blackhole
	// in-place so the local listener on proxyPort stays open with zero ECONNREFUSED gap.
	if prevMode != model.ModeTun &&
		e.xrayInst != nil &&
		e.status.HttpPort == proxyPort &&
		e.status.AllowLan == allowLan &&
		e.hasSwappableSlotsLocked() {
		if ohm, ok := e.xrayInst.GetFeature(outbound.ManagerType()).(outbound.Manager); ok && ohm != nil {
			if proxySlot, ok := ohm.GetHandler("proxy").(*swappableOutboundHandler); ok && proxySlot != nil {
				if bhHandler, err := buildBlackholeOutbound(e.xrayInst); err == nil {
					if err := bhHandler.Start(); err == nil {
						if oldProxy, swapped := proxySlot.Swap(bhHandler); swapped {
							if oldProxy != nil {
								_ = oldProxy.Close()
							}
							if hopSlot, ok := ohm.GetHandler("hop").(*swappableOutboundHandler); ok && hopSlot != nil {
								if oldHop, swappedHop := hopSlot.Swap(nil); swappedHop && oldHop != nil {
									_ = oldHop.Close()
								}
							}
							if prevMode == model.ModeSystemProxy {
								_ = e.sysProxy.Set(proxyPort, proxyPort)
							}
							e.status.Connected = false
							e.status.ConnectedAtMs = 0
							e.status.KillSwitchActive = true
							e.status.KillSwitchLocked = true
							e.status.Error = reason
							e.broadcast(model.EventEnvelope{Type: "status", Payload: e.status})
							return
						}
					}
					_ = bhHandler.Close()
				}
			}
		}
	}

	selectedOnly := false
	if prevMode == model.ModeTun {
		if err := e.tunMgr.Block(); err != nil {
			xraywrap.LogInfo(fmt.Sprintf("Blocking traffic: %v", err))
		}
		covered := "all traffic blocked"
		if selectedOnly = e.blocksSelectedOnly(); selectedOnly {
			covered = "your selected apps are blocked"
		}
		reason = strings.Replace(reason, "app proxy traffic blocked", covered, 1)
	}
	if e.xrayInst != nil {
		ohm, _ := e.xrayInst.GetFeature(outbound.ManagerType()).(outbound.Manager)
		_ = xraywrap.CloseInstance(e.xrayInst)
		if ohm != nil {
			xraywrap.UnbindTunnelSystemDialer(ohm)
		}
		e.xrayInst = nil
	}
	e.activeSockMark = 0
	e.activeBindIface = ""
	e.activeDNS = ""
	e.activeTunName = ""
	e.activeRoutingHash = ""

	var blackholeInst *core.Instance
	if cfgBytes, err := xraywrap.BuildKillSwitchConfigJSON(proxyPort, allowLan); err == nil {
		if coreCfg, err := core.LoadConfig("json", strings.NewReader(string(cfgBytes))); err == nil {
			if inst, err := xraywrap.NewCoreWithSharedDialer(coreCfg); err == nil {
				if err := inst.Start(); err == nil {
					blackholeInst = inst
				} else {
					_ = xraywrap.CloseInstance(inst)
				}
			}
		}
	}

	// The VPN block does not depend on the proxy port.
	if blackholeInst == nil && prevMode != model.ModeTun {
		if prevMode == model.ModeSystemProxy {
			_ = e.sysProxy.Clear()
		}
		e.status = model.EngineStatus{
			Connected:        false,
			KillSwitchActive: false,
			KillSwitchLocked: false,
			IsElevated:       e.tunMgr.IsElevated(),
			Platform:         runtime.GOOS,
			Error:            reason,
		}
		e.broadcast(model.EventEnvelope{Type: "status", Payload: e.status})
		return
	}

	if prevMode == model.ModeSystemProxy {
		_ = e.sysProxy.Set(proxyPort, proxyPort)
	}

	e.xrayInst = blackholeInst
	e.status = model.EngineStatus{
		Connected:        false,
		Mode:             prevMode,
		SocksPort:        proxyPort,
		HttpPort:         proxyPort,
		AllowLan:         allowLan,
		KillSwitchActive: true,
		KillSwitchLocked: true,
		SelectedAppsOnly: selectedOnly,
		IsElevated:       e.tunMgr.IsElevated(),
		Platform:         runtime.GOOS,
		Error:            reason,
	}
	e.broadcast(model.EventEnvelope{Type: "status", Payload: e.status})
}

// vpnDropped blocks traffic after inst lost its tunnel and starts the recovery.
func (e *Engine) vpnDropped(inst *core.Instance, cause error) {
	e.mu.Lock()
	if e.xrayInst != inst || !e.status.Connected || e.status.Mode != model.ModeTun {
		e.mu.Unlock()
		return
	}
	e.enterAppKillSwitchLocked(
		model.ModeTun,
		e.status.HttpPort,
		e.status.AllowLan,
		fmt.Sprintf("VPN tunnel interrupted (%v), app proxy traffic blocked to prevent direct leaks", cause),
	)
	e.tunnelDropped = true
	e.mu.Unlock()
	xraywrap.LogInfo(fmt.Sprintf("VPN dropped: %v", cause))
	e.startRecovery()
}

func (e *Engine) startRecovery() {
	if e.tunnelLost != nil {
		e.tunnelLost()
	} else {
		go e.recoverDropped()
	}
}

func (e *Engine) startStatsLoopLocked() {
	ch := make(chan struct{})
	e.stopStat = ch
	inst := e.xrayInst
	var lost <-chan error
	if w, ok := e.tunMgr.(interface {
		WatchLoss(stop <-chan struct{}) <-chan error
	}); ok && e.status.Mode == model.ModeTun {
		lost = w.WatchLoss(ch)
	}

	go func() {
		t := time.NewTicker(1 * time.Second)
		defer t.Stop()
		var prevUp, prevDown int64
		var prevBroadcastUp, prevBroadcastDown, prevBroadcastUpRate, prevBroadcastDownRate int64
		var prevBroadcastChainID string
		var hasBroadcast bool
		var unhealthyStreak int
		var prevBroadcastTrouble string
		var apps demand
		var watched atomic.Uint64 // the route that is being checked
		slot := proxySlot(inst)
		checkCtx, cancelCheck := context.WithCancel(context.Background())
		defer cancelCheck()
		counter := func(name string) int64 {
			if mgr, ok := inst.GetFeature(stats.ManagerType()).(stats.Manager); ok {
				if c := mgr.GetCounter(name); c != nil {
					return c.Value()
				}
			}
			return 0
		}
		received := func() int64 { return counter("outbound>>>proxy>>>traffic>>>downlink") }
		watch := func(now time.Time, route uint64, down int64) {
			if slot == nil {
				return
			}
			check, weak := apps.due(now, e.health, route, usage{slot.conns.Load(), slot.tcp.Load(), down})
			if !check || watched.Swap(route) == route {
				return
			}
			go func() {
				e.watchTrouble(checkCtx, inst, route, weak, received)
				watched.CompareAndSwap(route, 0)
			}()
		}
		prevAt := time.Now()
		maybeBroadcast := func(st model.EngineStatus) {
			if !hasBroadcast ||
				st.UplinkBytes != prevBroadcastUp ||
				st.DownlinkBytes != prevBroadcastDown ||
				st.UplinkBytesPerSec != prevBroadcastUpRate ||
				st.DownlinkBytesPerSec != prevBroadcastDownRate ||
				st.Trouble != prevBroadcastTrouble ||
				st.ActiveChainID != prevBroadcastChainID {
				hasBroadcast = true
				prevBroadcastUp = st.UplinkBytes
				prevBroadcastDown = st.DownlinkBytes
				prevBroadcastUpRate = st.UplinkBytesPerSec
				prevBroadcastDownRate = st.DownlinkBytesPerSec
				prevBroadcastChainID = st.ActiveChainID
				prevBroadcastTrouble = st.Trouble
				e.broadcast(model.EventEnvelope{Type: "status", Payload: st})
			}
		}
		for {
			select {
			case <-ch:
				return
			case err := <-lost:
				e.vpnDropped(inst, err)
				return
			case now := <-t.C:
				e.followWarp()
				up, down := counter("outbound>>>proxy>>>traffic>>>uplink"), received()
				elapsedSec := now.Sub(prevAt).Seconds()
				var upRate, downRate int64
				if elapsedSec > 0 {
					if deltaUp := up - prevUp; deltaUp > 0 {
						upRate = int64(float64(deltaUp) / elapsedSec)
					}
					if deltaDown := down - prevDown; deltaDown > 0 {
						downRate = int64(float64(deltaDown) / elapsedSec)
					}
				}
				prevUp = up
				prevDown = down
				prevAt = now

				e.mu.Lock()
				if e.xrayInst != inst || !e.status.Connected {
					e.mu.Unlock()
					return
				}
				isTun := e.status.Mode == model.ModeTun
				route := e.routeSeq
				if !isTun {
					unhealthyStreak = 0
					e.status.UplinkBytes = up
					e.status.DownlinkBytes = down
					e.status.UplinkBytesPerSec = upRate
					e.status.DownlinkBytesPerSec = downRate
					e.status.KillSwitchActive = true
					e.status.KillSwitchLocked = false
					st := e.status
					e.mu.Unlock()
					maybeBroadcast(st)
					watch(now, route, down)
					continue
				}
				e.mu.Unlock()

				if healthErr := e.tunMgr.VerifyTunnelHealth(); healthErr != nil {
					unhealthyStreak++
					if unhealthyStreak >= 2 {
						e.vpnDropped(inst, healthErr)
						return
					}
				} else {
					unhealthyStreak = 0
				}

				e.mu.Lock()
				if e.xrayInst != inst || !e.status.Connected {
					e.mu.Unlock()
					return
				}
				e.status.UplinkBytes = up
				e.status.DownlinkBytes = down
				e.status.UplinkBytesPerSec = upRate
				e.status.DownlinkBytesPerSec = downRate
				e.status.KillSwitchActive = true
				e.status.KillSwitchLocked = false
				st := e.status
				e.mu.Unlock()
				maybeBroadcast(st)
				watch(now, route, down)
			}
		}
	}()
}

// Shutdown cleanly tears down active scanners, tunnels, and any OS system proxy
// owned by Chori or matching proxyPort (or the last configured port if proxyPort is 0).
func (e *Engine) Shutdown(proxyPort int) {
	e.shutdown(proxyPort, false)
}

// Abandon stops everything for an app that died without disconnecting. A VPN
// session leaves other apps blocked until chori runs again.
func (e *Engine) Abandon() {
	e.shutdown(0, true)
}

func (e *Engine) shutdown(proxyPort int, keepBlock bool) {
	if !keepBlock {
		e.released.Store(true)
	}
	e.scanner.Stop()
	e.cdnScanner.Stop()
	e.fragmentScanner.Stop()
	e.StopTorScan()
	e.CancelStart()
	e.directSpeed.Stop()
	e.savedRetester.Stop()
	if e.geoCancel != nil {
		e.geoCancel()
	}
	if e.geoMgr != nil {
		e.geoMgr.StopAutoUpdater()
	}
	// The VPN ends first. A slow download must not hold it up.
	defer e.waitForDownloads(3 * time.Second)

	e.connectMu.Lock()
	defer e.connectMu.Unlock()
	e.endSession(proxyPort, keepBlock)
}

func (e *Engine) waitForDownloads(limit time.Duration) {
	done := make(chan struct{})
	go func() {
		e.geoWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(limit):
	}
}

// LetGo undoes what outlives a process that has to exit while it is still
// stopping. What hangs there can hang here too, hence the limit.
func (e *Engine) LetGo(limit time.Duration) {
	var wg sync.WaitGroup
	wg.Go(func() { _ = e.sysProxy.Clear() })
	if e.Released() {
		wg.Go(func() { _ = e.tunMgr.Teardown() })
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(limit):
	}
}

// Released reports whether the user ended the session, so no block may stay.
func (e *Engine) Released() bool { return e.released.Load() }

// Close ensures clean teardown of scanner, system proxy, TUN routes, and Xray core.
func (e *Engine) Close() {
	e.Shutdown(0)
}

// RecentLogs returns recent Xray warning/error diagnostics captured in memory.
func (e *Engine) RecentLogs() []xraywrap.LogEntry {
	return xraywrap.RecentXrayLogs()
}

// ParseMainConfigInfo returns decoded metadata for a main VMess/VLESS/etc. URI.
func ParseMainConfigInfo(uri string) ([]byte, error) {
	if strings.TrimSpace(uri) == "" {
		return nil, fmt.Errorf("no exit config: activate the app first")
	}
	node, reason, ok := parser.ParseURI(uri)
	if !ok {
		return nil, fmt.Errorf("invalid URI: %s", reason)
	}
	return json.Marshal(node)
}
