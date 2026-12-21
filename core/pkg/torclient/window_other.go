//go:build !windows

package torclient

import "os/exec"

func hideWindow(cmd *exec.Cmd) {}
