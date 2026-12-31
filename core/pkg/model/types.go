package model

// PlaceholderConfigURI is a fake exit used only to check routing rules.
const PlaceholderConfigURI = "vless://11111111-1111-4111-8111-111111111111@main.invalid:443?encryption=none&security=tls&sni=main.invalid&type=ws&path=%2F#placeholder"

// OpenerSTUN sends two STUN requests ahead of a Hysteria 2 flow, so that it
// looks like the start of a call. Some networks in Iran drop QUIC that starts
// without them.
const OpenerSTUN = "stun"

// HelloOpenSSL is a TLS handshake like the one of OpenSSL programs. Some
// networks in Iran drop a split handshake only when it looks like a browser's.
const HelloOpenSSL = "openssl"

// What is wrong with a live connection.
const (
	TroubleOffline = "offline" // this device has no internet, so no route would work
	TroubleDead    = "dead"    // the internet works, and nothing comes back through the route
	TroubleWeak    = "weak"    // the same, but next to nothing
)

// TunnelMode controls how OS traffic enters the Xray core.
type TunnelMode string

const (
	ModeSystemProxy TunnelMode = "system_proxy"
	ModeLocalProxy  TunnelMode = "local_proxy"
	ModeTun         TunnelMode = "tun"
)

// FragmentConfig describes TCP-layer or TLS-layer DPI fragment evasion settings.
type FragmentConfig struct {
	Layer    string `json:"layer"`              // "tcp" or "tls"
	Packets  string `json:"packets,omitempty"`  // TCP: "tlshello", "1-1", "1-2", "1-3"
	Length   string `json:"length,omitempty"`   // TCP: e.g. "10-20"
	Interval string `json:"interval,omitempty"` // TCP: e.g. "1-3"
	TLSMode  string `json:"tlsMode,omitempty"`  // TLS: "sni_split", "sni_before", "record_16", ...
	Hello    string `json:"hello,omitempty"`    // TLS: HelloOpenSSL, or "" for the node's own fingerprint
}

// ConfigNode is a normalized outbound proxy node parsed from a share URI.
type ConfigNode struct {
	ID          string          `json:"id"`
	Protocol    string          `json:"protocol"`
	Remark      string          `json:"remark"`
	Address     string          `json:"address"`
	Port        int             `json:"port"`
	RawURI      string          `json:"rawUri"`
	UUID        string          `json:"uuid,omitempty"`
	AlterID     int             `json:"alterId,omitempty"`
	Security    string          `json:"security,omitempty"`
	Encryption  string          `json:"encryption,omitempty"`
	Flow        string          `json:"flow,omitempty"`
	Password    string          `json:"password,omitempty"`
	Method      string          `json:"method,omitempty"`
	Username    string          `json:"username,omitempty"`
	Network     string          `json:"network,omitempty"`
	HeaderType  string          `json:"headerType,omitempty"`
	Host        string          `json:"host,omitempty"`
	Path        string          `json:"path,omitempty"`
	TLS         string          `json:"tls,omitempty"`
	SNI         string          `json:"sni,omitempty"`
	ALPN        string          `json:"alpn,omitempty"`
	Fingerprint string          `json:"fp,omitempty"`
	Insecure    bool            `json:"insecure,omitempty"`
	CertSHA256  string          `json:"pcs,omitempty"`    // the only certificate to accept, also a self-signed one
	Opener      string          `json:"opener,omitempty"` // OpenerSTUN, or "" to start as usual
	PublicKey   string          `json:"pbk,omitempty"`
	ShortID     string          `json:"sid,omitempty"`
	SpiderX     string          `json:"spx,omitempty"`
	Mode        string          `json:"mode,omitempty"`
	ServiceName string          `json:"serviceName,omitempty"`
	Authority   string          `json:"authority,omitempty"`
	Extra       string          `json:"extra,omitempty"`
	Fragment    *FragmentConfig `json:"fragment,omitempty"`
}

// ProxyChainItem represents a verified healthy hop chained to the main exit config.
type ProxyChainItem struct {
	Index            int        `json:"index"`
	Label            string     `json:"label"`
	Hop              ConfigNode `json:"hop"`
	HopDelayMs       int        `json:"hopDelayMs"`
	ChainDelayMs     int        `json:"chainDelayMs"`
	SpeedBytesPerSec int64      `json:"speedBytesPerSec"`
	TestedAt         int64      `json:"testedAt"`
	// Two letters: where the address of Hop leads. For an address of
	// Cloudflare that is the datacenter that answers there.
	Country    string `json:"country,omitempty"`
	Cloudflare bool   `json:"cloudflare,omitempty"`
}

// ScanProgress tracks real-time progress across baseline speedtest, fetch, TCP pre-filter, real delay, chain ping, and bridge speedtest.
type ScanProgress struct {
	Phase                  string `json:"phase"` // idle, baseline_speed, fetching, prefilter, real_ping, chain_test, speed_test, done, error, stopped
	Message                string `json:"message,omitempty"`
	Error                  string `json:"error,omitempty"`
	TotalRaw               int    `json:"totalRaw"`
	TotalParsed            int    `json:"totalParsed"`
	TotalUnique            int    `json:"totalUnique"`
	TcpChecked             int    `json:"tcpChecked"`
	TcpAlive               int    `json:"tcpAlive"`
	PingChecked            int    `json:"pingChecked"`
	PingHealthy            int    `json:"pingHealthy"`
	ChainChecked           int    `json:"chainChecked"`
	ChainHealthy           int    `json:"chainHealthy"`
	SpeedChecked           int    `json:"speedChecked"`
	SpeedHealthy           int    `json:"speedHealthy"`
	SpeedTotal             int    `json:"speedTotal,omitempty"`
	DirectSpeedBytesPerSec int64  `json:"directSpeedBytesPerSec"`
	ElapsedMs              int64  `json:"elapsedMs"`
	Running                bool   `json:"running"`
	MainConfigRemark       string `json:"mainConfigRemark"`
}

// ScanRequest configures a discovery and chain-testing run.
type ScanRequest struct {
	SourceURL              string           `json:"sourceUrl,omitempty"`
	RawContent             string           `json:"rawContent,omitempty"`
	MainConfigURI          string           `json:"mainConfigUri,omitempty"`
	TestURL                string           `json:"testUrl,omitempty"`
	SpeedTestURL           string           `json:"speedTestUrl,omitempty"`
	BootstrapProxy         string           `json:"bootstrapProxy,omitempty"`
	TcpConcurrency         int              `json:"tcpConcurrency,omitempty"`
	PingWorkers            int              `json:"pingWorkers,omitempty"`
	PingConcurrency        int              `json:"pingConcurrency,omitempty"`
	ChainConcurrency       int              `json:"chainConcurrency,omitempty"`
	SpeedWorkers           int              `json:"speedWorkers,omitempty"`
	TcpTimeoutMs           int              `json:"tcpTimeoutMs,omitempty"`
	PingTimeoutMs          int              `json:"pingTimeoutMs,omitempty"`
	ChainTimeoutMs         int              `json:"chainTimeoutMs,omitempty"`
	SpeedTimeoutMs         int              `json:"speedTimeoutMs,omitempty"`
	MaxChainCandidates     int              `json:"maxChainCandidates,omitempty"`
	MaxWorkingChains       int              `json:"maxWorkingChains,omitempty"`
	SkipTcpPrefilter       bool             `json:"skipTcpPrefilter,omitempty"`
	DirectSpeedBytesPerSec int64            `json:"directSpeedBytesPerSec,omitempty"`
	Items                  []ProxyChainItem `json:"items,omitempty"`
}

// CdnScanRequest configures a CDN endpoint scan across Cloudflare and Fastly variations.
type CdnScanRequest struct {
	CloudflareURI       string           `json:"cloudflareUri,omitempty"`
	FastlyURI           string           `json:"fastlyUri,omitempty"`
	CloudflareAddresses []string         `json:"cloudflareAddresses,omitempty"`
	FastlyAddresses     []string         `json:"fastlyAddresses,omitempty"`
	TestURL             string           `json:"testUrl,omitempty"`
	SpeedTestURL        string           `json:"speedTestUrl,omitempty"`
	PingWorkers         int              `json:"pingWorkers,omitempty"`
	SpeedWorkers        int              `json:"speedWorkers,omitempty"`
	PingTimeoutMs       int              `json:"pingTimeoutMs,omitempty"`
	SpeedTimeoutMs      int              `json:"speedTimeoutMs,omitempty"`
	Items               []ProxyChainItem `json:"items,omitempty"`
}

// FragmentScanRequest configures a TCP-layer and TLS-layer fragment method scan.
type FragmentScanRequest struct {
	CloudflareURI  string           `json:"cloudflareUri,omitempty"`
	Addresses      []string         `json:"addresses,omitempty"`
	TestURL        string           `json:"testUrl,omitempty"`
	SpeedTestURL   string           `json:"speedTestUrl,omitempty"`
	PingWorkers    int              `json:"pingWorkers,omitempty"`
	SpeedWorkers   int              `json:"speedWorkers,omitempty"`
	PingTimeoutMs  int              `json:"pingTimeoutMs,omitempty"`
	SpeedTimeoutMs int              `json:"speedTimeoutMs,omitempty"`
	Layer          string           `json:"layer,omitempty"` // "", "tcp", "tls"
	Items          []ProxyChainItem `json:"items,omitempty"`
}

// DirectSpeedRequest configures a standalone direct internet speed measurement.
type DirectSpeedRequest struct {
	SpeedTestURL   string `json:"speedTestUrl,omitempty"`
	SpeedTimeoutMs int    `json:"speedTimeoutMs,omitempty"`
}

// DirectSpeedStatus represents the current or latest direct internet speed measurement.
type DirectSpeedStatus struct {
	Running          bool   `json:"running"`
	SpeedBytesPerSec int64  `json:"speedBytesPerSec"`
	TestedAt         int64  `json:"testedAt"`
	Error            string `json:"error,omitempty"`
}

// SavedRetestRequest configures re-testing a mixed list of saved items.
type SavedRetestRequest struct {
	Items          []ProxyChainItem `json:"items"`
	MainConfigURI  string           `json:"mainConfigUri,omitempty"`
	TestURL        string           `json:"testUrl,omitempty"`
	SpeedTestURL   string           `json:"speedTestUrl,omitempty"`
	PingWorkers    int              `json:"pingWorkers,omitempty"`
	SpeedWorkers   int              `json:"speedWorkers,omitempty"`
	PingTimeoutMs  int              `json:"pingTimeoutMs,omitempty"`
	SpeedTimeoutMs int              `json:"speedTimeoutMs,omitempty"`
}

type RoutePickRequest struct {
	Items         []ProxyChainItem `json:"items"` // best first
	MainConfigURI string           `json:"mainConfigUri"`
	TestURL       string           `json:"testUrl,omitempty"`
}

// RoutePickResult has the ID of the route that works, or none, and the IDs of
// those that failed on the way to it.
type RoutePickResult struct {
	ID     string   `json:"id"`
	Failed []string `json:"failed"`
}

// SavedRetestResult reports the outcome of re-testing a single saved item.
type SavedRetestResult struct {
	Item  ProxyChainItem `json:"item"`
	Alive bool           `json:"alive"`
}

// ConnectRequest starts the Xray tunnel in clear system proxy (local), system proxy, or VPN (TUN) mode.
type ConnectRequest struct {
	ChainID       string         `json:"chainId"`
	Hop           ConfigNode     `json:"hop"`
	MainConfigURI string         `json:"mainConfigUri,omitempty"`
	Mode          TunnelMode     `json:"mode"`
	Direct        bool           `json:"direct,omitempty"`
	EarlyData     bool           `json:"earlyData,omitempty"` // the exit is chori's own, see xraywrap.ExitNode
	SocksPort     int            `json:"socksPort,omitempty"`
	HttpPort      int            `json:"httpPort,omitempty"`
	AllowLan      *bool          `json:"allowLan,omitempty"`
	TunName       string         `json:"tunName,omitempty"`
	TunFD         int            `json:"tunFd,omitempty"` // Android VpnService file descriptor
	DNSServer     string         `json:"dnsServer,omitempty"`
	Routing       *RoutingConfig `json:"routing,omitempty"`

	// SelectedApps limits the VPN and its kill switch to these programs, nil
	// stands for all. Routing has a rule for them, see xraywrap.SelectedAppsRule.
	SelectedApps *[]string `json:"selectedApps,omitempty"`

	// TorMethod starts Tor over a method an earlier scan picked. TorScanLimit
	// above zero scans every method instead and uses the fastest.
	TorMethod         string     `json:"torMethod,omitempty"`
	TorScanLimit      int        `json:"torScanLimit,omitempty"`
	TorSpeedTimeoutMs int        `json:"torSpeedTimeoutMs,omitempty"`
	TorResult         *TorResult `json:"-"`

	// WarpVariant is the one way to run WARP. Empty uses the first that works.
	WarpVariant string     `json:"warpVariant,omitempty"`
	WarpRoute   *WarpRoute `json:"-"`

	// Relays are the VPN Gate relays to use, best first. When it is empty, or
	// none of them works, the whole list is tried.
	Relays []Relay `json:"relays,omitempty"`
	// RelayPicked says that the user chose the first of Relays. The others are
	// for when it does not work.
	RelayPicked bool `json:"relayPicked,omitempty"`
}

// RoutingAction defines what happens when a routing rule matches.
type RoutingAction string

const (
	RouteProxy  RoutingAction = "proxy"
	RouteDirect RoutingAction = "direct"
	RouteBlock  RoutingAction = "block"
)

// RoutingRule represents one user-friendly routing rule (v2rayN-compatible fields + process matching).
type RoutingRule struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Enabled      bool          `json:"enabled"`
	Action       RoutingAction `json:"action"` // "proxy", "direct", "block"
	Domains      []string      `json:"domains,omitempty"`
	IPs          []string      `json:"ips,omitempty"`
	Processes    []string      `json:"processes,omitempty"`
	Ports        string        `json:"ports,omitempty"`
	Network      string        `json:"network,omitempty"` // "", "tcp", "udp", "tcp,udp"
	Protocols    []string      `json:"protocols,omitempty"`
	SystemPreset bool          `json:"systemPreset,omitempty"`
}

// RoutingConfig defines the active routing preset, domain strategy, fallback, and ordered rules.
type RoutingConfig struct {
	PresetID       string        `json:"presetId"`       // "iran_direct", "global_proxy", "direct_default", "custom"
	DomainStrategy string        `json:"domainStrategy"` // "IPIfNonMatch", "IPOnDemand", "AsIs"
	FinalAction    RoutingAction `json:"finalAction"`    // "proxy" or "direct"
	Rules          []RoutingRule `json:"rules"`
	// DirectDNS resolves the domains of direct rules without the tunnel.
	// Empty or "system" uses the OS resolver, an IP uses that server, and
	// "off" sends those lookups through the tunnel too.
	DirectDNS string `json:"directDns,omitempty"`
}

// GeoSourceOption describes a selectable geoip/geosite database provider.
type GeoSourceOption struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	URLTemplate string `json:"urlTemplate"`
}

// GeoDataConfig configures which geodata provider to use and how often to update it.
type GeoDataConfig struct {
	ProviderID      string `json:"providerId"`
	CustomURL       string `json:"customUrl,omitempty"`
	AutoUpdateHours int    `json:"autoUpdateHours"` // 0 disables periodic auto-update
}

// GeoDataStatus reports current geodata files, available categories, and update state.
type GeoDataStatus struct {
	ProviderID      string            `json:"providerId"`
	CustomURL       string            `json:"customUrl,omitempty"`
	AutoUpdateHours int               `json:"autoUpdateHours"`
	DataDir         string            `json:"dataDir"`
	HasGeoIP        bool              `json:"hasGeoip"`
	HasGeoSite      bool              `json:"hasGeosite"`
	GeoIPSize       int64             `json:"geoipSize"`
	GeoSiteSize     int64             `json:"geositeSize"`
	IsSeededLite    bool              `json:"isSeededLite"`
	LastUpdatedAt   int64             `json:"lastUpdatedAt"`
	Updating        bool              `json:"updating"`
	LastError       string            `json:"lastError,omitempty"`
	GeoIPCodes      []string          `json:"geoipCodes,omitempty"`
	GeoSiteCodes    []string          `json:"geositeCodes,omitempty"`
	Providers       []GeoSourceOption `json:"providers,omitempty"`
}

// RunningProcess describes a desktop program available for per-app routing selection.
type RunningProcess struct {
	Name    string `json:"name"`
	Label   string `json:"label,omitempty"` // what people call it, for an installed app
	ExePath string `json:"exePath,omitempty"`
	Icon    string `json:"icon,omitempty"`  // where the icon is, if not in the program
	Count   int    `json:"count"`           // 0 when it is closed
	Group   string `json:"group,omitempty"` // one of the groups below, or "" for the other apps

	// Helpers are programs with other names that a selection of this one covers.
	Helpers []RunningProcess `json:"helpers,omitempty"`
}

// Groups of apps in the list to select from. The computer decides which it knows.
const (
	AppOpen       = "open"
	AppRecent     = "recent"
	AppSystem     = "system"     // comes with Windows, open or not
	AppBackground = "background" // runs, but nobody opened it as an app
)

// EngineStatus describes the active connection and system privilege state.
type EngineStatus struct {
	Connected           bool       `json:"connected"`
	ConnectedAtMs       int64      `json:"connectedAtMs,omitempty"`
	Connecting          bool       `json:"connecting"`
	Mode                TunnelMode `json:"mode,omitempty"`
	ActiveChainID       string     `json:"activeChainId,omitempty"`
	ActiveLabel         string     `json:"activeLabel,omitempty"`
	ActiveHopAddr       string     `json:"activeHopAddr,omitempty"`
	SocksPort           int        `json:"socksPort,omitempty"`
	HttpPort            int        `json:"httpPort,omitempty"`
	AllowLan            bool       `json:"allowLan"`
	DNSThroughProxy     bool       `json:"dnsThroughProxy"`
	KillSwitchActive    bool       `json:"killSwitchActive"`
	KillSwitchLocked    bool       `json:"killSwitchLocked"`
	SelectedAppsOnly    bool       `json:"selectedAppsOnly,omitempty"` // the lock spares other apps
	IsElevated          bool       `json:"isElevated"`
	Platform            string     `json:"platform"`
	UplinkBytes         int64      `json:"uplinkBytes"`
	DownlinkBytes       int64      `json:"downlinkBytes"`
	UplinkBytesPerSec   int64      `json:"uplinkBytesPerSec"`
	DownlinkBytesPerSec int64      `json:"downlinkBytesPerSec"`
	Trouble             string     `json:"trouble,omitempty"` // one of the Trouble constants, or "" when traffic flows
	Error               string     `json:"error,omitempty"`

	TorResult *TorResult `json:"torResult,omitempty"`
	WarpRoute *WarpRoute `json:"warpRoute,omitempty"`

	PsiphonRoute *PsiphonRoute `json:"psiphonRoute,omitempty"`
	VPNGateRelay *Relay        `json:"vpnGateRelay,omitempty"`
}

// Relay is one way into one VPN Gate server. Method is a vpngate.Method.
type Relay struct {
	Host    string `json:"host"`
	IP      string `json:"ip"`
	Country string `json:"country,omitempty"` // two letters
	Method  string `json:"method"`
	Port    int    `json:"port,omitempty"`
}

// VPNGateResult is a relay that carried traffic to the exit server and back.
type VPNGateResult struct {
	Relay
	DelayMs  int   `json:"delayMs"`
	Speed    int64 `json:"speedBytesPerSec"`
	TestedAt int64 `json:"testedAt"`
}

// VPNGateTest is the state of a test of all relays. Total and Checked count
// the ways into them, and Results holds those that work, fastest first.
type VPNGateTest struct {
	// Error says why the test ended early. Results found before are kept.
	Error   string          `json:"error,omitempty"`
	Stage   string          `json:"stage,omitempty"`
	Total   int             `json:"total"`
	Checked int             `json:"checked"`
	Results []VPNGateResult `json:"results"`
}

// PsiphonRoute is the Psiphon server a connection runs over. IP stays empty
// until it is known, and changes when Psiphon moves to another server.
type PsiphonRoute struct {
	Transport string `json:"transport"`
	IP        string `json:"ip,omitempty"`
	Country   string `json:"country,omitempty"` // two letters, of IP

	Cloudflare bool `json:"cloudflare,omitempty"` // IP is one of Cloudflare's
}

// WarpRoute is how a connected WARP runs, and the gateway it runs to.
type WarpRoute struct {
	Variant  string `json:"variant"`
	Endpoint string `json:"endpoint,omitempty"`
	// Country has two letters: where the gateway's datacenter is.
	Country string `json:"country,omitempty"`
}

type TorRelay struct {
	IP      string `json:"ip"`
	Country string `json:"country"`
}

// TorResult is the fastest route of a Tor scan. Speed is zero when Tor was
// started from an earlier result without measuring it again.
type TorResult struct {
	Method   string       `json:"method"`
	TestedAt int64        `json:"testedAt"`
	Speed    int64        `json:"speedBytesPerSec"`
	Circuits []TorCircuit `json:"circuits"`
}

type RouteTestRequest struct {
	MainConfigURI  string `json:"mainConfigUri"`
	SpeedTestURL   string `json:"speedTestUrl,omitempty"`
	SpeedTimeoutMs int    `json:"speedTimeoutMs,omitempty"`
	// MaxResults caps the fastest VPN Gate relays kept (default 10, 1..100).
	MaxResults int `json:"maxResults,omitempty"`
	// Relay is the only VPN Gate relay to test, instead of the whole list.
	Relay *Relay `json:"relay,omitempty"`
	// Warp is the only WARP variant to test. With an Endpoint, no other gateway
	// is tried.
	Warp *WarpRoute `json:"warp,omitempty"`
}

type RouteTestResult struct {
	Transport string `json:"transport"`
	Speed     int64  `json:"speedBytesPerSec"`
	TestedAt  int64  `json:"testedAt"`
}

// WarpResult is the test of one WARP variant. Endpoint is set when it reached
// a gateway, Speed when data also came back from the exit server.
type WarpResult struct {
	WarpRoute
	Speed    int64  `json:"speedBytesPerSec"`
	Error    string `json:"error,omitempty"`
	Skipped  bool   `json:"skipped,omitempty"`
	TestedAt int64  `json:"testedAt"`
}

type TorCircuit struct {
	ID       string     `json:"id"`
	Attached bool       `json:"attached"`
	Linked   bool       `json:"linked"`
	Relays   []TorRelay `json:"relays"`
}

// ExportRequest asks the core to build a shareable URI and/or client-ready Xray JSON
// for a scanned CDN, Fragment, or Bridge route.
type ExportRequest struct {
	Label         string     `json:"label,omitempty"`
	Hop           ConfigNode `json:"hop"`
	MainConfigURI string     `json:"mainConfigUri,omitempty"`
	Direct        bool       `json:"direct,omitempty"`
	DNSServer     string     `json:"dnsServer,omitempty"`
}

// ExportResult holds the shareable URI and minified Xray JSON.
type ExportResult struct {
	Remark   string `json:"remark"`
	ShareURI string `json:"shareUri,omitempty"`
	XrayJSON string `json:"xrayJson"`
	Note     string `json:"note,omitempty"`
}

// EventEnvelope wraps SSE / mobile event notifications.
type EventEnvelope struct {
	Type    string      `json:"type"` // progress, chain_found, status, log
	Payload interface{} `json:"payload"`
}

// PortProcess describes an OS process currently bound to a local port.
type PortProcess struct {
	PID       int    `json:"pid"`
	Name      string `json:"name"`
	ExePath   string `json:"exePath,omitempty"`
	Protocol  string `json:"protocol,omitempty"`
	LocalAddr string `json:"localAddr,omitempty"`
	Protected bool   `json:"protected,omitempty"`
	Self      bool   `json:"self,omitempty"`
}

// PortFreeRequest inspects or terminates processes occupying a local port.
type PortFreeRequest struct {
	Port     int  `json:"port"`
	AllowLan bool `json:"allowLan"`
	Kill     bool `json:"kill"`
}

// PortFreeResult reports processes found on a port, termination results, and whether the port is now free.
type PortFreeResult struct {
	Port         int           `json:"port"`
	Processes    []PortProcess `json:"processes,omitempty"`
	Killed       []PortProcess `json:"killed,omitempty"`
	AccessDenied []PortProcess `json:"accessDenied,omitempty"`
	Blocked      []PortProcess `json:"blocked,omitempty"`
	PortFree     bool          `json:"portFree"`
	Error        string        `json:"error,omitempty"`
}
