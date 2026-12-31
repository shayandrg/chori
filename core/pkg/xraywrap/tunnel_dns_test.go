package xraywrap

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/xtls/xray-core/core"
	xdns "github.com/xtls/xray-core/features/dns"
	"github.com/xtls/xray-core/features/outbound"
	"golang.org/x/net/dns/dnsmessage"
)

const testExitID = "b831381d-6324-4d53-ad4f-8cda48b30811"

func freePort(t *testing.T) int {
	t.Helper()
	for range 1000 {
		// Systems hand out higher ports to other programs at any time.
		addr := fmt.Sprintf("127.0.0.1:%d", 15000+rand.IntN(17000))
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			continue
		}
		pc, err := net.ListenPacket("udp", addr)
		_ = ln.Close()
		if err == nil {
			_ = pc.Close()
			return ln.Addr().(*net.TCPAddr).Port
		}
	}
	t.Fatal("no port is free for both TCP and UDP")
	return 0
}

func startTestCore(t *testing.T, raw string) *core.Instance {
	t.Helper()
	cfg, err := core.LoadConfig("json", strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	inst, err := NewCoreWithSharedDialer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := inst.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = CloseInstance(inst) })
	return inst
}

// answerNames is a DNS server over TCP that knows one address for every name.
func answerNames(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				var size uint16
				if binary.Read(conn, binary.BigEndian, &size) != nil {
					return
				}
				question := make([]byte, size)
				if _, err := io.ReadFull(conn, question); err != nil {
					return
				}
				var msg dnsmessage.Message
				if msg.Unpack(question) != nil || len(msg.Questions) == 0 {
					return
				}
				msg.Response, msg.RecursionAvailable, msg.Additionals = true, true, nil
				q := msg.Questions[0]
				msg.Answers = []dnsmessage.Resource{{
					Header: dnsmessage.ResourceHeader{Name: q.Name, Type: q.Type, Class: q.Class, TTL: 60},
					Body:   &dnsmessage.AResource{A: [4]byte{203, 0, 113, 7}},
				}}
				answer, err := msg.Pack()
				if err != nil {
					return
				}
				_, _ = conn.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(answer))), answer...))
			}()
		}
	}()
	return l.Addr().String()
}

// startTCPOnlyExit is an exit server that drops UDP, as many do.
func startTCPOnlyExit(t *testing.T, names, web string) int {
	t.Helper()
	port := freePort(t)
	startTestCore(t, fmt.Sprintf(`{
		"log": {"loglevel": "none"},
		"inbounds": [{"listen": "127.0.0.1", "port": %d, "protocol": "vless",
			"settings": {"clients": [{"id": %q}], "decryption": "none"}}],
		"outbounds": [
			{"tag": "nowhere", "protocol": "blackhole"},
			{"tag": "names", "protocol": "freedom", "settings": {"redirect": %q}},
			{"tag": "web", "protocol": "freedom", "settings": {"redirect": %q}}
		],
		"routing": {"rules": [
			{"type": "field", "network": "udp", "outboundTag": "nowhere"},
			{"type": "field", "port": "53", "outboundTag": "names"},
			{"type": "field", "network": "tcp", "outboundTag": "web"}
		]}
	}`, port, testExitID, names, web))
	return port
}

func TestNamesResolveOverAnExitWithoutUDP(t *testing.T) {
	for _, chosen := range []string{"", "8.8.8.8", "9.9.9.9"} {
		t.Run("DNS "+chosen, func(t *testing.T) { testExitWithoutUDP(t, chosen) })
	}
}

func testExitWithoutUDP(t *testing.T, chosen string) {
	web, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ok") })}
	go srv.Serve(web)
	t.Cleanup(func() { srv.Close() })

	exit := startTCPOnlyExit(t, answerNames(t), web.Addr().String())
	proxyPort := freePort(t)
	lan := false
	raw, err := BuildRuntimeConfigJSON(model.ConnectRequest{
		Direct: true, Mode: model.ModeLocalProxy, HttpPort: proxyPort, AllowLan: &lan,
		// As in "Selected apps" mode, lookups must use the tunnel all the same.
		Routing: &model.RoutingConfig{FinalAction: model.RouteDirect, DomainStrategy: "AsIs", Rules: []model.RoutingRule{
			{ID: "site", Enabled: true, Action: model.RouteProxy, Domains: []string{"another.example"}},
		}},
		DNSServer: chosen,
		Hop:       model.ConfigNode{Protocol: "vless", Address: "127.0.0.1", Port: exit, UUID: testExitID, Encryption: "none", Network: "tcp"},
	}, model.ConfigNode{}, "127.0.0.1", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	inst := startTestCore(t, string(raw))
	dc := inst.GetFeature(xdns.ClientType()).(xdns.Client)
	om := inst.GetFeature(outbound.ManagerType()).(outbound.Manager)
	BindTunnelSystemDialer(dc, om)
	t.Cleanup(func() { UnbindTunnelSystemDialer(om) })

	began := time.Now()
	ips, _, err := dc.LookupIP("example.com", xdns.IPOption{IPv4Enable: true})
	took := time.Since(began)
	t.Logf("name: %v err=%v after %v", ips, err, took)
	if err != nil || len(ips) != 1 || ips[0].String() != "203.0.113.7" {
		t.Errorf("the exit's DNS server did not answer: %v %v", ips, err)
	}
	if took > 3*time.Second {
		t.Errorf("the name took %v, programs give up by then", took)
	}

	began = time.Now()
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", proxyPort))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	fmt.Fprint(conn, "GET http://another.example/ HTTP/1.1\r\nHost: another.example\r\nConnection: close\r\n\r\n")
	line, err := bufio.NewReader(conn).ReadString('\n')
	took = time.Since(began)
	t.Logf("page: %q err=%v after %v", strings.TrimSpace(line), err, took)
	if !strings.Contains(line, "200") || took > 3*time.Second {
		t.Errorf("the page did not load in time")
	}
}

func TestAChosenDNSServerComesFirst(t *testing.T) {
	servers := buildTunnelDNSServers("2620:fe::fe")
	if len(servers) != 4 || servers[2] != "8.8.8.8" || servers[3] != "tcp://8.8.8.8" {
		t.Fatalf("unexpected servers: %v", servers)
	}
	for i, want := range []string{"2620:fe::fe", "tcp://[2620:fe::fe]"} {
		// The strategy sets these apart from the servers that only step in.
		if s, _ := servers[i].(map[string]interface{}); s["address"] != want || s["queryStrategy"] == nil {
			t.Errorf("server %d: got %v, want %s", i, servers[i], want)
		}
	}
	if servers := buildTunnelDNSServers("https://dns.example/dns-query"); len(servers) != 3 {
		t.Errorf("a DNS over HTTPS server has no TCP twin: %v", servers)
	}
}
