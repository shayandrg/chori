// Package applog is the one log of chori. Everything that happens goes here at
// once, and into a file, so nothing is lost if chori is killed.
package applog

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	maxLines = 3000
	fileName = "chori.log"
	oldName  = "chori.old.log"
)

// Tests lower it.
var maxFile = int64(2 << 20)

// Run tells the runs of chori apart, because each numbers its lines anew.
var Run = time.Now().UnixMilli()

var (
	mu    sync.Mutex
	lines []string
	first int64 // the number of lines[0]
	last  = map[string]string{}

	dir  string
	file *os.File
	size int64

	repeated string
	repeats  int

	userHome = sync.OnceValue(func() *regexp.Regexp {
		home, err := os.UserHomeDir()
		if err != nil || len(home) < 4 {
			return nil
		}
		// The firewall writes \device\harddiskvolume3 for a drive letter.
		volume := filepath.VolumeName(home)
		return regexp.MustCompile(`(?i)([a-z]:|\\device\\harddiskvolume\d+)?` + regexp.QuoteMeta(home[len(volume):]))
	})
)

// Open keeps the log in folder from now on, after the lines of earlier runs.
func Open(folder string) error {
	mu.Lock()
	defer mu.Unlock()
	if folder == "" || file != nil {
		return nil
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	dir = folder
	if err := openLocked(); err != nil {
		return err
	}
	earlier := strings.Split(strings.TrimRight(tailLocked(256<<10), "\n"), "\n")
	if early := strings.Join(lines, "\n"); early != "" {
		_, _ = file.WriteString(early + "\n")
	}
	if earlier[0] != "" {
		lines = append(earlier[max(0, len(earlier)-maxLines/2):], lines...)
	}
	return nil
}

func openLocked() (err error) {
	file, err = os.OpenFile(filepath.Join(dir, fileName), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		file = nil
		return err
	}
	size = 0
	if info, statErr := file.Stat(); statErr == nil {
		size = info.Size()
	}
	return nil
}

func addLocked(text string) {
	line := time.Now().Format("2006-01-02 15:04:05.000 ") + text
	if len(lines) >= maxLines {
		drop := maxLines / 10
		lines = append(lines[:0], lines[drop:]...)
		first += int64(drop)
	}
	lines = append(lines, line)
	if file == nil {
		return
	}
	n, _ := file.WriteString(line + "\n")
	if size += int64(n); size < maxFile {
		return
	}
	file.Close()
	// Fails while another chori has the file open. It is tried again later.
	_ = os.Rename(filepath.Join(dir, fileName), filepath.Join(dir, oldName))
	if openLocked() == nil && size >= maxFile {
		size = 0
	}
}

func flushLocked() {
	if repeats > 0 {
		n := repeats
		repeats = 0
		addLocked(fmt.Sprintf("(the line above came %d more times)", n))
	}
}

// Logf adds a line. The name of the user's folder is left out.
func Logf(format string, args ...any) {
	text := HideUser(strings.TrimRight(fmt.Sprintf(format, args...), "\r\n"))
	mu.Lock()
	defer mu.Unlock()
	flushLocked()
	repeated = ""
	addLocked(text)
}

var connectionID = regexp.MustCompile(`\[\d+\] `)

// Foreign adds a line that chori did not word itself, so it can name sites. A
// dead connection makes the same line many times, which are only counted.
func Foreign(source, text string) {
	text = source + ": " + Scrub(strings.TrimRight(text, "\r\n"))
	key := connectionID.ReplaceAllString(text, "")
	mu.Lock()
	defer mu.Unlock()
	if key == repeated {
		repeats++
		return
	}
	flushLocked()
	repeated = key
	addLocked(text)
}

// HideUser replaces the path of the user's folder, which often holds their name.
func HideUser(text string) string {
	if home := userHome(); home != nil {
		return home.ReplaceAllLiteralString(text, "~")
	}
	return text
}

var (
	links     = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s"'<>]+`)
	ids       = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	targets   = regexp.MustCompile(`(?i)\b(tcp|udp):(\[[0-9a-f:.]+\]|[^\s:"\\]+):(\d+)`)
	names     = regexp.MustCompile(`(?i)\b(?:[a-z0-9_-]+\.)+[a-z][a-z0-9-]*[a-z]\b`)
	ownFiles  = regexp.MustCompile(`(?i)\.(exe|dll|dart|go)$`)
	addresses = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b|\[[0-9a-fA-F:]*:[0-9a-fA-F:.]*\]`)
)

// HideAccess removes what gives access to the user's account.
func HideAccess(text string) string {
	return links.ReplaceAllString(ids.ReplaceAllString(HideUser(text), "<id>"), "<link>")
}

// Scrub also removes what the user visits. The addresses of chori's own servers
// stay.
func Scrub(text string) string {
	text = targets.ReplaceAllString(HideAccess(text), "$1:<address>:$3")
	text = names.ReplaceAllStringFunc(text, func(name string) string {
		if ownFiles.MatchString(name) {
			return name
		}
		return "<name>"
	})
	// Connections past the VPN go straight to what an app asked for.
	if strings.Contains(text, "freedom") {
		text = addresses.ReplaceAllString(text, "<address>")
	}
	return text
}

// Changed adds a line only if it differs from the last one with this key.
func Changed(key, format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	mu.Lock()
	same := last[key] == text
	last[key] = text
	mu.Unlock()
	if !same {
		Logf("%s", text)
	}
}

// Step logs how a step went and how long it took, and returns err.
func Step(name string, began time.Time, err error) error {
	took := time.Since(began).Round(time.Millisecond)
	if err != nil {
		Logf("%s: FAILED after %v: %v", name, took, err)
	} else {
		Logf("%s: ok, %v", name, took)
	}
	return err
}

// Since returns the lines from number n on, and the number to ask for next.
func Since(n int64) ([]string, int64) {
	mu.Lock()
	defer mu.Unlock()
	flushLocked()
	next := first + int64(len(lines))
	if n < first || n > next {
		n = first
	}
	return append([]string{}, lines[n-first:]...), next
}

// Text returns the newest part of the log, at most limit bytes.
func Text(limit int) string {
	mu.Lock()
	defer mu.Unlock()
	flushLocked()
	if file != nil {
		return tailLocked(limit)
	}
	return tail(strings.Join(lines, "\n")+"\n", limit)
}

func tailLocked(limit int) string {
	now, _ := os.ReadFile(filepath.Join(dir, fileName))
	if len(now) < limit {
		old, _ := os.ReadFile(filepath.Join(dir, oldName))
		now = append(old, now...)
	}
	return tail(string(now), limit)
}

func tail(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	_, text, _ = strings.Cut(text[len(text)-limit:], "\n")
	return text
}

// Writer takes the messages of libraries that use Go's own log.
type Writer struct{}

func (Writer) Write(p []byte) (int, error) {
	Foreign("core", string(p))
	return len(p), nil
}
