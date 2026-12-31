//go:build linux && !android

// Package assist lets the VPN service ask the user's own chori-core which
// program a connection belongs to. The service may not see that itself, and the
// rights to do so would make it nearly root.
package assist

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/user"
	"strings"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/portproc"
	"golang.org/x/sys/unix"
)

const timeout = 3 * time.Second

type question struct {
	Routing *model.RoutingConfig `json:"routing,omitempty"`
	Network string               `json:"network,omitempty"`
	From    netip.AddrPort       `json:"from"`
	To      netip.AddrPort       `json:"to"`
}

type answer struct {
	Routing *model.RoutingConfig `json:"routing,omitempty"`
	Socket  portproc.Socket      `json:"socket"`
	Found   bool                 `json:"found"`
}

// Both cores know the app: it started this one and called the service.
func address(app int) string { return fmt.Sprintf("@chori-programs-%d", app) }

// Serve answers the VPN service for as long as this core runs.
func Serve(rules func(*model.RoutingConfig) *model.RoutingConfig) error {
	app := os.Getppid()
	if app == 1 {
		return nil // this is the service
	}
	ln, err := net.Listen("unix", address(app))
	if err != nil {
		return err
	}
	go serve(ln, rules)
	return nil
}

func serve(ln net.Listener, rules func(*model.RoutingConfig) *model.RoutingConfig) {
	for {
		conn, err := ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go func() {
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(timeout))
			var q question
			if !mayAsk(conn) || json.NewDecoder(conn).Decode(&q) != nil {
				return
			}
			var a answer
			if q.Routing != nil {
				a.Routing = rules(q.Routing)
			} else {
				a.Socket, a.Found = portproc.Owner(q.Network, q.From, q.To)
			}
			_ = json.NewEncoder(conn).Encode(a)
		}()
	}
}

// mayAsk keeps other users from learning what this one runs.
func mayAsk(conn net.Conn) bool {
	peer, err := peerOf(conn)
	if err != nil {
		return false
	}
	if peer.Uid == 0 || int(peer.Uid) == os.Getuid() {
		return true
	}
	u, err := user.LookupId(fmt.Sprint(peer.Uid))
	return err == nil && (u.Username == "chori-tunnel" || u.Username == "chori-dev-tunnel")
}

func peerOf(conn net.Conn) (*unix.Ucred, error) {
	raw, err := conn.(*net.UnixConn).SyscallConn()
	if err != nil {
		return nil, err
	}
	var peer *unix.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		peer, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return nil, err
	}
	return peer, credErr
}

// caller is the app that opened this service, or nil in any other core. systemd
// hands over the app's socket as stdin.
var caller = func() *unix.Ucred {
	peer, err := unix.GetsockoptUcred(0, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil || peer.Pid <= 1 {
		return nil
	}
	return peer
}

func ask(app *unix.Ucred, q question) (answer, error) {
	conn, err := net.DialTimeout("unix", address(int(app.Pid)), timeout)
	if err != nil {
		return answer{}, err
	}
	defer conn.Close()
	// Any user could have taken the address.
	if peer, err := peerOf(conn); err != nil || peer.Uid != app.Uid {
		return answer{}, errors.New("another user answers for the app")
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	var a answer
	if err := json.NewEncoder(conn).Encode(q); err != nil {
		return a, err
	}
	return a, json.NewDecoder(conn).Decode(&a)
}

// Rules passes cfg through the rules function of the user's core. In a core
// that is not the service it uses local instead.
func Rules(cfg *model.RoutingConfig, local func(*model.RoutingConfig) *model.RoutingConfig) (*model.RoutingConfig, error) {
	app := caller()
	if app == nil {
		return local(cfg), nil
	}
	a, err := ask(app, question{Routing: cfg})
	if err == nil && a.Routing == nil {
		err = errors.New("empty answer")
	}
	return a.Routing, err
}

// Program returns the socket behind a connection. Its path is empty for a
// program of another user or a virtual machine. It returns an error when the
// connection could belong to any app of the user.
func Program(network string, from, to netip.AddrPort) (portproc.Socket, error) {
	uid := os.Getuid()
	var a answer
	if app := caller(); app != nil {
		var err error
		if a, err = ask(app, question{Network: network, From: from, To: to}); err != nil {
			return a.Socket, err
		}
		uid = int(app.Uid)
	} else {
		a.Socket, a.Found = portproc.Owner(network, from, to)
	}
	switch {
	case a.Socket.Path != "" || a.Found && a.Socket.UID != uid:
		return a.Socket, nil
	case !a.Found && forwards():
		return a.Socket, nil
	}
	return a.Socket, fmt.Errorf("no program found for %s %v", network, from)
}

// forwards reports whether virtual machines can send through this PC.
func forwards() bool {
	on, _ := os.ReadFile("/proc/sys/net/ipv4/ip_forward")
	return strings.TrimSpace(string(on)) == "1"
}
