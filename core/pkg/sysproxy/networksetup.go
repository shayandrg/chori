package sysproxy

import (
	"net/url"
	"strconv"
	"strings"
)

// macProxy is one proxy setting of a network service on macOS.
type macProxy struct {
	On     bool   `json:"on"`
	Server string `json:"server"` // a host, or the URL of a proxy script
	Port   int    `json:"port,omitempty"`
}

func (p macProxy) isLocal(port int) bool {
	return p.On && p.Port == port && (p.Server == "127.0.0.1" || p.Server == "localhost")
}

// parseServices reads `networksetup -listallnetworkservices`, without the
// services that are turned off. The first line explains the asterisk.
func parseServices(out string) []string {
	var services []string
	for i, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if i > 0 && line != "" && !strings.HasPrefix(line, "*") {
			services = append(services, line)
		}
	}
	return services
}

// parseMacProxy reads `networksetup -getwebproxy` and its relatives.
func parseMacProxy(out string) macProxy {
	var p macProxy
	for _, line := range strings.Split(out, "\n") {
		key, value, _ := strings.Cut(line, ":")
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(key) {
		case "Enabled":
			p.On = value == "Yes"
		case "Server", "URL":
			if value != "(null)" {
				p.Server = value
			}
		case "Port":
			p.Port, _ = strconv.Atoi(value)
		}
	}
	return p
}

// macProxyForURL picks the proxy that `scutil --proxy` shows for a URL, except
// chori's own at ownPort.
func macProxyForURL(out string, target *url.URL, ownPort int) *url.URL {
	if target == nil {
		return nil
	}
	values := map[string]string{}
	var exceptions []string
	inList := false
	for _, line := range strings.Split(out, "\n") {
		key, value, ok := strings.Cut(line, " : ")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch {
		case strings.HasPrefix(value, "<array>"):
			inList = key == "ExceptionsList"
		case key == "}":
			inList = false
		case ok && inList:
			exceptions = append(exceptions, value)
		case ok:
			values[key] = value
		}
	}
	if shouldBypassProxy(target.Hostname(), strings.Join(exceptions, ";")) {
		return nil
	}
	kinds := []string{"HTTP", "SOCKS"}
	if target.Scheme == "https" {
		kinds = []string{"HTTPS", "SOCKS"}
	}
	for _, kind := range kinds {
		port, _ := strconv.Atoi(values[kind+"Port"])
		p := macProxy{On: values[kind+"Enable"] == "1", Server: values[kind+"Proxy"], Port: port}
		if !p.On || p.Server == "" || p.isLocal(ownPort) {
			continue
		}
		scheme := "http"
		if kind == "SOCKS" {
			scheme = "socks5"
		}
		return parseProxyEndpoint(p.Server+":"+strconv.Itoa(p.Port), scheme)
	}
	return nil
}
