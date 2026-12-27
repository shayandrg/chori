package portproc

import (
	"encoding/binary"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// launchHistory reads what the Start menu knows about the user's programs.
func launchHistory() []use {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Explorer\UserAssist\{CEBFF5CD-ACE2-4F4F-9178-9926F41749EA}\Count`, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer key.Close()
	names, _ := key.ReadValueNames(-1)
	folders := map[string]string{}
	var uses []use
	for _, name := range names {
		if data, _, err := key.GetBinaryValue(name); err == nil {
			if u, ok := parseUse(name, data, folders); ok {
				uses = append(uses, u)
			}
		}
	}
	return uses
}

// parseUse decodes a value. Its name is in ROT13, and a path in it may start
// with the ID of a known folder.
func parseUse(name string, data []byte, folders map[string]string) (use, bool) {
	if len(data) < 68 {
		return use{}, false
	}
	id := strings.ToLower(strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return 'a' + (r-'a'+13)%26
		case r >= 'A' && r <= 'Z':
			return 'A' + (r-'A'+13)%26
		}
		return r
	}, name))
	if folder, rest, ok := strings.Cut(id, `}\`); ok && strings.HasPrefix(folder, "{") {
		path, seen := folders[folder]
		if !seen {
			if guid, err := windows.GUIDFromString(folder + "}"); err == nil {
				path, _ = windows.KnownFolderPath((*windows.KNOWNFOLDERID)(&guid), 0)
			}
			folders[folder] = path
		}
		if path == "" {
			return use{}, false
		}
		id = strings.ToLower(path) + `\` + rest
	}
	if strings.Contains(id, `\`) && !strings.HasSuffix(id, ".exe") {
		return use{}, false
	}
	u := use{ID: id}
	at := windows.Filetime{LowDateTime: binary.LittleEndian.Uint32(data[60:]), HighDateTime: binary.LittleEndian.Uint32(data[64:])}
	if at.LowDateTime != 0 || at.HighDateTime != 0 {
		u.At = at.Nanoseconds() / 1e9
	}
	return u, true
}

// properCase returns the path as it is written on the disk.
func properCase(path string) string {
	short, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	h, err := windows.CreateFile(short, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return path
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	if err != nil || n == 0 || int(n) >= len(buf) {
		return path
	}
	return strings.TrimPrefix(windows.UTF16ToString(buf[:n]), `\\?\`)
}

// systemPrograms returns a check for programs that come with Windows.
func systemPrograms([]App) func(path string) bool {
	shipped := map[string]bool{}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Appx\AppxAllUserStore\Applications`, registry.ENUMERATE_SUB_KEYS)
	if err == nil {
		defer key.Close()
		names, _ := key.ReadSubKeyNames(-1)
		for _, name := range names {
			shipped[packageFamily(name)] = true
		}
	}
	return func(path string) bool { return ofSystem(path, shipped) }
}

func ofSystem(path string, shipped map[string]bool) bool {
	if path == "" {
		return true // Windows hides only its own
	}
	path = pathKey(path)
	if len(path) < 3 {
		return false
	}
	rest := path[2:]
	if inWindows(path) || strings.HasPrefix(rest, "/programdata/microsoft/") {
		return true
	}
	folder, ok := strings.CutPrefix(rest, "/program files/")
	if !ok {
		if folder, ok = strings.CutPrefix(rest, "/program files (x86)/"); !ok {
			return false
		}
	}
	if name, ok := strings.CutPrefix(folder, "windowsapps/"); ok {
		name, _, _ = strings.Cut(name, "/")
		family := packageFamily(name)
		switch family {
		case "msteams_8wekyb3d8bbwe", "microsoft.outlookforwindows_8wekyb3d8bbwe", "microsoft.gamingapp_8wekyb3d8bbwe", "microsoft.powershell_8wekyb3d8bbwe":
			return false // apps that people do pick for a VPN
		}
		byMicrosoft := strings.HasSuffix(family, "_8wekyb3d8bbwe") || strings.HasSuffix(family, "_cw5n1h2txyewy") || family == "clipchamp.clipchamp_yxz26nhyzhsrt"
		return byMicrosoft && shipped[family]
	}
	return strings.HasPrefix(folder, "windows ") || strings.HasPrefix(folder, "hyper-v/") || strings.HasPrefix(folder, "internet explorer/") || strings.HasPrefix(folder, "common files/microsoft shared/")
}

// packageFamily shortens "Name_1.2.3.4_x64__publisher" to "name_publisher".
func packageFamily(full string) string {
	parts := strings.Split(strings.ToLower(full), "_")
	return parts[0] + "_" + parts[len(parts)-1]
}

var (
	user32           = windows.NewLazySystemDLL("user32.dll")
	textLength       = user32.NewProc("GetWindowTextLengthW")
	windowLong       = user32.NewProc("GetWindowLongW")
	enumChildWindows = user32.NewProc("EnumChildWindows")

	// Go never frees a callback, so there is one of each.
	eachWindow = syscall.NewCallback(addWindow)
	eachChild  = syscall.NewCallback(addChild)

	windowMu    sync.Mutex
	windowOwner map[int]bool
)

// withWindow returns the processes that have a window, also a minimized one.
func withWindow() map[int]bool {
	windowMu.Lock()
	defer windowMu.Unlock()
	windowOwner = map[int]bool{}
	_ = windows.EnumWindows(eachWindow, nil)
	return windowOwner
}

func addWindow(h windows.HWND, _ uintptr) uintptr {
	const (
		exStyle    = -20
		toolWindow = 0x80
	)
	if !windows.IsWindowVisible(h) {
		return 1
	}
	if n, _, _ := textLength.Call(uintptr(h)); n == 0 {
		return 1
	}
	index := int32(exStyle)
	if style, _, _ := windowLong.Call(uintptr(h), uintptr(index)); style&toolWindow != 0 {
		return 1
	}
	// Windows keeps hidden windows of its own apps around.
	var cloaked uint32
	if windows.DwmGetWindowAttribute(h, windows.DWMWA_CLOAKED, unsafe.Pointer(&cloaked), 4) == nil && cloaked != 0 {
		return 1
	}
	var class [64]uint16
	n, _ := windows.GetClassName(h, &class[0], int32(len(class)))
	if windows.UTF16ToString(class[:n]) == "ApplicationFrameWindow" {
		// The frame belongs to Windows, and what is in it to the app.
		enumChildWindows.Call(uintptr(h), eachChild, 0)
		return 1
	}
	return addChild(h, 0)
}

func addChild(h windows.HWND, _ uintptr) uintptr {
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(h, &pid); err == nil {
		windowOwner[int(pid)] = true
	}
	return 1
}
