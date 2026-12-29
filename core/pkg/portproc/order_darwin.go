package portproc

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// launchHistory asks Spotlight when the user last opened each app.
func launchHistory() []use {
	apps := appBundles()
	if len(apps) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	args := append([]string{"-raw", "-nullMarker", "", "-name", "kMDItemLastUsedDate"}, apps...)
	out, err := exec.CommandContext(ctx, "/usr/bin/mdls", args...).Output()
	if err != nil {
		return nil
	}
	return spotlightHistory(apps, string(out))
}

func appBundles() []string {
	lately.mu.Lock()
	defer lately.mu.Unlock()
	var bundles []string
	for _, app := range lately.apps {
		if app.Icon != "" {
			bundles = append(bundles, app.Icon)
		}
	}
	return bundles
}

// spotlightHistory pairs the apps with their dates, which mdls separates with
// zero bytes.
func spotlightHistory(apps []string, out string) []use {
	dates := strings.Split(out, "\x00")
	var uses []use
	for i, app := range apps[:min(len(apps), len(dates))] {
		if at, err := time.Parse("2006-01-02 15:04:05 -0700", strings.TrimSpace(dates[i])); err == nil {
			uses = append(uses, use{ID: strings.ToLower(app[strings.LastIndexByte(app, '/')+1:]), At: at.Unix()})
		}
	}
	return uses
}

// withWindow knows nothing, as macOS shows the windows of other apps only with
// a permission for screen recording.
func withWindow() map[int]bool { return nil }

func systemPrograms(apps []App) func(path string) bool {
	own := map[string]bool{}
	for _, app := range apps {
		if !app.System {
			own[app.Path] = true
		}
	}
	return func(path string) bool {
		if own[path] || strings.Contains(path, "/Cryptexes/App/") { // Safari
			return false
		}
		for _, folder := range []string{"/System/", "/usr/", "/bin/", "/sbin/", "/Library/Apple/"} {
			if strings.HasPrefix(path, folder) {
				return !strings.HasPrefix(path, "/usr/local/")
			}
		}
		return false
	}
}

func properCase(path string) string { return path }
