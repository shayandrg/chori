package torclient

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Include only our Tor and transport processes, including Snowflake UDP sockets.
var owners sync.Map

func Owns(pid uint32) bool { _, ok := owners.Load(pid); return ok }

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
func Start(ctx context.Context, method string) (*Client, error) {
	if !slices.Contains(Methods, method) {
		return nil, fmt.Errorf("unknown Tor method %q", method)
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	base := filepath.Join(dir, "Chori")
	data := folder(base, method)
	if err = os.MkdirAll(data, 0700); err != nil {
		return nil, err
	}
	seedDirectory(base, method)
	path := filepath.Join(filepath.Dir(exe), "tor", "tor.exe")
	if _, err = os.Stat(path); err != nil {
		return nil, fmt.Errorf("Tor runtime missing. Install the Tor bundle in Chori's tor folder")
	}
	c, err := launch(ctx, path, data, method)
	if err != nil && method == WebTunnel && ctx.Err() == nil {
		// These bridges did not work. Ask for new ones next time.
		_ = os.Remove(bridgeCachePath(data))
	}
	return c, err
}

func launch(ctx context.Context, path, data, method string) (*Client, error) {
	var config string
	var helper *transport
	var err error
	if method != Direct {
		lines, err := bridgeLines(ctx, filepath.Dir(path), data, method)
		if err != nil {
			return nil, err
		}
		helper, err = startTransport(ctx, filepath.Dir(path), data, method)
		if err != nil {
			return nil, err
		}
		config = bridgeConfig(method, helper.endpoint, lines)
	}
	cmd := exec.Command(path,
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
	hideWindow(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		helper.stop()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		helper.stop()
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
	pid := uint32(cmd.Process.Pid)
	owners.Store(pid, true)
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
		_ = cmd.Wait()
		owners.Delete(pid)
		helper.stop()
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
