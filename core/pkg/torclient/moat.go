package torclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Tor Browser ships no WebTunnel bridges. It asks Tor's bridge service for
// them through a CDN front, because the service itself is blocked wherever
// bridges are needed. These are Tor Browser's own reflector and fronts.
const moatReflector = "https://1723079976.rsc.cdn77.org/"

var moatFronts = []string{"www.phpmyadmin.net", "app.datapacket.com"}

const bridgeCacheAge = 24 * time.Hour

func bridgeCachePath(data string) string { return filepath.Join(data, "bridges.txt") }

// webTunnelBridges prefers the lines a recent scan proved, then asks Tor for
// new ones, then falls back to old lines if the service is out of reach.
func webTunnelBridges(ctx context.Context, lyrebird, data, proxy string) ([]string, error) {
	path := bridgeCachePath(data)
	raw, _ := os.ReadFile(path)
	cached := usableBridges(WebTunnel, strings.Split(string(raw), "\n"))
	if st, err := os.Stat(path); err == nil && len(cached) > 0 && time.Since(st.ModTime()) < bridgeCacheAge {
		return cached, nil
	}
	fetched, err := fetchWebTunnel(ctx, lyrebird, data, proxy)
	if err != nil {
		if len(cached) > 0 && ctx.Err() == nil {
			return cached, nil
		}
		return nil, err
	}
	_ = os.WriteFile(path, []byte(strings.Join(fetched, "\n")), 0600)
	return fetched, nil
}

func fetchWebTunnel(ctx context.Context, lyrebird, data, proxy string) ([]string, error) {
	helper, err := startTransportExe(ctx, lyrebird, data, "meek_lite", proxy)
	if err != nil {
		return nil, err
	}
	defer helper.stop()
	for _, front := range moatFronts {
		var lines []string
		if lines, err = askMoat(ctx, helper.endpoint, front); err == nil {
			return lines, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, fmt.Errorf("could not get WebTunnel bridges: %w", err)
}

func askMoat(ctx context.Context, endpoint, front string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	// Pluggable transports take their arguments as SOCKS credentials.
	proxy := &url.URL{Scheme: "socks5", Host: endpoint, User: url.UserPassword("url="+moatReflector+";front="+front, "\x00")}
	client := http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://bridges.torproject.org/moat/circumvention/defaults", strings.NewReader(`{"transports":["webtunnel"]}`))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/vnd.api+json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("bridge service returned %s", resp.Status)
	}
	return parseMoat(io.LimitReader(resp.Body, 65536))
}

func parseMoat(r io.Reader) ([]string, error) {
	var reply struct {
		Settings []struct {
			Bridges struct {
				Lines []string `json:"bridge_strings"`
			} `json:"bridges"`
		} `json:"settings"`
	}
	if err := json.NewDecoder(r).Decode(&reply); err != nil {
		return nil, err
	}
	var lines []string
	for _, s := range reply.Settings {
		lines = append(lines, usableBridges(WebTunnel, s.Bridges.Lines)...)
	}
	if len(lines) == 0 {
		return nil, errors.New("bridge service had no WebTunnel bridges")
	}
	return lines, nil
}
