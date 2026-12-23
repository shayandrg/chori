package vpngate

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/vpngate/vpngatetest"
)

func hexString(b []byte) string { return hex.EncodeToString(b) }

func TestHashesMatchPublishedVectors(t *testing.T) {
	sum := sha0([]byte("abc"))
	if got := hexString(sum[:]); got != "0164b8a914cd2a5e74c4f7ff082c4d97f1edf880" {
		t.Errorf("SHA-0: %s", got)
	}
	// RFC 2759, section 9.2
	challenge, _ := hex.DecodeString("5b5d7c7d7b3f2f3e3c2c602132262628")
	peer, _ := hex.DecodeString("21402324255e262a28295f2b3a337c7e")
	answer := msCHAPv2([16]byte(challenge), [16]byte(peer), "User", "clientPass")
	if got := hexString(answer[:]); got != "82309ecd8d708b5ea08faa3981cd83544233114a3d85d6df" {
		t.Errorf("MS-CHAPv2: %s", got)
	}
}

func TestMODPGroupsArePrime(t *testing.T) {
	t.Parallel()
	for group, size := range map[uint16]int{2: 1024, 14: 2048} {
		p := ikeGroups[group]
		if p.BitLen() != size || !p.ProbablyPrime(8) {
			t.Errorf("group %d is wrong", group)
		}
	}
}

func TestPackRoundTrip(t *testing.T) {
	var p pack
	p.add("method", "login")
	p.add("on", true)
	p.add("big", uint64(1)<<40)
	p.add("key", []byte{1, 2, 3})
	got, err := parsePack(p.marshal())
	if err != nil || len(got) != 4 || got.get("method") != "login" || got.int("on") != 1 ||
		got.get("big") != uint64(1)<<40 || !bytes.Equal(got.data("key"), []byte{1, 2, 3}) {
		t.Fatalf("%v, %v", got, err)
	}
	raw := p.marshal()
	for i := range raw {
		_, _ = parsePack(raw[:i]) // must not panic
	}
	if _, err := parsePack(raw[:len(raw)-1]); err == nil {
		t.Error("accepted a cut off message")
	}
}

func TestOpenVPNKeysSealAndOpen(t *testing.T) {
	material := make([]byte, 256)
	for i := range material {
		material[i] = byte(i)
	}
	client := newOVPNKeys(material)
	// The relay uses the same keys the other way around.
	relay := newOVPNKeys(append(bytes.Clone(material[128:]), material[:128]...))
	for size := range 40 {
		packet := bytes.Repeat([]byte{7}, size)
		sealed := client.seal(3, packet)
		if sealed[0] != ovpnData<<3|3 {
			t.Fatalf("header %x", sealed[0])
		}
		if got := relay.open(sealed[1:]); !bytes.Equal(got, packet) {
			t.Fatalf("%d bytes came back as %x", size, got)
		}
		sealed[len(sealed)-1] ^= 1
		if relay.open(sealed[1:]) != nil {
			t.Fatal("accepted a changed packet")
		}
	}
}

const listPage = `<table><tr><td>Country</td></tr>
<tr><td class='x'><img src='../images/flags/JP.png' width='32' /><br>Japan</td><td><b><span>vpn311904526.opengw.net</span></b><br><span>60.122.72.195</span></td><td>93 sessions</td><td>121 Mbps</td><td>SSL-VPN<BR>TCP: 1377<BR>UDP: Supported</td><td></td><td>OpenVPN<br>TCP: 1377<BR>UDP: 1561</td><td>MS-SSTP <b>vpn311904526.opengw.net:1377</b></td><td>By x</td><td>1</td></tr>
<tr><td class='x'><img src='../images/flags/JP.png' />Japan</td><td>public-vpn-42.opengw.net 219.100.37.6</td><td></td><td></td><td>TCP: 443</td><td><a>L2TP/IPsec</a></td><td>TCP: 443</td><td>public-vpn-42.opengw.net</td><td></td><td></td></tr>
<tr><td><img src='../images/flags/US.png' />United States</td><td>home.opengw.net 192.168.1.5</td><td></td><td></td><td>TCP: 443</td><td></td><td></td><td></td><td></td><td></td></tr>
<tr><td><img src='../images/flags/KR.png' />Korea</td><td>vpn1.opengw.net 8.8.4.4</td><td></td><td></td><td>UDP: Supported</td><td></td><td>UDP: 1900</td><td></td><td></td><td></td></tr></table>`

func TestParseList(t *testing.T) {
	relays := parseList(listPage, time.Unix(1000, 0))
	want := []Relay{
		{Host: "vpn311904526.opengw.net", IP: "60.122.72.195", Country: "JP", TCP: 1377, SSTP: 1377, OVPNTCP: 1377, OVPNUDP: 1561, Seen: 1000},
		{Host: "public-vpn-42.opengw.net", IP: "219.100.37.6", Country: "JP", TCP: 443, SSTP: 443, OVPNTCP: 443, L2TP: true, Seen: 1000},
		{Host: "vpn1.opengw.net", IP: "8.8.4.4", Country: "KR", OVPNUDP: 1900, Seen: 1000},
	}
	if len(relays) != len(want) {
		t.Fatalf("%d relays: %+v", len(relays), relays)
	}
	for i, r := range relays {
		if r != want[i] {
			t.Errorf("got  %+v\nwant %+v", r, want[i])
		}
	}
	if n := len(relays[1].Endpoints()); n != 4 {
		t.Errorf("%d ways into %s", n, relays[1].Host)
	}
}

func TestListIsKeptAndHasASeed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	offline := func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("offline") }
	seed, err := Relays(t.Context(), dir, offline)
	if err == nil || len(seed) < 50 {
		t.Fatalf("%d built-in relays, %v", len(seed), err)
	}
	now := time.Now()
	old := Relay{Host: "old", IP: "1.1.1.1", TCP: 1, Seen: now.Add(-2 * relayMemory).Unix()}
	known := Relay{Host: "a", IP: "2.2.2.2", TCP: 1, Seen: now.Add(-time.Hour).Unix()}
	moved := Relay{Host: "a", IP: "3.3.3.3", TCP: 2, Seen: now.Unix()}
	other := Relay{Host: "b", IP: "4.4.4.4", TCP: 1, Seen: now.Add(-time.Hour).Unix()}
	filtered := Relay{Host: "c", IP: "5.5.5.5", TCP: 1, Country: "IR", Seen: now.Unix()}
	got := merge([]Relay{moved, filtered}, []Relay{known, old, other}, now)
	if len(got) != 2 || got[0] != moved || got[1] != other {
		t.Fatalf("%+v", got)
	}
}

func testRelay(t *testing.T, name string) *vpngatetest.Relay {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, name)
	}))
	t.Cleanup(web.Close)
	return vpngatetest.New(t, func(string) (net.Conn, error) { return net.Dial("tcp", web.Listener.Addr().String()) })
}

func page(t *testing.T, port int, addr string) string {
	t.Helper()
	proxy, _ := url.Parse("socks5h://127.0.0.1:" + strconv.Itoa(port))
	web := http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}, Timeout: 20 * time.Second}
	resp, err := web.Get(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func TestClientMovesToAnotherRelay(t *testing.T) {
	t.Parallel()
	first, second := testRelay(t, "first"), testRelay(t, "second")
	dial := vpngatetest.Dial(map[string]*vpngatetest.Relay{"192.0.2.1": first, "192.0.2.2": second})
	endpoint := func(ip string) Endpoint { return Endpoint{Host: ip, IP: ip, Method: SSLVPN, Port: 443} }
	moved := make(chan struct{}, 1)
	c, err := Start(t.Context(), Options{
		// The first one is dead from the start.
		Endpoints: []Endpoint{endpoint("192.0.2.9"), endpoint("192.0.2.1"), endpoint("192.0.2.2")},
		Dial:      dial,
		OnLog:     func(s string) { t.Log(s) },
		OnChange:  func() { moved <- struct{}{} },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	if c.Endpoint().IP != "192.0.2.1" || !c.Connected() {
		t.Fatalf("connected to %v", c.Endpoint())
	}
	if got := page(t, c.Port, "http://example.com/"); got != "first" {
		t.Fatalf("got %q by name", got)
	}
	if got := page(t, c.Port, "http://198.51.100.9:8080/"); got != "first" {
		t.Fatalf("got %q by address", got)
	}

	first.Close()
	// A request made in between waits for the next relay.
	if got := page(t, c.Port, "http://example.com/"); got != "second" {
		t.Fatalf("got %q after the first relay went away", got)
	}
	select {
	case <-moved:
	case <-time.After(5 * time.Second):
		t.Fatal("the move was not reported")
	}
	if c.Endpoint().IP != "192.0.2.2" {
		t.Fatalf("connected to %v", c.Endpoint())
	}
}

func TestClientRefusesRelaysThatDoNotWork(t *testing.T) {
	t.Parallel()
	offline, unfit := testRelay(t, "offline"), testRelay(t, "unfit")
	offline.Offline.Store(true)
	dial := vpngatetest.Dial(map[string]*vpngatetest.Relay{"192.0.2.1": offline, "192.0.2.2": unfit})
	start := func(ip string) error {
		c, err := Start(t.Context(), Options{
			Endpoints: []Endpoint{{Host: ip, IP: ip, Method: SSLVPN, Port: 443}},
			Dial:      dial,
			Check: func(_ context.Context, _ Endpoint, port int) error {
				if got := page(t, port, "http://example.com/"); got != "unfit" {
					t.Errorf("check reached %q", got)
				}
				return errors.New("cannot reach the exit server")
			},
		})
		if err == nil {
			c.Stop()
		}
		return err
	}
	if err := start("192.0.2.2"); err == nil || err.Error() != "cannot reach the exit server" {
		t.Errorf("failed check: %v", err)
	}
	if err := start("192.0.2.1"); err == nil {
		t.Error("used a relay without internet")
	}
	if err := start("192.0.2.3"); !errors.Is(err, ErrUnreachable) {
		t.Errorf("closed port: %v", err)
	}
}

func TestSOCKSCarriesUDP(t *testing.T) {
	t.Parallel()
	relay := testRelay(t, "")
	c, err := Start(t.Context(), Options{
		Endpoints: []Endpoint{{Host: "r", IP: "192.0.2.1", Method: SSLVPN, Port: 443}},
		Dial:      vpngatetest.Dial(map[string]*vpngatetest.Relay{"192.0.2.1": relay}),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	ctl, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(c.Port)))
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	_ = ctl.SetDeadline(time.Now().Add(10 * time.Second))
	_, _ = ctl.Write([]byte{5, 1, 0})
	b := make([]byte, 64)
	_, _ = io.ReadFull(ctl, b[:2])
	_, _ = ctl.Write([]byte{5, socksUDP, 0, 1, 0, 0, 0, 0, 0, 0})
	if _, err := io.ReadFull(ctl, b[:10]); err != nil || b[1] != socksOK {
		t.Fatalf("answer %x, %v", b[:10], err)
	}
	at := netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[4:8])), uint16(b[8])<<8|uint16(b[9]))
	conn, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(at))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	message := append([]byte{0, 0, 0, 3, 4, 'e', 'c', 'h', 'o', 0, 7}, "hello"...)
	if _, err := conn.Write(message); err != nil {
		t.Fatal(err)
	}
	n, err := conn.Read(b)
	want := append(append([]byte{0, 0, 0, 1}, net.ParseIP(vpngatetest.NameAddr).To4()...), 0, 7)
	if err != nil || !bytes.Equal(b[:n], append(want, "hello"...)) {
		t.Fatalf("got %x, %v", b[:n], err)
	}
}

func TestStopClosesTheConnectionsInside(t *testing.T) {
	t.Parallel()
	relay := testRelay(t, "up")
	c, err := Start(t.Context(), Options{
		Endpoints: []Endpoint{{Host: "r", IP: "192.0.2.1", Method: SSLVPN, Port: 443}},
		Dial:      vpngatetest.Dial(map[string]*vpngatetest.Relay{"192.0.2.1": relay}),
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		conn, err := c.net.dialTCP(t.Context(), "198.51.100.9", 80)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
		if _, err := conn.Read(make([]byte, 512)); err != nil {
			t.Fatal(err)
		}
	}
	c.Stop()
	time.Sleep(700 * time.Millisecond)
	if n := relay.Abandoned.Load(); n != 0 {
		t.Fatalf("%d of 5 connections were left open on the far side", n)
	}
}

func TestStopEndsEverything(t *testing.T) {
	t.Parallel()
	relay := testRelay(t, "up")
	c, err := Start(t.Context(), Options{
		Endpoints: []Endpoint{{Host: "r", IP: "192.0.2.1", Method: SSLVPN, Port: 443}},
		Dial:      vpngatetest.Dial(map[string]*vpngatetest.Relay{"192.0.2.1": relay}),
	})
	if err != nil {
		t.Fatal(err)
	}
	relay.Close()
	done := make(chan struct{})
	go func() { c.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop hangs while no relay answers")
	}
	if c.Connected() {
		t.Error("still connected")
	}
}

// BenchmarkDownload shows what the TLS client, the TCP/IP stack and the SOCKS5
// server reach together, without a network in the way.
func BenchmarkDownload(b *testing.B) {
	const size = 32 << 20
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, size))
	}))
	defer web.Close()
	relay := vpngatetest.New(b, func(string) (net.Conn, error) { return net.Dial("tcp", web.Listener.Addr().String()) })
	c, err := Start(b.Context(), Options{
		Endpoints: []Endpoint{{Host: "r", IP: "192.0.2.1", Method: SSLVPN, Port: 443}},
		Dial:      vpngatetest.Dial(map[string]*vpngatetest.Relay{"192.0.2.1": relay}),
	})
	if err != nil {
		b.Fatal(err)
	}
	defer c.Stop()
	proxy, _ := url.Parse("socks5h://127.0.0.1:" + strconv.Itoa(c.Port))
	client := http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	b.SetBytes(size)
	for b.Loop() {
		resp, err := client.Get("http://example.com/")
		if err != nil {
			b.Fatal(err)
		}
		n, _ := io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if n != size {
			b.Fatalf("%d bytes", n)
		}
	}
}
