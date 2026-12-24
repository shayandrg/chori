package portproc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInstalledAppsExist(t *testing.T) {
	apps := installed()
	if len(apps) == 0 {
		t.Fatal("Windows lists no apps")
	}
	for _, a := range apps {
		if a.Label == "" || !strings.EqualFold(filepath.Ext(a.Path), ".exe") || !onDisk(a.Path) {
			t.Errorf("not a program: %+v", a)
		}
	}
}

func TestStoreAppProgram(t *testing.T) {
	manifest := []byte(`<?xml version="1.0" encoding="utf-8"?>
<Package xmlns="http://schemas.microsoft.com/appx/manifest/foundation/windows10">
  <Applications>
    <Application Id="App" Executable="app\Chat.exe" EntryPoint="Windows.FullTrustApplication"/>
    <Application Id="Web" StartPage="index.html"/>
  </Applications>
</Package>`)
	for id, want := range map[string]string{"App": `C:\chat\app\Chat.exe`, "Web": "", "Other": ""} {
		if got := manifestProgram(manifest, `C:\chat`, id); got != want {
			t.Errorf("%s runs %q, want %q", id, got, want)
		}
	}
}

func TestShortcutToAnUpdaterFindsTheApp(t *testing.T) {
	dir := t.TempDir()
	put := func(path string, age time.Duration) string {
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		return path
	}
	put(`app-1.0.9\Chat.exe`, 2*time.Hour)
	newest := put(`app-1.0.10\Chat.exe`, time.Hour)
	updater := put("Update.exe", 0)
	for arguments, want := range map[string]string{
		"--processStart Chat.exe":                              newest,
		`--processStart "Chat.exe" --process-start-args "--x"`: newest,
		`--processStart ..\Chat.exe`:                           "",
		"--checkForUpdate":                                     "",
	} {
		if got := updatedProgram(updater, arguments); got != want {
			t.Errorf("%s starts %q, want %q", arguments, got, want)
		}
	}
}
