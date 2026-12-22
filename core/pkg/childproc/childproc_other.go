//go:build !windows && !linux

package childproc

import (
	"os"
	"os/exec"
)

func prepare(*exec.Cmd) {}

func adopt(*os.Process) {}
