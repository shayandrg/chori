//go:build !windows

// Package realcard keeps chori's own connections off its VPN card on Windows.
package realcard

import "syscall"

// Control does nothing here. Linux marks sockets and Android protects them.
var Control func(network, address string, c syscall.RawConn) error
