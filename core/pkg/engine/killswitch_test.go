package engine

import (
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/parser"
	"github.com/choriconnect/chori-core/pkg/tun"
)

// fakeCaptureTun is a fake Windows tunnel, which moves between cores live.
type fakeCaptureTun struct {
	fakeTunManager
	attachErr error
}

func (f *fakeCaptureTun) AttachCore(any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.attachErr
}
func (f *fakeCaptureTun) SwapCore(inst any) error { return f.AttachCore(inst) }
func (f *fakeCaptureTun) ResetActiveConnections() {}

// vpnSession returns an engine with a connected VPN on a fake tunnel.
func vpnSession(t *testing.T, mgr tun.Manager, fake *fakeTunManager) (*Engine, model.ConnectRequest) {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("Xray opens a real TUN device here")
	}
	hop, _, ok := parser.ParseURI("vless://11111111-1111-1111-1111-111111111111@198.51.100.10:443?security=tls&type=ws#Hop1")
	if !ok {
		t.Fatal("parse hop")
	}
	req := model.ConnectRequest{
		MainConfigURI: model.TestCloudflareURI,
		ChainID:       hop.ID,
		Hop:           hop,
		Mode:          model.ModeTun,
		HttpPort:      allocFreePort(t),
		AllowLan:      boolPtr(false),
	}
	eng := New()
	eng.tunMgr = mgr
	eng.sysProxy = &fakeSysProxyManager{}
	eng.recoveryDelay = 10 * time.Millisecond
	t.Cleanup(func() { eng.Close() })
	if st, err := eng.Connect(req); err != nil || !st.Connected || st.Mode != model.ModeTun {
		t.Fatalf("connect: %v %+v", err, st)
	}
	fake.mu.Lock()
	fake.teardownCount = 0
	fake.mu.Unlock()
	return eng, req
}

func (f *fakeTunManager) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

// breakTunnel makes every new tunnel fail with err, or work again with nil.
func breakTunnel(eng *Engine, err error) {
	switch f := eng.tunMgr.(type) {
	case *fakeTunManager:
		f.set(func() { f.prepareErr = err })
	case *fakeCaptureTun:
		f.set(func() { f.prepareErr, f.attachErr = err, err })
	}
}

func (f *fakeTunManager) mustNotRelease(t *testing.T, when string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.teardownCount != 0 {
		t.Fatalf("%s gave other apps the direct network", when)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// eachTunnel runs test on a Linux-like tunnel and on a Windows-like one.
func eachTunnel(t *testing.T, test func(t *testing.T, eng *Engine, fake *fakeTunManager, req model.ConnectRequest)) {
	t.Run("routes", func(t *testing.T) {
		fake := &fakeTunManager{elevated: true}
		eng, req := vpnSession(t, fake, fake)
		test(t, eng, fake, req)
	})
	t.Run("capture", func(t *testing.T) {
		fake := &fakeCaptureTun{fakeTunManager: fakeTunManager{elevated: true}}
		eng, req := vpnSession(t, fake, &fake.fakeTunManager)
		test(t, eng, &fake.fakeTunManager, req)
	})
}

func TestDroppedVPNStaysBlockedUntilItIsBack(t *testing.T) {
	eachTunnel(t, func(t *testing.T, eng *Engine, fake *fakeTunManager, req model.ConnectRequest) {
		gone := errors.New("interface is gone")
		breakTunnel(eng, gone)
		fake.set(func() { fake.healthErr = gone })
		waitFor(t, "the lock", func() bool { return eng.Status().KillSwitchLocked })
		if !fake.Blocked() || !strings.Contains(eng.Status().Error, "all traffic blocked") {
			t.Fatalf("blocked=%v status=%+v", fake.Blocked(), eng.Status())
		}
		time.Sleep(100 * time.Millisecond)
		fake.mustNotRelease(t, "a failing recovery")
		fake.set(func() { fake.healthErr = nil })
		breakTunnel(eng, nil)
		waitFor(t, "the recovery", func() bool { return eng.Status().Connected })
		fake.mustNotRelease(t, "the recovery")
	})
}

func TestDisconnectStopsDesktopRecovery(t *testing.T) {
	eachTunnel(t, func(t *testing.T, eng *Engine, fake *fakeTunManager, req model.ConnectRequest) {
		eng.recoveryDelay = 300 * time.Millisecond
		fake.set(func() { fake.healthErr = errors.New("interface is gone") })
		waitFor(t, "the lock", func() bool { return eng.Status().KillSwitchLocked })
		eng.Disconnect()
		fake.set(func() { fake.healthErr = nil })
		time.Sleep(600 * time.Millisecond)
		if st := eng.Status(); st.Connected || st.KillSwitchLocked || fake.Blocked() {
			t.Fatalf("still on after Disconnect: %+v blocked=%v", st, fake.Blocked())
		}
	})
}

func TestVPNReconnectsWithoutAGap(t *testing.T) {
	eachTunnel(t, func(t *testing.T, eng *Engine, fake *fakeTunManager, req model.ConnectRequest) {
		req.DNSServer = "9.9.9.9" // a full restart, not a hot swap
		if st, err := eng.Connect(req); err != nil || !st.Connected {
			t.Fatalf("reconnect: %v %+v", err, st)
		}
		fake.mustNotRelease(t, "a reconnect")
		if st, err := eng.ReconnectLast(); err != nil || !st.Connected {
			t.Fatalf("ReconnectLast: %v %+v", err, st)
		}
		fake.mustNotRelease(t, "ReconnectLast")

		req.DNSServer = "8.8.4.4"
		breakTunnel(eng, errors.New("no network"))
		st, err := eng.Connect(req)
		if err == nil || !st.KillSwitchLocked || !fake.Blocked() {
			t.Fatalf("failed reconnect: err=%v blocked=%v status=%+v", err, fake.Blocked(), st)
		}
		fake.mustNotRelease(t, "a failed reconnect")
		eng.Disconnect()
		if fake.Blocked() {
			t.Fatal("Disconnect left other apps blocked")
		}
	})
}

func TestFirstFailedVPNBlocksNothing(t *testing.T) {
	eachTunnel(t, func(t *testing.T, eng *Engine, fake *fakeTunManager, req model.ConnectRequest) {
		eng.Disconnect()
		breakTunnel(eng, errors.New("no driver"))
		if st, err := eng.Connect(req); err == nil || st.KillSwitchLocked || fake.Blocked() {
			t.Fatalf("err=%v blocked=%v status=%+v", err, fake.Blocked(), st)
		}
	})
}

func TestLeavingVPNModeReleasesApps(t *testing.T) {
	eachTunnel(t, func(t *testing.T, eng *Engine, fake *fakeTunManager, req model.ConnectRequest) {
		req.Mode = model.ModeSystemProxy
		if st, err := eng.Connect(req); err != nil || st.Mode != model.ModeSystemProxy || fake.Blocked() {
			t.Fatalf("err=%v blocked=%v status=%+v", err, fake.Blocked(), st)
		}
	})
}

func TestBlockOutlivesADeadApp(t *testing.T) {
	eachTunnel(t, func(t *testing.T, eng *Engine, fake *fakeTunManager, req model.ConnectRequest) {
		eng.Abandon()
		fake.mustNotRelease(t, "an app that died")
		if !fake.Blocked() {
			t.Fatal("other apps are not blocked")
		}

		next := New()
		next.tunMgr = eng.tunMgr
		next.sysProxy = &fakeSysProxyManager{}
		next.adoptBlock()
		t.Cleanup(func() { next.Close() })
		if st := next.Status(); !st.KillSwitchLocked || st.Mode != model.ModeTun || st.Error == "" {
			t.Fatalf("the next run does not show the block: %+v", st)
		}
		if st, err := next.Connect(req); err != nil || !st.Connected {
			t.Fatalf("reconnect: %v %+v", err, st)
		}
		fake.mustNotRelease(t, "the next run")
		next.Abandon()
		next.adoptBlock()
		if next.Disconnect(); fake.Blocked() {
			t.Fatal("Disconnect left other apps blocked")
		}
	})
}

func TestQuitReleasesApps(t *testing.T) {
	eachTunnel(t, func(t *testing.T, eng *Engine, fake *fakeTunManager, req model.ConnectRequest) {
		eng.Shutdown(0)
		eng.Abandon() // the core also sees the app exit
		if fake.Blocked() {
			t.Fatal("quitting left other apps blocked")
		}
	})
}

func TestHeldVPNReconnects(t *testing.T) {
	eachTunnel(t, func(t *testing.T, eng *Engine, fake *fakeTunManager, req model.ConnectRequest) {
		eng.Disconnect()
		fake.set(func() { fake.teardownCount = 0 })
		eng.HoldVPN("The VPN was interrupted")
		if st := eng.Status(); !st.KillSwitchLocked || st.Mode != model.ModeTun || !fake.Blocked() {
			t.Fatalf("not held: %+v blocked=%v", st, fake.Blocked())
		}
		breakTunnel(eng, errors.New("no network"))
		if st, err := eng.Connect(req); err == nil || !st.KillSwitchLocked || !fake.Blocked() {
			t.Fatalf("failed start: err=%v blocked=%v %+v", err, fake.Blocked(), st)
		}
		breakTunnel(eng, nil)
		if st, err := eng.Connect(req); err != nil || !st.Connected {
			t.Fatalf("reconnect: %v %+v", err, st)
		}
		fake.mustNotRelease(t, "a held VPN")
		eng.HoldVPN("The VPN was interrupted")
		if st := eng.Status(); st.Connected || !st.KillSwitchLocked || !fake.Blocked() {
			t.Fatalf("a running session is not held: %+v", st)
		}
	})
}

// fakeWatchedTun reports a lost tunnel at once, like the Android one.
type fakeWatchedTun struct {
	fakeTunManager
	lost chan error
}

func (f *fakeWatchedTun) WatchLoss(<-chan struct{}) <-chan error { return f.lost }

func TestLostTunnelIsNoticedAtOnce(t *testing.T) {
	fake := &fakeWatchedTun{fakeTunManager: fakeTunManager{elevated: true}, lost: make(chan error, 1)}
	eng, _ := vpnSession(t, fake, &fake.fakeTunManager)
	noticed := make(chan time.Time, 1)
	eng.SetTunnelLostHook(func() { noticed <- time.Now() })
	start := time.Now()
	fake.lost <- errors.New("interface is gone")
	select {
	case at := <-noticed:
		if took := at.Sub(start); took > 500*time.Millisecond {
			t.Errorf("took %v", took)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not noticed")
	}
	if st := eng.Status(); !st.KillSwitchLocked || !eng.TunnelLost() {
		t.Fatalf("status = %+v", st)
	}
}

var proxyModes = []model.TunnelMode{model.ModeLocalProxy, model.ModeSystemProxy}

func mustLeaveAppsAlone(t *testing.T, eng *Engine, fake *fakeTunManager) {
	t.Helper()
	if st := eng.Status(); fake.Blocked() || st.KillSwitchLocked && st.Mode == model.ModeTun || eng.TunnelLost() {
		t.Fatalf("other apps are still blocked: blocked=%v lost=%v %+v", fake.Blocked(), eng.TunnelLost(), st)
	}
}

func TestProxyModesNeverBlockOtherApps(t *testing.T) {
	for _, mode := range proxyModes {
		t.Run(string(mode), func(t *testing.T) {
			eachTunnel(t, func(t *testing.T, eng *Engine, fake *fakeTunManager, req model.ConnectRequest) {
				eng.Disconnect()
				fake.set(func() { fake.blockCount, fake.healthErr = 0, errors.New("interface is gone") })
				req.Mode = mode
				for _, dns := range []string{"", "9.9.9.9"} {
					req.DNSServer = dns
					if st, err := eng.Connect(req); err != nil || !st.Connected {
						t.Fatalf("connect: %v %+v", err, st)
					}
				}
				if st, err := eng.ReconnectLast(); err != nil || !st.Connected {
					t.Fatalf("ReconnectLast: %v %+v", err, st)
				}
				eng.sysProxy.(*fakeSysProxyManager).setErr = errors.New("registry is locked")
				req.DNSServer = "8.8.4.4"
				_, _ = eng.Connect(req)
				eng.Abandon()
				if fake.blockCount != 0 {
					t.Fatalf("blocked other apps %d times", fake.blockCount)
				}
			})
		})
	}
}

func TestFailedSwitchToProxyReleasesApps(t *testing.T) {
	for _, dns := range []string{"", "9.9.9.9"} { // a hot swap and a full restart
		eachTunnel(t, func(t *testing.T, eng *Engine, fake *fakeTunManager, req model.ConnectRequest) {
			eng.sysProxy.(*fakeSysProxyManager).setErr = errors.New("registry is locked")
			req.Mode, req.DNSServer = model.ModeSystemProxy, dns
			st, err := eng.Connect(req)
			if err == nil || st.Connected || st.KillSwitchLocked || st.Error == "" {
				t.Fatalf("err=%v status=%+v", err, st)
			}
			mustLeaveAppsAlone(t, eng, fake)
		})
	}
}

func TestProxyRequestLiftsADroppedVPN(t *testing.T) {
	for _, mode := range proxyModes {
		for _, valid := range []bool{true, false} {
			eachTunnel(t, func(t *testing.T, eng *Engine, fake *fakeTunManager, req model.ConnectRequest) {
				gone := errors.New("interface is gone")
				breakTunnel(eng, gone)
				fake.set(func() { fake.healthErr = gone })
				waitFor(t, "the lock", func() bool { return eng.Status().KillSwitchLocked })

				req.Mode = mode
				if !valid {
					req.MainConfigURI = "vless://broken"
				}
				if st, err := eng.Connect(req); (err == nil) != valid || st.Connected != valid {
					t.Fatalf("err=%v status=%+v", err, st)
				}
				breakTunnel(eng, nil)
				time.Sleep(100 * time.Millisecond)
				mustLeaveAppsAlone(t, eng, fake)
				if st := eng.Status(); st.Mode == model.ModeTun {
					t.Fatalf("the VPN came back by itself: %+v", st)
				}
			})
		}
	}
}

// fakeSelector is a fake Windows tunnel that can be limited to some apps.
type fakeSelector struct {
	fakeCaptureTun
	apps *[]string
}

func (f *fakeSelector) SelectApps(apps *[]string) { f.set(func() { f.apps = apps }) }
func (f *fakeSelector) SelectedOnly() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.apps != nil
}

func TestDroppedVPNSaysWhichAppsAreBlocked(t *testing.T) {
	fake := &fakeSelector{fakeCaptureTun: fakeCaptureTun{fakeTunManager: fakeTunManager{elevated: true}}}
	eng, req := vpnSession(t, fake, &fake.fakeTunManager)
	if fake.SelectedOnly() {
		t.Fatal("a VPN for every app is limited")
	}
	req.SelectedApps = &[]string{"app.exe"}
	if st, err := eng.Connect(req); err != nil || !st.Connected || st.SelectedAppsOnly {
		t.Fatalf("connect: %v %+v", err, st)
	}
	if !fake.SelectedOnly() {
		t.Fatal("the selection did not reach the tunnel")
	}
	gone := errors.New("card is gone")
	fake.set(func() { fake.prepareErr, fake.attachErr, fake.healthErr = gone, gone, gone })
	waitFor(t, "the lock", func() bool { return eng.Status().KillSwitchLocked })
	if st := eng.Status(); !st.SelectedAppsOnly || !strings.Contains(st.Error, "your selected apps are blocked") {
		t.Fatalf("status=%+v", st)
	}
	fake.set(func() { fake.prepareErr, fake.attachErr, fake.healthErr = nil, nil, nil })
	waitFor(t, "the recovery", func() bool { return eng.Status().Connected })
	if st := eng.Status(); st.SelectedAppsOnly {
		t.Fatalf("still limited after the recovery: %+v", st)
	}
}
