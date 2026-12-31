package xraywrap

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/xtls/xray-core/core"
)

const siteDialTimeout = 3 * time.Second

// OpenSite asks for a site's front page past the VPN. Any answer with a valid
// certificate will do, which the login or top-up page of an ISP can't give.
// It tries ips when the name can't be looked up.
func OpenSite(ctx context.Context, host string, ips []string, hints FetchHints) error {
	return openSite(ctx, host, "443", func(ctx context.Context) []string {
		ctx, cancel := context.WithTimeout(ctx, siteDialTimeout/2)
		defer cancel()
		found, _ := directDNSResolver(hints).LookupIP(ctx, "ip4", host)
		for _, ip := range found {
			if !isBogusResolvedIP(ip.String()) {
				return append([]string{ip.String()}, ips...)
			}
		}
		return ips
	}, hints)
}

func openSite(ctx context.Context, host, port string, addresses func(context.Context) []string, hints FetchHints) error {
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				err := fmt.Errorf("no address for %s", host)
				for _, ip := range addresses(ctx) {
					var conn net.Conn
					if conn, err = DialDirect(ctx, network, net.JoinHostPort(ip, port), hints.DirectBindIfIndex, hints.DirectSockMark, siteDialTimeout); err == nil {
						return conn, nil
					}
				}
				return nil, err
			},
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/", nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// PullThrough downloads url through an outbound of a running instance and
// returns the bytes that came. The error is nil once the server has answered,
// also when the download was cut short.
func PullThrough(ctx context.Context, inst *core.Instance, tag, url string) (int64, error) {
	req, err := http.NewRequestWithContext(context.WithValue(ctx, probeDialTargetKey{}, probeDialTarget{inst: inst, tag: tag}), http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := liveProber.probeClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, &probeHTTPStatusError{StatusCode: resp.StatusCode}
	}
	n, _ := io.Copy(io.Discard, resp.Body)
	return n, nil
}
