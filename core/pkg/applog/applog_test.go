package applog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func reset(t *testing.T) {
	forget := func() {
		if file != nil {
			file.Close()
		}
		lines, first, file, dir, size, repeated, repeats = nil, 0, nil, "", 0, "", 0
	}
	forget()
	t.Cleanup(forget)
}

func TestLog(t *testing.T) {
	reset(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	Logf("path %s end", strings.ToUpper(home))
	Logf(`rule \device\harddiskvolume7%s end`, strings.ToLower(home[len(filepath.VolumeName(home)):]))
	Changed("k", "same")
	Changed("k", "same")
	text := Text(1 << 20)
	if strings.Contains(strings.ToLower(text), strings.ToLower(home[len(filepath.VolumeName(home)):])) ||
		!strings.Contains(text, "path ~ end") || !strings.Contains(text, "rule ~ end") {
		t.Errorf("the user's folder is in the log: %q", text)
	}
	if strings.Count(text, "same") != 1 {
		t.Errorf("an unchanged line was repeated: %q", text)
	}
	for range 2 * maxLines {
		Logf("filler")
	}
	if got, _ := Since(0); len(got) > maxLines {
		t.Errorf("%d lines", len(got))
	}
}

func TestSinceGivesEachLineOnce(t *testing.T) {
	reset(t)
	Logf("one")
	got, next := Since(0)
	if len(got) != 1 {
		t.Fatalf("%q", got)
	}
	if got, _ = Since(next); len(got) != 0 {
		t.Errorf("%q came again", got)
	}
	Logf("two")
	if got, _ = Since(next); len(got) != 1 || !strings.HasSuffix(got[0], " two") {
		t.Errorf("%q", got)
	}
}

func TestRepeatsAreCounted(t *testing.T) {
	reset(t)
	for _, id := range []string{"1", "22", "333"} {
		Foreign("xray", "[Error] ["+id+"] failed > EOF")
	}
	Foreign("xray", "other")
	if text := Text(1 << 20); strings.Count(text, "EOF") != 1 || !strings.Contains(text, "2 more times") {
		t.Error(text)
	}
}

func TestLogSurvivesARestart(t *testing.T) {
	folder := t.TempDir()
	reset(t)
	Logf("before the file")
	if err := Open(folder); err != nil {
		t.Fatal(err)
	}
	Logf("first run")
	file.Close()
	lines, first, file = nil, 0, nil
	if err := Open(folder); err != nil {
		t.Fatal(err)
	}
	Logf("second run")
	live, _ := Since(0)
	for _, text := range []string{strings.Join(live, "\n"), Text(1 << 20)} {
		for _, want := range []string{"before the file", "first run", "second run"} {
			if strings.Count(text, want) != 1 {
				t.Errorf("%q is not there once: %q", want, text)
			}
		}
	}
}

func TestFileStaysSmall(t *testing.T) {
	folder := t.TempDir()
	reset(t)
	defer func(old int64) { maxFile = old }(maxFile)
	maxFile = 4000
	if err := Open(folder); err != nil {
		t.Fatal(err)
	}
	for range 500 {
		Logf("a line of some length")
	}
	Logf("newest")
	for _, name := range []string{fileName, oldName} {
		if info, err := os.Stat(filepath.Join(folder, name)); err != nil || info.Size() > maxFile+100 {
			t.Errorf("%s: %v %v", name, info, err)
		}
	}
	if text := Text(1000); len(text) > 1000 || !strings.HasSuffix(text, "newest\n") {
		t.Errorf("%q", text)
	}
}

func TestScrubHidesSitesAndKeys(t *testing.T) {
	home, _ := os.UserHomeDir()
	for _, in := range []string{
		"app/proxyman/outbound: failed to process > proxy/freedom: failed to open connection to tcp:secret.example.com:443 > dial tcp 203.0.113.7:443: refused",
		"app/dns: failed to look up private-site.ir",
		"proxy/vless: tunneling request to udp:[2001:db8::1]:443 via vless://0f0e0d0c-0b0a-0908-0706-050403020100@host.example.org:443?x=y",
		"INFO CONNECT other.example.net:443",
		filepath.Join(home, "x"),
	} {
		out := Scrub(in)
		for _, secret := range []string{"example", "private-site", "203.0.113.7", "2001:db8", "0f0e0d0c", home} {
			if strings.Contains(out, secret) {
				t.Errorf("%q is still in %q", secret, out)
			}
		}
	}
	const keep = "websocket: failed to dial to 104.16.1.2:443 > EOF in chori-core.exe"
	if out := Scrub(keep); out != keep {
		t.Errorf("%q", out)
	}
}
