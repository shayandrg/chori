//go:build !windows

package tun

// RemoveTraces does nothing: the package scripts clean up on Linux.
func RemoveTraces() error { return nil }
