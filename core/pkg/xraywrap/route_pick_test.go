package xraywrap

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/dns"
	"github.com/xtls/xray-core/features/outbound"
	"github.com/xtls/xray-core/features/routing"
	routing_session "github.com/xtls/xray-core/features/routing/session"
	"github.com/xtls/xray-core/transport"
	"golang.org/x/net/dns/dnsmessage"
)

// buildRoutedInstance answers names from hosts, so no lookup leaves the PC.
// The value "#3" stands for NXDOMAIN.
func buildRoutedInstance(t *testing.T, req model.ConnectRequest, main model.ConfigNode, hosts map[string]string) *core.Instance {
	t.Helper()
	raw, err := BuildRuntimeConfigJSON(req, main, "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]interface{}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for name, ip := range hosts {
		doc["dns"].(map[string]interface{})["hosts"].(map[string]interface{})[name] = ip
	}
	// The inbounds would take ports or a network card.
	doc["inbounds"] = []interface{}{}
	if raw, err = json.Marshal(doc); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	inst, err := NewCoreWithSharedDialer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	return inst
}

// pickOutbound returns the outbound that xray's dispatcher would use.
func pickOutbound(inst *core.Instance, host string, port int) string {
	ctx := session.ContextWithInbound(context.Background(), &session.Inbound{Tag: "tun-in"})
	ctx = session.ContextWithOutbounds(ctx, []*session.Outbound{{
		Target: xnet.TCPDestination(xnet.ParseAddress(host), xnet.Port(port)),
	}})
	route, err := inst.GetFeature(routing.RouterType()).(routing.Router).PickRoute(routing_session.AsRoutingContext(ctx))
	if err != nil {
		return inst.GetFeature(outbound.ManagerType()).(outbound.Manager).GetDefaultHandler().Tag() + " (default)"
	}
	return route.GetOutboundTag()
}

func socksNode() model.ConfigNode {
	return model.ConfigNode{ID: "n", Protocol: "socks", Address: "192.0.2.1", Port: 1080}
}

func TestIPRulesApplyToNames(t *testing.T) {
	rules := []model.RoutingRule{{ID: "ir", Enabled: true, Action: model.RouteDirect, IPs: []string{"5.160.0.0/16"}}}
	hosts := map[string]string{
		"iran.example":  "5.160.0.1",
		"other.example": "203.0.113.5",
		"lan.example":   "192.168.1.5",
		"dead.example":  "#3",
	}
	fragment := socksNode()
	fragment.Fragment = &model.FragmentConfig{Layer: "tcp", Packets: "tlshello", Length: "10-20", Interval: "1-3"}

	for name, req := range map[string]model.ConnectRequest{
		"bridge":   {Hop: socksNode()},
		"cdn":      {Hop: socksNode(), Direct: true},
		"fragment": {Hop: fragment, Direct: true},
	} {
		req.Mode = model.ModeTun
		req.Routing = &model.RoutingConfig{DomainStrategy: "IPIfNonMatch", FinalAction: model.RouteProxy, Rules: rules}
		inst := buildRoutedInstance(t, req, socksNode(), hosts)
		for host, want := range map[string]string{
			"iran.example":  "direct",
			"5.160.0.1":     "direct",
			"192.168.1.5":   "direct",
			"localhost":     "direct",
			"other.example": "proxy",
			"203.0.113.5":   "proxy",
			"2001:db8::1":   "proxy",
			"lan.example":   "proxy",
			"dead.example":  "proxy (default)",
		} {
			if got := pickOutbound(inst, host, 443); got != want {
				t.Errorf("%s: %s goes to %q, want %q", name, host, got, want)
			}
		}
	}

	// A failed lookup must not send a name to the proxy when everything else is direct.
	inst := buildRoutedInstance(t, model.ConnectRequest{
		Hop: socksNode(), Direct: true, Mode: model.ModeTun,
		Routing: &model.RoutingConfig{DomainStrategy: "IPIfNonMatch", FinalAction: model.RouteDirect, Rules: rules},
	}, model.ConfigNode{}, hosts)
	if got := pickOutbound(inst, "dead.example", 443); got != "direct" {
		t.Errorf("final action direct: goes to %q", got)
	}
}

func TestOnlyLocalhostItselfIsDirect(t *testing.T) {
	inst := buildRoutedInstance(t, model.ConnectRequest{Hop: socksNode(), Direct: true, Mode: model.ModeTun}, model.ConfigNode{}, nil)
	for host, want := range map[string]string{
		"localhost":                  "direct",
		"printer.local":              "direct",
		"localhost.attacker.example": "proxy",
		"mylocalhost.example":        "proxy",
	} {
		if got := pickOutbound(inst, host, 443); got != want {
			t.Errorf("%s goes to %q, want %q", host, got, want)
		}
	}
}

func TestRuleWithUnknownGeoCodesIsSkipped(t *testing.T) {
	inst := buildRoutedInstance(t, model.ConnectRequest{
		Hop: socksNode(), Direct: true, Mode: model.ModeTun,
		Routing: &model.RoutingConfig{DomainStrategy: "AsIs", FinalAction: model.RouteProxy, Rules: []model.RoutingRule{
			{ID: "a", Enabled: true, Action: model.RouteDirect, Domains: []string{"geosite:missing"}, Ports: "8443"},
			{ID: "b", Enabled: true, Action: model.RouteDirect, IPs: []string{"geoip:missing"}, Network: "tcp"},
		}},
	}, model.ConfigNode{}, nil)
	for _, port := range []int{443, 8443} {
		if got := pickOutbound(inst, "www.example.com", port); got != "proxy" {
			t.Errorf("port %d goes to %q", port, got)
		}
	}
}

func TestDNSFollowsRuleOrder(t *testing.T) {
	orig := directSystemDNS
	t.Cleanup(func() { directSystemDNS = orig })
	directSystemDNS = func(model.TunnelMode) []string { return []string{"192.168.1.1"} }

	rule := func(action model.RoutingAction, domain string) model.RoutingRule {
		return model.RoutingRule{Enabled: true, Action: action, Domains: []string{domain}}
	}
	cfg := &model.RoutingConfig{Rules: []model.RoutingRule{
		rule(model.RouteProxy, "domain:secret.ir"),
		rule(model.RouteDirect, "domain:ir"),
		rule(model.RouteProxy, "domain:later.example"),
	}}
	var got []string
	for _, s := range buildDNSServers("1.1.1.1", cfg, model.ModeLocalProxy, nil) {
		if m, ok := s.(map[string]interface{}); ok {
			got = append(got, fmt.Sprintf("%v %v final=%v", m["address"], m["domains"], m["finalQuery"] == true))
		} else {
			got = append(got, fmt.Sprint(s))
		}
	}
	want := []string{
		"1.1.1.1 [domain:secret.ir] final=false",
		"8.8.8.8 [domain:secret.ir] final=true",
		"192.168.1.1 [domain:ir] final=false",
		"1.1.1.1",
		"8.8.8.8",
		"tcp://8.8.8.8",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	buildRoutedInstance(t, model.ConnectRequest{Hop: socksNode(), Direct: true, Mode: model.ModeLocalProxy, Routing: cfg}, model.ConfigNode{}, nil)
}

type recordingHandler struct {
	outbound.Handler
	used atomic.Int32
}

func (h *recordingHandler) Dispatch(ctx context.Context, link *transport.Link) {
	h.used.Add(1)
	h.Handler.Dispatch(ctx, link)
}

// startDNSProxy is a CONNECT proxy that answers DNS questions itself and
// reports where the client wanted to go.
func startDNSProxy(t *testing.T) (model.ConfigNode, chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	targets := make(chan string, 16)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				br := bufio.NewReader(c)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				targets <- req.Host
				_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
				for {
					var size uint16
					if binary.Read(br, binary.BigEndian, &size) != nil {
						return
					}
					msg := make([]byte, size)
					if _, err := io.ReadFull(br, msg); err != nil {
						return
					}
					msg[2] |= 0x80
					_, _ = c.Write(append(binary.BigEndian.AppendUint16(nil, size), msg...))
				}
			}()
		}
	}()
	return model.ConfigNode{ID: "p", Protocol: "http", Address: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port}, targets
}

func TestOtherDNSQuestionsGoThroughTheProxy(t *testing.T) {
	first, firstTargets := startDNSProxy(t)
	second, secondTargets := startDNSProxy(t)
	inst := buildRoutedInstance(t, model.ConnectRequest{Hop: first, Direct: true, Mode: model.ModeTun}, model.ConfigNode{}, nil)
	ohm := inst.GetFeature(outbound.ManagerType()).(outbound.Manager)
	direct := &recordingHandler{Handler: ohm.GetHandler("direct")}
	if err := ohm.RemoveHandler(context.Background(), "direct"); err != nil {
		t.Fatal(err)
	}
	if err := ohm.AddHandler(context.Background(), direct); err != nil {
		t.Fatal(err)
	}
	BindTunnelSystemDialer(inst.GetFeature(dns.ClientType()).(dns.Client), ohm)
	defer UnbindTunnelSystemDialer(ohm)
	if err := inst.Start(); err != nil {
		t.Fatal(err)
	}

	ask := func(network xnet.Network, qType dnsmessage.Type) dnsmessage.Message {
		t.Helper()
		msg := dnsmessage.Message{
			Header:    dnsmessage.Header{ID: 7, RecursionDesired: true},
			Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("_mc._tcp.play.example."), Type: qType, Class: dnsmessage.ClassINET}},
		}
		raw, err := msg.Pack()
		if err != nil {
			t.Fatal(err)
		}
		if network == xnet.Network_TCP {
			raw = append(binary.BigEndian.AppendUint16(nil, uint16(len(raw))), raw...)
		}
		ctx := session.ContextWithInbound(context.Background(), &session.Inbound{Tag: "tun-in"})
		dest := xnet.Destination{Network: network, Address: xnet.ParseAddress("192.0.2.53"), Port: 53}
		link, err := inst.GetFeature(routing.DispatcherType()).(routing.Dispatcher).Dispatch(ctx, dest)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = common.Close(link.Writer) }()
		b := buf.New()
		_, _ = b.Write(raw)
		if err := link.Writer.WriteMultiBuffer(buf.MultiBuffer{b}); err != nil {
			t.Fatal(err)
		}
		mb, err := link.Reader.(buf.TimeoutReader).ReadMultiBufferTimeout(5 * time.Second)
		if err != nil {
			t.Fatalf("%v %v: no answer: %v", network, qType, err)
		}
		answer := make([]byte, mb.Len())
		mb.Copy(answer)
		if network == xnet.Network_TCP {
			answer = answer[2:]
		}
		var out dnsmessage.Message
		if err := out.Unpack(answer); err != nil {
			t.Fatal(err)
		}
		if !out.Response || out.ID != 7 {
			t.Errorf("%v %v: not an answer to the question: %+v", network, qType, out.Header)
		}
		return out
	}
	expectTarget := func(targets chan string) {
		t.Helper()
		select {
		case got := <-targets:
			if got != "1.1.1.1:53" {
				t.Errorf("the question went to %q", got)
			}
		default:
			t.Error("the question did not go through the proxy")
		}
	}

	for _, network := range []xnet.Network{xnet.Network_UDP, xnet.Network_TCP} {
		if out := ask(network, dnsmessage.TypeSRV); out.RCode != dnsmessage.RCodeSuccess {
			t.Errorf("%v SRV: %v", network, out.RCode)
		}
		expectTarget(firstTargets)
		for _, qType := range []dnsmessage.Type{64, 65} {
			if out := ask(network, qType); out.RCode != dnsmessage.RCodeRefused {
				t.Errorf("%v type %d: %v", network, qType, out.RCode)
			}
		}
	}

	ob, err := BuildOutboundDetour(second, "proxy", "", "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	built, err := BuildOutbound(ob)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := core.CreateObject(inst, built)
	if err != nil {
		t.Fatal(err)
	}
	if err := ohm.RemoveHandler(context.Background(), "proxy"); err != nil {
		t.Fatal(err)
	}
	if err := ohm.AddHandler(context.Background(), raw.(outbound.Handler)); err != nil {
		t.Fatal(err)
	}
	ask(xnet.Network_UDP, dnsmessage.TypeSRV)
	expectTarget(secondTargets)
	if n := len(firstTargets); n != 0 {
		t.Errorf("%d connections for refused questions or over the old proxy", n)
	}
	if n := direct.used.Load(); n != 0 {
		t.Errorf("%d questions went direct", n)
	}
}
