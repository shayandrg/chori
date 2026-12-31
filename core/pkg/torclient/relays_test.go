package torclient

import (
	"context"
	"fmt"
	"net"
	"net/textproto"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestReadRelaysUsesOnlyWinningIdentity(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	a.SetDeadline(time.Now().Add(2 * time.Second))
	fp := strings.Repeat("A", 40)
	other := strings.Repeat("B", 40)
	bridge := strings.Repeat("C", 40)
	go func() {
		defer b.Close()
		server := textproto.NewConn(b)
		for {
			line, err := server.ReadLine()
			if err != nil {
				return
			}
			switch line {
			case "GETINFO circuit-status":
				fmt.Fprintf(b, "250+circuit-status=\r\n1 BUILT $%s~Other SOCKS_USERNAME=\"other\"\r\n2 BUILT $%s~First,$%s=Last SOCKS_USERNAME=\"winning\" CONFLUX_ID=a\r\n3 BUILT $%s~Second SOCKS_USERNAME=\"winning\" CONFLUX_ID=a\r\n9 BUILT $%s~Old SOCKS_USERNAME=\"idle\"\r\n10 BUILT $%s~New SOCKS_USERNAME=\"idle\"\r\n11 BUILT $%s~Bridge,$%s~Last SOCKS_USERNAME=\"bridged\"\r\n.\r\n250 OK\r\n", other, fp, other, fp, fp, fp, bridge, fp)
			case "GETINFO stream-status":
				fmt.Fprint(b, "250+stream-status=\r\n42 SUCCEEDED 3 example.invalid:443\r\n.\r\n250 OK\r\n")
			case "GETINFO ns/id/" + fp, "GETINFO ns/id/" + other:
				ip := "192.0.2.1"
				if strings.HasSuffix(line, other) {
					ip = "192.0.2.2"
				}
				fmt.Fprintf(b, "250+%s=\r\nr Relay id digest 2026-01-01 00:00:00 %s 443 0\r\ns Fast\r\n.\r\n250 OK\r\n", strings.TrimPrefix(line, "GETINFO "), ip)
			case "GETINFO ns/id/" + bridge:
				fmt.Fprint(b, "552 Unrecognized key\r\n")
			case "GETINFO desc/id/" + bridge:
				fmt.Fprintf(b, "250+desc/id/%s=\r\nrouter name 192.0.2.3 443 0 0\r\nplatform Tor\r\n.\r\n250 OK\r\n", bridge)
			case "GETINFO ip-to-country/192.0.2.1", "GETINFO ip-to-country/192.0.2.2", "GETINFO ip-to-country/192.0.2.3":
				fmt.Fprintf(b, "250-%s=de\r\n250 OK\r\n", strings.TrimPrefix(line, "GETINFO "))
			default:
				return
			}
		}
	}()
	c := textproto.NewConn(a)
	paths := readCircuits(c, "winning")
	if len(paths) != 2 || !paths[0].Attached || paths[0].ID != "3" || !paths[1].Linked {
		t.Fatalf("expected attached path first: %v", paths)
	}
	hops := paths[1].Relays
	if len(hops) != 2 || hops[0].IP != "192.0.2.1" || hops[1].IP != "192.0.2.2" || hops[0].Country != "DE" {
		t.Fatalf("incorrect circuit %v", hops)
	}
	if idle := readCircuits(c, "idle"); len(idle) != 2 || idle[0].ID != "10" {
		t.Fatalf("expected the newest path first: %v", idle)
	}
	if p := readCircuits(c, "bridged"); len(p) != 1 || len(p[0].Relays) != 2 || p[0].Relays[0].IP != "192.0.2.3" || p[0].Relays[0].Country != "DE" {
		t.Fatalf("bridge circuit missing: %v", p)
	}
	if len(readCircuits(c, "missing")) != 0 {
		t.Fatal("unrelated circuit exposed")
	}
}

func TestLiveCircuitLookup(t *testing.T) {
	port, _ := strconv.Atoi(os.Getenv("CHORI_TEST_CONTROL_PORT"))
	username := os.Getenv("CHORI_TEST_ISOLATION")
	if port == 0 || username == "" {
		t.Skip("requires running Chori Tor connection")
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	c := Client{controlPort: port, data: filepath.Join(dir, "Chori", "tor")}
	paths := c.Circuits(context.Background(), username)
	if len(paths) == 0 {
		t.Fatal("no paths")
	}
	for _, p := range paths {
		if len(p.Relays) < 3 {
			t.Fatal("incomplete circuit")
		}
		for _, hop := range p.Relays {
			if hop.Country == "" || hop.IP == "" {
				t.Fatal("missing relay metadata")
			}
		}
		t.Logf("verified %d relay addresses and countries, attached=%v linked=%v", len(p.Relays), p.Attached, p.Linked)
	}
}
