package portproc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
)

// App is an installed app that may be closed.
type App struct {
	Label, Path string
	Icon        string // where its icon is, "" for in the program
	Loose       bool   // the label may describe something else than the program
	ID          string // what the launch history calls it
	Used        bool   // only the launch history knows it
	System      bool   // comes with the desktop, set on Linux
	onlyFlags   bool   // started without a file or a name, set on Linux
}

// SavedAppsFile is the name of the file that keeps the installed apps.
const SavedAppsFile = "installed-apps.json"

// SavedApps reads that file, and does not look for apps itself.
func SavedApps(memory string) []App {
	var apps []App
	if data, err := os.ReadFile(memory); err == nil {
		_ = json.Unmarshal(data, &apps)
	}
	return apps
}

// ListApps returns the running programs and the installed apps in the order of
// sortByUse, without Chori itself. It adds the programs at the known paths if
// they still exist, and keeps the installed apps in the memory file.
func ListApps(known []string, memory string) ([]model.RunningProcess, error) {
	apps := slices.Clone(lately.list(memory))
	procs, err := Running()
	if err != nil {
		return nil, err
	}
	uses := launchHistory()
	apps = append(apps, usedPrograms(uses, apps)...)
	for _, path := range known {
		if onDisk(path) {
			apps = append(apps, App{Path: path})
		}
	}
	self, _ := os.Executable()
	procs = slices.DeleteFunc(procs, func(p Process) bool { return isChori(p.Name, p.Path, self) })
	apps = slices.DeleteFunc(apps, func(a App) bool { return isChori(filepath.Base(a.Path), a.Path, self) })
	list := groupByName(procs, apps)
	sortByUse(list, procs, apps, uses, withWindow(), systemPrograms(apps))
	return list, nil
}

// isChori reports whether a program is Chori, also another copy of it, or one
// that comes with the running copy, such as its Tor.
func isChori(name, path, self string) bool {
	switch strings.TrimSuffix(strings.ToLower(name), ".exe") {
	case "chori", "chori-core":
		return true
	}
	home := filepath.Dir(self)
	return path != "" && !sharedFolder(home) && strings.HasPrefix(pathKey(path), pathKey(home)+"/")
}

// installedList looks for apps in the background. Windows needs a second for
// that, but half a minute when the computer is busy.
type installedList struct {
	look func() []App
	wait time.Duration // for a new list when there is an old one

	mu     sync.Mutex
	loaded bool
	apps   []App
	at     time.Time
	done   chan struct{} // closed when the current look ends
}

var lately = installedList{look: installed, wait: 2 * time.Second}

func (l *installedList) list(memory string) []App {
	l.mu.Lock()
	if !l.loaded {
		l.loaded, l.apps = true, SavedApps(memory)
	}
	if l.done == nil && (l.at.IsZero() || time.Since(l.at) > 20*time.Second) {
		l.done = make(chan struct{})
		go l.refresh(memory)
	}
	done, wait := l.done, l.wait
	if len(l.apps) == 0 {
		wait = 30 * time.Second
	}
	l.mu.Unlock()

	if done != nil {
		select {
		case <-done:
		case <-time.After(wait):
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	var apps []App
	for _, app := range l.apps {
		if onDisk(app.Path) {
			apps = append(apps, app)
		}
	}
	return apps
}

func (l *installedList) refresh(memory string) {
	apps := l.look()
	if len(apps) > 0 {
		if data, err := json.Marshal(apps); err == nil {
			_ = os.WriteFile(memory, data, 0o600)
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(apps) > 0 {
		l.apps = apps
	}
	l.at = time.Now()
	close(l.done)
	l.done = nil
}
