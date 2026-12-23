package xraywrap

import (
	"testing"

	"github.com/choriconnect/chori-core/pkg/model"
)

func TestParseCountry(t *testing.T) {
	for body, want := range map[string]string{
		"fl=1\nip=192.0.2.1\nloc=KZ\nwarp=off\n": "KZ",
		"FR\n":                                   "FR",
		"loc=XX\n":                               "",
		"loc=T1\n":                               "",
		"<html>403</html>":                       "",
		"":                                       "",
	} {
		if got := parseCountry(body); got != want {
			t.Errorf("parseCountry(%q) = %q, want %q", body, got, want)
		}
	}
}

func TestFlagCountry(t *testing.T) {
	for text, want := range map[string]string{
		"🔥 Join 🇺🇦 now 🇫🇷": "UA",
		"🇳🇱@name":          "NL",
		"🔥 no flag 🟣":      "",
	} {
		if got := flagCountry(text); got != want {
			t.Errorf("flagCountry(%q) = %q, want %q", text, got, want)
		}
	}
}

func bridge(name, address string) model.ProxyChainItem {
	return model.ProxyChainItem{Hop: model.ConfigNode{Remark: name, Address: address, Port: 443}}
}

func TestSetCountryKeepsWhatWasMeasured(t *testing.T) {
	item := bridge("🇬🇧 x", "bridge.test")
	setCountry(&item, "", "")
	if item.Country != "GB" || item.CountryMeasured {
		t.Fatalf("guess: %+v", item)
	}
	setCountry(&item, "NL", "")
	setCountry(&item, "", "")
	if item.Country != "NL" || !item.CountryMeasured {
		t.Fatalf("measured: %+v", item)
	}
}

// Its address is Cloudflare's, so only the name says anything.
func TestGuessCountryIgnoresCDNAddress(t *testing.T) {
	if got := guessCountry(bridge("🇫🇷 x", "bridge.test").Hop, "104.21.15.251"); got != "FR" {
		t.Fatalf("got %q", got)
	}
}

func TestShareCountries(t *testing.T) {
	measured := bridge("", "One.test")
	measured.Country, measured.CountryMeasured = "FR", true
	guessed := bridge("", "one.test")
	guessed.Country = "US"
	items := []model.ProxyChainItem{guessed, measured, bridge("", "one.test"), bridge("", "two.test")}
	shareCountries(items)
	for i, want := range []string{"FR", "FR", "FR", ""} {
		if items[i].Country != want {
			t.Errorf("item %d: %q, want %q", i, items[i].Country, want)
		}
	}
}
