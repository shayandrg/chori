//go:build linux && !android

package portproc

import (
	"bufio"
	"encoding/hex"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Socket is a connection of a program on this PC. Path is empty when this user
// may not see the program.
type Socket struct {
	UID       int
	Path      string
	StartedBy []string // the programs that started it, the nearest first
}

// Owner finds the socket behind a TCP or UDP connection.
func Owner(network string, from, to netip.AddrPort) (Socket, bool) {
	for try := 0; ; try++ {
		uid, inode, found := findSocket(network, from, to)
		s := Socket{UID: uid}
		if found {
			var pid string
			if pid, s.Path = holderOf(inode); s.Path != "" {
				s.StartedBy = startersOf(pid)
			}
		}
		// A socket that is changing hands is missing for a moment.
		if s.Path != "" || try == 2 || found && uid != os.Getuid() && os.Getuid() != 0 {
			return s, found
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func findSocket(network string, from, to netip.AddrPort) (uid int, inode string, found bool) {
	best := 0
	// Many programs use IPv6 sockets for IPv4 connections too.
	for _, file := range []string{"/proc/net/" + network, "/proc/net/" + network + "6"} {
		f, err := os.Open(file)
		if err != nil {
			continue
		}
		lines := bufio.NewScanner(f)
		for lines.Scan() {
			fields := strings.Fields(lines.Text())
			if len(fields) < 10 || fields[9] == "0" {
				continue
			}
			local, ok := procAddr(fields[1])
			if !ok || local.Port() != from.Port() {
				continue
			}
			remote, _ := procAddr(fields[2])
			score := 0
			switch {
			case local.Addr() == from.Addr() && remote == to:
				score = 3
			case network == "udp" && remote.Port() == 0 && local.Addr() == from.Addr():
				score = 2
			case network == "udp" && remote.Port() == 0 && local.Addr().IsUnspecified():
				score = 1
			}
			if score > best {
				best, inode, found = score, fields[9], true
				uid, _ = strconv.Atoi(fields[7])
			}
		}
		f.Close()
	}
	return uid, inode, found
}

func procAddr(s string) (netip.AddrPort, bool) {
	host, port, _ := strings.Cut(s, ":")
	raw, err := hex.DecodeString(host)
	if err != nil || len(raw)%4 != 0 {
		return netip.AddrPort{}, false
	}
	for word := range slices.Chunk(raw, 4) {
		slices.Reverse(word)
	}
	addr, ok := netip.AddrFromSlice(raw)
	p, err := strconv.ParseUint(port, 16, 16)
	return netip.AddrPortFrom(addr.Unmap(), uint16(p)), ok && err == nil
}

// recent holds the programs found last, as an app opens many connections and a
// search through all programs is slow.
var recent struct {
	sync.Mutex
	pids []string
}

func holderOf(inode string) (pid, path string) {
	recent.Lock()
	first := slices.Clone(recent.pids)
	recent.Unlock()
	target := "socket:[" + inode + "]"
	for _, pid := range first {
		if path := holds(pid, target); path != "" {
			return pid, path
		}
	}
	entries, _ := os.ReadDir("/proc")
	for _, entry := range entries {
		pid := entry.Name()
		if pid[0] < '0' || pid[0] > '9' || slices.Contains(first, pid) {
			continue
		}
		if path := holds(pid, target); path != "" {
			recent.Lock()
			recent.pids = append([]string{pid}, recent.pids[:min(len(recent.pids), 15)]...)
			recent.Unlock()
			return pid, path
		}
	}
	return "", ""
}

func startersOf(pid string) []string {
	var paths []string
	id, _ := strconv.Atoi(pid)
	for id = parentOf(id); id > 1 && len(paths) < 32; id = parentOf(id) {
		if path := programAt(strconv.Itoa(id)); path != "" {
			paths = append(paths, path)
		}
	}
	return paths
}

func programAt(pid string) string {
	path, _ := os.Readlink(filepath.Join("/proc", pid, "exe"))
	return strings.TrimSuffix(path, " (deleted)")
}

func holds(pid, target string) string {
	dir := filepath.Join("/proc", pid, "fd")
	fds, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, fd := range fds {
		if link, _ := os.Readlink(filepath.Join(dir, fd.Name())); link == target {
			return programAt(pid)
		}
	}
	return ""
}
