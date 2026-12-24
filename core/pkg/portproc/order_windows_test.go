package portproc

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestLaunchHistoryIsRead(t *testing.T) {
	data := make([]byte, 72)
	ft := windows.NsecToFiletime(1_700_000_000 * 1e9)
	binary.LittleEndian.PutUint32(data[60:], ft.LowDateTime)
	binary.LittleEndian.PutUint32(data[64:], ft.HighDateTime)
	programs, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFilesX64, 0)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		`Puebzr`: "chrome",
		`{6Q809377-6NS0-444O-8957-N3773S02200R}\Pung\Pung.rkr`: strings.ToLower(programs) + `\chat\chat.exe`,
		`P:\Gbbyf\bar.rkr`: `c:\tools\one.exe`,
		`P:\Gbbyf\bar.yax`: "",
		`{00000000-0000-0000-0000-000000000001}\bar.rkr`: "",
	} {
		u, ok := parseUse(name, data, map[string]string{})
		if ok != (want != "") || u.ID != want || ok && u.At != 1_700_000_000 {
			t.Errorf("%s is %+v, %v, want %q", name, u, ok, want)
		}
	}
	if u, ok := parseUse("Puebzr", make([]byte, 72), nil); !ok || u.At != 0 {
		t.Errorf("without a time: %+v, %v", u, ok)
	}
	if _, ok := parseUse("Puebzr", make([]byte, 16), nil); ok {
		t.Error("read a short value")
	}
}

func TestProperCase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "MyApp.exe")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := properCase(strings.ToLower(path)); filepath.Base(got) != "MyApp.exe" {
		t.Errorf("got %s", got)
	}
}

func TestWhatComesWithWindows(t *testing.T) {
	shipped := map[string]bool{}
	for _, name := range []string{"Microsoft.WindowsAlarms_2022.1_neutral_~_8wekyb3d8bbwe", "MSTeams_1.0_x64__8wekyb3d8bbwe", "NVIDIACorp.NVIDIAControlPanel_8.1_x64__56jybvy8sckqj"} {
		shipped[packageFamily(name)] = true
	}
	for path, want := range map[string]bool{
		"":                            true,
		`C:\Windows\System32\cmd.exe`: true,
		`C:\Windows\SystemApps\Some.App_cw5n1h2txyewy\App.exe`:                                    true,
		`C:/Program Files/WindowsApps/Microsoft.WindowsAlarms_11.2_x64__8wekyb3d8bbwe/Time.exe`:   true,
		`C:/Program Files/WindowsApps/Microsoft.PCManager_3.2_x64__8wekyb3d8bbwe/PC.exe`:          false,
		`C:/Program Files/WindowsApps/MSTeams_2.0_x64__8wekyb3d8bbwe/ms-teams.exe`:                false,
		`C:/Program Files/WindowsApps/NVIDIACorp.NVIDIAControlPanel_8.1_x64__56jybvy8sckqj/n.exe`: false,
		`C:\Program Files (x86)\Windows Kits\10\wpa.exe`:                                          true,
		`C:\Program Files (x86)\Windows Media Player\wmplayer.exe`:                                true,
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`:                            false,
		`C:\Program Files\Google\Chrome\Application\chrome.exe`:                                   false,
		`D:\Games\windows game\game.exe`:                                                          false,
	} {
		if got := ofSystem(path, shipped); got != want {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
}
