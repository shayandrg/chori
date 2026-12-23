package ndisvpn

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"unsafe"

	"github.com/wiresock/ndisapi-go"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// boundAdapter is an adapter that Windows sends IP traffic through.
type boundAdapter struct {
	attachedAdapter
	dialUp bool // shared by all PPP links, such as PPPoE
}

type systemInterface struct {
	guid     string
	name     string
	luid     uint64
	addrs    []netip.Addr // IPv4 only
	kind     uint32
	up       bool
	hardware bool
	gateway  bool
}

type capturePlan struct {
	capture []attachedAdapter
	owners  map[uint64][]ndisapi.Handle // the adapters that carry an interface
}

// usable lists the interfaces whose adapters are all covered.
func (p capturePlan) usable(covered map[ndisapi.Handle]bool) []uint64 {
	var luids []uint64
	for luid, owners := range p.owners {
		if !slices.ContainsFunc(owners, func(h ndisapi.Handle) bool { return !covered[h] }) {
			luids = append(luids, luid)
		}
	}
	return luids
}

// planCapture picks the adapters to capture and the interfaces apps may use.
// An interface it cannot match to an adapter stays blocked.
func planCapture(bound []boundAdapter, interfaces []systemInterface) capturePlan {
	plan := capturePlan{owners: map[uint64][]ndisapi.Handle{}}
	dialUp := slices.ContainsFunc(interfaces, func(i systemInterface) bool {
		return i.kind == windows.IF_TYPE_PPP && i.up
	})
	var dialUpHandles []ndisapi.Handle
	for _, a := range bound {
		if a.dialUp {
			if dialUp {
				plan.capture = append(plan.capture, a.attachedAdapter)
				dialUpHandles = append(dialUpHandles, a.handle)
			}
			continue
		}
		at := slices.IndexFunc(interfaces, func(i systemInterface) bool {
			return i.guid != "" && strings.Contains(strings.ToUpper(a.internalName), i.guid)
		})
		if at < 0 {
			if !shouldSkipVirtualAdapter(a.friendlyName) {
				plan.capture = append(plan.capture, a.attachedAdapter)
			}
			continue
		}
		if i := interfaces[at]; !i.overlay() {
			plan.capture = append(plan.capture, a.attachedAdapter)
			plan.owners[i.luid] = []ndisapi.Handle{a.handle}
		}
	}
	for _, i := range interfaces {
		switch {
		case i.kind == windows.IF_TYPE_PPP:
			if len(dialUpHandles) > 0 {
				plan.owners[i.luid] = dialUpHandles
			}
		case i.overlay():
			plan.owners[i.luid] = nil
		}
	}
	return plan
}

// overlay reports an interface that leads to a program or to this PC, not to
// the network. What another VPN sends out passes a captured adapter.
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
		var addrs []netip.Addr
		for u := a.FirstUnicastAddress; u != nil; u = u.Next {
			if addr, ok := netip.AddrFromSlice(u.Address.IP()); ok && addr.Unmap().Is4() {
				addrs = append(addrs, addr.Unmap())
			}
		}
		out = append(out, systemInterface{
			guid:     strings.ToUpper(windows.BytePtrToString(a.AdapterName)),
			name:     windows.UTF16PtrToString(a.FriendlyName),
			luid:     a.Luid,
			addrs:    addrs,
			kind:     a.IfType,
			up:       a.OperStatus == windows.IfOperStatusUp,
			hardware: hardware,
			gateway:  a.FirstGatewayAddress != nil,
		})
	}
	return out, nil
}

// adapterComponents maps the GUID of each network adapter to its driver.
func adapterComponents() map[string]string {
	const class = `SYSTEM\CurrentControlSet\Control\Class\{4D36E972-E325-11CE-BFC1-08002BE10318}`
	out := map[string]string{}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, class, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return out
	}
	defer key.Close()
	names, _ := key.ReadSubKeyNames(-1)
	for _, name := range names {
		sub, err := registry.OpenKey(key, name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		guid, _, _ := sub.GetStringValue("NetCfgInstanceId")
		component, _, _ := sub.GetStringValue("ComponentId")
		sub.Close()
		if guid != "" {
			out[strings.ToUpper(guid)] = strings.ToLower(component)
		}
	}
	return out
}

// wanMiniport names the dial-up driver behind an NDIS adapter, or returns "".
// ndisapi-go has the same check, but it never matches.
func wanMiniport(name string, components map[string]string) string {
	name = strings.ToLower(name)
	component := name[strings.LastIndexByte(name, '\\')+1:]
	if c, ok := components[strings.ToUpper(component)]; ok {
		component = strings.TrimPrefix(c, "ms_")
	}
	switch component {
	case "ndiswanip", "ndiswanipv6", "ndiswanbh":
		return component
	}
	return ""
}

// Go can create only so many callbacks, so all sessions share this one.
var interfaceChanged = sync.OnceValue(func() uintptr {
	return windows.NewCallback(func(event *windows.Handle, _, _ uintptr) uintptr {
		_ = windows.SetEvent(*event)
		return 0
	})
})

// watchInterfaces sets the pinned event whenever an IP interface changes.
func watchInterfaces(event *windows.Handle) windows.Handle {
	var watch windows.Handle
	if err := windows.NotifyIpInterfaceChange(windows.AF_UNSPEC, interfaceChanged(), unsafe.Pointer(event), false, &watch); err != nil {
		return 0
	}
	return watch
}
