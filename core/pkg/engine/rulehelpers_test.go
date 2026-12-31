package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/portproc"
)

func TestRulesCoverWhatAnAppBringsAlong(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("apps have no rules here")
	}
	folder := filepath.Join(t.TempDir(), "editor")
	for _, below := range []string{"resources", "steamapps"} {
		if err := os.MkdirAll(filepath.Join(folder, below), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	at := filepath.ToSlash(folder)
	running := []model.RunningProcess{{
		Name: "Editor.exe", ExePath: at + "/Editor.exe",
		Helpers: []model.RunningProcess{
			{Name: "crash.exe", ExePath: at + "/crash.exe"},
			{Name: "language_server.exe", ExePath: at + "/resources/bin/language_server.exe"},
		},
	}}
	cfg := &model.RoutingConfig{Rules: []model.RoutingRule{
		{Enabled: true, Processes: []string{"editor", "C:/Games/"}},
		{Enabled: false, Processes: []string{"editor"}},
		{Enabled: true, Domains: []string{"example.com"}},
	}}

	places := map[string]string{}
	got, changed := addHelpers(cfg, running, places)
	want := []string{"editor", "C:/Games/", at + "/resources/", at + "/crash.exe"}
	if !changed || !reflect.DeepEqual(got.Rules[0].Processes, want) {
		t.Errorf("news=%v, got %q, want %q", changed, got.Rules[0].Processes, want)
	}
	if len(got.Rules[1].Processes) != 1 || got.Rules[2].Processes != nil || len(cfg.Rules[0].Processes) != 2 {
		t.Errorf("other rules changed: %+v, original %+v", got.Rules, cfg.Rules)
	}

	// The app is closed now.
	got, changed = addHelpers(cfg, nil, places)
	want = []string{"editor", "C:/Games/", at + "/resources/"}
	if changed || !reflect.DeepEqual(got.Rules[0].Processes, want) {
		t.Errorf("closed: news=%v, got %q, want %q", changed, got.Rules[0].Processes, want)
	}

	// It has not run yet, so only its place on the disk is known.
	installed := withClosedApps(nil, []portproc.App{{Path: filepath.Join(folder, "Editor.exe")}})
	got, _ = addHelpers(cfg, installed, map[string]string{})
	if !reflect.DeepEqual(got.Rules[0].Processes, want) {
		t.Errorf("never opened: got %q, want %q", got.Rules[0].Processes, want)
	}
	// A running copy counts more than the installed one.
	got, _ = addHelpers(cfg, withClosedApps(running, []portproc.App{{Path: "/elsewhere/Editor.exe"}}), map[string]string{})
	if len(got.Rules[0].Processes) != 4 {
		t.Errorf("running: got %q", got.Rules[0].Processes)
	}
}
