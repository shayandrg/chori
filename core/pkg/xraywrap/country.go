package xraywrap

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/xtls/xray-core/core"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/torclient"
)

const countryTimeout = 8 * time.Second

// The second one is not on Cloudflare, which some bridges cannot reach.
var countryURLs = []string{
	"http://www.cloudflare.com/cdn-cgi/trace",
	"https://ipinfo.io/country",
	"http://cp.cloudflare.com/cdn-cgi/trace",
}

// These addresses are in every country at once.
var cdnPrefixes = []netip.Prefix{
	netip.MustParsePrefix("103.21.244.0/22"),
	netip.MustParsePrefix("103.22.200.0/22"),
	netip.MustParsePrefix("103.31.4.0/22"),
	netip.MustParsePrefix("104.16.0.0/13"),
	netip.MustParsePrefix("104.24.0.0/14"),
	netip.MustParsePrefix("108.162.192.0/18"),
	netip.MustParsePrefix("131.0.72.0/22"),
	netip.MustParsePrefix("141.101.64.0/18"),
	netip.MustParsePrefix("151.101.0.0/16"),
	netip.MustParsePrefix("162.158.0.0/15"),
	netip.MustParsePrefix("172.64.0.0/13"),
	netip.MustParsePrefix("173.245.48.0/20"),
	netip.MustParsePrefix("188.114.96.0/20"),
	netip.MustParsePrefix("190.93.240.0/20"),
	netip.MustParsePrefix("197.234.240.0/22"),
	netip.MustParsePrefix("198.41.128.0/17"),
	netip.MustParsePrefix("199.232.0.0/16"),
}

// measureCountry asks through node alone which country its traffic comes out
// in. A bridge behind a CDN or a relay is not where its address says.
func (p *Prober) measureCountry(ctx context.Context, node model.ConfigNode, ip string) string {
	ob, err := BuildOutboundDetour(node, "country", "", ip, 0, "")
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, countryTimeout)
	defer cancel()
	country := ""
	_ = p.withSingleTag(ob, func(inst *core.Instance, tag string) error {
		ctx := context.WithValue(ctx, probeDialTargetKey{}, probeDialTarget{inst: inst, tag: tag})
		for _, url := range countryURLs {
			if country = p.askCountry(ctx, url); country != "" || ctx.Err() != nil {
				break
			}
		}
		return nil
	})
	return country
}

// speedAndCountry asks for the country while speed runs, so that it takes no
// extra time. A bridge that fails the speed test is not waited for.
func (p *Prober) speedAndCountry(ctx context.Context, node model.ConfigNode, ip string, speed func() (int64, error)) (int64, string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	country := make(chan string, 1)
	go func() { country <- p.measureCountry(ctx, node, ip) }()
	bps, err := speed()
	if err != nil || bps <= 0 {
		cancel()
	}
	return bps, <-country, err
}

func (p *Prober) askCountry(ctx context.Context, url string) string {
	ctx, cancel := context.WithTimeout(ctx, countryTimeout/2)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := p.probeClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if err != nil {
		return ""
	}
	return parseCountry(string(body))
}

// parseCountry reads a Cloudflare trace or a bare country code.
func parseCountry(body string) string {
	code := strings.TrimSpace(body)
	for _, line := range strings.Split(body, "\n") {
		if loc, ok := strings.CutPrefix(line, "loc="); ok {
			code = strings.TrimSpace(loc)
		}
	}
	if len(code) != 2 || code == "XX" || strings.Trim(code, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		return ""
	}
	return code
}

// guessCountry is for a bridge that does not answer: the country of its
// address, or else the flag its publisher put in the name.
func guessCountry(node model.ConfigNode, ip string) string {
	if ip == "" {
		ip = node.Address
	}
	if addr, err := netip.ParseAddr(ip); err == nil && !isCDN(addr) {
		if country := torclient.Country(ip); country != "" {
			return country
		}
	}
	return flagCountry(node.Remark)
}

func isCDN(addr netip.Addr) bool {
	for _, prefix := range cdnPrefixes {
		if prefix.Contains(addr.Unmap()) {
			return true
		}
	}
	return false
}

// flagCountry reads the first flag emoji, which is two letters from U+1F1E6.
func flagCountry(text string) string {
	first := rune(0)
	for _, r := range text {
		if r < 0x1F1E6 || r > 0x1F1FF {
			first = 0
			continue
		}
		if first != 0 {
			return string([]rune{first - 0x1F1E6 + 'A', r - 0x1F1E6 + 'A'})
		}
		first = r
	}
	return ""
}

// setCountry keeps a measured country when the new one is only a guess.
func setCountry(item *model.ProxyChainItem, measured, ip string) {
	if measured != "" {
		item.Country, item.CountryMeasured = measured, true
	} else if !item.CountryMeasured {
		if guess := guessCountry(item.Hop, ip); guess != "" {
			item.Country = guess
		}
	}
}

// FindCountries fills in the country of each bridge that has no measured one.
// Bridges on one server share what is known about it.
func FindCountries(ctx context.Context, items []model.ProxyChainItem) error {
	prober, err := NewProber("")
	if err != nil {
		return fmt.Errorf("find bridge countries: %w", err)
	}
	defer prober.Close()
	nodes := make([]model.ConfigNode, len(items))
	for i, item := range items {
		nodes[i] = item.Hop
	}
	ips := resolveHostnamesBatch(ctx, nodes, 8, 2*time.Second)
	var wg sync.WaitGroup
	slots := make(chan struct{}, 6)
	for i := range items {
		if items[i].CountryMeasured {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			ip := ips[items[i].Hop.Address]
			setCountry(&items[i], prober.measureCountry(ctx, items[i].Hop, ip), ip)
		}()
	}
	wg.Wait()
	shareCountries(items)
	return ctx.Err()
}

func shareCountries(items []model.ProxyChainItem) {
	server := func(item model.ProxyChainItem) string {
		return net.JoinHostPort(strings.ToLower(item.Hop.Address), fmt.Sprint(item.Hop.Port))
	}
	known := map[string]model.ProxyChainItem{}
	for _, item := range items {
		if old, ok := known[server(item)]; item.Country != "" && (!ok || item.CountryMeasured && !old.CountryMeasured) {
			known[server(item)] = item
		}
	}
	for i := range items {
		if from, ok := known[server(items[i])]; ok && !items[i].CountryMeasured {
			items[i].Country = from.Country
		}
	}
}
