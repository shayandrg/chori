package machelper

import (
	"slices"
	"strings"
	"testing"
)

func TestGuardRulesOrder(t *testing.T) {
	at := func(rules, part string) int {
		t.Helper()
		i := strings.Index(rules, part)
		if i < 0 {
			t.Fatalf("no rule with %q in\n%s", part, rules)
		}
		return i
	}
	on := guardRules(333, "utun7")
	if at(on, "port { 53 853 }") > at(on, "192.168.0.0/16") {
		t.Error("DNS could reach the router")
	}
	if at(on, "group 333") > at(on, "port { 53 853 }") {
		t.Error("chori could not ask a DNS server itself")
	}
	if !strings.HasSuffix(on, "block return out quick all\n") {
		t.Error("the last rule does not reject the rest")
	}
	if off := guardRules(333, ""); strings.Contains(off, "utun") {
		t.Errorf("a block without a tunnel lets a tunnel through:\n%s", off)
	}
}

func TestDNSServersRejectsCommands(t *testing.T) {
	for _, bad := range []string{"1.1.1.1\nremove State:/Network/Global/DNS", "dns.example", "fe80::1%en0"} {
		if servers, err := dnsServers(bad); err == nil {
			t.Errorf("%q gave %v", bad, servers)
		}
	}
	if servers, _ := dnsServers(""); !slices.Equal(servers, []string{"1.1.1.1", "8.8.8.8"}) {
		t.Errorf("default servers are %v", servers)
	}
}

func TestDefaultNameserver(t *testing.T) {
	dump := `DNS configuration

resolver #1
  nameserver[0] : 192.168.1.1
  if_index : 11 (en0)
  flags    : Request A records
  order    : 200000

resolver #2
  domain   : local
  options  : mdns
  order    : 300000

resolver #3
  nameserver[0] : 1.1.1.1
  nameserver[1] : 8.8.8.8
  flags    : Supplemental, Request A records
  order    : 100000

DNS configuration (for scoped queries)

resolver #1
  nameserver[0] : 9.9.9.9
  order    : 1
`
	if got := defaultNameserver(dump); got != "1.1.1.1" {
		t.Errorf("default nameserver is %q", got)
	}
	if got := defaultNameserver("No DNS configuration available"); got != "" {
		t.Errorf("found %q without a configuration", got)
	}
}

func TestInstalledFor(t *testing.T) {
	version, users := installedFor([]byte(service([]string{"501", "502"})))
	if version != Version || !slices.Equal(users, []string{"501", "502"}) {
		t.Errorf("read version %d and users %v", version, users)
	}
	if version, users := installedFor([]byte("damaged <")); version != 0 || users != nil {
		t.Errorf("read version %d and users %v from a damaged file", version, users)
	}
}
