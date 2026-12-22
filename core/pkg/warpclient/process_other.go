//go:build !windows && !linux

package warpclient

import (
	"os"
	"os/exec"
	"syscall"
)

func prepare(*exec.Cmd) {}

func adopt(*os.Process) {}

func keepReadable(string) {}

func markSocket(int) func(string, string, syscall.RawConn) error { return nil }
