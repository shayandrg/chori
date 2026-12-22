package psiphonclient

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"time"
)

// Both pages have only IPv4 addresses, so they report the server's IPv4.
var ipURLs = []string{"https://1.1.1.1/cdn-cgi/trace", "https://api.ipify.org/"}

var ipv4 = regexp.MustCompile(`\d{1,3}(?:\.\d{1,3}){3}`)

// IP is the address of the Psiphon server in use, as websites would see it.
// It is empty until the lookup is done.
func (c *Client) IP() string {
	ip, _ := c.ip.Load().(string)
	return ip
}

// watchIP looks the IP up again whenever Psiphon has moved to another server.
func (c *Client) watchIP() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-c.done
		cancel()
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.moved:
		}
		if ip := c.lookUpIP(ctx); ctx.Err() == nil && ip != c.IP() {
			c.ip.Store(ip)
			c.opts.OnIP()
		}
	}
}

func (c *Client) lookUpIP(ctx context.Context) string {
	pages := c.opts.IPURLs
	if pages == nil {
		pages = ipURLs
	}
	transport := &http.Transport{
		Proxy:             http.ProxyURL(&url.URL{Scheme: "socks5", Host: fmt.Sprintf("127.0.0.1:%d", c.Port)}),
		DisableKeepAlives: true,
	}
	web := &http.Client{Transport: transport, Timeout: 15 * time.Second}
	for range 3 {
		for _, page := range pages {
			if ip := readIP(ctx, web, page); ip != "" {
				return ip
			}
		}
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(2 * time.Second):
		}
	}
	return ""
}

func readIP(ctx context.Context, web *http.Client, page string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, page, nil)
	if err != nil {
		return ""
	}
	resp, err := web.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil || resp.StatusCode != http.StatusOK {
		return ""
	}
	for _, found := range ipv4.FindAllString(string(body), -1) {
		// The trace page also names its own host, 1.1.1.1.
		if ip, err := netip.ParseAddr(found); err == nil && found != req.URL.Hostname() {
			return ip.String()
		}
	}
	return ""
}
