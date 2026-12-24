package portproc

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSlowLookShowsTheSavedApps(t *testing.T) {
	dir := t.TempDir()
	memory := filepath.Join(dir, "apps.json")
	app := func(name string) App {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		return App{Label: name, Path: path}
	}
	names := func(apps []App) (all string) {
		for _, a := range apps {
			all += a.Label + " "
		}
		return all
	}
	old, removed, added := app("old"), app("removed"), app("new")

	first := installedList{look: func() []App { return []App{old, removed} }}
	if got := names(first.list(memory)); got != "old removed " {
		t.Fatalf("the first look shows %q", got)
	}
	if err := os.Remove(removed.Path); err != nil {
		t.Fatal(err)
	}

	finish := make(chan struct{})
	looks := 0
	next := installedList{wait: 10 * time.Millisecond, look: func() []App {
		looks++
		<-finish
		return []App{old, added}
	}}
	for range 2 {
		if got := names(next.list(memory)); got != "old " {
			t.Fatalf("a slow look shows %q", got)
		}
	}
	next.mu.Lock()
	done := next.done
	next.mu.Unlock()
	close(finish)
	<-done
	if got := names(next.list(memory)); got != "old new " || looks != 1 {
		t.Fatalf("after %d looks it shows %q", looks, got)
	}
}

func TestChoriIsNotListed(t *testing.T) {
	self := at("chori/chori-core.exe")
	for path, want := range map[string]bool{
		"chori/chori.exe":         true,
		"other copy/chori.exe":    true,
		"chori/tor/tor.exe":       true,
		"tor browser/tor/tor.exe": false,
		"chori tools/app.exe":     false,
		"choria/choria.exe":       false,
	} {
		if got := isChori(filepath.Base(path), at(path), self); got != want {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
	if !isChori("chori", "", self) || isChori("tor", "", self) {
		t.Error("wrong without a path")
	}
	if isChori("app", at("downloads/app"), at("downloads/chori-core")) {
		t.Error("an app next to Chori in Downloads is a part of it")
	}
}
