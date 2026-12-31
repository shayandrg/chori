package tun

import (
	"context"
	"path/filepath"

	"github.com/choriconnect/chori-core/pkg/geodata"
)

// Manager handles platform-specific system-wide tunnel capture, routing, DNS redirection, and privilege checks.
type Manager interface {
	IsElevated() bool
	PrepareBeforeStart(tunName string, tunFD int) (sockMark int32, bindIface string, err error)
	ConfigureAfterStart(tunName string, hopIP string, dnsServer string) error
	UpdateHopRoute(hopIP string) error
	// Block ends the tunnel but keeps other apps off the network until a new
	// tunnel is up or Teardown is called.
	Block() error
	// Teardown ends the tunnel and gives apps their direct network back. It can
	// be called again after an error.
	Teardown() error
	// Blocked reports a block with no tunnel, such as one a crash left behind or
	// one that Teardown could not lift.
	Blocked() bool
	VerifyTunnelHealth() error
	PhysicalInterfaceIndex() uint32
	DirectSocketMark() int32
}

// NetworkWaiter is implemented on Windows, where a card that just came up needs
// a moment before a tunnel can use it.
type NetworkWaiter interface {
	// WaitForNetwork fails if there still is no network after a while.
	WaitForNetwork(ctx context.Context) error
}

// BlockSettler is implemented on Windows, where another copy of chori can hold
// the block. Blocked leaves that out, because it is not known if it will stay.
type BlockSettler interface {
	// SettleBlock waits until no other copy holds the block, and reports whether
	// one was left behind. It returns false if ctx ends first.
	SettleBlock(ctx context.Context) bool
}

// SessionFDManager is implemented on Android, where each VPN session needs its
// own descriptor and cannot be rebuilt without a new one.
type SessionFDManager interface {
	NeedsSessionFD() bool
}

// UserspaceCaptureManager is implemented on Windows, where chori's own network
// card stays up while the Xray core.Instance behind it changes.
type UserspaceCaptureManager interface {
	AttachCore(inst any) error
	SwapCore(inst any) error
	ResetActiveConnections()
}

// AppSelector is implemented where the tunnel can be limited to some apps
// without taking the network from the others.
type AppSelector interface {
	// SelectApps applies from the next AttachCore, SwapCore or Block on. A nil
	// list stands for every app.
	SelectApps(apps *[]string)
	// SelectedOnly reports whether a block covers the selected apps only.
	SelectedOnly() bool
}

// SelectionMemory is the file that keeps where the selected apps are.
func SelectionMemory() string {
	return filepath.Join(filepath.Dir(geodata.DefaultDataDir()), "selected-apps.json")
}
