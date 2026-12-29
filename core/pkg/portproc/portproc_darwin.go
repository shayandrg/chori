package portproc

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
	"golang.org/x/sys/unix"
)

func findProcesses(port int) ([]model.PortProcess, error) {
	byPID := map[int]int{}
	var out []model.PortProcess
	for _, protocol := range []string{"tcp", "udp"} {
		table, err := sockets(protocol == "tcp")
		if err != nil {
			return nil, err
		}
		for _, s := range table {
			if int(s.local.Port()) != port || s.pid <= 0 || protocol == "tcp" && s.remote.Port() != 0 {
				continue
			}
			if i, ok := byPID[s.pid]; ok {
				if !strings.Contains(out[i].Protocol, protocol) {
					out[i].Protocol += "/" + protocol
				}
				continue
			}
			byPID[s.pid] = len(out)
			path := programPath(s.pid)
			name := filepath.Base(path)
			if path == "" {
				name = fmt.Sprintf("PID %d", s.pid)
			}
			out = append(out, model.PortProcess{
				PID: s.pid, Name: name, ExePath: path, Protocol: protocol, LocalAddr: s.local.String(),
			})
		}
	}
	return out, nil
}

func killProcess(pid int) error {
	if pid <= 0 {
		return fmt.Errorf("invalid PID %d", pid)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		return err
	}
	for until := time.Now().Add(2 * time.Second); time.Now().Before(until); time.Sleep(50 * time.Millisecond) {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			break
		}
	}
	return nil
}

func isAccessDenied(err error) bool {
	return errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES)
}

// Running lists the programs that run on this Mac, except this one.
func Running() ([]Process, error) {
	table, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	self := os.Getpid()
	var out []Process
	for i := range table {
		pid := int(table[i].Proc.P_pid)
		if pid <= 1 || pid == self {
			continue
		}
		path := programPath(pid)
		name := filepath.Base(path)
		if path == "" {
			name = unix.ByteSliceToString(table[i].Proc.P_comm[:])
		}
		if name == "" {
			continue
		}
		out = append(out, Process{PID: pid, Parent: int(table[i].Eproc.Ppid), Name: name, Path: path})
	}
	return out, nil
}
