package ndisvpn

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"time"
	"unsafe"

	"github.com/wiresock/ndisapi-go"
	"golang.org/x/sys/windows"
)

const (
	tunnelMode = ndisapi.MSTCP_FLAG_SENT_TUNNEL | ndisapi.MSTCP_FLAG_RECV_TUNNEL

	watchEvery  = 50 // milliseconds
	routeEvery  = 250 * time.Millisecond
	retakeEvery = time.Second
	proveWithin = 5 * time.Second
)

var errCaptureTaken = errors.New("another VPN or game booster is using chori's network driver. Close it")

// watchCapture blocks apps whenever the driver does not hand their packets to
// chori, and takes the adapters back.
func (s *Session) watchCapture() {
	defer s.wg.Done()
	var (
		probes            probeSender
		routeAt, retakeAt time.Time
	)
	defer probes.close()
	for {
		ev, err := windows.WaitForSingleObject(s.stopEvent, watchEvery)
		if err != nil && !s.closed.Load() {
			s.fatalErr.Store(fmt.Sprintf("NDIS watch failed: %v", err))
			_ = s.setTrusted(false)
			return
		}
		if ev == windows.WAIT_OBJECT_0 || s.closed.Load() {
			return
		}

		now := time.Now()
		if now.Sub(routeAt) >= routeEvery {
			routeAt = now
			s.armPacketEvent()
			if from := internetSource(); from != probes.from {
				// Windows does not announce every new address or route.
				_ = s.refreshAdapters()
				probes.open(from, s.sourceKind(from))
				s.proof.restart()
				_ = s.setTrusted(false)
			}
		}
		probing := probes.send(s.proof, now)
		_ = windows.SetEvent(s.packetEvent) // so that readLoop looks for them

		if s.judge(probing) {
			retakeAt = time.Time{}
		} else if !now.Before(retakeAt) {
			retakeAt = now.Add(retakeEvery)
			_ = s.refreshAdapters()
		}
	}
}

// armPacketEvent makes the driver wake readLoop again, because it keeps only the
// event that some program set last. During a theft that would hide the thief.
func (s *Session) armPacketEvent() {
	s.adaptersMu.Lock()
	defer s.adaptersMu.Unlock()
	if s.closed.Load() || !s.trusted {
		return
	}
	for _, a := range s.adapters {
		_ = s.api.SetPacketEvent(a.handle, s.packetEvent)
	}
}

// judge lets apps in or out, and reports whether every adapter is still in the
// mode that chori set.
func (s *Session) judge(probing bool) bool {
	s.adaptersMu.Lock()
	defer s.adaptersMu.Unlock()
	if s.closed.Load() {
		return true
	}
	inPlace := len(s.adapters) > 0 && !slices.ContainsFunc(s.adapters, func(a attachedAdapter) bool {
		mode, err := s.adapterMode(a.handle)
		return err != nil || mode != tunnelMode
	})
	if !inPlace {
		s.proof.restart()
	}
	trusted := inPlace && (!probing || s.proof.holds(s.trusted))
	if s.trusted && !trusted {
		s.proof.stolen(time.Now())
	}
	_ = s.setTrustedLocked(trusted)
	return inPlace
}

func (s *Session) setTrusted(trusted bool) error {
	s.adaptersMu.Lock()
	defer s.adaptersMu.Unlock()
	return s.setTrustedLocked(trusted)
}

func (s *Session) setTrustedLocked(trusted bool) error {
	if trusted == s.trusted {
		return nil
	}
	s.trusted = trusted
	return s.grantLocked()
}

// grantLocked gives apps the captured interfaces, or none while capture is
// blocked or not proven.
func (s *Session) grantLocked() error {
	var luids []uint64
	if s.trusted && !s.blocked.Load() {
		luids = s.usable
	}
	if err := s.allow(luids); err != nil {
		s.fatalErr.Store(fmt.Sprintf("kill switch failed: %v", err))
		return fmt.Errorf("allow captured adapters: %w", err)
	}
	return nil
}

// awaitProof waits until apps can use the tunnel.
func (s *Session) awaitProof() error {
	for deadline := time.Now().Add(proveWithin); ; time.Sleep(10 * time.Millisecond) {
		err := s.Health()
		if err == nil || !errors.Is(err, errCaptureTaken) || time.Now().After(deadline) {
			return err
		}
	}
}

// adapterMode reads the mode. GetAdapterMode of ndisapi-go would set it to 0.
func (s *Session) adapterMode(h ndisapi.Handle) (uint32, error) {
	mode := ndisapi.AdapterMode{AdapterHandle: h}
	size := uint32(unsafe.Sizeof(mode))
	var got uint32
	err := s.api.DeviceIoControl(ndisapi.IOCTL_NDISRD_GET_ADAPTER_MODE,
		unsafe.Pointer(&mode), size, unsafe.Pointer(&mode), size, &got, nil)
	return mode.Flags, err
}

// sourceKind returns the type of the captured interface that has this address,
// or 0 if there is none.
func (s *Session) sourceKind(from netip.Addr) uint32 {
	s.adaptersMu.RLock()
	defer s.adaptersMu.RUnlock()
	return s.sources[from]
}

// internetSource is the address that Windows uses for internet traffic. It is
// invalid while there is no route.
func internetSource() netip.Addr {
	conn, err := net.Dial("udp4", "1.1.1.1:53") // sends nothing
	if err != nil {
		return netip.Addr{}
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
}

// probeSender sends probes the way that internet traffic goes.
type probeSender struct {
	from netip.Addr
	conn *net.UDPConn
	to   []netip.AddrPort // the first one that works is kept
}

func (p *probeSender) open(from netip.Addr, kind uint32) {
	p.close()
	p.from, p.to = from, nil
	if kind == 0 {
		return
	}
	conn, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(from, 0)))
	if err != nil {
		p.from = netip.Addr{} // try again soon
		return
	}
	p.conn = conn
	// A broadcast needs no answer from the router, but a PPP link has none.
	p.to = []netip.AddrPort{netip.AddrPortFrom(broadcastIPv4, probePort), netip.AddrPortFrom(probeNowhere, probePort)}
	if kind == windows.IF_TYPE_PPP {
		slices.Reverse(p.to)
	}
}

// send reports whether probes can prove anything here.
func (p *probeSender) send(proof *captureProof, now time.Time) bool {
	for p.conn != nil && len(p.to) > 0 {
		if _, err := p.conn.WriteToUDPAddrPort(proof.next(now), p.to[0]); err == nil {
			return true
		}
		proof.cancel()
		p.to = p.to[1:]
	}
	return false
}

func (p *probeSender) close() {
	if p.conn != nil {
		_ = p.conn.Close()
		p.conn = nil
	}
}
