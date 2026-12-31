//go:build !windows && !darwin && (!linux || android)

// Package realcard keeps chori's own connections out of its VPN.
package realcard

import "syscall"

// Control does nothing here. Android keeps the whole app out of its VPN.
var Control func(network, address string, c syscall.RawConn) error

// DownloadControl does nothing here either.
var DownloadControl = Control
