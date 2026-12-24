package portproc

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/choriconnect/chori-core/pkg/model"
)

// use is an entry in the system's launch history.
type use struct {
	ID string // a path, or the App.ID, in lower case
	At int64  // Unix time, 0 when only the use itself is known
}

func (u use) isPath() bool { return strings.ContainsAny(u.ID, `/\`) }

// usedPrograms finds the apps that no list of installed apps has, such as
// portable ones and games.
func usedPrograms(uses []use, installed []App) []App {
	have := map[string]bool{}
	for _, a := range installed {
		have[strings.ToLower(filepath.Base(a.Path))] = true
	}
	var apps []App
	for _, u := range uses {
		if !u.isPath() || have[strings.ToLower(filepath.Base(u.ID))] || isInstaller(u.ID) || !onDisk(u.ID) {
			continue
		}
		apps = append(apps, App{Path: properCase(u.ID), Used: true})
	}
	return apps
}

func isInstaller(path string) bool {
	path = pathKey(path)
	if inWindows(path) || sharedFolder(filepath.Dir(path)) {
		return true
	}
	path = strings.ToLower(path)
	return slices.ContainsFunc([]string{"/temp/", "/microsoft/windowsapps/", "setup", "set-up", "install", "updat", "unins"}, func(part string) bool {
		return strings.Contains(path, part)
	})
}

func inWindows(path string) bool {
	path = pathKey(path)
	return len(path) > 2 && strings.HasPrefix(path[2:], "/windows/")
}

// sortByUse puts the open apps first, then those the user started last, then
// the other apps. What comes with the system follows in the same order, and the
// programs in the background at the end. It also sets their groups, if there is
// a check for the system's programs.
func sortByUse(list []model.RunningProcess, procs []Process, apps []App, uses []use, windows map[int]bool, ofSystem func(path string) bool) {
	last, lastByID := map[string]int64{}, map[string]int64{}
	for _, u := range uses {
		if u.isPath() {
			name := filepath.Base(u.ID)
			last[name] = max(last[name], u.At)
		} else {
			lastByID[u.ID] = max(lastByID[u.ID], u.At)
		}
	}
	isApp := map[string]bool{}
	others := map[string]bool{} // names that a program outside of the system has
	for _, a := range apps {
		name := strings.ToLower(filepath.Base(a.Path))
		last[name] = max(last[name], lastByID[strings.ToLower(a.ID)])
		isApp[name] = isApp[name] || a.Label != "" || a.Used
		others[name] = others[name] || ofSystem == nil || !ofSystem(a.Path)
	}
	open := map[string]bool{}
	for _, p := range procs {
		name := strings.ToLower(p.Name)
		if windows[p.PID] {
			open[name] = true
		}
		others[name] = others[name] || ofSystem == nil || !ofSystem(p.Path) || p.Path == "" && windows[p.PID]
	}
	isOpen := func(p model.RunningProcess) bool { return open[strings.ToLower(p.Name)] }
	const (
		system     = 4
		background = 2 * system
	)
	ownRank := func(p model.RunningProcess) int {
		name := strings.ToLower(p.Name)
		switch {
		case isOpen(p), p.Count > 0 && slices.ContainsFunc(p.Helpers, isOpen): // Steam's window belongs to a helper
			return 0
		case p.Count > 0 && isApp[name] && !inWindows(p.ExePath):
			return 1 // in the tray
		case isApp[name] && last[name] > 0:
			return 2
		case isApp[name]:
			return 3
		case p.ExePath != "":
			return background
		}
		return background + 1
	}
	rank := func(p model.RunningProcess) int {
		r := ownRank(p)
		if r < system && !others[strings.ToLower(p.Name)] {
			r += system
		}
		return r
	}
	for i := range list {
		switch r := rank(list[i]); {
		case ofSystem == nil:
		case r >= background:
			list[i].Group = model.AppBackground
		case r >= system:
			list[i].Group = model.AppSystem
		case r <= 1:
			list[i].Group = model.AppOpen
		case r == 2:
			list[i].Group = model.AppRecent
		}
	}
	shown := func(p model.RunningProcess) string {
		if p.Label != "" {
			return strings.ToLower(p.Label)
		}
		return strings.ToLower(p.Name)
	}
	slices.SortStableFunc(list, func(a, b model.RunningProcess) int {
		ra, rb := rank(a), rank(b)
		if ra != rb {
			return ra - rb
		}
		if ra < background && ra%system <= 2 {
			if ta, tb := last[strings.ToLower(a.Name)], last[strings.ToLower(b.Name)]; ta != tb {
				if ta > tb {
					return -1
				}
				return 1
			}
		}
		return strings.Compare(shown(a), shown(b))
	})
}
