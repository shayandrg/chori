//go:build windows

package sysproxy

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

const (
	internetSettingsKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	choriSysProxyKey    = `Software\ChoriConnect`
	choriSysProxyVal    = `SysProxyOwner`
	defaultBypass       = "localhost;127.*;10.*;172.16.*;172.17.*;172.18.*;172.19.*;172.20.*;172.21.*;172.22.*;172.23.*;172.24.*;172.25.*;172.26.*;172.27.*;172.28.*;172.29.*;172.30.*;172.31.*;192.168.*;<local>"

	internetOptionSettingsChanged = 39
	internetOptionRefresh         = 37

	winHttpAccessTypeNoProxy  = 1
	winHttpAutoProxyConfigURL = 0x00000002
)

var (
	wininet                = syscall.NewLazyDLL("wininet.dll")
	procInternetSetOptionW = wininet.NewProc("InternetSetOptionW")

	procInternetQueryOptionW = wininet.NewProc("InternetQueryOptionW")

	winhttp                   = syscall.NewLazyDLL("winhttp.dll")
	procWinHttpOpen           = winhttp.NewProc("WinHttpOpen")
	procWinHttpGetProxyForUrl = winhttp.NewProc("WinHttpGetProxyForUrl")
	procWinHttpCloseHandle    = winhttp.NewProc("WinHttpCloseHandle")
	kernel32                  = syscall.NewLazyDLL("kernel32.dll")
	procGlobalFree            = kernel32.NewProc("GlobalFree")
)

type winHttpAutoProxyOptions struct {
	dwFlags                uint32
	dwAutoDetectFlags      uint32
	lpszAutoConfigUrl      *uint16
	lpvReserved            uintptr
	dwReserved             uint32
	fAutoLogonIfChallenged int32
}

type winHttpProxyInfo struct {
	dwAccessType    uint32
	lpszProxy       *uint16
	lpszProxyBypass *uint16
}

type winProxyState struct {
	ProxyEnable   uint32
	ProxyServer   string
	HasServer     bool
	ProxyOverride string
	HasBypass     bool
	AutoConfigURL string
	AutoDetect    bool
}

func (s winProxyState) automatic() bool { return s.AutoConfigURL != "" || s.AutoDetect }

type winProxyMarker struct {
	SetServer  string `json:"setServer"`
	PrevEnable uint32 `json:"prevEnable"`
	PrevServer string `json:"prevServer"`
	HasServer  bool   `json:"hasServer"`
	PrevBypass string `json:"prevBypass"`
	HasBypass  bool   `json:"hasBypass"`

	PrevAutoConfigURL string `json:"prevAutoConfigURL,omitempty"`
	PrevAutoDetect    bool   `json:"prevAutoDetect,omitempty"`
}

type winProxyStore interface {
	DisableForVPN() error
	Read() (winProxyState, error)
	Write(enable uint32, server *string, bypass *string) error
	// WriteAutomatic sets the script and the detection that Windows prefers to
	// a proxy.
	WriteAutomatic(configURL string, detect bool) error
	Notify()
}

type winProxyMarkerStore interface {
	LoadMarker() (winProxyMarker, bool)
	SaveMarker(m winProxyMarker)
	ClearMarker()
}

type registryProxyStore struct{}

const (
	perConnectionOption = 75

	flagDirect     = 1
	flagAutoDetect = 8
)

type connectionOption struct {
	id    uint32
	value [8 / unsafe.Sizeof(uintptr(0))]uintptr
	// FILETIME is the largest union member on 32-bit Windows.
}

type connectionOptions struct {
	size          uint32
	connection    *uint16
	count, failed uint32
	options       *connectionOption
}

// connectionFlags reads the flags of the default LAN connection.
func connectionFlags() (*connectionOptions, error) {
	const flagsOption = 1
	list := &connectionOptions{count: 1, options: &connectionOption{id: flagsOption}}
	list.size = uint32(unsafe.Sizeof(*list))
	size := list.size
	if ok, _, err := procInternetQueryOptionW.Call(0, perConnectionOption, uintptr(unsafe.Pointer(list)), uintptr(unsafe.Pointer(&size))); ok == 0 {
		return nil, err
	}
	return list, nil
}

// Set only the default LAN connection's flags. WinINet synchronizes the
// Internet Settings values and disables manual, PAC and auto-detected proxies.
func (registryProxyStore) DisableForVPN() error {
	list, err := connectionFlags()
	if err != nil {
		return err
	}
	if list.options.value[0] == flagDirect {
		return nil
	}
	list.options.value[0] = flagDirect
	if ok, _, err := procInternetSetOptionW.Call(0, perConnectionOption, uintptr(unsafe.Pointer(list)), uintptr(list.size)); ok == 0 {
		return err
	}
	notifyWinINet()
	return nil
}

func (m *windowsManager) DisableForVPN() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.store.DisableForVPN(); err != nil {
		return err
	}
	// A later Clear must not restore a proxy from before the VPN switch.
	m.saved = false
	m.setServer = ""
	m.clearMarkerLocked()
	return nil
}

func (registryProxyStore) Read() (winProxyState, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, internetSettingsKey, registry.QUERY_VALUE)
	if err != nil {
		return winProxyState{}, err
	}
	defer k.Close()

	var st winProxyState
	if v, _, err := k.GetIntegerValue("ProxyEnable"); err == nil {
		st.ProxyEnable = uint32(v)
	}
	if v, _, err := k.GetStringValue("ProxyServer"); err == nil {
		st.ProxyServer = v
		st.HasServer = true
	}
	if v, _, err := k.GetStringValue("ProxyOverride"); err == nil {
		st.ProxyOverride = v
		st.HasBypass = true
	}
	if v, _, err := k.GetStringValue("AutoConfigURL"); err == nil {
		st.AutoConfigURL = strings.TrimSpace(v)
	}
	if list, err := connectionFlags(); err == nil {
		st.AutoDetect = list.options.value[0]&flagAutoDetect != 0
	}
	return st, nil
}

func (registryProxyStore) Write(enable uint32, server *string, bypass *string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, internetSettingsKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("open registry key: %w", err)
	}
	defer k.Close()

	if err := k.SetDWordValue("ProxyEnable", enable); err != nil {
		return err
	}
	if server != nil {
		if err := k.SetStringValue("ProxyServer", *server); err != nil {
			return err
		}
	} else {
		_ = k.DeleteValue("ProxyServer")
	}
	if bypass != nil {
		if err := k.SetStringValue("ProxyOverride", *bypass); err != nil {
			return err
		}
	} else {
		_ = k.DeleteValue("ProxyOverride")
	}
	return nil
}

func (registryProxyStore) WriteAutomatic(configURL string, detect bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, internetSettingsKey, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("open registry key: %w", err)
	}
	defer k.Close()
	return writeAutomatic(k, configURL, detect)
}

func writeAutomatic(k registry.Key, configURL string, detect bool) error {
	if configURL != "" {
		if err := k.SetStringValue("AutoConfigURL", configURL); err != nil {
			return err
		}
	} else if err := k.DeleteValue("AutoConfigURL"); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	value := uint32(0)
	if detect {
		value = 1
	}
	return k.SetDWordValue("AutoDetect", value)
}

func (registryProxyStore) Notify() {
	notifyWinINet()
}

func (registryProxyStore) LoadMarker() (winProxyMarker, bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, choriSysProxyKey, registry.QUERY_VALUE)
	if err != nil {
		return winProxyMarker{}, false
	}
	defer k.Close()
	raw, _, err := k.GetStringValue(choriSysProxyVal)
	if err != nil || strings.TrimSpace(raw) == "" {
		return winProxyMarker{}, false
	}
	var m winProxyMarker
	if err := json.Unmarshal([]byte(raw), &m); err != nil || m.SetServer == "" {
		return winProxyMarker{}, false
	}
	return m, true
}

func (registryProxyStore) SaveMarker(m winProxyMarker) {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, choriSysProxyKey, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	if b, err := json.Marshal(m); err == nil {
		_ = k.SetStringValue(choriSysProxyVal, string(b))
	}
}

func (registryProxyStore) ClearMarker() {
	k, err := registry.OpenKey(registry.CURRENT_USER, choriSysProxyKey, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	_ = k.DeleteValue(choriSysProxyVal)
}

type windowsManager struct {
	mu         sync.Mutex
	store      winProxyStore
	saved      bool
	setServer  string
	prevEnable uint32
	prevServer string
	hasServer  bool
	prevBypass string
	hasBypass  bool

	prevAutoConfigURL string
	prevAutoDetect    bool
}

func New() Manager {
	return &windowsManager{store: registryProxyStore{}}
}

func newWindowsManagerWithStore(store winProxyStore) *windowsManager {
	return &windowsManager{store: store}
}

func ownsWinProxy(cur winProxyState, setServer string) bool {
	if setServer == "" || cur.ProxyEnable != 1 {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(cur.ProxyServer), strings.TrimSpace(setServer))
}

func winProxyMatchesPort(cur winProxyState, port int) bool {
	if cur.ProxyEnable == 0 {
		return false
	}
	return proxyServerHasPort(cur.ProxyServer, port)
}

func portFromProxyServer(proxyServer string) int {
	u := parseWindowsProxyServer(proxyServer, "http")
	if u == nil {
		return 0
	}
	p, err := strconv.Atoi(u.Port())
	if err != nil || p < 1 || p > 65535 {
		return 0
	}
	return p
}

func (m *windowsManager) saveMarkerLocked() {
	if ms, ok := m.store.(winProxyMarkerStore); ok {
		ms.SaveMarker(winProxyMarker{
			SetServer:  m.setServer,
			PrevEnable: m.prevEnable,
			PrevServer: m.prevServer,
			HasServer:  m.hasServer,
			PrevBypass: m.prevBypass,
			HasBypass:  m.hasBypass,

			PrevAutoConfigURL: m.prevAutoConfigURL,
			PrevAutoDetect:    m.prevAutoDetect,
		})
	}
}

func (m *windowsManager) clearMarkerLocked() {
	if ms, ok := m.store.(winProxyMarkerStore); ok {
		ms.ClearMarker()
	}
}

func (m *windowsManager) loadMarkerIfNeededLocked() {
	if m.saved {
		return
	}
	if ms, ok := m.store.(winProxyMarkerStore); ok {
		if marker, found := ms.LoadMarker(); found {
			m.saved = true
			m.setServer = marker.SetServer
			m.prevEnable = marker.PrevEnable
			m.prevServer = marker.PrevServer
			m.hasServer = marker.HasServer
			m.prevBypass = marker.PrevBypass
			m.hasBypass = marker.HasBypass
			m.prevAutoConfigURL = marker.PrevAutoConfigURL
			m.prevAutoDetect = marker.PrevAutoDetect
		}
	}
}

func (m *windowsManager) Set(httpPort, socksPort int) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	cur, err := m.store.Read()
	if err != nil && !m.saved {
		// Key may not exist yet; default previous state to disabled.
		cur = winProxyState{}
	}

	// Without either, the PC may only be the way chori left it.
	if !m.saved || cur.automatic() || cur.ProxyEnable != 0 && !ownsWinProxy(cur, m.setServer) {
		m.prevAutoConfigURL, m.prevAutoDetect = cur.AutoConfigURL, cur.AutoDetect
	}

	// Capture pre-Chori state if we haven't saved yet, or if an external manager
	// (such as v2rayN) took over the system proxy since our last Set().
	if !m.saved || (err == nil && !ownsWinProxy(cur, m.setServer)) {
		if err == nil && (winProxyMatchesPort(cur, httpPort) || winProxyMatchesPort(cur, socksPort)) {
			// A leftover system proxy on Chori's own port should not be restored on Clear().
			m.prevEnable = 0
			m.prevServer = ""
			m.hasServer = false
			m.prevBypass = ""
			m.hasBypass = false
		} else {
			m.prevEnable = cur.ProxyEnable
			m.prevServer = cur.ProxyServer
			m.hasServer = cur.HasServer
			m.prevBypass = cur.ProxyOverride
			m.hasBypass = cur.HasBypass
		}
		m.saved = true
	}

	proxyAddr := fmt.Sprintf("127.0.0.1:%d", httpPort)
	if err == nil && ownsWinProxy(cur, proxyAddr) && cur.HasBypass && cur.ProxyOverride == defaultBypass && !cur.automatic() {
		m.setServer = proxyAddr
		m.saveMarkerLocked()
		return nil
	}

	bypass := defaultBypass
	if err := m.store.Write(1, &proxyAddr, &bypass); err != nil {
		return err
	}
	m.setServer = proxyAddr
	m.saveMarkerLocked()
	if cur.automatic() {
		if err := m.store.WriteAutomatic("", false); err != nil {
			return err
		}
	}
	m.store.Notify()
	return nil
}

// restoreAutomaticLocked puts back what Set turned off, unless something else
// is set by now. It reports whether there was anything to put back.
func (m *windowsManager) restoreAutomaticLocked(cur winProxyState) (bool, error) {
	if cur.automatic() || m.prevAutoConfigURL == "" && !m.prevAutoDetect {
		return false, nil
	}
	return true, m.store.WriteAutomatic(m.prevAutoConfigURL, m.prevAutoDetect)
}

func (m *windowsManager) Clear() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.loadMarkerIfNeededLocked()
	if !m.saved {
		return nil
	}

	cur, err := m.store.Read()
	if err == nil && !ownsWinProxy(cur, m.setServer) {
		// Another process or user already cleared or replaced the system proxy.
		// Never clobber external proxy settings (e.g. v2rayN).
		if cur.ProxyEnable == 0 {
			restored, err := m.restoreAutomaticLocked(cur)
			if err != nil {
				return err
			}
			if restored {
				m.store.Notify()
			}
		}
		m.saved = false
		m.setServer = ""
		m.clearMarkerLocked()
		return nil
	}

	prevEnable := m.prevEnable
	var srvPtr *string
	var bypassPtr *string
	if prevPort := portFromProxyServer(m.setServer); prevEnable != 0 &&
		prevPort > 0 &&
		winProxyMatchesPort(winProxyState{ProxyEnable: prevEnable, ProxyServer: m.prevServer, HasServer: m.hasServer}, prevPort) {
		prevEnable = 0
	} else {
		if m.hasServer {
			s := m.prevServer
			srvPtr = &s
		}
		if m.hasBypass {
			b := m.prevBypass
			bypassPtr = &b
		}
	}
	// Before the proxy goes, because a failed Clear must still own it.
	if _, err := m.restoreAutomaticLocked(cur); err != nil {
		return err
	}
	if err := m.store.Write(prevEnable, srvPtr, bypassPtr); err != nil {
		return err
	}
	m.saved = false
	m.setServer = ""
	m.clearMarkerLocked()
	m.store.Notify()
	return nil
}

func (m *windowsManager) ReconcileStartup(expectSystemProxy bool, proxyPort int) error {
	m.mu.Lock()
	m.loadMarkerIfNeededLocked()
	m.mu.Unlock()

	if expectSystemProxy {
		if proxyPort < 1 || proxyPort > 65535 {
			proxyPort = 2020
		}
		return m.Set(proxyPort, proxyPort)
	}

	if err := m.Clear(); err != nil {
		return err
	}

	// Even without a saved ownership marker (e.g. crashed/legacy state or
	// mode switched while disconnected), recognize any OS system proxy on
	// Chori's current proxy port as ours and remove it.
	if proxyPort >= 1 && proxyPort <= 65535 {
		m.mu.Lock()
		defer m.mu.Unlock()
		if cur, err := m.store.Read(); err == nil && winProxyMatchesPort(cur, proxyPort) {
			if err := m.store.Write(0, nil, nil); err != nil {
				return err
			}
			m.saved = false
			m.setServer = ""
			m.clearMarkerLocked()
			m.store.Notify()
		}
	}
	return nil
}

func (m *windowsManager) SystemProxyForURL(targetURL *url.URL) *url.URL {
	if targetURL == nil {
		return nil
	}

	cur, readErr := m.store.Read()

	m.mu.Lock()
	useSaved := m.saved && (readErr != nil || ownsWinProxy(cur, m.setServer))
	prevEnable := m.prevEnable
	prevServer := m.prevServer
	prevBypass := m.prevBypass
	prevAutoConfigURL := m.prevAutoConfigURL
	m.mu.Unlock()

	var (
		proxyEnabled  bool
		proxyServer   string
		proxyOverride string
		autoConfigURL string
	)

	if useSaved {
		proxyEnabled = prevEnable != 0
		proxyServer = prevServer
		proxyOverride = prevBypass
		autoConfigURL = prevAutoConfigURL
	} else if readErr == nil {
		proxyEnabled = cur.ProxyEnable != 0
		proxyServer = cur.ProxyServer
		proxyOverride = cur.ProxyOverride
		autoConfigURL = cur.AutoConfigURL
	}

	if proxyEnabled && strings.TrimSpace(proxyServer) != "" {
		if !shouldBypassProxy(targetURL.Hostname(), proxyOverride) {
			if u := parseWindowsProxyServer(proxyServer, targetURL.Scheme); u != nil {
				return u
			}
		}
		return envProxyForURL(targetURL)
	}

	if autoConfigURL != "" {
		if u := winHttpProxyForPAC(targetURL.String(), autoConfigURL); u != nil {
			return u
		}
	}

	return envProxyForURL(targetURL)
}

func winHttpProxyForPAC(targetURL, pacURL string) *url.URL {
	uaPtr, err := syscall.UTF16PtrFromString("ChoriConnect/1.0")
	if err != nil {
		return nil
	}
	session, _, _ := procWinHttpOpen.Call(
		uintptr(unsafe.Pointer(uaPtr)),
		winHttpAccessTypeNoProxy,
		0,
		0,
		0,
	)
	if session == 0 {
		return nil
	}
	defer procWinHttpCloseHandle.Call(session)

	targetPtr, err := syscall.UTF16PtrFromString(targetURL)
	if err != nil {
		return nil
	}
	pacPtr, err := syscall.UTF16PtrFromString(pacURL)
	if err != nil {
		return nil
	}

	opts := winHttpAutoProxyOptions{
		dwFlags:           winHttpAutoProxyConfigURL,
		lpszAutoConfigUrl: pacPtr,
	}
	var info winHttpProxyInfo
	r1, _, _ := procWinHttpGetProxyForUrl.Call(
		session,
		uintptr(unsafe.Pointer(targetPtr)),
		uintptr(unsafe.Pointer(&opts)),
		uintptr(unsafe.Pointer(&info)),
	)
	if info.lpszProxy != nil {
		defer procGlobalFree.Call(uintptr(unsafe.Pointer(info.lpszProxy)))
	}
	if info.lpszProxyBypass != nil {
		defer procGlobalFree.Call(uintptr(unsafe.Pointer(info.lpszProxyBypass)))
	}
	if r1 == 0 || info.lpszProxy == nil {
		return nil
	}
	proxyList := syscall.UTF16ToString((*[4096]uint16)(unsafe.Pointer(info.lpszProxy))[:])
	return parsePACProxyResult(proxyList)
}

func notifyWinINet() {
	_, _, _ = procInternetSetOptionW.Call(0, internetOptionSettingsChanged, 0, 0)
	_, _, _ = procInternetSetOptionW.Call(0, internetOptionRefresh, 0, 0)
}
