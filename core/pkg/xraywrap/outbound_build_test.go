package xraywrap

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/parser"
	"github.com/xtls/xray-core/app/proxyman"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/transport/internet/tls"
)

func parseNode(t *testing.T, uri string) model.ConfigNode {
	t.Helper()
	node, reason, ok := parser.ParseURI(uri)
	if !ok {
		t.Fatalf("%s: %s", uri, reason)
	}
	return node
}

func builtTLS(t *testing.T, built *core.OutboundHandlerConfig) *tls.Config {
	t.Helper()
	msg, err := built.SenderSettings.GetInstance()
	if err != nil {
		t.Fatal(err)
	}
	sec, err := msg.(*proxyman.SenderConfig).StreamSettings.SecuritySettings[0].GetInstance()
	if err != nil {
		t.Fatal(err)
	}
	return sec.(*tls.Config)
}

func TestAllowInsecureNodesBuildAndSkipVerification(t *testing.T) {
	for _, uri := range []string{
		"trojan://pw@h.example:443?sni=a.example&allowInsecure=1#A",
		"hy2://pw@h.example:443?sni=a.example&insecure=1&obfs=salamander&obfs-password=x#A",
	} {
		node := parseNode(t, uri)
		ob, err := BuildOutboundDetour(node, "proxy", "", "", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			built, err := safeBuildOutbound(ob)
			if err != nil {
				t.Fatalf("%s: %v", uri, err)
			}
			if !builtTLS(t, built).GetTLSConfig().InsecureSkipVerify {
				t.Errorf("%s: the certificate is still checked", uri)
			}
		}
		if !ob.StreamSetting.TLSSettings.AllowInsecure {
			t.Errorf("%s: the shared config was changed", uri)
		}

		raw, err := BuildRuntimeConfigJSON(model.ConnectRequest{Hop: node, Direct: true, Mode: model.ModeLocalProxy}, model.ConfigNode{}, "", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadConfig(raw)
		if err != nil {
			t.Fatalf("%s: %v", uri, err)
		}
		if cfg.Outbound[0].Tag != "proxy" || !builtTLS(t, cfg.Outbound[0]).AllowInsecure {
			t.Errorf("%s: full connect does not honour allowInsecure", uri)
		}
	}

	node := parseNode(t, "trojan://pw@h.example:443?sni=a.example#A")
	ob, err := BuildOutboundDetour(node, "proxy", "", "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	built, err := BuildOutbound(ob)
	if err != nil {
		t.Fatal(err)
	}
	if builtTLS(t, built).AllowInsecure {
		t.Error("a normal node skips the certificate check")
	}
}

func TestTLSServerName(t *testing.T) {
	for _, c := range []struct{ sni, host, address, want string }{
		{"sni.example", "host.example", "addr.example", "sni.example"},
		{"", "host.example, other.example", "192.0.2.1", "host.example"},
		{"", "host.example:8443", "192.0.2.1", "host.example"},
		{"", "192.0.2.9", "addr.example", "addr.example"},
		{"", "", "192.0.2.1", ""},
	} {
		if got := TLSServerName(model.ConfigNode{SNI: c.sni, Host: c.host, Address: c.address}); got != c.want {
			t.Errorf("%+v: got %q", c, got)
		}
	}
}

func streamOf(t *testing.T, ob map[string]interface{}) map[string]interface{} {
	t.Helper()
	raw, err := json.Marshal(ob["streamSettings"])
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMappingKeepsHostObfsAndExtra(t *testing.T) {
	const id = "11111111-1111-1111-1111-111111111111"
	ws := parseNode(t, "vless://"+id+"@192.0.2.1:443?security=tls&type=ws&host=cdn.example#A")
	hy2 := parseNode(t, "hy2://pw@192.0.2.1:443?sni=a.example&obfs=salamander&obfs-password=x%7Cy#A")
	xhttp := parseNode(t, "vless://"+id+"@192.0.2.1:443?security=tls&type=xhttp&host=cdn.example&extra="+
		"%7B%22noGRPCHeader%22%3Atrue%2C%22DownloadSettings%22%3A%7B%22address%22%3A%22192.0.2.2%22%7D%7D#A")

	build := func(node model.ConfigNode) (connect, export map[string]interface{}) {
		t.Helper()
		ob, err := BuildOutboundMap(node, "proxy", "", "", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		detour, err := BuildOutboundDetour(node, "proxy", "", "", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := BuildOutbound(detour); err != nil {
			t.Fatalf("xray refused the node: %v", err)
		}
		ex, err := buildClassicExportOutbound(node, "proxy", "")
		if err != nil {
			t.Fatal(err)
		}
		return streamOf(t, ob), streamOf(t, ex)
	}

	connect, export := build(ws)
	for _, s := range []map[string]interface{}{connect, export} {
		if got := s["tlsSettings"].(map[string]interface{})["serverName"]; got != "cdn.example" {
			t.Errorf("serverName = %v, want the Host header", got)
		}
	}

	connect, export = build(hy2)
	for _, s := range []map[string]interface{}{connect, export} {
		raw, _ := json.Marshal(s["finalmask"])
		if want := `{"udp":[{"settings":{"password":"x|y"},"type":"salamander"}]}`; string(raw) != want {
			t.Errorf("finalmask = %s", raw)
		}
	}

	connect, export = build(xhttp)
	raw, _ := json.Marshal(connect["splithttpSettings"])
	if !strings.Contains(string(raw), "noGRPCHeader") || strings.Contains(strings.ToLower(string(raw)), "downloadsettings") {
		t.Errorf("connect extra = %s", raw)
	}
	raw, _ = json.Marshal(export["xhttpSettings"])
	if !strings.Contains(string(raw), "noGRPCHeader") || !strings.Contains(string(raw), "DownloadSettings") {
		t.Errorf("exported extra = %s", raw)
	}
}

func TestShareLinksRoundTrip(t *testing.T) {
	for _, node := range []model.ConfigNode{
		{Protocol: "hysteria", Address: "h.example", Port: 443, Password: "us:p@s/w%", Extra: "salamander|a b&c", TLS: "tls"},
		{Protocol: "trojan", Address: "h.example", Port: 443, Password: "a:b@c/d", TLS: "tls"},
		{Protocol: "socks", Address: "h.example", Port: 1080, Username: "us", Password: "p:@/ s"},
	} {
		uri, err := BuildShareURI(node)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(uri, "socks5://") {
			t.Errorf("other clients do not know %s", uri)
		}
		// Other clients read a bare ":" as the start of a second field.
		if user, _, _ := strings.Cut(strings.SplitN(uri, "://", 2)[1], "@"); strings.Contains(user, ":") {
			t.Errorf("%s: the password is not encoded", uri)
		}
		back := parseNode(t, uri)
		if back.Username != node.Username || back.Password != node.Password || node.Extra != "" && back.Extra != node.Extra {
			t.Errorf("%s: got user=%q pass=%q extra=%q", uri, back.Username, back.Password, back.Extra)
		}
	}
}

func TestExportNotesInsecureNodes(t *testing.T) {
	insecure := parseNode(t, "trojan://pw@h.example:443?sni=a.example&allowInsecure=1#A")
	hop := model.ConfigNode{Protocol: "socks", Address: "192.0.2.1", Port: 1080}
	for name, export := range map[string]func() (string, string, string, error){
		"direct": func() (string, string, string, error) { return BuildExportXrayJSON(insecure, nil, true, "", "") },
		"exit":   func() (string, string, string, error) { return BuildExportXrayJSON(hop, &insecure, false, "", "") },
	} {
		raw, _, note, err := export()
		if err != nil {
			t.Fatal(err)
		}
		if note == "" {
			t.Errorf("%s: nothing says that the certificate is checked", name)
		}
		if _, err := core.LoadConfig("json", strings.NewReader(raw)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
