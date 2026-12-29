//go:build !windows && !linux && !darwin

package childproc

import (
	"os"
	"os/exec"
)

func prepare(*exec.Cmd) {}

func adopt(*os.Process) {}

func disown(*os.Process) {}
