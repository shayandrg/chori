package torclient

import (
	"context"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"net/textproto"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
)

// Circuits returns the circuits of the tested isolation identity only, with the
// one in use first, or else the newest. Never infer
// a path from another circuit or send relay addresses to a GeoIP provider.
func (c *Client) Circuits(ctx context.Context, username string) []model.TorCircuit {
	if c.controlPort == 0 || username == "" {
		return nil
	}
	cookie, err := os.ReadFile(filepath.Join(c.data, "control_auth_cookie"))
	if err != nil || len(cookie) != 32 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", c.controlPort))
	if err != nil {
		return nil
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	control := textproto.NewConn(conn)
	if control.PrintfLine("AUTHENTICATE %s", hex.EncodeToString(cookie)) != nil {
		return nil
	}
	if _, _, err = control.ReadResponse(250); err != nil {
		return nil
	}
	return readCircuits(control, username)
}

func info(control *textproto.Conn, key string) string {
	if control.PrintfLine("GETINFO %s", key) != nil {
		return ""
	}
	line, err := control.ReadLine()
	if err != nil {
		return ""
	}
	var value string
	switch {
	case strings.HasPrefix(line, "250+"+key+"="):
		data, err := control.ReadDotBytes()
		if err != nil {
			return ""
		}
		value = string(data)
	case strings.HasPrefix(line, "250-"+key+"="):
		value = strings.TrimPrefix(line, "250-"+key+"=")
	default:
		return ""
	}
	if _, _, err = control.ReadResponse(250); err != nil {
		return ""
	}
	return value
}

// A SOCKS identity can have several paths, including both legs of a
// Conflux circuit. Only mark paths carrying the identity's streams as attached.
func readCircuits(control *textproto.Conn, username string) []model.TorCircuit {
	type pathInfo struct{ id, path, group string }
	var paths []pathInfo
	for _, line := range strings.Split(info(control, "circuit-status"), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[1] != "BUILT" {
			continue
		}
		var identity, group string
		for _, field := range fields[3:] {
			key, val, _ := strings.Cut(field, "=")
			switch key {
			case "SOCKS_USERNAME":
				identity = strings.Trim(val, "\"")
			case "CONFLUX_ID":
				group = val
			}
		}
		if identity == username && username != "" {
			paths = append(paths, pathInfo{fields[0], fields[2], group})
		}
	}
	if len(paths) == 0 {
		return nil
	}
	attached := map[string]bool{}
	for _, line := range strings.Split(info(control, "stream-status"), "\n") {
		f := strings.Fields(line)
		if len(f) >= 3 && f[1] == "SUCCEEDED" {
			attached[f[2]] = true
		}
	}
	groups := map[string]bool{}
	for _, p := range paths {
		if attached[p.id] && p.group != "" {
			groups[p.group] = true
		}
	}
	var circuits []model.TorCircuit
	for _, p := range paths {
		hops := readPath(control, p.path)
		if len(hops) == 0 {
			continue
		}
		circuits = append(circuits, model.TorCircuit{ID: p.id, Relays: hops, Attached: attached[p.id], Linked: !attached[p.id] && groups[p.group]})
	}
	sort.SliceStable(circuits, func(i, j int) bool {
		a, b := circuits[i], circuits[j]
		if a.Attached != b.Attached {
			return a.Attached
		}
		if a.Linked != b.Linked {
			return a.Linked
		}
		older, _ := strconv.Atoi(b.ID)
		id, _ := strconv.Atoi(a.ID)
		return id > older
	})
	return circuits
}

func relayIP(control *textproto.Conn, fp string) string {
	if r := strings.Fields(info(control, "ns/id/"+fp)); len(r) >= 9 && r[0] == "r" {
		return r[6]
	}
	// Bridges are not in the public list, but Tor has their own description.
	_, desc, _ := strings.Cut("\n"+info(control, "desc/id/"+fp), "\nrouter ")
	if r := strings.Fields(desc); len(r) > 1 {
		return r[1]
	}
	return ""
}

func readPath(control *textproto.Conn, path string) []model.TorRelay {
	var result []model.TorRelay
	for _, hop := range strings.Split(path, ",") {
		fp, _, _ := strings.Cut(strings.TrimPrefix(hop, "$"), "~")
		fp, _, _ = strings.Cut(fp, "=")
		if _, err := hex.DecodeString(fp); err != nil || len(fp) != 40 {
			return nil
		}
		addr, err := netip.ParseAddr(relayIP(control, fp))
		if err != nil {
			return nil
		}
		country := strings.ToUpper(strings.TrimSpace(info(control, "ip-to-country/"+addr.String())))
		if len(country) != 2 || country == "??" {
			country = ""
		}
		result = append(result, model.TorRelay{IP: addr.String(), Country: country})
	}
	return result
}
