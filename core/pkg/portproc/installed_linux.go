//go:build linux && !android

package portproc

import (
	"bufio"
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

func onDisk(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// menuFolders are where apps put their menu entries. The first one that has an
// entry wins, so the user's own changes come first.
func menuFolders() []string {
	home, _ := os.UserHomeDir()
	own := os.Getenv("XDG_DATA_HOME")
	if own == "" {
		own = filepath.Join(home, ".local/share")
	}
	bases := append([]string{own, filepath.Join(home, ".local/share/flatpak/exports/share")}, filepath.SplitList(os.Getenv("XDG_DATA_DIRS"))...)
	bases = append(bases, "/usr/local/share", "/usr/share", "/var/lib/flatpak/exports/share", "/var/lib/snapd/desktop")
	var folders []string
	for _, base := range bases {
		if dir := filepath.Join(base, "applications"); !slices.Contains(folders, dir) {
			folders = append(folders, dir)
		}
	}
	return folders
}

func installed() []App { return menuApps(menuFolders()) }

func menuApps(folders []string) []App {
	var apps []App
	seen := map[string]bool{}
	for _, folder := range folders {
		_ = filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || filepath.Ext(path) != ".desktop" {
				return nil
			}
			rel, _ := filepath.Rel(folder, path)
			id := strings.ReplaceAll(rel, "/", "-")
			if seen[id] {
				return nil
			}
			seen[id] = true
			if data, err := os.ReadFile(path); err == nil {
				if app, ok := menuApp(id, folder, data); ok {
					apps = append(apps, app)
				}
			}
			return nil
		})
	}
	entries := map[string]int{}
	for _, app := range apps {
		entries[app.Path]++
	}
	for i, app := range apps {
		// "nautilus --new-window" is still Files when no other entry starts it.
		if app.Loose && app.onlyFlags && entries[app.Path] == 1 {
			apps[i].Loose = false
		}
	}
	// "LibreOffice" names the program better than "LibreOffice Calc".
	slices.SortStableFunc(apps, func(a, b App) int { return len(a.Label) - len(b.Label) })
	return apps
}

func menuApp(id, folder string, data []byte) (App, bool) {
	entry := menuEntry(data)
	is := func(key string) bool { return strings.EqualFold(entry[key], "true") }
	if entry["Type"] != "Application" || is("NoDisplay") || is("Hidden") || !shownHere(entry) {
		return App{}, false
	}
	if try := entry["TryExec"]; try != "" {
		if _, err := exec.LookPath(try); err != nil {
			return App{}, false
		}
	}
	path, args := program(splitCommand(entry["Exec"]))
	if path == "" {
		return App{}, false
	}
	return App{
		Label: menuName(entry), Path: path, Icon: entry["Icon"], ID: id,
		Loose:  slices.ContainsFunc(args, func(arg string) bool { return !strings.Contains(arg, "%") }),
		System: partOfDesktop(id, folder, entry),
		onlyFlags: !slices.ContainsFunc(args, func(arg string) bool {
			return !strings.HasPrefix(arg, "-") && !strings.Contains(arg, "%")
		}),
	}, true
}

func menuEntry(data []byte) map[string]string {
	entry := map[string]string{}
	inside := false
	lines := bufio.NewScanner(bytes.NewReader(data))
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if strings.HasPrefix(line, "[") {
			inside = line == "[Desktop Entry]"
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if inside && ok && !strings.HasPrefix(line, "#") {
			entry[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	return entry
}

// menuName is the name in the user's language, if the entry has it.
func menuName(entry map[string]string) string {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		lang, _, _ := strings.Cut(os.Getenv(key), ".")
		if lang == "" {
			continue
		}
		short, _, _ := strings.Cut(lang, "_")
		for _, l := range []string{lang, short} {
			if name := entry["Name["+l+"]"]; name != "" {
				return name
			}
		}
		break
	}
	return entry["Name"]
}

func shownHere(entry map[string]string) bool {
	here := strings.Split(os.Getenv("XDG_CURRENT_DESKTOP"), ":")
	names := func(key string) bool {
		return slices.ContainsFunc(strings.Split(entry[key], ";"), func(name string) bool {
			return name != "" && slices.Contains(here, name)
		})
	}
	return (entry["OnlyShowIn"] == "" || names("OnlyShowIn")) && !names("NotShowIn")
}

// partOfDesktop tells the tools of the system, such as its clock and settings,
// from the apps that people think of as such.
func partOfDesktop(id, folder string, entry map[string]string) bool {
	if strings.Contains(folder, "flatpak") || strings.HasPrefix(folder, "/home/") {
		return false
	}
	kinds := strings.Split(entry["Categories"], ";")
	has := func(names ...string) bool {
		return slices.ContainsFunc(kinds, func(kind string) bool { return slices.Contains(names, kind) })
	}
	id = strings.ToLower(id)
	switch {
	case strings.HasPrefix(id, "org.gnome."), strings.HasPrefix(id, "gnome-"), strings.HasPrefix(id, "snap-store"), strings.HasPrefix(id, "yelp"):
		return true
	case strings.HasPrefix(id, "org.kde."):
		return has("System", "Settings", "Utility", "Core")
	}
	return has("System", "Settings", "PackageManager") || strings.EqualFold(entry["Terminal"], "true")
}

// splitCommand splits an Exec line. Quotes keep words together.
func splitCommand(line string) []string {
	var words []string
	word, quoted, started := "", false, false
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == '\\' && i+1 < len(line):
			i++
			word, started = word+string(line[i]), true
		case c == '"':
			quoted, started = !quoted, true
		case c == ' ' && !quoted:
			if started {
				words = append(words, word)
			}
			word, started = "", false
		default:
			word, started = word+string(c), true
		}
	}
	if started {
		words = append(words, word)
	}
	return words
}

// program finds the file that really runs, as the kernel names a process after
// it, and returns the arguments for the app itself.
func program(command []string) (string, []string) {
	if len(command) > 0 && filepath.Base(command[0]) == "env" {
		command = command[1:]
		for len(command) > 0 && strings.Contains(command[0], "=") {
			command = command[1:]
		}
	}
	if len(command) == 0 {
		return "", nil
	}
	args := command[1:]
	switch filepath.Base(command[0]) {
	case "flatpak":
		return flatpakProgram(args), nil
	case "snap":
		if len(args) > 1 && args[0] == "run" {
			return snapProgram(args[1]), args[2:]
		}
		return "", nil
	}
	path, err := exec.LookPath(command[0])
	if err != nil {
		return "", nil
	}
	if filepath.Dir(path) == "/snap/bin" {
		return snapProgram(filepath.Base(path)), args
	}
	path = behind(path, "", 0)
	if interpreter.MatchString(filepath.Base(path)) {
		return "", nil
	}
	return path, args
}

// Selecting one of these would select every script on the computer.
var interpreter = regexp.MustCompile(`^(sh|dash|bash|zsh|busybox|env|sudo|pkexec|xdg-open|gjs(-console)?|(python|perl|ruby)[\d.]*)$`)

var (
	flatpakRoots = func() []string {
		home, _ := os.UserHomeDir()
		return []string{filepath.Join(home, ".local/share/flatpak"), "/var/lib/flatpak"}
	}
	snapRoot = "/snap"
)

func flatpakProgram(args []string) string {
	command := ""
	for _, arg := range args {
		if name, ok := strings.CutPrefix(arg, "--command="); ok {
			command = name
			continue
		}
		if strings.HasPrefix(arg, "-") || arg == "run" {
			continue
		}
		for _, root := range flatpakRoots() {
			files := filepath.Join(root, "app", arg, "current/active/files")
			if path := behind(filepath.Join(files, "bin", filepath.Base(command)), files, 0); path != "" {
				return path
			}
		}
		return ""
	}
	return ""
}

// snapProgram takes a name such as "firefox" or "libreoffice.writer".
func snapProgram(name string) string {
	snap, app, ok := strings.Cut(name, ".")
	if !ok {
		app = snap
	}
	root, err := filepath.EvalSymlinks(filepath.Join(snapRoot, snap, "current"))
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(root, "meta/snap.yaml"))
	if err != nil {
		return ""
	}
	command := splitCommand(snapCommand(data, app))
	for _, word := range command {
		// A command can start with a wrapper that gets the program as an argument.
		path := filepath.Join(root, strings.TrimPrefix(strings.TrimPrefix(word, "$SNAP"), "/"))
		if real := behind(path, root, 0); real != "" {
			return real
		}
	}
	return ""
}

// snapCommand reads apps.<app>.command. The file is made by a tool, so its
// indentation is regular.
func snapCommand(data []byte, app string) string {
	inApps, inApp := false, false
	appIndent := -1
	for line := range strings.Lines(string(data)) {
		text := strings.TrimSpace(line)
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		switch {
		case indent == 0:
			inApps, inApp, appIndent = text == "apps:", false, -1
		case inApps && (appIndent < 0 || indent == appIndent):
			appIndent = indent
			inApp = strings.Trim(strings.TrimSuffix(text, ":"), `"'`) == app
		case inApp:
			if command, ok := strings.CutPrefix(text, "command:"); ok {
				return strings.Trim(strings.TrimSpace(command), `"'`)
			}
		}
	}
	return ""
}

var scriptPath = regexp.MustCompile("(?:\\$\\{?\\w+\\}?|\\$\\([^)]*\\)|`[^`]*`)?\"?(?:/[\\w.+@-]+)+")

// behind follows links and shell scripts to a program. root is the folder that
// a sandboxed app sees as its own, or "".
func behind(path, root string, depth int) string {
	path, err := filepath.EvalSymlinks(path)
	if err != nil || depth > 4 {
		return ""
	}
	// Opening a pipe would wait for a program at its other end.
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
		return ""
	}
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	head := make([]byte, 64<<10)
	n, _ := file.Read(head)
	head = head[:n]
	if bytes.HasPrefix(head, []byte("\x7fELF")) {
		return path
	}
	// Programs in Python and the like all run under the interpreter's name.
	if !isShellScript(head) {
		return ""
	}
	dir, name := filepath.Dir(path), strings.TrimSuffix(filepath.Base(path), ".sh")
	for _, near := range []string{name + ".bin", name + "-bin"} {
		if real := behind(filepath.Join(dir, near), root, depth+1); real != "" {
			return real
		}
	}
	lines := strings.Split(string(head), "\n")
	slices.Reverse(lines) // a wrapper starts the program at its end
	for _, onlyExec := range []bool{true, false} {
		for _, line := range lines {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "#") || onlyExec != strings.Contains(line, "exec ") {
				continue
			}
			for _, word := range scriptPath.FindAllString(line, -1) {
				real := scriptTarget(word, dir, root, depth)
				if real == "" || real == path {
					continue
				}
				if alike := alikeNames(name, filepath.Base(real)); alike || onlyExec && !commonTool(real) {
					return real
				}
			}
		}
	}
	return ""
}

func isShellScript(head []byte) bool {
	first, _, _ := strings.Cut(string(head), "\n")
	words := strings.Fields(strings.TrimPrefix(first, "#!"))
	if !strings.HasPrefix(first, "#!") || len(words) == 0 {
		return false
	}
	if filepath.Base(words[0]) == "env" && len(words) > 1 {
		words = words[1:]
	}
	return slices.Contains([]string{"sh", "bash", "dash", "zsh"}, filepath.Base(words[0]))
}

func scriptTarget(word, dir, root string, depth int) string {
	at := strings.IndexByte(word, '/')
	if i := strings.LastIndexAny(word, "})`\""); i >= 0 {
		at = i + strings.IndexByte(word[i:], '/')
	}
	rest := word[at:]
	places := []string{rest}
	if at > 0 {
		places = []string{filepath.Join(dir, rest)} // most often a variable with the script's folder
	}
	if root != "" {
		places = append(places, filepath.Join(root, rest), filepath.Join(root, strings.TrimPrefix(rest, "/app")))
	}
	for _, place := range places {
		if real := behind(place, root, depth+1); real != "" {
			return real
		}
	}
	return ""
}

func alikeNames(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	return strings.Contains(a, b) || strings.Contains(b, a)
}

func commonTool(path string) bool {
	return slices.Contains([]string{"/bin", "/usr/bin", "/sbin", "/usr/sbin"}, filepath.Dir(path))
}
