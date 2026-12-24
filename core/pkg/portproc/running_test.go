package portproc

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/choriconnect/chori-core/pkg/model"
)

// at puts a test path under a folder where apps get installed.
func at(path string) string {
	if runtime.GOOS == "windows" {
		return filepath.FromSlash("C:/Program Files/" + path)
	}
	return "/opt/" + path
}

func helpersOf(list []model.RunningProcess, name string) string {
	i := slices.IndexFunc(list, func(p model.RunningProcess) bool { return p.Name == name })
	if i < 0 {
		return "not listed"
	}
	var names []string
	for _, h := range list[i].Helpers {
		names = append(names, h.Name)
	}
	return strings.Join(names, " ")
}

func TestAppsBringTheirHelpers(t *testing.T) {
	const shell = 10
	list := groupByName([]Process{
		{PID: shell, Name: "shell", Path: at("shell/shell")},
		{PID: 20, Parent: shell, Name: "Editor", Path: at("editor/Editor")},
		{PID: 21, Parent: 20, Name: "Editor", Path: at("editor/Editor")},
		{PID: 22, Parent: 20, Name: "language_server", Path: at("editor/resources/bin/language_server")},
		{PID: 23, Parent: 1, Name: "indexer", Path: at("editor/tools/indexer")}, // its starter is gone
		{PID: 24, Parent: 20, Name: "git", Path: at("git/git")},                 // started, but its own app
		{PID: 25, Parent: 24, Name: "crash", Path: at("editor/crash")},

		{PID: 30, Parent: shell, Name: "word", Path: at("office/word")},
		{PID: 31, Parent: shell, Name: "excel", Path: at("office/excel")},

		{PID: 40, Parent: shell, Name: "steam", Path: at("steam/steam")},
		{PID: 41, Parent: 40, Name: "webhelper", Path: at("steam/bin/webhelper")},
		{PID: 42, Parent: 40, Name: "game", Path: at("steam/steamapps/common/game/game")},
		{PID: 50, Parent: 50, Name: "secret"},
	}, nil)
	for name, want := range map[string]string{
		"shell":           "",
		"Editor":          "crash indexer language_server",
		"language_server": "",
		"git":             "",
		"word":            "",
		"excel":           "",
		"steam":           "webhelper",
		"game":            "",
		"secret":          "",
	} {
		if got := helpersOf(list, name); got != want {
			t.Errorf("%s brings %q, want %q", name, got, want)
		}
	}
	if i := slices.IndexFunc(list, func(p model.RunningProcess) bool { return p.Name == "Editor" }); list[i].Count != 2 {
		t.Errorf("Editor runs %d times, want 2", list[i].Count)
	}
}

func TestSharedFoldersOwnNothing(t *testing.T) {
	shared := []string{"/usr/bin/x", "/usr/lib/x", "/home/me/x", "/home/me/Downloads/x", "/home/me/.local/bin/x", "/x"}
	owned := map[string]int{"/opt/app/x": 1, "/usr/lib/app/x": 1, "/home/me/Downloads/app/bin/x": 2, "/opt/steam/steamapps/common/game/x": 2}
	if runtime.GOOS == "windows" {
		shared = []string{
			`C:\x.exe`, `C:\Windows\System32\x.exe`, `C:\Windows\explorer.exe`, `C:\Program Files (x86)\x.exe`, `C:\Users\me\x.exe`,
			`C:\Users\me\Downloads\x.exe`, `C:\Users\me\AppData\Local\x.exe`, `C:\Users\me\AppData\Local\Programs\x.exe`,
			`D:\Downloads\x.exe`, `\\?\C:\Windows\x.exe`, `System`, ``,
		}
		owned = map[string]int{
			`C:\Users\me\AppData\Local\Programs\antigravity\resources\bin\language_server.exe`: 3,
			`C:\Program Files\WindowsApps\Claude_1\app\Claude.exe`:                             2,
			`\\?\C:\Users\me\AppData\Roaming\Telegram Desktop\modules\x64\Helper.exe`:          3,
			`H:\apps\home\DRG.exe`:                        2,
			`D:\Steam\steamapps\common\Game\bin\game.exe`: 3,
			`C:\Users\me\Downloads\app\x.exe`:             1,
			`\\server\share\app\x.exe`:                    1,
		}
	}
	for _, path := range shared {
		if got := AppFolders(path); len(got) != 0 {
			t.Errorf("%q belongs to apps in %q", path, got)
		}
	}
	for path, want := range owned {
		if got := AppFolders(path); len(got) != want {
			t.Errorf("%q belongs to apps in %q, want %d folders", path, got, want)
		}
	}
}

func TestReusedProcessIDsDoNotLoop(t *testing.T) {
	byID := map[int]Process{1: {PID: 1, Parent: 2}, 2: {PID: 2, Parent: 1}}
	if StartedBy(byID, byID[1], func(p Process) bool { return p.PID == 3 }) {
		t.Error("a process that does not exist started another")
	}
}

func TestClosedAppsAreListedToo(t *testing.T) {
	list := groupByName([]Process{
		{PID: 0, Name: "[System Process]"},
		{PID: 20, Name: "chat", Path: at("chat/chat")},
	}, []App{
		{Label: "Chat", Path: at("chat/chat")},
		{Label: "Editor", Path: at("editor/editor"), Icon: "somewhere"},
		{Label: "Word", Path: at("office/word")},
		{Label: "Excel", Path: at("office/excel")},
		{Label: "Docs", Path: at("office/viewer"), Loose: true},
		{Path: at("editor/bin/server")}, // these were seen while their app ran
		{Path: at("chat/widget")},
		{Path: at("tools/fetch")},
	})
	for name, want := range map[string]string{"chat": "widget", "editor": "server", "word": "", "excel": "", "fetch": ""} {
		if got := helpersOf(list, name); got != want {
			t.Errorf("%s brings %q, want %q", name, got, want)
		}
	}
	for _, p := range list {
		switch p.Name {
		case "chat":
			if p.Count != 1 || p.Label != "Chat" {
				t.Errorf("running app is %+v", p)
			}
		case "editor":
			if p.Count != 0 || p.Label != "Editor" || p.Icon != "somewhere" || p.ExePath != filepath.ToSlash(at("editor/editor")) {
				t.Errorf("closed app is %+v", p)
			}
		}
	}
}

func TestLabelNamesEveryAppWithThatFile(t *testing.T) {
	for _, c := range []struct {
		name, want string
		places     map[string][]App
	}{
		{"firefox.exe", "Firefox, Tor Browser", map[string][]App{"a": {{Label: "Firefox"}}, "b": {{Label: "Tor Browser"}}}},
		{"riot.exe", "Riot Client", map[string][]App{"a": {{Label: "VALORANT", Loose: true}, {Label: "Riot Client"}}}},
		{"grammarly.desktop.exe", "Grammarly", map[string][]App{"a": {{Label: "Grammarly", Loose: true}}}},
		{"python.exe", "Python 3.12", map[string][]App{"a": {{Label: "Docs"}, {Label: "Python 3.12"}}}},
		{"rzappengine.exe", "", map[string][]App{"a": {{Label: "7.1 Surround Sound", Loose: true}}}},
		{"notes.exe", "Notes", map[string][]App{"a": {{Label: "Notes"}}, "b": {{Label: "Notes"}, {}}}},
	} {
		if got := labelFor(c.name, c.places); got != c.want {
			t.Errorf("%s is called %q, want %q", c.name, got, c.want)
		}
	}
}
