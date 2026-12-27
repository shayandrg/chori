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
	"sync"
	"sync/atomic"
	"time"
)

type runtimeFiles struct {
	tor      string
	lyrebird string
	assets   string
}

func dataBaseDir() (string, error) {
	if runtime.GOOS == "android" {
		if env := strings.TrimSpace(os.Getenv("CHORI_DATA_DIR")); env != "" {
			return env, nil
		}
		return "", fmt.Errorf("CHORI_DATA_DIR is not set")
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "Chori"), nil
}

func runtimePaths(base string) (runtimeFiles, error) {
	if runtime.GOOS == "android" {
		nativeDir := strings.TrimSpace(os.Getenv("CHORI_NATIVE_DIR"))
		if nativeDir == "" {
			return runtimeFiles{}, fmt.Errorf("CHORI_NATIVE_DIR is not set")
		}
		return runtimeFiles{
			tor:      filepath.Join(nativeDir, "libtor.so"),
			lyrebird: filepath.Join(nativeDir, "liblyrebird.so"),
			assets:   filepath.Join(base, "tor-assets"),
		}, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return runtimeFiles{}, err
	}
	dir := filepath.Join(filepath.Dir(exe), "tor")
	torName, lyrebirdName := "tor", "lyrebird"
	if runtime.GOOS == "windows" {
		torName, lyrebirdName = "tor.exe", "lyrebird.exe"
	}
	return runtimeFiles{
		tor:      filepath.Join(dir, torName),
		lyrebird: filepath.Join(dir, lyrebirdName),
		assets:   dir,
	}, nil
}

func lyrebirdPath(dir string) string {
	if runtime.GOOS == "android" {
		return filepath.Join(dir, "liblyrebird.so")
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(dir, "lyrebird.exe")
	}
	return filepath.Join(dir, "lyrebird")
}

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
	base, err := dataBaseDir()
	if err != nil {
		return nil, err
	}
	data := folder(base, method)
	if err = os.MkdirAll(data, 0700); err != nil {
		return nil, err
	}
	seedDirectory(base, method)
	rt, err := runtimePaths(base)
	if err != nil {
		return nil, err
	}
	if _, err = os.Stat(rt.tor); err != nil {
		if runtime.GOOS == "android" {
			return nil, fmt.Errorf("Tor files are missing. Reinstall chori to use Tor")
		}
		return nil, fmt.Errorf("Tor runtime missing. Install the Tor bundle in Chori's tor folder")
	}
	c, err := launchWith(ctx, rt, data, method)
	if err != nil && method == WebTunnel && ctx.Err() == nil {
		// These bridges did not work. Ask for new ones next time.
		_ = os.Remove(bridgeCachePath(data))
	}
	return c, err
}

func launch(ctx context.Context, path, data, method string) (*Client, error) {
	dir := filepath.Dir(path)
	return launchWith(ctx, runtimeFiles{
		tor:      path,
		lyrebird: lyrebirdPath(dir),
		assets:   dir,
	}, data, method)
}

func launchWith(ctx context.Context, rt runtimeFiles, data, method string) (*Client, error) {
	var config string
	var helper *transport
	var err error
	if method != Direct {
		lines, err := bridgeLines(ctx, rt.assets, rt.lyrebird, data, method)
		if err != nil {
			return nil, err
		}
		helper, err = startTransportExe(ctx, rt.lyrebird, data, method)
		if err != nil {
			return nil, err
		}
		config = bridgeConfig(method, helper.endpoint, lines)
	}
	cmd := exec.Command(rt.tor,
		"-f", "-",
		"--DataDirectory", data,
		"--SocksPort", "127.0.0.1:auto IsolateSOCKSAuth",
		"--ControlPort", "127.0.0.1:auto", "--CookieAuthentication", "1",
		"--GeoIPFile", filepath.Join(rt.assets, "geoip"),
		"--GeoIPv6File", filepath.Join(rt.assets, "geoip6"),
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
