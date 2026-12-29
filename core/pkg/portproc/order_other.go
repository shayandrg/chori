//go:build !windows && !darwin && (!linux || android)

package portproc

func launchHistory() []use { return nil }

func withWindow() map[int]bool { return nil }

func systemPrograms([]App) func(path string) bool { return nil }

func properCase(path string) string { return path }
