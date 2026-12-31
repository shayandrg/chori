package vpngate

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
)

const (
	nicID     = 1
	sendQueue = 2048 // packets
	sendBatch = 64

	hangUpTime = time.Second
	// A download from the other side of the world needs megabytes in flight.
	maxWindow = 8 << 20
	dnsTTL    = 5 * time.Minute
	relayDNS  = 4 // servers used out of those a relay names
)

// publicDNS is asked through the tunnel when the relay names no server.
var publicDNS = []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("1.1.1.1")}

// network is a TCP/IP stack whose only interface is a link.
type network struct {
	link  link
	stack *stack.Stack
	ep    *channel.Endpoint
	done  chan struct{} // closed when the link has failed or was closed
	sent  chan struct{} // closed when send has returned
	once  sync.Once

	mu    sync.Mutex
	names map[string]resolved
}

type resolved struct {
	addrs []netip.Addr
	until time.Time
}

func newNetwork(l link) (*network, error) {
	cfg := l.config()
	n := &network{
		link: l,
		ep:   channel.New(sendQueue, uint32(cfg.mtu), ""),
		stack: stack.New(stack.Options{
			NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
			TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
		}),
		done:  make(chan struct{}),
		sent:  make(chan struct{}),
		names: map[string]resolved{},
	}
	if err := n.configure(cfg); err != nil {
		n.shut(false)
		return nil, err
	}
	go n.receive()
	go n.send()
	return n, nil
}

func (n *network) configure(cfg linkConfig) error {
	sack, cubic, tune := tcpip.TCPSACKEnabled(true), tcpip.CongestionControlOption("cubic"), tcpip.TCPModerateReceiveBufferOption(true)
	n.stack.SetTransportProtocolOption(tcp.ProtocolNumber, &sack)
	n.stack.SetTransportProtocolOption(tcp.ProtocolNumber, &cubic)
	n.stack.SetTransportProtocolOption(tcp.ProtocolNumber, &tune)
	// Its loss detection by time resends packets that were only delayed.
	recovery := tcpip.TCPRecovery(0)
	n.stack.SetTransportProtocolOption(tcp.ProtocolNumber, &recovery)
	n.stack.SetTransportProtocolOption(tcp.ProtocolNumber, &tcpip.TCPReceiveBufferSizeRangeOption{
		Min: tcp.MinBufferSize, Default: 1 << 20, Max: maxWindow,
	})
	n.stack.SetTransportProtocolOption(tcp.ProtocolNumber, &tcpip.TCPSendBufferSizeRangeOption{
		Min: tcp.MinBufferSize, Default: 512 << 10, Max: maxWindow,
	})
	if err := n.stack.CreateNIC(nicID, n.ep); err != nil {
		return errors.New(err.String())
	}
	addr := tcpip.ProtocolAddress{
		Protocol:          ipv4.ProtocolNumber,
		AddressWithPrefix: tcpip.AddrFrom4(cfg.addr.As4()).WithPrefix(),
	}
	if err := n.stack.AddProtocolAddress(nicID, addr, stack.AddressProperties{}); err != nil {
		return errors.New(err.String())
	}
	n.stack.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: nicID}})
	return nil
}

func (n *network) receive() {
	defer n.shut(false)
	buf := make([]byte, 64<<10)
	for {
		size, err := n.link.Read(buf)
		if err != nil {
			return
		}
		if ipPacket(buf[:size]) == nil {
			continue
		}
		pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(buf[:size])})
		n.ep.InjectInbound(ipv4.ProtocolNumber, pkt)
		pkt.DecRef()
	}
}

func (n *network) send() {
	defer n.shut(false)
	defer close(n.sent)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-n.done
		cancel()
	}()
	packets := make([][]byte, 0, sendBatch)
	for {
		packets = packets[:0]
		for pkt := n.ep.ReadContext(ctx); pkt != nil; pkt = n.ep.Read() {
			packets = append(packets, pkt.ToView().AsSlice())
			pkt.DecRef()
			if len(packets) == sendBatch {
				break
			}
		}
		if len(packets) == 0 || n.link.Write(packets...) != nil {
			return
		}
	}
}

func (n *network) close() { n.shut(true) }

// shut ends the link. working says that it can still send.
func (n *network) shut(working bool) {
	n.once.Do(func() {
		close(n.done)
		if working {
			n.hangUp()
		}
		n.link.Close()
		n.ep.Close()
		n.stack.Close()
	})
}

// hangUp resets every connection. Without it the servers on the other side keep
// them all until they time out, which overwhelmed an exit server after a scan.
func (n *network) hangUp() {
	stuck := time.AfterFunc(hangUpTime, func() { n.link.Close() })
	defer stuck.Stop()
	select {
	case <-n.sent:
	case <-time.After(hangUpTime):
		return
	}
	for _, ep := range n.stack.RegisteredEndpoints() {
		ep.Abort()
	}
	var packets [][]byte
	for pkt := n.ep.Read(); pkt != nil; pkt = n.ep.Read() {
		packets = append(packets, pkt.ToView().AsSlice())
		pkt.DecRef()
	}
	for batch := range slices.Chunk(packets, sendBatch) {
		if n.link.Write(batch...) != nil {
			return
		}
	}
}

func (n *network) alive() bool {
	select {
	case <-n.done:
		return false
	default:
		return true
	}
}

func (n *network) dialTCP(ctx context.Context, host string, port uint16) (net.Conn, error) {
	addrs, err := n.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	for _, a := range addrs {
		var conn *gonet.TCPConn
		dialCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		conn, err = gonet.DialContextTCP(dialCtx, n.stack, fullAddress(a, port), ipv4.ProtocolNumber)
		cancel()
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, err
}

func (n *network) listenUDP() (*gonet.UDPConn, error) {
	return gonet.DialUDP(n.stack, &tcpip.FullAddress{NIC: nicID, Addr: tcpip.AddrFrom4(n.link.config().addr.As4())}, nil, ipv4.ProtocolNumber)
}

func fullAddress(a netip.Addr, port uint16) tcpip.FullAddress {
	return tcpip.FullAddress{NIC: nicID, Addr: tcpip.AddrFrom4(a.As4()), Port: port}
}

// lookup resolves host through the tunnel and remembers the answer for a while,
// because every connection to the exit server asks for the same name.
func (n *network) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		if a = a.Unmap(); a.Is4() {
			return []netip.Addr{a}, nil
		}
		return nil, errors.New("VPN Gate relays carry IPv4 only")
	}
	n.mu.Lock()
	known := n.names[host]
	n.mu.Unlock()
	if time.Now().Before(known.until) {
		return known.addrs, nil
	}
	addrs, err := n.resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	n.mu.Lock()
	n.names[host] = resolved{addrs, time.Now().Add(dnsTTL)}
	n.mu.Unlock()
	return addrs, nil
}

func nameServers(cfg linkConfig) []netip.Addr {
	return append(slices.Clone(cfg.dns[:min(len(cfg.dns), relayDNS)]), publicDNS...)
}

func (n *network) resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	servers := nameServers(n.link.config())
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	type answer struct {
		addrs []netip.Addr
		err   error
	}
	// Some relays name a server that does not answer, so the others follow
	// shortly after instead of waiting for it to time out.
	answers := make(chan answer, len(servers))
	for i, server := range servers {
		go func() {
			select {
			case <-time.After(time.Duration(i) * 700 * time.Millisecond):
			case <-ctx.Done():
			}
			r := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				to := fullAddress(server, 53)
				if network == "tcp" {
					return gonet.DialContextTCP(ctx, n.stack, to, ipv4.ProtocolNumber)
				}
				return gonet.DialUDP(n.stack, nil, &to, ipv4.ProtocolNumber)
			}}
			addrs, err := r.LookupNetIP(ctx, "ip4", host)
			answers <- answer{addrs, err}
		}()
	}
	var last error
	for range servers {
		a := <-answers
		if last = a.err; a.err != nil || len(a.addrs) == 0 {
			continue
		}
		for i := range a.addrs {
			a.addrs[i] = a.addrs[i].Unmap()
		}
		return a.addrs, nil
	}
	if last == nil {
		last = errors.New("no such host")
	}
	return nil, last
}
