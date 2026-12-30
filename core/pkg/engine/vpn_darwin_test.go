package engine

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/applog"
	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/parser"
	"github.com/choriconnect/chori-core/pkg/realcard"
	"github.com/choriconnect/chori-core/pkg/xraywrap"
	"golang.org/x/sys/unix"
)

const (
	probeCard = "CHORI_TEST_PROBE" // the number of the physical card
	crashing  = "CHORI_TEST_CRASH"

	// The exit server answers for this address, which does not exist elsewhere.
	behindExit = "198.51.100.99"

	// What a program can reach: through the VPN, the internet, the internet by
	// name, and the internet from a socket that insists on the physical card.
	free     = "tunnel=false web=true names=true card=true"
	tunneled = "tunnel=true web=true names=true card=false"
	outside  = "tunnel=false web=true names=true card=false"
	cut      = "tunnel=false web=false names=false card=false"
)

// TestVPNLive takes over the network of this Mac for about a minute. It needs
// the installed helper, has to be started through it, and uses sudo.
func TestVPNLive(t *testing.T) {
	if os.Getenv("CHORI_NET_TEST") == "" {
		t.Skip("CHORI_NET_TEST is not set")
	}
	if os.Getenv(crashing) != "" {
		live := newLiveVPN(t)
		live.connect(nil)
		fmt.Println("up")
		select {}
	}
	defer func() {
		if t.Failed() {
			t.Logf("chori's log:\n%s", applog.Text(12000))
		}
	}()
	card := strconv.Itoa(int(realcard.Index(netip.MustParseAddr("1.1.1.1"))))
	picked, other := newProbe(t, "picked", card), newProbe(t, "other", card)
	picked.expect("before", free)

	live := newLiveVPN(t)
	live.connect(nil)
	picked.expect("connected", tunneled)
	if t.Failed() {
		explainVPN(t)
	}
	live.eng.vpnDropped(live.eng.xrayInst, errors.New("test"))
	picked.expect("VPN dropped", cut)
	live.connect(nil)
	picked.expect("VPN back", tunneled)
	live.connect([]string{picked.path})
	picked.expect("selected", tunneled)
	other.expect("not selected", outside)
	live.eng.Disconnect()
	picked.expect("disconnected", free)

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(self, "-test.run=^TestVPNLive$")
	child.Env = append(os.Environ(), crashing+"=1")
	out, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	child.Stderr = os.Stderr
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	up := false
	for lines := bufio.NewScanner(out); !up && lines.Scan(); {
		up = lines.Text() == "up"
		if !up {
			t.Log("child: ", lines.Text())
		}
	}
	if !up {
		_ = child.Wait()
		t.Fatal("the second chori did not connect")
	}
	picked.expect("second chori connected", tunneled)
	_ = child.Process.Kill()
	_ = child.Wait()
	picked.expect("chori was killed", cut)

	live = newLiveVPN(t)
	if !live.eng.tunMgr.Blocked() {
		t.Error("the next chori does not see the block")
	}
	live.connect(nil)
	picked.expect("chori is back", tunneled)
	live.eng.Disconnect()
	picked.expect("disconnected at the end", free)
}

// explainVPN shows where chori's own connections get lost.
func explainVPN(t *testing.T) {
	const site = "1.1.1.1:80"
	sniff := func(card string) func() {
		cmd := exec.Command("sudo", "-n", "tcpdump", "-nli", card, "-c", "40", "host 1.1.1.1 or host 1.0.0.1 or port 53")
		var out strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &out
		_ = cmd.Start()
		return func() {
			_ = exec.Command("sudo", "-n", "pkill", "-f", "tcpdump -nli "+card).Run()
			_ = cmd.Wait()
			t.Logf("packets on %s:\n%s", card, out.String())
		}
	}
	cards := []func(){}
	interfaces, _ := net.Interfaces()
	for _, i := range interfaces {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if i.Name == "en0" || strings.HasPrefix(a.String(), "172.19.") {
				cards = append(cards, sniff(i.Name))
				break
			}
		}
	}
	time.Sleep(2 * time.Second)
	for name, control := range map[string]func(string, string, syscall.RawConn) error{
		"on the physical card": realcard.Control, "without a card": nil,
	} {
		began := time.Now()
		conn, err := (&net.Dialer{Timeout: 4 * time.Second, Control: control}).Dial("tcp4", site)
		from := ""
		if err == nil {
			from = conn.LocalAddr().String()
			conn.Close()
		}
		t.Logf("chori's own socket %s: from %q, error %v, %v", name, from, err, time.Since(began))
	}
	for _, done := range cards {
		done()
	}
	index := realcard.Index(netip.MustParseAddr("1.1.1.1"))
	physical, _ := net.InterfaceByIndex(int(index))
	t.Logf("physical card %d %+v, group %d", index, physical, os.Getegid())
	for _, line := range []string{
		"pfctl -a com.apple/000.dev.choriconnect -vvs rules", "pfctl -vvs rules", "netstat -rnf inet",
		"route -n get 1.1.1.1", "route -n get -ifscope en0 1.1.1.1", "netstat -anp tcp", "ps -Ao pid,gid,rgid,%cpu,comm -r",
	} {
		out, err := exec.Command("sudo", append([]string{"-n"}, strings.Fields(line)...)...).CombinedOutput()
		rows := strings.SplitAfter(string(out), "\n")
		t.Logf("%s: %v\n%s", line, err, strings.Join(rows[:min(len(rows), 60)], ""))
	}
}

type liveVPN struct {
	t   *testing.T
	eng *Engine
	req model.ConnectRequest
}

func newLiveVPN(t *testing.T) *liveVPN {
	t.Helper()
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "exit")
	}))
	t.Cleanup(page.Close)
	exit, closeExit := startTestSocks5Server(t, map[string]string{behindExit: page.Listener.Addr().String()}, nil)
	t.Cleanup(closeExit)
	bridge, closeBridge := startTestSocks5Server(t, nil, nil)
	t.Cleanup(closeBridge)
	hop, _, ok := parser.ParseURI(fmt.Sprintf("socks://127.0.0.1:%d#Bridge", bridge))
	if !ok {
		t.Fatal("parse bridge")
	}
	eng := newQuietEngine(t)
	t.Cleanup(eng.Close)
	// Reconnecting at once would hide whether the block works.
	eng.tunnelLost = func() {}
	return &liveVPN{t, eng, model.ConnectRequest{
		ChainID:       hop.ID,
		Hop:           hop,
		MainConfigURI: fmt.Sprintf("socks://127.0.0.1:%d#Exit", exit),
		Mode:          model.ModeTun,
		HttpPort:      allocFreePort(t),
		AllowLan:      boolPtr(false),
	}}
}

func (l *liveVPN) connect(apps []string) {
	l.t.Helper()
	req := l.req
	req.Routing = &model.RoutingConfig{PresetID: "custom", DomainStrategy: "AsIs", FinalAction: model.RouteProxy}
	if apps != nil {
		req.SelectedApps = &apps
		req.Routing.FinalAction = model.RouteDirect
		req.Routing.Rules = []model.RoutingRule{{
			ID: xraywrap.SelectedAppsRule, Enabled: true, Action: model.RouteProxy, Processes: apps,
		}}
	}
	began := time.Now()
	if st, err := l.eng.Connect(req); err != nil || !st.Connected {
		l.t.Fatalf("connect: %v %+v", err, st)
	}
	l.t.Logf("connected in %v", time.Since(began).Round(time.Millisecond))
}

type probe struct {
	t          *testing.T
	path, card string
	user       string
}

func newProbe(t *testing.T, name, card string) *probe {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o755); err != nil {
		t.Fatal(err)
	}
	return &probe{t, path, card, me.Username}
}

// expect runs the probe as an ordinary program. sudo gives it the user's own
// group again, as the firewall lets chori's group out.
func (p *probe) expect(when, want string) {
	p.t.Helper()
	var got string
	for try := 0; try < 3; try++ {
		out, err := exec.Command("sudo", "-n", "-u", p.user, "env", probeCard+"="+p.card,
			p.path, "-test.run=^TestLiveProbe$").Output()
		if err != nil {
			p.t.Fatalf("%s: %v (%s)", when, err, out)
		}
		got, _, _ = strings.Cut(string(out), "\n")
		// A leak counts at once, but a slow answer may get another try.
		if got == want || want == cut || strings.HasSuffix(want, "card=false") && strings.HasSuffix(got, "card=true") {
			break
		}
	}
	if got != want {
		p.t.Errorf("%s, %s: %s, want %s", when, filepath.Base(p.path), got, want)
		return
	}
	p.t.Logf("%s, %s: %s", when, filepath.Base(p.path), got)
}

func TestLiveProbe(t *testing.T) {
	card, err := strconv.Atoi(os.Getenv(probeCard))
	if err != nil {
		t.Skip("only runs for TestVPNLive")
	}
	tries := []struct {
		name, url string
		card      int
	}{
		{"tunnel", "http://" + behindExit + "/", 0},
		{"web", "http://1.1.1.1/cdn-cgi/trace", 0},
		{"names", "http://www.apple.com/library/test/success.html", 0},
		{"card", "http://1.0.0.1/cdn-cgi/trace", card},
	}
	results := make([]chan bool, len(tries))
	for i, try := range tries {
		results[i] = make(chan bool, 1)
		go func() { results[i] <- reaches(try.url, try.card) }()
	}
	var line []string
	for i, try := range tries {
		line = append(line, fmt.Sprintf("%s=%t", try.name, <-results[i]))
	}
	fmt.Println(strings.Join(line, " "))
}

func reaches(url string, card int) bool {
	dialer := &net.Dialer{Control: func(_, _ string, raw syscall.RawConn) error {
		var failed error
		err := raw.Control(func(fd uintptr) {
			if card != 0 {
				failed = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, card)
			}
		})
		if err != nil {
			return err
		}
		return failed
	}}
	client := &http.Client{
		Timeout: 6 * time.Second,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				return dialer.DialContext(ctx, "tcp4", addr)
			},
		},
	}
	res, err := client.Get(url)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	_, err = io.Copy(io.Discard, res.Body)
	return err == nil && res.StatusCode < 400
}
