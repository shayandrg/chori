package tun

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/applog"
	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/realcard"
	"github.com/choriconnect/chori-core/pkg/xraywrap"
	"github.com/xtls/xray-core/core"
	_ "github.com/xtls/xray-core/main/distro/all"
	"golang.org/x/sys/windows"
)

// loadWintun loads the shipped library. The copy next to the test program,
// where chori-core looks, does not exist.
func loadWintun() error {
	path := os.Getenv("CHORI_WINTUN")
	if path == "" {
		var err error
		if path, err = filepath.Abs(filepath.Join("..", "..", "wintun", "wintun.dll")); err != nil {
			return err
		}
	}
	_, err := windows.LoadLibraryEx(path, 0, windows.LOAD_WITH_ALTERED_SEARCH_PATH)
	return err
}

// liveCore answers for the "proxy" outbound with a local server, so a program
// can tell which way its connection went. With DNS settings of its own, its exit
// carries no UDP.
func liveCore(proxy, tunneled, names, dns string) (*core.Instance, error) {
	udpNames := names
	if dns == "" {
		dns = `{"tag": "dns-module", "servers": ["8.8.8.8", "1.1.1.1"], "queryStrategy": "UseIPv4"}`
	} else {
		udpNames = "nowhere"
	}
	cfg, err := core.LoadConfig("json", strings.NewReader(fmt.Sprintf(`{
		"log": {"loglevel": "none"},
		"dns": %s,
		"outbounds": [
			{"tag": "direct", "protocol": "freedom"},
			{"tag": "proxy", "protocol": "freedom", "settings": {"redirect": %q}},
			{"tag": "nowhere", "protocol": "blackhole"},
			{"tag": "dns-out", "protocol": "dns"}
		],
		"routing": {"rules": [
			{"type": "field", "inboundTag": ["tun-in", "tun-selected"], "port": "53", "outboundTag": "dns-out"},
			{"type": "field", "inboundTag": ["dns-module"], "network": "udp", "outboundTag": %q},
			{"type": "field", "inboundTag": ["dns-module"], "outboundTag": %q},
			{"type": "field", "inboundTag": [%q], "outboundTag": "proxy"}
		]}
	}`, dns, proxy, udpNames, names, tunneled)))
	if err != nil {
		return nil, err
	}
	inst, err := core.New(cfg)
	if err != nil {
		return nil, err
	}
	return inst, inst.Start()
}

// shippedDNS is how chori looks names up with its default settings.
func shippedDNS() (string, error) {
	raw, err := xraywrap.BuildRuntimeConfigJSON(model.ConnectRequest{
		Direct: true, Mode: model.ModeTun, Routing: &model.RoutingConfig{FinalAction: model.RouteProxy},
		Hop: model.ConfigNode{Protocol: "vless", Address: "127.0.0.1", Port: 1, UUID: "b831381d-6324-4d53-ad4f-8cda48b30811", Encryption: "none", Network: "tcp"},
	}, model.ConfigNode{}, "", 0, "")
	if err != nil {
		return "", err
	}
	var cfg struct {
		DNS json.RawMessage `json:"dns"`
	}
	err = json.Unmarshal(raw, &cfg)
	return string(cfg.DNS), err
}

// way tells how a program reaches the internet: "proxy", "direct" or "none".
func way(addr string, control func(string, string, syscall.RawConn) error) string {
	conn, err := (&net.Dialer{Timeout: 3 * time.Second, Control: control}).Dial("tcp", addr)
	if err != nil {
		return "none"
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(4 * time.Second))
	_, _ = conn.Write([]byte("HEAD / HTTP/1.0\r\nHost: chori.invalid\r\n\r\n"))
	answer := make([]byte, 5)
	if _, err := io.ReadFull(conn, answer); err != nil {
		return "none"
	}
	if string(answer) == "PROXY" {
		return "proxy"
	}
	return "direct"
}

var procDNSFlush = windows.NewLazySystemDLL("dnsapi.dll").NewProc("DnsFlushResolverCache")

// resolves looks a name up without Windows' cache.
func resolves(name string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	_, _, _ = procDNSFlush.Call()
	addrs, err := net.DefaultResolver.LookupHost(ctx, name)
	return err == nil && len(addrs) > 0
}

// TestLiveHelper is not a test, see TestGateHelper.
func TestLiveHelper(t *testing.T) {
	switch os.Getenv("CHORI_LIVE_HELPER") {
	case "app":
		index, _ := strconv.Atoi(os.Getenv("CHORI_LIVE_CARD"))
		bound := func(_, _ string, c syscall.RawConn) error { return realcard.Bind(c, uint32(index), true) }
		name := os.Getenv("CHORI_LIVE_NAME")
		answered := name == "" || resolves(name)
		addr := os.Getenv("CHORI_LIVE_TARGET")
		free := way(addr, nil)
		if free == "none" { // a line can fail for a moment
			free = way(addr, nil)
		}
		fmt.Printf("way=%s bound=%s names=%v\n", free, way(addr, bound), answered)
	case "core":
		if err := loadWintun(); err != nil {
			t.Fatal(err)
		}
		m := New().(*windowsTunManager)
		var held heldUDP
		in := bufio.NewScanner(os.Stdin)
		for in.Scan() {
			var err error
			switch in.Text() {
			case "open UDP":
				err = held.open()
			case "same UDP":
				err = held.same()
			case "up", "up for all", "up without names", "up for all without UDP":
				apps, tag, names := &[]string{"picked.exe"}, "tun-selected", "direct"
				if in.Text() == "up without names" {
					names = "nowhere"
				}
				if strings.HasPrefix(in.Text(), "up for all") {
					apps, tag = nil, "tun-in"
				}
				dns := ""
				if in.Text() == "up for all without UDP" {
					if dns, err = shippedDNS(); err != nil {
						t.Fatal(err)
					}
				}
				m.SelectApps(apps)
				var inst *core.Instance
				if inst, err = liveCore(os.Getenv("CHORI_LIVE_PROXY"), tag, names, dns); err == nil {
					if _, _, err = m.PrepareBeforeStart("", 0); err == nil {
						err = m.AttachCore(inst)
					}
				}
			case "block":
				err = m.Block()
			case "health":
				err = m.VerifyTunnelHealth()
			case "down":
				err = m.Teardown()
				if path := os.Getenv("CHORI_LIVE_LOG"); path != "" {
					_ = os.WriteFile(path, []byte(applog.Text(1<<20)), 0o600)
				}
			}
			fmt.Printf("done %v\n", err)
		}
	default:
		t.Skip("only runs as a helper")
	}
}

// heldUDP stands in for a helper such as WARP, which has an open connection when
// the VPN starts or stops. A STUN server tells which address that comes from.
type heldUDP struct {
	conn   *net.UDPConn
	server *net.UDPAddr
	seen   string
}

func (h *heldUDP) open() error {
	var err error
	if h.conn, err = net.ListenUDP("udp4", nil); err != nil {
		return err
	}
	for _, host := range []string{"stun.cloudflare.com:3478", "stun.l.google.com:19302"} {
		if h.server, err = net.ResolveUDPAddr("udp4", host); err != nil {
			continue
		}
		if h.seen, err = h.ask(); err == nil {
			return nil
		}
	}
	fmt.Println("no STUN server answers, so UDP is not checked")
	h.seen = ""
	return nil
}

func (h *heldUDP) same() error {
	if h.seen == "" {
		return nil
	}
	now, err := h.ask()
	if err == nil && now != h.seen {
		err = fmt.Errorf("an open UDP connection moved to another address")
	}
	return err
}

func (h *heldUDP) ask() (string, error) {
	var err error
	for range 5 {
		request := make([]byte, 20)
		copy(request, "\x00\x01\x00\x00\x21\x12\xa4\x42")
		_, _ = rand.Read(request[8:])
		if _, err = h.conn.WriteToUDP(request, h.server); err != nil {
			continue
		}
		_ = h.conn.SetReadDeadline(time.Now().Add(time.Second))
		answer := make([]byte, 512)
		var n int
		if n, _, err = h.conn.ReadFromUDP(answer); err != nil {
			continue
		}
		// The address is in the attribute 0x0020, after type, length and family.
		for at := 20; at+12 <= n; at += 4 + (int(binary.BigEndian.Uint16(answer[at+2:]))+3)&^3 {
			if binary.BigEndian.Uint16(answer[at:]) == 0x20 {
				return string(answer[at+6 : at+12]), nil
			}
		}
		err = fmt.Errorf("the STUN answer has no address")
	}
	return "", err
}

// liveRig runs copies of this binary: ordinary programs, and one that holds
// the VPN like chori-core does.
type liveRig struct {
	t      *testing.T
	dir    string
	lookup string // the name to look up, "" for none
	env    []string
	target string
	index  uint32
	holder *exec.Cmd
	stderr *bytes.Buffer
	in     io.WriteCloser
	out    *bufio.Reader
}

func newLiveRig(t *testing.T) *liveRig {
	if os.Getenv("CHORI_DRIVER_TEST") == "" {
		t.Skip("CHORI_DRIVER_TEST is not set")
	}
	t.Cleanup(func() {
		if err := ReleaseLeftover(); err != nil {
			t.Error(err)
		}
	})

	proxy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { proxy.Close() })
	go func() {
		for {
			conn, err := proxy.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Read(make([]byte, 64))
			_, _ = conn.Write([]byte("PROXY"))
			conn.Close()
		}
	}()

	target := ""
	for _, host := range []string{"1.1.1.1", "www.google.com", "www.cloudflare.com", "www.microsoft.com"} {
		ips, _ := net.LookupHost(host)
		for _, ip := range ips {
			if addr := net.JoinHostPort(ip, "80"); target == "" && netip.MustParseAddr(ip).Is4() && way(addr, nil) == "direct" {
				target = addr
			}
		}
	}
	if target == "" {
		t.Fatal("no web server answers here")
	}
	// A name that the local DNS server knows by now, so it answers at once.
	name := ""
	for _, n := range []string{"dns.google", "one.one.one.one", "www.google.com"} {
		if name == "" && resolves(n) {
			began := time.Now()
			if resolves(n) && time.Since(began) < time.Second {
				name = n
			}
		}
	}
	index := realcard.Index(netip.MustParseAddr("1.1.1.1"))
	t.Logf("testing with %s over card %d, looking up %q", target, index, name)
	dir, err := os.MkdirTemp("", "chori-live")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Virus scanners hold new programs for a moment.
		for range 50 {
			if os.RemoveAll(dir) == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Logf("%s is still there", dir)
	})
	r := &liveRig{t: t, dir: dir, lookup: name}
	r.env = append(os.Environ(), "CHORI_LIVE_TARGET="+target, "CHORI_LIVE_NAME="+name, "CHORI_LIVE_CARD="+strconv.Itoa(int(index)),
		"CHORI_LIVE_PROXY="+proxy.Addr().String(), "CHORI_DATA_DIR="+r.dir)
	r.target, r.index = target, index
	if name == "" {
		t.Log("no name is answered quickly here, so names are not checked")
	}
	return r
}

// watchCard reports when the real network itself stops working, so that such an
// outage is not taken for a fault of the VPN.
func (r *liveRig) watchCard(target, gateway string, index uint32) {
	stop, done := make(chan struct{}), make(chan struct{})
	bound := func(_, _ string, c syscall.RawConn) error { return realcard.Bind(c, index, true) }
	go func() {
		defer close(done)
		before := "internet=true gateway=true"
		for {
			ok := [2]bool{}
			var wait sync.WaitGroup
			for i, addr := range []string{target, gateway} {
				wait.Go(func() {
					conn, err := (&net.Dialer{Timeout: 2 * time.Second, Control: bound}).Dial("tcp", addr)
					if ok[i] = err == nil; ok[i] {
						conn.Close()
					}
				})
			}
			wait.Wait()
			if now := fmt.Sprintf("internet=%v gateway=%v", ok[0], ok[1]); now != before {
				r.t.Logf("%s real card: %s", time.Now().Format("15:04:05.0"), now)
				before = now
			}
			select {
			case <-stop:
				return
			case <-time.After(500 * time.Millisecond):
			}
		}
	}()
	r.t.Cleanup(func() { close(stop); <-done })
}

func (r *liveRig) program(name string) string {
	r.t.Helper()
	self, err := os.Executable()
	if err != nil {
		r.t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		r.t.Fatal(err)
	}
	path := filepath.Join(r.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o755); err != nil {
		r.t.Fatal(err)
	}
	return path
}

// shortPath is another name for the same file, such as C:\FOLDER~1\picked.exe.
func shortPath(path string) string {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	if n, err := windows.GetShortPathName(name, &buf[0], uint32(len(buf))); err != nil || n == 0 {
		return path
	}
	return windows.UTF16ToString(buf)
}

func (r *liveRig) command(path, role string) *exec.Cmd {
	cmd := exec.Command(path, "-test.run=^TestLiveHelper$", "-test.v")
	cmd.Env = append(r.env, "CHORI_LIVE_HELPER="+role)
	return cmd
}

// check runs the programs at the same time. What they reach must be right.
func (r *liveRig) check(state string, want map[string]string) {
	r.t.Helper()
	for _, problem := range r.compare(state, want) {
		r.t.Error(problem)
	}
}

// checkSoon allows some time, because Windows avoids a DNS server for a while
// after it could not reach it.
func (r *liveRig) checkSoon(state string, within time.Duration, want map[string]string) {
	r.t.Helper()
	began := time.Now()
	for {
		problems := r.compare(state, want)
		took := time.Since(began).Round(100 * time.Millisecond)
		if len(problems) == 0 {
			r.t.Logf("%s: all right after %v", state, took)
			return
		}
		if took > within {
			r.t.Errorf("%s: still wrong after %v: %s", state, took, strings.Join(problems, ", "))
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// compare returns what differs from want.
func (r *liveRig) compare(state string, want map[string]string) (problems []string) {
	r.t.Helper()
	type result struct{ path, out string }
	results := make(chan result, len(want))
	for path := range want {
		cmd := r.command(path, "app")
		go func() {
			out, _ := cmd.CombinedOutput()
			results <- result{path, string(out)}
		}()
	}
	for range want {
		got := <-results
		name := filepath.Join(filepath.Base(filepath.Dir(got.path)), filepath.Base(got.path))
		line := got.out
		if i := strings.Index(line, "way="); i >= 0 {
			line, _, _ = strings.Cut(line[i:], "\n")
		}
		line = strings.TrimSpace(line)
		r.t.Logf("%s %s: %s %s", time.Now().Format("15:04:05.0"), state, name, line)
		if !strings.HasPrefix(line, want[got.path]) {
			problems = append(problems, fmt.Sprintf("%s: %s: want %s", state, name, want[got.path]))
		}
	}
	return problems
}

func (r *liveRig) start(path string) {
	r.t.Helper()
	r.holder = r.command(path, "core")
	stderr := new(bytes.Buffer)
	r.holder.Stderr = stderr
	r.stderr = stderr
	var err error
	if r.in, err = r.holder.StdinPipe(); err != nil {
		r.t.Fatal(err)
	}
	pipe, err := r.holder.StdoutPipe()
	if err != nil {
		r.t.Fatal(err)
	}
	r.out = bufio.NewReader(pipe)
	if err := r.holder.Start(); err != nil {
		r.t.Fatal(err)
	}
	holder := r.holder
	r.t.Cleanup(func() { _ = holder.Process.Kill() })
}

func (r *liveRig) tell(line string) {
	r.t.Helper()
	began := time.Now()
	fmt.Fprintln(r.in, line)
	for {
		answer, err := r.out.ReadString('\n')
		if err != nil {
			_ = r.holder.Wait()
			r.t.Fatalf("%s: %v\n%s", line, err, r.stderr)
		}
		if result, ok := strings.CutPrefix(strings.TrimSpace(answer), "done "); ok {
			if result != "<nil>" {
				r.t.Fatalf("%s: %s", line, result)
			}
			r.t.Logf("%s took %v", line, time.Since(began).Round(time.Millisecond))
			return
		}
	}
}

// kill ends chori the hard way and waits until its card is gone.
func (r *liveRig) kill(selected bool) {
	r.t.Helper()
	_ = r.holder.Process.Kill()
	_ = r.holder.Wait()
	for deadline := time.Now().Add(10 * time.Second); cardExists(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			r.t.Error("the card outlived its process")
			break
		}
	}
	if left, only, err := blockLeftBehind(); !left || only != selected || err != nil {
		r.t.Errorf("the next run sees left=%v selected=%v err=%v", left, only, err)
	}
}

func (r *liveRig) clean() {
	r.t.Helper()
	if left, _, err := blockLeftBehind(); left || err != nil {
		r.t.Error("disconnecting left the block behind")
	}
	if cardExists() {
		r.t.Error("disconnecting left the card behind")
	}
}

func cardExists() bool {
	_, err := net.InterfaceByName(cardName)
	return err == nil
}

const (
	liveFree     = "way=direct bound=direct names=true"
	liveTunneled = "way=proxy bound=none names=true"
	liveCut      = "way=none bound=none"
)

// TestSelectedAppsLive puts chori's card on this PC for about a minute, so it
// only runs where CI asks for it.
func TestSelectedAppsLive(t *testing.T) {
	r := newLiveRig(t)
	picked, late, other, holder := r.program("picked.exe"), shortPath(r.program(`folder with a long name\picked.exe`)), r.program("other.exe"), r.program("core.exe")

	if gateway := os.Getenv("CHORI_LIVE_GATEWAY"); gateway != "" {
		r.watchCard(r.target, gateway, r.index)
	}
	r.check("before", map[string]string{picked: liveFree, other: liveFree})
	r.start(holder)
	r.tell("up")
	r.check("connected", map[string]string{picked: liveTunneled, other: liveFree})
	r.check("connected", map[string]string{late: liveTunneled})
	r.tell("block")
	r.check("VPN dropped", map[string]string{picked: liveCut, late: liveCut, other: liveFree})
	r.tell("up")
	r.tell("health")
	r.check("VPN back", map[string]string{picked: liveTunneled, other: liveFree})
	// A tunnel that carries nothing must not take names from other programs.
	r.tell("up without names")
	r.check("broken tunnel", map[string]string{picked: liveTunneled, other: liveFree})
	r.kill(true)
	r.check("chori was killed", map[string]string{picked: liveCut, late: liveCut, other: liveFree})

	r.start(holder)
	r.tell("up")
	r.check("chori is back", map[string]string{picked: liveTunneled, late: liveTunneled, other: liveFree})
	r.tell("down")
	r.check("disconnected", map[string]string{picked: liveFree, other: liveFree})
	r.clean()
}

// TestWholePCLive cuts every program on this PC off for some seconds.
func TestWholePCLive(t *testing.T) {
	r := newLiveRig(t)
	lost := liveCut
	if r.lookup != "" {
		lost += " names=false"
	}
	app, holder := r.program("app.exe"), r.program("core.exe")
	r.start(holder)
	r.tell("open UDP")
	r.tell("up for all")
	r.check("connected", map[string]string{app: liveTunneled})
	r.tell("same UDP")
	r.tell("block")
	r.check("VPN dropped", map[string]string{app: lost})
	r.tell("up for all")
	r.checkSoon("VPN back", 20*time.Second, map[string]string{app: liveTunneled})
	r.tell("up for all without UDP")
	r.check("exit without UDP", map[string]string{app: liveTunneled})
	r.tell("up")
	r.check("only selected apps", map[string]string{app: liveFree})
	r.tell("up for all")
	r.kill(false)
	r.check("chori was killed", map[string]string{app: lost})

	r.start(holder)
	r.tell("up for all")
	r.tell("down")
	r.checkSoon("disconnected", 20*time.Second, map[string]string{app: liveFree})
	r.tell("open UDP")
	r.tell("up for all")
	r.tell("same UDP")
	r.tell("down")
	r.tell("same UDP")
	r.clean()
}
