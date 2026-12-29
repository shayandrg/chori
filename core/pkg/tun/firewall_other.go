//go:build !windows

package tun

import "io"

// FirewallState is what Windows Firewall refuses to chori's programs.
type FirewallState struct {
	In  bool `json:"in"`
	Out bool `json:"out"`
}

const AskFirewallFlag = "ask-firewall"

func CheckFirewall() (FirewallState, error) { return FirewallState{}, nil }

func AskFirewall() (FirewallState, error) { return FirewallState{}, nil }

func AllowOutgoing() (FirewallState, error) { return FirewallState{}, nil }

func WaitForFirewallAnswer(io.Reader) error { return nil }
