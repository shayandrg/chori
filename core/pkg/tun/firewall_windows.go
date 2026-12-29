package tun

import (
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/choriconnect/chori-core/pkg/applog"
	"golang.org/x/sys/windows/registry"
)

const (
	firewallRules       = `SYSTEM\CurrentControlSet\Services\SharedAccess\Parameters\FirewallPolicy\`
	firewallPolicyRules = `SOFTWARE\Policies\Microsoft\WindowsFirewall\`
)

// FirewallState is what Windows Firewall refuses to chori's programs.
type FirewallState struct {
	In  bool `json:"in"`  // chori-core was not accepted in the prompt Windows shows
	Out bool `json:"out"` // a rule stops connections to the internet
}

type firewallRule struct {
	program        string
	out, block, on bool
}

// parseFirewallRule reads "v2.10|Action=Block|Active=TRUE|Dir=In|App=C:\x.exe|".
func parseFirewallRule(text string) (r firewallRule) {
	for _, field := range strings.Split(text, "|") {
		key, value, _ := strings.Cut(field, "=")
		switch key {
		case "Action":
			r.block = strings.EqualFold(value, "Block")
		case "Active":
			r.on = strings.EqualFold(value, "TRUE")
		case "Dir":
			r.out = strings.EqualFold(value, "Out")
		case "App":
			r.program = value
			if full, err := registry.ExpandString(value); err == nil {
				r.program = full
			}
		}
	}
	return r
}

// judgeFirewall applies the rules like Windows does: a block beats an allow.
// Windows only asks about the first program, chori-core. Without prompts, no
// rule is as good as it gets.
func judgeFirewall(rules []firewallRule, programs []string, blocksOut, prompts bool) (st FirewallState) {
	for i, program := range programs {
		var blockIn, allowIn, blockOut, allowOut bool
		for _, r := range rules {
			if !r.on || !strings.EqualFold(r.program, program) {
				continue
			}
			switch {
			case r.out && r.block:
				blockOut = true
			case r.out:
				allowOut = true
			case r.block:
				blockIn = true
			default:
				allowIn = true
			}
		}
		st.Out = st.Out || blockOut || blocksOut && !allowOut
		if i == 0 {
			st.In = blockIn || prompts && !allowIn
		}
	}
	return st
}

func readFirewallRules() (rules []firewallRule, err error) {
	for _, base := range []string{firewallRules, firewallPolicyRules} {
		k, openErr := registry.OpenKey(registry.LOCAL_MACHINE, base+"FirewallRules", registry.QUERY_VALUE)
		if errors.Is(openErr, registry.ErrNotExist) {
			continue
		}
		if openErr != nil {
			return nil, openErr
		}
		names, _ := k.ReadValueNames(-1)
		for _, name := range names {
			if text, _, err := k.GetStringValue(name); err == nil {
				rules = append(rules, parseFirewallRule(text))
			}
		}
		k.Close()
	}
	return rules, nil
}

// firewallDefaults reports if the firewall is on, if it blocks outgoing
// connections that have no rule, and if it asks about new programs.
func firewallDefaults() (on, blocksOut, prompts bool) {
	for _, profile := range []string{"StandardProfile", "PublicProfile", "DomainProfile"} {
		k := regKey{firewallRules + profile}
		if k.number("EnableFirewall") == "0" {
			continue
		}
		on = true
		blocksOut = blocksOut || k.number("DefaultOutboundAction") == "1"
		prompts = prompts || k.number("DisableNotifications") != "1"
	}
	return on, blocksOut, prompts
}

// CheckFirewall looks for what Windows Firewall refuses to chori.
func CheckFirewall() (FirewallState, error) {
	programs, err := ownPrograms()
	if err != nil {
		return FirewallState{}, err
	}
	rules, err := readFirewallRules()
	if err != nil {
		return FirewallState{}, err
	}
	on, blocksOut, prompts := firewallDefaults()
	if !on {
		return FirewallState{}, nil
	}
	return judgeFirewall(rules, programs, blocksOut, prompts && !promptMissing.Load()), nil
}

// logFirewallRules writes down the Windows Firewall rules for chori's programs.
func logFirewallRules() {
	st, err := CheckFirewall()
	if err != nil {
		applog.Logf("Windows firewall rules: %v", err)
		return
	}
	applog.Logf("Windows firewall: not accepted=%v, outgoing blocked=%v", st.In, st.Out)
	programs, _ := ownPrograms()
	rules, _ := readFirewallRules()
	for _, program := range programs {
		for _, r := range rules {
			if strings.EqualFold(r.program, program) {
				applog.Logf("  Windows firewall rule for %s: outgoing=%v block=%v active=%v", filepath.Base(program), r.out, r.block, r.on)
			}
		}
	}
}

const promptWait = 8 * time.Second

var (
	asking        sync.Mutex
	asker         *exec.Cmd
	promptMissing atomic.Bool // Windows did not ask, so asking again is useless
)

// AskFirewall makes Windows show its firewall prompt for chori-core again. It
// returns when the prompt is open, not when it is answered.
func AskFirewall() (FirewallState, error) {
	asking.Lock()
	defer asking.Unlock()
	st, err := CheckFirewall()
	if err != nil || !st.In {
		return st, err
	}
	self, err := os.Executable()
	if err != nil {
		return st, err
	}
	if asker != nil {
		_ = asker.Process.Kill()
	}
	// With a rule in place, Windows does not ask.
	_ = deleteFirewallRules(self, "in")
	// Windows asks once per process, so chori-core can't ask for itself twice.
	cmd := exec.Command(self, "--"+AskFirewallFlag)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if _, err := cmd.StdinPipe(); err != nil {
		return st, err
	}
	if err := cmd.Start(); err != nil {
		return st, err
	}
	asker = cmd
	go func() { _ = cmd.Wait() }()

	// Windows writes a block together with the prompt and changes it on Allow.
	for deadline := time.Now().Add(promptWait); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		rules, err := readFirewallRules()
		if err != nil {
			return st, err
		}
		if slices.ContainsFunc(rules, func(r firewallRule) bool { return !r.out && strings.EqualFold(r.program, self) }) {
			applog.Logf("Windows firewall: the prompt is open")
			return CheckFirewall()
		}
	}
	applog.Logf("Windows firewall: Windows showed no prompt")
	promptMissing.Store(true)
	return CheckFirewall()
}

// AskFirewallFlag starts chori-core only to make Windows ask about it.
const AskFirewallFlag = "ask-firewall"

// WaitForFirewallAnswer listens like a server, which makes Windows ask, until
// parent closes.
func WaitForFirewallAnswer(parent io.Reader) error {
	ln, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	time.AfterFunc(3*time.Minute, func() { os.Exit(0) })
	_, _ = io.Copy(io.Discard, parent)
	return nil
}

func deleteFirewallRules(program, dir string) error {
	return runHidden("netsh", "advfirewall", "firewall", "delete", "rule", "name=all", "dir="+dir, "program="+program)
}

// AllowOutgoing replaces the rules that keep chori from the internet. Windows
// has no prompt for those.
func AllowOutgoing() (FirewallState, error) {
	st, err := CheckFirewall()
	if err != nil || !st.Out {
		return st, err
	}
	programs, err := ownPrograms()
	if err != nil {
		return st, err
	}
	for _, program := range programs {
		// Fails when there is no rule to delete.
		_ = deleteFirewallRules(program, "out")
		err = errors.Join(err, runHidden("netsh", "advfirewall", "firewall", "add", "rule", "name="+filepath.Base(program), "dir=out", "action=allow", "program="+program))
	}
	st, checkErr := CheckFirewall()
	applog.Logf("Windows firewall: allowed outgoing: %v, still blocked=%v", err, st.Out)
	if err = errors.Join(err, checkErr); err == nil && st.Out {
		err = errors.New("a Windows Firewall rule set by an administrator still blocks chori")
	}
	return st, err
}
