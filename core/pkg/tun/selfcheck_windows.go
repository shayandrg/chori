package tun

import (
	"context"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"

	"github.com/choriconnect/chori-core/pkg/applog"
	"github.com/choriconnect/chori-core/pkg/realcard"
	"golang.org/x/sys/windows"
)

const wayOutWait = 3 * time.Second

type control = func(network, address string, c syscall.RawConn) error

// rootQuery asks for the root name servers, which tells nobody anything.
var rootQuery = []byte{0x63, 0x68, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 1}

// logWaysOut tries chori's own connections and writes down which network cards
// carry them. It reports whether the way chori uses works.
func logWaysOut(when string) bool {
	type way struct {
		name    string
		control control
	}
	ways := []way{{"as chori sends it", realcard.Control}, {"as Windows sends it", nil}}
	for _, index := range realcard.Ways(true) {
		ways = append(ways, way{fmt.Sprintf("bound to card %d", index), func(_, _ string, c syscall.RawConn) error {
			return realcard.Bind(c, index, true)
		}})
	}
	results := make([]string, len(ways))
	var works bool
	var wg sync.WaitGroup
	for i, w := range ways {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var tcp, udp string
			var tcpErr, udpErr error
			var both sync.WaitGroup
			both.Add(2)
			go func() { defer both.Done(); tcp, tcpErr = tryTCP("1.1.1.1:443", w.control) }()
			go func() { defer both.Done(); udp, udpErr = tryUDP("8.8.8.8:53", w.control) }()
			both.Wait()
			results[i] = fmt.Sprintf("check %s, %s: tcp 1.1.1.1:443 %s; udp 8.8.8.8:53 %s", when, w.name, tcp, udp)
			if i == 0 {
				works = tcpErr == nil || udpErr == nil
			}
		}()
	}
	wg.Wait()
	for _, r := range results {
		applog.Logf("%s", r)
	}
	return works
}

func tryTCP(addr string, control control) (string, error) {
	began := time.Now()
	conn, err := (&net.Dialer{Timeout: wayOutWait, Control: control}).Dial("tcp4", addr)
	if err != nil {
		return "FAILED: " + err.Error(), err
	}
	defer conn.Close()
	return fmt.Sprintf("ok from %s in %v", conn.LocalAddr(), time.Since(began).Round(time.Millisecond)), nil
}

func tryUDP(addr string, control control) (string, error) {
	began := time.Now()
	conn, err := (&net.Dialer{Timeout: wayOutWait, Control: control}).Dial("udp4", addr)
	if err != nil {
		return "FAILED: " + err.Error(), err
	}
	defer conn.Close()
	_ = conn.SetDeadline(began.Add(wayOutWait))
	if _, err := conn.Write(rootQuery); err != nil {
		return "FAILED to send: " + err.Error(), err
	}
	if _, err := conn.Read(make([]byte, 1500)); err != nil {
		return fmt.Sprintf("NO ANSWER from %s: %v", conn.LocalAddr(), err), err
	}
	return fmt.Sprintf("ok from %s in %v", conn.LocalAddr(), time.Since(began).Round(time.Millisecond)), nil
}

// logCapture writes down how the VPN does after it took the PC's routes.
func (m *windowsTunManager) logCapture(stop <-chan struct{}, traffic func() string) {
	wait := func(d time.Duration) bool {
		select {
		case <-stop:
			return false
		case <-time.After(d):
			return true
		}
	}
	if !wait(time.Second) {
		return
	}
	logNetwork("with the VPN on")
	works := logWaysOut("1 s after the VPN came on")
	applog.Logf("card: %s", traffic())
	if !works {
		logDrops()
	}
	logSystemOnce.Do(logSystem)
	for i := 0; ; i++ {
		pause := 10 * time.Second
		if i > 5 {
			pause = time.Minute
		}
		if !wait(pause) {
			return
		}
		applog.Changed("traffic", "card: %s", traffic())
		if i == 0 || i == 2 {
			logWaysOut("while the VPN is on")
		}
	}
}

type netEvents struct {
	Items []struct {
		Protocol   string `xml:"header>ipProtocol"`
		LocalV4    string `xml:"header>localAddrV4"`
		RemoteV4   string `xml:"header>remoteAddrV4"`
		RemoteV6   string `xml:"header>remoteAddrV6"`
		RemotePort string `xml:"header>remotePort"`
		App        string `xml:"header>appId>data"` // UTF-16 in hex
		Type       string `xml:"type"`
		Filter     string `xml:"classifyDrop>filterId"`
		Layer      string `xml:"classifyDrop>layerId"`
		Origin     string `xml:"internalFields>filterOrigin"`
	} `xml:"item"`
}

// logDrops writes down which firewall filters dropped chori's own packets.
func logDrops() {
	dir, err := os.MkdirTemp("", "chori-net")
	if err != nil {
		return
	}
	defer os.RemoveAll(dir)
	events, err := netshWFP(dir, "netevents")
	if err != nil {
		applog.Logf("firewall drops: %v", err)
		return
	}
	var own []string
	programs, _ := ownPrograms()
	for _, path := range programs {
		var b []byte
		for _, u := range utf16.Encode([]rune(strings.ToLower(`\` + filepath.Base(path)))) {
			b = append(b, byte(u), byte(u>>8))
		}
		own = append(own, hex.EncodeToString(b))
	}
	var list netEvents
	if err := xml.Unmarshal([]byte(events), &list); err != nil {
		applog.Logf("firewall drops: %v", err)
		return
	}
	counts, order := map[string]int{}, []string(nil)
	ids := map[string]bool{}
	for _, e := range list.Items {
		mine := slices.ContainsFunc(own, func(name string) bool { return strings.Contains(strings.ToLower(e.App), name) })
		if !mine || !strings.Contains(e.Type, "DROP") {
			continue
		}
		ids[e.Filter] = true
		line := fmt.Sprintf("filter %s (%s) in layer %s dropped protocol %s %s -> %s:%s",
			e.Filter, e.Origin, e.Layer, e.Protocol, e.LocalV4, e.RemoteV4+e.RemoteV6, e.RemotePort)
		if counts[line] == 0 {
			order = append(order, line)
		}
		counts[line]++
	}
	applog.Logf("firewall: %d recent drops on this PC, %d kinds of them chori's own", len(list.Items), len(order))
	for i, line := range order {
		if i == 30 {
			break
		}
		applog.Logf("firewall: %s, %d times", line, counts[line])
	}
	if len(ids) == 0 {
		return
	}
	filters, err := netshWFP(dir, "filters")
	if err != nil {
		applog.Logf("firewall filters: %v", err)
		return
	}
	for id := range ids {
		at := strings.Index(filters, "<filterId>"+id+"</filterId>")
		if at < 0 {
			continue
		}
		from := strings.LastIndex(filters[:at], "<displayData>")
		if name := regexp.MustCompile(`<name>([^<]*)</name>`).FindStringSubmatch(filters[max(from, 0):at]); name != nil {
			applog.Logf("firewall: filter %s is %q", id, name[1])
		}
	}
}

func netshWFP(dir, what string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	file := filepath.Join(dir, what+".xml")
	cmd := exec.CommandContext(ctx, "netsh", "wfp", "show", what, "file="+file)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("netsh: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 64<<20))
	if len(raw) == 0 && err == nil {
		err = errors.New("empty list")
	}
	return string(raw), err
}

var probeAddr = netip.AddrFrom4([4]byte{1, 1, 1, 1})
