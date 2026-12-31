package xraywrap

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestOpenSiteNeedsTheRealSite(t *testing.T) {
	// A page with a wrong certificate, as a top-up page would be.
	port, _, _, _ := startTestTLSProxy(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := openSite(ctx, "time.ir", strconv.Itoa(port), func(context.Context) []string { return []string{"127.0.0.1"} }, FetchHints{})
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("got %v, want a certificate error", err)
	}
}

// Needs the internet, so it only runs when asked for.
func TestOpenSiteLive(t *testing.T) {
	if os.Getenv("CHORI_LIVE") == "" {
		t.Skip("set CHORI_LIVE=1 to run")
	}
	for _, tc := range [][]string{
		{"time.ir"}, {"digikala.com"},
		{"time.ir", "185.192.112.122"}, {"time.ir", "185.192.114.192"},
		{"digikala.com", "185.188.104.12"}, {"digikala.com", "185.188.106.12"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		start := time.Now()
		var err error
		if len(tc) == 1 {
			err = OpenSite(ctx, tc[0], nil, FetchHints{})
		} else {
			err = openSite(ctx, tc[0], "443", func(context.Context) []string { return tc[1:] }, FetchHints{})
		}
		cancel()
		if err != nil {
			t.Errorf("%v: %v", tc, err)
		}
		t.Logf("%v took %v", tc, time.Since(start).Round(time.Millisecond))
	}
}
