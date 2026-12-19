package engine

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestVPNStartupFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ok" {
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	if checkVPNResponses(srv.Client(), srv.URL) == nil {
		t.Fatal("accepted captive portal")
	}
	if err := checkVPNResponses(srv.Client(), srv.URL, srv.URL+"/ok"); err != nil {
		t.Fatal(err)
	}
}
