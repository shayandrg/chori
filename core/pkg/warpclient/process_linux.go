package warpclient

import (
	"os"
	"os/exec"
	"syscall"
)

func prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}

func adopt(*os.Process) {}

func disown(*os.Process) {}

func keepReadable(string) {}

// markSocket keeps a connection out of chori's own tunnel.
func markSocket(mark int) func(string, string, syscall.RawConn) error {
	if mark == 0 {
		return nil
	}
	return func(_, _ string, c syscall.RawConn) error {
		var err error
		if ctrl := c.Control(func(fd uintptr) {
			err = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, mark)
		}); ctrl != nil {
			return ctrl
		}
		return err
	}
}
