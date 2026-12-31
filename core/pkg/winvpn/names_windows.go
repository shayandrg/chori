package winvpn

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/choriconnect/chori-core/pkg/realcard"
)

const (
	tunnelNamesWait = 2 * time.Second
	brokenNamesWait = 300 * time.Millisecond
	brokenNamesFor  = 30 * time.Second

	directNameTries = 4
	directNameWait  = time.Second
)

// nameHedge answers name lookups from the real network when the tunnel does
// not. Windows looks names up for all programs at once, so a broken tunnel
// would take the internet from programs that do not use it.
type nameHedge struct {
	broken atomic.Int64 // when the tunnel last failed to answer, in Unix ms
}

func (h *nameHedge) wait(now time.Time) time.Duration {
	if now.Sub(time.UnixMilli(h.broken.Load())) < brokenNamesFor {
		return brokenNamesWait
	}
	return tunnelNamesWait
}

// hedge watches the lookups that conn takes into the tunnel. Call it before
// anything reads from conn. Windows sends several questions over one socket.
func (h *nameHedge) hedge(ctx context.Context, conn *udpConn, servers func() []string) {
	var mu sync.Mutex
	open := map[[2]byte]chan struct{}{} // by the ID of the question
	conn.asked = func(question []byte) {
		if len(question) < 2 {
			return
		}
		id := [2]byte(question)
		mu.Lock()
		defer mu.Unlock()
		if open[id] != nil {
			return // the same question again
		}
		answered := make(chan struct{})
		open[id] = answered
		go h.watch(ctx, conn, slices.Clone(question), answered, servers)
	}
	conn.answered = func(answer []byte) {
		if len(answer) < 2 {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if answered := open[[2]byte(answer)]; answered != nil {
			close(answered)
			delete(open, [2]byte(answer))
		}
	}
}

func (h *nameHedge) watch(ctx context.Context, conn *udpConn, question []byte, answered <-chan struct{}, servers func() []string) {
	timer := time.NewTimer(h.wait(time.Now()))
	defer timer.Stop()
	select {
	case <-answered:
		// Xray says by itself that a name has no IPv6 address.
		if asksIPv4(question) {
			h.broken.Store(0)
		}
		return
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	h.broken.Store(time.Now().UnixMilli())
	if answer := askDirect(ctx, question, servers(), 53); answer != nil {
		_, _ = conn.Write(answer)
	}
}

// askDirect sends a DNS question over the real network. Like Windows, it asks
// the next server too when one does not answer for a second.
func askDirect(ctx context.Context, question []byte, servers []string, port uint16) []byte {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	answers := make(chan []byte, len(servers))
	asked := 0
	for _, server := range servers {
		addr, err := netip.ParseAddr(server)
		if err != nil {
			continue
		}
		wait := time.Duration(asked) * directNameWait
		asked++
		go func() {
			select {
			case <-time.After(wait):
				answers <- askServer(ctx, question, netip.AddrPortFrom(addr, port))
			case <-ctx.Done():
				answers <- nil
			}
		}()
	}
	for range asked {
		if answer := <-answers; answer != nil {
			return answer
		}
	}
	return nil
}

// relayNames answers the questions of conn from the real network.
func relayNames(ctx context.Context, conn *udpConn, servers func() []string, port uint16) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for {
		question, err := conn.readDatagram(ctx, true, time.Now().Add(relayIdle))
		if err != nil {
			return
		}
		go func() {
			if answer := askDirect(ctx, question, servers(), port); answer != nil {
				_, _ = conn.Write(answer)
			}
		}()
	}
}

func askServer(ctx context.Context, question []byte, server netip.AddrPort) []byte {
	pc, err := realcard.ListenUDP(ctx, server.Addr())
	if err != nil {
		return nil
	}
	defer pc.Close()
	defer context.AfterFunc(ctx, func() { pc.Close() })()
	buf := make([]byte, 4096)
	for range directNameTries {
		if _, err := pc.WriteTo(question, net.UDPAddrFromAddrPort(server)); err != nil {
			return nil
		}
		_ = pc.SetReadDeadline(time.Now().Add(directNameWait))
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				break
			}
			// The first two bytes tie an answer to its question.
			if addrPort(from) == server && n > 2 && len(question) > 2 && [2]byte(buf[:2]) == [2]byte(question[:2]) {
				return buf[:n]
			}
		}
		if ctx.Err() != nil {
			return nil
		}
	}
	return nil
}

// asksIPv4 reports whether a DNS question is for an IPv4 address.
func asksIPv4(question []byte) bool {
	const header = 12
	for at := header; at < len(question); at += int(question[at]) + 1 {
		if question[at] == 0 {
			return len(question) >= at+3 && question[at+1] == 0 && question[at+2] == 1
		}
	}
	return false
}
