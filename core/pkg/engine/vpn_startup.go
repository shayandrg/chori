package engine

import (
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Use the running mixed inbound. A direct request from Chori bypasses Android VPN.
func checkVPNStartup(port int) error {
	proxy := &url.URL{Scheme: "socks5", Host: fmt.Sprintf("127.0.0.1:%d", port)}
	client := &http.Client{
		Transport:     &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true},
		Timeout:       4 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return checkVPNResponses(client, "https://www.gstatic.com/generate_204", "https://cp.cloudflare.com/generate_204")
}

func checkVPNResponses(client *http.Client, targets ...string) error {
	for _, target := range targets {
		resp, err := client.Get(target)
		if err != nil {
			continue
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusNoContent {
			return nil
		}
	}
	return fmt.Errorf("VPN connectivity check failed through the local proxy")
}
