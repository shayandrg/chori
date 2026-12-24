package server

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/choriconnect/chori-core/pkg/engine"
	"github.com/choriconnect/chori-core/pkg/xraywrap"
)

func TestCountriesEndpoint(t *testing.T) {
	eng := engine.New()
	defer eng.Close()
	sv, err := Start(eng, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer sv.Close()
	req, err := http.NewRequest(http.MethodPost, "http://"+sv.Addr+"/api/countries",
		strings.NewReader(`{"addresses":["193.0.6.139","192.168.1.1"]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+sv.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got countriesReply
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"193.0.6.139": "NL"}; !maps.Equal(got.Countries, want) || len(got.Cloudflare) != 0 {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestCountriesReply(t *testing.T) {
	got := newCountriesReply(map[string]xraywrap.Place{
		"104.16.6.70":   {Country: "AM", Cloudflare: true},
		"104.18.139.67": {Cloudflare: true},
		"193.0.6.139":   {Country: "NL"},
	})
	slices.Sort(got.Cloudflare)
	if want := map[string]string{"104.16.6.70": "AM", "193.0.6.139": "NL"}; !maps.Equal(got.Countries, want) {
		t.Errorf("countries: %v", got.Countries)
	}
	if want := []string{"104.16.6.70", "104.18.139.67"}; !slices.Equal(got.Cloudflare, want) {
		t.Errorf("Cloudflare: %v", got.Cloudflare)
	}
}
