package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/choriconnect/chori-core/pkg/applog"
	"github.com/choriconnect/chori-core/pkg/diag"
	"github.com/choriconnect/chori-core/pkg/engine"
	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/realcard"
	"github.com/choriconnect/chori-core/pkg/tun"
)

type Server struct {
	Engine *engine.Engine
	Token  string
	Addr   string
	ln     net.Listener
	httpSv *http.Server
}

func writeFirewall(w http.ResponseWriter, do func() (tun.FirewallState, error)) {
	st, err := do()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func Start(eng *engine.Engine, addr string) (*Server, error) {
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}

	tokBytes := make([]byte, 16)
	_, _ = rand.Read(tokBytes)
	token := hex.EncodeToString(tokBytes)

	s := &Server{
		Engine: eng,
		Token:  token,
		Addr:   ln.Addr().String(),
		ln:     ln,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", s.handleHealth)
	mux.HandleFunc("/api/status", s.auth(s.handleStatus))
	mux.HandleFunc("/api/scan/start", s.auth(s.handleScanStart))
	mux.HandleFunc("/api/scan/stop", s.auth(s.handleScanStop))
	mux.HandleFunc("/api/scan/snapshot", s.auth(s.handleScanSnapshot))
	mux.HandleFunc("/api/cdn-scan/start", s.auth(s.handleCdnScanStart))
	mux.HandleFunc("/api/cdn-scan/stop", s.auth(s.handleCdnScanStop))
	mux.HandleFunc("/api/cdn-scan/snapshot", s.auth(s.handleCdnScanSnapshot))
	mux.HandleFunc("/api/fragment-scan/start", s.auth(s.handleFragmentScanStart))
	mux.HandleFunc("/api/fragment-scan/stop", s.auth(s.handleFragmentScanStop))
	mux.HandleFunc("/api/fragment-scan/snapshot", s.auth(s.handleFragmentScanSnapshot))
	mux.HandleFunc("/api/speedtest/start", s.auth(s.handleDirectSpeedStart))
	mux.HandleFunc("GET /api/home-country", s.auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"country": s.Engine.HomeCountry(r.Context())})
	}))
	mux.HandleFunc("GET /api/lan-ip", s.auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"ip": s.Engine.LanIP()})
	}))
	mux.HandleFunc("GET /api/tor/circuits", s.auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"circuits": s.Engine.TorCircuits(r.Context())})
	}))
	mux.HandleFunc("POST /api/tor/scan", s.auth(s.handleTorScan))
	mux.HandleFunc("POST /api/tor/stop", s.auth(func(w http.ResponseWriter, r *http.Request) {
		s.Engine.StopTorScan()
		writeJSON(w, http.StatusOK, map[string]bool{"stopped": true})
	}))
	mux.HandleFunc("POST /api/warp/test", s.auth(handleRouteTest(func(ctx context.Context, req model.RouteTestRequest) (map[string]any, error) {
		results, err := eng.TestWarp(ctx, req)
		return map[string]any{"results": results}, err
	})))
	mux.HandleFunc("POST /api/psiphon/test", s.auth(handleRouteTest(eng.TestPsiphon)))
	mux.HandleFunc("POST /api/vpngate/test", s.auth(handleRouteTest(eng.TestVPNGate)))
	mux.HandleFunc("POST /api/connect/cancel", s.auth(func(w http.ResponseWriter, r *http.Request) {
		s.Engine.CancelStart()
		writeJSON(w, http.StatusOK, map[string]bool{"stopped": true})
	}))
	mux.HandleFunc("/api/speedtest/stop", s.auth(s.handleDirectSpeedStop))
	mux.HandleFunc("/api/saved-retest/start", s.auth(s.handleSavedRetestStart))
	mux.HandleFunc("/api/saved-retest/stop", s.auth(s.handleSavedRetestStop))
	mux.HandleFunc("POST /api/countries", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Addresses []string `json:"addresses"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, newCountriesReply(s.Engine.Places(r.Context(), req.Addresses)))
	}))
	mux.HandleFunc("POST /api/routes/pick", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var req model.RoutePickRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		picked, err := eng.PickRoute(r.Context(), req)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, picked)
	}))
	mux.HandleFunc("POST /api/routes/forget", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			IDs []string `json:"ids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		for _, id := range req.IDs {
			eng.ForgetRoute(id)
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/marker/share", s.auth(func(w http.ResponseWriter, r *http.Request) {
		marker, err := eng.ShareMarker()
		if err != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, marker)
	}))
	mux.HandleFunc("POST /api/marker/use", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var marker realcard.Marker
		if err := json.NewDecoder(r.Body).Decode(&marker); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		realcard.UseMarker(marker)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("/api/connect", s.auth(s.handleConnect))
	mux.HandleFunc("/api/disconnect", s.auth(s.handleDisconnect))
	mux.HandleFunc("/api/shutdown", s.auth(s.handleShutdown))
	mux.HandleFunc("/api/sysproxy/reconcile", s.auth(s.handleSysProxyReconcile))
	mux.HandleFunc("POST /api/sysproxy/disable-for-vpn", s.auth(func(w http.ResponseWriter, r *http.Request) {
		if err := s.Engine.DisableProxyForVPN(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("GET /api/log", s.auth(func(w http.ResponseWriter, r *http.Request) {
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		lines, next := applog.Since(after)
		writeJSON(w, http.StatusOK, map[string]any{"lines": lines, "next": next, "run": applog.Run})
	}))
	mux.HandleFunc("POST /api/log", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		applog.Foreign("app", body.Text)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("GET /api/diag", s.auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"text": diag.Report(eng)})
	}))
	mux.HandleFunc("GET /api/firewall", s.auth(func(w http.ResponseWriter, r *http.Request) {
		writeFirewall(w, tun.CheckFirewall)
	}))
	mux.HandleFunc("POST /api/firewall/ask", s.auth(func(w http.ResponseWriter, r *http.Request) {
		writeFirewall(w, tun.AskFirewall)
	}))
	mux.HandleFunc("POST /api/firewall/allow-outgoing", s.auth(func(w http.ResponseWriter, r *http.Request) {
		writeFirewall(w, tun.AllowOutgoing)
	}))
	mux.HandleFunc("/api/port/free", s.auth(s.handlePortFree))
	mux.HandleFunc("/api/main-config", s.auth(s.handleMainConfig))
	mux.HandleFunc("/api/geodata/status", s.auth(s.handleGeoDataStatus))
	mux.HandleFunc("/api/geodata/config", s.auth(s.handleGeoDataConfig))
	mux.HandleFunc("/api/geodata/update", s.auth(s.handleGeoDataUpdate))
	mux.HandleFunc("/api/processes", s.auth(s.handleProcesses))
	mux.HandleFunc("/api/routing/validate", s.auth(s.handleRoutingValidate))
	mux.HandleFunc("/api/export", s.auth(s.handleExport))
	mux.HandleFunc("/api/events", s.auth(s.handleEvents))
	mux.HandleFunc("/api/logs", s.auth(s.handleLogs))

	s.httpSv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		_ = s.httpSv.Serve(ln)
	}()
	return s, nil
}

func (s *Server) Port() int {
	if tcpAddr, ok := s.ln.Addr().(*net.TCPAddr); ok {
		return tcpAddr.Port
	}
	return 0
}

func (s *Server) Close() error {
	// The app's event stream never ends by itself, so waiting longer is no use.
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if s.httpSv.Shutdown(ctx) == nil {
		return nil
	}
	return s.httpSv.Close()
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if got == "" {
			got = r.URL.Query().Get("token")
		}
		if got != s.Token {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if r.Method != http.MethodPost || r.URL.Path == "/api/log" {
			next(w, r)
			return
		}
		began := time.Now()
		answer := &answerWriter{ResponseWriter: w, code: http.StatusOK}
		next(answer, r)
		line := fmt.Sprintf("%s: %d after %v", strings.TrimPrefix(r.URL.Path, "/api/"), answer.code, time.Since(began).Round(time.Millisecond))
		if answer.code != http.StatusOK {
			line += " " + strings.TrimSpace(string(answer.start))
		} else if r.URL.Path == "/api/connect" {
			st := s.Engine.Status()
			line += fmt.Sprintf(", %s over %s", st.Mode, st.ActiveLabel)
		}
		applog.Foreign("app asked", line)
	}
}

// answerWriter remembers how a request ended, for the log.
type answerWriter struct {
	http.ResponseWriter
	code  int
	start []byte
}

func (w *answerWriter) WriteHeader(code int) {
	w.code = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *answerWriter) Write(p []byte) (int, error) {
	if room := 400 - len(w.start); room > 0 {
		w.start = append(w.start, p[:min(room, len(p))]...)
	}
	return w.ResponseWriter.Write(p)
}

// Unwrap gives http.ResponseController the real writer.
func (w *answerWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Engine.Status())
}

func (s *Server) handleMainConfig(w http.ResponseWriter, r *http.Request) {
	uri := r.URL.Query().Get("uri")
	b, err := engine.ParseMainConfigInfo(uri)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}

func (s *Server) handleScanStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var req model.ScanRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	if err := s.Engine.StartScan(context.Background(), req); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	prog, _ := s.Engine.ScanSnapshot()
	writeJSON(w, http.StatusAccepted, prog)
}

func (s *Server) handleScanStop(w http.ResponseWriter, r *http.Request) {
	s.Engine.StopScan()
	writeJSON(w, http.StatusOK, map[string]bool{"stopped": true})
}

func (s *Server) handleScanSnapshot(w http.ResponseWriter, r *http.Request) {
	prog, chains := s.Engine.ScanSnapshot()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"progress": prog,
		"chains":   chains,
	})
}

func (s *Server) handleCdnScanStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var req model.CdnScanRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	if err := s.Engine.StartCdnScan(context.Background(), req); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	prog, _ := s.Engine.CdnScanSnapshot()
	writeJSON(w, http.StatusAccepted, prog)
}

func (s *Server) handleCdnScanStop(w http.ResponseWriter, r *http.Request) {
	s.Engine.StopCdnScan()
	writeJSON(w, http.StatusOK, map[string]bool{"stopped": true})
}

func (s *Server) handleCdnScanSnapshot(w http.ResponseWriter, r *http.Request) {
	prog, items := s.Engine.CdnScanSnapshot()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"progress": prog,
		"items":    items,
	})
}

func (s *Server) handleFragmentScanStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var req model.FragmentScanRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	if err := s.Engine.StartFragmentScan(context.Background(), req); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	prog, _ := s.Engine.FragmentScanSnapshot()
	writeJSON(w, http.StatusAccepted, prog)
}

func (s *Server) handleFragmentScanStop(w http.ResponseWriter, r *http.Request) {
	s.Engine.StopFragmentScan()
	writeJSON(w, http.StatusOK, map[string]bool{"stopped": true})
}

func (s *Server) handleFragmentScanSnapshot(w http.ResponseWriter, r *http.Request) {
	prog, items := s.Engine.FragmentScanSnapshot()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"progress": prog,
		"items":    items,
	})
}

func (s *Server) handleDirectSpeedStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var req model.DirectSpeedRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	if err := s.Engine.StartDirectSpeedTest(context.Background(), req); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, s.Engine.DirectSpeedSnapshot())
}

func (s *Server) handleDirectSpeedStop(w http.ResponseWriter, r *http.Request) {
	s.Engine.StopDirectSpeedTest()
	writeJSON(w, http.StatusOK, map[string]bool{"stopped": true})
}

func (s *Server) handleSavedRetestStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var req model.SavedRetestRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	if err := s.Engine.StartSavedRetest(context.Background(), req); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, s.Engine.SavedRetestSnapshot())
}

func (s *Server) handleSavedRetestStop(w http.ResponseWriter, r *http.Request) {
	s.Engine.StopSavedRetest()
	writeJSON(w, http.StatusOK, map[string]bool{"stopped": true})
}

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var req model.ConnectRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	st, err := s.Engine.ConnectContext(r.Context(), req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]interface{}{
			"error":  err.Error(),
			"status": st,
		})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleTorScan(w http.ResponseWriter, r *http.Request) {
	var req model.ConnectRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	result, err := s.Engine.ScanTor(r.Context(), req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func handleRouteTest[T any](test func(context.Context, model.RouteTestRequest) (T, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req model.RouteTestRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		result, err := test(r.Context(), req)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, result)
	}
}

func (s *Server) handleDisconnect(w http.ResponseWriter, r *http.Request) {
	st := s.Engine.Disconnect()
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleShutdown(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var req struct {
		ProxyPort int  `json:"proxyPort"`
		KeepBlock bool `json:"keepBlock"` // the app is coming right back
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	if req.KeepBlock {
		s.Engine.Abandon()
	} else {
		s.Engine.Shutdown(req.ProxyPort)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleSysProxyReconcile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var req struct {
		ExpectSystemProxy bool `json:"expectSystemProxy"`
		ProxyPort         int  `json:"proxyPort"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	if err := s.Engine.ReconcileStartupProxy(req.ExpectSystemProxy, req.ProxyPort); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePortFree(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var req model.PortFreeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if req.Port < 1 || req.Port > 65535 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("port %d is out of range (1-65535)", req.Port)})
		return
	}
	writeJSON(w, http.StatusOK, s.Engine.FreePort(req))
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Engine.RecentLogs())
}

func (s *Server) handleGeoDataStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Engine.GeoDataStatus())
}

func (s *Server) handleGeoDataConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var cfg model.GeoDataConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, s.Engine.SetGeoDataConfig(cfg))
}

func (s *Server) handleGeoDataUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	st, err := s.Engine.UpdateGeoData(ctx)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]interface{}{
			"error":  err.Error(),
			"status": st,
		})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleProcesses(w http.ResponseWriter, r *http.Request) {
	procs, err := s.Engine.ListApps()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"processes": procs})
}

func (s *Server) handleRoutingValidate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
		return
	}
	var req struct {
		Mode    model.TunnelMode     `json:"mode"`
		Routing *model.RoutingConfig `json:"routing"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.Engine.ValidateRouting(req.Routing, req.Mode); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	id, ch := s.Engine.Subscribe()
	defer s.Engine.Unsubscribe(id)

	// Send immediate snapshot
	prog, chains := s.Engine.ScanSnapshot()
	cdnProg, cdnItems := s.Engine.CdnScanSnapshot()
	fragProg, fragItems := s.Engine.FragmentScanSnapshot()
	sendSSE(w, model.EventEnvelope{Type: "status", Payload: s.Engine.Status()})
	sendSSE(w, model.EventEnvelope{Type: "geodata_status", Payload: s.Engine.GeoDataStatus()})
	sendSSE(w, model.EventEnvelope{Type: "progress", Payload: prog})
	if len(chains) > 0 {
		sendSSE(w, model.EventEnvelope{Type: "chains_snapshot", Payload: chains})
	}
	sendSSE(w, model.EventEnvelope{Type: "cdn_progress", Payload: cdnProg})
	if len(cdnItems) > 0 {
		sendSSE(w, model.EventEnvelope{Type: "cdn_snapshot", Payload: cdnItems})
	}
	sendSSE(w, model.EventEnvelope{Type: "fragment_progress", Payload: fragProg})
	if len(fragItems) > 0 {
		sendSSE(w, model.EventEnvelope{Type: "fragment_snapshot", Payload: fragItems})
	}
	ds := s.Engine.DirectSpeedSnapshot()
	if ds.Running || ds.TestedAt > 0 || ds.Error != "" {
		sendSSE(w, model.EventEnvelope{Type: "direct_speed", Payload: ds})
	}
	savedProg := s.Engine.SavedRetestSnapshot()
	if savedProg.Phase != "idle" && savedProg.Phase != "" {
		sendSSE(w, model.EventEnvelope{Type: "saved_progress", Payload: savedProg})
	}
	flusher.Flush()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case ev, open := <-ch:
			if !open {
				return
			}
			if !sendSSE(w, ev) {
				return
			}
			// Drain any immediately queued events in the channel before flushing
			// so burst updates coalesce into a single socket write.
		drain:
			for i := 0; i < 16; i++ {
				select {
				case nextEv, ok := <-ch:
					if !ok {
						flusher.Flush()
						return
					}
					if !sendSSE(w, nextEv) {
						return
					}
				default:
					break drain
				}
			}
			flusher.Flush()
		}
	}
}

func sendSSE(w http.ResponseWriter, ev model.EventEnvelope) bool {
	b, err := json.Marshal(ev)
	if err != nil {
		return true
	}
	_, err = fmt.Fprintf(w, "data: %s\n\n", b)
	return err == nil
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
