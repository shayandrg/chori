package torclient

import (
	"bufio"
	"encoding/binary"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Country looks ip up in the GeoIP file that ships with Tor, without asking
// anyone. It is empty for IPv6, an unknown address or a build without Tor.
func Country(ip string) string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	f, err := os.Open(filepath.Join(filepath.Dir(exe), "tor", "geoip"))
	if err != nil {
		return ""
	}
	defer f.Close()
	return countryIn(f, ip)
}

// countryIn reads lines of "first,last,CC", where the addresses are numbers.
func countryIn(r io.Reader, ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Unmap().Is4() {
		return ""
	}
	b := addr.Unmap().As4()
	want := uint64(binary.BigEndian.Uint32(b[:]))
	lines := bufio.NewScanner(r)
	for lines.Scan() {
		first, rest, ok := strings.Cut(lines.Text(), ",")
		if !ok || strings.HasPrefix(first, "#") {
			continue
		}
		last, country, _ := strings.Cut(rest, ",")
		from, err1 := strconv.ParseUint(first, 10, 32)
		to, err2 := strconv.ParseUint(last, 10, 32)
		if err1 != nil || err2 != nil || want > to {
			continue
		}
		if want < from || len(country) != 2 || country == "??" {
			return ""
		}
		return country
	}
	return ""
}
