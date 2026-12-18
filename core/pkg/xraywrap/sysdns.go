package xraywrap

import (
	"bufio"
	"bytes"
	"net"
	"strings"
)

// parseResolvConfServers returns the nameserver addresses in a resolv.conf,
// skipping loopback stubs (127.0.0.53, dnsmasq's 127.0.1.1) that would forward
// into the tunnel while it is up.
func parseResolvConfServers(data []byte) []string {
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 || fields[0] != "nameserver" {
			continue
		}
		host, _, _ := strings.Cut(fields[1], "%")
		ip := net.ParseIP(host)
		if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() {
			continue
		}
		out = append(out, ip.String())
	}
	return out
}
