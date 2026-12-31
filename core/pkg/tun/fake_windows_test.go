package tun

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/winvpn"
	"github.com/tailscale/wf"
	"github.com/xtls/xray-core/core"
)

var errBusy = errors.New("the firewall is busy")

// fakeFirewall stands in for Windows' firewall. fail gets the name of each
// call, "add" and "delete" with the name of the rule.
type fakeFirewall struct {
	rules     map[wf.RuleID]*wf.Rule
	sublayers map[wf.SublayerID]bool
	live      map[wf.RuleID]bool
	fail      func(call string) error
}

func newFakeFirewall(t *testing.T) *fakeFirewall {
	f := &fakeFirewall{rules: map[wf.RuleID]*wf.Rule{}, sublayers: map[wf.SublayerID]bool{}, live: map[wf.RuleID]bool{}}
	before := openFirewall
	openFirewall = func(opts *wf.Options) (firewall, error) {
		if err := f.try("open " + opts.Name); err != nil {
			return nil, err
		}
		return &fakeSession{f: f, dynamic: opts.Dynamic}, nil
	}
	t.Cleanup(func() { openFirewall = before })
	return f
}

func (f *fakeFirewall) try(call string) error {
	if f.fail == nil {
		return nil
	}
	return f.fail(call)
}

// failOn makes the calls fail whose names contain part.
func (f *fakeFirewall) failOn(part string) {
	f.fail = func(call string) error {
		if strings.Contains(call, part) {
			return errBusy
		}
		return nil
	}
}

func (f *fakeFirewall) count(name string) (n int) {
	for _, r := range f.rules {
		if strings.Contains(r.Name, name) {
			n++
		}
	}
	return n
}

type fakeSession struct {
	f       *fakeFirewall
	dynamic bool
	owner   bool
	undo    func()
}

func (s *fakeSession) AddSublayer(l *wf.Sublayer) error {
	if s.f.sublayers[l.ID] {
		return fwpAlreadyExists
	}
	s.f.sublayers[l.ID] = true
	s.owner = s.owner || l.ID == gateOwner
	return nil
}

func (s *fakeSession) DeleteSublayer(id wf.SublayerID) error {
	if !s.f.sublayers[id] {
		return fwpSublayerNotFound
	}
	delete(s.f.sublayers, id)
	return nil
}

func (s *fakeSession) Sublayers(...wf.ProviderID) (all []*wf.Sublayer, err error) {
	for id := range s.f.sublayers {
		all = append(all, &wf.Sublayer{ID: id})
	}
	return all, s.f.try("list")
}

func (s *fakeSession) Providers() ([]*wf.Provider, error) { return nil, nil }

func (s *fakeSession) AddRule(r *wf.Rule) error {
	if err := s.f.try("add " + r.Name); err != nil {
		return err
	}
	s.f.rules[r.ID] = r
	if s.dynamic {
		s.f.live[r.ID] = true
	}
	return nil
}

func (s *fakeSession) DeleteRule(id wf.RuleID) error {
	r := s.f.rules[id]
	if r == nil {
		return fwpFilterNotFound
	}
	if err := s.f.try("delete " + r.Name); err != nil {
		return err
	}
	delete(s.f.rules, id)
	return nil
}

func (s *fakeSession) Begin() (transaction, error) {
	rules, sublayers := maps.Clone(s.f.rules), maps.Clone(s.f.sublayers)
	s.undo = func() { s.f.rules, s.f.sublayers = rules, sublayers }
	return s, s.f.try("begin")
}

func (s *fakeSession) Commit() error {
	if err := s.f.try("commit"); err != nil {
		return err
	}
	s.undo = nil
	return nil
}

func (s *fakeSession) Abort() error {
	if s.undo != nil {
		s.undo()
		s.undo = nil
	}
	return nil
}

func (s *fakeSession) Close() error {
	if s.dynamic {
		maps.DeleteFunc(s.f.rules, func(id wf.RuleID, _ *wf.Rule) bool { return s.f.live[id] })
	}
	if s.owner {
		delete(s.f.sublayers, gateOwner)
	}
	return nil
}

type fakeCard struct {
	broken  error
	apps    winvpn.Apps
	blocked bool
}

func (c *fakeCard) LUID() uint64  { return 7 }
func (c *fakeCard) Route() error  { return c.broken }
func (c *fakeCard) Health() error { return c.broken }
func (c *fakeCard) SwapCore(_ *core.Instance, apps winvpn.Apps) error {
	c.apps, c.blocked = apps, false
	return c.broken
}
func (c *fakeCard) Block(apps winvpn.Apps) { c.apps, c.blocked = apps, true }
func (c *fakeCard) Close() error           { return nil }
func (c *fakeCard) Traffic() string        { return "" }

// fakeVPN is a manager that touches neither the firewall nor the network cards.
func fakeVPN(t *testing.T) (*windowsTunManager, *fakeFirewall, *fakeCard) {
	t.Setenv("CHORI_DATA_DIR", t.TempDir())
	f, c := newFakeFirewall(t), &fakeCard{}
	before := openCard
	openCard = func(_ *core.Instance, apps winvpn.Apps) (card, error) {
		if err := f.try("open card"); err != nil {
			return nil, err
		}
		c.apps, c.blocked = apps, false
		return c, nil
	}
	m := &windowsTunManager{elevated: true}
	m.elevatedOnce.Do(func() {})
	t.Cleanup(func() { m.closeSession(); openCard = before })
	return m, f, c
}

func program(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(realPath(t.TempDir()), name)
	if err := os.WriteFile(path, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestNamesComeBackWithoutTheCard(t *testing.T) {
	const only = "no names over other cards"
	picked := []string{program(t, "picked.exe")}
	for name, lose := range map[string]func(*windowsTunManager, *fakeFirewall, *fakeCard) error{
		"dropped": func(m *windowsTunManager, _ *fakeFirewall, c *fakeCard) error {
			c.broken = errBusy
			return m.Block()
		},
		"not opened again": func(m *windowsTunManager, f *fakeFirewall, c *fakeCard) error {
			c.broken = errBusy
			f.failOn("open card")
			if m.AttachCore(&core.Instance{}) == nil {
				t.Error("connected without a card")
			}
			return nil
		},
		"not routed again": func(m *windowsTunManager, _ *fakeFirewall, c *fakeCard) error {
			c.broken = errBusy
			if m.AttachCore(&core.Instance{}) == nil {
				t.Error("connected without routes")
			}
			return nil
		},
	} {
		m, f, c := fakeVPN(t)
		m.SelectApps(&picked)
		if err := m.AttachCore(&core.Instance{}); err != nil {
			t.Fatal(err)
		}
		if f.count(only) == 0 {
			t.Fatal("the names of selected apps can leave over other cards")
		}
		if err := lose(m, f, c); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if n := f.count(only); n > 0 {
			t.Errorf("%s: other programs cannot look up names", name)
		}
		if f.count("block picked.exe") == 0 {
			t.Errorf("%s: the selected app is free", name)
		}
	}
}

func TestAFirewallErrorCutsOnlySelectedApps(t *testing.T) {
	old, added, other := program(t, "old.exe"), program(t, "added.exe"), program(t, "other.exe")
	for name, c := range map[string]struct {
		before, after *[]string
		want          map[string]bool // nil for every program
	}{
		"same apps":     {&[]string{old}, &[]string{old}, map[string]bool{old: true, added: false, other: false}},
		"another app":   {&[]string{old}, &[]string{added}, map[string]bool{old: true, added: true, other: false}},
		"from whole PC": {nil, &[]string{added}, nil},
		"to whole PC":   {&[]string{old}, nil, nil},
	} {
		m, f, card := fakeVPN(t)
		m.SelectApps(c.before)
		if err := m.AttachCore(&core.Instance{}); err != nil {
			t.Fatal(err)
		}
		m.SelectApps(c.after)
		f.fail = func(call string) error {
			if call == "begin" || strings.HasPrefix(call, "delete") {
				return errBusy
			}
			return nil
		}
		if err := m.Block(); err == nil {
			t.Errorf("%s: no error", name)
		}
		f.fail = nil
		if !card.blocked || (card.apps == nil) != (c.want == nil) {
			t.Errorf("%s: blocked=%v for %v", name, card.blocked, card.apps)
			continue
		}
		for path, want := range c.want {
			if got, err := card.apps.Selected(path); got != want || err != nil {
				t.Errorf("%s: %s is cut off: %v %v", name, filepath.Base(path), got, err)
			}
		}
	}
}

func TestTeardownCanBeRepeated(t *testing.T) {
	for _, apps := range []*[]string{nil, {program(t, "picked.exe")}} {
		for _, call := range []string{"open", "begin", "delete chori: allow DHCP", "commit"} {
			m, f, _ := fakeVPN(t)
			m.SelectApps(apps)
			if err := m.AttachCore(&core.Instance{}); err != nil {
				t.Fatal(err)
			}
			if m.Blocked() {
				t.Error("blocked while connected")
			}
			f.failOn(call)
			for range 2 {
				if m.Teardown() == nil || !m.Blocked() {
					t.Errorf("%s: a block that is still there counts as lifted", call)
				}
			}
			if f.count("allow "+filepath.Base(os.Args[0])) == 0 {
				t.Errorf("%s: chori has blocked itself", call)
			}
			if n := f.count("no names over other cards") + f.count("allow an adapter"); n > 0 {
				t.Errorf("%s: %d rules of the VPN are left", call, n)
			}
			f.fail = nil
			if err := m.Teardown(); err != nil || m.Blocked() || len(f.rules)+len(f.sublayers) > 0 {
				t.Errorf("%s: err=%v blocked=%v, %d rules left", call, err, m.Blocked(), len(f.rules))
			}
			if err := m.Teardown(); err != nil {
				t.Error(err)
			}
		}
	}
}

func TestABlockThatCannotBeReadCounts(t *testing.T) {
	m, f, _ := fakeVPN(t)
	f.failOn("open")
	if m.Blocked() {
		t.Error("a PC without the firewall service looks blocked")
	}
	if m.Teardown() == nil || !m.Blocked() {
		t.Error("after a failed Teardown nobody knows, but it counts as lifted")
	}
	f.fail = nil
	if err := m.Teardown(); err != nil || m.Blocked() {
		t.Errorf("err=%v blocked=%v", err, m.Blocked())
	}
}

func TestTheBlockOfAnotherCopy(t *testing.T) {
	dying, f, _ := fakeVPN(t)
	if _, err := dying.lock(); err != nil {
		t.Fatal(err)
	}
	next := &windowsTunManager{elevated: true}
	next.elevatedOnce.Do(func() {})
	if next.Blocked() {
		t.Fatal("a copy that is still running counts as dead")
	}
	if err := next.Teardown(); err != nil || next.Blocked() || f.count("block everything") == 0 {
		t.Fatalf("took the block of another process, or cannot live next to it: %v", err)
	}
	if err := ReleaseLeftover(); !errors.Is(err, errGateInUse) {
		t.Errorf("the uninstaller does not know about the other copy: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if next.SettleBlock(ctx) {
		t.Error("nobody knows yet, but it counts as left behind")
	}
	dying.gate.live.Close() // Windows does this when a process ends
	if !next.SettleBlock(t.Context()) {
		t.Error("the block that is left is not seen")
	}
	if err := next.Teardown(); err != nil || next.SettleBlock(t.Context()) || next.Blocked() {
		t.Errorf("err=%v, or it still counts as blocked", err)
	}
}

func TestHalfAddedRulesDoNotCount(t *testing.T) {
	g, f := new(gate), newFakeFirewall(t)
	if _, err := g.closeSelected(nil); err != nil {
		t.Fatal(err)
	}
	added := 0
	third := func(call string) error {
		if strings.HasPrefix(call, "add") {
			if added++; added == 3 {
				return errBusy
			}
		}
		return nil
	}

	f.fail = third
	if g.allow([]uint64{7}) == nil || f.count("allow an adapter") != 0 {
		t.Errorf("%d rules of a failed permit are left", f.count("allow an adapter"))
	}
	f.fail = nil
	if err := g.allow([]uint64{7}); err != nil || f.count("allow an adapter") != len(gateLayers) {
		t.Errorf("the card is not allowed the second time: %v", err)
	}

	f.failOn("no names over other cards")
	if g.guideNames(7) == nil {
		t.Error("names can leave over other cards, but there is no error")
	}
	f.fail = nil
	if err := g.guideNames(7); err != nil || f.count("no names over other cards") != len(gateLayers) {
		t.Errorf("names can still leave over other cards: %v", err)
	}

	f.failOn("delete chori: allow an adapter")
	if g.allow(nil) == nil {
		t.Error("the card is still allowed, but there is no error")
	}
	f.fail = nil
	if err := g.allow(nil); err != nil || f.count("allow an adapter") != 0 {
		t.Errorf("the card is still allowed: %v", err)
	}
}

func TestNamesNeverLeaveWhileAppsAreSelected(t *testing.T) {
	m, f, _ := fakeVPN(t)
	if err := m.AttachCore(&core.Instance{}); err != nil {
		t.Fatal(err)
	}
	f.fail = func(call string) error {
		if call == "commit" && f.count("no names over other cards") == 0 {
			t.Error("the full block ended before names were kept on the card")
		}
		return nil
	}
	m.SelectApps(&[]string{program(t, "picked.exe")})
	if err := m.AttachCore(&core.Instance{}); err != nil {
		t.Fatal(err)
	}
	if f.count("block everything") != 0 || f.count("block picked.exe") == 0 {
		t.Error("the selection does not apply")
	}
}

func TestNamesStayGuidedUntilEverythingIsBlocked(t *testing.T) {
	g, f := new(gate), newFakeFirewall(t)
	if _, err := g.closeSelected(nil); err != nil {
		t.Fatal(err)
	}
	if err := g.guideNames(7); err != nil {
		t.Fatal(err)
	}
	var calls []string
	f.fail = func(call string) error {
		calls = append(calls, call)
		return nil
	}
	if err := g.close(); err != nil {
		t.Fatal(err)
	}
	freed := slices.IndexFunc(calls, func(c string) bool { return strings.Contains(c, "names over other cards") })
	if commit := slices.Index(calls, "commit"); freed < commit {
		t.Error("names were free before everything was blocked")
	}
	if f.count("names over") != 0 {
		t.Error("the rules for names are left")
	}
}
