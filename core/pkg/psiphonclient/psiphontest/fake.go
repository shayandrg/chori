// Package psiphontest turns a test binary into a stand-in for Psiphon's
// console client. Call Fake and use its result as the executable.
package psiphontest

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const modeEnv = "CHORI_FAKE_PSIPHON"

// Fake makes child processes of this test act as Psiphon. mode lists the
// clients that find a server, out of: cdn, all. "crash" ends the first run of
// one that did, and "broken" makes every run fail.
func Fake(t testing.TB, mode string) string {
	t.Setenv(modeEnv, mode)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

func init() {
	if mode := os.Getenv(modeEnv); mode != "" && slices.Contains(os.Args, "-serverList") {
		run(strings.Split(mode, ","))
	}
}

func notice(kind, data string) {
	fmt.Fprintf(os.Stderr, "{\"noticeType\":%q,\"data\":{%s}}\n", kind, data)
}

func run(mode []string) {
	raw, _ := os.ReadFile(os.Args[slices.Index(os.Args, "-config")+1])
	var conf struct {
		DataRootDirectory   string
		LocalSocksProxyPort int
	}
	_ = json.Unmarshal(raw, &conf)
	if slices.Contains(mode, "broken") {
		notice("Error", `"message":"bad config"`)
		os.Exit(1)
	}
	name := filepath.Base(conf.DataRootDirectory)
	if slices.Contains(mode, name) {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", conf.LocalSocksProxyPort))
		if err != nil {
			os.Exit(1)
		}
		notice("ConnectedServer", fmt.Sprintf(`"protocol":"TEST-%s"`, name))
		notice("Tunnels", `"count":1`)
		crashed := filepath.Join(conf.DataRootDirectory, "crashed")
		if _, err := os.Stat(crashed); err != nil && slices.Contains(mode, "crash") {
			_ = os.WriteFile(crashed, nil, 0o600)
			time.AfterFunc(300*time.Millisecond, func() { os.Exit(1) })
		}
		for {
			conn, err := ln.Accept()
			if err != nil {
				os.Exit(1)
			}
			go serve(conn)
		}
	}
	for { // a bare select would trip Go's deadlock check
		time.Sleep(time.Hour)
	}
}

// serve is a SOCKS5 server for IPv4 connections without a login.
func serve(c net.Conn) {
	defer c.Close()
	head := make([]byte, 2)
	if _, err := io.ReadFull(c, head); err != nil {
		return
	}
	if _, err := io.ReadFull(c, make([]byte, head[1])); err != nil {
		return
	}
	_, _ = c.Write([]byte{5, 0})
	req := make([]byte, 10)
	if _, err := io.ReadFull(c, req); err != nil || req[3] != 1 {
		return
	}
	up, err := net.DialTCP("tcp", nil, &net.TCPAddr{IP: req[4:8], Port: int(binary.BigEndian.Uint16(req[8:]))})
	if err != nil {
		_, _ = c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer up.Close()
	_, _ = c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	go func() { _, _ = io.Copy(up, c); _ = up.Close() }()
	_, _ = io.Copy(c, up)
}
