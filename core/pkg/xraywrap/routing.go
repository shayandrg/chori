package xraywrap

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"unicode"

	"github.com/choriconnect/chori-core/pkg/model"
)

// GeoCodeChecker reports whether a geoip: or geosite: category exists in the active .dat files.
type GeoCodeChecker interface {
	HasGeoIPCode(code string) bool
	HasGeoSiteCode(code string) bool
}

// DefaultIranDirectRoutingConfig returns the default Iran Direct routing config:
// one unified "iran" rule (geosite:ir + geoip:ir -> direct), proxying everything else.
func DefaultIranDirectRoutingConfig() model.RoutingConfig {
	return model.RoutingConfig{
		PresetID:       "custom",
		DomainStrategy: "IPIfNonMatch",
		FinalAction:    model.RouteProxy,
		Rules: []model.RoutingRule{
			{
				ID:      "default-iran",
				Name:    "iran",
				Enabled: true,
				Action:  model.RouteDirect,
				Domains: []string{"geosite:ir"},
				IPs:     []string{"geoip:ir"},
			},
		},
	}
}

// NormalizeDomainPattern cleans user-friendly domain inputs (URLs, *.domain, bare hostnames)
// into valid Xray routing domain matcher syntax while preserving explicit prefixes.
func NormalizeDomainPattern(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "#") {
		return ""
	}
	lower := strings.ToLower(s)
	for _, prefix := range []string{
		"geosite:", "domain:", "full:", "keyword:", "regexp:", "dotless:", "ext:", "ext-domain:",
	} {
		if strings.HasPrefix(lower, prefix) {
			rest := strings.TrimSpace(s[len(prefix):])
			if rest == "" {
				return ""
			}
			if prefix == "regexp:" {
				return "regexp:" + rest
			}
			return prefix + strings.ToLower(rest)
		}
	}

	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Hostname() != "" {
			s = u.Hostname()
		}
	} else if idx := strings.IndexAny(s, "/?#"); idx >= 0 {
		s = s[:idx]
	}

	s = strings.TrimSpace(strings.TrimPrefix(s, "*."))
	s = strings.TrimPrefix(s, ".")
	if s == "" {
		return ""
	}
	return "domain:" + strings.ToLower(s)
}

// NormalizeProcessPatterns cleans user process names / paths for Xray's ProcessNameMatcher.
// On Windows, bare executable names also emit TitleCase/lowercase variants so disk casing
// differences (e.g. Discord.exe vs discord.exe) still match Xray's case-sensitive matcher.
func NormalizeProcessPatterns(raw []string) []string {
	seen := make(map[string]struct{}, len(raw)*2)
	out := make([]string, 0, len(raw)*2)
	add := func(v string) {
		if v == "" {
			return
		}
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}

	for _, item := range raw {
		p := strings.TrimSpace(item)
		p = strings.Trim(p, `"'`)
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		p = filepath.ToSlash(p)
		if p == "self/" || p == "xray/" || strings.HasSuffix(p, "/") || strings.Contains(p, "/") {
			add(p)
			continue
		}
		add(p)
		// Emit lowercase and Capitalized variants for bare executable names (e.g. telegram.exe / Telegram.exe).
		base := strings.TrimSuffix(p, ".exe")
		base = strings.TrimSuffix(base, ".EXE")
		if base != "" {
			lower := strings.ToLower(base)
			add(lower + ".exe")
			add(capitalizeFirst(lower) + ".exe")
		}
	}
	return out
}

// startersAttr has the program and those that started it, one on each line. A
// command in the terminal of a selected app uses the VPN like the app.
const startersAttr = "program-starters"

// linuxProgramPattern matches the paths that Xray's own process rule would.
func linuxProgramPattern(processes []string) string {
	var parts []string
	for _, p := range processes {
		quoted := regexp.QuoteMeta(strings.TrimSuffix(p, ".exe"))
		switch {
		case strings.HasSuffix(p, "/"):
			parts = append(parts, "^"+quoted)
		case strings.Contains(p, "/"):
			parts = append(parts, "^"+quoted+"$")
		default:
			parts = append(parts, "(^|/)"+quoted+"$")
		}
	}
	return "(?m)" + strings.Join(parts, "|")
}

func capitalizeFirst(s string) string {
	if s == "" {
		return ""
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

const directDNSTag = "dns-direct"

// directDNSSystem marks "use the operating system's resolver" for direct-rule domains.
const directDNSSystem = "system"

// directSystemDNS picks the DNS servers that stand for "the system's resolver"
// in a given mode; see systemDirectDNS in the per-platform files.
var directSystemDNS = systemDirectDNS

// ResolveDirectDNS returns the resolver for direct-rule domains: directDNSSystem
// (the default), an IP address the user chose, or "" when turned off or invalid.
func ResolveDirectDNS(cfg *model.RoutingConfig) string {
	if cfg == nil {
		return ""
	}
	s := strings.TrimSpace(cfg.DirectDNS)
	if s == "" || strings.EqualFold(s, directDNSSystem) {
		return directDNSSystem
	}
	ip := net.ParseIP(s)
	if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		return ""
	}
	return ip.String()
}

type dnsGroup struct {
	direct  bool
	domains []string
}

// directDNSGroups lists the domains of enabled rules in rule order, up to the
// last direct rule. Process-scoped rules are left out: their domains are only
// direct for those processes.
func directDNSGroups(cfg *model.RoutingConfig, checker GeoCodeChecker) []dnsGroup {
	if cfg == nil {
		return nil
	}
	seen := map[string]struct{}{}
	var groups []dnsGroup
	end := 0
	for _, r := range cfg.Rules {
		if !r.Enabled || len(r.Processes) > 0 {
			continue
		}
		direct := sanitizeAction(r.Action) == "direct"
		for _, d := range filterDomainsForGeo(r.Domains, checker) {
			if _, ok := seen[d]; ok {
				continue
			}
			seen[d] = struct{}{}
			if n := len(groups); n == 0 || groups[n-1].direct != direct {
				groups = append(groups, dnsGroup{direct: direct})
			}
			last := &groups[len(groups)-1]
			last.domains = append(last.domains, d)
			if direct {
				end = len(groups)
			}
		}
	}
	return groups[:end]
}

// SelectedAppsRule is the ID of the rule that the app adds in "Selected apps"
// mode.
const SelectedAppsRule = "selected-apps"

// tunSelectedTag marks connections of selected apps on Windows. Looking the
// program up again here could fail and send the connection direct.
const tunSelectedTag = "tun-selected"

func sanitizeAction(a model.RoutingAction) string {
	switch strings.ToLower(strings.TrimSpace(string(a))) {
	case "direct":
		return "direct"
	case "block":
		return "block"
	default:
		return "proxy"
	}
}

func sanitizeDomainStrategy(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "ipondemand":
		return "IPOnDemand"
	case "asis":
		return "AsIs"
	default:
		return "IPIfNonMatch"
	}
}

// RoutingConfigHash computes a deterministic digest of routing configuration + mode-dependent
// rule state so Engine.Connect knows when to rebuild Xray's router instead of outbound-only hot-swap.
func RoutingConfigHash(cfg *model.RoutingConfig) string {
	if cfg == nil {
		return "default-legacy"
	}
	b, _ := json.Marshal(cfg)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

func filterDomainsForGeo(rawDomains []string, checker GeoCodeChecker) []string {
	seen := make(map[string]struct{}, len(rawDomains))
	out := make([]string, 0, len(rawDomains))
	add := func(v string) {
		if v == "" {
			return
		}
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}

	for _, raw := range rawDomains {
		norm := NormalizeDomainPattern(raw)
		if norm == "" {
			continue
		}
		if strings.HasPrefix(norm, "geosite:") {
			code := strings.TrimPrefix(norm, "geosite:")
			if checker == nil {
				// Without a geodata checker, avoid referencing geosite.dat if it might not exist
				if strings.EqualFold(code, "ir") {
					add("domain:ir")
				}
				continue
			}
			if checker.HasGeoSiteCode(code) {
				add(norm)
				continue
			}
			// Graceful fallback for Chocolate4U Lite (which ships ADS and IR instead of CATEGORY-ADS-ALL / PRIVATE)
			baseCode := code
			if idx := strings.IndexByte(baseCode, '@'); idx >= 0 {
				baseCode = baseCode[:idx]
			}
			switch strings.ToLower(baseCode) {
			case "category-ads-all":
				if checker.HasGeoSiteCode("ads") {
					add("geosite:ads")
				}
			case "ir":
				add("domain:ir")
			case "private":
				// System rules already bypass localhost and *.local
			}
			continue
		}
		add(norm)
	}
	return out
}

func filterIPsForGeo(rawIPs []string, checker GeoCodeChecker) []string {
	seen := make(map[string]struct{}, len(rawIPs))
	out := make([]string, 0, len(rawIPs))
	add := func(v string) {
		if v == "" {
			return
		}
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}

	for _, raw := range rawIPs {
		s := strings.TrimSpace(raw)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		if strings.HasPrefix(strings.ToLower(s), "geoip:") {
			code := strings.TrimPrefix(s[6:], "!")
			if checker == nil || !checker.HasGeoIPCode(code) {
				continue
			}
			add("geoip:" + strings.ToLower(s[6:]))
			continue
		}
		add(s)
	}
	return out
}

// BuildXrayRouting compiles system safeguards + user/preset routing rules into Xray's routing JSON block.
func BuildXrayRouting(cfg *model.RoutingConfig, mode model.TunnelMode, checker GeoCodeChecker) map[string]interface{} {
	privateRanges := []string{
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"127.0.0.0/8",
		"169.254.0.0/16",
		"fc00::/7",
		"fe80::/10",
		"::1/128",
	}
	// Names that match no domain rule are resolved for the IP rules. With a direct
	// final action they are not: a failed lookup would send them to "proxy".
	resolveNames := cfg != nil && sanitizeAction(cfg.FinalAction) != "direct" &&
		sanitizeDomainStrategy(cfg.DomainStrategy) == "IPIfNonMatch"

	rules := []interface{}{
		// Hijack DNS queries entering TUN/local inbound into Xray DNS module
		map[string]interface{}{
			"type":        "field",
			"inboundTag":  []string{"tun-in", tunSelectedTag, "mixed-in"},
			"port":        "53",
			"outboundTag": "dns-out",
		},
		// Lookups for direct-rule domains leave without the tunnel, so a stalled
		// tunnel cannot slow down sites that are routed direct.
		map[string]interface{}{
			"type":        "field",
			"inboundTag":  []string{directDNSTag},
			"outboundTag": "direct",
		},
		// Route all Xray DNS module queries strictly through the proxy chain tunnel
		map[string]interface{}{
			"type":        "field",
			"inboundTag":  []string{"dns-module"},
			"outboundTag": "proxy",
		},
		// Keep localhost and mDNS .local hostnames direct
		map[string]interface{}{
			"type": "field",
			"domain": []string{
				"full:localhost",
				"regexp:.*\\.local$",
			},
			"outboundTag": "direct",
		},
	}
	if resolveNames {
		// A site could answer with a private IP here and a public one for the direct dial.
		rules = append(rules, map[string]interface{}{
			"type":        "field",
			"domain":      []string{"regexp:."},
			"ip":          privateRanges,
			"outboundTag": "proxy",
		})
	}
	rules = append(rules,
		// Keep private/LAN/loopback traffic direct
		map[string]interface{}{
			"type":        "field",
			"ip":          privateRanges,
			"outboundTag": "direct",
		},
		// Drop multicast and broadcast traffic so it never leaks out of the tunnel
		map[string]interface{}{
			"type": "field",
			"ip": []string{
				"224.0.0.0/4",
				"255.255.255.255/32",
				"ff00::/8",
			},
			"outboundTag": "block",
		},
	)

	if mode == model.ModeTun && runtime.GOOS == "darwin" {
		// chori's own lookups would come back forever through the DNS rule. Clients
		// of the local proxy can set attributes, so only the card's count.
		rules = append([]interface{}{map[string]interface{}{
			"type":        "field",
			"inboundTag":  []string{"tun-in"},
			"attrs":       map[string]string{ownAttribute: "1"},
			"outboundTag": "direct",
		}}, rules...)
	} else if mode == model.ModeTun && runtime.GOOS != "windows" {
		rules = append(rules, map[string]interface{}{
			"type":        "field",
			"process":     []string{"self/"},
			"outboundTag": "direct",
		})
	}

	if cfg == nil {
		rules = append(rules, map[string]interface{}{
			"type":        "field",
			"port":        "0-65535",
			"outboundTag": "proxy",
		})
		return map[string]interface{}{
			// Use AsIs so legacy proxy-only configs route straight through "proxy".
			"domainStrategy": "AsIs",
			"rules":          rules,
		}
	}

	for _, r := range cfg.Rules {
		if !r.Enabled {
			continue
		}
		outboundTag := sanitizeAction(r.Action)
		ports := strings.TrimSpace(r.Ports)
		network := strings.ToLower(strings.TrimSpace(r.Network))
		var protocols []string
		for _, p := range r.Protocols {
			if pt := strings.ToLower(strings.TrimSpace(p)); pt != "" {
				protocols = append(protocols, pt)
			}
		}

		// Process-based routing (Proxifier style) requires System VPN mode.
		// Skip process rules in Local Proxy / System Proxy modes so non-proxy apps aren't inconsistently handled.
		var processes []string
		if len(r.Processes) > 0 {
			if mode != model.ModeTun {
				continue
			}
			if runtime.GOOS == "windows" && r.ID == SelectedAppsRule {
				rules = append(rules, map[string]interface{}{
					"type":        "field",
					"inboundTag":  []string{tunSelectedTag},
					"outboundTag": outboundTag,
				})
				continue
			}
			if runtime.GOOS == "darwin" && r.ID == SelectedAppsRule {
				// Without its name, a selected app would go direct.
				rules = append(rules, map[string]interface{}{
					"type":        "field",
					"attrs":       map[string]string{programAttribute: "^$"},
					"outboundTag": "block",
				})
			}
			processes = NormalizeProcessPatterns(r.Processes)
			if len(processes) == 0 {
				continue
			}
		}

		domains := filterDomainsForGeo(r.Domains, checker)
		ips := filterIPsForGeo(r.IPs, checker)

		// Without its domains and IPs the rule would match every site.
		hadDomainOrIPInput := len(r.Domains) > 0 || len(r.IPs) > 0
		if hadDomainOrIPInput && len(domains) == 0 && len(ips) == 0 {
			continue
		}

		buildFieldRule := func(doms, cidrs []string) map[string]interface{} {
			m := map[string]interface{}{
				"type":        "field",
				"outboundTag": outboundTag,
			}
			if len(doms) > 0 {
				m["domain"] = doms
			}
			if len(cidrs) > 0 {
				m["ip"] = cidrs
			}
			if len(processes) > 0 {
				switch runtime.GOOS {
				case "darwin":
					m["attrs"] = map[string]string{programAttribute: programPattern(processes)}
				case "linux":
					attr := programAttribute
					if r.ID == SelectedAppsRule {
						attr = startersAttr
					}
					m["attrs"] = map[string]string{attr: linuxProgramPattern(processes)}
				default:
					m["process"] = processes
				}
			}
			if ports != "" {
				m["port"] = ports
			}
			if network != "" {
				m["network"] = network
			}
			if len(protocols) > 0 {
				m["protocol"] = protocols
			}
			return m
		}

		// If a single friendly rule contains both Domains and IPs, emit separate Xray rules
		// so matching EITHER domain OR IP triggers the rule (instead of Xray ANDing both).
		if len(domains) > 0 && len(ips) > 0 {
			rules = append(rules, buildFieldRule(domains, nil), buildFieldRule(nil, ips))
		} else if len(domains) > 0 || len(ips) > 0 || len(processes) > 0 || ports != "" || network != "" || len(protocols) > 0 {
			rules = append(rules, buildFieldRule(domains, ips))
		}
	}

	finalTag := sanitizeAction(cfg.FinalAction)
	if finalTag == "block" {
		finalTag = "proxy"
	}
	catchAll := map[string]interface{}{
		"type":        "field",
		"outboundTag": finalTag,
	}
	if resolveNames {
		// A port condition matches before names are resolved, so no IP rule would see them.
		catchAll["ip"] = []string{"0.0.0.0/0", "::/0"}
	} else {
		catchAll["port"] = "0-65535"
	}
	rules = append(rules, catchAll)

	return map[string]interface{}{
		"domainStrategy": sanitizeDomainStrategy(cfg.DomainStrategy),
		"rules":          rules,
	}
}
