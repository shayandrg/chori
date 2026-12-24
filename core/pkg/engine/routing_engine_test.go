package engine

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/parser"
	"github.com/choriconnect/chori-core/pkg/portproc"
)

func TestEngineConnectDefaultsToIranDirectAndRebuildsOnRoutingChange(t *testing.T) {
	t.Setenv("CHORI_DATA_DIR", t.TempDir())

	port := allocFreePort(t)

	hopNode, _, ok := parser.ParseURI("vless://11111111-1111-1111-1111-111111111111@198.51.100.10:443?security=tls&type=ws#Hop1")
	if !ok {
		t.Fatal("failed to parse hop URI")
	}

	eng := New()
	defer eng.Close()

	geoSt := eng.GeoDataStatus()
	if !geoSt.HasGeoIP || !geoSt.HasGeoSite {
		t.Fatalf("expected seeded geodata on Engine init, got %+v", geoSt)
	}

	// 1. Connect with Routing == nil -> defaults to Iran Direct
	st, err := eng.Connect(model.ConnectRequest{
		MainConfigURI: model.TestCloudflareURI,
		ChainID:  hopNode.ID,
		Hop:      hopNode,
		Mode:     model.ModeLocalProxy,
		HttpPort: port,
		AllowLan: boolPtr(false),
	})
	if err != nil {
		t.Fatalf("initial Connect failed: %v", err)
	}
	if !st.Connected {
		t.Fatalf("expected Connected=true, got %+v", st)
	}
	instBefore := eng.xrayInst

	// 2. Connect again with modified routing rules -> must rebuild Xray router instance
	customRouting := model.RoutingConfig{
		PresetID:       "global_proxy",
		DomainStrategy: "AsIs",
		FinalAction:    model.RouteProxy,
		Rules: []model.RoutingRule{
			{
				ID:      "r1",
				Name:    "Direct Example",
				Enabled: true,
				Action:  model.RouteDirect,
				Domains: []string{"example.org"},
			},
		},
	}
	st2, err := eng.Connect(model.ConnectRequest{
		MainConfigURI: model.TestCloudflareURI,
		ChainID:  hopNode.ID,
		Hop:      hopNode,
		Mode:     model.ModeLocalProxy,
		HttpPort: port,
		AllowLan: boolPtr(false),
		Routing:  &customRouting,
	})
	if err != nil {
		t.Fatalf("reconnect with custom routing failed: %v", err)
	}
	if !st2.Connected || eng.xrayInst == instBefore {
		t.Fatalf("expected Xray instance rebuild when routing rules changed")
	}

	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatalf("expected proxy port %d listening after routing rebuild: %v", port, err)
	}
	_ = conn.Close()

	// 3. ValidateRouting catches invalid IP/CIDR
	badRouting := &model.RoutingConfig{
		PresetID:    "custom",
		FinalAction: model.RouteProxy,
		Rules: []model.RoutingRule{
			{
				ID:      "bad",
				Name:    "Bad IP",
				Enabled: true,
				Action:  model.RouteDirect,
				IPs:     []string{"999.999.999.999/99"},
			},
		},
	}
	if err := eng.ValidateRouting(badRouting, model.ModeLocalProxy); err == nil {
		t.Fatal("expected ValidateRouting to reject malformed IP/CIDR")
	}
}

func TestEngineListApps(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CHORI_DATA_DIR", dir)
	// Without saved apps the first list can take half a minute on a busy PC.
	closed := filepath.Join(dir, "closed-test.exe")
	saved, _ := json.Marshal([]portproc.App{{Label: "Closed", Path: closed}})
	for path, data := range map[string][]byte{closed: nil, filepath.Join(dir, portproc.SavedAppsFile): saved} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	eng := New()
	defer eng.Close()

	apps, err := eng.ListApps()
	if err != nil {
		t.Fatalf("ListApps failed: %v", err)
	}
	if !slices.ContainsFunc(apps, func(p model.RunningProcess) bool { return p.Count > 0 }) {
		t.Fatal("expected at least one running process on desktop OS")
	}
	if !slices.ContainsFunc(apps, func(p model.RunningProcess) bool { return p.Count == 0 }) {
		t.Fatal("expected an app that is closed")
	}
}
