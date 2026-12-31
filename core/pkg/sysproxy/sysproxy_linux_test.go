//go:build linux && !android

package sysproxy

import (
	"errors"
	"maps"
	"path/filepath"
	"strings"
	"testing"
)

// fakeDesktop stands in for the tools of GNOME or KDE.
type fakeDesktop struct {
	tools  []string
	values map[string]string
	broken string // the key that cannot be set
}

func (f *fakeDesktop) manager(memory string) *linuxManager {
	return &linuxManager{
		memory: memory,
		find: func(name string) bool {
			for _, tool := range f.tools {
				if tool == name {
					return true
				}
			}
			return false
		},
		run: func(name string, args ...string) (string, error) {
			key, value, write := "", "", false
			if name == "gsettings" {
				key = args[1] + " " + args[2]
				if write = args[0] == "set"; write {
					value = args[3]
				}
			} else {
				key = args[5]
				if write = strings.HasPrefix(name, "kwrite"); write {
					value = args[6]
				}
			}
			if !write {
				return f.values[key], nil
			}
			if key == f.broken {
				return "", errors.New("no such key")
			}
			f.values[key] = value
			return "", nil
		},
	}
}

var userProxies = map[string]fakeDesktop{
	"GNOME": {tools: []string{"gsettings"}, values: map[string]string{
		"org.gnome.system.proxy mode":      "'manual'",
		"org.gnome.system.proxy.http host": "'proxy.corp'", "org.gnome.system.proxy.http port": "2020",
		"org.gnome.system.proxy.https host": "'proxy.corp'", "org.gnome.system.proxy.https port": "8443",
		"org.gnome.system.proxy.socks host": "''", "org.gnome.system.proxy.socks port": "0",
	}},
	"KDE": {tools: []string{"kreadconfig6", "kwriteconfig6"}, values: map[string]string{
		"ProxyType": "1", "httpProxy": "http://proxy.corp:2020", "httpsProxy": "http://proxy.corp:8443", "socksProxy": "",
	}},
}

func TestTheUsersProxyComesBack(t *testing.T) {
	for name, desk := range userProxies {
		user := maps.Clone(desk.values)
		memory := filepath.Join(t.TempDir(), "chori", "proxy.json")
		m := desk.manager(memory)
		for _, port := range []int{2020, 2021} {
			if err := m.Set(port, port); err != nil {
				t.Fatal(err)
			}
			if maps.Equal(desk.values, user) {
				t.Fatalf("%s: the proxy was not set", name)
			}
		}
		// Another process, as after a crash.
		m = desk.manager(memory)
		for range 2 {
			if err := m.ReconcileStartup(false, 2020); err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(desk.values, user) {
				t.Errorf("%s: left %v", name, desk.values)
			}
		}
	}
}

func TestAnotherProxyIsLeftAlone(t *testing.T) {
	for name, key := range map[string]string{"GNOME": "org.gnome.system.proxy.http port", "KDE": "httpProxy"} {
		desk := userProxies[name]
		desk.values = maps.Clone(desk.values)
		m := desk.manager(filepath.Join(t.TempDir(), "proxy.json"))
		if err := m.Set(2020, 2020); err != nil {
			t.Fatal(err)
		}
		desk.values[key] = "something else"
		want := maps.Clone(desk.values)
		if err := m.ReconcileStartup(false, 2020); err != nil || !maps.Equal(desk.values, want) {
			t.Errorf("%s: %v, left %v", name, err, desk.values)
		}
	}
}

func TestAnOldLeftoverIsTurnedOff(t *testing.T) {
	for name, key := range map[string]string{"GNOME": "org.gnome.system.proxy mode", "KDE": "ProxyType"} {
		off := map[string]string{"GNOME": "'none'", "KDE": "0"}[name]
		desk := userProxies[name]
		desk.values = maps.Clone(desk.values)
		if err := desk.manager(filepath.Join(t.TempDir(), "old.json")).Set(2020, 2020); err != nil {
			t.Fatal(err)
		}
		left := maps.Clone(desk.values)
		m := desk.manager(filepath.Join(t.TempDir(), "new.json"))
		if err := m.ReconcileStartup(false, 2020); err != nil || desk.values[key] != off {
			t.Errorf("%s: %v, still %q", name, err, desk.values[key])
		}
		maps.Copy(desk.values, left)
		if err := errors.Join(m.Set(2020, 2020), m.Clear()); err != nil || desk.values[key] != off {
			t.Errorf("%s: the leftover was taken for the user's proxy: %v, %q", name, err, desk.values[key])
		}
	}
}

func TestAHalfSetProxyIsUndone(t *testing.T) {
	desk := userProxies["GNOME"]
	desk.values = maps.Clone(desk.values)
	desk.broken = "org.gnome.system.proxy.socks host"
	user := maps.Clone(desk.values)
	if err := desk.manager(filepath.Join(t.TempDir(), "proxy.json")).Set(2020, 2020); err == nil {
		t.Fatal("no error")
	}
	desk.broken = ""
	if !maps.Equal(desk.values, user) {
		t.Errorf("left %v", desk.values)
	}
}
