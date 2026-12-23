//go:build !windows

package main

func registerShutdownHook(onShutdown func()) {}

func sessionEnding() bool { return false }
