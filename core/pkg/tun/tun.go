package tun

// Manager handles platform-specific system-wide tunnel capture, routing, DNS redirection, and privilege checks.
type Manager interface {
	IsElevated() bool
	PrepareBeforeStart(tunName string, tunFD int) (sockMark int32, bindIface string, err error)
	ConfigureAfterStart(tunName string, hopIP string, dnsServer string) error
	UpdateHopRoute(hopIP string) error
	// Block ends the tunnel but keeps other apps off the network until a new
	// tunnel is up or Teardown is called.
	Block() error
	// Teardown ends the tunnel and gives apps their direct network back.
	Teardown() error
	// Blocked reports a block with no tunnel, such as one a crash left behind.
	Blocked() bool
	VerifyTunnelHealth() error
	PhysicalInterfaceIndex() uint32
	DirectSocketMark() int32
}

// SessionFDManager is implemented on Android, where each VPN session needs its
// own descriptor and cannot be rebuilt without a new one.
type SessionFDManager interface {
	NeedsSessionFD() bool
}

// UserspaceCaptureManager is implemented on Windows (via NDISAPI) to attach
// packet capture directly to the running Xray core.Instance without a TUN adapter.
type UserspaceCaptureManager interface {
	AttachCore(inst any) error
	SwapCore(inst any) error
	ResetActiveConnections()
}
