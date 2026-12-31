//go:build windows

package tun

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/choriconnect/chori-core/pkg/applog"
	"github.com/choriconnect/chori-core/pkg/realcard"
	"github.com/choriconnect/chori-core/pkg/winvpn"
	"github.com/xtls/xray-core/core"
	"golang.org/x/sys/windows"
)

// card is a *winvpn.Session.
type card interface {
	LUID() uint64
	Route() error
	Health() error
	Traffic() string
	SwapCore(inst *core.Instance, apps winvpn.Apps) error
	Block(apps winvpn.Apps)
	Close() error
}

// Tests replace it.
var openCard = func(inst *core.Instance, apps winvpn.Apps) (card, error) {
	sess, err := winvpn.Open(cardName, inst, apps, realcard.NameServers)
	if err != nil {
		return nil, err
	}
	return sess, nil
}

type windowsTunManager struct {
	elevatedOnce sync.Once
	elevated     bool
	gate         gate

	ops sync.Mutex // one change to the VPN at a time

	mu        sync.Mutex
	sess      card
	selection *[]string // what SelectApps asked for, nil for every app
	apps      *appSet   // what the gate enforces, nil for every app
	locked    bool      // the gate is set up for apps
	open      bool      // apps may use the card
	stuck     bool      // the last Teardown failed
	stop      chan struct{}
}

func New() Manager {
	return &windowsTunManager{}
}

func (m *windowsTunManager) IsElevated() bool {
	m.elevatedOnce.Do(func() {
		var token windows.Token
		if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &token); err == nil {
			m.elevated = token.IsElevated()
			_ = token.Close()
		}
	})
	return m.elevated
}

func (m *windowsTunManager) PrepareBeforeStart(tunName string, tunFD int) (int32, string, error) {
	applog.Logf("---- VPN start: administrator=%v, card already up=%v", m.IsElevated(), m.session() != nil)
	if !m.IsElevated() {
		return 0, "", errors.New("administrator privileges are required for System VPN mode on Windows")
	}
	if m.session() == nil {
		// Routes of a very old version, which outlived its card.
		_ = runHidden("route", "delete", "0.0.0.0", "mask", "128.0.0.0", "172.19.0.2")
		_ = runHidden("route", "delete", "128.0.0.0", "mask", "128.0.0.0", "172.19.0.2")
	}
	if m.PhysicalInterfaceIndex() == 0 {
		logNetwork("without a way out")
		return 0, "", errNoNetwork
	}
	if m.session() == nil {
		logNetwork("before the VPN")
		go logFirewallRules()
		go logWaysOut("started before the VPN")
	}
	return 0, "", nil
}

var errNoNetwork = errors.New("this PC has no internet connection")

func (m *windowsTunManager) WaitForNetwork(ctx context.Context) error {
	for range 20 {
		if m.PhysicalInterfaceIndex() != 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return errNoNetwork
}

func (m *windowsTunManager) session() card {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sess
}

// SelectApps limits the next tunnel to these apps, or to none with nil.
func (m *windowsTunManager) SelectApps(apps *[]string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.selection = apps
}

// lock takes the network from every app that belongs in the tunnel, and
// returns those apps for the session, also with an error.
func (m *windowsTunManager) lock() (winvpn.Apps, error) {
	m.mu.Lock()
	m.open = false
	selection, before, locked := m.selection, m.apps, m.locked
	m.mu.Unlock()
	if locked && before.covers(selection) {
		// Setting up the same rules again takes a second or two.
		err := m.gate.allow(nil)
		if before == nil {
			return nil, err
		}
		return before, err
	}
	if selection == nil {
		if err := m.gate.close(); err != nil {
			return nil, err
		}
		m.setApps(nil)
		return nil, nil
	}
	apps := newAppSet(*selection, SelectionMemory(), m.gate.block)
	if sess := m.session(); sess != nil && locked && before == nil {
		// Later, names could leave over another card once the full block ends.
		if err := m.gate.guideNames(sess.LUID()); err != nil {
			return nil, err
		}
	}
	blocked, err := m.gate.closeSelected(apps.find())
	switch {
	case err != nil && locked && before == nil:
		return nil, err // every app is still blocked
	case err != nil && locked:
		return eitherApps{before, apps}, err
	case err != nil:
		return apps, err
	}
	apps.adopt(blocked)
	m.setApps(apps)
	return apps, nil
}

// eitherApps are the apps of two selections, while one replaces the other.
type eitherApps [2]*appSet

func (e eitherApps) Selected(path string) (bool, error) {
	if yes, err := e[0].Selected(path); yes || err != nil {
		return yes, err
	}
	return e[1].Selected(path)
}

func (m *windowsTunManager) setApps(apps *appSet) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.apps, m.locked = apps, true
}

// unlock lets apps use the card.
func (m *windowsTunManager) unlock(sess card) error {
	m.mu.Lock()
	apps := m.apps
	m.mu.Unlock()
	if apps != nil {
		if err := m.gate.guideNames(sess.LUID()); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.open = true
	m.mu.Unlock()
	return m.allow(sess)
}

func (m *windowsTunManager) allow(sess card) error {
	luids, err := overlays(sess.LUID())
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.apps != nil {
		luids = nil // the others are not blocked in the first place
	}
	if !m.open || m.sess != sess {
		return nil
	}
	return m.gate.allow(append(luids, sess.LUID()))
}

func (m *windowsTunManager) AttachCore(instAny any) (err error) {
	defer func() {
		if err != nil {
			applog.Logf("VPN start FAILED: %v", err)
			go logSystemOnce.Do(logSystem)
		}
	}()
	inst, ok := instAny.(*core.Instance)
	if !ok || inst == nil {
		return errors.New("invalid xray core instance for the VPN")
	}
	m.ops.Lock()
	defer m.ops.Unlock()

	// Apps are blocked from here until the card carries their traffic.
	began := time.Now()
	apps, err := m.lock()
	if applog.Step("block apps until the card is ready", began, err) != nil {
		return err
	}
	if sess := m.session(); sess != nil {
		if applog.Step("keep the card for a new connection", time.Now(), sess.SwapCore(inst, apps)) == nil {
			return m.unlock(sess)
		}
		m.closeSession()
	}

	sess, err := openCard(inst, apps)
	if err != nil {
		return errors.Join(err, m.gate.freeNames())
	}
	stop := make(chan struct{})
	m.mu.Lock()
	m.sess, m.stop = sess, stop
	m.mu.Unlock()
	err = func() error {
		began := time.Now()
		if err := applog.Step("let apps use the card", began, m.unlock(sess)); err != nil {
			return err
		}
		began = time.Now()
		return applog.Step("send this PC's traffic to the card", began, sess.Route())
	}()
	if err != nil {
		m.closeSession()
		return errors.Join(err, m.gate.freeNames())
	}
	go m.watch(sess, stop)
	go m.logCapture(stop, sess.Traffic)
	return nil
}

const cardName = "chori0"

// SwapCore moves the card to a new Xray instance. The card stays up, so no
// connection can go around it.
func (m *windowsTunManager) SwapCore(instAny any) error { return m.AttachCore(instAny) }

// watch keeps the firewall in step with what starts and connects on this PC.
func (m *windowsTunManager) watch(sess card, stop <-chan struct{}) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var searched *appSet
	for {
		m.mu.Lock()
		apps := m.apps
		m.mu.Unlock()
		if apps != nil {
			apps.scan()
			if searched != apps {
				searched = apps
				go apps.searchFolders(stop)
			}
		}
		if err := m.allow(sess); err != nil {
			applog.Changed("allow", "firewall update: %v", err)
		}
		select {
		case <-stop:
			return
		case <-tick.C:
		}
	}
}

func (m *windowsTunManager) closeSession() error {
	m.mu.Lock()
	sess, stop := m.sess, m.stop
	m.sess, m.stop, m.open = nil, nil, false
	m.mu.Unlock()
	if sess == nil {
		return nil
	}
	close(stop)
	return sess.Close()
}

// ResetActiveConnections ends the tunnel before the core behind it closes.
func (m *windowsTunManager) ResetActiveConnections() {
	m.mu.Lock()
	sess, apps := m.sess, m.apps
	m.mu.Unlock()
	if sess == nil {
		return
	}
	if apps == nil {
		sess.Block(nil)
	} else {
		sess.Block(apps)
	}
}

func (m *windowsTunManager) ConfigureAfterStart(tunName string, hopIP string, dnsServer string) error {
	sess := m.session()
	if sess == nil {
		return errors.New("the VPN network card is not up")
	}
	return sess.Health()
}

func (m *windowsTunManager) UpdateHopRoute(hopIP string) error {
	return nil
}

// Block keeps the card, because traffic from WSL and virtual machines does not
// pass the firewall engine, and because apps that were not selected use it too.
func (m *windowsTunManager) Block() error {
	applog.Logf("VPN dropped, apps stay blocked")
	m.ops.Lock()
	defer m.ops.Unlock()
	apps, err := m.lock()
	sess := m.session()
	if sess == nil {
		return err
	}
	sess.Block(apps)
	if sess.Health() != nil {
		// Without the card, apps that were not selected are direct again.
		return errors.Join(err, m.closeSession(), m.gate.freeNames())
	}
	if apps != nil {
		err = errors.Join(err, m.gate.guideNames(sess.LUID()))
	}
	return err
}

func (m *windowsTunManager) Teardown() error {
	applog.Logf("---- VPN stop")
	m.ops.Lock()
	defer m.ops.Unlock()
	err := m.closeSession()
	released := m.gate.release()
	if errors.Is(released, errGateInUse) {
		released = nil // SettleBlock tells if that copy leaves its block
	}
	m.mu.Lock()
	m.apps, m.locked, m.stuck = nil, false, released != nil
	m.mu.Unlock()
	return errors.Join(err, released)
}

func (m *windowsTunManager) Blocked() bool {
	if !m.IsElevated() {
		return false
	}
	m.mu.Lock()
	open, stuck := m.open, m.stuck
	m.mu.Unlock()
	if m.gate.held() {
		return !open
	}
	left, _, err := blockLeftBehind()
	if errors.Is(err, errGateInUse) {
		return false
	}
	// A PC without the firewall service cannot tell, but blocks nothing either.
	return left || stuck && err != nil
}

func (m *windowsTunManager) SettleBlock(ctx context.Context) bool {
	for m.IsElevated() && !m.gate.held() {
		left, _, err := blockLeftBehind()
		if !errors.Is(err, errGateInUse) {
			return left
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
	return false
}

// SelectedOnly reports whether a block covers the selected apps and no others.
func (m *windowsTunManager) SelectedOnly() bool { return m.gate.selectedOnly() }

func (m *windowsTunManager) VerifyTunnelHealth() error {
	if sess := m.session(); sess != nil {
		err := sess.Health()
		applog.Changed("health", "card health: %v", err)
		return err
	}
	return nil
}

// PhysicalInterfaceIndex is the card that leads to the internet without chori.
func (m *windowsTunManager) PhysicalInterfaceIndex() uint32 {
	return realcard.Index(netip.AddrFrom4([4]byte{1, 1, 1, 1}))
}

func (m *windowsTunManager) DirectSocketMark() int32 {
	return 0
}

func runHidden(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %v: %w (%s)", name, args, err, strings.TrimSpace(string(out)))
	}
	return nil
}
