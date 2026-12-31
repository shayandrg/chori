//go:build windows

package winvpn

import (
	"context"
	"io"
	"net"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/choriconnect/chori-core/pkg/applog"
	"github.com/xtls/xray-core/common/buf"
	c "github.com/xtls/xray-core/common/ctx"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/log"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/session"
	xraycore "github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/policy"
	"github.com/xtls/xray-core/features/routing"
	routing_session "github.com/xtls/xray-core/features/routing/session"
	"github.com/xtls/xray-core/transport"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/checksum"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv6"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"
)

const (
	defaultNIC  tcpip.NICID = 1
	stackMTU    uint32      = 1496
	tcpRXBufMax int         = 8 << 20
	tcpTXBufMax int         = 6 << 20
)

// gvisorBridge adapts raw L3 IP packets from the card into gVisor's TCP/IP stack
// and dispatches every TCP and UDP (including DNS) stream through Xray's router.
type gvisorBridge struct {
	coreMu     sync.RWMutex
	ctx        context.Context
	cancel     context.CancelFunc
	dispatcher routing.Dispatcher
	policyMgr  policy.Manager
	onWriteL3  func(l3 []byte)

	ep                               *linkEndpoint
	stack                            *stack.Stack
	udpHandler                       *udpConnHandler
	mu                               sync.Mutex
	closed                           bool
	activeConns                      map[net.Conn]tcpip.Endpoint
	tunneled, direct, owned, refused atomic.Int64 // connections, for the log

	ownConns map[net.Conn]tcpip.Endpoint // chori's own, kept when the tunnel changes

	programs programs
	apps     Apps
	// nameServers answer for other programs while there is no tunnel.
	nameServers func() []string
	names       nameHedge
	life        context.Context
	end         context.CancelFunc
}

func newGVisorBridge(
	parentCtx context.Context,
	inst *xraycore.Instance,
	dispatcher routing.Dispatcher,
	policyMgr policy.Manager,
	onWriteL3 func(l3 []byte),
) (*gvisorBridge, error) {
	if inst != nil && xraycore.FromContext(parentCtx) != inst {
		parentCtx = context.WithValue(parentCtx, xraycore.XrayKey(1), inst)
	}
	ctx, cancel := context.WithCancel(parentCtx)
	life, end := context.WithCancel(context.Background())
	b := &gvisorBridge{
		programs:    windowsPrograms,
		nameServers: func() []string { return nil },
		life:        life,
		end:         end,
		ownConns:    make(map[net.Conn]tcpip.Endpoint),
		ctx:         ctx,
		cancel:      cancel,
		dispatcher:  dispatcher,
		policyMgr:   policyMgr,
		onWriteL3:   onWriteL3,
		activeConns: make(map[net.Conn]tcpip.Endpoint),
	}
	b.ep = &linkEndpoint{
		mtu:       stackMTU,
		onWriteL3: onWriteL3,
	}

	opts := stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol, ipv6.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
		HandleLocal:        false,
	}
	ipStack := stack.New(opts)
	if err := ipStack.CreateNIC(defaultNIC, b.ep); err != nil {
		cancel()
		return nil, errors.New(err.String())
	}
	ipStack.SetRouteTable([]tcpip.Route{
		{Destination: header.IPv4EmptySubnet, NIC: defaultNIC},
		{Destination: header.IPv6EmptySubnet, NIC: defaultNIC},
	})
	if err := ipStack.SetSpoofing(defaultNIC, true); err != nil {
		ipStack.Close()
		cancel()
		return nil, errors.New(err.String())
	}
	if err := ipStack.SetPromiscuousMode(defaultNIC, true); err != nil {
		ipStack.Close()
		cancel()
		return nil, errors.New(err.String())
	}

	cOpt := tcpip.CongestionControlOption("cubic")
	ipStack.SetTransportProtocolOption(tcp.ProtocolNumber, &cOpt)
	sOpt := tcpip.TCPSACKEnabled(true)
	ipStack.SetTransportProtocolOption(tcp.ProtocolNumber, &sOpt)
	mOpt := tcpip.TCPModerateReceiveBufferOption(true)
	ipStack.SetTransportProtocolOption(tcp.ProtocolNumber, &mOpt)
	rOpt := tcpip.TCPRecovery(0)
	ipStack.SetTransportProtocolOption(tcp.ProtocolNumber, &rOpt)
	ipStack.SetTransportProtocolOption(tcp.ProtocolNumber, &tcpip.TCPReceiveBufferSizeRangeOption{
		Min:     tcp.MinBufferSize,
		Default: tcp.DefaultSendBufferSize,
		Max:     tcpRXBufMax,
	})
	ipStack.SetTransportProtocolOption(tcp.ProtocolNumber, &tcpip.TCPSendBufferSizeRangeOption{
		Min:     tcp.MinBufferSize,
		Default: tcp.DefaultReceiveBufferSize,
		Max:     tcpTXBufMax,
	})

	tcpFwd := tcp.NewForwarder(ipStack, 0, 65535, func(r *tcp.ForwarderRequest) {
		go func(r *tcp.ForwarderRequest) {
			var wq waiter.Queue
			id := r.ID()
			ep, err := r.CreateEndpoint(&wq)
			if err != nil {
				r.Complete(true)
				return
			}
			r.Complete(false)
			ep.SocketOptions().SetKeepAlive(false)
			ep.SocketOptions().SetReuseAddress(true)
			ep.SocketOptions().SetReusePort(true)

			conn := gonet.NewTCPConn(&wq, ep)
			b.handleConnection(
				conn,
				ep,
				xnet.TCPDestination(xnet.IPAddress(id.LocalAddress.AsSlice()), xnet.Port(id.LocalPort)),
			)
			ep.Close()
		}(r)
	})
	ipStack.SetTransportProtocolHandler(tcp.ProtocolNumber, tcpFwd.HandlePacket)

	b.udpHandler = newUDPConnHandler(
		func(conn net.Conn, dst xnet.Destination) {
			b.handleConnection(conn, nil, dst)
		},
		func(payload []byte, src, dst xnet.Destination) error {
			return writeRawUDPPacket(ipStack, payload, src, dst)
		},
		b.resetOrphan,
	)
	ipStack.SetTransportProtocolHandler(udp.ProtocolNumber, func(id stack.TransportEndpointID, pkt *stack.PacketBuffer) bool {
		data := pkt.Data().AsRange().ToSlice()
		if len(data) == 0 {
			return true // Xray cannot carry it, and false would say that the port is closed
		}
		src := xnet.UDPDestination(xnet.IPAddress(id.RemoteAddress.AsSlice()), xnet.Port(id.RemotePort))
		dst := xnet.UDPDestination(xnet.IPAddress(id.LocalAddress.AsSlice()), xnet.Port(id.LocalPort))
		return b.udpHandler.HandlePacket(src, dst, data)
	})

	b.stack = ipStack
	return b, nil
}

func (b *gvisorBridge) DeliverL3(l3 []byte) {
	if len(l3) == 0 {
		return
	}
	b.ep.DeliverL3(l3)
}

// resetOrphan makes the program behind a QUIC packet of a lost connection
// connect again. It returns false for chori's own packets, which must go on.
func (b *gvisorBridge) resetOrphan(src, dst xnet.Destination, payload []byte) bool {
	if pid, known := b.programs.owner(ProtoUDP, flowAddr(src), flowAddr(dst)); known && b.programs.own(pid) {
		return false
	}
	_ = writeRawICMPPortUnreachable(b.stack, src, dst, payload)
	return true
}

type tcpResetTarget struct {
	conn net.Conn
	ep   tcpip.Endpoint
}

func (b *gvisorBridge) handleConnection(conn net.Conn, ep tcpip.Endpoint, destination xnet.Destination) {
	origConn := conn
	// A connection that is reset forgets its address, so read it only once.
	from := origConn.RemoteAddr()
	if from == nil {
		_ = origConn.Close()
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		_ = origConn.Close()
		return
	}
	b.activeConns[origConn] = ep
	b.mu.Unlock()

	defer func() {
		b.mu.Lock()
		delete(b.activeConns, origConn)
		delete(b.ownConns, origConn)
		b.mu.Unlock()
		_ = origConn.Close()
	}()

	b.coreMu.RLock()
	baseCtx := b.ctx
	disp := b.dispatcher
	pm := b.policyMgr
	apps := b.apps
	b.coreMu.RUnlock()

	flow := b.programs.judge(b.life, origConn, addrPort(from), destination, apps, disp != nil)
	switch {
	case flow.verdict == drop:
		b.refused.Add(1)
	case flow.own:
		b.owned.Add(1)
	case flow.verdict == relay:
		b.direct.Add(1)
	default:
		b.tunneled.Add(1)
	}
	switch flow.verdict {
	case drop:
		if ep != nil {
			ep.Abort()
		}
		if udp, ok := origConn.(*udpConn); ok {
			udp.swallow(b.life)
		}
		return
	case relay:
		b.relay(origConn, ep, destination, flow.own)
		return
	}
	ctx, cancel := context.WithCancel(baseCtx)
	defer cancel()
	if udp, ok := origConn.(*udpConn); ok && flow.names {
		b.names.hedge(ctx, udp, b.nameServers)
	}
	ctx = c.ContextWithID(ctx, session.NewID())

	source := xnet.DestinationFromAddr(from)
	inbound := session.Inbound{
		Name:          "tun",
		Tag:           flow.tag,
		CanSpliceCopy: 3,
		Source:        source,
		User: &protocol.MemoryUser{
			Level: 0,
		},
	}
	ctx = session.ContextWithInbound(ctx, &inbound)
	sessionContent := &session.Content{
		SniffingRequest: session.SniffingRequest{
			Enabled:                        true,
			OverrideDestinationForProtocol: []string{"http", "tls", "quic"},
			// Finding the name's address again would need the tunnel, which must
			// not matter to a program that does not use it.
			RouteOnly: apps != nil && flow.tag == TagAny,
		},
	}
	ctx = session.ContextWithContent(ctx, sessionContent)
	ctx = session.SubContextFromMuxInbound(ctx)

	dispatchConn := origConn
	if destination.Network == xnet.Network_UDP {
		domain, buffered, preErr := preSniffQUICFlow(ctx, origConn)
		if len(buffered) > 0 {
			dispatchConn = &replayPreReadConn{
				Conn:     origConn,
				buffered: buffered,
			}
		} else if preErr != nil {
			return
		}
		if domain != "" {
			sessionContent.Protocol = "quic"
			sessionContent.SniffingRequest.Enabled = false
			domainDst := xnet.UDPDestination(xnet.ParseAddress(domain), destination.Port)
			routeTag := ""
			if inst := xraycore.FromContext(baseCtx); inst != nil {
				if r, ok := inst.GetFeature(routing.RouterType()).(routing.Router); ok && r != nil {
					rc := &routing_session.Context{
						Inbound: &inbound,
						Outbound: &session.Outbound{
							OriginalTarget: destination,
							Target:         destination,
							RouteTarget:    domainDst,
						},
						Content: sessionContent,
					}
					if route, err := r.PickRoute(rc); err == nil && route != nil {
						routeTag = route.GetOutboundTag()
					}
				}
			}
			if routeTag != "" {
				ctx = session.SetForcedOutboundTagToContext(ctx, routeTag)
			}
			if routeTag == "" || (routeTag != "direct" && routeTag != "block") {
				destination = domainDst
				if uConn, ok := origConn.(*udpConn); ok {
					uConn.pinSrcAddr = true
				}
			}
			log.Record(&log.GeneralMessage{
				Severity: log.Severity_Info,
				Content:  "winvpn: pre-sniffed QUIC domain " + domain + " -> detour [" + routeTag + "]",
			})
		}
	}

	ctx = log.ContextWithAccessMessage(ctx, &log.AccessMessage{
		From:   inbound.Source,
		To:     destination,
		Status: log.AccessAccepted,
		Reason: "",
	})

	var reader buf.Reader = buf.NewReader(dispatchConn)
	if pm != nil {
		reader = &buf.TimeoutWrapperReader{Reader: reader}
	}
	link := &transport.Link{
		Reader: reader,
		Writer: buf.NewWriter(origConn),
	}
	_ = disp.DispatchLink(ctx, destination, link)
}

// relay carries a connection outside the tunnel.
func (b *gvisorBridge) relay(conn net.Conn, ep tcpip.Endpoint, destination xnet.Destination, own bool) {
	if own {
		b.mu.Lock()
		if _, active := b.activeConns[conn]; !active {
			b.mu.Unlock()
			return
		}
		delete(b.activeConns, conn)
		b.ownConns[conn] = ep
		b.mu.Unlock()
		if udp, ok := conn.(*udpConn); ok {
			udp.own.Store(true)
		}
	}
	addr, ok := netip.AddrFromSlice(destination.Address.IP())
	if !ok {
		return
	}
	dst := netip.AddrPortFrom(addr.Unmap(), uint16(destination.Port))
	if dst.Addr() == cardDNS {
		// Only the tunnel answers there.
		if udp, ok := conn.(*udpConn); ok {
			relayNames(b.life, udp, b.nameServers, dst.Port())
			return
		}
		servers := b.nameServers()
		if len(servers) == 0 {
			return
		}
		server, err := netip.ParseAddr(servers[0])
		if err != nil {
			return
		}
		dst = netip.AddrPortFrom(server, dst.Port())
	}
	if own {
		began := time.Now()
		applog.Logf("chori's own %s %s -> %s came in over the card", destination.Network.SystemString(), conn.RemoteAddr(), dst)
		defer func() {
			applog.Logf("chori's own %s -> %s ended after %v", destination.Network.SystemString(), dst, time.Since(began).Round(time.Millisecond))
		}()
	}
	relayDirect(b.life, conn, dst, destination.Network)
}

// SwapCore atomically switches the active Xray instance/dispatcher and resets
// existing TCP/UDP connections so updated routing rules take effect immediately.
func (b *gvisorBridge) SwapCore(inst *xraycore.Instance, dispatcher routing.Dispatcher, policyMgr policy.Manager, apps Apps) {
	parentCtx := context.Background()
	if inst != nil {
		parentCtx = context.WithValue(parentCtx, xraycore.XrayKey(1), inst)
	}
	nextCtx, nextCancel := context.WithCancel(parentCtx)

	b.coreMu.Lock()
	oldCancel := b.cancel
	b.ctx = nextCtx
	b.cancel = nextCancel
	b.dispatcher = dispatcher
	b.policyMgr = policyMgr
	b.apps = apps
	b.coreMu.Unlock()

	b.ResetActiveConnections()
	if oldCancel != nil {
		oldCancel()
	}
}

// Block ends the tunnel. Programs that do not use it keep their network.
func (b *gvisorBridge) Block(apps Apps) {
	b.SwapCore(nil, nil, nil, apps)
}

// ResetActiveConnections aborts live TCP endpoints (emitting TCP RSTs) and resets
// active UDP sockets (emitting ICMP Port Unreachable) while the card is still up.
func (b *gvisorBridge) ResetActiveConnections() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	conns := make([]tcpResetTarget, 0, len(b.activeConns))
	for conn, ep := range b.activeConns {
		conns = append(conns, tcpResetTarget{conn: conn, ep: ep})
	}
	b.mu.Unlock()

	// Reset active UDP flows FIRST (sending ICMP Port Unreachable) before
	// closing activeConns, because closing an *udpConn removes it from udpHandler.
	if b.udpHandler != nil {
		b.udpHandler.reset(func(src, dst xnet.Destination) {
			if b.stack != nil {
				_ = writeRawICMPPortUnreachable(b.stack, src, dst, nil)
			}
		})
	}
	for _, item := range conns {
		if item.ep != nil {
			item.ep.Abort()
		}
		_ = item.conn.Close()
	}
}

func (b *gvisorBridge) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	conns := make([]tcpResetTarget, 0, len(b.activeConns)+len(b.ownConns))
	for _, open := range []map[net.Conn]tcpip.Endpoint{b.activeConns, b.ownConns} {
		for conn, ep := range open {
			conns = append(conns, tcpResetTarget{conn: conn, ep: ep})
		}
	}
	b.mu.Unlock()
	b.end()

	b.coreMu.Lock()
	cancel := b.cancel
	b.cancel = nil
	b.dispatcher = nil
	b.policyMgr = nil
	b.coreMu.Unlock()
	if cancel != nil {
		cancel()
	}

	for _, item := range conns {
		if item.ep != nil {
			item.ep.Abort()
		}
		_ = item.conn.Close()
	}
	if b.udpHandler != nil {
		b.udpHandler.CloseAll()
	}
	if b.stack != nil {
		b.ep.Attach(nil)
		b.stack.Close()
		for _, ep := range b.stack.CleanupEndpoints() {
			ep.Abort()
		}
	}
}

func writeRawUDPPacket(ipStack *stack.Stack, payload []byte, src xnet.Destination, dst xnet.Destination) error {
	udpLen := header.UDPMinimumSize + len(payload)
	srcIP := tcpip.AddrFromSlice(src.Address.IP())
	dstIP := tcpip.AddrFromSlice(dst.Address.IP())

	isIPv4 := dst.Address.Family().IsIPv4()
	ipHdrSize := header.IPv6MinimumSize
	ipProto := header.IPv6ProtocolNumber
	if isIPv4 {
		ipHdrSize = header.IPv4MinimumSize
		ipProto = header.IPv4ProtocolNumber
	}

	pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{
		ReserveHeaderBytes: ipHdrSize + header.UDPMinimumSize,
		Payload:            buffer.MakeWithData(payload),
	})
	defer pkt.DecRef()

	udpHdr := header.UDP(pkt.TransportHeader().Push(header.UDPMinimumSize))
	udpHdr.Encode(&header.UDPFields{
		SrcPort: uint16(src.Port),
		DstPort: uint16(dst.Port),
		Length:  uint16(udpLen),
	})
	xsum := header.PseudoHeaderChecksum(header.UDPProtocolNumber, srcIP, dstIP, uint16(udpLen))
	sum := ^udpHdr.CalculateChecksum(checksum.Checksum(payload, xsum))
	if sum == 0 {
		sum = 0xffff // 0 stands for "no checksum", which IPv6 rejects
	}
	udpHdr.SetChecksum(sum)

	if isIPv4 {
		ipHdr := header.IPv4(pkt.NetworkHeader().Push(header.IPv4MinimumSize))
		ipHdr.Encode(&header.IPv4Fields{
			TotalLength: uint16(header.IPv4MinimumSize + udpLen),
			TTL:         64,
			Protocol:    uint8(header.UDPProtocolNumber),
			SrcAddr:     srcIP,
			DstAddr:     dstIP,
		})
		ipHdr.SetChecksum(^ipHdr.CalculateChecksum())
	} else {
		ipHdr := header.IPv6(pkt.NetworkHeader().Push(header.IPv6MinimumSize))
		ipHdr.Encode(&header.IPv6Fields{
			PayloadLength:     uint16(udpLen),
			TransportProtocol: header.UDPProtocolNumber,
			HopLimit:          64,
			SrcAddr:           srcIP,
			DstAddr:           dstIP,
		})
	}

	if err := ipStack.WriteRawPacket(defaultNIC, ipProto, buffer.MakeWithView(pkt.ToView())); err != nil {
		return errors.New("write raw udp packet: ", err.String())
	}
	return nil
}

// writeRawICMPPortUnreachable emits an ICMPv4 Type 3 Code 3 or ICMPv6 Type 1 Code 4
// error back to Windows MSTCP so connected UDP sockets (such as browser HTTP/3 QUIC)
// reset immediately instead of lingering across routing rule changes or reconnects.
func writeRawICMPPortUnreachable(ipStack *stack.Stack, origSrc, origDst xnet.Destination, origPayload []byte) error {
	if ipStack == nil || origSrc.Address.Family() != origDst.Address.Family() {
		return nil
	}
	isIPv4 := origSrc.Address.Family().IsIPv4()
	if !isIPv4 && !origSrc.Address.Family().IsIPv6() {
		return nil
	}
	origSrcIP := tcpip.AddrFromSlice(origSrc.Address.IP())
	origDstIP := tcpip.AddrFromSlice(origDst.Address.IP())

	payloadSample := origPayload
	if len(payloadSample) > 8 {
		payloadSample = payloadSample[:8]
	}

	var innerPkt []byte
	if isIPv4 {
		udpLen := header.UDPMinimumSize + len(origPayload)
		innerLen := header.IPv4MinimumSize + header.UDPMinimumSize + len(payloadSample)
		innerPkt = make([]byte, innerLen)
		ipHdr := header.IPv4(innerPkt[:header.IPv4MinimumSize])
		ipHdr.Encode(&header.IPv4Fields{
			TotalLength: uint16(header.IPv4MinimumSize + udpLen),
			TTL:         64,
			Protocol:    uint8(header.UDPProtocolNumber),
			SrcAddr:     origSrcIP,
			DstAddr:     origDstIP,
		})
		ipHdr.SetChecksum(^ipHdr.CalculateChecksum())
		udpHdr := header.UDP(innerPkt[header.IPv4MinimumSize : header.IPv4MinimumSize+header.UDPMinimumSize])
		udpHdr.Encode(&header.UDPFields{
			SrcPort: uint16(origSrc.Port),
			DstPort: uint16(origDst.Port),
			Length:  uint16(udpLen),
		})
		copy(innerPkt[header.IPv4MinimumSize+header.UDPMinimumSize:], payloadSample)

		icmpLen := header.ICMPv4MinimumSize + len(innerPkt)
		pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{
			ReserveHeaderBytes: header.IPv4MinimumSize + header.ICMPv4MinimumSize,
			Payload:            buffer.MakeWithData(innerPkt),
		})
		defer pkt.DecRef()

		icmpHdr := header.ICMPv4(pkt.TransportHeader().Push(header.ICMPv4MinimumSize))
		icmpHdr.SetType(header.ICMPv4DstUnreachable)
		icmpHdr.SetCode(header.ICMPv4PortUnreachable)
		icmpHdr.SetChecksum(0)
		xsum := checksum.Checksum(icmpHdr, 0)
		xsum = checksum.Checksum(innerPkt, xsum)
		icmpHdr.SetChecksum(^xsum)

		outerIP := header.IPv4(pkt.NetworkHeader().Push(header.IPv4MinimumSize))
		outerIP.Encode(&header.IPv4Fields{
			TotalLength: uint16(header.IPv4MinimumSize + icmpLen),
			TTL:         64,
			Protocol:    uint8(header.ICMPv4ProtocolNumber),
			SrcAddr:     origDstIP,
			DstAddr:     origSrcIP,
		})
		outerIP.SetChecksum(^outerIP.CalculateChecksum())

		if err := ipStack.WriteRawPacket(defaultNIC, header.IPv4ProtocolNumber, buffer.MakeWithView(pkt.ToView())); err != nil {
			return errors.New("write icmpv4 port unreachable: ", err.String())
		}
		return nil
	}

	udpLen := header.UDPMinimumSize + len(origPayload)
	innerLen := header.IPv6MinimumSize + header.UDPMinimumSize + len(payloadSample)
	innerPkt = make([]byte, innerLen)
	ip6Hdr := header.IPv6(innerPkt[:header.IPv6MinimumSize])
	ip6Hdr.Encode(&header.IPv6Fields{
		PayloadLength:     uint16(udpLen),
		TransportProtocol: header.UDPProtocolNumber,
		HopLimit:          64,
		SrcAddr:           origSrcIP,
		DstAddr:           origDstIP,
	})
	udpHdr := header.UDP(innerPkt[header.IPv6MinimumSize : header.IPv6MinimumSize+header.UDPMinimumSize])
	udpHdr.Encode(&header.UDPFields{
		SrcPort: uint16(origSrc.Port),
		DstPort: uint16(origDst.Port),
		Length:  uint16(udpLen),
	})
	copy(innerPkt[header.IPv6MinimumSize+header.UDPMinimumSize:], payloadSample)

	icmpLen := header.ICMPv6MinimumSize + len(innerPkt)
	pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{
		ReserveHeaderBytes: header.IPv6MinimumSize + header.ICMPv6MinimumSize,
		Payload:            buffer.MakeWithData(innerPkt),
	})
	defer pkt.DecRef()

	icmpHdr := header.ICMPv6(pkt.TransportHeader().Push(header.ICMPv6MinimumSize))
	icmpHdr.SetType(header.ICMPv6DstUnreachable)
	icmpHdr.SetCode(header.ICMPv6PortUnreachable)
	icmpHdr.SetChecksum(0)
	xsum := header.PseudoHeaderChecksum(header.ICMPv6ProtocolNumber, origDstIP, origSrcIP, uint16(icmpLen))
	xsum = checksum.Checksum(icmpHdr, xsum)
	xsum = checksum.Checksum(innerPkt, xsum)
	icmpHdr.SetChecksum(^xsum)

	outerIP6 := header.IPv6(pkt.NetworkHeader().Push(header.IPv6MinimumSize))
	outerIP6.Encode(&header.IPv6Fields{
		PayloadLength:     uint16(icmpLen),
		TransportProtocol: header.ICMPv6ProtocolNumber,
		HopLimit:          64,
		SrcAddr:           origDstIP,
		DstAddr:           origSrcIP,
	})

	if err := ipStack.WriteRawPacket(defaultNIC, header.IPv6ProtocolNumber, buffer.MakeWithView(pkt.ToView())); err != nil {
		return errors.New("write icmpv6 port unreachable: ", err.String())
	}
	return nil
}

type linkEndpoint struct {
	mtu       uint32
	onWriteL3 func(l3 []byte)

	mu         sync.RWMutex
	dispatcher stack.NetworkDispatcher
}

var _ stack.LinkEndpoint = (*linkEndpoint)(nil)

func (e *linkEndpoint) MTU() uint32                             { return e.mtu }
func (e *linkEndpoint) SetMTU(_ uint32)                         {}
func (e *linkEndpoint) MaxHeaderLength() uint16                 { return 0 }
func (e *linkEndpoint) LinkAddress() tcpip.LinkAddress          { return "" }
func (e *linkEndpoint) SetLinkAddress(_ tcpip.LinkAddress)      {}
func (e *linkEndpoint) Wait()                                   {}
func (e *linkEndpoint) ARPHardwareType() header.ARPHardwareType { return header.ARPHardwareNone }
func (e *linkEndpoint) AddHeader(_ *stack.PacketBuffer)         {}
func (e *linkEndpoint) ParseHeader(_ *stack.PacketBuffer) bool  { return true }
func (e *linkEndpoint) SetOnCloseAction(_ func())               {}
func (e *linkEndpoint) Capabilities() stack.LinkEndpointCapabilities {
	// The packets never left this PC, so there is nothing to verify.
	return stack.CapabilityRXChecksumOffload
}

func (e *linkEndpoint) Attach(dispatcher stack.NetworkDispatcher) {
	e.mu.Lock()
	e.dispatcher = dispatcher
	e.mu.Unlock()
}

func (e *linkEndpoint) IsAttached() bool {
	e.mu.RLock()
	ok := e.dispatcher != nil
	e.mu.RUnlock()
	return ok
}

func (e *linkEndpoint) Close() {
	e.Attach(nil)
}

func (e *linkEndpoint) DeliverL3(l3 []byte) {
	if len(l3) == 0 {
		return
	}
	var netProto tcpip.NetworkProtocolNumber
	switch l3[0] >> 4 {
	case 4:
		netProto = header.IPv4ProtocolNumber
	case 6:
		netProto = header.IPv6ProtocolNumber
	default:
		return
	}

	e.mu.RLock()
	dispatcher := e.dispatcher
	e.mu.RUnlock()
	if dispatcher == nil {
		return
	}

	pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{
		Payload:           buffer.MakeWithData(l3),
		IsForwardedPacket: true,
	})
	dispatcher.DeliverNetworkPacket(netProto, pkt)
	pkt.DecRef()
}

func (e *linkEndpoint) WritePackets(list stack.PacketBufferList) (int, tcpip.Error) {
	n := 0
	for _, pkt := range list.AsSlice() {
		if e.onWriteL3 != nil {
			v := pkt.ToView()
			e.onWriteL3(v.AsSlice())
			v.Release()
		}
		n++
	}
	return n, nil
}

type udpFlowKey struct {
	src xnet.Destination
	dst xnet.Destination
}

type udpConnHandler struct {
	mu               sync.Mutex
	conns            map[udpFlowKey]*udpConn
	handleConnection func(conn net.Conn, dest xnet.Destination)
	writePacket      func(data []byte, src, dst xnet.Destination) error
	resetOrphan      func(src, dst xnet.Destination, payload []byte) bool // false lets the packet through
}

func newUDPConnHandler(
	handleConnection func(conn net.Conn, dest xnet.Destination),
	writePacket func(data []byte, src, dst xnet.Destination) error,
	resetOrphan func(src, dst xnet.Destination, payload []byte) bool,
) *udpConnHandler {
	return &udpConnHandler{
		conns:            make(map[udpFlowKey]*udpConn),
		handleConnection: handleConnection,
		writePacket:      writePacket,
		resetOrphan:      resetOrphan,
	}
}

func isOrphanQUICShortHeader(dstPort uint16, data []byte) bool {
	// RFC 9000 1-RTT Short Header: Header Form=0 (0x80) and Fixed Bit=1 (0x40),
	// at least 21 bytes (flags + DCID + PN + AEAD tag). New QUIC connections
	// always open with a Long Header Initial ((data[0] & 0x80) != 0).
	return dstPort == 443 && len(data) >= 21 && (data[0]&0xC0) == 0x40
}

func (u *udpConnHandler) HandlePacket(src, dst xnet.Destination, data []byte) bool {
	key := udpFlowKey{src: src, dst: dst}
	u.mu.Lock()
	conn, found := u.conns[key]
	if !found && u.resetOrphan != nil && isOrphanQUICShortHeader(dst.Port.Value(), data) {
		u.mu.Unlock()
		if u.resetOrphan(src, dst, data) {
			return true
		}
		u.mu.Lock()
		conn, found = u.conns[key]
	}
	if !found {
		conn = &udpConn{
			handler: u,
			egress:  make(chan []byte, 64),
			done:    make(chan struct{}),
			src:     src,
			dst:     dst,
		}
		u.conns[key] = conn
		go u.handleConnection(conn, dst)
	}
	u.mu.Unlock()

	cp := make([]byte, len(data))
	copy(cp, data)
	select {
	case conn.egress <- cp:
	case <-conn.done:
	default:
	}
	return true
}

func (u *udpConnHandler) remove(src, dst xnet.Destination) {
	key := udpFlowKey{src: src, dst: dst}
	u.mu.Lock()
	conn, found := u.conns[key]
	if found {
		delete(u.conns, key)
	}
	u.mu.Unlock()
	if found {
		conn.closeSignal()
	}
}

func (u *udpConnHandler) CloseAll() {
	u.closeWhere(func(*udpConn) bool { return true }, nil)
}

// reset closes everything but chori's own connections.
func (u *udpConnHandler) reset(resetFn func(src, dst xnet.Destination)) {
	u.closeWhere(func(c *udpConn) bool { return !c.own.Load() }, resetFn)
}

func (u *udpConnHandler) closeWhere(pick func(*udpConn) bool, resetFn func(src, dst xnet.Destination)) {
	u.mu.Lock()
	all := make([]*udpConn, 0, len(u.conns))
	for k, c := range u.conns {
		if !pick(c) {
			continue
		}
		all = append(all, c)
		delete(u.conns, k)
	}
	u.mu.Unlock()
	for _, c := range all {
		c.closeSignal()
		if resetFn != nil {
			resetFn(c.src, c.dst)
		}
	}
}

type udpConn struct {
	net.Conn
	handler    *udpConnHandler
	egress     chan []byte
	done       chan struct{}
	closeOnce  sync.Once
	src        xnet.Destination
	dst        xnet.Destination
	pinSrcAddr bool
	own        atomic.Bool
	again      [][]byte // read once already, only used by the reader

	// Called for each packet that a reader takes and that goes back, if set.
	asked    func([]byte)
	answered func([]byte)
}

func (c *udpConn) readDatagram(ctx context.Context, hasDeadline bool, deadline time.Time) ([]byte, error) {
	data, err := c.nextDatagram(ctx, hasDeadline, deadline)
	if err == nil && c.asked != nil {
		c.asked(data)
	}
	return data, err
}

func (c *udpConn) nextDatagram(ctx context.Context, hasDeadline bool, deadline time.Time) ([]byte, error) {
	if len(c.again) > 0 {
		data := c.again[0]
		c.again = c.again[1:]
		return data, nil
	}
	select {
	case data := <-c.egress:
		return data, nil
	default:
	}
	if !hasDeadline {
		select {
		case <-c.done:
			return nil, io.EOF
		case <-ctx.Done():
			return nil, ctx.Err()
		case data := <-c.egress:
			return data, nil
		}
	}
	wait := time.Until(deadline)
	if wait <= 0 {
		return nil, os.ErrDeadlineExceeded
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-c.done:
		return nil, io.EOF
	case <-ctx.Done():
		return nil, ctx.Err()
	case data := <-c.egress:
		return data, nil
	case <-timer.C:
		return nil, os.ErrDeadlineExceeded
	}
}

// swallow drops packets for a moment, so that a program that keeps sending is
// not looked up for each one.
func (c *udpConn) swallow(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	for {
		if _, err := c.readDatagram(ctx, false, time.Time{}); err != nil {
			return
		}
	}
}

func (c *udpConn) closeSignal() {
	c.closeOnce.Do(func() {
		close(c.done)
	})
}

func (c *udpConn) Read(p []byte) (int, error) {
	if len(c.again) > 0 {
		n := copy(p, c.again[0])
		c.again = c.again[1:]
		return n, nil
	}
	select {
	case <-c.done:
		return 0, io.EOF
	case data := <-c.egress:
		if c.asked != nil {
			c.asked(data)
		}
		n := copy(p, data)
		return n, nil
	}
}

func (c *udpConn) Write(p []byte) (int, error) {
	if err := c.handler.writePacket(p, c.dst, c.src); err != nil {
		return 0, nil
	}
	return len(p), nil
}

func (c *udpConn) WriteMultiBuffer(mb buf.MultiBuffer) error {
	defer buf.ReleaseMulti(mb)
	for _, b := range mb {
		if c.answered != nil {
			c.answered(b.Bytes())
		}
		dst := c.dst
		if !c.pinSrcAddr && b.UDP != nil {
			dst = *b.UDP
		}
		if dst.Address.Family() != c.dst.Address.Family() {
			continue
		}
		_ = c.handler.writePacket(b.Bytes(), dst, c.src)
	}
	return nil
}

func (c *udpConn) Close() error {
	c.handler.remove(c.src, c.dst)
	return nil
}

func (c *udpConn) LocalAddr() net.Addr {
	return &net.UDPAddr{IP: c.dst.Address.IP(), Port: int(c.dst.Port.Value())}
}

func (c *udpConn) RemoteAddr() net.Addr {
	return &net.UDPAddr{IP: c.src.Address.IP(), Port: int(c.src.Port.Value())}
}

func (c *udpConn) SetDeadline(_ time.Time) error      { return nil }
func (c *udpConn) SetReadDeadline(_ time.Time) error  { return nil }
func (c *udpConn) SetWriteDeadline(_ time.Time) error { return nil }
