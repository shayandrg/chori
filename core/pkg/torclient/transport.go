package torclient

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/choriconnect/chori-core/pkg/childproc"
)

const (
	Direct    = "direct"
	Obfs4     = "obfs4"
	WebTunnel = "webtunnel"
	Snowflake = "snowflake"
)

// Methods lists every way a scan tries to reach Tor.
var Methods = []string{Direct, Obfs4, WebTunnel, Snowflake}

func bridgeConfig(method, endpoint string, lines []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "UseBridges 1\nClientTransportPlugin %s socks5 %s\n", method, endpoint)
	for _, line := range lines {
		fmt.Fprintf(&b, "Bridge %s\n", line)
	}
	return b.String()
}

func validBridge(method, line string) bool {
	if strings.ContainsAny(line, "\r\n\x00") || len(line) > 4096 {
		return false
	}
	fields := strings.Fields(line)
	if len(fields) < 3 || fields[0] != method {
		return false
	}
	addr, err := netip.ParseAddrPort(fields[1])
	if err != nil || addr.Port() == 0 {
		return false
	}
	if method == WebTunnel {
		for _, arg := range fields[2:] {
			if strings.HasPrefix(arg, "url=") {
				u, err := url.Parse(strings.TrimPrefix(arg, "url="))
				return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil
			}
		}
		return false
	}
	return method == Snowflake || method == Obfs4
}

func bridgeLines(ctx context.Context, assetsDir, lyrebird, data, method, proxy string) ([]string, error) {
	if method == WebTunnel {
		return webTunnelBridges(ctx, lyrebird, data, proxy)
	}
	raw, err := os.ReadFile(filepath.Join(assetsDir, "pt_config.json"))
	if err != nil {
		return nil, fmt.Errorf("Tor bridge catalogue missing")
	}
	var catalog struct{ Bridges map[string][]string }
	if err = json.Unmarshal(raw, &catalog); err != nil {
		return nil, fmt.Errorf("invalid Tor bridge catalogue")
	}
	lines := usableBridges(method, catalog.Bridges[method])
	if len(lines) == 0 {
		return nil, fmt.Errorf("no usable %s bridges", method)
	}
	return lines, nil
}

func usableBridges(method string, lines []string) []string {
	var valid []string
	for _, line := range lines {
		if line = strings.TrimSpace(line); validBridge(method, line) {
			valid = append(valid, line)
		}
	}
	return valid
}

type transport struct {
	cmd      *exec.Cmd
	endpoint string
	done     chan struct{}
}

func (t *transport) stop() {
	if t == nil {
		return
	}
	_ = t.cmd.Process.Kill()
	<-t.done
}

// Own the helper directly so packet capture can exclude it before Tor dials
// a bridge. Lyrebird also exits on stdin EOF if the core is terminated.
func startTransport(ctx context.Context, dir, data, method, proxy string) (*transport, error) {
	return startTransportExe(ctx, lyrebirdPath(dir), data, method, proxy)
}

func startTransportExe(ctx context.Context, exe, data, method, proxy string) (*transport, error) {
	state := filepath.Join(data, "pt_state")
	if err := os.MkdirAll(state, 0700); err != nil {
		return nil, err
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), "TOR_PT_MANAGED_TRANSPORT_VER=1", "TOR_PT_CLIENT_TRANSPORTS="+method, "TOR_PT_STATE_LOCATION="+state, "TOR_PT_EXIT_ON_STDIN_CLOSE=1")
	if proxy != "" {
		cmd.Env = append(cmd.Env, "TOR_PT_PROXY="+proxy)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	proc, err := childproc.Start(cmd)
	if err != nil {
		in.Close()
		return nil, err
	}
	t := &transport{cmd: cmd, done: make(chan struct{})}
	ready := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(out)
		for scanner.Scan() {
			f := strings.Fields(scanner.Text())
			if len(f) == 4 && f[0] == "CMETHOD" && f[1] == method && f[2] == "socks5" {
				addr, err := netip.ParseAddrPort(f[3])
				if err == nil && addr.Addr().IsLoopback() && addr.Port() != 0 {
					select {
					case ready <- addr.String():
					default:
					}
				}
			}
		}
		if scanner.Err() != nil {
			_ = cmd.Process.Kill()
		}
		in.Close()
		<-proc.Exited()
		close(t.done)
	}()
	select {
	case t.endpoint = <-ready:
		return t, nil
	case <-ctx.Done():
		t.stop()
		return nil, ctx.Err()
	case <-t.done:
		return nil, fmt.Errorf("%s helper stopped", method)
	case <-time.After(10 * time.Second):
		t.stop()
		return nil, fmt.Errorf("%s helper timed out", method)
	}
}

// folder gives each method its own guards, keys and transport state.
func folder(base, method string) string {
	if method == Direct {
		return filepath.Join(base, "tor")
	}
	return filepath.Join(base, "tor-"+method)
}

const consensusFile = "cached-microdesc-consensus"

// seedDirectory copies the newest relay list another method downloaded, so a
// slow bridge does not have to fetch several megabytes again. The list is
// public. Guards, keys, cookies and transport state are never shared.
func seedDirectory(base, method string) {
	dst := folder(base, method)
	var newest time.Time
	if st, err := os.Stat(filepath.Join(dst, consensusFile)); err == nil {
		newest = st.ModTime().Add(time.Hour)
	}
	var src string
	for _, other := range Methods {
		dir := folder(base, other)
		if st, err := os.Stat(filepath.Join(dir, consensusFile)); err == nil && other != method && st.ModTime().After(newest) {
			newest, src = st.ModTime(), dir
		}
	}
	if src == "" {
		return
	}
	// Tor appends new descriptors to the .new journal and merges them later.
	for _, name := range []string{"cached-certs", "cached-microdescs", "cached-microdescs.new", consensusFile} {
		if b, err := os.ReadFile(filepath.Join(src, name)); err == nil {
			_ = os.WriteFile(filepath.Join(dst, name), b, 0600)
		}
	}
}
