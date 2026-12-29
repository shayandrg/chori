//go:build (!linux && !darwin) || android

package xraywrap

import "github.com/xtls/xray-core/core"

// Windows has no TUN device, and the Android build patches Xray to stop its own.
func releaseTun(*core.Instance) {}
