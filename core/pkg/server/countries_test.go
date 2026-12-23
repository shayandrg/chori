package server

import (
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/choriconnect/chori-core/pkg/engine"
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
		strings.NewReader(`{"addresses":["104.18.139.67","193.0.6.139","192.168.1.1"]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+sv.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got struct{ Countries map[string]string }
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"104.18.139.67": "US", "193.0.6.139": "NL"}; !maps.Equal(got.Countries, want) {
		t.Fatalf("got %v, want %v", got.Countries, want)
	}
}
