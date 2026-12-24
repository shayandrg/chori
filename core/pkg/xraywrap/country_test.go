package xraywrap

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
)

// answerFrom has Cloudflare answer from these countries, by address, and
// returns the addresses that were asked.
func answerFrom(t *testing.T, countries map[string]string) *[]string {
	var (
		mu    sync.Mutex
		asked []string
	)
	old := askDatacenter
	t.Cleanup(func() { askDatacenter, datacenters = old, map[netip.Prefix]datacenter{} })
	datacenters = map[netip.Prefix]datacenter{}
	askDatacenter = func(_ context.Context, ip string, _ uint32, _ int32) string {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, ip)
		return countries[ip]
	}
	return &asked
}

func TestPlaces(t *testing.T) {
	answerFrom(t, map[string]string{"104.16.6.70": "AM"})
	got := Places(context.Background(), []string{
		"104.16.6.70", "104.18.139.67", "193.0.6.139", "192.168.1.1", "localhost", "",
	}, 0, 0)
	want := map[string]Place{
		"104.16.6.70":   {Country: "AM", Cloudflare: true},
		"104.18.139.67": {Cloudflare: true}, // never the US of the table
		"193.0.6.139":   {Country: "NL"},
	}
	if !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestPlaceOfAsksOncePerBlock(t *testing.T) {
	ctx := context.Background()
	countries := map[string]string{"162.159.198.218": "DE"}
	asked := answerFrom(t, countries)
	if place, known := KnownPlace("162.159.198.7"); known || place != (Place{Cloudflare: true}) {
		t.Fatalf("before asking: %v, %v", place, known)
	}
	for _, ip := range []string{"162.159.198.218", "162.159.198.7"} {
		if got := PlaceOf(ctx, ip, 0, 0); got.Country != "DE" {
			t.Errorf("%s: got %v", ip, got)
		}
	}
	if place, known := KnownPlace("162.159.198.7"); !known || place.Country != "DE" {
		t.Errorf("after asking: %v, %v", place, known)
	}
	if len(*asked) != 1 {
		t.Errorf("asked %v", *asked)
	}

	// An old answer stays when the next question fails.
	block := blockOf("162.159.198.218")
	datacenters[block] = datacenter{country: "DE"}
	delete(countries, "162.159.198.218")
	if got := PlaceOf(ctx, "162.159.198.218", 0, 0); got.Country != "DE" || len(*asked) != 2 {
		t.Errorf("after a failure: %v, asked %v", got, *asked)
	}
	if left := time.Until(datacenters[block].until); left <= 0 || left > noDatacenterFor {
		t.Errorf("asks again in %v", left)
	}
}

func TestPlaceOfForgetsACancelledQuestion(t *testing.T) {
	answerFrom(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	PlaceOf(ctx, "104.16.6.70", 0, 0)
	if _, known := KnownPlace("104.16.6.70"); known {
		t.Fatal("a cancelled question counts as an answer")
	}
}

// A host name is where it resolves to, whatever its publisher calls it.
func TestEntryPlace(t *testing.T) {
	ctx := context.Background()
	node := model.ConfigNode{Remark: "🇫🇷 x", Address: "localhost"}
	if got := entryPlace(ctx, node, "185.220.101.39"); got != (Place{Country: "DE"}) {
		t.Errorf("resolved: got %v", got)
	}
	if got := entryPlace(ctx, node, ""); got != (Place{}) {
		t.Errorf("in no country: got %v", got)
	}
	node.Address = "193.0.6.139"
	if got := entryPlace(ctx, node, ""); got != (Place{Country: "NL"}) {
		t.Errorf("literal: got %v", got)
	}
}

func TestTraceCountry(t *testing.T) {
	for trace, want := range map[string]string{
		"fl=1\nip=192.0.2.1\ncolo=FRA\nloc=IR\nwarp=off\n": "IR",
		"loc=IR\r\n":          "IR",
		"loc=XX\n":            "",
		"loc=T1\n":            "",
		"<html>403</html>":    "",
		"colo=FRA\nxloc=DE\n": "",
	} {
		if got := traceCountry(trace); got != want {
			t.Errorf("%q: got %q, want %q", trace, got, want)
		}
	}
}

// The first server is blocked in the way a filter does it, with a page.
func TestHomeCountryTriesTheNextServer(t *testing.T) {
	page := func(body string) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
		t.Cleanup(s.Close)
		return s.URL
	}
	old := traceURLs
	defer func() { traceURLs = old }()
	traceURLs = []string{page("<html>blocked</html>"), page("colo=FRA\nloc=IR\n")}
	if got := HomeCountry(context.Background(), 0, 0); got != "IR" {
		t.Fatalf("got %q", got)
	}
	traceURLs = traceURLs[:1]
	if got := HomeCountry(context.Background(), 0, 0); got != "" {
		t.Fatalf("got %q from a blocked page", got)
	}
}
