// Package machelper is the small root service behind the VPN on macOS. It owns
// the network card, the firewall rules, the routes and the DNS setting. All
// traffic stays in chori-core, which runs as the user.
package machelper

import (
	"encoding/xml"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

const (
	// Version goes up when an installed helper cannot serve a newer chori.
	Version = 1

	Label      = "dev.choriconnect.helper"
	Path       = "/Library/PrivilegedHelperTools/" + Label
	PlistPath  = "/Library/LaunchDaemons/" + Label + ".plist"
	SocketPath = "/var/run/" + Label + ".sock"
	statePath  = "/var/run/" + Label + ".json"
	lockPath   = "/var/run/" + Label + ".lock"

	// GroupName is the group of chori-core and its helper programs. The firewall
	// lets only this group out while the VPN is on.
	GroupName = "_chori"

	mtu         = 1500
	tunnelIP    = "172.19.0.1"
	tunnelPeer  = "172.19.0.2"
	anchor      = "com.apple/000.dev.choriconnect"
	dnsKey      = "State:/Network/Service/dev.choriconnect.tunnel/DNS"
	primaryKey  = "State:/Network/Service/dev.choriconnect.tunnel/IPv4"
	otherTunnel = 32 // how many utun numbers other VPNs may use
)

// The operations of the helper. One connection is one VPN session. If it ends
// while the VPN is on, the helper keeps the network blocked.
const (
	opOpen    = "open"    // create a network card and send its descriptor
	opStart   = "start"   // send all traffic into that card
	opBlock   = "block"   // let nothing out, without a card
	opRelease = "release" // give the network back
	opState   = "state"   // report a block that an earlier session left
)

type request struct {
	Op  string `json:"op"`
	DNS string `json:"dns,omitempty"`
}

type reply struct {
	Error   string `json:"error,omitempty"`
	Name    string `json:"name,omitempty"`
	Guarded bool   `json:"guarded,omitempty"`
	Busy    bool   `json:"busy,omitempty"`
}

// guardRules rejects everything that would leave outside the tunnel, except
// chori's own sockets and the local network. tunnel is empty without one.
func guardRules(gid int, tunnel string) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("pass quick on lo0 all no state")
	if tunnel != "" {
		line("pass out quick on %s all no state", tunnel)
	}
	line("pass out quick proto { tcp udp } all group %d no state", gid)
	if tunnel != "" {
		// Other VPNs send their own packets through chori's tunnel.
		others := make([]string, otherTunnel)
		for i := range others {
			others[i] = "utun" + strconv.Itoa(i)
		}
		line("pass out quick on { %s } all no state", strings.Join(others, " "))
	}
	line("pass out quick inet proto udp from any port 68 to any port 67 no state")
	line("pass out quick inet6 proto udp from any port 546 to any port 547 no state")
	// The local network rule would let DNS reach the router, so DNS goes first.
	line("block return out quick proto { tcp udp } from any to any port { 53 853 }")
	line("pass out quick inet from any to { 10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 169.254.0.0/16 224.0.0.0/4 255.255.255.255 } no state")
	line("pass out quick inet6 from any to { fe80::/10 fc00::/7 ff00::/8 } no state")
	line("pass out quick inet6 proto icmp6 all icmp6-type { neighbrsol neighbradv routersol } no state")
	line("block return out quick all")
	return b.String()
}

// dnsServers checks what the client asks for, as it ends up in a root command.
func dnsServers(first string) ([]string, error) {
	const spare = "8.8.8.8"
	if first == "" {
		first = "1.1.1.1"
	}
	addr, err := netip.ParseAddr(first)
	if err != nil || addr.Zone() != "" {
		return nil, fmt.Errorf("%q is not a DNS server address", first)
	}
	if first = addr.String(); first == spare {
		return []string{first}, nil
	}
	return []string{first, spare}, nil
}

// dnsScript is what scutil runs to make the tunnel's DNS servers the default.
// With primary, the tunnel also becomes the Mac's main network service.
func dnsScript(tunnel string, servers []string, primary bool) string {
	script := "d.init\nd.add ServerAddresses * " + strings.Join(servers, " ") + "\n"
	if !primary {
		script += "d.add SupplementalMatchDomains * \"\"\n"
	}
	script += "set " + dnsKey + "\n"
	if primary {
		script += "d.init\nd.add Addresses * " + tunnelIP + "\nd.add DestAddresses * " + tunnelPeer +
			"\nd.add Router " + tunnelPeer + "\nd.add InterfaceName " + tunnel +
			"\nd.add OverridePrimary # 1\nset " + primaryKey + "\n"
	}
	return script + "quit\n"
}

const dnsRemoval = "remove " + dnsKey + "\nremove " + primaryKey + "\nquit\n"

// defaultNameserver finds the server that `scutil --dns` shows for names that no
// special resolver takes.
func defaultNameserver(dump string) string {
	dump, _, _ = strings.Cut(dump, "(for scoped queries)")
	best, bestOrder := "", -1
	for _, block := range strings.Split(dump, "resolver #")[1:] {
		server, order, special := "", 0, false
		for _, line := range strings.Split(block, "\n") {
			key, value, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			value = strings.TrimSpace(value)
			switch strings.TrimSpace(key) {
			case "domain":
				special = true
			case "nameserver[0]":
				server = value
			case "order":
				order, _ = strconv.Atoi(value)
			}
		}
		if !special && server != "" && (bestOrder < 0 || order < bestOrder) {
			best, bestOrder = server, order
		}
	}
	return best
}

// service is the launchd job. launchd starts the helper for each connection, so
// nothing of chori runs as root while the VPN is off.
func service(users []string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>serve</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>CHORI_VERSION</key>
		<string>%d</string>
		<key>CHORI_USERS</key>
		<string>%s</string>
	</dict>
	<key>inetdCompatibility</key>
	<dict>
		<key>Wait</key>
		<false/>
	</dict>
	<key>Sockets</key>
	<dict>
		<key>Listener</key>
		<dict>
			<key>SockPathName</key>
			<string>%s</string>
			<key>SockPathMode</key>
			<integer>438</integer>
		</dict>
	</dict>
	<key>ProcessType</key>
	<string>Interactive</string>
</dict>
</plist>
`, Label, Path, Version, strings.Join(users, ","), SocketPath)
}

// installedFor reads the version and the users back from the launchd job.
func installedFor(plist []byte) (version int, users []string) {
	decoder := xml.NewDecoder(strings.NewReader(string(plist)))
	key := ""
	for {
		token, err := decoder.Token()
		if err != nil {
			return version, users
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "key" && start.Name.Local != "string" {
			continue
		}
		var text string
		if decoder.DecodeElement(&text, &start) != nil {
			return version, users
		}
		if start.Name.Local == "key" {
			key = text
			continue
		}
		switch key {
		case "CHORI_VERSION":
			version, _ = strconv.Atoi(text)
		case "CHORI_USERS":
			users = strings.FieldsFunc(text, func(r rune) bool { return r == ',' })
		}
	}
}
