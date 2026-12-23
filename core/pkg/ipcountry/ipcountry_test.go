package ipcountry

import (
	"net/netip"
	"strings"
	"testing"
)

func TestEncodeAndFind(t *testing.T) {
	const file = "# comment, with a comma\n16777216,16777471,AU\n16777472,16778239,CN\n16778240,16778300,CN\n16779264,16781311,??\n"
	packed, err := Encode(strings.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	table, err := decode(packed)
	if err != nil {
		t.Fatal(err)
	}
	for ip, want := range map[string]string{
		"0.0.0.0":   "",
		"1.0.0.0":   "AU",
		"1.0.0.255": "AU",
		"1.0.1.0":   "CN",
		"1.0.4.9":   "CN",
		"1.0.5.0":   "", // between two ranges
		"1.0.8.1":   "",
		"9.9.9.9":   "",
	} {
		if got := table.find(netip.MustParseAddr(ip)); got != want {
			t.Errorf("%s: got %q, want %q", ip, got, want)
		}
	}
	for _, bad := range []string{"1,2", "x,2,DE", "5,4,DE", "1,5,DE\n3,9,FR"} {
		if _, err := Encode(strings.NewReader(bad)); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// Addresses that routes use, checked against the source database.
func TestOf(t *testing.T) {
	for ip, want := range map[string]string{
		"104.18.139.67":        "US",
		"162.159.198.218":      "US",
		"::ffff:104.18.139.67": "US",
		"193.0.6.139":          "NL",
		"185.220.101.39":       "DE",
		"192.168.1.1":          "",
		"2606:4700::1":         "",
		"bridge.test":          "",
		"":                     "",
	} {
		if got := Of(ip); got != want {
			t.Errorf("Of(%q) = %q, want %q", ip, got, want)
		}
	}
}
