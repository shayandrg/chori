package tun

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/choriconnect/chori-core/pkg/applog"
	"github.com/tailscale/wf"
	"golang.org/x/sys/windows"
)

// The gate keeps all apps, or the selected ones, on chori's card. Its blocks
// outlive this process but its permits do not, so a crash exposes nothing.
type gate struct {
	mu       sync.Mutex
	live     firewall // owns the permits, Windows removes them if we exit
	adapter  map[uint64][]wf.RuleID
	names    []wf.RuleID
	namesTo  uint64      // the card that names go to
	stale    []wf.RuleID // dropped, but Windows did not delete them yet
	selected bool
	programs []string // the paths of programs that are blocked one by one
	blocked  int      // how many IDs those have, each with its own rules
}

type firewall interface {
	AddSublayer(*wf.Sublayer) error
	DeleteSublayer(wf.SublayerID) error
	Sublayers(...wf.ProviderID) ([]*wf.Sublayer, error)
	Providers() ([]*wf.Provider, error)
	AddRule(*wf.Rule) error
	DeleteRule(wf.RuleID) error
	Begin() (transaction, error)
	Close() error
}

type transaction interface {
	Commit() error
	Abort() error
}

type windowsFirewall struct{ *wf.Session }

func (f windowsFirewall) Begin() (transaction, error) { return f.BeginTransaction() }

// Tests replace it.
var openFirewall = func(opts *wf.Options) (firewall, error) {
	s, err := wf.New(opts)
	if err != nil {
		return nil, err
	}
	return windowsFirewall{s}, nil
}

// Fixed IDs let the next run find and remove what a dead one left behind.
var (
	gateSublayer = wf.SublayerID{Data1: 0x7a1c5e00, Data2: 0x3d52, Data3: 0x4b8e, Data4: [8]byte{0x9f, 0x14, 0x63, 0x68, 0x6f, 0x72, 0x69, 0x01}}
	// Only there while the block is limited to the selected apps.
	gateSelected = wf.SublayerID{Data1: 0x7a1c5e02, Data2: 0x3d52, Data3: 0x4b8e, Data4: [8]byte{0x9f, 0x14, 0x63, 0x68, 0x6f, 0x72, 0x69, 0x01}}
	gateOwner    = wf.SublayerID{Data1: 0x7a1c5e01, Data2: 0x3d52, Data3: 0x4b8e, Data4: [8]byte{0x9f, 0x14, 0x63, 0x68, 0x6f, 0x72, 0x69, 0x01}}
)

func gateRuleID(n int) wf.RuleID {
	return wf.RuleID{Data1: 0x7a1c6000 + uint32(n), Data2: 0x3d52, Data3: 0x4b8e, Data4: [8]byte{0x9f, 0x14, 0x63, 0x68, 0x6f, 0x72, 0x69, 0x01}}
}

const (
	maxGateRules = 128 // more than any version has used, without programs

	// The rules of each blocked program follow after maxGateRules.
	rulesPerProgram = 8
	maxPrograms     = 512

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

// blockRules allow loopback, the local network and DHCP. Unless only selected
// apps are blocked, they block the rest.
func blockRules(selected bool) []*wf.Rule {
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
		if !selected {
			add("block everything", layer.id, weightBlockAll, wf.ActionBlock)
			add("block DNS", layer.id, weightBlockDNS, wf.ActionBlock, equal(wf.FieldIPRemotePort, uint16(53)))
		}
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

// programRules block one program ID. n counts the blocked IDs from 0.
func programRules(n int, name, appID string) []*wf.Rule {
	var rules []*wf.Rule
	app := equal(wf.FieldALEAppID, appID)
	add := func(layer wf.LayerID, weight uint64, conditions ...*wf.Match) {
		rules = append(rules, &wf.Rule{
			ID: gateRuleID(maxGateRules + n*rulesPerProgram + len(rules)), Name: "chori: block " + name,
			Layer: layer, Sublayer: gateSublayer, Weight: weight, Action: wf.ActionBlock, Conditions: conditions,
		})
	}
	for _, layer := range gateLayers {
		add(layer.id, weightBlockAll, app)
		add(layer.id, weightBlockDNS, app, equal(wf.FieldIPRemotePort, uint16(53)))
	}
	return rules
}

// addLive adds a rule to every layer, or to none, that lasts until this process
// ends or removes it.
func (g *gate) addLive(name string, weight uint64, action wf.Action, conditions ...*wf.Match) ([]wf.RuleID, error) {
	var ids []wf.RuleID
	for _, layer := range gateLayers {
		guid, err := windows.GenerateGUID()
		if err != nil {
			return nil, errors.Join(err, g.dropLive(ids))
		}
		rule := &wf.Rule{
			ID: wf.RuleID(guid), Name: "chori: " + name, Layer: layer.id, Sublayer: gateSublayer,
			Weight: weight, Action: action, Conditions: conditions,
		}
		if err := g.live.AddRule(rule); err != nil {
			return nil, errors.Join(err, g.dropLive(ids))
		}
		ids = append(ids, rule.ID)
	}
	return ids, nil
}

// dropLive deletes live rules, and those that it could not delete before.
func (g *gate) dropLive(ids []wf.RuleID) error {
	var errs []error
	var stale []wf.RuleID
	for _, id := range append(g.stale, ids...) {
		if err := g.live.DeleteRule(id); err != nil && !errors.Is(err, fwpFilterNotFound) {
			errs = append(errs, err)
			stale = append(stale, id)
		}
	}
	g.stale = stale
	return errors.Join(errs...)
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

const ownerGoing = 10 // looks for a process that is just ending

// close blocks every app but chori. It is safe to call again, and then ends
// the access that allow gave.
func (g *gate) close() error { return g.arm(false, nil) }

// closeSelected blocks only these programs, given by their paths. It returns
// those it blocked, because a file can be gone.
func (g *gate) closeSelected(paths []string) ([]string, error) {
	if err := g.arm(true, paths); err != nil {
		return nil, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.programs), nil
}

func (g *gate) arm(selected bool, paths []string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	fresh := g.live == nil
	err := func() error {
		if fresh {
			if err := g.openLocked(); err != nil {
				return err
			}
		} else if err := g.allowLocked(nil); err != nil {
			return err
		}
		return g.blockLocked(selected, paths)
	}()
	if err == nil {
		applog.Logf("firewall: closed, selected apps only=%v, %d programs blocked", selected, g.blocked)
		return nil
	}
	applog.Logf("firewall: FAILED: %v", err)
	if fresh && g.live != nil {
		g.live.Close()
		g.live = nil
	}
	return fmt.Errorf("set up the kill switch: %w", err)
}

func openStatic() (firewall, error) {
	return openFirewall(&wf.Options{Name: "chori kill switch"})
}

func (g *gate) openLocked() error {
	live, err := openFirewall(&wf.Options{Name: "chori VPN", Dynamic: true})
	if err != nil {
		return err
	}
	g.live, g.adapter, g.names, g.stale, g.programs, g.blocked = live, map[uint64][]wf.RuleID{}, nil, nil, nil, 0
	if err := live.AddSublayer(&wf.Sublayer{ID: gateOwner, Name: "chori VPN owner"}); err != nil {
		if errors.Is(err, fwpAlreadyExists) {
			return errGateInUse
		}
		return err
	}

	static, err := openStatic()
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
		ids, err := appIDs(path)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
		for _, id := range ids {
			_, err := g.addLive("allow "+filepath.Base(path), weightSelf, wf.ActionPermit, equal(wf.FieldALEAppID, id))
			applog.Logf("firewall: always allow %s: %v", id, err)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// blockLocked replaces the lasting rules in one step, so there is no gap.
func (g *gate) blockLocked(selected bool, paths []string) error {
	static, err := openStatic()
	if err != nil {
		return err
	}
	defer static.Close()
	tx, err := static.Begin()
	if err != nil {
		return err
	}
	defer tx.Abort()
	if err := deleteGateRules(static); err != nil {
		return err
	}
	rules := blockRules(selected)
	var programs []string
	blocked := 0
	if selected {
		err := static.AddSublayer(&wf.Sublayer{ID: gateSelected, Name: "chori kill switch: selected apps"})
		if err != nil && !errors.Is(err, fwpAlreadyExists) {
			return err
		}
		for _, path := range paths {
			ids, err := appIDs(path)
			if err != nil {
				continue // block tries again if the program runs after all
			}
			if blocked+len(ids) > maxPrograms {
				return errTooManyPrograms
			}
			for _, id := range ids {
				rules = append(rules, programRules(blocked, filepath.Base(path), id)...)
				blocked++
			}
			programs = append(programs, path)
		}
	} else if err := static.DeleteSublayer(gateSelected); err != nil && !errors.Is(err, fwpSublayerNotFound) {
		return err
	}
	for _, rule := range rules {
		if err := static.AddRule(rule); err != nil {
			return fmt.Errorf("%s: %w", rule.Name, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	g.programs, g.blocked, g.selected = programs, blocked, selected
	if !selected {
		_ = g.freeNamesLocked() // harmless under the full block, and allow tries again
	}
	return nil
}

var errTooManyPrograms = fmt.Errorf("more than %d programs are selected", maxPrograms)

// block adds a program to those that closeSelected blocked.
func (g *gate) block(path string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.live == nil {
		return errGateClosed
	}
	if slices.ContainsFunc(g.programs, func(p string) bool { return strings.EqualFold(p, path) }) {
		return nil
	}
	ids, err := appIDs(path)
	if err != nil {
		return err
	}
	if g.blocked+len(ids) > maxPrograms {
		return errTooManyPrograms
	}
	static, err := openStatic()
	if err != nil {
		return err
	}
	defer static.Close()
	tx, err := static.Begin()
	if err != nil {
		return err
	}
	defer tx.Abort()
	for i, id := range ids {
		for _, rule := range programRules(g.blocked+i, filepath.Base(path), id) {
			if err := static.AddRule(rule); err != nil {
				return fmt.Errorf("%s: %w", rule.Name, err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	g.programs, g.blocked = append(g.programs, path), g.blocked+len(ids)
	return nil
}

// guideNames makes Windows' name service ask chori's card only. The names of
// selected apps would leave over the real one otherwise.
func (g *gate) guideNames(card uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.live == nil {
		return errGateClosed
	}
	if g.names != nil && g.namesTo == card {
		return nil
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	id, err := wf.AppID(filepath.Join(system, "svchost.exe"))
	if err != nil {
		return err
	}
	service, dns := equal(wf.FieldALEAppID, id), equal(wf.FieldIPRemotePort, uint16(53))
	permits, err := g.addLive("names over chori's card", weightAdapter, wf.ActionPermit, service, dns, equal(wf.FieldIPLocalInterface, card))
	if err != nil {
		return err
	}
	blocks, err := g.addLive("no names over other cards", weightBlockDNS, wf.ActionBlock, service, dns)
	if err != nil {
		return errors.Join(err, g.dropLive(permits))
	}
	before := g.names
	g.names, g.namesTo = append(permits, blocks...), card
	return g.dropLive(before)
}

// freeNames ends guideNames once there is no card that names could go to.
func (g *gate) freeNames() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.live == nil {
		return nil
	}
	return g.freeNamesLocked()
}

func (g *gate) freeNamesLocked() error {
	names := g.names
	g.names, g.namesTo = nil, 0
	return g.dropLive(names)
}

func deleteGateRules(s firewall) error {
	for n := range maxGateRules {
		if err := s.DeleteRule(gateRuleID(n)); err != nil && !errors.Is(err, fwpFilterNotFound) {
			return err
		}
	}
	for n := range maxPrograms {
		found := false
		for i := range rulesPerProgram {
			err := s.DeleteRule(gateRuleID(maxGateRules + n*rulesPerProgram + i))
			if err != nil && !errors.Is(err, fwpFilterNotFound) {
				return err
			}
			found = found || err == nil
		}
		if !found {
			break // they are numbered without gaps
		}
	}
	return nil
}

var errGateClosed = errors.New("the kill switch is not set up")

// allow lets apps use the given interfaces only.
func (g *gate) allow(luids []uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.allowLocked(luids)
}

func (g *gate) allowLocked(luids []uint64) error {
	if g.live == nil {
		return errGateClosed
	}
	var errs []error
	if err := g.dropLive(nil); err != nil {
		errs = append(errs, err)
	}
	keep := make(map[uint64]bool, len(luids))
	for _, luid := range luids {
		keep[luid] = true
	}
	for luid, ids := range g.adapter {
		if keep[luid] {
			continue
		}
		if err := g.dropLive(ids); err != nil {
			errs = append(errs, err)
		}
		delete(g.adapter, luid)
	}
	for luid := range keep {
		if _, ok := g.adapter[luid]; ok {
			continue
		}
		ids, err := g.addLive("allow an adapter", weightAdapter, wf.ActionPermit, equal(wf.FieldIPLocalInterface, luid))
		applog.Logf("firewall: let apps use the card with luid %#x: %v", luid, err)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		g.adapter[luid] = ids
	}
	return errors.Join(errs...)
}

// selectedOnly reports whether the block covers the selected apps only, also
// for a block that a dead chori left.
func (g *gate) selectedOnly() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.live != nil {
		return g.selected
	}
	left, selected, _ := blockLeftBehind()
	return left && selected
}

// held reports whether this process set up the block.
func (g *gate) held() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.live != nil
}

// release gives every app its direct network back. Call it again if it fails.
func (g *gate) release() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.releaseLocked()
}

func (g *gate) releaseLocked() (err error) {
	defer func() { applog.Logf("firewall: released: %v", err) }()
	if g.live == nil {
		// Another copy of chori may be using the block.
		if left, _, err := blockLeftBehind(); err != nil || !left {
			return err
		}
	} else {
		_ = g.allowLocked(nil)
		_ = g.freeNamesLocked()
	}
	static, err := openStatic()
	if err != nil {
		return err
	}
	defer static.Close()
	tx, err := static.Begin()
	if err != nil {
		return err
	}
	defer tx.Abort()
	if err := deleteGateRules(static); err != nil {
		return err
	}
	if err := static.DeleteSublayer(gateSelected); err != nil && !errors.Is(err, fwpSublayerNotFound) {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// Only now, because chori itself needs its permits while the block is there.
	if g.live != nil {
		g.live.Close()
		g.live = nil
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
// one that is just going, because the app restarts a dead core at once. If the
// process is still there after that, the error is errGateInUse.
func blockLeftBehind() (left, selected bool, err error) {
	s, err := openStatic()
	if err != nil {
		return false, false, err
	}
	defer s.Close()
	for range ownerGoing {
		sublayers, err := s.Sublayers()
		if err != nil {
			return false, false, err
		}
		has := func(id wf.SublayerID) bool {
			return slices.ContainsFunc(sublayers, func(sl *wf.Sublayer) bool { return sl.ID == id })
		}
		left, selected = has(gateSublayer), has(gateSelected)
		if !has(gateOwner) {
			return left, selected, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return left, selected, errGateInUse
}

// ReleaseLeftover lifts a block that a dead chori left, for the uninstaller.
func ReleaseLeftover() error {
	return new(gate).release()
}
