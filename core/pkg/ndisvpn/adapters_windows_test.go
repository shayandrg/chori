package ndisvpn

import (
	"fmt"
	"slices"
	"testing"

	"github.com/wiresock/ndisapi-go"
	"golang.org/x/sys/windows"
)

func TestPlanCapture(t *testing.T) {
	const ethernet, wifi = windows.IF_TYPE_ETHERNET_CSMACD, windows.IF_TYPE_IEEE80211
	guid := func(n int) string { return fmt.Sprintf("{%08X-0000-0000-0000-000000000000}", n) }
	interfaces := []systemInterface{
		{name: "Ethernet", kind: ethernet, hardware: true, up: true, gateway: true},
		{name: "Wi-Fi", kind: wifi, hardware: true},                                         // can come up later
		{name: "OpenVPN", kind: ethernet, hardware: true, up: true},                         // a renamed network card
		{name: "Bluetooth Network Connection", kind: ethernet, up: true, gateway: true},     // a tethered phone
		{name: "vEthernet (External Switch)", kind: ethernet, up: true, gateway: true},      // Hyper-V owns the card
		{name: "vEthernet (WSL)", kind: ethernet, up: true},                                 // leads to this PC
		{name: "Tailscale", kind: 53, up: true},                                             // leads to a program
		{name: "OpenVPN TAP-Windows6", kind: ethernet, up: true, gateway: true},             // the same
		{name: "Teredo Tunneling Pseudo-Interface", kind: windows.IF_TYPE_TUNNEL, up: true}, // no NDIS adapter
		{name: "ADSL", kind: windows.IF_TYPE_PPP, up: true, gateway: true},                  // PPPoE
		{name: "Unknown card", kind: ethernet, hardware: true, up: true, gateway: true},     // Windows hides its adapter
	}
	var bound []boundAdapter
	for i := range interfaces {
		interfaces[i].guid, interfaces[i].luid = guid(i), uint64(i)
		switch interfaces[i].name {
		case "Teredo Tunneling Pseudo-Interface", "ADSL", "Unknown card":
			continue
		}
		bound = append(bound, boundAdapter{attachedAdapter: attachedAdapter{
			handle: ndisapi.Handle{byte(i + 1)}, internalName: `\DEVICE\` + guid(i), friendlyName: interfaces[i].name,
		}})
	}
	for i, name := range []string{"NDISWANIP", "NDISWANIPV6"} {
		bound = append(bound, boundAdapter{dialUp: true, attachedAdapter: attachedAdapter{
			handle: ndisapi.Handle{byte(100 + i)}, internalName: `\DEVICE\` + name, friendlyName: name,
		}})
	}

	names := func(plan capturePlan, skip string) (captured, usable []string) {
		covered := map[ndisapi.Handle]bool{}
		for _, a := range plan.capture {
			if a.friendlyName != skip {
				captured = append(captured, a.friendlyName)
				covered[a.handle] = true
			}
		}
		for _, luid := range plan.usable(covered) {
			usable = append(usable, interfaces[luid].name)
		}
		slices.Sort(captured)
		slices.Sort(usable)
		return captured, usable
	}
	check := func(what string, got, want []string) {
		t.Helper()
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s = %q, want %q", what, got, want)
		}
	}

	wayOut := []string{"Ethernet", "Wi-Fi", "OpenVPN", "Bluetooth Network Connection", "vEthernet (External Switch)"}
	virtual := []string{"vEthernet (WSL)", "Tailscale", "OpenVPN TAP-Windows6", "Teredo Tunneling Pseudo-Interface"}
	captured, usable := names(planCapture(bound, interfaces), "")
	check("captured", captured, append([]string{"NDISWANIP", "NDISWANIPV6"}, wayOut...))
	check("usable", usable, slices.Concat(wayOut, virtual, []string{"ADSL"}))

	// Whatever capture could not attach to must stay blocked.
	_, usable = names(planCapture(bound, interfaces), "Ethernet")
	check("usable without Ethernet", usable, slices.Concat(wayOut[1:], virtual, []string{"ADSL"}))
	_, usable = names(planCapture(bound, interfaces), "NDISWANIPV6")
	check("usable with half of the dial-up link", usable, slices.Concat(wayOut, virtual))

	interfaces[9].up = false
	captured, usable = names(planCapture(bound, interfaces), "")
	check("captured without a dial-up link", captured, slices.Clone(wayOut))
	check("usable without a dial-up link", usable, slices.Concat(wayOut, virtual))
}

func TestSystemInterfaces(t *testing.T) {
	interfaces, err := systemInterfaces()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(interfaces, func(i systemInterface) bool { return i.kind == windows.IF_TYPE_SOFTWARE_LOOPBACK }) {
		t.Fatalf("no loopback in %+v", interfaces)
	}
	for _, i := range interfaces {
		if i.luid == 0 || i.guid == "" {
			t.Errorf("incomplete interface: %+v", i)
		}
		t.Logf("%+v overlay=%v", i, i.overlay())
	}
}

func TestWanMiniport(t *testing.T) {
	const guid = "{2C1EDD18-C963-4268-AEB8-63780701ABAA}"
	components := map[string]string{guid: "ms_ndiswanip", "{0}": "pci\\ven_10ec"}
	for name, want := range map[string]string{
		`\DEVICE\NDISWANIP`: "ndiswanip", `\DEVICE\NDISWANIPV6`: "ndiswanipv6", `\DEVICE\NDISWANBH`: "ndiswanbh",
		`\DEVICE\` + guid: "ndiswanip", `\DEVICE\{0}`: "", "": "",
	} {
		if got := wanMiniport(name, components); got != want {
			t.Errorf("wanMiniport(%q) = %q, want %q", name, got, want)
		}
	}

	// Windows Server may have no WAN miniports, so look for any network card.
	interfaces, err := systemInterfaces()
	if err != nil {
		t.Fatal(err)
	}
	installed := adapterComponents()
	if !slices.ContainsFunc(interfaces, func(i systemInterface) bool { return installed[i.guid] != "" }) {
		t.Errorf("no driver found for any of %+v in %v", interfaces, installed)
	}
}
