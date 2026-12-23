package tun

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAppSetMatches(t *testing.T) {
	a := newAppSet([]string{" Chrome ", `"telegram.EXE"`, "C:/Tools/one.exe", "D:/Games/", ""}, "", nil)
	for path, want := range map[string]bool{
		`C:\Program Files\Google\Chrome\Application\chrome.exe`: true,
		`C:\Users\me\Telegram.exe`:                              true,
		`c:\tools\ONE.exe`:                                      true,
		`C:\Other\one.exe`:                                      false,
		`D:\Games\a\b\play.exe`:                                 true,
		`D:\GamesOld\play.exe`:                                  false,
		`C:\Windows\System32\svchost.exe`:                       false,
		`C:\chrome.exe\other.exe`:                               false,
		"":                                                      false,
	} {
		if got := a.matches(path); got != want {
			t.Errorf("%q: got %v", path, got)
		}
	}
	if newAppSet(nil, "", nil).matches(`C:\a.exe`) {
		t.Error("an empty selection matches")
	}
}

func TestSelectedAppIsBlockedOnceBeforeItConnects(t *testing.T) {
	var blocked []string
	fail := errors.New("firewall is busy")
	a := newAppSet([]string{"app.exe"}, "", func(path string) error {
		if fail != nil {
			return fail
		}
		blocked = append(blocked, path)
		return nil
	})
	if yes, err := a.Selected(`C:\app.exe`); !yes || err == nil {
		t.Fatalf("a program that could not be blocked passed: %v %v", yes, err)
	}
	fail = nil
	for _, path := range []string{`C:\app.exe`, `C:\APP.exe`, `C:\other.exe`} {
		if _, err := a.Selected(path); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(blocked, []string{`C:\app.exe`}) {
		t.Fatalf("blocked %q", blocked)
	}
}

func TestAppSetFindsProgramsAgain(t *testing.T) {
	dir := t.TempDir()
	exe, memory := filepath.Join(dir, "late.exe"), filepath.Join(dir, "memory", "apps.json")
	if err := os.WriteFile(exe, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ok := func(string) error { return nil }
	if _, err := newAppSet([]string{"late.exe"}, memory, ok).Selected(exe); err != nil {
		t.Fatal(err)
	}
	// A new session, and the app is not running.
	if got := newAppSet([]string{"late.exe"}, memory, ok).find(); !slices.Equal(got, []string{exe}) {
		t.Fatalf("found %q", got)
	}
	if got := newAppSet([]string{"else.exe"}, memory, ok).find(); len(got) != 0 {
		t.Fatalf("found %q for another selection", got)
	}

	var inFolder []string
	a := newAppSet([]string{dir + "/"}, "", func(p string) error { inFolder = append(inFolder, p); return nil })
	a.searchFolders(nil)
	if len(inFolder) != 1 || !strings.EqualFold(inFolder[0], exe) {
		t.Fatalf("in the folder: %q", inFolder)
	}

	self, _ := os.Executable()
	b := newAppSet([]string{filepath.Base(self)}, "", ok)
	if got := b.find(); len(got) != 1 || !strings.EqualFold(got[0], self) {
		t.Fatalf("running: %q, want %q", got, self)
	}
	if got := b.started(); slices.Contains(got, self) {
		t.Error("a known process is new again")
	}
}

func TestAppSetCovers(t *testing.T) {
	some := newAppSet([]string{"a.exe"}, "", nil)
	for _, c := range []struct {
		apps      *appSet
		selection *[]string
		want      bool
	}{
		{nil, nil, true},
		{nil, &[]string{}, false},
		{some, nil, false},
		{some, &[]string{"a.exe"}, true},
		{some, &[]string{"b.exe"}, false},
		{newAppSet(nil, "", nil), &[]string{}, true},
	} {
		if got := c.apps.covers(c.selection); got != c.want {
			t.Errorf("%v covers %v: got %v", c.apps, c.selection, got)
		}
	}
}
