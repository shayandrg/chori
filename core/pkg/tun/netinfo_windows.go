package tun

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"github.com/choriconnect/chori-core/pkg/applog"
	"github.com/choriconnect/chori-core/pkg/realcard"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

const adapterClass = `SYSTEM\CurrentControlSet\Control\Network\{4d36e974-e325-11ce-bfc1-08002be10318}`

var logSystemOnce sync.Once

// logSystem writes down what else on this PC can touch network traffic.
func logSystem() {
	v := windows.RtlGetVersion()
	applog.Logf("Windows %d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
	for _, kind := range []string{"Av", "Fw"} {
		for _, k := range subkeys(`SOFTWARE\Microsoft\Security Center\Provider\` + kind) {
			applog.Logf("security program (%s): %s", kind, k.text("DISPLAYNAME"))
		}
	}
	for _, k := range subkeys(adapterClass) {
		if id := k.text("ComponentId"); id != "" && !strings.HasPrefix(strings.ToLower(id), "ms_") {
			applog.Logf("network filter driver: %s, %s", id, k.text("Description"))
		}
	}
	for _, profile := range []string{"StandardProfile", "PublicProfile", "DomainProfile"} {
		path := `SYSTEM\CurrentControlSet\Services\SharedAccess\Parameters\FirewallPolicy\` + profile
		k := regKey{path}
		applog.Logf("Windows firewall %s: on=%s, blocks outgoing=%s", profile, k.number("EnableFirewall"), k.number("DefaultOutboundAction"))
	}
	logDrivers()
	logFirewallOwners()
}

type regKey struct{ path string }

func subkeys(path string) []regKey {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer k.Close()
	names, _ := k.ReadSubKeyNames(-1)
	var out []regKey
	for _, n := range names {
		out = append(out, regKey{path + `\` + n})
	}
	return out
}

func (r regKey) text(name string) string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, r.path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	s, _, _ := k.GetStringValue(name)
	return s
}

func (r regKey) number(name string) string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, r.path, registry.QUERY_VALUE)
	if err != nil {
		return "?"
	}
	defer k.Close()
	n, _, err := k.GetIntegerValue(name)
	if err != nil {
		return "default"
	}
	return fmt.Sprint(n)
}

// logFirewallOwners lists the programs that added groups of firewall rules.
func logFirewallOwners() {
	s, err := openStatic()
	if err != nil {
		applog.Logf("firewall engine: %v", err)
		return
	}
	defer s.Close()
	var names []string
	if providers, err := s.Providers(); err == nil {
		for _, p := range providers {
			names = append(names, p.Name)
		}
	}
	applog.Logf("firewall providers: %s", strings.Join(names, " | "))
	names = nil
	if sublayers, err := s.Sublayers(); err == nil {
		for _, l := range sublayers {
			names = append(names, fmt.Sprintf("%s (%d)", l.Name, l.Weight))
		}
	}
	applog.Logf("firewall groups: %s", strings.Join(names, " | "))
}

// logDrivers lists the running drivers that did not come with Windows.
func logDrivers() {
	mgr, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_ENUMERATE_SERVICE)
	if err != nil {
		applog.Logf("drivers: %v", err)
		return
	}
	defer windows.CloseServiceHandle(mgr)
	const kernelDrivers = windows.SERVICE_KERNEL_DRIVER
	var size, count uint32
	_ = windows.EnumServicesStatusEx(mgr, windows.SC_ENUM_PROCESS_INFO, kernelDrivers, windows.SERVICE_ACTIVE, nil, 0, &size, &count, nil, nil)
	if size == 0 {
		return
	}
	size += 16 << 10
	buf := make([]uint64, size/8+1)
	first := (*byte)(unsafe.Pointer(&buf[0]))
	if err := windows.EnumServicesStatusEx(mgr, windows.SC_ENUM_PROCESS_INFO, kernelDrivers, windows.SERVICE_ACTIVE, first, size, &size, &count, nil, nil); err != nil {
		applog.Logf("drivers: %v", err)
		return
	}
	system, _ := windows.GetSystemWindowsDirectory()
	var found []string
	for _, s := range unsafe.Slice((*windows.ENUM_SERVICE_STATUS_PROCESS)(unsafe.Pointer(first)), count) {
		name := windows.UTF16PtrToString(s.ServiceName)
		path := regKey{`SYSTEM\CurrentControlSet\Services\` + name}.text("ImagePath")
		if path == "" {
			continue
		}
		lower := strings.ToLower(path)
		switch {
		case strings.HasPrefix(lower, `\systemroot\`):
			path = filepath.Join(system, path[len(`\systemroot\`):])
		case strings.HasPrefix(lower, `system32\`):
			path = filepath.Join(system, path)
		}
		company := companyOf(strings.TrimPrefix(path, `\??\`))
		if !strings.Contains(company, "Microsoft") {
			found = append(found, fmt.Sprintf("%s (%s)", name, company))
		}
	}
	applog.Logf("drivers not from Microsoft: %s", strings.Join(found, " | "))
}

func companyOf(path string) string {
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil || size == 0 {
		return "unknown"
	}
	block := make([]byte, size)
	if windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&block[0])) != nil {
		return "unknown"
	}
	var lang *[2]uint16
	var n uint32
	if windows.VerQueryValue(unsafe.Pointer(&block[0]), `\VarFileInfo\Translation`, unsafe.Pointer(&lang), &n) != nil || n < 4 {
		return "unknown"
	}
	var text *uint16
	key := fmt.Sprintf(`\StringFileInfo\%04x%04x\CompanyName`, lang[0], lang[1])
	if windows.VerQueryValue(unsafe.Pointer(&block[0]), key, unsafe.Pointer(&text), &n) != nil || n == 0 {
		return "unknown"
	}
	return windows.UTF16PtrToString(text)
}

// logNetwork writes down the network cards and the routes out of this PC.
func logNetwork(when string) {
	applog.Logf("network %s: chori's own connections would use card %d", when, realcard.Index(probeAddr))
	adapters, err := winipcfg.GetAdaptersAddresses(windows.AF_UNSPEC, winipcfg.GAAFlagIncludeGateways)
	if err != nil {
		applog.Logf("network cards: %v", err)
	}
	for _, a := range adapters {
		var addrs, gateways, dns []string
		for u := a.FirstUnicastAddress; u != nil; u = u.Next {
			addrs = append(addrs, fmt.Sprintf("%s/%d", u.Address.IP(), u.OnLinkPrefixLength))
		}
		for g := a.FirstGatewayAddress; g != nil; g = g.Next {
			gateways = append(gateways, g.Address.IP().String())
		}
		for d := a.FirstDNSServerAddress; d != nil; d = d.Next {
			dns = append(dns, d.Address.IP().String())
		}
		applog.Logf("  card %d %q (%s) type=%d state=%d mtu=%d addresses=%v gateways=%v dns=%v",
			a.IfIndex, a.FriendlyName(), a.Description(), a.IfType, a.OperStatus, a.MTU, addrs, gateways, dns)
	}
	interfaces, err := winipcfg.GetIPInterfaceTable(windows.AF_UNSPEC)
	if err != nil {
		applog.Logf("interfaces: %v", err)
	}
	for i := range interfaces {
		if r := &interfaces[i]; r.Connected {
			applog.Logf("  interface %d family=%d metric=%d automatic=%v mtu=%d weak host send=%v receive=%v forwarding=%v ignores default routes=%v",
				r.InterfaceIndex, r.Family, r.Metric, r.UseAutomaticMetric, r.NLMTU, r.WeakHostSend, r.WeakHostReceive, r.ForwardingEnabled, r.DisableDefaultRoutes)
		}
	}
	routes, err := winipcfg.GetIPForwardTable2(windows.AF_UNSPEC)
	if err != nil {
		applog.Logf("routes: %v", err)
	}
	shown := 0
	for i := range routes {
		r := &routes[i]
		p := r.DestinationPrefix.Prefix()
		// Routes to the PC itself and to its own network say little.
		if p.IsValid() && (p.Bits() <= 8 || r.NextHop.Addr().IsValid() && !r.NextHop.Addr().IsUnspecified()) && !p.Addr().IsMulticast() && shown < 80 {
			shown++
			applog.Logf("  route %s via %s card %d metric %d", p, r.NextHop.Addr(), r.InterfaceIndex, r.Metric)
		}
	}
}
