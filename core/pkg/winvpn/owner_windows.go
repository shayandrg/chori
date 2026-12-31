package winvpn

import (
	"encoding/binary"
	"net/netip"
	"os"
	"syscall"
	"time"
	"unsafe"

	"github.com/choriconnect/chori-core/pkg/childproc"
	"github.com/choriconnect/chori-core/pkg/torclient"
	"github.com/choriconnect/chori-core/pkg/warpclient"
	"golang.org/x/sys/windows"
)

var (
	iphlpapi                = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTcpTable = iphlpapi.NewProc("GetExtendedTcpTable")
	procGetExtendedUdpTable = iphlpapi.NewProc("GetExtendedUdpTable")
)

const (
	tcpTableOwnerPIDAll = 5
	udpTableOwnerPID    = 1
)

// socketTable tells where the fields of a row in one of Windows' tables are.
type socketTable struct {
	proc                 *windows.LazyProc
	class                uintptr
	family               uintptr
	size, ip, port, pid  int
	remoteIP, remotePort int // 0 in the UDP tables
}

var (
	tcp4 = socketTable{procGetExtendedTcpTable, tcpTableOwnerPIDAll, windows.AF_INET, 24, 4, 8, 20, 12, 16}
	tcp6 = socketTable{procGetExtendedTcpTable, tcpTableOwnerPIDAll, windows.AF_INET6, 56, 0, 20, 52, 24, 44}
	udp4 = socketTable{procGetExtendedUdpTable, udpTableOwnerPID, windows.AF_INET, 12, 0, 4, 8, 0, 0}
	udp6 = socketTable{procGetExtendedUdpTable, udpTableOwnerPID, windows.AF_INET6, 28, 0, 20, 24, 0, 0}
)

// ownerOf finds the process behind a connection. A closed TCP connection
// belongs to process 0, and so does one that Windows tells nothing about.
func ownerOf(proto uint8, src, dst netip.AddrPort) (pid uint32, ok bool) {
	tables := []socketTable{tcp4}
	switch {
	case proto == ProtoTCP && !src.Addr().Is4():
		tables = []socketTable{tcp6}
	case proto == ProtoUDP && src.Addr().Is4():
		// A socket that takes both families is only in the IPv6 table.
		tables = []socketTable{udp4, udp6}
	case proto == ProtoUDP:
		tables = []socketTable{udp6}
	}
	return ownerIn(tables, src, dst)
}

func ownerIn(tables []socketTable, src, dst netip.AddrPort) (pid uint32, ok bool) {
	for _, t := range tables {
		rows, err := t.read()
		for try := 1; err != nil && try < ownerTries; try++ {
			time.Sleep(ownerPause)
			rows, err = t.read()
		}
		if err != nil {
			return 0, true // "no owner" would mean a virtual machine
		}
		if pid, ok := t.find(rows, src, dst); ok {
			return pid, true
		}
	}
	return 0, false
}

func (t socketTable) read() ([]byte, error) {
	size := uint32(16 << 10)
	for {
		size += 4 << 10 // new sockets can appear between two calls
		buf := make([]byte, size)
		r, _, _ := t.proc.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, t.family, t.class, 0)
		switch syscall.Errno(r) {
		case 0:
			count := int(binary.LittleEndian.Uint32(buf))
			return buf[4:min(len(buf), 4+count*t.size)], nil
		case windows.ERROR_INSUFFICIENT_BUFFER:
		case windows.ERROR_NOT_SUPPORTED:
			return nil, nil // this PC has no IPv6
		default:
			return nil, syscall.Errno(r)
		}
	}
}

func (t socketTable) find(rows []byte, src, dst netip.AddrPort) (pid uint32, ok bool) {
	for ; len(rows) >= t.size; rows = rows[t.size:] {
		if binary.BigEndian.Uint16(rows[t.port:]) != src.Port() {
			continue
		}
		local := t.addr(rows[t.ip:])
		if t.remotePort > 0 {
			if local == src.Addr() && t.addr(rows[t.remoteIP:]) == dst.Addr() &&
				binary.BigEndian.Uint16(rows[t.remotePort:]) == dst.Port() {
				return binary.LittleEndian.Uint32(rows[t.pid:]), true
			}
			continue
		}
		if local == src.Addr() {
			return binary.LittleEndian.Uint32(rows[t.pid:]), true
		}
		if local.IsUnspecified() {
			pid, ok = binary.LittleEndian.Uint32(rows[t.pid:]), true
		}
	}
	return pid, ok
}

func (t socketTable) addr(b []byte) netip.Addr {
	if t.family == windows.AF_INET {
		return netip.AddrFrom4([4]byte(b[:4]))
	}
	return netip.AddrFrom16([16]byte(b[:16])).Unmap()
}

// ownProgram covers chori and the helpers that carry the tunnel itself.
func ownProgram(pid uint32) bool {
	return pid == uint32(os.Getpid()) || torclient.Owns(pid) || warpclient.Owns(pid) || childproc.Owns(pid)
}

// programPath returns "" for a process that is gone.
func programPath(pid uint32) string {
	if pid == 4 {
		return "System"
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:size])
}
