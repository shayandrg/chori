package tun

import (
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/applog"
	"github.com/tailscale/wf"
)

func TestNetworkIsLogged(t *testing.T) {
	logSystem()
	logNetwork("in a test")
	text := applog.Text(1 << 20)
	for _, want := range []string{"Windows 10.", "drivers not from Microsoft: ", "  card ", "  interface ", "  route "} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing", want)
		}
	}
	if os.Getenv("CHORI_SHOW_LOG") != "" {
		logWaysOut("in a test")
		logDrops()
		t.Log("\n" + applog.Text(1 << 20))
	}
}

// Another program's firewall rule that stops chori must show up by its name.
func TestDropsAreNamed(t *testing.T) {
	if os.Getenv("CHORI_DRIVER_TEST") == "" {
		t.Skip("CHORI_DRIVER_TEST is not set")
	}
	s, err := wf.New(&wf.Options{Name: "chori test", Dynamic: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	group := wf.SublayerID{Data1: 0x7a1c5e77, Data2: 0x3d52, Data3: 0x4b8e}
	if err := s.AddSublayer(&wf.Sublayer{ID: group, Name: "chori test", Weight: 0xfffe}); err != nil {
		t.Fatal(err)
	}
	err = s.AddRule(&wf.Rule{
		ID: wf.RuleID{Data1: 0x7a1c5e78, Data2: 0x3d52, Data3: 0x4b8e}, Name: "chori test block", Layer: wf.LayerALEAuthConnectV4,
		Sublayer: group, Action: wf.ActionBlock, Conditions: []*wf.Match{equal(wf.FieldIPRemoteAddress, netip.MustParseAddr("192.0.2.77"))},
	})
	if err != nil {
		t.Fatal(err)
	}
	if conn, err := net.DialTimeout("tcp4", "192.0.2.77:80", time.Second); err == nil {
		conn.Close()
		t.Fatal("the rule did not block")
	}
	time.Sleep(time.Second)
	logDrops()
	text := applog.Text(1 << 20)
	if !strings.Contains(text, "-> 192.0.2.77:80") || !strings.Contains(text, `"chori test block"`) {
		t.Errorf("the drop is not in the log:\n%s", text)
	}
}
