package tun

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tailscale/wf"
	"golang.org/x/sys/windows"
)

func TestBlockRulesCoverEveryLayer(t *testing.T) {
	rules := blockRules(false)
	if len(rules) > maxGateRules {
		t.Fatalf("%d rules, but only %d are ever deleted", len(rules), maxGateRules)
	}
	catchAll := map[wf.LayerID]bool{}
	ids := map[wf.RuleID]bool{}
	for _, r := range rules {
		if r.Persistent || r.Sublayer != gateSublayer || ids[r.ID] {
			t.Errorf("bad rule %+v", r)
		}
		ids[r.ID] = true
		if r.Action == wf.ActionBlock && len(r.Conditions) == 0 {
			catchAll[r.Layer] = r.Weight == weightBlockAll
		}
		if r.Action == wf.ActionPermit && len(r.Conditions) == 0 {
			t.Errorf("rule allows everything: %+v", r)
		}
	}
	for _, layer := range gateLayers {
		if !catchAll[layer.id] {
			t.Errorf("nothing blocks layer %v", layer.id)
		}
	}
}

func TestSelectedAppsLeaveOthersAlone(t *testing.T) {
	ids := map[wf.RuleID]bool{}
	for _, r := range blockRules(true) {
		if r.Action != wf.ActionPermit || len(r.Conditions) == 0 {
			t.Errorf("a rule for every app: %+v", r)
		}
		ids[r.ID] = true
	}
	for n := range 3 {
		rules := programRules(n, "app.exe", "app")
		if len(rules) != rulesPerProgram {
			t.Fatalf("%d rules, but %d are deleted", len(rules), rulesPerProgram)
		}
		blocked := map[wf.LayerID]bool{}
		for _, r := range rules {
			if ids[r.ID] || r.Persistent || r.Sublayer != gateSublayer || r.Action != wf.ActionBlock {
				t.Errorf("bad rule %+v", r)
			}
			ids[r.ID] = true
			if r.Conditions[0].Field != wf.FieldALEAppID {
				t.Errorf("a block that is not limited to the app: %+v", r)
			}
			if len(r.Conditions) == 1 {
				blocked[r.Layer] = r.Weight < weightNearby
			}
		}
		for _, layer := range gateLayers {
			if !blocked[layer.id] {
				t.Errorf("nothing blocks the app in layer %v", layer.id)
			}
		}
	}
}

// TestGateHelper is not a test. The live test runs copies of this binary: one
// is an ordinary app, the other holds the gate like chori-core does.
func TestGateHelper(t *testing.T) {
	switch os.Getenv("CHORI_GATE_HELPER") {
	case "app":
		for _, target := range strings.Split(os.Getenv("CHORI_GATE_TARGETS"), ",") {
			network, addr, _ := strings.Cut(target, "|")
			fmt.Printf("%s=%v\n", target, reaches(network, addr))
		}
	case "core":
		var g gate
		in := bufio.NewScanner(os.Stdin)
		for in.Scan() {
			var err error
			switch cmd, arg, _ := strings.Cut(in.Text(), " "); cmd {
			case "close":
				err = g.close()
			case "allow":
				var luid uint64
				fmt.Sscan(arg, &luid)
				err = g.allow([]uint64{luid})
			case "reach":
				network, addr, _ := strings.Cut(arg, "|")
				if !reaches(network, addr) {
					err = fmt.Errorf("%s is out of reach", arg)
				}
			case "release":
				err = g.release()
			}
			fmt.Printf("done %v\n", err)
		}
	default:
		t.Skip("only runs as a helper")
	}
}

// reaches reports whether a connection works, for UDP as a DNS question.
func reaches(network, addr string) bool {
	conn, err := net.DialTimeout(network, addr, 3*time.Second)
	if err != nil {
		return false
	}
	defer conn.Close()
	if network == "tcp" {
		return true
	}
	question := append([]byte{0, 7, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 6}, "google\x03com\x00\x00\x01\x00\x01"...)
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write(question); err != nil {
		return false
	}
	n, err := conn.Read(make([]byte, 512))
	return err == nil && n > 0
}

// TestGateLive changes the firewall of this PC for a few seconds, so it only
// runs where CI asks for it.
func TestGateLive(t *testing.T) {
	if os.Getenv("CHORI_DRIVER_TEST") == "" {
		t.Skip("CHORI_DRIVER_TEST is not set")
	}
	t.Cleanup(func() {
		if err := ReleaseLeftover(); err != nil {
			t.Error(err)
		}
	})
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	helper := func(name, role string, env ...string) *exec.Cmd {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err != nil {
			if err := os.WriteFile(path, data, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command(path, "-test.run=^TestGateHelper$", "-test.v")
		cmd.Env = append(append(os.Environ(), "CHORI_GATE_HELPER="+role), env...)
		return cmd
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	loopback := "tcp|" + listener.Addr().String()
	// Some networks filter a few of these, so only the ones that work now count.
	var tcp, udp string
	var internet []string
	for _, target := range []string{"tcp|1.1.1.1:443", "tcp|8.8.8.8:443", "tcp|8.8.8.8:53", "udp|8.8.8.8:53", "udp|1.1.1.1:53"} {
		network, addr, _ := strings.Cut(target, "|")
		if !reaches(network, addr) {
			t.Logf("%s does not work here, left out", target)
			continue
		}
		internet = append(internet, target)
		if network == "tcp" {
			tcp = target
		} else {
			udp = target
		}
	}
	if tcp == "" || udp == "" {
		t.Fatalf("not enough internet to test with, only %v", internet)
	}
	check := func(state string, want bool) {
		t.Helper()
		targets := append([]string{loopback}, internet...)
		out, err := helper("app.exe", "app", "CHORI_GATE_TARGETS="+strings.Join(targets, ",")).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v (%s)", state, err, out)
		}
		for i, target := range targets {
			if expect := fmt.Sprintf("%s=%v", target, want || i == 0); !strings.Contains(string(out), expect) {
				t.Errorf("%s: want %s, got\n%s", state, expect, out)
			}
		}
		t.Logf("%s: internet %v, checked %d addresses", state, want, len(internet))
	}

	conn, err := net.Dial("udp", "1.1.1.1:443")
	if err != nil {
		t.Fatal(err)
	}
	local := conn.LocalAddr().(*net.UDPAddr).IP
	conn.Close()
	luid := luidOf(t, local)

	var core *exec.Cmd
	var in io.WriteCloser
	var out *bufio.Reader
	start := func() {
		core = helper("core.exe", "core")
		if in, err = core.StdinPipe(); err != nil {
			t.Fatal(err)
		}
		pipe, err := core.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		out = bufio.NewReader(pipe)
		if err := core.Start(); err != nil {
			t.Fatal(err)
		}
	}
	tell := func(line string) {
		t.Helper()
		fmt.Fprintln(in, line)
		for {
			answer, err := out.ReadString('\n')
			if err != nil {
				t.Fatalf("%s: %v", line, err)
			}
			if result, ok := strings.CutPrefix(strings.TrimSpace(answer), "done "); ok {
				if result != "<nil>" {
					t.Fatalf("%s: %s", line, result)
				}
				return
			}
		}
	}
	left := func() bool {
		t.Helper()
		found, _, err := blockLeftBehind()
		if err != nil && err != errGateInUse {
			t.Fatal(err)
		}
		return found && err == nil
	}

	check("before connecting", true)
	start()
	defer func() { _ = core.Process.Kill() }()
	tell("close")
	check("before capture is ready", false)
	tell("reach " + tcp)
	tell("reach " + udp)
	tell(fmt.Sprintf("allow %d", luid))
	check("connected", true)
	tell("close")
	check("reconnecting", false)
	tell(fmt.Sprintf("allow %d", luid))
	check("reconnected", true)
	if left() {
		t.Error("a running chori counts as a dead one")
	}

	_ = core.Process.Kill()
	_ = core.Wait()
	check("after chori died", false)
	if !left() {
		t.Error("the next run does not see the block")
	}

	start()
	tell("close")
	tell(fmt.Sprintf("allow %d", luid))
	check("connected again", true)
	tell("release")
	check("disconnected", true)
	if left() {
		t.Error("disconnecting left the block behind")
	}
}

func luidOf(t *testing.T, ip net.IP) uint64 {
	t.Helper()
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range interfaces {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
				row := windows.MibIfRow2{InterfaceIndex: uint32(i.Index)}
				if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &row); err != nil {
					t.Fatal(err)
				}
				return row.InterfaceLuid
			}
		}
	}
	t.Fatalf("no interface has %v", ip)
	return 0
}
