package xraywrap

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/choriconnect/chori-core/pkg/model"
)

func TestCountries(t *testing.T) {
	got := Countries(context.Background(), []string{"104.18.139.67", "193.0.6.139", "192.168.1.1", "localhost", ""}, 0, 0)
	if want := map[string]string{"104.18.139.67": "US", "193.0.6.139": "NL"}; !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// A host name is where it resolves to, whatever its publisher calls it.
func TestEntryCountry(t *testing.T) {
	ctx := context.Background()
	node := model.ConfigNode{Remark: "🇫🇷 x", Address: "localhost"}
	if got := entryCountry(ctx, node, "185.220.101.39"); got != "DE" {
		t.Errorf("resolved: got %q", got)
	}
	if got := entryCountry(ctx, node, ""); got != "" {
		t.Errorf("in no country: got %q", got)
	}
	node.Address = "193.0.6.139"
	if got := entryCountry(ctx, node, ""); got != "NL" {
		t.Errorf("literal: got %q", got)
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
