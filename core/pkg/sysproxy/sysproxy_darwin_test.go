package sysproxy

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

// TestSetsAndRestoresTheSystemProxy changes the settings of this Mac for a moment.
func TestSetsAndRestoresTheSystemProxy(t *testing.T) {
	if os.Getenv("CHORI_NET_TEST") == "" {
		t.Skip("CHORI_NET_TEST is not set")
	}
	file := filepath.Join(t.TempDir(), "proxy.json")
	m := &darwinManager{file: file}
	services, err := m.services()
	if err != nil || len(services) == 0 {
		t.Fatalf("services %v, %v", services, err)
	}
	service := services[0]
	before := readService(service)
	if err := setProxy(service, webProxy, macProxy{On: true, Server: "192.0.2.1", Port: 8080}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = setProxy(service, webProxy, before[webProxy.name]) }()

	if err := m.Set(2020, 2020); err != nil {
		t.Fatal(err)
	}
	for name, p := range readService(service) {
		if name != scriptProxy.name && !p.isLocal(2020) {
			t.Errorf("%s of %s is %+v", name, service, p)
		}
	}
	target, _ := url.Parse("https://a.example/")
	if p := m.SystemProxyForURL(target); p != nil {
		t.Errorf("chori would use its own proxy %v", p)
	}
	// A crash forgets everything but the file.
	if err := (&darwinManager{file: file}).ReconcileStartup(false, 2020); err != nil {
		t.Fatal(err)
	}
	after := readService(service)
	if p := after[webProxy.name]; !p.On || p.Server != "192.0.2.1" || p.Port != 8080 {
		t.Errorf("the user's own proxy came back as %+v", p)
	}
	if after[socksProxy.name].On {
		t.Errorf("the SOCKS proxy is still on: %+v", after[socksProxy.name])
	}
}
