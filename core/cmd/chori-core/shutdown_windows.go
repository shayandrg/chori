//go:build windows

package main

import (
	"syscall"

	"golang.org/x/sys/windows"
)

// sessionEnding reports a logoff or shutdown, which ends the VPN on purpose.
func sessionEnding() bool {
	const smShuttingDown = 0x2000
	r, _, _ := windows.NewLazySystemDLL("user32.dll").NewProc("GetSystemMetrics").Call(smShuttingDown)
	return r != 0
}

func registerShutdownHook(onShutdown func()) {
	// Windows closes other apps first, so none is left to go direct.
	_ = windows.SetProcessShutdownParameters(0x100, 0)
	kernel32 := windows.NewLazySystemDLL("kernel32.dll")
	setConsoleCtrlHandler := kernel32.NewProc("SetConsoleCtrlHandler")
	cb := syscall.NewCallback(func(ctrlType uint32) uintptr {
		// CTRL_C_EVENT=0, CTRL_BREAK_EVENT=1, CTRL_CLOSE_EVENT=2,
		// CTRL_LOGOFF_EVENT=5, CTRL_SHUTDOWN_EVENT=6
		if onShutdown != nil {
			onShutdown()
		}
		return 0
	})
	_, _, _ = setConsoleCtrlHandler.Call(cb, 1)
}
