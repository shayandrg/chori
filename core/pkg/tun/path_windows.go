package tun

import (
	"strings"

	"github.com/tailscale/wf"
	"golang.org/x/sys/windows"
)

// realPath resolves short names such as PROGRA~1 and linked folders. Without
// that, one program has several paths and the firewall knows it by another.
func realPath(path string) string {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	h, err := windows.CreateFile(name, 0, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return path
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	if err != nil || n == 0 || int(n) >= len(buf) {
		return path
	}
	real := windows.UTF16ToString(buf[:n])
	if share, ok := strings.CutPrefix(real, `\\?\UNC\`); ok {
		return `\\` + share
	}
	return strings.TrimPrefix(real, `\\?\`)
}

// appIDs returns what the firewall may call a program: by its real path, and by
// the one it was started with.
func appIDs(path string) ([]string, error) {
	id, err := wf.AppID(realPath(path))
	if err != nil {
		return nil, err
	}
	ids := []string{id}
	if other, err := wf.AppID(path); err == nil && other != id {
		ids = append(ids, other)
	}
	return ids, nil
}
