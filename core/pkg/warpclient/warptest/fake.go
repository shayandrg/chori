// Package warptest turns a test binary into a stand-in for Aether. Import it
// for its side effect, call Fake, and use the test binary as the executable.
package warptest

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const modeEnv = "CHORI_FAKE_AETHER"

// Gateway is what the fake says it connected to.
const Gateway = "192.0.2.10:443"

// Fake makes child processes of this test act as Aether. mode lists what
// works, out of: h3, h2, wg, register, fragment (registering only works with
// --fragment), crash (a tunnel dies a second after it starts).
func Fake(t testing.TB, mode string) string {
	t.Setenv(modeEnv, mode+",")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

// Calls returns the command lines the fake was started with in dir.
func Calls(dir string) []string {
	raw, _ := os.ReadFile(filepath.Join(dir, "calls"))
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

func init() {
	if mode := os.Getenv(modeEnv); mode != "" && slices.Contains(os.Args, "--config") {
		run(strings.Split(mode, ","), os.Args[1:])
	}
}

// LossyGateway answers WireGuard handshakes the way a filtered network lets
// them through: one new connection in passes gets replies, the rest never do.
// kill cuts off the connections that got through so far.
func LossyGateway(t testing.TB, passes int) (addr string, kill func()) {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	var mu sync.Mutex
	seen := map[string]bool{} // whether each connection gets replies
	go func() {
		buf := make([]byte, 2048)
		for {
			n, from, err := pc.ReadFrom(buf)
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if err != nil || n != len(hello()) || buf[0] != 1 {
				continue
			}
			mu.Lock()
			open, known := seen[from.String()]
			if !known {
				open = len(seen)%passes == passes-1
				seen[from.String()] = open
			}
			mu.Unlock()
			if open {
				_, _ = pc.WriteTo(append([]byte{2}, make([]byte, 91)...), from)
			}
		}
	}()
	return pc.LocalAddr().String(), func() {
		mu.Lock()
		defer mu.Unlock()
		for from := range seen {
			seen[from] = false
		}
	}
}

// hello has the size and type of WireGuard's first message.
func hello() []byte { return append([]byte{1}, make([]byte, 147)...) }

// Handshake sends hello to addr until it is answered or the time is up.
func Handshake(addr string, limit time.Duration) bool {
	conn, err := net.Dial("udp4", addr)
	if err != nil {
		return false
	}
	defer conn.Close()
	buf := make([]byte, 2048)
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); {
		_, _ = conn.Write(hello())
		_ = conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
		if n, err := conn.Read(buf); err == nil && n == 92 {
			return true
		}
	}
	return false
}

func value(args []string, flag string) string {
	if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

func run(works, args []string) {
	if f, err := os.OpenFile("calls", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintln(f, strings.Join(args, " "))
		f.Close()
	}
	config := value(args, "--config")
	masque := strings.TrimSuffix(config, ".toml") + "-masque.toml"
	if identity := value(args, "--register"); identity != "" {
		if !slices.Contains(works, "register") &&
			!(slices.Contains(works, "fragment") && slices.Contains(args, "--fragment")) {
			fmt.Fprintln(os.Stderr, "Error: api refused")
			os.Exit(1)
		}
		if identity == "masque" {
			config = masque
		}
		_ = os.WriteFile(config, []byte("identity"), 0o600)
		os.Exit(0)
	}

	name := "h3"
	if slices.Contains(args, "--h2") {
		name = "h2"
	} else if slices.Contains(args, "--wg") {
		name = "wg"
	}
	ln, err := net.Listen("tcp", value(args, "--bind"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
	if !slices.Contains(works, name) {
		// Like the real one: the port is open, but nothing is ever served.
		fmt.Println("[2026-01-01T00:00:00.000Z WARN  aether::modes] [-] no usable gateway found")
		for { // a bare select would trip Go's deadlock check
			time.Sleep(time.Hour)
		}
	}
	if name == "wg" && !Handshake(value(args, "--wg-peer"), 30*time.Second) {
		os.Exit(1)
	}
	memory := strings.TrimSuffix(config, ".toml") + "-lastconn.toml"
	if name != "wg" {
		memory = strings.TrimSuffix(masque, ".toml") + "-lastconn.toml"
	}
	if raw, err := os.ReadFile(memory); err == nil {
		_ = os.WriteFile("recalled-"+name, raw, 0o600)
	}
	_ = os.WriteFile(memory, []byte("peer = \""+Gateway+"\"\ncarrier = \""+name+
		"\"\nrecent = [\n    \""+Gateway+"\",\n    \"192.0.2.66:500\",\n]\nsni = \"\"\n"), 0o600)
	edge := Gateway
	if peer := value(args, "--peer"); peer != "" {
		edge = peer
	}
	fmt.Println("[2026-01-01T00:00:00.000Z INFO  aether::modes] [+] using cloudflare edge " + edge)
	if slices.Contains(works, "crash") {
		time.AfterFunc(time.Second, func() { os.Exit(3) })
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			os.Exit(1)
		}
		go serve(conn)
	}
}

func serve(conn net.Conn) {
	defer conn.Close()
	head := make([]byte, 2)
	if _, err := io.ReadFull(conn, head); err != nil {
		return
	}
	_, _ = io.CopyN(io.Discard, conn, int64(head[1]))
	_, _ = conn.Write([]byte{5, 0})
	req := make([]byte, 4)
	if _, err := io.ReadFull(conn, req); err != nil {
		return
	}
	var host string
	switch req[3] {
	case 1:
		ip := make([]byte, 4)
		_, _ = io.ReadFull(conn, ip)
		host = net.IP(ip).String()
	case 3:
		n := make([]byte, 1)
		_, _ = io.ReadFull(conn, n)
		name := make([]byte, n[0])
		_, _ = io.ReadFull(conn, name)
		host = string(name)
	default:
		return
	}
	port := make([]byte, 2)
	_, _ = io.ReadFull(conn, port)
	up, err := net.Dial("tcp", net.JoinHostPort(host, fmt.Sprint(binary.BigEndian.Uint16(port))))
	if err != nil {
		_, _ = conn.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer up.Close()
	_, _ = conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	go func() { _, _ = io.Copy(up, conn); up.Close() }()
	_, _ = io.Copy(conn, up)
}
