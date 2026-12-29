package portproc

import (
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestOwnerOfARealConnection(t *testing.T) {
	self, _ := os.Executable()
	server, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	conn, err := net.Dial("tcp4", server.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	src, dst := conn.LocalAddr().(*net.TCPAddr).AddrPort(), conn.RemoteAddr().(*net.TCPAddr).AddrPort()
	owner := OwnerOf(true, src, dst)
	if owner.PID != os.Getpid() || !slices.ContainsFunc(owner.Programs, func(p string) bool { return strings.HasSuffix(p, self) }) {
		t.Errorf("TCP owner is %+v, want %d %s", owner, os.Getpid(), self)
	}
	packets, err := net.ListenPacket("udp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer packets.Close()
	port := packets.LocalAddr().(*net.UDPAddr).AddrPort().Port()
	owner = OwnerOf(false, netip.AddrPortFrom(netip.MustParseAddr("172.19.0.1"), port), netip.MustParseAddrPort("1.1.1.1:443"))
	if owner.PID != os.Getpid() {
		t.Errorf("UDP owner is %+v, want %d", owner, os.Getpid())
	}
	if owner := OwnerOf(true, netip.MustParseAddrPort("172.19.0.1:1"), dst); owner.PID != 0 {
		t.Errorf("a closed connection belongs to %+v", owner)
	}
	found, err := FindProcesses(server.Addr().(*net.TCPAddr).Port)
	if err != nil || len(found) != 1 || found[0].PID != os.Getpid() {
		t.Errorf("the listener belongs to %+v, %v", found, err)
	}
	began := time.Now()
	for range 100 {
		OwnerOf(true, src, dst)
	}
	t.Logf("one lookup takes %v", time.Since(began)/100)
}

func TestListsTheAppsOfThisMac(t *testing.T) {
	apps := installed()
	i := slices.IndexFunc(apps, func(a App) bool { return a.Label == "Calculator" })
	if i < 0 || !onDisk(apps[i].Path) || !apps[i].System {
		t.Fatalf("Calculator is missing from %d apps", len(apps))
	}
	list, err := ListApps(nil, t.TempDir()+"/"+SavedAppsFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list {
		if p.Name == "Safari" {
			t.Logf("%+v", p)
			return
		}
	}
	t.Errorf("Safari is missing from %d programs", len(list))
}

func TestSpotlightHistory(t *testing.T) {
	uses := spotlightHistory([]string{"/Applications/Safari.app", "/Applications/New.app", "/Applications/Notes.app"},
		"2026-03-01 10:00:00 +0000\x00\x002026-03-02 10:00:00 +0000")
	if len(uses) != 2 || uses[0].ID != "safari.app" || uses[1].ID != "notes.app" || uses[1].At-uses[0].At != 86400 {
		t.Errorf("read %+v", uses)
	}
}

func TestAnAppBringsItsBundle(t *testing.T) {
	const chrome = "/Applications/Google Chrome.app/Contents/"
	list := groupByName([]Process{
		{PID: 10, Parent: 1, Name: "Google Chrome", Path: chrome + "MacOS/Google Chrome"},
		{PID: 11, Parent: 1, Name: "Google Chrome Helper", Path: chrome + "Frameworks/F.framework/Helpers/Google Chrome Helper.app/Contents/MacOS/Google Chrome Helper"},
		{PID: 12, Parent: 1, Name: "Notes", Path: "/System/Applications/Notes.app/Contents/MacOS/Notes"},
	}, nil)
	for _, p := range list {
		want := map[string]int{"Google Chrome": 1}[p.Name]
		if len(p.Helpers) != want {
			t.Errorf("%s has the helpers %+v", p.Name, p.Helpers)
		}
	}
}
