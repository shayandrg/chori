//go:build !windows

package portproc

import "os"

func installed() []App { return nil }

func onDisk(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
