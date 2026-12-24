package tun

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/choriconnect/chori-core/pkg/portproc"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// appSet is the user's selection. The user picks names, but the firewall needs
// the path of each program, also of those that an app brings along.
type appSet struct {
	selection []string
	patterns  []string // lower case: "name.exe", `c:\full\path.exe` or `c:\folder\`
	block     func(path string) error
	memory    string // a file, "" to forget

	mu    sync.Mutex
	known map[string]bool // lower-case path -> selected and blocked
	paths []string
	seen  map[uint32]string // process ID -> file name, looked at already
}

func newAppSet(selection []string, memory string, block func(string) error) *appSet {
	a := &appSet{selection: slices.Clone(selection), block: block, memory: memory, known: map[string]bool{}, seen: map[uint32]string{}}
	for _, item := range selection {
		p := strings.TrimSpace(strings.Trim(strings.TrimSpace(item), `"'`))
		if p = strings.ToLower(strings.ReplaceAll(p, "/", `\`)); p == "" {
			continue
		}
		if !strings.Contains(p, `\`) && !strings.HasSuffix(p, ".exe") {
			p += ".exe"
		}
		a.patterns = append(a.patterns, p)
		if folder := strings.HasSuffix(p, `\`); strings.Contains(p, `\`) {
			real := strings.ToLower(realPath(p))
			if folder && !strings.HasSuffix(real, `\`) {
				real += `\`
			}
			if real != p {
				a.patterns = append(a.patterns, real)
			}
		}
	}
	return a
}

// covers reports whether a, nil for every app, was made for this selection.
func (a *appSet) covers(selection *[]string) bool {
	if a == nil || selection == nil {
		return a == nil && selection == nil
	}
	return slices.Equal(a.selection, *selection)
}

func (a *appSet) matches(path string) bool {
	return a.fits(path) || a.fits(realPath(path))
}

func (a *appSet) fits(path string) bool {
	path = strings.ToLower(path)
	name := path[strings.LastIndexByte(path, '\\')+1:]
	return slices.ContainsFunc(a.patterns, func(p string) bool {
		if strings.HasSuffix(p, `\`) {
			return strings.HasPrefix(path, p)
		}
		return p == path || p == name
	})
}

// belongs reports whether the program at path was selected, or comes along with
// an app that was. Once it does, it does for the whole session.
func (a *appSet) belongs(path string) bool {
	a.mu.Lock()
	known := a.known[strings.ToLower(path)]
	a.mu.Unlock()
	return known || a.matches(path) || a.isHelper(path)
}

// isHelper looks on the disk and not only at what runs, so that a helper is
// recognized by its first connection.
func (a *appSet) isHelper(path string) bool {
	path = realPath(path)
	for i, folder := range portproc.AppFolders(path) {
		if a.hasApp(folder) && (i > 0 || a.startedBy(path)) {
			return true
		}
	}
	return false
}

// hasApp reports whether a selected app is in the folder.
func (a *appSet) hasApp(folder string) bool {
	return slices.ContainsFunc(a.patterns, func(p string) bool {
		switch {
		case strings.HasSuffix(p, `\`):
			return false
		case strings.Contains(p, `\`):
			return strings.EqualFold(filepath.Dir(p), folder) && isFile(p)
		}
		return isFile(filepath.Join(folder, p))
	})
}

// startedBy reports whether a selected app in the same folder started path.
func (a *appSet) startedBy(path string) bool {
	procs, err := portproc.Running()
	if err != nil {
		return false
	}
	byID := make(map[int]portproc.Process, len(procs))
	for _, p := range procs {
		byID[p.PID] = p
	}
	folder, name := filepath.Dir(path), filepath.Base(path)
	return slices.ContainsFunc(procs, func(p portproc.Process) bool {
		return strings.EqualFold(p.Name, name) && strings.EqualFold(realPath(p.Path), path) && portproc.StartedBy(byID, p, func(q portproc.Process) bool {
			return a.matches(q.Path) && strings.EqualFold(filepath.Dir(realPath(q.Path)), folder)
		})
	})
}

// Selected implements winvpn.Apps. A program that was not known yet is blocked
// outside the tunnel before its first connection goes through.
func (a *appSet) Selected(path string) (bool, error) {
	if !a.belongs(path) {
		return false, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return true, a.addLocked(path)
}

func (a *appSet) addLocked(path string) error {
	key := strings.ToLower(path)
	if a.known[key] {
		return nil
	}
	if err := a.block(path); err != nil {
		return err
	}
	a.known[key] = true
	a.paths = append(a.paths, path)
	a.rememberLocked()
	return nil
}

// find returns the programs that are known without searching folders.
func (a *appSet) find() []string {
	var found []string
	have := map[string]bool{}
	add := func(path string) {
		key := strings.ToLower(path)
		if !have[key] && a.belongs(path) && isFile(path) {
			have[key] = true
			found = append(found, path)
		}
	}
	for _, p := range a.patterns {
		if strings.Contains(p, `\`) && !strings.HasSuffix(p, `\`) {
			add(p)
		} else if !strings.Contains(p, `\`) {
			for _, path := range installed(p) {
				add(path)
			}
		}
	}
	for _, path := range a.remembered() {
		add(path)
	}
	// An app that was picked while closed is blocked before it ever starts.
	if a.memory != "" {
		for _, app := range portproc.SavedApps(filepath.Join(filepath.Dir(a.memory), portproc.SavedAppsFile)) {
			if a.matches(app.Path) {
				add(app.Path)
			}
		}
	}
	for _, path := range a.started() {
		add(path)
	}
	return found
}

// adopt notes that these programs are blocked.
func (a *appSet) adopt(paths []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, path := range paths {
		if key := strings.ToLower(path); !a.known[key] {
			a.known[key] = true
			a.paths = append(a.paths, path)
		}
	}
	a.rememberLocked()
}

// scan blocks selected programs that started since the last call.
func (a *appSet) scan() {
	for _, path := range a.started() {
		_, _ = a.Selected(path) // the next connection tries again
	}
}

const folderSearch = 20 * time.Second

// searchFolders blocks the programs in selected folders.
func (a *appSet) searchFolders(stop <-chan struct{}) {
	deadline := time.Now().Add(folderSearch)
	searched := map[string]bool{}
	for _, p := range a.patterns {
		if !strings.HasSuffix(p, `\`) {
			continue
		}
		// Both names of a folder are patterns.
		if p = realPath(p); searched[strings.ToLower(p)] {
			continue
		}
		searched[strings.ToLower(p)] = true
		_ = filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
			select {
			case <-stop:
				return fs.SkipAll
			default:
			}
			if time.Now().After(deadline) {
				return fs.SkipAll
			}
			if err == nil && !d.IsDir() && strings.EqualFold(filepath.Ext(path), ".exe") {
				_, _ = a.Selected(path)
			}
			return nil
		})
	}
}

// started returns the paths of processes it has not returned before.
func (a *appSet) started() []string {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	a.mu.Lock()
	before := a.seen
	a.mu.Unlock()

	var paths []string
	now := make(map[uint32]string, len(before))
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		name := windows.UTF16ToString(entry.ExeFile[:])
		now[entry.ProcessID] = name
		if entry.ProcessID <= 4 || before[entry.ProcessID] == name {
			continue
		}
		if path := processPath(entry.ProcessID); path != "" {
			paths = append(paths, path)
		}
	}
	a.mu.Lock()
	a.seen = now
	a.mu.Unlock()
	return paths
}

func processPath(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &size) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:size])
}

// installed looks a file name up where the Run dialog does.
func installed(name string) []string {
	var paths []string
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		key, err := registry.OpenKey(root, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\`+name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		if path, _, err := key.GetStringValue(""); err == nil {
			if full, err := registry.ExpandString(strings.Trim(path, `" `)); err == nil {
				paths = append(paths, full)
			}
		}
		key.Close()
	}
	return paths
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

const maxRemembered = 256

func (a *appSet) remembered() []string {
	if a.memory == "" {
		return nil
	}
	data, err := os.ReadFile(a.memory)
	if err != nil {
		return nil
	}
	var paths []string
	_ = json.Unmarshal(data, &paths)
	return paths
}

// rememberLocked keeps the paths for a session in which the app starts late.
func (a *appSet) rememberLocked() {
	if a.memory == "" {
		return
	}
	all := slices.Clone(a.paths)
	for _, path := range a.remembered() {
		same := func(p string) bool { return strings.EqualFold(p, path) }
		if isFile(path) && !slices.ContainsFunc(all, same) {
			all = append(all, path)
		}
	}
	data, err := json.Marshal(all[:min(len(all), maxRemembered)])
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(a.memory), 0o755); err == nil {
		_ = os.WriteFile(a.memory, data, 0o600)
	}
}
