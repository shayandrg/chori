package xraywrap

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/choriconnect/chori-core/pkg/ipcountry"
	"github.com/choriconnect/chori-core/pkg/model"
)

// Countries finds where each address is: an IP, or a host name that is
// resolved like it is for a connection. Unknown ones are left out.
func Countries(ctx context.Context, addresses []string, bindIfIndex uint32, sockMark int32) map[string]string {
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		found = map[string]string{}
		slots = make(chan struct{}, 8)
	)
	for _, address := range addresses {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			if country := ipcountry.Of(ResolveIPv4Resilient(ctx, address, bindIfIndex, sockMark)); country != "" {
				mu.Lock()
				defer mu.Unlock()
				found[address] = country
			}
		}()
	}
	wg.Wait()
	return found
}

// entryCountry is where the address of node is. Its traffic can come out
// somewhere else.
func entryCountry(ctx context.Context, node model.ConfigNode, resolvedIP string) string {
	if resolvedIP == "" {
		resolvedIP = ResolveIPv4Resilient(ctx, node.Address, 0, 0)
	}
	return ipcountry.Of(resolvedIP)
}

// Plain HTTP, because some networks break TLS to Cloudflare.
var traceURLs = []string{
	"http://www.cloudflare.com/cdn-cgi/trace",
	"http://cp.cloudflare.com/cdn-cgi/trace",
}

// HomeCountry asks Cloudflare, outside any VPN or proxy, which country this
// device is online in. It is empty when nobody answers.
func HomeCountry(ctx context.Context, bindIfIndex uint32, sockMark int32) string {
	client := &http.Client{
		Timeout: 8 * time.Second,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				host, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				ip := ResolveIPv4Resilient(ctx, host, bindIfIndex, sockMark)
				return DialDirect(ctx, "tcp", net.JoinHostPort(ip, port), bindIfIndex, sockMark, 5*time.Second)
			},
		},
	}
	for _, url := range traceURLs {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return ""
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		resp.Body.Close()
		if country := traceCountry(string(body)); country != "" {
			return country
		}
	}
	return ""
}

// traceCountry reads the "loc" line, which is XX or T1 for no country.
func traceCountry(trace string) string {
	for _, line := range strings.Split(trace, "\n") {
		code, ok := strings.CutPrefix(strings.TrimSpace(line), "loc=")
		if ok && len(code) == 2 && code != "XX" && strings.Trim(code, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") == "" {
			return code
		}
	}
	return ""
}
