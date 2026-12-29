package winvpn

import (
	"net"
	"strings"
	"testing"
	"time"
)

func TestReasonHidesTheAddress(t *testing.T) {
	_, err := net.DialTimeout("tcp4", "127.0.0.1:1", 5*time.Second)
	if err == nil {
		t.Skip("something listens on port 1")
	}
	if text := reason(err).Error(); text == "" || strings.Contains(text, "127.0.0.1") {
		t.Errorf("%q", text)
	}
}
