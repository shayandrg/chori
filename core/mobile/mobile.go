//go:build android

package mobile

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/choriconnect/chori-core/pkg/applog"
	"github.com/choriconnect/chori-core/pkg/diag"
	"github.com/choriconnect/chori-core/pkg/engine"
	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/server"
	"github.com/xtls/xray-core/app/router"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/features/routing"
	"github.com/xtls/xray-core/transport/internet"
)

// SocketProtector is implemented in Kotlin (calling VpnService.protect(fd)) and passed via gomobile.
type SocketProtector interface {
	Protect(fd int) bool
	Packages(protocol int, source string, port int, target string, targetPort int) string
	// TunnelLost runs once each time the VPN interface drops and traffic is blocked.
	TunnelLost()
}

func init() {
	router.AndroidPackages = func(ctx routing.Context) []string {
		mu.Lock()
		cb := protector
		mu.Unlock()
		src, dst := ctx.GetSourceIPs(), ctx.GetLocalIPs()
		if cb == nil || len(src) == 0 || len(dst) == 0 {
			return nil
		}
		protocol := 6
		if ctx.GetNetwork() == net.Network_UDP {
			protocol = 17
		}
		names := cb.Packages(protocol, src[0].String(), int(ctx.GetSourcePort()), dst[0].String(), int(ctx.GetLocalPort()))
		if names == "" {
			return nil
		}
		return strings.Split(names, ",")
	}
}

var (
	mu           sync.Mutex
	eng          *engine.Engine
	srv          *server.Server
	protector    SocketProtector
	ctlInstalled bool
)

// SetSocketProtector registers Android's VpnService.protect callback with Xray's system dialer.
func SetSocketProtector(p SocketProtector) error {
	mu.Lock()
	defer mu.Unlock()
	protector = p
	if !ctlInstalled {
		err := internet.RegisterDialerController(func(network, address string, c syscall.RawConn) error {
			var protectErr error
			if err := c.Control(func(fd uintptr) {
				mu.Lock()
				cb := protector
				mu.Unlock()
				if cb != nil && !cb.Protect(int(fd)) {
					protectErr = fmt.Errorf("VpnService.protect failed for fd %d", fd)
				}
			}); err != nil {
				return err
			}
			return protectErr
		})
		if err != nil {
			return err
		}
		ctlInstalled = true
	}
	return nil
}

// StartDaemon starts the in-process HTTP+SSE API for Flutter on Android and returns JSON {"port":..., "token":...}.
func StartDaemon() (string, error) {
	mu.Lock()
	defer mu.Unlock()
	if srv != nil {
		b, _ := json.Marshal(map[string]interface{}{
			"port":  srv.Port(),
			"token": srv.Token,
			"addr":  srv.Addr,
		})
		return string(b), nil
	}
	_ = diag.OpenLog()
	applog.Logf("======== chori started")
	eng = engine.New()
	eng.SetTunnelLostHook(func() {
		mu.Lock()
		cb := protector
		mu.Unlock()
		if cb != nil {
			cb.TunnelLost()
		}
	})
	var err error
	srv, err = server.Start(eng, "127.0.0.1:0")
	if err != nil {
		eng.Close()
		eng = nil
		return "", err
	}
	b, _ := json.Marshal(map[string]interface{}{
		"port":  srv.Port(),
		"token": srv.Token,
		"addr":  srv.Addr,
	})
	return string(b), nil
}

// StopDaemon shuts down the tunnel and local API.
func StopDaemon() {
	mu.Lock()
	defer mu.Unlock()
	if srv != nil {
		_ = srv.Close()
		srv = nil
	}
	if eng != nil {
		eng.Close()
		eng = nil
	}
}

// ConnectWithRequestJSON starts a System Proxy or TUN (with tunFd) connection from Kotlin VpnService.
func ConnectWithRequestJSON(reqJSON string) (string, error) {
	mu.Lock()
	e := eng
	mu.Unlock()
	if e == nil {
		return "", fmt.Errorf("daemon not started")
	}
	var req model.ConnectRequest
	if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
		return "", err
	}
	began := time.Now()
	st, err := e.Connect(req)
	_ = applog.Step("connect, "+string(st.Mode)+" "+st.ActiveLabel, began, err)
	b, _ := json.Marshal(st)
	return string(b), err
}

// TunnelLost reports whether the VPN dropped and still blocks traffic.
func TunnelLost() bool {
	mu.Lock()
	e := eng
	mu.Unlock()
	return e != nil && e.TunnelLost()
}

// RecoverTunnel restarts a dropped VPN session on a new VpnService descriptor.
func RecoverTunnel(tunFd int) (string, error) {
	mu.Lock()
	e := eng
	mu.Unlock()
	if e == nil {
		return "", fmt.Errorf("daemon not started")
	}
	st, err := e.RecoverTunnel(tunFd)
	b, _ := json.Marshal(st)
	return string(b), err
}

// HoldVPN stops the tunnel but shows apps as blocked. VpnService calls it when
// it keeps its interface up without a working connection.
func HoldVPN(reason string) {
	mu.Lock()
	e := eng
	mu.Unlock()
	if e != nil {
		e.HoldVPN(reason + " — all traffic blocked to prevent direct leaks")
	}
}

// SetPaths tells the core where the app may write and where Android unpacked
// the bundled programs. Call it before StartDaemon.
func SetPaths(dataDir, nativeDir string) {
	_ = os.Setenv("CHORI_DATA_DIR", dataDir)
	_ = os.Setenv("CHORI_NATIVE_DIR", nativeDir)
}

// CancelConnect ends a slow connection attempt without waiting for it.
func CancelConnect() {
	mu.Lock()
	e := eng
	mu.Unlock()
	if e != nil {
		e.CancelStart()
	}
}

// Disconnect stops any active Xray tunnel.
func Disconnect() {
	mu.Lock()
	e := eng
	mu.Unlock()
	if e != nil {
		e.Disconnect()
	}
}
