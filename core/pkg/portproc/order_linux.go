//go:build linux && !android

package portproc

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
)

// launchHistory reads what GNOME keeps to order its own app list.
func launchHistory() []use {
	home, _ := os.UserHomeDir()
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		base = filepath.Join(home, ".local/share")
	}
	data, err := os.ReadFile(filepath.Join(base, "gnome-shell/application_state"))
	if err != nil {
		return nil
	}
	return gnomeHistory(data)
}

func gnomeHistory(data []byte) []use {
	var state struct {
		Apps []struct {
			ID   string `xml:"id,attr"`
			Seen int64  `xml:"last-seen,attr"`
		} `xml:"context>application"`
	}
	if xml.Unmarshal(data, &state) != nil {
		return nil
	}
	var uses []use
	for _, app := range state.Apps {
		uses = append(uses, use{ID: strings.ToLower(app.ID), At: app.Seen})
	}
	return uses
}

// withWindow knows nothing, as Wayland keeps the windows of apps secret.
func withWindow() map[int]bool { return nil }

func systemPrograms(apps []App) func(path string) bool {
	own, system := map[string]bool{}, map[string]bool{}
	for _, app := range apps {
		if app.System {
			system[app.Path] = true
		} else {
			own[app.Path] = true
		}
	}
	return func(path string) bool {
		if own[path] || system[path] {
			return !own[path]
		}
		return strings.HasPrefix(path, "/usr/") && !strings.HasPrefix(path, "/usr/local/")
	}
}

func properCase(path string) string { return path }
