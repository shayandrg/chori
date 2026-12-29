package portproc

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"slices"
	"unsafe"

	"github.com/choriconnect/chori-core/pkg/applog"
	"golang.org/x/sys/unix"
)

// socket is one row of the kernel's socket table.
type socket struct {
	local, remote netip.AddrPort
	pid           int
	principal     int // the process that pid works for, 0 if none
}

// sockets reads the table that netstat -v shows. It covers every user.
func sockets(tcp bool) ([]socket, error) {
	name := "net.inet.udp.pcblist_n"
	if tcp {
		name = "net.inet.tcp.pcblist_n"
	}
	table, err := unix.SysctlRaw(name)
	if err != nil {
		return nil, err
	}
	return parseSockets(table), nil
}

// parseSockets reads records that start with their length and kind. An inpcb
// record begins each socket. XNU packs these structs to 4 bytes.
func parseSockets(table []byte) []socket {
	const (
		kindSocket = 0x001
		kindInpcb  = 0x010
		usesIPv4   = 0x1
	)
	le := binary.LittleEndian
	var all []socket
	if len(table) < 4 {
		return nil
	}
	for at := int(le.Uint32(table)); at+8 <= len(table); {
		size, kind := int(le.Uint32(table[at:])), le.Uint32(table[at+4:])
		if size <= 24 || at+size > len(table) {
			break // the closing header
		}
		record := table[at : at+size]
		switch {
		case kind == kindInpcb && size >= 80:
			ip := func(offset int) netip.Addr {
				if record[44]&usesIPv4 != 0 {
					return netip.AddrFrom4([4]byte(record[offset+12:]))
				}
				return netip.AddrFrom16([16]byte(record[offset:])).Unmap()
			}
			all = append(all, socket{
				remote: netip.AddrPortFrom(ip(48), binary.BigEndian.Uint16(record[16:])),
				local:  netip.AddrPortFrom(ip(64), binary.BigEndian.Uint16(record[18:])),
			})
		case kind == kindSocket && size >= 76 && len(all) > 0:
			last := &all[len(all)-1]
			last.pid = int(int32(le.Uint32(record[68:])))
			if principal := int(int32(le.Uint32(record[72:]))); principal != last.pid {
				last.principal = principal
			}
		}
		at += (size + 7) &^ 7
	}
	return all
}

// Owner is the process behind a connection.
type Owner struct {
	PID int
	// Programs has its program, and the ones that it works for: Safari's
	// connections belong to a service of macOS.
	Programs []string
}

// OwnerOf finds who holds the connection from src to dst. PID is 0 if nobody
// does any more.
func OwnerOf(tcp bool, src, dst netip.AddrPort) Owner {
	table, err := sockets(tcp)
	found, ok := matching(table, src, dst)
	applog.Changed(fmt.Sprint("owners ", tcp), "programs behind connections can be found, TCP=%v: %v, error %v", tcp, ok, err)
	if !ok {
		return Owner{}
	}
	owner := Owner{PID: found.pid}
	for _, pid := range []int{found.pid, found.principal, responsibleFor(found.pid)} {
		if path := programPath(pid); path != "" && !slices.Contains(owner.Programs, path) {
			owner.Programs = append(owner.Programs, path)
		}
	}
	return owner
}

func matching(table []socket, src, dst netip.AddrPort) (socket, bool) {
	var found socket
	best := 0
	for _, s := range table {
		if s.local.Port() != src.Port() {
			continue
		}
		points := 1
		switch {
		case s.remote == dst:
			points += 4
		case s.remote.Port() != 0:
			continue // connected to someone else
		}
		switch {
		case s.local.Addr() == src.Addr():
			points += 2
		case !s.local.Addr().IsUnspecified():
			continue
		}
		if points > best {
			found, best = s, points
		}
	}
	return found, best > 0
}

// programPath needs no rights, also for programs of other users.
func programPath(pid int) string {
	const callPidInfo, pathInfo = 2, 11
	if pid <= 0 {
		return ""
	}
	buf := make([]byte, 4096)
	_, _, errno := unix.Syscall6(unix.SYS_PROC_INFO, callPidInfo, uintptr(pid), pathInfo, 0,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if errno != 0 {
		return ""
	}
	return unix.ByteSliceToString(buf)
}
