package machelper

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

type session struct {
	conn   *net.UnixConn
	gid    int
	lock   *os.File
	tunnel string // the card that this session opened
	active bool

	scope         scopedRoute // added by this session
	stopFollowing func()
}

// guardState outlives the helper, so that a later session can lift the block.
type guardState struct {
	Token string `json:"token"` // what pfctl wants to turn the firewall off again
}

// Serve handles the connection that launchd passes as standard input.
func Serve() error {
	accepted, err := net.FileConn(os.Stdin)
	if err != nil {
		return err
	}
	conn, ok := accepted.(*net.UnixConn)
	if !ok {
		return errors.New("not started by launchd")
	}
	defer conn.Close()
	if err := checkUser(conn); err != nil {
		return err
	}
	s := &session{conn: conn, gid: os.Getegid()}
	lines := bufio.NewScanner(conn)
	for lines.Scan() {
		var req request
		if json.Unmarshal(lines.Bytes(), &req) != nil || s.handle(req) != nil {
			break
		}
	}
	if s.active {
		return s.block()
	}
	return nil
}

func checkUser(conn *net.UnixConn) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var cred *unix.Xucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	}); err != nil {
		return err
	}
	if credErr != nil {
		return credErr
	}
	allowed := strings.Split(os.Getenv("CHORI_USERS"), ",")
	if cred.Uid != 0 && !slices.Contains(allowed, strconv.Itoa(int(cred.Uid))) {
		return fmt.Errorf("user %d may not control the VPN", cred.Uid)
	}
	return nil
}

func (s *session) handle(req request) error {
	wait := 6 * time.Second
	if req.Op == opState {
		wait = 2 * time.Second
	}
	if err := s.claim(wait); err != nil {
		return s.answer(reply{Error: err.Error(), Busy: errors.Is(err, ErrBusy)}, -1)
	}
	var out reply
	var err error
	switch req.Op {
	case opOpen:
		var fd int
		if fd, s.tunnel, err = openTunnel(); err == nil {
			// The card has to vanish with chori-core, so no copy stays here.
			defer unix.Close(fd)
			return s.answer(reply{Name: s.tunnel}, fd)
		}
	case opStart:
		err = s.start(req.DNS)
	case opBlock:
		err = s.block()
	case opRelease:
		err = s.release()
	case opState:
		out.Guarded = guarded()
	default:
		err = fmt.Errorf("unknown operation %q", req.Op)
	}
	if err != nil {
		out.Error = err.Error()
	}
	return s.answer(out, -1)
}

func (s *session) answer(r reply, fd int) error {
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	var rights []byte
	if fd >= 0 {
		rights = unix.UnixRights(fd)
	}
	_, _, err = s.conn.WriteMsgUnix(append(line, '\n'), rights, nil)
	return err
}

// claim makes this the only session that may change the network.
func (s *session) claim(wait time.Duration) error {
	if s.lock != nil {
		return nil
	}
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	for until := time.Now().Add(wait); ; time.Sleep(100 * time.Millisecond) {
		err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			s.lock = file
			return nil
		}
		if busy := errors.Is(err, unix.EWOULDBLOCK); !busy || !time.Now().Before(until) {
			file.Close()
			if busy {
				return ErrBusy
			}
			return err
		}
	}
}

func (s *session) start(dns string) error {
	if s.tunnel == "" {
		return errors.New("no network card was opened")
	}
	servers, err := dnsServers(dns)
	if err != nil {
		return err
	}
	if err := run("/sbin/ifconfig", s.tunnel, "inet", tunnelIP, tunnelPeer, "netmask", "255.255.255.252", "mtu", strconv.Itoa(mtu), "up"); err != nil {
		return err
	}
	// The guard comes first, so no app goes direct while the routes change.
	if err := s.guard(s.tunnel); err != nil {
		return err
	}
	s.active = true
	if s.stopFollowing == nil {
		if err := s.syncScope(); err != nil {
			return err
		}
		s.followNetwork()
	}
	// Two halves win over the default route, which stays for chori's own sockets.
	for _, half := range []string{"0.0.0.0/1", "128.0.0.0/1"} {
		if err := run("/sbin/route", "-q", "-n", "add", "-inet", half, "-interface", s.tunnel); err != nil {
			return err
		}
	}
	return setDNS(s.tunnel, servers)
}

func (s *session) block() error {
	// If this fails, the old guard stays, and it only allows the dead tunnel.
	err := s.guard("")
	s.end()
	return err
}

func (s *session) release() error {
	s.end()
	if !guarded() {
		return nil
	}
	if err := run("/sbin/pfctl", "-q", "-a", anchor, "-F", "rules"); err != nil {
		return fmt.Errorf("remove VPN guard: %w", err)
	}
	var state guardState
	if data, err := os.ReadFile(statePath); err == nil {
		_ = json.Unmarshal(data, &state)
	}
	if state.Token != "" {
		_ = run("/sbin/pfctl", "-q", "-X", state.Token)
	}
	return os.Remove(statePath)
}

// end takes the routes and the DNS setting back.
func (s *session) end() {
	s.dropScope()
	// The routes go away with the card. For a missing card, route would ask DNS
	// for its name and wait.
	if _, err := net.InterfaceByName(s.tunnel); err == nil {
		for _, half := range []string{"0.0.0.0/1", "128.0.0.0/1"} {
			_ = run("/sbin/route", "-q", "-n", "delete", "-inet", half, "-interface", s.tunnel)
		}
	}
	_ = scutil(dnsRemoval)
	forgetNames()
	s.tunnel, s.active = "", false
}

func guarded() bool {
	_, err := os.Stat(statePath)
	return err == nil
}

var pfToken = regexp.MustCompile(`Token : (\d+)`)

func (s *session) guard(tunnel string) error {
	if s.gid == 0 {
		return errors.New("the VPN helper is damaged. Install it again")
	}
	if err := usesAnchor(); err != nil {
		return err
	}
	cmd, done := command("/sbin/pfctl", "-q", "-a", anchor, "-f", "-")
	defer done()
	cmd.Stdin = strings.NewReader(guardRules(s.gid, tunnel))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("install VPN guard: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	if guarded() {
		return nil
	}
	out, err := output("/sbin/pfctl", "-E")
	if err != nil {
		return fmt.Errorf("turn on the firewall: %w (%s)", err, strings.TrimSpace(out))
	}
	var state guardState
	if m := pfToken.FindStringSubmatch(out); m != nil {
		state.Token = m[1]
	}
	data, _ := json.Marshal(state)
	if err := os.WriteFile(statePath, data, 0o644); err != nil {
		return err
	}
	// Connections that another rule set allowed earlier would skip the guard.
	return run("/sbin/pfctl", "-q", "-F", "states")
}

// usesAnchor makes sure that the main rules lead to the guard.
func usesAnchor() error {
	const call = `anchor "com.apple/*"`
	rules, err := output("/sbin/pfctl", "-q", "-s", "rules")
	if err == nil && strings.Contains(rules, call) {
		return nil
	}
	if err == nil && strings.TrimSpace(rules) != "" {
		return errors.New("another firewall replaced the rules of macOS, so chori cannot protect the VPN")
	}
	if err := run("/sbin/pfctl", "-q", "-f", "/etc/pf.conf"); err != nil {
		return err
	}
	if rules, err = output("/sbin/pfctl", "-q", "-s", "rules"); err != nil {
		return err
	}
	if !strings.Contains(rules, call) {
		return errors.New("/etc/pf.conf was changed, so chori cannot protect the VPN")
	}
	return nil
}

func setDNS(tunnel string, servers []string) error {
	for _, primary := range []bool{false, true} {
		if err := scutil(dnsScript(tunnel, servers, primary)); err != nil {
			return err
		}
		for range 20 {
			if dump, err := output("/usr/sbin/scutil", "--dns"); err == nil && defaultNameserver(dump) == servers[0] {
				forgetNames()
				return nil
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	return errors.New("macOS did not take the DNS server of the VPN")
}

func scutil(script string) error {
	cmd, done := command("/usr/sbin/scutil")
	defer done()
	cmd.Stdin = strings.NewReader(script)
	return cmd.Run()
}

func forgetNames() {
	_ = run("/usr/bin/dscacheutil", "-flushcache")
	_ = run("/usr/bin/killall", "-HUP", "mDNSResponder")
}

func openTunnel() (fd int, name string, err error) {
	const sysprotoControl, utunIfname = 2, 2
	if fd, err = unix.Socket(unix.AF_SYSTEM, unix.SOCK_DGRAM, sysprotoControl); err != nil {
		return -1, "", err
	}
	defer func() {
		if err != nil {
			unix.Close(fd)
		}
	}()
	info := &unix.CtlInfo{}
	copy(info.Name[:], "com.apple.net.utun_control")
	if err = unix.IoctlCtlInfo(fd, info); err != nil {
		return -1, "", err
	}
	// Unit 0 lets macOS choose a free number.
	if err = unix.Connect(fd, &unix.SockaddrCtl{ID: info.Id}); err != nil {
		return -1, "", fmt.Errorf("create a network card: %w", err)
	}
	name, err = unix.GetsockoptString(fd, sysprotoControl, utunIfname)
	return fd, name, err
}

// command gives a system tool a time limit, as Disconnect waits for it.
func command(name string, args ...string) (*exec.Cmd, func()) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	return cmd, cancel
}

func output(name string, args ...string) (string, error) {
	cmd, done := command(name, args...)
	defer done()
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func run(name string, args ...string) error {
	if out, err := output(name, args...); err != nil {
		return fmt.Errorf("%s %s: %w (%s)", name, strings.Join(args, " "), err, strings.TrimSpace(out))
	}
	return nil
}
