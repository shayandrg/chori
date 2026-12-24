//go:build !windows

package portproc

func launchHistory() []use { return nil }

func withWindow() map[int]bool { return nil }

func systemPrograms() func(path string) bool { return nil }

func properCase(path string) string { return path }
