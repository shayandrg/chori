package machelper

import (
	"net/netip"
	"testing"

	"github.com/choriconnect/chori-core/pkg/realcard"
)

func TestWantedScope(t *testing.T) {
	router, other := netip.MustParseAddr("192.168.1.1"), netip.MustParseAddr("10.0.0.1")
	wifi := realcard.Default{Card: "en0", Gateway: router}
	wanted := scopedRoute{"en0", router}
	for name, c := range map[string]struct {
		defaults   []realcard.Default
		want, have scopedRoute
	}{
		"offline":       {},
		"missing":       {[]realcard.Default{wifi}, wanted, scopedRoute{}},
		"there already": {[]realcard.Default{wifi, {Card: "en0", Gateway: router, Scoped: true}}, wanted, wanted},
		"old router":    {[]realcard.Default{wifi, {Card: "en0", Gateway: other, Scoped: true}}, wanted, scopedRoute{"en0", other}},
		"second card":   {[]realcard.Default{{Card: "en5", Gateway: other, Scoped: true}, wifi}, wanted, scopedRoute{}},
		"no router":     {[]realcard.Default{{Card: "ppp0"}}, scopedRoute{card: "ppp0"}, scopedRoute{}},
		"our tunnel":    {[]realcard.Default{{Card: "utun9"}}, scopedRoute{}, scopedRoute{}},
	} {
		if want, have := wantedScope(c.defaults, "utun9"); want != c.want || have != c.have {
			t.Errorf("%s: want %+v, have %+v", name, want, have)
		}
	}
}
