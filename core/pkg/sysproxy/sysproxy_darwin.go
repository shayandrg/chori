package sysproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// proxyKind has the words that networksetup uses for a setting.
type proxyKind struct{ name, get, set, state string }

var (
	webProxy    = proxyKind{"web", "-getwebproxy", "-setwebproxy", "-setwebproxystate"}
	secureProxy = proxyKind{"secure", "-getsecurewebproxy", "-setsecurewebproxy", "-setsecurewebproxystate"}
	socksProxy  = proxyKind{"socks", "-getsocksfirewallproxy", "-setsocksfirewallproxy", "-setsocksfirewallproxystate"}
	scriptProxy = proxyKind{"script", "-getautoproxyurl", "-setautoproxyurl", "-setautoproxystate"}

	allProxies = []proxyKind{webProxy, secureProxy, socksProxy, scriptProxy}
)

// ownership is on disk while chori's proxy is set, so a crash loses nothing.
type ownership struct {
	Port   int                            `json:"port"`
	Before map[string]map[string]macProxy `json:"before"` // by service, then by kind
}

type darwinManager struct {
	mu   sync.Mutex
	file string
	port int

	shown   string // what scutil said last
	shownAt time.Time
}

func New() Manager {
	home, _ := os.UserHomeDir()
	folder := os.Getenv("CHORI_DATA_DIR")
	if folder == "" {
		folder = filepath.Join(home, "Library", "Application Support", "ChoriConnect")
	}
	return &darwinManager{file: filepath.Join(folder, "system-proxy.json")}
}

func systemTool(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func networksetup(args ...string) (string, error) {
	out, err := systemTool("/usr/sbin/networksetup", args...)
	if err != nil {
		return out, fmt.Errorf("macOS refused to change its proxy settings: %s", strings.TrimSpace(out))
	}
	return out, nil
}

func (m *darwinManager) services() ([]string, error) {
	out, err := networksetup("-listallnetworkservices")
	return parseServices(out), err
}

func readService(service string) map[string]macProxy {
	found := map[string]macProxy{}
	var mu sync.Mutex
	var wait sync.WaitGroup
	for _, kind := range allProxies {
		wait.Go(func() {
			out, err := networksetup(kind.get, service)
			if err != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			found[kind.name] = parseMacProxy(out)
		})
	}
	wait.Wait()
	return found
}

// setProxy also turns the setting on or off.
func setProxy(service string, kind proxyKind, p macProxy) error {
	if p.Server != "" {
		args := []string{kind.set, service, p.Server}
		if kind != scriptProxy {
			args = append(args, strconv.Itoa(p.Port))
		}
		if _, err := networksetup(args...); err != nil {
			return err
		}
	}
	state := "off"
	if p.On {
		state = "on"
	}
	_, err := networksetup(kind.state, service, state)
	return err
}

func (m *darwinManager) owned() ownership {
	var own ownership
	if data, err := os.ReadFile(m.file); err == nil {
		_ = json.Unmarshal(data, &own)
	}
	if own.Before == nil {
		own.Before = map[string]map[string]macProxy{}
	}
	return own
}

// Set covers every network service, as another one takes over when the Mac
// moves from Wi-Fi to a cable.
func (m *darwinManager) Set(httpPort, socksPort int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	services, err := m.services()
	if err != nil {
		return err
	}
	own := m.owned()
	now := map[string]map[string]macProxy{}
	for _, service := range services {
		now[service] = readService(service)
		if _, known := own.Before[service]; !known {
			before := map[string]macProxy{}
			for name, p := range now[service] {
				if !p.isLocal(httpPort) {
					before[name] = p
				}
			}
			own.Before[service] = before
		}
	}
	own.Port = httpPort
	data, err := json.Marshal(own)
	if err != nil {
		return err
	}
	if err := errors.Join(os.MkdirAll(filepath.Dir(m.file), 0o755), os.WriteFile(m.file, data, 0o600)); err != nil {
		return err
	}
	m.port, m.shownAt = httpPort, time.Time{}
	for _, service := range services {
		for _, kind := range []proxyKind{webProxy, secureProxy, socksProxy} {
			port := httpPort
			if kind == socksProxy {
				port = socksPort
			}
			if now[service][kind.name].isLocal(port) {
				continue
			}
			if err := setProxy(service, kind, macProxy{On: true, Server: "127.0.0.1", Port: port}); err != nil {
				return err
			}
		}
		// A proxy script would win over chori's proxy.
		if now[service][scriptProxy.name].On {
			if err := setProxy(service, scriptProxy, macProxy{}); err != nil {
				return err
			}
		}
	}
	return nil
}

// Clear puts back what the user had. It leaves alone what the user changed
// since then.
func (m *darwinManager) Clear() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.clearLocked()
}

func (m *darwinManager) clearLocked() error {
	if _, err := os.Stat(m.file); err != nil {
		return nil
	}
	own := m.owned()
	services, err := m.services()
	if err != nil {
		return err
	}
	for _, service := range services {
		before, now := own.Before[service], readService(service)
		ours := false
		for _, kind := range []proxyKind{webProxy, secureProxy, socksProxy} {
			if !now[kind.name].isLocal(own.Port) {
				continue
			}
			ours = true
			err = errors.Join(err, setProxy(service, kind, before[kind.name]))
		}
		if ours && before[scriptProxy.name].On {
			err = errors.Join(err, setProxy(service, scriptProxy, before[scriptProxy.name]))
		}
	}
	m.shownAt = time.Time{}
	if err != nil {
		return err
	}
	m.port = 0
	return os.Remove(m.file)
}

// DisableForVPN turns every proxy off, as apps would send their traffic to it
// instead of the tunnel.
func (m *darwinManager) DisableForVPN() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.clearLocked(); err != nil {
		return err
	}
	return m.turnOff(func(macProxy) bool { return true })
}

func (m *darwinManager) turnOff(unwanted func(macProxy) bool) error {
	services, err := m.services()
	if err != nil {
		return err
	}
	for _, service := range services {
		now := readService(service)
		for _, kind := range allProxies {
			if p := now[kind.name]; p.On && unwanted(p) {
				err = errors.Join(err, setProxy(service, kind, macProxy{}))
			}
		}
	}
	m.shownAt = time.Time{}
	return err
}

func (m *darwinManager) ReconcileStartup(expectSystemProxy bool, proxyPort int) error {
	valid := proxyPort >= 1 && proxyPort <= 65535
	if expectSystemProxy {
		if !valid {
			proxyPort = 2020
		}
		return m.Set(proxyPort, proxyPort)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.clearLocked(); err != nil || !valid {
		return err
	}
	return m.turnOff(func(p macProxy) bool { return p.isLocal(proxyPort) })
}

func (m *darwinManager) SystemProxyForURL(targetURL *url.URL) *url.URL {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shownAt.IsZero() || time.Since(m.shownAt) > 2*time.Second {
		out, err := systemTool("/usr/sbin/scutil", "--proxy")
		if err != nil {
			return envProxyForURL(targetURL)
		}
		m.shown, m.shownAt = out, time.Now()
	}
	if p := macProxyForURL(m.shown, targetURL, m.port); p != nil {
		return p
	}
	return envProxyForURL(targetURL)
}
