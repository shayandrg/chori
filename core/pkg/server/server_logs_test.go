package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/choriconnect/chori-core/pkg/engine"
	"github.com/choriconnect/chori-core/pkg/xraywrap"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/core"
)

func TestServerLogsEndpointReturnsCapturedWarnings(t *testing.T) {
	eng := engine.New()
	defer eng.Close()

	srv, err := Start(eng, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("server.Start failed: %v", err)
	}
	defer func() { _ = srv.Close() }()

	// Boot a minimal Xray core via NewCoreWithSharedDialer so the diagnostic
	// ring-buffer log handler is registered after core.New initializes app/log.
	cfgBytes, err := xraywrap.BuildKillSwitchConfigJSON(0, false)
	if err != nil {
		t.Fatalf("BuildKillSwitchConfigJSON failed: %v", err)
	}
	cfg, err := core.LoadConfig("json", strings.NewReader(string(cfgBytes)))
	if err != nil {
		t.Fatalf("core.LoadConfig failed: %v", err)
	}
	inst, err := xraywrap.NewCoreWithSharedDialer(cfg)
	if err != nil {
		t.Fatalf("NewCoreWithSharedDialer failed: %v", err)
	}
	defer func() { _ = inst.Close() }()

	errors.LogWarning(context.Background(), "server-api-logs-sentinel")

	req, err := http.NewRequest(http.MethodGet, "http://"+srv.Addr+"/api/logs", nil)
	if err != nil {
		t.Fatalf("NewRequest failed: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.Token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /api/logs failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d", resp.StatusCode)
	}

	var entries []xraywrap.LogEntry
	if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil {
		t.Fatalf("decode /api/logs response failed: %v", err)
	}
	found := false
	for _, entry := range entries {
		if strings.Contains(entry.Message, "server-api-logs-sentinel") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected /api/logs to include emitted warning; got %d entries", len(entries))
	}
}

func TestDiagEndpointReturnsTheReport(t *testing.T) {
	srv, err := Start(engine.New(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	req, _ := http.NewRequest(http.MethodGet, "http://"+srv.Addr+"/api/diag", nil)
	req.Header.Set("Authorization", "Bearer "+srv.Token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil || !strings.Contains(body.Text, "== log ==") {
		t.Fatalf("status %d, %v, %q", res.StatusCode, err, body.Text)
	}
}

func TestLiveLogShowsWhatTheAppDid(t *testing.T) {
	srv, err := Start(engine.New(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	ask := func(method, path, body string) (reply struct {
		Lines []string
		Next  int64
	}) {
		req, _ := http.NewRequest(method, "http://"+srv.Addr+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+srv.Token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		_ = json.NewDecoder(res.Body).Decode(&reply)
		return reply
	}
	next := ask("GET", "/api/log", "").Next
	ask("POST", "/api/log", `{"text":"a button broke on secret.example.com"}`)
	ask("POST", "/api/connect", `not json`)
	got := ask("GET", fmt.Sprintf("/api/log?after=%d", next), "")
	text := strings.Join(got.Lines, "\n")
	if !strings.Contains(text, "app: a button broke on <name>") || !strings.Contains(text, "app asked: connect: 400") {
		t.Errorf("%q", text)
	}
	if again := ask("GET", fmt.Sprintf("/api/log?after=%d", got.Next), ""); len(again.Lines) != 0 {
		t.Errorf("%q came again", again.Lines)
	}
}
