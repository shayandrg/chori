package sysproxy

import (
	"net/url"
	"slices"
	"testing"
)

func TestParseServices(t *testing.T) {
	out := "An asterisk (*) denotes that a network service is disabled.\nWi-Fi\n*Thunderbolt Bridge\nUSB 10/100 LAN\n"
	if got := parseServices(out); !slices.Equal(got, []string{"Wi-Fi", "USB 10/100 LAN"}) {
		t.Errorf("read %q", got)
	}
}

func TestParseMacProxy(t *testing.T) {
	got := parseMacProxy("Enabled: Yes\nServer: 127.0.0.1\nPort: 2020\nAuthenticated Proxy Enabled: 0\n")
	if !got.isLocal(2020) || got.isLocal(2021) {
		t.Errorf("read %+v", got)
	}
	if got := parseMacProxy("URL: (null)\nEnabled: No\n"); got != (macProxy{}) {
		t.Errorf("read %+v", got)
	}
	if got := parseMacProxy("URL: http://proxy.example/a.pac\nEnabled: Yes\n"); got.Server != "http://proxy.example/a.pac" {
		t.Errorf("read %+v", got)
	}
}

func TestMacProxyForURL(t *testing.T) {
	const out = `<dictionary> {
  ExceptionsList : <array> {
    0 : *.local
    1 : 169.254/16
  }
  FTPPassive : 1
  HTTPEnable : 1
  HTTPPort : 8080
  HTTPProxy : proxy.example
  HTTPSEnable : 1
  HTTPSPort : 2020
  HTTPSProxy : 127.0.0.1
  SOCKSEnable : 1
  SOCKSPort : 1080
  SOCKSProxy : socks.example
}`
	for target, want := range map[string]string{
		"http://a.example/":  "http://proxy.example:8080",
		"https://a.example/": "socks5://socks.example:1080", // 2020 is chori's own
		"http://mac.local/":  "",
	} {
		u, _ := url.Parse(target)
		got := ""
		if p := macProxyForURL(out, u, 2020); p != nil {
			got = p.String()
		}
		if got != want {
			t.Errorf("%s uses %q, want %q", target, got, want)
		}
	}
}
