package torclient

import (
	"strings"
	"testing"
)

func TestCountryIn(t *testing.T) {
	const file = "# comment, with a comma\n16777216,16777471,AU\n16777472,16778239,CN\n16779264,16781311,??\n"
	for ip, want := range map[string]string{
		"1.0.0.0":        "AU",
		"1.0.1.0":        "CN",
		"::ffff:1.0.0.9": "AU",
		"1.0.5.0":        "", // between two ranges
		"1.0.8.1":        "",
		"9.9.9.9":        "",
		"2001:db8::1":    "",
		"bridge.test":    "",
	} {
		if got := countryIn(strings.NewReader(file), ip); got != want {
			t.Errorf("countryIn(%s) = %q, want %q", ip, got, want)
		}
	}
}
