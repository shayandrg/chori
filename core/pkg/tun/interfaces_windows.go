package tun

import (
	"errors"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type systemInterface struct {
	name     string
	luid     uint64
	kind     uint32
	hardware bool
	gateway  bool
}

// overlays lists the interfaces that apps may use besides chori's card.
func overlays(card uint64) ([]uint64, error) {
	interfaces, err := systemInterfaces()
	if err != nil {
		return nil, err
	}
	var luids []uint64
	for _, i := range interfaces {
		if i.luid != card && i.overlay() {
			luids = append(luids, i.luid)
		}
	}
	return luids, nil
}

// overlay reports an interface that leads to a program or to this PC. What
// another VPN sends out from there is blocked or passes chori's card.
func (i systemInterface) overlay() bool {
	if i.hardware || i.kind == windows.IF_TYPE_PPP {
		return false
	}
	if i.kind == windows.IF_TYPE_TUNNEL || i.kind == windows.IF_TYPE_SOFTWARE_LOOPBACK {
		return true
	}
	if !shouldSkipVirtualAdapter(i.name) {
		return false
	}
	// A Hyper-V external switch or Bluetooth tethering is the way out itself.
	lower := strings.ToLower(i.name)
	wayOut := strings.Contains(lower, "vethernet") || strings.Contains(lower, "hyper-v") || strings.Contains(lower, "bluetooth")
	return !(wayOut && i.gateway)
}

// systemInterfaces lists the interfaces that carry IP, connected or not.
func systemInterfaces() ([]systemInterface, error) {
	size := uint32(16 << 10)
	var buf []uint64 // aligned like the structs in it
	for {
		buf = make([]uint64, (size+7)/8)
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC,
			windows.GAA_FLAG_INCLUDE_GATEWAYS|windows.GAA_FLAG_SKIP_ANYCAST|
				windows.GAA_FLAG_SKIP_MULTICAST|windows.GAA_FLAG_SKIP_DNS_SERVER,
			0, (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
		if err == nil {
			break
		}
		if !errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
			return nil, err
		}
	}
	var out []systemInterface
	for a := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); a != nil; a = a.Next {
		row := windows.MibIfRow2{InterfaceLuid: a.Luid}
		hardware := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &row) == nil &&
			row.InterfaceAndOperStatusFlags&1 != 0
		out = append(out, systemInterface{
			name:     windows.UTF16PtrToString(a.FriendlyName),
			luid:     a.Luid,
			kind:     a.IfType,
			hardware: hardware,
			gateway:  a.FirstGatewayAddress != nil,
		})
	}
	return out, nil
}

func shouldSkipVirtualAdapter(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	for _, skip := range []string{
		"loopback",
		"vethernet",
		"hyper-v",
		"wsl",
		"vmware",
		"virtualbox",
		"vboxnet",
		"wintun",
		"wireguard",
		"tap-windows",
		"tailscale",
		"zerotier",
		"chori",
	} {
		if strings.Contains(lower, skip) {
			return true
		}
	}
	for _, skip := range []string{
		"wiresock",
		"openvpn",
		"radmin",
		"hamachi",
		"km-test",
		"bluetooth",
		"npcap",
		"teredo",
		"isatap",
	} {
		if strings.Contains(lower, skip) {
			return true
		}
	}
	return false
}
