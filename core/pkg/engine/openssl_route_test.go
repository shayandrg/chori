package engine

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/xraywrap"
)

func TestOpenSSLFragmentConnectAndHotSwap(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer web.Close()

	var mu sync.Mutex
	var hellos []*tls.ClientHelloInfo
	exit := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up, err := net.Dial("tcp", web.Listener.Addr().String())
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer up.Close()
		w.WriteHeader(http.StatusOK)
		c, buf, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer c.Close()
		go func() { _, _ = io.Copy(up, buf) }()
		_, _ = io.Copy(c, up)
	}))
	exit.TLS = &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		mu.Lock()
		defer mu.Unlock()
		hellos = append(hellos, h)
		return nil, nil
	}}
	exit.StartTLS()
	defer exit.Close()
	pin := sha256.Sum256(exit.Certificate().Raw)

	route := func(spec xraywrap.FragmentSpec) model.ConfigNode {
		f := spec.Fragment
		return model.ConfigNode{
			ID: spec.ID, Protocol: "http", Address: "127.0.0.1", Port: exit.Listener.Addr().(*net.TCPAddr).Port,
			TLS: "tls", SNI: "game.exmpl.test", CertSHA256: hex.EncodeToString(pin[:]), Fingerprint: "chrome", Fragment: &f,
		}
	}

	eng := newQuietEngine(t)
	defer eng.Close()
	port := allocFreePort(t)
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true, Proxy: http.ProxyURL(proxyURL)},
	}
	browser := xraywrap.DefaultTLSFragmentSpecs[0]
	for i, spec := range []xraywrap.FragmentSpec{
		xraywrap.OpenSSLFragmentSpecs[0], browser, xraywrap.OpenSSLFragmentSpecs[1],
	} {
		before := eng.xrayInst
		if _, err := eng.Connect(model.ConnectRequest{
			ChainID: spec.ID, Hop: route(spec), Mode: model.ModeLocalProxy, Direct: true,
			HttpPort: port, AllowLan: boolPtr(false),
		}); err != nil {
			t.Fatalf("%s: %v", spec.ID, err)
		}
		if i > 0 && eng.xrayInst != before {
			t.Fatalf("%s: not a hot swap", spec.ID)
		}
		mu.Lock()
		hellos = nil
		mu.Unlock()
		resp, err := client.Get("http://198.51.100.88:80/")
		if err != nil {
			t.Fatalf("%s: %v", spec.ID, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if string(body) != "ok" {
			t.Fatalf("%s: got %q", spec.ID, body)
		}

		mu.Lock()
		if len(hellos) == 0 {
			t.Fatalf("%s: no handshake seen", spec.ID)
		}
		for _, h := range hellos {
			// Only browsers send GREASE values.
			grease := h.CipherSuites[0]&0x0f0f == 0x0a0a
			if grease != (spec.ID == browser.ID) || h.ServerName != "game.exmpl.test" {
				t.Fatalf("%s: wrong handshake for %q, ciphers %x", spec.ID, h.ServerName, h.CipherSuites)
			}
		}
		mu.Unlock()
	}
}
