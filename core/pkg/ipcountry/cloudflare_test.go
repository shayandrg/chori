package ipcountry

import (
	"strings"
	"testing"
)

func TestOfColo(t *testing.T) {
	for code, want := range map[string]string{
		"EVN": "AM", "FRA": "DE", "WAW": "PL", "EWR": "US", "ZZZ": "", "": "", "DE": "",
	} {
		if got := OfColo(code); got != want {
			t.Errorf("%q: got %q, want %q", code, got, want)
		}
	}
	countries := 0
	for line := range strings.Lines(colos) {
		countries++
		codes := strings.Fields(line)
		if len(codes) < 2 || len(codes[0]) != 2 {
			t.Fatalf("bad line %q", line)
		}
		for _, code := range codes[1:] {
			if len(code) != 3 || OfColo(code) != codes[0] {
				t.Errorf("%q is no code, or in two countries: %q", code, line)
			}
		}
	}
	if countries < 100 {
		t.Fatalf("only %d countries", countries)
	}
}

func TestIsCloudflare(t *testing.T) {
	for ip, want := range map[string]bool{
		"104.16.6.70": true, "104.18.139.67": true, "188.114.96.52": true, "162.159.198.218": true,
		"::ffff:104.16.6.70": true, "104.28.0.1": false, "151.101.1.1": false, "192.0.2.77": false,
		"2606:4700:103::1": true, "2a00:1450::1": false, "example.com": false, "": false,
	} {
		if got := IsCloudflare(ip); got != want {
			t.Errorf("%q: got %v", ip, got)
		}
	}
}
