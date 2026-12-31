package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/choriconnect/chori-core/pkg/assist"
	"github.com/choriconnect/chori-core/pkg/geodata"
	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/portproc"
	"github.com/choriconnect/chori-core/pkg/tun"
	"github.com/choriconnect/chori-core/pkg/xraywrap"
)

func tunnelRules(cfg *model.RoutingConfig) (*model.RoutingConfig, error) {
	if cfg == nil || !slices.ContainsFunc(cfg.Rules, namesApps) {
		return cfg, nil
	}
	cfg, err := assist.Rules(cfg, RulesWithHelpers)
	if err != nil {
		return nil, fmt.Errorf("chori cannot tell your apps apart (%w). Quit chori, open it and connect again", err)
	}
	return cfg, nil
}

// RulesWithHelpers makes a rule for an app cover the programs that the app
// brings along. It remembers where the apps are for when they are closed.
func RulesWithHelpers(cfg *model.RoutingConfig) *model.RoutingConfig {
	if cfg == nil || runtime.GOOS == "android" || !slices.ContainsFunc(cfg.Rules, namesApps) {
		return cfg
	}
	running, err := portproc.ListRunningProcesses()
	if err != nil {
		return cfg
	}
	running = withClosedApps(running, portproc.SavedApps(memoryFile(portproc.SavedAppsFile)))
	places := rulePlaces()
	cfg, changed := addHelpers(cfg, running, places)
	if changed {
		memory := memoryFile("rule-apps.json")
		if data, err := json.Marshal(places); err == nil && os.MkdirAll(filepath.Dir(memory), 0o755) == nil {
			_ = os.WriteFile(memory, data, 0o600)
		}
	}
	return cfg
}

// withClosedApps adds the installed apps, as the user may open one only after
// connecting. The running programs come last, so that those count.
func withClosedApps(running []model.RunningProcess, apps []portproc.App) []model.RunningProcess {
	var all []model.RunningProcess
	for _, app := range apps {
		all = append(all, model.RunningProcess{Name: filepath.Base(app.Path), ExePath: filepath.ToSlash(app.Path)})
	}
	return append(all, running...)
}

func memoryFile(name string) string {
	return filepath.Join(filepath.Dir(geodata.DefaultDataDir()), name)
}

func rulePlaces() map[string]string {
	places := map[string]string{}
	if data, err := os.ReadFile(memoryFile("rule-apps.json")); err == nil {
		_ = json.Unmarshal(data, &places)
	}
	return places
}

// knownPrograms lists where the programs were that the user selected or made
// rules for. An app without an installer is found nowhere else once it closes.
func knownPrograms() []string {
	var known []string
	if data, err := os.ReadFile(tun.SelectionMemory()); err == nil {
		_ = json.Unmarshal(data, &known)
	}
	for _, path := range rulePlaces() {
		known = append(known, filepath.FromSlash(path))
	}
	return known
}

// namesApps leaves out the rule that the Windows network card answers itself.
func namesApps(r model.RoutingRule) bool {
	return r.Enabled && len(r.Processes) > 0 && (runtime.GOOS != "windows" || r.ID != xraywrap.SelectedAppsRule)
}

// addHelpers notes in places where it found the apps of the rules, and reports
// whether that is news.
func addHelpers(cfg *model.RoutingConfig, running []model.RunningProcess, places map[string]string) (*model.RoutingConfig, bool) {
	key := func(name string) string { return strings.TrimSuffix(strings.ToLower(name), ".exe") }
	byName := map[string]model.RunningProcess{}
	for _, p := range running {
		byName[key(p.Name)] = p
	}
	changed := false
	next := *cfg
	next.Rules = slices.Clone(cfg.Rules)
	for i, r := range next.Rules {
		if !namesApps(r) {
			continue
		}
		processes := slices.Clone(r.Processes)
		for _, name := range r.Processes {
			name = filepath.ToSlash(strings.TrimSpace(strings.Trim(strings.TrimSpace(name), `"'`)))
			if name == "" || strings.HasSuffix(name, "/") {
				continue
			}
			app := byName[key(name[strings.LastIndexByte(name, '/')+1:])]
			path := app.ExePath
			if strings.Contains(name, "/") {
				path = name
			} else if path == "" {
				path = places[key(name)]
			} else if places[key(name)] != path {
				places[key(name)], changed = path, true
			}
			if path == "" {
				continue
			}
			processes = append(processes, foldersBelow(path)...)
			for _, helper := range app.Helpers {
				if filepath.Dir(helper.ExePath) == filepath.Dir(path) {
					processes = append(processes, helper.ExePath)
				}
			}
		}
		next.Rules[i].Processes = processes
	}
	return &next, changed
}

// foldersBelow lists the folders whose programs belong to the app at path, in
// the form that Xray compares: with a slash at the end.
func foldersBelow(path string) []string {
	folders := portproc.AppFolders(path)
	if len(folders) == 0 {
		return nil
	}
	if filepath.Ext(folders[0]) == ".app" {
		return []string{filepath.ToSlash(folders[0]) + "/"}
	}
	entries, err := os.ReadDir(folders[0])
	if err != nil {
		return nil
	}
	var below []string
	for _, entry := range entries {
		folder := filepath.Join(folders[0], entry.Name())
		if entry.IsDir() && len(portproc.AppFolders(filepath.Join(folder, "x"))) > 0 {
			below = append(below, filepath.ToSlash(folder)+"/")
		}
	}
	return below
}
