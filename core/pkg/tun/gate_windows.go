package tun

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/tailscale/wf"
	"golang.org/x/sys/windows"
)

// The gate blocks other apps in the Windows firewall engine while VPN mode is
// on. The blocks stay when this process dies, but the permits for captured
// adapters go with it, so a crash cuts apps off instead of exposing them.
type gate struct {
	mu      sync.Mutex
	live    *wf.Session // owns the permits, Windows removes them if we exit
	adapter map[uint64][]wf.RuleID
}

// Fixed IDs let the next run find and remove what a dead one left behind.
var (
	gateSublayer = wf.SublayerID{Data1: 0x7a1c5e00, Data2: 0x3d52, Data3: 0x4b8e, Data4: [8]byte{0x9f, 0x14, 0x63, 0x68, 0x6f, 0x72, 0x69, 0x01}}
	gateOwner    = wf.SublayerID{Data1: 0x7a1c5e01, Data2: 0x3d52, Data3: 0x4b8e, Data4: [8]byte{0x9f, 0x14, 0x63, 0x68, 0x6f, 0x72, 0x69, 0x01}}
)

func gateRuleID(n int) wf.RuleID {
	return wf.RuleID{Data1: 0x7a1c6000 + uint32(n), Data2: 0x3d52, Data3: 0x4b8e, Data4: [8]byte{0x9f, 0x14, 0x63, 0x68, 0x6f, 0x72, 0x69, 0x01}}
}

const (
	maxGateRules = 128 // more than any version has used

	fwpFilterNotFound   = syscall.Errno(0x80320003)
	fwpSublayerNotFound = syscall.Errno(0x80320007)
	fwpAlreadyExists    = syscall.Errno(0x80320009)
)

// A higher weight wins. DNS is blocked above the local network, because the
// router would resolve names outside the tunnel.
const (
	weightBlockAll uint64 = iota
	weightNearby
	weightBlockDNS
	weightAdapter
	weightSelf
)

type gateLayer struct {
	id wf.LayerID
	v6 bool
}

var gateLayers = []gateLayer{
	{wf.LayerALEAuthConnectV4, false},
	{wf.LayerALEAuthRecvAcceptV4, false},
	{wf.LayerALEAuthConnectV6, true},
	{wf.LayerALEAuthRecvAcceptV6, true},
}

var nearby4 = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "224.0.0.0/4", "255.255.255.255/32"}
var nearby6 = []string{"fe80::/10", "fc00::/7", "ff00::/8"}

func equal(field wf.FieldID, value any) *wf.Match {
	return &wf.Match{Field: field, Op: wf.MatchTypeEqual, Value: value}
}

// blockRules allow loopback, the local network and DHCP, and block the rest.
func blockRules() []*wf.Rule {
	var rules []*wf.Rule
	add := func(name string, layer wf.LayerID, weight uint64, action wf.Action, conditions ...*wf.Match) {
		rules = append(rules, &wf.Rule{
			ID: gateRuleID(len(rules)), Name: "chori: " + name, Layer: layer, Sublayer: gateSublayer,
			Weight: weight, Action: action, Conditions: conditions,
		})
	}
	for _, layer := range gateLayers {
		nets, client, server := nearby4, uint16(68), uint16(67)
		if layer.v6 {
			nets, client, server = nearby6, 546, 547
		}
		add("block everything", layer.id, weightBlockAll, wf.ActionBlock)
		add("block DNS", layer.id, weightBlockDNS, wf.ActionBlock, equal(wf.FieldIPRemotePort, uint16(53)))
		add("allow loopback", layer.id, weightSelf, wf.ActionPermit,
			&wf.Match{Field: wf.FieldFlags, Op: wf.MatchTypeFlagsAllSet, Value: wf.ConditionFlagIsLoopback})
		add("allow DHCP", layer.id, weightNearby, wf.ActionPermit,
			equal(wf.FieldIPProtocol, wf.IPProtoUDP), equal(wf.FieldIPLocalPort, client), equal(wf.FieldIPRemotePort, server))
		for _, n := range nets {
			add("allow the local network", layer.id, weightNearby, wf.ActionPermit,
				equal(wf.FieldIPRemoteAddress, netip.MustParsePrefix(n)))
		}
	}
	return rules
}

// permit adds rules that last until this process ends or removes them.
func (g *gate) permit(name string, weight uint64, condition *wf.Match) ([]wf.RuleID, error) {
	var ids []wf.RuleID
	for _, layer := range gateLayers {
		guid, err := windows.GenerateGUID()
		if err != nil {
			return ids, err
		}
		rule := &wf.Rule{
			ID: wf.RuleID(guid), Name: "chori: " + name, Layer: layer.id, Sublayer: gateSublayer,
			Weight: weight, Action: wf.ActionPermit, Conditions: []*wf.Match{condition},
		}
		if err := g.live.AddRule(rule); err != nil {
			return ids, err
		}
		ids = append(ids, rule.ID)
	}
	return ids, nil
}

// ownPrograms are the ones that carry the tunnel.
func ownPrograms() ([]string, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	paths := []string{self}
	for _, helper := range []string{"tor", "aether", "psiphon"} {
		found, _ := filepath.Glob(filepath.Join(filepath.Dir(self), helper, "*.exe"))
		paths = append(paths, found...)
	}
	return paths, nil
}

var errGateInUse = errors.New("another copy of chori is running in VPN mode")

// close blocks every app but chori. It is safe to call again, and then ends
// the access that open gave.
func (g *gate) close() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.live != nil {
		return g.allowLocked(nil)
	}
	if err := g.armLocked(); err != nil {
		if g.live != nil {
			g.live.Close()
			g.live = nil
		}
		return fmt.Errorf("set up the kill switch: %w", err)
	}
	return nil
}

func (g *gate) armLocked() error {
	live, err := wf.New(&wf.Options{Name: "chori VPN", Dynamic: true})
	if err != nil {
		return err
	}
	g.live, g.adapter = live, map[uint64][]wf.RuleID{}
	if err := live.AddSublayer(&wf.Sublayer{ID: gateOwner, Name: "chori VPN owner"}); err != nil {
		if errors.Is(err, fwpAlreadyExists) {
			return errGateInUse
		}
		return err
	}

	static, err := wf.New(&wf.Options{Name: "chori kill switch"})
	if err != nil {
		return err
	}
	defer static.Close()
	err = static.AddSublayer(&wf.Sublayer{ID: gateSublayer, Name: "chori kill switch", Weight: 0xffff})
	if err != nil && !errors.Is(err, fwpAlreadyExists) {
		return err
	}
	// chori's own access comes before the block, so its connections survive.
	programs, err := ownPrograms()
	if err != nil {
		return err
	}
	for _, path := range programs {
		id, err := wf.AppID(path)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
		if _, err := g.permit("allow "+filepath.Base(path), weightSelf, equal(wf.FieldALEAppID, id)); err != nil {
			return err
		}
	}

	tx, err := static.BeginTransaction()
	if err != nil {
		return err
	}
	defer tx.Abort()
	if err := deleteGateRules(static); err != nil {
		return err
	}
	for _, rule := range blockRules() {
		if err := static.AddRule(rule); err != nil {
			return fmt.Errorf("%s: %w", rule.Name, err)
		}
	}
	return tx.Commit()
}

func deleteGateRules(s *wf.Session) error {
	for n := range maxGateRules {
		if err := s.DeleteRule(gateRuleID(n)); err != nil && !errors.Is(err, fwpFilterNotFound) {
			return err
		}
	}
	return nil
}

// allow lets apps use the given interfaces only. Capture must already cover
// them, because this is what puts their traffic on the network.
func (g *gate) allow(luids []uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.allowLocked(luids)
}

func (g *gate) allowLocked(luids []uint64) error {
	if g.live == nil {
		return errors.New("the kill switch is not set up")
	}
	var errs []error
	keep := make(map[uint64]bool, len(luids))
	for _, luid := range luids {
		keep[luid] = true
	}
	for luid, ids := range g.adapter {
		if keep[luid] {
			continue
		}
		for _, id := range ids {
			if err := g.live.DeleteRule(id); err != nil && !errors.Is(err, fwpFilterNotFound) {
				errs = append(errs, err)
			}
		}
		delete(g.adapter, luid)
	}
	for luid := range keep {
		if _, ok := g.adapter[luid]; ok {
			continue
		}
		ids, err := g.permit("allow a captured adapter", weightAdapter, equal(wf.FieldIPLocalInterface, luid))
		g.adapter[luid] = ids
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// release gives every app its direct network back.
func (g *gate) release() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.releaseLocked()
}

func (g *gate) releaseLocked() error {
	if g.live == nil {
		// Another copy of chori may be using the block.
		if left, err := blockLeftBehind(); err != nil || !left {
			return err
		}
	} else {
		g.live.Close()
		g.live = nil
	}
	static, err := wf.New(&wf.Options{Name: "chori kill switch"})
	if err != nil {
		return err
	}
	defer static.Close()
	tx, err := static.BeginTransaction()
	if err != nil {
		return err
	}
	defer tx.Abort()
	if err := deleteGateRules(static); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// The sublayer is empty now. Windows may still be dropping the permits.
	for range 20 {
		if err = static.DeleteSublayer(gateSublayer); err == nil || errors.Is(err, fwpSublayerNotFound) {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return err
}

// blockLeftBehind reports a block whose process is gone. It waits a moment for
// one that is just going, because the app restarts a dead core at once.
func blockLeftBehind() (bool, error) {
	s, err := wf.New(&wf.Options{Name: "chori kill switch"})
	if err != nil {
		return false, err
	}
	defer s.Close()
	for range 10 {
		sublayers, err := s.Sublayers()
		if err != nil {
			return false, err
		}
		has := func(id wf.SublayerID) bool {
			return slices.ContainsFunc(sublayers, func(sl *wf.Sublayer) bool { return sl.ID == id })
		}
		if !has(gateOwner) {
			return has(gateSublayer), nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false, nil
}

// ReleaseLeftover lifts a block that a dead chori left, for the uninstaller.
func ReleaseLeftover() error {
	return new(gate).release()
}
