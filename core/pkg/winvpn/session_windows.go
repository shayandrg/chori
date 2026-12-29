// Package winvpn is chori's VPN card on Windows. gVisor turns the packets of a
// Wintun card back into connections for Xray or the real network.
package winvpn

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/choriconnect/chori-core/pkg/applog"
	"github.com/choriconnect/chori-core/pkg/realcard"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/policy"
	"github.com/xtls/xray-core/features/routing"
	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wintun"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

const (
	cardMTU  = 1500 // packet filter drivers cannot hand over more
	cardKind = "chori"
	ringSize = 8 << 20

	cardReady = 10 * time.Second
)

// 198.18.0.0/15 is reserved for tests, so no home or office network uses it.
var (
	cardAddr4     = netip.MustParsePrefix("198.18.253.1/30")
	cardDNS       = netip.MustParseAddr("198.18.253.2")
	cardBroadcast = netip.MustParseAddr("198.18.253.3")
	cardAddr6     = netip.MustParsePrefix("fd63:686f:7269::1/126")

	// Two halves win over any default route, whatever its metric.
	cardRoutes4 = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/1"), netip.MustParsePrefix("128.0.0.0/1")}
	cardRoutes6 = []netip.Prefix{netip.MustParsePrefix("::/1"), netip.MustParsePrefix("8000::/1")}
)

// The same ID each time, or Windows would remember a new network per session.
var cardGUID = windows.GUID{Data1: 0x7a1c5e10, Data2: 0x3d52, Data3: 0x4b8e, Data4: [8]byte{0x9f, 0x14, 0x63, 0x68, 0x6f, 0x72, 0x69, 0x01}}

// Session is the card and the network stack behind it. Windows removes the
// card with its addresses, routes and DNS server when this process ends.
type Session struct {
	adapter *wintun.Adapter
	luid    winipcfg.LUID
	bridge  *gvisorBridge
	stop    windows.Handle
	reader  sync.WaitGroup
	routed  atomic.Bool
	failed  atomic.Pointer[error]
	count   counters

	mu     sync.RWMutex // held for reading while a packet is written
	ring   wintun.Session
	closed bool
}

// Open creates the card, which gets no traffic until Route. nameServers lists
// the DNS servers of the real network.
func Open(name string, inst *core.Instance, apps Apps, nameServers func() []string) (*Session, error) {
	disp, pm, err := features(inst)
	if err != nil {
		return nil, err
	}
	adapter, err := createCard(func(id *windows.GUID) (*wintun.Adapter, error) {
		return wintun.CreateAdapter(name, cardKind, id)
	}, wintun.Uninstall)
	if version, err := wintun.RunningVersion(); err == nil {
		applog.Logf("wintun driver %d.%d", version>>16, version&0xffff)
	} else {
		applog.Logf("wintun driver version: %v", err)
	}
	if err != nil {
		return nil, fmt.Errorf("Windows could not create the VPN network card. Restart the PC and try again (%w)", err)
	}
	s := &Session{adapter: adapter, luid: winipcfg.LUID(adapter.LUID())}
	began := time.Now()
	realcard.Enter(uint64(s.luid))
	applog.Logf("card luid=%#x", uint64(s.luid))
	fail := func(err error) (*Session, error) {
		realcard.Leave()
		_ = adapter.Close()
		return nil, err
	}
	began = time.Now()
	if err := applog.Step("set the card's addresses and DNS server", began, s.configure()); err != nil {
		return fail(fmt.Errorf("set up the VPN network card: %w", err))
	}
	if s.stop, err = windows.CreateEvent(nil, 1, 0, nil); err != nil {
		return fail(err)
	}
	if s.bridge, err = newGVisorBridge(context.Background(), inst, disp, pm, s.write); err != nil {
		_ = windows.CloseHandle(s.stop)
		return fail(fmt.Errorf("start the VPN network stack: %w", err))
	}
	s.bridge.apps, s.bridge.nameServers = apps, nameServers
	began = time.Now()
	s.ring, err = adapter.StartSession(ringSize)
	if applog.Step("start the card", began, err) != nil {
		s.bridge.Close()
		_ = windows.CloseHandle(s.stop)
		return fail(fmt.Errorf("start the VPN network card: %w", err))
	}
	s.reader.Add(1)
	go s.read()
	return s, nil
}

// createCard tries again when Windows refuses. Leftovers of an earlier card with
// the same ID can block it for good, and a new ID gets around them.
func createCard[T any](create func(id *windows.GUID) (T, error), removeDriver func() error) (T, error) {
	try := func(what string, id windows.GUID) (T, error) {
		began := time.Now()
		card, err := create(&id)
		if applog.Step(what, began, err) == nil {
			cardGUID = id // the next connection would wait for the same refusal
		}
		return card, err
	}
	card, err := try("create the card", cardGUID)
	if err == nil {
		return card, nil
	}
	id, idErr := windows.GenerateGUID()
	if idErr != nil {
		return card, err
	}
	if card, err = try("create the card with a new ID", id); err == nil {
		return card, nil
	}
	// Windows keeps the driver if another program has a card.
	began := time.Now()
	_ = applog.Step("remove the card driver", began, removeDriver())
	return try("create the card with a new driver", id)
}

func features(inst *core.Instance) (routing.Dispatcher, policy.Manager, error) {
	if inst == nil {
		return nil, nil, errors.New("xray instance is nil")
	}
	disp, ok := inst.GetFeature(routing.DispatcherType()).(routing.Dispatcher)
	if !ok || disp == nil {
		return nil, nil, errors.New("xray routing dispatcher unavailable")
	}
	pm, _ := inst.GetFeature(policy.ManagerType()).(policy.Manager)
	return disp, pm, nil
}

func (s *Session) configure() error {
	if err := s.configureFamily(windows.AF_INET, cardAddr4); err != nil {
		return err
	}
	if err := s.luid.SetDNS(windows.AF_INET, []netip.Addr{cardDNS}, nil); err != nil {
		return fmt.Errorf("DNS server: %w", err)
	}
	// Without IPv6 on this PC there is nothing to carry.
	err := s.configureFamily(windows.AF_INET6, cardAddr6)
	if err != nil {
		applog.Logf("IPv6 on the card: %v", err)
	}
	if err != nil && !missing(err) {
		return err
	}
	return nil
}

func (s *Session) configureFamily(family winipcfg.AddressFamily, addr netip.Prefix) error {
	// A new card takes a moment to appear in the IP settings.
	var row *winipcfg.MibIPInterfaceRow
	wait := cardReady
	if family == windows.AF_INET6 {
		wait = time.Second
	}
	for deadline := time.Now().Add(wait); ; time.Sleep(50 * time.Millisecond) {
		var err error
		if row, err = s.luid.IPInterface(family); err == nil {
			break
		}
		if time.Now().After(deadline) {
			return err
		}
	}
	row.RouterDiscoveryBehavior = winipcfg.RouterDiscoveryDisabled
	row.DadTransmits = 0
	row.ManagedAddressConfigurationSupported = false
	row.OtherStatefulConfigurationSupported = false
	row.NLMTU = cardMTU
	row.UseAutomaticMetric = false
	row.Metric = 0
	if family == windows.AF_INET {
		row.SitePrefixLength = 0 // Windows rejects any other value
	}
	if err := row.Set(); err != nil {
		return fmt.Errorf("card settings: %w", err)
	}
	if err := s.luid.SetIPAddressesForFamily(family, []netip.Prefix{addr}); err != nil {
		return fmt.Errorf("address: %w", err)
	}
	return nil
}

func missing(err error) bool {
	return errors.Is(err, windows.ERROR_NOT_FOUND) || errors.Is(err, windows.ERROR_FILE_NOT_FOUND)
}

// LUID identifies the card in the firewall.
func (s *Session) LUID() uint64 { return uint64(s.luid) }

// Route sends the PC's traffic to the card. Call it again to put back routes
// that something removed.
func (s *Session) Route() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return errors.New("the VPN network card is closed")
	}
	add := func(prefixes []netip.Prefix, hop netip.Addr) error {
		for _, prefix := range prefixes {
			if _, err := s.luid.Route(prefix, hop); err == nil {
				continue
			}
			err := s.luid.AddRoute(prefix, hop, 0)
			applog.Logf("add route %s: %v", prefix, err)
			if err != nil && !errors.Is(err, windows.ERROR_OBJECT_ALREADY_EXISTS) {
				return fmt.Errorf("route %s: %w", prefix, err)
			}
		}
		return nil
	}
	if err := add(cardRoutes4, netip.IPv4Unspecified()); err != nil {
		return err
	}
	if err := add(cardRoutes6, netip.IPv6Unspecified()); err != nil && !missing(err) {
		return err
	}
	if !s.routed.Swap(true) {
		s.leaveMulticast()
	}
	return nil
}

// leaveMulticast keeps the search for devices on the local network off the
// card, which would win with its low metric.
func (s *Session) leaveMulticast() {
	for prefix, hop := range map[string]netip.Addr{
		"224.0.0.0/4": netip.IPv4Unspecified(), "255.255.255.255/32": netip.IPv4Unspecified(), "ff00::/8": netip.IPv6Unspecified(),
	} {
		if row, err := s.luid.Route(netip.MustParsePrefix(prefix), hop); err == nil {
			row.Metric = 9000
			_ = row.Set()
		}
	}
}

// Health reports a card that stopped working.
func (s *Session) Health() error {
	if err := s.failed.Load(); err != nil {
		return *err
	}
	if s.routed.Load() {
		return s.Route()
	}
	return nil
}

// SwapCore moves the card to a new Xray instance and resets the connections
// that ran over the old one. It also ends Block.
func (s *Session) SwapCore(inst *core.Instance, apps Apps) error {
	disp, pm, err := features(inst)
	if err != nil {
		return err
	}
	if err := s.Health(); err != nil {
		return err
	}
	s.bridge.SwapCore(inst, disp, pm, apps)
	return nil
}

// Block ends the tunnel but keeps the card. Everything that belongs in the
// tunnel is dropped until SwapCore.
func (s *Session) Block(apps Apps) { s.bridge.Block(apps) }

func (s *Session) read() {
	defer s.reader.Done()
	events := []windows.Handle{s.stop, s.ring.ReadWaitEvent()}
	for {
		packet, err := s.ring.ReceivePacket()
		switch {
		case err == nil:
			s.count.fromApps.Add(1)
			if forInternet(packet) {
				s.bridge.DeliverL3(packet) // copies it
			}
			s.ring.ReleaseReceivePacket(packet)
			if s.stopping(0) {
				return
			}
		case errors.Is(err, windows.ERROR_NO_MORE_ITEMS):
			event, err := windows.WaitForMultipleObjects(events, false, windows.INFINITE)
			if err != nil {
				s.fail(err)
				return
			}
			if event == windows.WAIT_OBJECT_0 {
				return
			}
		default:
			s.fail(err)
			return
		}
	}
}

func (s *Session) stopping(wait uint32) bool {
	event, _ := windows.WaitForSingleObject(s.stop, wait)
	return event == windows.WAIT_OBJECT_0
}

func (s *Session) fail(err error) {
	err = fmt.Errorf("the VPN network card stopped: %w", err)
	applog.Logf("%v", err)
	s.failed.Store(&err)
}

func (s *Session) write(l3 []byte) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed || len(l3) == 0 {
		return
	}
	// A full ring drops the packet, like any busy card.
	packet, err := s.ring.AllocateSendPacket(len(l3))
	if err != nil {
		s.count.lost.Add(1)
		applog.Changed("card write", "a packet to apps was dropped: %v", err)
		return
	}
	copy(packet, l3)
	s.ring.SendPacket(packet)
	s.count.toApps.Add(1)
}

// Close removes the card.
func (s *Session) Close() error {
	s.mu.RLock()
	closed := s.closed
	s.mu.RUnlock()
	if closed {
		return nil
	}
	applog.Logf("close the card. %s", s.Traffic())
	// Without its routes first, programs would reconnect over a card that goes.
	s.routed.Store(false)
	for _, prefix := range cardRoutes4 {
		_ = s.luid.DeleteRoute(prefix, netip.IPv4Unspecified())
	}
	for _, prefix := range cardRoutes6 {
		_ = s.luid.DeleteRoute(prefix, netip.IPv6Unspecified())
	}
	// The resets need a moment to reach the programs.
	s.bridge.Block(nil)
	time.Sleep(25 * time.Millisecond)

	_ = windows.SetEvent(s.stop)
	s.reader.Wait()
	s.bridge.Close()
	s.mu.Lock()
	s.closed = true
	s.ring.End()
	s.mu.Unlock()
	err := s.adapter.Close()
	applog.Logf("card removed: %v", err)
	realcard.Leave()
	_ = windows.CloseHandle(s.stop)
	return err
}

// counters are only for the log.
type counters struct{ fromApps, toApps, lost atomic.Int64 }

// Traffic sums up what went over the card.
func (s *Session) Traffic() string {
	b := s.bridge
	return fmt.Sprintf("packets from apps=%d to apps=%d dropped=%d; connections tunneled=%d direct=%d chori's own=%d refused=%d",
		s.count.fromApps.Load(), s.count.toApps.Load(), s.count.lost.Load(),
		b.tunneled.Load(), b.direct.Load(), b.owned.Load(), b.refused.Load())
}
