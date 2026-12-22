package xraywrap

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/parser"
	"github.com/xtls/xray-core/core"
)

func TestBuildShareURIMutatedCDNAddress(t *testing.T) {
	orig := "vless://11111111-1111-4111-8111-111111111111@old.example.com:443?encryption=none&security=tls&sni=cdn.example.com&fp=chrome&type=ws&host=cdn.example.com&path=%2Fws#Old"
	node, reason, ok := parser.ParseURI(orig)
	if !ok {
		t.Fatalf("parse failed: %s", reason)
	}
	node.Address = "104.16.132.229"
	node.Remark = "Cloudflare · 104.16.132.229"

	uri, err := BuildShareURI(node)
	if err != nil {
		t.Fatalf("BuildShareURI: %v", err)
	}
	if !strings.Contains(uri, "@104.16.132.229:443?") {
		t.Fatalf("expected mutated CDN IP in URI, got %s", uri)
	}
	if strings.Contains(uri, "old.example.com") {
		t.Fatalf("stale RawURI leaked old address into %s", uri)
	}

	reparsed, reason, ok := parser.ParseURI(uri)
	if !ok {
		t.Fatalf("reparse failed (%s): %s", reason, uri)
	}
	if reparsed.Address != "104.16.132.229" || reparsed.SNI != "cdn.example.com" || reparsed.Host != "cdn.example.com" || reparsed.Path != "/ws" {
		t.Fatalf("round-trip mismatch: %+v", reparsed)
	}
}

func TestBuildShareURIVMessAndIPv6(t *testing.T) {
	node := model.ConfigNode{
		Protocol: "vmess",
		Remark:   "Fastly 1",
		Address:  "151.101.1.69",
		Port:     80,
		UUID:     "22222222-2222-4222-8222-222222222222",
		Security: "auto",
		Network:  "ws",
		Host:     "fastly.example.com",
		Path:     "/v",
		TLS:      "none",
	}
	uri, err := BuildShareURI(node)
	if err != nil {
		t.Fatalf("vmess BuildShareURI: %v", err)
	}
	reparsed, reason, ok := parser.ParseURI(uri)
	if !ok || reparsed.Address != "151.101.1.69" || reparsed.Host != "fastly.example.com" {
		t.Fatalf("vmess round-trip failed (%s): %+v", reason, reparsed)
	}

	v6 := model.ConfigNode{
		Protocol: "trojan",
		Remark:   "v6",
		Address:  "2001:db8::1",
		Port:     443,
		Password: "secret",
		TLS:      "tls",
		SNI:      "sni.example.com",
	}
	v6URI, err := BuildShareURI(v6)
	if err != nil {
		t.Fatalf("trojan v6 BuildShareURI: %v", err)
	}
	if !strings.Contains(v6URI, "@[2001:db8::1]:443?") {
		t.Fatalf("expected bracketed IPv6 in %s", v6URI)
	}

	fragNode := model.ConfigNode{
		Protocol: "vless",
		Remark:   "Fragment 108",
		Address:  "104.16.132.229",
		Port:     443,
		UUID:     "33333333-3333-4333-8333-333333333333",
		Network:  "ws",
		Host:     "cdn.example.com",
		Path:     "/ws",
		TLS:      "tls",
		SNI:      "cdn.example.com",
		Fragment: &model.FragmentConfig{
			Layer:    "tcp",
			Packets:  "1-3",
			Length:   "20-40",
			Interval: "5-10",
		},
	}
	fragURI, err := BuildShareURI(fragNode)
	if err != nil {
		t.Fatalf("fragment BuildShareURI: %v", err)
	}
	if !strings.Contains(fragURI, "&fragment=20-40,5-10,1-3#") {
		t.Fatalf("expected unescaped fragment query param in %s", fragURI)
	}
}

func TestBuildExportXrayJSONLoadsInCore(t *testing.T) {
	mainNode, _, ok := parser.ParseURI(model.PlaceholderConfigURI)
	if !ok {
		t.Fatal("failed to parse placeholder main config")
	}
	hop := model.ConfigNode{
		Protocol: "socks",
		Remark:   "Hop 1",
		Address:  "1.2.3.4",
		Port:     1080,
		Network:  "tcp",
	}

	t.Run("bridge_chain", func(t *testing.T) {
		raw, remark, note, err := BuildExportXrayJSON(hop, &mainNode, false, "1.1.1.1", "Bridge 1")
		if err != nil {
			t.Fatalf("BuildExportXrayJSON: %v", err)
		}
		if remark != "chori - Bridge 1" || note != "" {
			t.Fatalf("unexpected remark=%q note=%q", remark, note)
		}
		if _, err := core.LoadConfig("json", strings.NewReader(raw)); err != nil {
			t.Fatalf("xray core rejected bridge JSON: %v\n%s", err, raw)
		}
		var doc map[string]interface{}
		if err := json.Unmarshal([]byte(raw), &doc); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(raw, `"dialerProxy":"hop"`) {
			t.Fatalf("missing dialerProxy chain in %s", raw)
		}
		if !strings.Contains(raw, `"vnext"`) || !strings.Contains(raw, `"servers"`) {
			t.Fatalf("expected classic vnext/servers outbound format in %s", raw)
		}
		if strings.Contains(raw, `"network":"raw"`) {
			t.Fatalf("expected network tcp instead of raw in %s", raw)
		}
		for _, key := range []string{`"log"`, `"dns"`, `"inbounds"`, `"outbounds"`, `"routing"`, `"socks-in"`} {
			if !strings.Contains(raw, key) {
				t.Fatalf("missing required key %s in %s", key, raw)
			}
		}
	})

	t.Run("tcp_fragment", func(t *testing.T) {
		fragNode := mainNode
		fragNode.Address = "104.16.132.229"
		fragNode.Fragment = &model.FragmentConfig{
			Layer:    "tcp",
			Packets:  "tlshello",
			Length:   "10-20",
			Interval: "1-3",
		}
		raw, _, note, err := BuildExportXrayJSON(fragNode, nil, true, "1.1.1.1", "Fragment 100")
		if err != nil {
			t.Fatalf("BuildExportXrayJSON: %v", err)
		}
		if note != "" {
			t.Fatalf("unexpected note for tcp fragment: %q", note)
		}
		if _, err := core.LoadConfig("json", strings.NewReader(raw)); err != nil {
			t.Fatalf("xray core rejected tcp fragment JSON: %v\n%s", err, raw)
		}
	})

	t.Run("tls_fragment_note", func(t *testing.T) {
		fragNode := mainNode
		fragNode.Address = "104.16.132.229"
		fragNode.Fragment = &model.FragmentConfig{
			Layer:   "tls",
			TLSMode: "sni_split",
		}
		raw, _, note, err := BuildExportXrayJSON(fragNode, nil, true, "1.1.1.1", "Fragment 101")
		if err != nil {
			t.Fatalf("BuildExportXrayJSON: %v", err)
		}
		if note == "" {
			t.Fatal("expected note explaining tls_split approximation")
		}
		if _, err := core.LoadConfig("json", strings.NewReader(raw)); err != nil {
			t.Fatalf("xray core rejected tls fragment JSON: %v\n%s", err, raw)
		}
	})

	t.Run("cdn_direct", func(t *testing.T) {
		cdnNode := mainNode
		cdnNode.Address = "104.16.132.229"
		raw, _, _, err := BuildExportXrayJSON(cdnNode, nil, true, "1.1.1.1", "Cloudflare 1")
		if err != nil {
			t.Fatalf("BuildExportXrayJSON: %v", err)
		}
		if _, err := core.LoadConfig("json", strings.NewReader(raw)); err != nil {
			t.Fatalf("xray core rejected cdn JSON: %v\n%s", err, raw)
		}
	})
}
