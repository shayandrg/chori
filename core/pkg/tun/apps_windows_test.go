package tun

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/choriconnect/chori-core/pkg/portproc"
	"golang.org/x/sys/windows"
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
	if len(inFolder) != 1 || !strings.EqualFold(inFolder[0], realPath(exe)) {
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

func TestAppPickedWhileClosedIsFound(t *testing.T) {
	dir := t.TempDir()
	exe, other := filepath.Join(dir, "closed.exe"), filepath.Join(dir, "other.exe")
	saved, _ := json.Marshal([]portproc.App{{Label: "Closed", Path: exe}, {Label: "Other", Path: other}})
	for path, data := range map[string][]byte{exe: nil, other: nil, filepath.Join(dir, portproc.SavedAppsFile): saved} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a := newAppSet([]string{"Closed"}, filepath.Join(dir, "selected.json"), nil)
	if got := a.find(); !slices.Equal(got, []string{exe}) {
		t.Fatalf("found %q", got)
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

// A program that is started by a short name must not escape its selection.
func TestShortNamesAreTheSameProgram(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	long := filepath.Join(dir, "Folder With A Long Name", "Program With A Long Name.exe")
	if err := os.MkdirAll(filepath.Dir(long), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(long, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(long)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	if _, err := windows.GetShortPathName(name, &buf[0], uint32(len(buf))); err != nil {
		t.Fatal(err)
	}
	short := windows.UTF16ToString(buf)
	if !strings.Contains(filepath.Base(short), "~") {
		t.Skip("this drive has no short names")
	}
	if got := realPath(short); !strings.EqualFold(got, realPath(long)) || !strings.HasSuffix(got, filepath.Base(long)) {
		t.Fatalf("realPath(%q) = %q", short, got)
	}
	for _, selection := range []string{filepath.Base(long), long, short, filepath.Dir(long) + "/", filepath.Dir(short) + "/"} {
		for _, started := range []string{long, short} {
			if !newAppSet([]string{selection}, "", nil).matches(started) {
				t.Errorf("%q does not select %q", selection, started)
			}
		}
	}
	real, err := appIDs(long)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := appIDs(short)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] != real[0] {
		t.Errorf("the firewall gets %q for %q, but the program is %q", ids, short, real)
	}
}

// A helper has a name of its own, so nothing but its place says that it
// belongs to the selected app.
func TestHelpersComeWithTheirApp(t *testing.T) {
	root := filepath.Join(realPath(t.TempDir()), "apps")
	put := func(path string) string {
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	app := put(`editor\Editor.exe`)
	helper := put(`editor\resources\bin\language_server.exe`)
	beside := put(`editor\Other.exe`)
	other := put(`browser\resources\bin\language_server.exe`)
	game := put(`editor\steamapps\common\game\game.exe`)

	for _, selection := range []string{"editor.exe", app} {
		var blocked []string
		a := newAppSet([]string{selection}, "", func(path string) error { blocked = append(blocked, path); return nil })
		for path, want := range map[string]bool{app: true, helper: true, beside: false, other: false, game: false} {
			if got, err := a.Selected(path); got != want || err != nil {
				t.Errorf("%q selects %q: %v %v, want %v", selection, path, got, err, want)
			}
		}
		if slices.Sort(blocked); !slices.Equal(blocked, []string{app, helper}) {
			t.Errorf("%q blocked %q outside the tunnel", selection, blocked)
		}
	}

	// The kill switch knows the helper again before anything runs.
	memory := filepath.Join(t.TempDir(), "apps.json")
	ok := func(string) error { return nil }
	if _, err := newAppSet([]string{"editor.exe"}, memory, ok).Selected(helper); err != nil {
		t.Fatal(err)
	}
	if got := newAppSet([]string{"editor.exe"}, memory, ok).find(); !slices.Contains(got, helper) {
		t.Errorf("found %q after a restart", got)
	}
}

// Programs that share a folder are only one app if one started the other.
func TestAppBringsWhatItStartedNextToIt(t *testing.T) {
	const run = "-test.run=^TestAppBringsWhatItStartedNextToIt$"
	if helper, inside := os.LookupEnv("CHORI_TEST_STARTS"); inside {
		if helper != "" {
			cmd := exec.Command(helper, run)
			cmd.Env = append(os.Environ(), "CHORI_TEST_STARTS=")
			cmd.Stdin = os.Stdin
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer cmd.Wait()
			fmt.Println("started")
		}
		_, _ = io.Copy(io.Discard, os.Stdin) // until the test is over
		return
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	folder := realPath(t.TempDir())
	app, helper := filepath.Join(folder, "chori-test-app.exe"), filepath.Join(folder, "chori-test-helper.exe")
	for _, path := range []string{app, helper} {
		if err := os.WriteFile(path, data, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	a := newAppSet([]string{filepath.Base(app)}, "", func(string) error { return nil })
	if yes, _ := a.Selected(helper); yes {
		t.Error("a program that nobody started belongs to the app")
	}
	cmd := exec.Command(app, run)
	cmd.Env = append(os.Environ(), "CHORI_TEST_STARTS="+helper)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer stdin.Close()
	if _, err := bufio.NewReader(stdout).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	if yes, err := a.Selected(helper); !yes || err != nil {
		t.Errorf("the app does not bring what it started: %v %v", yes, err)
	}
}
