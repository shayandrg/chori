//go:build linux && !android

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

	"github.com/choriconnect/chori-core/pkg/geodata"
)

type linuxManager struct {
	mu     sync.Mutex
	loaded bool
	saved  *savedProxy
	memory string // a file, so that a crash does not lose the user's proxy

	run  func(name string, args ...string) (string, error)
	find func(name string) bool
}

// savedProxy is what the desktops used before chori, as their tools print it.
type savedProxy struct {
	Port  int               `json:"port"` // of chori's proxy
	GNOME map[string]string `json:"gnome,omitempty"`
	KDE   map[string]string `json:"kde,omitempty"`
}

// command gives a desktop tool a time limit. It can hang without a session bus.
func command(name string, args ...string) *exec.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	time.AfterFunc(2*time.Second, cancel)
	return cmd
}

func New() Manager {
	return &linuxManager{
		memory: filepath.Join(filepath.Dir(geodata.DefaultDataDir()), "system-proxy.json"),
		run: func(name string, args ...string) (string, error) {
			out, err := command(name, args...).Output()
			return strings.TrimSpace(string(out)), err
		},
		find: func(name string) bool {
			_, err := exec.LookPath(name)
			return err == nil
		},
	}
}

// desktop reads and writes the proxy of one desktop. The last key turns it on.
type desktop struct {
	keys  []string
	read  func(key string) (string, error)
	write func(key, value string) error
	ours  func(values map[string]string, port int) bool
	set   func(httpPort, socksPort int) map[string]string
	off   string
}

func (m *linuxManager) gnome() *desktop {
	if !m.find("gsettings") {
		return nil
	}
	const schema = "org.gnome.system.proxy"
	return &desktop{
		keys: []string{
			schema + ".http host", schema + ".http port", schema + ".https host", schema + ".https port",
			schema + ".socks host", schema + ".socks port", schema + " mode",
		},
		read: func(key string) (string, error) {
			schema, name, _ := strings.Cut(key, " ")
			return m.run("gsettings", "get", schema, name)
		},
		write: func(key, value string) error {
			schema, name, _ := strings.Cut(key, " ")
			_, err := m.run("gsettings", "set", schema, name, value)
			return err
		},
		ours: func(v map[string]string, port int) bool {
			return v[schema+" mode"] == "'manual'" && v[schema+".http host"] == "'127.0.0.1'" && v[schema+".http port"] == strconv.Itoa(port)
		},
		set: func(httpPort, socksPort int) map[string]string {
			const host = "'127.0.0.1'"
			web, socks := strconv.Itoa(httpPort), strconv.Itoa(socksPort)
			return map[string]string{
				schema + ".http host": host, schema + ".http port": web, schema + ".https host": host, schema + ".https port": web,
				schema + ".socks host": host, schema + ".socks port": socks, schema + " mode": "'manual'",
			}
		},
		off: "'none'",
	}
}

func (m *linuxManager) kde() *desktop {
	for _, version := range []string{"6", "5"} {
		reader, writer := "kreadconfig"+version, "kwriteconfig"+version
		if !m.find(reader) || !m.find(writer) {
			continue
		}
		args := func(key string) []string {
			return []string{"--file", "kioslaverc", "--group", "Proxy Settings", "--key", key}
		}
		return &desktop{
			keys: []string{"httpProxy", "httpsProxy", "socksProxy", "ProxyType"},
			read: func(key string) (string, error) { return m.run(reader, args(key)...) },
			write: func(key, value string) error {
				if key == "ProxyType" && value == "" {
					value = "0"
				}
				_, err := m.run(writer, append(args(key), value)...)
				return err
			},
			ours: func(v map[string]string, port int) bool {
				return v["ProxyType"] == "1" && v["httpProxy"] == fmt.Sprintf("http://127.0.0.1:%d", port)
			},
			set: func(httpPort, socksPort int) map[string]string {
				web := fmt.Sprintf("http://127.0.0.1:%d", httpPort)
				return map[string]string{
					"httpProxy": web, "httpsProxy": web, "socksProxy": fmt.Sprintf("socks://127.0.0.1:%d", socksPort), "ProxyType": "1",
				}
			},
			off: "0",
		}
	}
	return nil
}

func (d *desktop) values() (map[string]string, error) {
	values := map[string]string{}
	for _, key := range d.keys {
		value, err := d.read(key)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", key, err)
		}
		values[key] = value
	}
	return values, nil
}

func (d *desktop) apply(values map[string]string) error {
	for _, key := range d.keys {
		if value, ok := values[key]; ok {
			if err := d.write(key, value); err != nil {
				return fmt.Errorf("set %s: %w", key, err)
			}
		}
	}
	return nil
}

func (d *desktop) turnOff() error { return d.write(d.keys[len(d.keys)-1], d.off) }

// before returns what Clear should put back, given the current values and what
// an earlier Set saved.
func (d *desktop) before(cur, saved map[string]string, savedPort, port int) map[string]string {
	switch {
	case saved != nil && d.ours(cur, savedPort):
		return saved
	case d.ours(cur, port): // a crash left it
		return map[string]string{d.keys[len(d.keys)-1]: d.off}
	}
	return cur
}

func (m *linuxManager) loadLocked() {
	if m.loaded {
		return
	}
	m.loaded = true
	if data, err := os.ReadFile(m.memory); err == nil {
		var saved savedProxy
		if json.Unmarshal(data, &saved) == nil && saved.Port > 0 {
			m.saved = &saved
		}
	}
}

func (m *linuxManager) rememberLocked(saved *savedProxy) {
	m.loaded, m.saved = true, saved
	if saved == nil {
		_ = os.Remove(m.memory)
		return
	}
	if data, err := json.Marshal(saved); err == nil && os.MkdirAll(filepath.Dir(m.memory), 0o755) == nil {
		_ = os.WriteFile(m.memory, data, 0o600)
	}
}

func (m *linuxManager) Set(httpPort, socksPort int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadLocked()

	old, saved := m.saved, &savedProxy{Port: httpPort}
	if old == nil {
		old = &savedProxy{}
	}
	gnome, kde := m.gnome(), m.kde()
	if gnome != nil {
		cur, err := gnome.values()
		switch {
		case err == nil:
			saved.GNOME = gnome.before(cur, old.GNOME, old.Port, httpPort)
		case kde == nil:
			return err
		default:
			gnome = nil // KDE without GNOME's settings
		}
	}
	if kde != nil {
		if cur, err := kde.values(); err == nil {
			saved.KDE = kde.before(cur, old.KDE, old.Port, httpPort)
		} else {
			kde = nil
		}
	}
	if gnome == nil && kde == nil {
		return nil
	}
	m.rememberLocked(saved)
	if gnome != nil {
		if err := gnome.apply(gnome.set(httpPort, socksPort)); err != nil {
			_ = gnome.apply(saved.GNOME)
			return err
		}
	}
	if kde != nil {
		_ = kde.apply(kde.set(httpPort, socksPort))
	}
	return nil
}

func (m *linuxManager) DisableForVPN() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, err := exec.LookPath("gsettings"); err == nil {
		const schema = "org.gnome.system.proxy"
		read := func() (string, error) {
			out, err := command("gsettings", "get", schema, "mode").Output()
			return strings.Trim(strings.TrimSpace(string(out)), "'"), err
		}
		mode, err := read()
		if err != nil {
			return fmt.Errorf("read GNOME proxy: %w", err)
		}
		if mode != "none" {
			if err := command("gsettings", "set", schema, "mode", "none").Run(); err != nil {
				return err
			}
			if mode, err := read(); err != nil || mode != "none" {
				return fmt.Errorf("could not disable GNOME proxy")
			}
		}
	}
	if reader, err := findKDEReader(); err == nil {
		args := []string{"--file", "kioslaverc", "--group", "Proxy Settings", "--key", "ProxyType"}
		out, err := command(reader, args...).Output()
		if err != nil {
			return fmt.Errorf("read KDE proxy: %w", err)
		}
		if mode := strings.TrimSpace(string(out)); mode != "" && mode != "0" {
			writer, err := findKDEWriter()
			if err != nil {
				return err
			}
			if err := command(writer, append(args, "0")...).Run(); err != nil {
				return err
			}
		}
	}
	m.rememberLocked(nil)
	return nil
}

// Clear puts the user's own proxy back, unless something else changed chori's.
func (m *linuxManager) Clear() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadLocked()
	if m.saved == nil {
		return nil
	}
	restore := func(d *desktop, before map[string]string) error {
		if d == nil || before == nil {
			return nil
		}
		cur, err := d.values()
		if err != nil || !d.ours(cur, m.saved.Port) {
			return err
		}
		return d.apply(before)
	}
	if err := errors.Join(restore(m.gnome(), m.saved.GNOME), restore(m.kde(), m.saved.KDE)); err != nil {
		return err
	}
	m.rememberLocked(nil)
	return nil
}

func (m *linuxManager) ReconcileStartup(expectSystemProxy bool, proxyPort int) error {
	if expectSystemProxy {
		if proxyPort < 1 || proxyPort > 65535 {
			proxyPort = 2020
		}
		return m.Set(proxyPort, proxyPort)
	}

	if err := m.Clear(); err != nil {
		return err
	}
	// An older version left no note about its proxy.
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range []*desktop{m.gnome(), m.kde()} {
		if d == nil {
			continue
		}
		if cur, err := d.values(); err == nil && d.ours(cur, proxyPort) {
			_ = d.turnOff()
		}
	}
	return nil
}

func (m *linuxManager) SystemProxyForURL(targetURL *url.URL) *url.URL {
	return envProxyForURL(targetURL)
}

func findKDEWriter() (string, error) {
	if p, err := exec.LookPath("kwriteconfig6"); err == nil {
		return p, nil
	}
	return exec.LookPath("kwriteconfig5")
}

func findKDEReader() (string, error) {
	if p, err := exec.LookPath("kreadconfig6"); err == nil {
		return p, nil
	}
	return exec.LookPath("kreadconfig5")
}
