package vpngate

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	listHost = "www.vpngate.net"
	listPath = "/en/"
	// Relays run on home computers. One that has not been listed for this long
	// has most likely moved to another address.
	relayMemory = 7 * 24 * time.Hour
	maxRelays   = 400
	maxList     = 8 << 20
)

// Relay is one VPN Gate server and the ports it can be reached on.
type Relay struct {
	Host    string `json:"host"`
	IP      string `json:"ip"`
	Country string `json:"country"`        // two letters
	TCP     int    `json:"tcp,omitempty"`  // SSL-VPN
	SSTP    int    `json:"sstp,omitempty"` // normally the same port as TCP
	OVPNTCP int    `json:"ovpnTcp,omitempty"`
	OVPNUDP int    `json:"ovpnUdp,omitempty"`
	L2TP    bool   `json:"l2tp,omitempty"`
	Seen    int64  `json:"seen"` // Unix time of the last list that had it
}

// Endpoints lists every way into the relay.
func (r Relay) Endpoints() []Endpoint {
	var out []Endpoint
	add := func(m Method, port int) {
		out = append(out, Endpoint{Host: r.Host, IP: r.IP, Country: r.Country, Method: m, Port: port})
	}
	if r.TCP > 0 {
		add(SSLVPN, r.TCP)
	}
	if r.SSTP > 0 {
		add(SSTP, r.SSTP)
	}
	if r.OVPNTCP > 0 {
		add(OpenVPNTCP, r.OVPNTCP)
	}
	if r.OVPNUDP > 0 {
		add(OpenVPNUDP, r.OVPNUDP)
	}
	if r.L2TP {
		add(L2TP, 0)
	}
	return out
}

// seedList is a list from the day of the build, for a first start on a network
// where VPN Gate's site does not open.
//
//go:embed relays.json.gz
var seedList []byte

// Relays returns the relays to use, newest first. The site lists a hundred of
// its thousands of relays at a time, so lists from earlier days are kept in dir
// and added to. The error only says why the list could not be refreshed.
func Relays(ctx context.Context, dir string, dials ...DialFunc) ([]Relay, error) {
	path := filepath.Join(dir, "relays.json")
	known := readRelays(path)
	var fresh []Relay
	var err error
	for _, dial := range dials {
		if fresh, err = fetch(ctx, dial); err == nil {
			break
		}
	}
	all := merge(fresh, known, time.Now())
	if len(all) == 0 {
		return seedRelays(), err
	}
	if len(fresh) > 0 {
		if raw, jsonErr := json.Marshal(all); jsonErr == nil && os.MkdirAll(dir, 0o700) == nil {
			_ = os.WriteFile(path, raw, 0o600)
		}
	}
	return all, err
}

func readRelays(path string) []Relay {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []Relay
	_ = json.Unmarshal(raw, &out)
	return out
}

func seedRelays() []Relay {
	z, err := gzip.NewReader(bytes.NewReader(seedList))
	if err != nil {
		return nil
	}
	var out []Relay
	_ = json.NewDecoder(z).Decode(&out)
	return out
}

// merge drops relays in Iran, which are behind the same filter as the user.
func merge(fresh, known []Relay, now time.Time) []Relay {
	var out []Relay
	seen := map[string]bool{}
	for _, r := range append(slices.Clone(fresh), known...) {
		if r.Country == "IR" || seen[r.Host] || seen[r.IP] || now.Sub(time.Unix(r.Seen, 0)) > relayMemory {
			continue
		}
		seen[r.Host], seen[r.IP] = true, true
		out = append(out, r)
	}
	slices.SortStableFunc(out, func(a, b Relay) int { return int(b.Seen - a.Seen) })
	return out[:min(len(out), maxRelays)]
}

// siteIPs are VPN Gate's web servers, for networks that block public DNS too.
var siteIPs = []string{"130.158.75.35", "130.158.75.39", "130.158.75.40", "130.158.75.42"}

// fetch loads the list from VPN Gate's own site. Filters recognise the site by
// its name in DNS and in the TLS handshake. Both are avoided: the name is looked
// up over TCP, and the handshake carries none.
func fetch(ctx context.Context, dial DialFunc) ([]Relay, error) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	addrs := siteAddrs(ctx, dial)
	// One request is enough when the first address works.
	relays, _, err := hedge(ctx, len(addrs), len(addrs), 3*time.Second, func(ctx context.Context, i int) ([]Relay, error) {
		return fetchFrom(ctx, dial, addrs[i])
	}, func([]Relay) {})
	if err != nil {
		return nil, fmt.Errorf("VPN Gate's server list did not load: %w", err)
	}
	return relays, nil
}

func siteAddrs(ctx context.Context, dial DialFunc) []string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	servers := []string{"8.8.8.8:53", "9.9.9.9:53", "1.1.1.1:53"}
	found := make(chan []string, len(servers))
	for _, server := range servers {
		go func() {
			r := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dial(ctx, "tcp4", server)
			}}
			ips, _ := r.LookupNetIP(ctx, "ip4", listHost)
			var out []string
			for _, ip := range ips {
				// A filter answers with an address of its own network.
				if ip = ip.Unmap(); ip.IsGlobalUnicast() && !ip.IsPrivate() {
					out = append(out, ip.String())
				}
			}
			found <- out
		}()
	}
	for range servers {
		if ips := <-found; len(ips) > 0 {
			return ips
		}
	}
	return siteIPs
}

func fetchFrom(ctx context.Context, dial DialFunc, ip string) ([]Relay, error) {
	t := &http.Transport{
		DialTLSContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			raw, err := dial(ctx, "tcp4", net.JoinHostPort(ip, "443"))
			if err != nil {
				return nil, err
			}
			conn := tls.Client(raw, &tls.Config{
				InsecureSkipVerify: true, // verified below, for a name that was not sent
				VerifyConnection:   verifySite,
			})
			if err := conn.HandshakeContext(ctx); err != nil {
				raw.Close()
				return nil, err
			}
			return conn, nil
		},
		ResponseHeaderTimeout: 20 * time.Second,
	}
	defer t.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+listHost+listPath, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := (&http.Client{Transport: t}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	page, err := io.ReadAll(io.LimitReader(resp.Body, maxList))
	if err != nil {
		return nil, err
	}
	relays := parseList(string(page), time.Now())
	if len(relays) == 0 {
		return nil, errors.New("the page has no servers")
	}
	return relays, nil
}

func verifySite(cs tls.ConnectionState) error {
	chain := x509.NewCertPool()
	for _, c := range cs.PeerCertificates[1:] {
		chain.AddCert(c)
	}
	_, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{DNSName: listHost, Intermediates: chain})
	return err
}

var (
	rowPattern  = regexp.MustCompile(`(?s)<tr>(.*?)</tr>`)
	cellPattern = regexp.MustCompile(`(?s)<td[^>]*>(.*?)</td>`)
	tagPattern  = regexp.MustCompile(`<[^>]*>`)
	flagPattern = regexp.MustCompile(`flags/([A-Z]{2})\.png`)
	hostPattern = regexp.MustCompile(`([A-Za-z0-9-]+\.opengw\.net)(?::(\d+))?`)
	ipPattern   = regexp.MustCompile(`\d+\.\d+\.\d+\.\d+`)
	tcpPattern  = regexp.MustCompile(`TCP: *(\d+)`)
	udpPattern  = regexp.MustCompile(`UDP: *(\d+)`)
)

// parseList reads the table of relays. Its cells are the country, the address,
// sessions, speed, SSL-VPN, L2TP, OpenVPN, SSTP, the operator and a score.
func parseList(page string, now time.Time) []Relay {
	var out []Relay
	for _, row := range rowPattern.FindAllStringSubmatch(page, -1) {
		raw := cellPattern.FindAllStringSubmatch(row[1], -1)
		if len(raw) < 8 {
			continue
		}
		cell := make([]string, len(raw))
		for i, c := range raw {
			cell[i] = html.UnescapeString(tagPattern.ReplaceAllString(c[1], " "))
		}
		host := hostPattern.FindStringSubmatch(cell[1])
		ip, err := netip.ParseAddr(ipPattern.FindString(cell[1]))
		if host == nil || err != nil || ip.IsPrivate() || !ip.IsGlobalUnicast() {
			continue
		}
		r := Relay{
			Host:    strings.ToLower(host[1]),
			IP:      ip.String(),
			TCP:     port(tcpPattern, cell[4]),
			L2TP:    strings.Contains(cell[5], "L2TP"),
			OVPNTCP: port(tcpPattern, cell[6]),
			OVPNUDP: port(udpPattern, cell[6]),
			Seen:    now.Unix(),
		}
		if flag := flagPattern.FindStringSubmatch(raw[0][1]); flag != nil {
			r.Country = flag[1]
		}
		if sstp := hostPattern.FindStringSubmatch(cell[7]); sstp != nil {
			r.SSTP = 443
			if p, err := strconv.Atoi(sstp[2]); err == nil {
				r.SSTP = p
			}
		}
		if len(r.Endpoints()) > 0 {
			out = append(out, r)
		}
	}
	return out
}

func port(p *regexp.Regexp, s string) int {
	m := p.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	n, err := strconv.ParseUint(m[1], 10, 16)
	if err != nil {
		return 0
	}
	return int(n)
}
