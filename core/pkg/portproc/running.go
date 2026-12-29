package portproc

import (
	"maps"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"

	"github.com/choriconnect/chori-core/pkg/model"
)

// Process is a running program. Path is empty when the system keeps it secret.
type Process struct {
	PID, Parent int
	Name, Path  string
}

// ListRunningProcesses returns unique running desktop processes sorted by name
// for per-app VPN routing selection.
func ListRunningProcesses() ([]model.RunningProcess, error) {
	procs, err := Running()
	if err != nil {
		return nil, err
	}
	return groupByName(procs, nil), nil
}

func groupByName(procs []Process, apps []App) []model.RunningProcess {
	byName := map[string]*model.RunningProcess{}
	byID := make(map[int]Process, len(procs))
	inFolder := map[string][]Process{}
	for _, p := range procs {
		byID[p.PID] = p
		app := byName[strings.ToLower(p.Name)]
		if app == nil {
			app = &model.RunningProcess{Name: p.Name}
			byName[strings.ToLower(p.Name)] = app
		}
		app.Count++
		if app.ExePath == "" {
			app.ExePath = filepath.ToSlash(p.Path)
		}
		if p.Path != "" {
			folder := pathKey(homeOf(p.Path))
			inFolder[folder] = append(inFolder[folder], p)
		}
	}
	isInstalled, isUsed, isKnown := map[string]bool{}, map[string]bool{}, map[string]bool{}
	labels := map[string]map[string][]App{} // by name, then by path
	for _, a := range apps {
		// A closed app is a process without an ID.
		p := Process{Name: filepath.Base(a.Path), Path: a.Path}
		name, path := strings.ToLower(p.Name), pathKey(p.Path)
		if byName[name] == nil {
			byName[name] = &model.RunningProcess{Name: p.Name}
		}
		if app := byName[name]; app.ExePath == "" {
			app.ExePath = filepath.ToSlash(p.Path)
		}
		if byName[name].Icon == "" {
			byName[name].Icon = a.Icon
		}
		if labels[name] == nil {
			labels[name] = map[string][]App{}
		}
		if labels[name][path] == nil {
			procs = append(procs, p)
			folder := pathKey(homeOf(p.Path))
			inFolder[folder] = append(inFolder[folder], p)
		}
		labels[name][path] = append(labels[name][path], a)
		switch {
		case a.Label != "":
			isInstalled[path] = true
		case a.Used:
			isUsed[path] = true
		default:
			isKnown[path] = true
		}
	}
	for name, places := range labels {
		byName[name].Label = labelFor(name, places)
	}

	started := func(p, app Process) bool {
		if p.PID == 0 {
			// A closed program that is not installed is known because an app started it before.
			path, owner := pathKey(p.Path), pathKey(app.Path)
			return isKnown[path] && !isInstalled[path] && (isInstalled[owner] || isUsed[owner])
		}
		return app.PID != 0 && StartedBy(byID, p, func(q Process) bool { return q.PID == app.PID })
	}
	helpers := map[string]map[string]bool{}
	for _, p := range procs {
		if p.Path == "" {
			continue
		}
		name := strings.ToLower(p.Name)
		for i, folder := range AppFolders(p.Path) {
			for _, app := range inFolder[pathKey(folder)] {
				owner := strings.ToLower(app.Name)
				if owner == name || helpers[owner][name] {
					continue
				}
				if i == 0 && !started(p, app) && (!isMain(app.Path) || isMain(p.Path)) {
					continue
				}
				if helpers[owner] == nil {
					helpers[owner] = map[string]bool{}
				}
				helpers[owner][name] = true
			}
		}
	}

	out := make([]model.RunningProcess, 0, len(byName))
	for name, app := range byName {
		full := *app
		for helper := range helpers[name] {
			full.Helpers = append(full.Helpers, *byName[helper])
		}
		sortByName(full.Helpers)
		out = append(out, full)
	}
	sortByName(out)
	return out
}

// labelFor names every app that a selection of this file name covers, such as
// "Firefox, Tor Browser".
func labelFor(name string, places map[string][]App) string {
	plain := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return unicode.ToLower(r)
			}
			return -1
		}, s)
	}
	file := plain(strings.TrimSuffix(name, ".exe"))
	alike := func(a App) bool {
		label := plain(a.Label)
		return label != "" && (strings.Contains(label, file) || strings.Contains(file, label))
	}
	var all []string
	for _, path := range slices.Sorted(maps.Keys(places)) {
		best := ""
		sure := false
		for _, a := range places[path] {
			if a.Label == "" || a.Loose && !alike(a) {
				continue
			}
			if best == "" || alike(a) && !sure {
				best, sure = a.Label, alike(a)
			}
		}
		if best != "" && !slices.Contains(all, best) {
			all = append(all, best)
		}
	}
	return strings.Join(all, ", ")
}

func sortByName(list []model.RunningProcess) {
	slices.SortFunc(list, func(a, b model.RunningProcess) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
}

// AppFolders lists the folders whose apps may bring along the program at path,
// its own folder first. An app owns every program in the folders below it, but
// one next to it only if StartedBy says so: all of Office shares a folder.
func AppFolders(path string) []string {
	var folders []string
	for dir := homeOf(path); !sharedFolder(dir); dir = filepath.Dir(dir) {
		// Steam keeps its games inside its own folder.
		if strings.EqualFold(filepath.Base(dir), "steamapps") {
			break
		}
		folders = append(folders, dir)
	}
	return folders
}

// homeOf is the folder of a program: on macOS the app bundle that has it.
func homeOf(path string) string {
	if runtime.GOOS == "darwin" {
		if i := strings.Index(path, ".app/Contents/"); i >= 0 {
			return path[:i+len(".app")]
		}
	}
	return filepath.Dir(path)
}

// isMain reports whether path is the program that an app bundle starts with.
// It brings along the other programs in the bundle.
func isMain(path string) bool {
	return runtime.GOOS == "darwin" && filepath.Dir(path) == filepath.Join(homeOf(path), "Contents/MacOS")
}

// StartedBy reports whether a process that fits started p, directly or not.
func StartedBy(byID map[int]Process, p Process, fits func(Process) bool) bool {
	// The limit ends loops, which reused process IDs can form.
	for range 32 {
		parent, ok := byID[p.Parent]
		if !ok {
			return false
		}
		if fits(parent) {
			return true
		}
		p = parent
	}
	return false
}

// pathKey makes two spellings of a path equal.
func pathKey(path string) string {
	path = strings.TrimPrefix(filepath.ToSlash(path), "//?/")
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return path
}

// sharedFolder reports whether unrelated programs live in dir.
func sharedFolder(dir string) bool {
	if dir == "." || filepath.Dir(dir) == dir {
		return true
	}
	d := pathKey(dir)
	above, name := "", d
	if i := strings.LastIndexByte(d, '/'); i >= 0 {
		above, name = d[:i], d[i+1:]
	}
	switch strings.ToLower(name) {
	case "desktop", "downloads", "documents", "temp", "tmp":
		return true
	}
	if runtime.GOOS != "windows" {
		return slices.Contains([]string{
			"/bin", "/sbin", "/lib", "/lib64", "/opt", "/home", "/root", "/snap", "/snap/bin", "/usr", "/usr/bin", "/usr/sbin",
			"/usr/lib", "/usr/lib64", "/usr/libexec", "/usr/games", "/usr/share", "/usr/local", "/usr/local/bin", "/usr/local/lib",
			"/usr/local/sbin",
			"/Applications", "/Applications/Utilities", "/Library", "/System", "/Users", "/opt/homebrew", "/opt/homebrew/bin",
		}, d) || above == "/home" || above == "/Users" || name == "Applications" || name == "Library" ||
			strings.HasPrefix(d, "/System/") || strings.HasSuffix(d, "/.local/bin")
	}
	if len(d) < 2 || d[1] != ':' {
		return false
	}
	switch rest := d[2:]; rest {
	case "", "/windows", "/program files", "/program files (x86)", "/program files/windowsapps", "/programdata", "/users":
		return true
	default:
		if strings.HasPrefix(rest, "/windows/") || above == d[:2]+"/users" {
			return true
		}
	}
	for _, end := range []string{"/appdata", "/appdata/local", "/appdata/locallow", "/appdata/roaming", "/appdata/local/programs"} {
		if strings.HasSuffix(d, end) {
			return true
		}
	}
	return false
}
