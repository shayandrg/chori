package xraywrap

import (
	"encoding/json"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/choriconnect/chori-core/pkg/geodata"
	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/parser"
	"github.com/xtls/xray-core/core"
)

func TestDefaultIranDirectLoadsInXrayWithSeededGeodata(t *testing.T) {
	geoMgr := geodata.NewManager(t.TempDir(), nil)
	geoMgr.ConfigureXrayAssetEnv()

	mainNode, _, ok := parser.ParseURI(model.TestCloudflareURI)
	if !ok {
		t.Fatal("failed to parse MainConfigURI")
	}
	hopNode, _, ok := parser.ParseURI("vless://11111111-1111-1111-1111-111111111111@198.51.100.10:443?security=tls&type=ws#Hop1")
	if !ok {
		t.Fatal("failed to parse hop URI")
	}

	iranCfg := DefaultIranDirectRoutingConfig()
	cfgBytes, err := BuildRuntimeConfigJSONWithGeo(model.ConnectRequest{
		ChainID:   "chain-iran",
		Hop:       hopNode,
		Mode:      model.ModeLocalProxy,
		HttpPort:  2020,
		DNSServer: "1.1.1.1",
		Routing:   &iranCfg,
	}, mainNode, "198.51.100.10", 0, "", geoMgr)
	if err != nil {
		t.Fatalf("BuildRuntimeConfigJSONWithGeo failed: %v", err)
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal(cfgBytes, &parsed); err != nil {
		t.Fatalf("unmarshal config failed: %v", err)
	}
	routing := parsed["routing"].(map[string]interface{})
	if routing["domainStrategy"] != "IPIfNonMatch" {
		t.Fatalf("expected IPIfNonMatch, got %v", routing["domainStrategy"])
	}

	rawStr := string(cfgBytes)
	if !strings.Contains(rawStr, "geosite:ir") {
		t.Fatalf("expected geosite:ir in compiled routing")
	}
	if !strings.Contains(rawStr, "geoip:ir") {
		t.Fatalf("expected geoip:ir in compiled routing")
	}
	if strings.Contains(rawStr, "geosite:ads") || strings.Contains(rawStr, "category-ads-all") {
		t.Fatalf("did not expect block-ads rule in default Iran routing")
	}
	if len(iranCfg.Rules) != 1 || iranCfg.Rules[0].Name != "iran" {
		t.Fatalf("expected single default rule named 'iran', got %+v", iranCfg.Rules)
	}

	if _, err := core.LoadConfig("json", strings.NewReader(rawStr)); err != nil {
		t.Fatalf("xray core.LoadConfig failed for Iran Direct preset: %v", err)
	}
}

func TestProcessRulesOnlyApplyInVPNModeAndNormalizeCasing(t *testing.T) {
	geoMgr := geodata.NewManager(t.TempDir(), nil)
	geoMgr.ConfigureXrayAssetEnv()

	mainNode, _, _ := parser.ParseURI(model.TestCloudflareURI)
	hopNode, _, _ := parser.ParseURI("vless://11111111-1111-1111-1111-111111111111@198.51.100.10:443?security=tls&type=ws#Hop1")

	rc := &model.RoutingConfig{
		PresetID:       "custom",
		DomainStrategy: "IPIfNonMatch",
		FinalAction:    model.RouteProxy,
		Rules: []model.RoutingRule{
			{
				ID:        "proc-1",
				Name:      "Bypass Discord",
				Enabled:   true,
				Action:    model.RouteDirect,
				Processes: []string{"discord.exe"},
			},
			{
				ID:      "combo-1",
				Name:    "Corp OR Rule",
				Enabled: true,
				Action:  model.RouteDirect,
				Domains: []string{"https://portal.corp.example/login", "*.internal.net"},
				IPs:     []string{"203.0.113.0/24"},
			},
		},
	}

	// Non-VPN mode must omit process rules
	proxyBytes, err := BuildRuntimeConfigJSONWithGeo(model.ConnectRequest{
		ChainID: "c1",
		Hop:     hopNode,
		Mode:    model.ModeSystemProxy,
		Routing: rc,
	}, mainNode, "198.51.100.10", 0, "", geoMgr)
	if err != nil {
		t.Fatalf("proxy mode build failed: %v", err)
	}
	if strings.Contains(string(proxyBytes), "discord") {
		t.Fatal("process rules must NOT be active in System Proxy mode")
	}
	if !strings.Contains(string(proxyBytes), "domain:portal.corp.example") || !strings.Contains(string(proxyBytes), "domain:internal.net") {
		t.Fatalf("expected normalized domain rules in proxy mode: %s", string(proxyBytes))
	}

	// VPN (TUN) mode must include normalized process rules with case variants
	vpnBytes, err := BuildRuntimeConfigJSONWithGeo(model.ConnectRequest{
		ChainID: "c1",
		Hop:     hopNode,
		Mode:    model.ModeTun,
		Routing: rc,
	}, mainNode, "198.51.100.10", 0, "", geoMgr)
	if err != nil {
		t.Fatalf("tun mode build failed: %v", err)
	}
	vpnStr := string(vpnBytes)
	want := []string{`"discord.exe"`, `"Discord.exe"`}
	switch runtime.GOOS {
	case "darwin":
		want = []string{`"program":`, `discord\\.exe`}
	case "linux":
		want = []string{`(^|/)discord$`, `(^|/)Discord$`}
	}
	if !strings.Contains(vpnStr, want[0]) || !strings.Contains(vpnStr, want[1]) {
		t.Fatalf("expected normalized process variants in TUN mode, got %s", vpnStr)
	}
	if _, err := core.LoadConfig("json", strings.NewReader(vpnStr)); err != nil {
		t.Fatalf("xray core.LoadConfig failed for TUN process rules: %v", err)
	}
}

func TestDirectRuleDomainsResolveThroughDirectDNS(t *testing.T) {
	geoMgr := geodata.NewManager(t.TempDir(), nil)
	geoMgr.ConfigureXrayAssetEnv()

	mainNode, _, ok := parser.ParseURI(model.TestCloudflareURI)
	if !ok {
		t.Fatal("failed to parse MainConfigURI")
	}
	hopNode, _, ok := parser.ParseURI("vless://11111111-1111-1111-1111-111111111111@198.51.100.10:443?security=tls&type=ws#Hop1")
	if !ok {
		t.Fatal("failed to parse hop URI")
	}
	build := func(routing model.RoutingConfig) map[string]interface{} {
		t.Helper()
		cfgBytes, err := BuildRuntimeConfigJSONWithGeo(model.ConnectRequest{
			ChainID:   "chain-iran",
			Hop:       hopNode,
			Mode:      model.ModeLocalProxy,
			HttpPort:  2020,
			DNSServer: "1.1.1.1",
			Routing:   &routing,
		}, mainNode, "198.51.100.10", 0, "", geoMgr)
		if err != nil {
			t.Fatalf("BuildRuntimeConfigJSONWithGeo failed: %v", err)
		}
		if _, err := core.LoadConfig("json", strings.NewReader(string(cfgBytes))); err != nil {
			t.Fatalf("xray core.LoadConfig failed: %v", err)
		}
		var parsed map[string]interface{}
		if err := json.Unmarshal(cfgBytes, &parsed); err != nil {
			t.Fatalf("unmarshal config failed: %v", err)
		}
		return parsed
	}

	parsed := build(DefaultIranDirectRoutingConfig())
	servers := parsed["dns"].(map[string]interface{})["servers"].([]interface{})
	if len(servers) != 4 {
		t.Fatalf("expected direct server plus three tunnel servers, got %v", servers)
	}
	direct, ok := servers[0].(map[string]interface{})
	if !ok || direct["address"] != "localhost" || direct["tag"] != directDNSTag || direct["skipFallback"] != true {
		t.Fatalf("expected the OS resolver for direct domains in proxy mode, got %v", servers[0])
	}
	if doms := direct["domains"].([]interface{}); len(doms) != 1 || doms[0] != "geosite:ir" {
		t.Fatalf("expected only geosite:ir on the direct DNS server, got %v", doms)
	}
	if servers[1] != "1.1.1.1" || servers[2] != "8.8.8.8" || servers[3] != "tcp://8.8.8.8" {
		t.Fatalf("tunnel DNS servers changed: %v", servers[1:])
	}
	rules := parsed["routing"].(map[string]interface{})["rules"].([]interface{})
	directIdx, moduleIdx := -1, -1
	for i, r := range rules {
		m := r.(map[string]interface{})
		tags, _ := m["inboundTag"].([]interface{})
		if len(tags) == 1 && tags[0] == directDNSTag && m["outboundTag"] == "direct" {
			directIdx = i
		}
		if len(tags) == 1 && tags[0] == "dns-module" && m["outboundTag"] == "proxy" {
			moduleIdx = i
		}
	}
	if directIdx < 0 || moduleIdx < 0 {
		t.Fatalf("missing DNS routing rules: %v", rules)
	}

	off := DefaultIranDirectRoutingConfig()
	off.DirectDNS = "off"
	servers = build(off)["dns"].(map[string]interface{})["servers"].([]interface{})
	if len(servers) != 3 {
		t.Fatalf("expected tunnel servers only when direct DNS is off, got %v", servers)
	}

	custom := DefaultIranDirectRoutingConfig()
	custom.DirectDNS = "178.22.122.100"
	servers = build(custom)["dns"].(map[string]interface{})["servers"].([]interface{})
	if d := servers[0].(map[string]interface{}); d["address"] != "178.22.122.100" || d["port"] != float64(53) {
		t.Fatalf("expected the chosen server for direct domains, got %v", servers[0])
	}
}

func TestDirectDNSInVPNModeUsesPhysicalNetworkServers(t *testing.T) {
	orig := directSystemDNS
	t.Cleanup(func() { directSystemDNS = orig })
	routing := DefaultIranDirectRoutingConfig()

	directSystemDNS = func(model.TunnelMode) []string { return []string{"192.168.1.1", "10.0.0.1"} }
	servers := buildDNSServers("1.1.1.1", &routing, model.ModeTun, nil)
	if runtime.GOOS == "linux" {
		if len(servers) != 3 || servers[0] != "1.1.1.1" || servers[1] != "8.8.8.8" {
			t.Fatalf("Linux VPN must only use tunnel DNS, got %v", servers)
		}
		return
	}
	if len(servers) != 5 {
		t.Fatalf("expected one direct entry per system server plus tunnel servers, got %v", servers)
	}
	for i, want := range []string{"192.168.1.1", "10.0.0.1"} {
		d := servers[i].(map[string]interface{})
		if d["address"] != want || d["tag"] != directDNSTag || d["port"] != 53 {
			t.Fatalf("server %d: expected %s on the direct tag, got %v", i, want, d)
		}
	}

	directSystemDNS = func(model.TunnelMode) []string { return nil }
	if servers := buildDNSServers("1.1.1.1", &routing, model.ModeTun, nil); len(servers) != 3 {
		t.Fatalf("expected tunnel servers only when no system DNS is known, got %v", servers)
	}
}

func TestSystemDirectDNSUsesOSResolverOutsideVPN(t *testing.T) {
	for _, mode := range []model.TunnelMode{model.ModeLocalProxy, model.ModeSystemProxy} {
		if got := systemDirectDNS(mode); len(got) != 1 || got[0] != "localhost" {
			t.Fatalf("%s: expected the OS resolver, got %v", mode, got)
		}
	}
}

func TestParseResolvConfServersSkipsLoopbackStubs(t *testing.T) {
	conf := []byte(`# managed by systemd-resolved
nameserver 127.0.0.53
nameserver 127.0.1.1
nameserver 192.168.1.1
nameserver fe80::1%eth0
nameserver 2001:4860:4860::8888
options edns0 trust-ad
search lan
`)
	got := parseResolvConfServers(conf)
	if len(got) != 2 || got[0] != "192.168.1.1" || got[1] != "2001:4860:4860::8888" {
		t.Fatalf("unexpected servers: %v", got)
	}
}

func TestLinuxProgramPattern(t *testing.T) {
	re := regexp.MustCompile(linuxProgramPattern(NormalizeProcessPatterns([]string{"firefox", "/opt/My App (x)/run", "/opt/Antigravity/resources/"})))
	for path, want := range map[string]bool{
		"/snap/firefox/8863/usr/lib/firefox/firefox":  true,
		"/snap/firefox/8863/usr/lib/firefox/crash":    false,
		"/usr/bin/firefox-esr":                        false,
		"/usr/bin/notfirefox":                         false,
		"/opt/My App (x)/run":                         true,
		"/home/me/opt/My App (x)/run":                 false,
		"/opt/Antigravity/resources/bin/language_srv": true,
		"/opt/Antigravity/chrome-sandbox":             false,
		"":                                            false,
		"/usr/bin/curl\n/usr/bin/bash\n/usr/lib/firefox/firefox\n/usr/lib/systemd/systemd": true,
		"/usr/bin/curl\n/usr/bin/bash\n/usr/bin/gnome-shell":                               false,
	} {
		if re.MatchString(path) != want {
			t.Errorf("%q: want %v", path, want)
		}
	}
}
