package tun

import (
	"os"
	"testing"
)

func TestFirewallRulesAreJudged(t *testing.T) {
	const core, aether = `C:\Apps\chori\chori-core.exe`, `C:\Apps\chori\aether\aether.exe`
	programs := []string{core, aether}
	in := `v2.10|Action=Block|Active=TRUE|Dir=In|Protocol=6|Profile=Public|App=c:\apps\CHORI\chori-core.exe|Name=chori-core|Defer=User|`
	for name, c := range map[string]struct {
		rules     []string
		blocksOut bool
		prompts   bool
		want      FirewallState
	}{
		"prompts are off":     {},
		"never asked":         {prompts: true, want: FirewallState{In: true}},
		"accepted":            {prompts: true, rules: []string{`v2.10|Action=Allow|Active=TRUE|Dir=In|App=` + core + `|`}},
		"prompt refused":      {rules: []string{in}, want: FirewallState{In: true}},
		"refused and allowed": {rules: []string{in, `v2.10|Action=Allow|Active=TRUE|Dir=In|App=` + core + `|`}, want: FirewallState{In: true}},
		"rule turned off":     {rules: []string{`v2.10|Action=Block|Active=FALSE|Dir=In|App=` + core + `|`}},
		"another program":     {rules: []string{`v2.10|Action=Block|Active=TRUE|Dir=Out|App=C:\other.exe|`}},
		"incoming for WARP":   {rules: []string{`v2.10|Action=Block|Active=TRUE|Dir=In|App=` + aether + `|`}},
		"outgoing for WARP":   {rules: []string{`v2.10|Action=Block|Active=TRUE|Dir=Out|App=` + aether + `|`}, want: FirewallState{Out: true}},
		"all outgoing":        {blocksOut: true, want: FirewallState{Out: true}},
		"all but chori": {blocksOut: true, rules: []string{
			`v2.10|Action=Allow|Active=TRUE|Dir=Out|App=` + core + `|`, `v2.10|Action=Allow|Active=TRUE|Dir=Out|App=` + aether + `|`}},
	} {
		var rules []firewallRule
		for _, text := range c.rules {
			rules = append(rules, parseFirewallRule(text))
		}
		if got := judgeFirewall(rules, programs, c.blocksOut, c.prompts); got != c.want {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
	t.Setenv("CHORI_FW", `C:\Apps`)
	if got := parseFirewallRule(`v2.10|App=%CHORI_FW%\a.exe|`).program; got != `C:\Apps\a.exe` {
		t.Errorf("program %q", got)
	}
}

// Blocks this test program from the internet, then allows it again.
func TestFirewallRepairLive(t *testing.T) {
	if os.Getenv("CHORI_DRIVER_TEST") == "" {
		t.Skip("CHORI_DRIVER_TEST is not set")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = deleteFirewallRules(self, "out") })
	if err := runHidden("netsh", "advfirewall", "firewall", "add", "rule", "name=chori test", "dir=out", "action=block", "program="+self); err != nil {
		t.Fatal(err)
	}
	if st, err := CheckFirewall(); err != nil || !st.Out {
		t.Fatalf("the block was not seen: %+v %v", st, err)
	}
	if st, err := AllowOutgoing(); err != nil || st.Out {
		t.Fatalf("still blocked: %+v %v", st, err)
	}
}
