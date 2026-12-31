//go:build linux && !android

package xraywrap

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/xtls/xray-core/core"
)

// TestSelectedAppsUseTheTunnel needs root in a network namespace of its own:
// unshare -n env CHORI_NET_TEST=1 ./xraywrap.test -test.run TestSelectedAppsUseTheTunnel
func TestSelectedAppsUseTheTunnel(t *testing.T) {
	if os.Getenv("CHORI_NET_TEST") == "" {
		t.Skip("CHORI_NET_TEST is not set")
	}
	if os.Getenv("CHORI_NET_TEST") == "dial" {
		conn, err := net.DialTimeout("tcp", "192.0.2.1:80", 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		data, _ := io.ReadAll(conn)
		fmt.Printf("reached %s\n", data)
		return
	}
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v (%s)", args, err, out)
		}
	}
	run("ip", "link", "set", "lo", "up")
	exit := func(name string) map[string]any {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				_, _ = io.WriteString(conn, name)
				conn.Close()
			}
		}()
		return map[string]any{"tag": name, "protocol": "freedom", "settings": map[string]any{"redirect": ln.Addr().String()}}
	}
	outbounds := []any{exit("proxy"), exit("direct")}
	self, _ := os.Executable()

	// The dialer runs as a command in the terminal of my-editor.
	bin := t.TempDir()
	editor := filepath.Join(bin, "my-editor")
	run("cp", "/bin/bash", editor)

	for _, c := range []struct {
		app, rule, want string
	}{
		{filepath.Base(self), SelectedAppsRule, "proxy"},
		{"my-editor", SelectedAppsRule, "proxy"},
		{"my-editor", "own-rule", "direct"},
		{"another-app", SelectedAppsRule, "direct"},
	} {
		routing := &model.RoutingConfig{FinalAction: "direct", Rules: []model.RoutingRule{
			{ID: c.rule, Enabled: true, Action: "proxy", Processes: []string{c.app}},
		}}
		data, _ := json.Marshal(map[string]any{
			"inbounds":  []any{map[string]any{"tag": "tun-in", "protocol": "tun", "settings": map[string]any{"name": "chori0", "MTU": 1500}}},
			"outbounds": outbounds,
			"routing":   map[string]any{"rules": BuildXrayRouting(routing, model.ModeTun, nil)["rules"].([]any)[3:]},
		})
		cfg, err := core.LoadConfig("json", bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		inst, err := NewCoreWithSharedDialer(cfg)
		if err != nil {
			t.Fatal(err)
		}
		IdentifyPrograms(inst, routing)
		if err := inst.Start(); err != nil {
			t.Fatal(err)
		}
		run("ip", "addr", "add", "172.19.0.1/30", "dev", "chori0")
		run("ip", "link", "set", "chori0", "up")
		run("ip", "route", "add", "default", "dev", "chori0")
		// Another process connects, as this one counts as chori itself.
		dial := exec.Command(editor, "-c", `bash -c "$0 -test.run ^TestSelectedAppsUseTheTunnel$; true"; true`, self)
		dial.Env = append(os.Environ(), "CHORI_NET_TEST=dial")
		if out, err := dial.CombinedOutput(); err != nil || !strings.Contains(string(out), "reached "+c.want+"\n") {
			t.Errorf("%s for %s, want %s: %v\n%s", c.rule, c.app, c.want, err, out)
		}
		if err := CloseInstance(inst); err != nil {
			t.Fatal(err)
		}
	}
}
