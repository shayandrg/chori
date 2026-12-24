package portproc

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestOpenAppsComeFirstThenTheLastUsed(t *testing.T) {
	procs := []Process{
		{PID: 1, Name: "aaa-service", Path: at("service/aaa-service")},
		{PID: 2, Name: "secret"},
		{PID: 3, Name: "browser", Path: at("browser/browser")},
		{PID: 4, Name: "mail", Path: at("mail/mail")},
		{PID: 5, Name: "tray", Path: at("tray/tray")},
		{PID: 6, Name: "portable", Path: at("portable/portable")},
		{PID: 7, Name: "store", Path: at("store/store")},
		{PID: 8, Parent: 7, Name: "storeweb", Path: at("store/bin/storeweb")},
		{PID: 9, Name: "files", Path: at("system/files")},
		{PID: 10, Name: "shell", Path: at("system/shell")},
		{PID: 11, Name: "shell", Path: at("own/shell")},
	}
	apps := []App{
		{Label: "Browser", Path: at("browser/browser"), ID: "Browser.ID"},
		{Label: "Mail", Path: at("mail/mail")},
		{Label: "A Tray", Path: at("tray/tray")},
		{Label: "Store", Path: at("store/store")},
		{Label: "Editor", Path: at("editor/editor"), ID: "Editor.ID"},
		{Label: "Never B", Path: at("b/zzz")},
		{Label: "Never A", Path: at("a/yyy")},
		{Label: "Clock", Path: at("system/clock")},
		{Label: "Shell", Path: at("own/shell")},
		{Path: at("game/game"), Used: true},
		{Path: at("tool/tool"), Used: true},
	}
	uses := []use{
		{ID: "browser.id", At: 50},
		{ID: "editor.id", At: 100},
		{ID: strings.ToLower(at("mail/mail")), At: 90},
		{ID: strings.ToLower(at("mail/mail")), At: 20},
		{ID: strings.ToLower(at("tool/tool")), At: 300},
		{ID: strings.ToLower(at("game/game"))},
	}
	list := groupByName(procs, apps)
	sortByUse(list, procs, apps, uses, map[int]bool{3: true, 4: true, 6: true, 8: true, 9: true}, func(path string) bool {
		return strings.HasPrefix(path, at("system"))
	})
	var got []string
	for _, p := range list {
		got = append(got, p.Group+":"+p.Name)
	}
	want := []string{
		"open:mail", "open:browser", "open:portable", "open:store", "open:storeweb", // with a window
		"open:tray", "open:shell", // the system has a shell too
		"recent:tool", "recent:editor",
		":game", ":yyy", ":zzz",
		"system:files", "system:clock",
		"background:aaa-service", "background:secret",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestStartedProgramIsAHelperOnlyWhenAnAppStartedIt(t *testing.T) {
	apps := []App{
		{Label: "Editor", Path: at("editor/editor")},
		{Path: at("editor/tool"), Used: true},
		{Path: at("editor/server"), Used: true},
		{Path: at("editor/server")}, // remembered from the selected app
	}
	for _, p := range groupByName(nil, apps) {
		var got []string
		for _, h := range p.Helpers {
			got = append(got, h.Name)
		}
		if p.Name == "editor" && !slices.Equal(got, []string{"server"}) {
			t.Errorf("the editor brings %q", got)
		}
	}
}

func TestInstallersAreNotApps(t *testing.T) {
	for path, want := range map[string]bool{
		"downloads/chat-1.2.exe":            true, // right in the folder
		"downloads/chat/chat.exe":           false,
		"downloads/chat/Chat-Setup-1.2.exe": true,
		"app-updater/pending/app-2.0.exe":   true,
		"temp/unpacked/tool.exe":            true,
		"steam/steamapps/common/g/g.exe":    false,
	} {
		if got := isInstaller(at(path)); got != want {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
	if filepath.Separator == '\\' && !isInstaller(`C:\Windows\System32\msiexec.exe`) {
		t.Error("a program of Windows is an app")
	}
}
