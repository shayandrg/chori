package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/choriconnect/chori-core/pkg/engine"
	"github.com/choriconnect/chori-core/pkg/model"
)

func TestExportEndpointDirectURIAndJSON(t *testing.T) {
	eng := engine.New()
	defer eng.Close()

	sv, err := Start(eng, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer sv.Close()

	postExport := func(req model.ExportRequest) model.ExportResult {
		t.Helper()
		reqBody, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		httpReq, err := http.NewRequest(http.MethodPost, "http://"+sv.Addr+"/api/export", bytes.NewReader(reqBody))
		if err != nil {
			t.Fatal(err)
		}
		httpReq.Header.Set("Authorization", "Bearer "+sv.Token)
		httpReq.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(httpReq)
		if err != nil {
			t.Fatalf("POST /api/export: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(resp.Body)
			t.Fatalf("unexpected status %d: %s", resp.StatusCode, string(b))
		}
		var res model.ExportResult
		if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
			t.Fatal(err)
		}
		return res
	}

	cdn := postExport(model.ExportRequest{
		Label:     "Cloudflare 1",
		Direct:    true,
		DNSServer: "1.1.1.1",
		Hop: model.ConfigNode{
			ID:       "cdn-cf-104.16.132.229",
			Protocol: "vless",
			Remark:   "Cloudflare · 104.16.132.229",
			Address:  "104.16.132.229",
			Port:     443,
			UUID:     "11111111-1111-4111-8111-111111111111",
			Network:  "ws",
			Host:     "cdn.example.com",
			Path:     "/ws",
			TLS:      "tls",
			SNI:      "cdn.example.com",
			RawURI:   "vless://11111111-1111-4111-8111-111111111111@stale.example.com:443#stale",
		},
	})
	if !strings.Contains(cdn.ShareURI, "@104.16.132.229:443?") || strings.Contains(cdn.ShareURI, "stale.example.com") {
		t.Fatalf("unexpected CDN shareUri: %q", cdn.ShareURI)
	}
	if !strings.HasSuffix(cdn.ShareURI, "#chori%20-%20Cloudflare%201") {
		t.Fatalf("expected CDN label remark in shareUri, got %q", cdn.ShareURI)
	}

	frag := postExport(model.ExportRequest{
		Label:     "Fragment 108",
		Direct:    true,
		DNSServer: "1.1.1.1",
		Hop: model.ConfigNode{
			ID:       "frag-tcp-tlshello-10-20-1-3",
			Protocol: "vless",
			Remark:   "TCP · 1-3 · 20-40B · 5-10ms",
			Address:  "104.16.132.229",
			Port:     443,
			UUID:     "11111111-1111-4111-8111-111111111111",
			Network:  "ws",
			Host:     "cdn.example.com",
			Path:     "/ws",
			TLS:      "tls",
			SNI:      "cdn.example.com",
			Fragment: &model.FragmentConfig{
				Layer:    "tcp",
				Packets:  "tlshello",
				Length:   "10-20",
				Interval: "1-3",
			},
		},
	})
	if !strings.Contains(frag.ShareURI, "&fragment=10-20,1-3,tlshello#chori%20-%20Fragment%20108") {
		t.Fatalf("expected direct fragment URI with route label, got %q", frag.ShareURI)
	}
	if !strings.Contains(frag.XrayJSON, `"fragment"`) || !strings.Contains(frag.XrayJSON, `"vnext"`) {
		t.Fatalf("expected classic fragment JSON, got %q", frag.XrayJSON)
	}

	lan := postExport(model.ExportRequest{
		Label:  "LAN",
		Direct: true,
		Hop:    model.ConfigNode{ID: "lan", Protocol: "socks", Address: "192.168.1.20", Port: 2020},
	})
	if lan.ShareURI != "socks://192.168.1.20:2020#chori%20-%20LAN" {
		t.Fatalf("got %q", lan.ShareURI)
	}
	if !strings.Contains(lan.XrayJSON, `"address":"192.168.1.20"`) {
		t.Fatalf("the LAN address is missing in %q", lan.XrayJSON)
	}

	bridge := postExport(model.ExportRequest{
		Label:         "Bridge 1",
		Direct:        false,
		MainConfigURI: model.PlaceholderConfigURI,
		DNSServer:     "1.1.1.1",
		Hop: model.ConfigNode{
			ID:       "hop-1",
			Protocol: "socks",
			Remark:   "Hop 1",
			Address:  "1.2.3.4",
			Port:     1080,
			Network:  "tcp",
		},
	})
	if bridge.ShareURI != "" {
		t.Fatalf("expected empty shareUri for 2-hop bridge, got %q", bridge.ShareURI)
	}
	if !strings.Contains(bridge.XrayJSON, `"dialerProxy":"hop"`) {
		t.Fatalf("expected dialerProxy chain in bridge JSON, got %q", bridge.XrayJSON)
	}
}
