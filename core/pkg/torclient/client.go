package torclient

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/choriconnect/chori-core/pkg/childproc"
	"github.com/choriconnect/chori-core/pkg/socksrelay"
)

// Supported reports whether chori brings Tor along on this system.
func Supported() bool { return runtime.GOOS == "windows" || runtime.GOOS == "linux" }

type Options struct {
	Dir string // holds a data folder for each method
	// Dial and Listen, if set, open every connection of Tor and its bridges.
	Dial   socksrelay.DialFunc
	Listen socksrelay.ListenFunc
}

// Owns reports whether pid is a running helper, which includes Tor and its
// transports.
func Owns(pid uint32) bool { return childproc.Owns(pid) }

type Client struct {
	Method string

	cmd         *exec.Cmd
	Port        int
	controlPort int
	data        string
	Done        chan struct{}
}

func (c *Client) Stop() {
	if c == nil {
		return
	}
	_ = c.cmd.Process.Kill()
	<-c.Done
}

// Snowflake needs over a minute to find a volunteer proxy on some networks.
const bridgeBootstrap = 100 * time.Second

var listener = regexp.MustCompile(`Opened Socks listener .*127\.0\.0\.1:(\d+)`)
var controlListener = regexp.MustCompile(`Opened Control listener .*127\.0\.0\.1:(\d+)`)
var progress = regexp.MustCompile(`Bootstrapped (\d+)%`)

// Start runs Tor over one of Methods and returns once it has bootstrapped.
func Start(ctx context.Context, method string, opts Options) (*Client, error) {
	if !slices.Contains(Methods, method) {
		return nil, fmt.Errorf("unknown Tor method %q", method)
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	data := folder(opts.Dir, method)
	if err = os.MkdirAll(data, 0700); err != nil {
		return nil, err
	}
	seedDirectory(opts.Dir, method)
	path := filepath.Join(filepath.Dir(exe), "tor", program("tor"))
	if _, err = os.Stat(path); err != nil {
		return nil, fmt.Errorf("Tor runtime missing. Install the Tor bundle in Chori's tor folder")
	}
	c, err := launch(ctx, path, data, method, opts)
	if err != nil && method == WebTunnel && ctx.Err() == nil {
		// These bridges did not work. Ask for new ones next time.
		_ = os.Remove(bridgeCachePath(data))
	}
	return c, err
}

func program(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func torCommand(path string, args ...string) *exec.Cmd {
	cmd := exec.Command(path, args...)
	if runtime.GOOS == "linux" {
		// Tor's own libraries lie next to it.
		cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+filepath.Dir(path))
	}
	return cmd
}

func launch(ctx context.Context, path, data, method string, opts Options) (_ *Client, err error) {
	var config, proxy string
	var helper *transport
	var relay *socksrelay.Server
	defer func() {
		if err != nil {
			helper.stop()
			relay.Close()
		}
	}()
	if opts.Dial != nil {
		if relay, err = socksrelay.Start(opts.Dial, opts.Listen); err != nil {
			return nil, err
		}
		proxy = relay.URL()
	}
	if method != Direct {
		lines, err := bridgeLines(ctx, filepath.Dir(path), data, method, proxy)
		if err != nil {
			return nil, err
		}
		helper, err = startTransport(ctx, filepath.Dir(path), data, method, proxy)
		if err != nil {
			return nil, err
		}
		config = bridgeConfig(method, helper.endpoint, lines)
	} else if relay != nil {
		config = fmt.Sprintf("Socks5Proxy %s\nSocks5ProxyUsername %s\nSocks5ProxyPassword %s\n", relay.Addr(), socksrelay.User, relay.Pass)
	}
	cmd := torCommand(path,
		"-f", "-",
		"--DataDirectory", data,
		"--SocksPort", "127.0.0.1:auto IsolateSOCKSAuth",
		"--ControlPort", "127.0.0.1:auto", "--CookieAuthentication", "1",
		"--GeoIPFile", filepath.Join(filepath.Dir(path), "geoip"),
		"--GeoIPv6File", filepath.Join(filepath.Dir(path), "geoip6"),
		"--Log", "notice stdout",
		"--__OwningControllerProcess", strconv.Itoa(os.Getpid()),
	)
	cmd.Stdin = strings.NewReader(config)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	proc, err := childproc.Start(cmd)
	if err != nil {
		return nil, err
	}
	c := &Client{Method: method, cmd: cmd, data: data, Done: make(chan struct{})}
	if helper != nil {
		go func() {
			select {
			case <-helper.done:
				_ = cmd.Process.Kill()
			case <-c.Done:
			}
		}()
	}
	ready := make(chan [2]int, 1)
	var percent atomic.Int32
	go func() {
		scanner := bufio.NewScanner(stdout)
		port, control := 0, 0
		for scanner.Scan() {
			line := scanner.Text()
			if m := controlListener.FindStringSubmatch(line); m != nil {
				control, _ = strconv.Atoi(m[1])
			}
			if m := listener.FindStringSubmatch(line); m != nil {
				port, _ = strconv.Atoi(m[1])
			}
			if m := progress.FindStringSubmatch(line); m != nil {
				p, _ := strconv.Atoi(m[1])
				percent.Store(int32(p))
				if p == 100 && port > 0 {
					select {
					case ready <- [2]int{port, control}:
					default:
					}
				}
			}
		}
		if scanner.Err() != nil {
			_ = cmd.Process.Kill()
		}
		// childproc also waits for the exit, which may cut off the last lines.
		// Nothing needs them.
		<-proc.Exited()
		helper.stop()
		relay.Close()
		close(c.Done)
	}()
	budget := 65 * time.Second
	if helper != nil {
		budget = bridgeBootstrap
	}
	timer := time.NewTimer(budget)
	defer timer.Stop()
	select {
	case ports := <-ready:
		c.Port, c.controlPort = ports[0], ports[1]
		return c, nil
	case <-ctx.Done():
		c.Stop()
		return nil, ctx.Err()
	case <-c.Done:
		return nil, fmt.Errorf("Tor stopped during startup (%d%%)", percent.Load())
	case <-timer.C:
		c.Stop()
		return nil, fmt.Errorf("Tor bootstrap timed out at %d%%", percent.Load())
	}
}
