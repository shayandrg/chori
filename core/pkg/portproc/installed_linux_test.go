//go:build linux && !android

package portproc

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/choriconnect/chori-core/pkg/model"
)

func put(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

const elf = "\x7fELF"

func TestMenuEntriesLeadToTheirPrograms(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LANG", "de_DE.UTF-8")
	t.Setenv("LC_ALL", "")
	t.Setenv("XDG_CURRENT_DESKTOP", "ubuntu:GNOME")
	t.Setenv("PATH", dir+"/bin:/usr/bin:/bin")
	snapRoot = dir + "/snap"
	flatpakRoots = func() []string { return []string{dir + "/flatpak"} }
	menu := func(name, body string) {
		put(t, dir+"/share/applications/"+name, "[Desktop Entry]\nType=Application\n"+body+"\n[Desktop Action new]\nName=Wrong\nExec=wrong\n")
	}

	put(t, dir+"/share/code/code", elf)
	menu("code.desktop", "Name=Code\nIcon=vscode\nExec="+dir+"/share/code/code %F\nCategories=Development;")

	put(t, dir+"/opt/chrome/chrome", elf)
	put(t, dir+"/opt/chrome/cat", elf)
	put(t, dir+"/opt/chrome/google-chrome", "#!/bin/bash\nHERE=\"$(dirname \"$0\")\"\nexec < /dev/null\nexec > >(exec cat)\nexec -a \"$0\" \"$HERE/chrome\" \"$@\"\n")
	if err := os.MkdirAll(dir+"/bin", 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(dir+"/opt/chrome/google-chrome", dir+"/bin/google-chrome")
	menu("google-chrome.desktop", "Name=Google Chrome\nExec=google-chrome %U")
	menu("chrome-abc.desktop", "Name=YouTube\nExec=google-chrome --app-id=abc")

	put(t, dir+"/office/soffice.bin", elf)
	put(t, dir+"/office/soffice", "#!/bin/sh\nexec \"$sd_prog/$sd_binary\"\n")
	menu("libreoffice-calc.desktop", "Name=LibreOffice Calc\nExec="+dir+"/office/soffice --calc %U")
	menu("libreoffice-startcenter.desktop", "Name=LibreOffice\nExec="+dir+"/office/soffice %U")

	put(t, dir+"/snap/firefox/7/usr/lib/firefox/firefox", elf)
	put(t, dir+"/snap/firefox/7/firefox.launcher", "#!/bin/bash\nexport A=1\nexec \"$SNAP/usr/lib/firefox/firefox\" \"$@\"\n")
	put(t, dir+"/snap/firefox/7/meta/snap.yaml", "name: firefox\napps:\n  firefox:\n    command: firefox.launcher\n    plugs:\n    - home\n  geckodriver:\n    command: usr/lib/firefox/geckodriver\nplugs:\n  home: null\n")
	_ = os.Symlink("7", dir+"/snap/firefox/current")
	menu("firefox_firefox.desktop", "Name=Firefox\nName[de]=Feuerfuchs\nIcon="+dir+"/icon.png\nExec=env BAMF=x snap run firefox %u")

	put(t, dir+"/flatpak/app/org.telegram.desktop/current/active/files/bin/telegram-desktop", elf)
	menu("org.telegram.desktop.desktop", "Name=Telegram\nExec=/usr/bin/flatpak run --branch=stable --command=telegram-desktop org.telegram.desktop @@u %u @@")

	put(t, dir+"/bin/gnome-clocks", elf)
	menu("org.gnome.clocks.desktop", "Name=Clocks\nExec=gnome-clocks\nCategories=GNOME;Utility;")

	put(t, dir+"/bin/nautilus", elf)
	menu("org.gnome.Nautilus.desktop", "Name=Files\nExec=nautilus --new-window %U")

	put(t, dir+"/bin/tweaks", "#!/usr/bin/python3\nexec(open('/bin/true'))\n")
	menu("tweaks.desktop", "Name=Python app\nExec=tweaks")
	put(t, dir+"/bin/python3.12", elf)
	_ = os.Symlink("python3.12", dir+"/bin/python3")
	menu("script.desktop", "Name=Script\nExec=python3 /usr/share/script/main.py")
	if err := syscall.Mkfifo(dir+"/bin/pipe", 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, dir+"/bin/piped", "#!/bin/sh\nexec "+dir+"/bin/pipe\n")
	menu("piped.desktop", "Name=Piped\nExec=piped")
	menu("hidden.desktop", "Name=Hidden\nNoDisplay=true\nExec=gnome-clocks")
	menu("kde.desktop", "Name=For KDE\nOnlyShowIn=KDE;\nExec=gnome-clocks")
	menu("gone.desktop", "Name=Gone\nExec=not-there")

	apps := menuApps([]string{dir + "/share/applications"})
	uses := gnomeHistory([]byte(`<?xml version="1.0"?><application-state><context id=""><application id="firefox_firefox.desktop" score="5" last-seen="100"/><application id="code.desktop" score="1" last-seen="200"/></context></application-state>`))
	procs := []Process{
		{PID: 5, Parent: 1, Name: "chrome", Path: dir + "/opt/chrome/chrome"},
		{PID: 6, Parent: 1, Name: "dconf-service", Path: "/usr/libexec/dconf-service"},
		{PID: 7, Parent: 1, Name: "gnome-clocks", Path: dir + "/bin/gnome-clocks"},
	}
	list := groupByName(procs, apps)
	sortByUse(list, procs, apps, uses, nil, systemPrograms(apps))

	want := []model.RunningProcess{
		{Name: "chrome", Label: "Google Chrome", Group: model.AppOpen},
		{Name: "code", Label: "Code", Group: model.AppRecent, Icon: "vscode"},
		{Name: "firefox", Label: "Feuerfuchs", Group: model.AppRecent, Icon: dir + "/icon.png"},
		{Name: "soffice.bin", Label: "LibreOffice"},
		{Name: "telegram-desktop", Label: "Telegram"},
		{Name: "gnome-clocks", Label: "Clocks", Group: model.AppSystem},
		{Name: "nautilus", Label: "Files", Group: model.AppSystem},
		{Name: "dconf-service", Group: model.AppBackground},
	}
	for i, app := range list {
		t.Logf("%-18s %-16s %-10s %s", app.Name, app.Label, app.Group, strings.TrimPrefix(app.ExePath, dir))
		if i < len(want) && (app.Name != want[i].Name || app.Label != want[i].Label || app.Group != want[i].Group || app.Icon != want[i].Icon) {
			t.Errorf("app %d is %+v, want %+v", i, app, want[i])
		}
	}
	if len(list) != len(want) {
		t.Errorf("got %d apps, want %d", len(list), len(want))
	}
}
