import 'dart:io';

/// Set at build time from private/build.json.
const String kDefaultSourceUrl = String.fromEnvironment('CHORI_SOURCE_URL');

/// Enabled by local dev build scripts (not CI production builds).
const bool kIsDevBuild = bool.fromEnvironment('CHORI_DEV');

/// Preset names, not links. ActiveConfigs.resolve turns them into real links.
const String kCloudflareMainConfigUri = 'preset:cloudflare';
const String kFastlyMainConfigUri = 'preset:fastly';

const String kDefaultMainConfigUri = kCloudflareMainConfigUri;

enum MainConfigPreset {
  cloudflare(
    'PL4 - Cloudflare',
    'VLESS · WebSocket · TLS (Default)',
    kCloudflareMainConfigUri,
    country: 'PL',
  ),
  fastly(
    'PL4 - Fastly',
    'VMess · WebSocket',
    kFastlyMainConfigUri,
    country: 'PL',
  ),
  custom('Custom Config', 'Enter a custom VLESS, VMess, or Trojan URI', '');

  const MainConfigPreset(
    this.label,
    this.subtitle,
    this.uri, {
    this.country = '',
  });
  final String label;
  final String subtitle;
  final String uri;

  /// Two letters: where the server is. Its address is a CDN's, so that one
  /// says nothing.
  final String country;

  static MainConfigPreset fromUri(String uri) {
    final trimmed = uri.trim();
    if (trimmed.isEmpty || trimmed == kCloudflareMainConfigUri) {
      return MainConfigPreset.cloudflare;
    }
    if (trimmed == kFastlyMainConfigUri) {
      return MainConfigPreset.fastly;
    }
    return MainConfigPreset.custom;
  }
}

enum TunnelMode {
  localProxy('local_proxy', 'Local Proxy'),
  systemProxy('system_proxy', 'System proxy'),
  tun('tun', 'System VPN'),
  selectedApps('selected_apps', 'Selected apps');

  TunnelMode get transport => this == selectedApps ? tun : this;

  const TunnelMode(this.wireValue, this.label);
  final String wireValue;
  final String label;

  /// Human-readable description shown under this mode item in menus.
  String get subtitle => subtitleFor();

  /// Returns the mode description for [operatingSystem] and optional
  /// `/etc/os-release` contents, defaulting to the host platform.
  String subtitleFor({String? operatingSystem, String? osReleaseContent}) {
    return switch (this) {
      TunnelMode.localProxy => '127.0.0.1 · 0.0.0.0',
      TunnelMode.systemProxy =>
        '${resolveSystemLabel(operatingSystem: operatingSystem, osReleaseContent: osReleaseContent)} proxy',
      TunnelMode.tun => 'Tunnel everything',
      TunnelMode.selectedApps => 'Tunnel only your selected apps',
    };
  }

  static List<TunnelMode> availableFor([String? operatingSystem]) {
    return switch (operatingSystem ?? Platform.operatingSystem) {
      'android' => const [
        TunnelMode.localProxy,
        TunnelMode.tun,
        TunnelMode.selectedApps,
      ],
      'ios' => const [TunnelMode.localProxy, TunnelMode.tun],
      _ => TunnelMode.values,
    };
  }

  static TunnelMode fromSaved(String? value, [String? operatingSystem]) {
    final mode = fromWire(value);
    return availableFor(operatingSystem).contains(mode) ? mode : TunnelMode.tun;
  }

  static TunnelMode fromWire(String? value) {
    return switch (value) {
      'local_proxy' => TunnelMode.localProxy,
      'system_proxy' => TunnelMode.systemProxy,
      'tun' => TunnelMode.tun,
      'selected_apps' => TunnelMode.selectedApps,
      _ => TunnelMode.tun,
    };
  }
}

String? _cachedHostSystemLabel;

/// Returns a display name for the user's operating system (e.g. `Windows`,
/// `Ubuntu`, `macOS`, `Android`, `Linux`).
String resolveSystemLabel({String? operatingSystem, String? osReleaseContent}) {
  if (operatingSystem == null && osReleaseContent == null) {
    return _cachedHostSystemLabel ??= _detectSystemLabel(
      Platform.operatingSystem,
    );
  }
  return _detectSystemLabel(
    operatingSystem ?? Platform.operatingSystem,
    osReleaseContent: osReleaseContent,
  );
}

String _detectSystemLabel(String os, {String? osReleaseContent}) {
  return switch (os.toLowerCase()) {
    'windows' => 'Windows',
    'macos' => 'macOS',
    'android' => 'Android',
    'ios' => 'iOS',
    'linux' => _detectLinuxDistroName(osReleaseContent: osReleaseContent),
    _ => os.isEmpty ? 'System' : '${os[0].toUpperCase()}${os.substring(1)}',
  };
}

String _detectLinuxDistroName({String? osReleaseContent}) {
  final content = osReleaseContent ?? _readLinuxOsRelease();
  if (content != null && content.isNotEmpty) {
    String? name;
    String? id;
    for (final rawLine in content.split('\n')) {
      final line = rawLine.trim();
      if (line.isEmpty || line.startsWith('#')) continue;
      final eq = line.indexOf('=');
      if (eq <= 0) continue;
      final key = line.substring(0, eq).trim();
      var val = line.substring(eq + 1).trim();
      if (val.length >= 2 &&
          ((val.startsWith('"') && val.endsWith('"')) ||
              (val.startsWith("'") && val.endsWith("'")))) {
        val = val.substring(1, val.length - 1);
      }
      val = val.replaceAll(r'\"', '"').replaceAll(r'\\', r'\').trim();
      if (val.isEmpty) continue;
      if (key == 'NAME') {
        name = val;
        break;
      }
      if (key == 'ID') {
        id = val;
      }
    }
    if (name != null) return name;
    if (id != null) return '${id[0].toUpperCase()}${id.substring(1)}';
  }
  return 'Linux';
}

String? _readLinuxOsRelease() {
  for (final path in const ['/etc/os-release', '/usr/lib/os-release']) {
    try {
      final file = File(path);
      if (file.existsSync()) {
        return file.readAsStringSync();
      }
    } catch (_) {
      // Ignore permission or I/O errors and fall back to 'Linux'.
    }
  }
  return null;
}

bool get kTorSupported => !Platform.isIOS;

enum RouteMode {
  auto('auto', 'Auto', 'Automatically pick fastest CDN, Fragment, or Bridge'),
  cdn('cdn', 'CDN', 'Connect directly via Cloudflare or Fastly'),
  fragment('fragment', 'Fragment', 'Bypass DPI with TCP or TLS Fragment'),
  bridge('bridge', 'Bridge', 'Chain through a Bridge hop to exit server'),
  warp('warp', 'WARP', 'Use Cloudflare WARP to reach the exit server'),
  psiphon('psiphon', 'Psiphon', 'Use Psiphon to reach the exit server'),
  vpnGate(
    'vpngate',
    'VPN Gate',
    'Use a public VPN Gate server to reach the exit server',
  ),
  tor('tor', 'Tor', 'Use Tor to reach the exit server');

  const RouteMode(this.wireValue, this.label, this.subtitle);
  final String wireValue;
  final String label;
  final String subtitle;

  /// Runs its own tunnel to the exit server, so there is no route to pick.
  bool get isManaged => switch (this) {
    RouteMode.warp ||
    RouteMode.psiphon ||
    RouteMode.vpnGate ||
    RouteMode.tor => true,
    _ => false,
  };

  static RouteMode fromWire(String? value) {
    return switch (value) {
      'cdn' => RouteMode.cdn,
      'fragment' => RouteMode.fragment,
      'bridge' => RouteMode.bridge,
      'warp' => RouteMode.warp,
      'psiphon' => RouteMode.psiphon,
      'vpngate' => RouteMode.vpnGate,
      'tor' when kTorSupported => RouteMode.tor,
      _ => RouteMode.auto,
    };
  }
}

/// What the core found wrong with a live connection. The names are its own.
enum RouteTrouble {
  none,

  /// This device has no internet, so another route would not help.
  offline,

  /// The internet works, and nothing comes back through the route.
  dead,

  /// The same, but a little comes back.
  weak;

  bool get isRouteFault => this == dead || this == weak;
}

/// How Auto's search for a route that works is going.
class RouteSearch {
  const RouteSearch({this.method, this.nextAt});

  /// The method being tested. Null while a scan of the user runs.
  final RouteMode? method;

  /// When the next search starts, once one has found nothing.
  final DateTime? nextAt;
}

enum CloseButtonBehavior {
  minimizeToTray(
    'minimize_to_tray',
    'Minimize to Tray',
    'Hide window and keep running in the system tray',
  ),
  exitApp(
    'exit_app',
    'Exit App',
    'Close the app completely and stop the tunnel',
  );

  const CloseButtonBehavior(this.wireValue, this.label, this.subtitle);
  final String wireValue;
  final String label;
  final String subtitle;

  static CloseButtonBehavior fromWire(String? value) {
    return switch (value) {
      'exit_app' => CloseButtonBehavior.exitApp,
      _ => CloseButtonBehavior.minimizeToTray,
    };
  }
}

class ConfigNode {
  const ConfigNode({
    required this.id,
    required this.protocol,
    required this.remark,
    required this.address,
    required this.port,
    required this.rawUri,
    this.network = '',
    this.tls = '',
    this.sni = '',
    this.host = '',
    this.path = '',
    this.rawJson = const {},
  });

  final String id;
  final String protocol;
  final String remark;
  final String address;
  final int port;
  final String rawUri;
  final String network;
  final String tls;
  final String sni;
  final String host;
  final String path;
  final Map<String, dynamic> rawJson;

  String get endpointLabel {
    final host = address.contains(':') && !address.startsWith('[')
        ? '[$address]'
        : address;
    return '$host:$port';
  }

  String get transportLabel {
    String raw = network.trim().toLowerCase();
    if (raw.isEmpty && rawUri.isNotEmpty) {
      final parsed = Uri.tryParse(rawUri.trim());
      raw = (parsed?.queryParameters['type'] ?? '').trim().toLowerCase();
    }
    if (raw.isEmpty) {
      final proto = protocol.trim().toLowerCase();
      if (proto == 'hysteria' || proto == 'hysteria2' || proto == 'hy2') {
        raw = 'hysteria';
      } else if (proto == 'vless' ||
          proto == 'vmess' ||
          proto == 'trojan' ||
          proto == 'shadowsocks' ||
          proto == 'socks' ||
          proto == 'http') {
        raw = 'tcp';
      }
    }
    return switch (raw) {
      '' => '',
      'ws' || 'websocket' => 'WS',
      'tcp' => 'TCP',
      'raw' => 'RAW',
      'grpc' => 'gRPC',
      'xhttp' => 'XHTTP',
      'splithttp' => 'SplitHTTP',
      'httpupgrade' => 'HTTPUpgrade',
      'kcp' || 'mkcp' => 'mKCP',
      'hysteria' => 'Hysteria',
      _ => raw.toUpperCase(),
    };
  }

  factory ConfigNode.fromJson(Map<String, dynamic> json) {
    return ConfigNode(
      id: (json['id'] as String?) ?? '',
      protocol: (json['protocol'] as String?) ?? '',
      remark: (json['remark'] as String?) ?? '',
      address: (json['address'] as String?) ?? '',
      port: (json['port'] as num?)?.toInt() ?? 0,
      rawUri: (json['rawUri'] as String?) ?? '',
      network: (json['network'] as String?) ?? '',
      tls: (json['tls'] as String?) ?? '',
      sni: (json['sni'] as String?) ?? '',
      host: (json['host'] as String?) ?? '',
      path: (json['path'] as String?) ?? '',
      rawJson: json,
    );
  }

  Map<String, dynamic> toJson() {
    return {
      ...rawJson,
      'id': id,
      'protocol': protocol,
      'remark': remark,
      'address': address,
      'port': port,
      'rawUri': rawUri,
      if (network.isNotEmpty) 'network': network,
      if (tls.isNotEmpty) 'tls': tls,
      if (sni.isNotEmpty) 'sni': sni,
      if (host.isNotEmpty) 'host': host,
      if (path.isNotEmpty) 'path': path,
    };
  }
}

class TorCircuit {
  const TorCircuit(this.id, this.attached, this.linked, this.relays);

  final String id;
  final bool attached;
  final bool linked;
  final List<TorRelay> relays;

  static List<TorCircuit> parse(Map<String, dynamic> json) => [
    for (final path in json['circuits'] as List? ?? const [])
      TorCircuit(
        path['id'] as String,
        path['attached'] == true,
        path['linked'] == true,
        [
          for (final hop in path['relays'] as List)
            TorRelay(hop['ip'] as String, hop['country'] as String),
        ],
      ),
  ];

  Map<String, dynamic> toJson() => {
    'id': id,
    'attached': attached,
    'linked': linked,
    'relays': [
      for (final relay in relays) {'ip': relay.ip, 'country': relay.country},
    ],
  };
}

String torMethodLabel(String method) => switch (method) {
  'direct' => 'Tor direct',
  'obfs4' => 'Tor obfs4',
  'webtunnel' => 'Tor WebTunnel',
  'snowflake' => 'Tor Snowflake',
  _ => 'Tor',
};

class TorRelay {
  const TorRelay(this.ip, this.country);

  final String ip;
  final String country;
}

/// The ways to run WARP, by the name the core gives each.
const Map<String, String> warpVariantNames = {
  'h2': 'WARP HTTP/2',
  'h2-6': 'WARP HTTP/2 IPv6',
  'h3': 'WARP HTTP/3',
  'h3-6': 'WARP HTTP/3 IPv6',
  'wg': 'WARP WireGuard',
  'wg-6': 'WARP WireGuard IPv6',
};

/// How the connected WARP runs.
class WarpRoute {
  const WarpRoute(this.variant, this.endpoint, {this.country = ''});

  final String variant;

  /// The Cloudflare gateway, as `ip:port` or `[ip]:port`.
  final String endpoint;

  /// Two letters: where the gateway's datacenter is.
  final String country;

  RouteServer get server {
    final colon = endpoint.lastIndexOf(':');
    if (colon < 0) return RouteServer(country: country, address: endpoint);
    return RouteServer(
      country: country,
      cloudflare: true,
      address: endpoint.substring(0, colon).replaceAll(RegExp(r'[\[\]]'), ''),
      details: [
        switch (variant) {
          'h2' || 'h2-6' => 'MASQUE TCP',
          'h3' || 'h3-6' => 'MASQUE UDP',
          _ => 'UDP ${endpoint.substring(colon + 1)}',
        },
      ],
    );
  }
}

/// The last test of one WARP variant.
class WarpResult {
  const WarpResult({
    this.endpoint = '',
    this.country = '',
    this.speedBytesPerSec = 0,
    this.error = '',
    this.skipped = false,
    this.testedAt = 0,
  });

  final String endpoint;
  final String country;
  final int speedBytesPerSec;
  final String error;

  /// Not tested, because the connected WARP uses the same WARP device.
  final bool skipped;
  final int testedAt;

  static Map<String, WarpResult> parse(dynamic json) => {
    for (final r in json is List ? json : const [])
      if (r is Map<String, dynamic> &&
          warpVariantNames.containsKey(r['variant']))
        r['variant'] as String: WarpResult(
          endpoint: r['endpoint'] as String? ?? '',
          country: r['country'] as String? ?? '',
          speedBytesPerSec: (r['speedBytesPerSec'] as num?)?.toInt() ?? 0,
          error: r['error'] as String? ?? '',
          skipped: r['skipped'] == true,
          testedAt: (r['testedAt'] as num?)?.toInt() ?? 0,
        ),
  };
}

/// Every WARP variant's last test, and the test that runs now.
class WarpTests {
  const WarpTests({
    this.results = const {},
    this.testing = const {},
    this.running = false,
    this.error = '',
  });

  final Map<String, WarpResult> results;
  final Set<String> testing;
  final bool running;

  /// Why the whole test could not run.
  final String error;

  WarpTests start() => WarpTests(results: results, running: true);

  WarpTests stop([String error = '']) =>
      WarpTests(results: results, error: error);

  /// A variant that was skipped keeps the result it had.
  WarpTests update(Map<String, WarpResult> next, Set<String> testing) =>
      WarpTests(
        results: {
          ...results,
          for (final e in next.entries)
            if (!e.value.skipped || (results[e.key]?.skipped ?? true))
              e.key: e.value,
        },
        testing: testing,
        running: running,
      );

  /// These tests with the country of each gateway, by its IP.
  WarpTests withPlaces(Map<String, Place> places) => WarpTests(
    results: {
      for (final MapEntry(key: variant, value: r) in results.entries)
        variant: WarpResult(
          endpoint: r.endpoint,
          country:
              places[WarpRoute(variant, r.endpoint).server.address]
                  ?.knownCountry ??
              r.country,
          speedBytesPerSec: r.speedBytesPerSec,
          error: r.error,
          skipped: r.skipped,
          testedAt: r.testedAt,
        ),
    },
    testing: testing,
    running: running,
    error: error,
  );

  int get testedAt =>
      results.values.fold(0, (last, r) => r.testedAt > last ? r.testedAt : last);

  /// The gateway that [variant] had in its last test.
  RouteServer? server(String variant) {
    final r = results[variant];
    return r == null
        ? null
        : WarpRoute(variant, r.endpoint, country: r.country).server;
  }

  /// The variants that carried traffic, as routes.
  List<ProxyChainItem> get working => [
    for (final e in results.entries)
      if (e.value.speedBytesPerSec > 0)
        ProxyChainItem.warpRoute(
          e.key,
          server: server(e.key),
          speedBytesPerSec: e.value.speedBytesPerSec,
          testedAt: e.value.testedAt,
        ),
  ];

  List<Map<String, dynamic>> toJson() => [
    for (final e in results.entries)
      if (!e.value.skipped)
        {
          'variant': e.key,
          'endpoint': e.value.endpoint,
          if (e.value.country.isNotEmpty) 'country': e.value.country,
          'speedBytesPerSec': e.value.speedBytesPerSec,
          'error': e.value.error,
          'testedAt': e.value.testedAt,
        },
  ];
}

/// The last Psiphon test, and the one that runs now.
class PsiphonTest {
  const PsiphonTest({
    this.protocol = '',
    this.speedBytesPerSec = 0,
    this.error = '',
    this.testedAt = 0,
    this.stage,
  });

  /// Psiphon's own name for how it reached its network.
  final String protocol;
  final int speedBytesPerSec;
  final String error;
  final int testedAt;

  /// What the running test is doing. Null when none runs.
  final String? stage;

  bool get running => stage != null;

  static PsiphonTest parse(dynamic json) => json is Map<String, dynamic>
      ? PsiphonTest(
          protocol: json['transport'] as String? ?? '',
          speedBytesPerSec: (json['speedBytesPerSec'] as num?)?.toInt() ?? 0,
          error: json['error'] as String? ?? '',
          testedAt: (json['testedAt'] as num?)?.toInt() ?? 0,
        )
      : const PsiphonTest();

  PsiphonTest withStage(String? stage) => PsiphonTest(
    protocol: protocol,
    speedBytesPerSec: speedBytesPerSec,
    error: error,
    testedAt: testedAt,
    stage: stage,
  );

  /// Psiphon as a route, when it carried traffic.
  ProxyChainItem? get working => speedBytesPerSec == 0
      ? null
      : ProxyChainItem(
          index: 0,
          label: ProxyChainItem.psiphon.label,
          hop: ProxyChainItem.psiphon.hop,
          hopDelayMs: 0,
          chainDelayMs: 0,
          server: PsiphonRoute(protocol, '').server,
          speedBytesPerSec: speedBytesPerSec,
          testedAt: testedAt,
        );

  Map<String, dynamic> toJson() => {
    'transport': protocol,
    'speedBytesPerSec': speedBytesPerSec,
    'error': error,
    'testedAt': testedAt,
  };
}

/// The protocols of a VPN Gate server, by the name the core gives each.
const Map<String, String> vpnGateMethodNames = {
  'ssl': 'SSL-VPN',
  'sstp': 'SSTP',
  'openvpn-tcp': 'OpenVPN TCP',
  'openvpn-udp': 'OpenVPN UDP',
  'l2tp': 'L2TP/IPsec',
};

/// One protocol of one VPN Gate server.
class VpnGateRelay {
  const VpnGateRelay({
    required this.host,
    required this.ip,
    required this.method,
    this.country = '',
    this.port = 0,
  });

  final String host;
  final String ip;
  final String method;

  /// Two letters.
  final String country;

  /// Zero for L2TP, which has fixed ports.
  final int port;

  static VpnGateRelay? parse(dynamic json) =>
      json is Map<String, dynamic> &&
          json['host'] is String &&
          json['ip'] is String &&
          vpnGateMethodNames.containsKey(json['method'])
      ? VpnGateRelay(
          host: json['host'] as String,
          ip: json['ip'] as String,
          method: json['method'] as String,
          country: json['country'] as String? ?? '',
          port: (json['port'] as num?)?.toInt() ?? 0,
        )
      : null;

  String get name => host.replaceFirst('.opengw.net', '');
  String get methodName => vpnGateMethodNames[method] ?? method;

  /// Tells apart the protocols of one server.
  String get id => '$host/$method';

  Map<String, dynamic> toJson() => {
    'host': host,
    'ip': ip,
    'country': country,
    'method': method,
    'port': port,
  };
}

/// The VPN Gate servers that worked in the last test, and the test that runs
/// now.
class VpnGateTests {
  /// Bytes per second. A slower server does not count as working.
  static const minSpeed = 10 * 1024;

  /// Default fastest servers kept when no custom limit is passed.
  static const defaultMaxResults = 10;

  static List<ProxyChainItem> _top(
    Iterable<ProxyChainItem> items, {
    int? maxResults,
  }) {
    final sorted = items.toList()..sort(compareBridgesFastest);
    final limit = (maxResults != null && maxResults > 0) ? maxResults : null;
    return limit != null && sorted.length > limit
        ? sorted.sublist(0, limit)
        : sorted;
  }

  const VpnGateTests({
    this.working = const [],
    this.failed = const [],
    this.checked = 0,
    this.total = 0,
    this.stage = '',
    this.running = false,
    this.error = '',
    this.testedAt = 0,
  });

  /// Fastest first. Each item has one relay.
  final List<ProxyChainItem> working;

  /// Servers that worked in the scan and failed when tested again.
  final List<ProxyChainItem> failed;

  /// Protocols tried so far, over all servers.
  final int checked;
  final int total;
  final String stage;
  final bool running;
  final String error;
  final int testedAt;

  static VpnGateTests parse(dynamic json, {int? maxResults}) =>
      json is Map<String, dynamic>
      ? VpnGateTests(
          working: _top([
            for (final r in json['results'] is List ? json['results'] : const [])
              if (VpnGateRelay.parse(r) case final VpnGateRelay relay
                  when (r['speedBytesPerSec'] as num? ?? 0) > minSpeed)
                ProxyChainItem.vpnGateRoute(
                  [relay],
                  chainDelayMs: (r['delayMs'] as num?)?.toInt() ?? 0,
                  speedBytesPerSec:
                      (r['speedBytesPerSec'] as num?)?.toInt() ?? 0,
                  testedAt: (r['testedAt'] as num?)?.toInt() ?? 0,
                ),
          ], maxResults: maxResults),
          failed: [
            for (final r in json['failed'] is List ? json['failed'] : const [])
              if (VpnGateRelay.parse(r) case final VpnGateRelay relay)
                failedRoute(relay),
          ],
          checked: (json['checked'] as num?)?.toInt() ?? 0,
          total: (json['total'] as num?)?.toInt() ?? 0,
          stage: json['stage'] as String? ?? '',
          error: json['error'] as String? ?? '',
          testedAt: (json['testedAt'] as num?)?.toInt() ?? 0,
        )
      : const VpnGateTests();

  /// The servers of the last test stay until the new one has found some.
  VpnGateTests start() => VpnGateTests(
    working: working,
    failed: failed,
    running: true,
    testedAt: testedAt,
  );

  VpnGateTests limit(int maxResults) => VpnGateTests(
    working: _top(working, maxResults: maxResults),
    failed: failed,
    checked: checked,
    total: total,
    stage: stage,
    running: running,
    error: error,
    testedAt: testedAt,
  );

  VpnGateTests update(VpnGateTests next, {int? maxResults}) => VpnGateTests(
    working: next.working.isEmpty
        ? _top(working, maxResults: maxResults)
        : _top(next.working, maxResults: maxResults),
    failed: next.working.isEmpty ? failed : const [],
    checked: next.checked,
    total: next.total,
    stage: next.stage,
    running: running,
    testedAt: testedAt,
  );

  /// A scan that ended early and found nothing keeps the earlier servers.
  VpnGateTests finish(VpnGateTests next, int testedAt, {int? maxResults}) =>
      next.error.isNotEmpty && next.working.isEmpty
      ? stop(next.error)
      : VpnGateTests(
          working: _top(next.working, maxResults: maxResults),
          error: next.error,
          testedAt: testedAt,
        );

  VpnGateTests stop([String error = '']) => VpnGateTests(
    working: working,
    failed: failed,
    error: error,
    testedAt: testedAt,
  );

  static ProxyChainItem failedRoute(VpnGateRelay relay) =>
      ProxyChainItem.vpnGateRoute([relay], chainDelayMs: -1);

  /// The servers without the one that has [id], or with [newer] in its place.
  VpnGateTests replace(String id, [ProxyChainItem? newer, int? maxResults]) {
    List<ProxyChainItem> others(List<ProxyChainItem> items, bool here) => [
      for (final item in items)
        if (item.variant != id) item,
      if (here) ?newer,
    ];
    final good = _top(
      others(working, newer != null && !newer.failed),
      maxResults: maxResults,
    );
    final bad = others(failed, newer != null && newer.failed);
    return VpnGateTests(
      working: good,
      failed: bad,
      // An emptied page offers a scan. It does not say that nothing worked.
      testedAt: good.isEmpty && bad.isEmpty
          ? 0
          : testedAt > 0
          ? testedAt
          : newer?.testedAt ?? 0,
    );
  }

  /// The servers to choose from. [current] is one of them even when the last
  /// test did not find it.
  List<ProxyChainItem> servers(VpnGateRelay? current) => [
    if (current != null && !working.any((i) => i.variant == current.id))
      ProxyChainItem.vpnGateRoute([current]),
    ...working,
  ];

  /// The route that uses [first] and falls back to the other servers that
  /// worked. Without [first] it uses the fastest.
  ProxyChainItem route(VpnGateRelay? first) => ProxyChainItem.vpnGateRoute([
    ?first,
    for (final item in working.take(24))
      if (item.relays.first.id != first?.id) item.relays.first,
  ], relayPicked: first != null);

  Map<String, dynamic> toJson() => {
    'results': [
      for (final item in working)
        {
          ...item.relays.first.toJson(),
          'delayMs': item.chainDelayMs,
          'speedBytesPerSec': item.speedBytesPerSec,
          'testedAt': item.testedAt,
        },
    ],
    'failed': [for (final item in failed) item.relays.first.toJson()],
    'testedAt': testedAt,
  };
}

/// Where an address leads.
class Place {
  const Place({this.country = '', this.cloudflare = false});

  /// Two letters, or empty when it is unknown.
  final String country;

  /// Cloudflare has the same addresses in all its datacenters. [country] is the
  /// one of the datacenter that answers this device.
  final bool cloudflare;

  String? get knownCountry => country.isEmpty ? null : country;
}

/// The server a route goes through, shown under the route's name.
class RouteServer {
  const RouteServer({
    this.country = '',
    this.cloudflare = false,
    this.path = const [],
    this.address = '',
    this.details = const [],
  });

  /// Two letters: where [address] leads.
  final String country;

  /// Whether [address] is one of Cloudflare's.
  final bool cloudflare;

  /// The countries that traffic passes, [country] first. Empty for a route
  /// that has just the one.
  final List<String> path;

  /// An IP or a host name, without a port.
  final String address;
  final List<String> details;

  /// Everything but the flag.
  String get text => [if (address.isNotEmpty) address, ...details].join(' · ');
}

const Map<String, String> _protocolNames = {
  'vless': 'VLESS',
  'vmess': 'VMess',
  'trojan': 'Trojan',
  'ss': 'Shadowsocks',
  'shadowsocks': 'Shadowsocks',
  'hy2': 'Hysteria',
  'hysteria': 'Hysteria',
  'hysteria2': 'Hysteria',
};

/// The country of the first flag emoji in [text].
String countryOfFlag(String text) {
  final match = RegExp(
    '[\u{1F1E6}-\u{1F1FF}]{2}',
    unicode: true,
  ).firstMatch(text)?.group(0);
  return match == null
      ? ''
      : String.fromCharCodes(match.runes.map((r) => r - 0x1f1e6 + 65));
}

class ProxyChainItem {
  factory ProxyChainItem.torResult(Map<String, dynamic> json) => ProxyChainItem(
    index: 0,
    label: torMethodLabel(json['method'] as String? ?? ''),
    hop: tor.hop,
    hopDelayMs: 0,
    chainDelayMs: 0,
    speedBytesPerSec: json['speedBytesPerSec'] as int,
    testedAt: json['testedAt'] as int,
    torMethod: json['method'] as String? ?? '',
    torCircuits: TorCircuit.parse(json),
  );
  final List<TorCircuit> torCircuits;

  /// The circuit in use, or the last one that was.
  TorCircuit? get torCircuit =>
      torCircuits.where((c) => c.attached).firstOrNull ??
      torCircuits.firstOrNull;

  /// Whether both routes run over the same relays.
  bool sameCircuit(ProxyChainItem? other) {
    String path(ProxyChainItem? item) =>
        item?.torCircuit?.relays.map((r) => r.ip).join(' ') ?? '';
    return path(this) == path(other);
  }

  /// This Tor result with the circuits that [live] runs over now.
  ProxyChainItem withCircuitsOf(ProxyChainItem live) => ProxyChainItem(
    index: index,
    label: label,
    hop: hop,
    torMethod: torMethod,
    torCircuits: live.torCircuits,
    hopDelayMs: hopDelayMs,
    chainDelayMs: chainDelayMs,
    speedBytesPerSec: speedBytesPerSec,
    testedAt: testedAt,
  );

  /// How Tor is reached: `direct`, `obfs4`, `webtunnel` or `snowflake`.
  /// Empty until a scan has picked one.
  final String torMethod;

  Map<String, dynamic> torResultToJson() => {
    'method': torMethod,
    'speedBytesPerSec': speedBytesPerSec,
    'testedAt': testedAt,
    'circuits': [for (final circuit in torCircuits) circuit.toJson()],
  };

  static const tor = ProxyChainItem(
    index: 0,
    label: 'Tor',
    hop: ConfigNode(
      id: 'managed-tor',
      protocol: 'tor',
      remark: 'Tor',
      address: '127.0.0.1',
      port: 0,
      rawUri: '',
    ),
    hopDelayMs: 0,
    chainDelayMs: 0,
    testedAt: 0,
  );

  bool get isTor => hop.id == tor.hop.id;

  /// It did not work when it was tested again.
  bool get failed => chainDelayMs < 0 && speedBytesPerSec <= 0;

  static const warp = ProxyChainItem(
    index: 0,
    label: 'WARP',
    hop: ConfigNode(
      id: 'managed-warp',
      protocol: 'warp',
      remark: 'WARP',
      address: '127.0.0.1',
      port: 0,
      rawUri: '',
    ),
    hopDelayMs: 0,
    chainDelayMs: 0,
    testedAt: 0,
  );

  /// WARP over one variant, or over the first that works when [variant] is
  /// empty. [label] replaces the usual name.
  factory ProxyChainItem.warpRoute(
    String variant, {
    String label = '',
    RouteServer? server,
    int speedBytesPerSec = 0,
    int testedAt = 0,
  }) => ProxyChainItem(
    index: 0,
    label: label.isNotEmpty
        ? label
        : warpVariantNames[variant] ?? warp.label,
    hop: warp.hop,
    server: server,
    warpVariant: variant,
    hopDelayMs: 0,
    chainDelayMs: 0,
    speedBytesPerSec: speedBytesPerSec,
    testedAt: testedAt,
  );

  /// One of [warpVariantNames]. Empty lets the core pick.
  final String warpVariant;

  bool get isWarp => hop.id == warp.hop.id;

  static const psiphon = ProxyChainItem(
    index: 0,
    label: 'Psiphon',
    hop: ConfigNode(
      id: 'managed-psiphon',
      protocol: 'psiphon',
      remark: 'Psiphon',
      address: '127.0.0.1',
      port: 0,
      rawUri: '',
    ),
    hopDelayMs: 0,
    chainDelayMs: 0,
    testedAt: 0,
  );

  bool get isPsiphon => hop.id == psiphon.hop.id;

  static const vpnGate = ProxyChainItem(
    index: 0,
    label: 'VPN Gate',
    hop: ConfigNode(
      id: 'managed-vpngate',
      protocol: 'vpngate',
      remark: 'VPN Gate',
      address: '127.0.0.1',
      port: 0,
      rawUri: '',
    ),
    hopDelayMs: 0,
    chainDelayMs: 0,
    testedAt: 0,
  );

  /// VPN Gate through [relays], best first. An empty list lets the core try
  /// every server.
  factory ProxyChainItem.vpnGateRoute(
    List<VpnGateRelay> relays, {
    bool relayPicked = false,
    int chainDelayMs = 0,
    int speedBytesPerSec = 0,
    int testedAt = 0,
  }) => ProxyChainItem(
    index: 0,
    label: relays.isEmpty ? vpnGate.label : relays.first.name,
    hop: vpnGate.hop,
    relays: relays,
    relayPicked: relayPicked,
    hopDelayMs: 0,
    chainDelayMs: chainDelayMs,
    speedBytesPerSec: speedBytesPerSec,
    testedAt: testedAt,
  );

  final List<VpnGateRelay> relays;

  /// The user chose the first of [relays]. The others are for when it fails.
  final bool relayPicked;

  bool get isVpnGate => hop.id == vpnGate.hop.id;

  /// The core starts a tunnel of its own for this route when it connects.
  bool get hasHelper => isWarp || isPsiphon || isVpnGate;

  /// Routes with the same hop differ in this.
  String get variant => isVpnGate
      ? (relays.isEmpty ? '' : relays.first.id)
      : warpVariant;

  const ProxyChainItem({
    required this.index,
    required this.label,
    required this.hop,
    this.torCircuits = const [],
    this.torMethod = '',
    this.warpVariant = '',
    this.relays = const [],
    this.relayPicked = false,
    this.country = '',
    this.cloudflare = false,
    RouteServer? server,
    required this.hopDelayMs,
    required this.chainDelayMs,
    this.speedBytesPerSec = 0,
    required this.testedAt,
  }) : _server = server;

  final int index;
  final String label;
  final ConfigNode hop;

  /// Set for WARP and Psiphon, whose hop does not say where they go.
  final RouteServer? _server;

  RouteServer get server {
    if (isVpnGate) {
      final relay = relays.firstOrNull;
      return relay == null
          ? const RouteServer()
          : RouteServer(
              country: relay.country,
              address: relay.ip,
              details: [relay.methodName],
            );
    }
    if (isTor) {
      final relays = torCircuit?.relays ?? const [];
      return relays.isEmpty
          ? const RouteServer()
          : RouteServer(
              country: relays.first.country,
              path: [for (final relay in relays) relay.country],
              address: relays.first.ip,
            );
    }
    if (hasHelper) return _server ?? const RouteServer();
    if (isFragment) {
      return RouteServer(
        country: country,
        cloudflare: cloudflare,
        address: hop.address,
        details: [
          [
            if (isTlsFragment) 'TLS' else if (isTcpFragment) 'TCP',
            fragmentSpecSummary.replaceFirst(' Records', ''),
          ].join(' ').trim(),
        ],
      );
    }
    final protocol = _protocolNames[hop.protocol.toLowerCase()] ?? hop.protocol;
    final transport = hop.transportLabel;
    return RouteServer(
      country: country.isNotEmpty ? country : countryOfFlag(hop.remark),
      cloudflare: cloudflare,
      address: hop.address,
      details: [
        [
          protocol,
          if (transport.isNotEmpty && transport != protocol) transport,
        ].join(' '),
      ],
    );
  }

  /// Two letters, for a bridge, CDN or Fragment route: where the address of
  /// [hop] leads. Its traffic can come out somewhere else.
  final String country;

  /// Whether the address of [hop] is one of Cloudflare's.
  final bool cloudflare;

  ProxyChainItem withPlace(Place place) => ProxyChainItem(
    index: index,
    label: label,
    hop: hop,
    country: place.country,
    cloudflare: place.cloudflare,
    hopDelayMs: hopDelayMs,
    chainDelayMs: chainDelayMs,
    speedBytesPerSec: speedBytesPerSec,
    testedAt: testedAt,
  );

  final int hopDelayMs;
  final int chainDelayMs;
  final int speedBytesPerSec;
  final int testedAt;

  bool get isCdn => hop.id.startsWith('cdn-');

  bool get isFragment => hop.id.startsWith('frag-');

  bool get isTcpFragment => hop.id.startsWith('frag-tcp-');

  bool get isTlsFragment => hop.id.startsWith('frag-tls-');

  String get fragmentLayerLabel {
    if (isTlsFragment) return 'TLS-Layer';
    if (isTcpFragment) return 'TCP-Layer';
    return 'Fragment';
  }

  String get fragmentSpecSummary {
    final frag = hop.rawJson['fragment'];
    if (frag is! Map<String, dynamic>) return '';
    final layer = (frag['layer'] as String?)?.toLowerCase() ?? '';
    if (layer == 'tls') {
      final mode = (frag['tlsMode'] as String?) ?? '';
      final hello = frag['hello'] == 'openssl' ? ' · OpenSSL' : '';
      final split = switch (mode) {
        'sni_split' => 'SNI Split',
        'sni_before' => 'Before SNI',
        'record_16' => '16B Records',
        'record_24' => '24B Records',
        'record_48' => '48B Records',
        'record_128' => '128B Records',
        _ => mode,
      };
      return '$split$hello';
    }
    if (layer == 'tcp') {
      final packets = (frag['packets'] as String?) ?? '';
      final length = (frag['length'] as String?) ?? '';
      final interval = (frag['interval'] as String?) ?? '';
      final parts = [
        if (packets.isNotEmpty) packets,
        if (length.isNotEmpty) '${length}B',
        if (interval.isNotEmpty) '${interval}ms',
      ];
      return parts.join(' · ');
    }
    return '';
  }

  String get cdnProviderLabel {
    final lowerLabel = label.toLowerCase();
    final lowerRemark = hop.remark.toLowerCase();
    if (lowerLabel.contains('fastly') || lowerRemark.contains('fastly')) {
      return 'Fastly';
    }
    return 'Cloudflare';
  }

  factory ProxyChainItem.fromJson(Map<String, dynamic> json) {
    return ProxyChainItem(
      index: (json['index'] as num?)?.toInt() ?? 0,
      label: (json['label'] as String?) ?? 'Bridge',
      hop: ConfigNode.fromJson(
        (json['hop'] as Map<String, dynamic>?) ?? const {},
      ),
      hopDelayMs: (json['hopDelayMs'] as num?)?.toInt() ?? -1,
      chainDelayMs: (json['chainDelayMs'] as num?)?.toInt() ?? -1,
      speedBytesPerSec: (json['speedBytesPerSec'] as num?)?.toInt() ?? 0,
      testedAt: (json['testedAt'] as num?)?.toInt() ?? 0,
      country: (json['country'] as String?) ?? '',
      cloudflare: json['cloudflare'] == true,
    );
  }

  Map<String, dynamic> toJson() => {
    if (country.isNotEmpty) 'country': country,
    if (cloudflare) 'cloudflare': true,
    'index': index,
    'label': label,
    'hop': hop.toJson(),
    'hopDelayMs': hopDelayMs,
    'chainDelayMs': chainDelayMs,
    'speedBytesPerSec': speedBytesPerSec,
    'testedAt': testedAt,
  };
}

class ExportResult {
  const ExportResult({
    required this.remark,
    this.shareUri = '',
    required this.xrayJson,
    this.note = '',
  });

  final String remark;
  final String shareUri;
  final String xrayJson;
  final String note;

  factory ExportResult.fromJson(Map<String, dynamic> json) {
    return ExportResult(
      remark: (json['remark'] as String?) ?? '',
      shareUri: (json['shareUri'] as String?) ?? '',
      xrayJson: (json['xrayJson'] as String?) ?? '',
      note: (json['note'] as String?) ?? '',
    );
  }
}

class TorScanProgress {
  const TorScanProgress(this.phase, this.attempt, this.limit, this.direct, this.best);

  final String phase;
  final int attempt;
  final int limit;
  final int direct;
  final int best;

  factory TorScanProgress.fromJson(Map<String, dynamic> json) => TorScanProgress(
    json['phase'] as String,
    json['attempt'] as int,
    json['limit'] as int,
    json['direct'] as int,
    json['best'] as int,
  );

  String get label => switch (phase) {
    'baseline' => 'Testing direct speed',
    'bootstrap' => 'Starting Tor $attempt/$limit',
    'selected' => 'Best Tor speed ${formatBandwidth(best)}',
    _ => '${torMethodLabel(phase)} $attempt/$limit${best > 0 ? "   Best ${formatBandwidth(best)}" : ""}',
  };
}

class DirectSpeedStatus {
  const DirectSpeedStatus({
    this.running = false,
    this.speedBytesPerSec = 0,
    this.testedAt = 0,
    this.error = '',
  });

  final bool running;
  final int speedBytesPerSec;
  final int testedAt;
  final String error;

  factory DirectSpeedStatus.fromJson(Map<String, dynamic> json) {
    return DirectSpeedStatus(
      running: (json['running'] as bool?) ?? false,
      speedBytesPerSec: (json['speedBytesPerSec'] as num?)?.toInt() ?? 0,
      testedAt: (json['testedAt'] as num?)?.toInt() ?? 0,
      error: (json['error'] as String?) ?? '',
    );
  }
}

class ScanProgress {
  const ScanProgress({
    this.phase = 'idle',
    this.message = '',
    this.error = '',
    this.totalRaw = 0,
    this.totalParsed = 0,
    this.totalUnique = 0,
    this.tcpChecked = 0,
    this.tcpAlive = 0,
    this.pingChecked = 0,
    this.pingHealthy = 0,
    this.chainChecked = 0,
    this.chainHealthy = 0,
    this.speedChecked = 0,
    this.speedHealthy = 0,
    this.speedTotal = 0,
    this.directSpeedBytesPerSec = 0,
    this.elapsedMs = 0,
    this.running = false,
    this.mainConfigRemark = 'PL4 - Cloudflare',
  });

  final String phase;
  final String message;
  final String error;
  final int totalRaw;
  final int totalParsed;
  final int totalUnique;
  final int tcpChecked;
  final int tcpAlive;
  final int pingChecked;
  final int pingHealthy;
  final int chainChecked;
  final int chainHealthy;
  final int speedChecked;
  final int speedHealthy;
  final int speedTotal;
  final int directSpeedBytesPerSec;
  final int elapsedMs;
  final bool running;
  final String mainConfigRemark;

  ScanProgress withRemark(String mainConfigRemark) => ScanProgress(
    phase: phase,
    message: message,
    error: error,
    totalRaw: totalRaw,
    totalParsed: totalParsed,
    totalUnique: totalUnique,
    tcpChecked: tcpChecked,
    tcpAlive: tcpAlive,
    pingChecked: pingChecked,
    pingHealthy: pingHealthy,
    chainChecked: chainChecked,
    chainHealthy: chainHealthy,
    speedChecked: speedChecked,
    speedHealthy: speedHealthy,
    directSpeedBytesPerSec: directSpeedBytesPerSec,
    elapsedMs: elapsedMs,
    running: running,
    mainConfigRemark: mainConfigRemark,
  );

  /// True once the bridge TCP pre-filter pass has checked every unique config.
  bool get pastTcpPrefilter => totalUnique > 0 && tcpChecked >= totalUnique;

  /// Progress count for the active stage of the current scan.
  int get testedCount {
    if (tcpChecked > 0) {
      if (!pastTcpPrefilter) return tcpChecked;
      if (phase == 'real_ping' && tcpAlive > 0) return pingChecked;
      if (phase == 'chain_test' && pingHealthy > 0) return chainChecked;
      if (phase == 'speed_test') {
        if (chainHealthy > 0) return speedChecked;
        if (pingHealthy > 0) return chainChecked;
      }
      return tcpChecked;
    }
    if (phase == 'speed_test' && pingHealthy > 0) return speedChecked;
    return pingChecked;
  }

  /// Total items for the active stage corresponding to [testedCount].
  int get testedTotal {
    if (tcpChecked > 0) {
      if (!pastTcpPrefilter) return totalUnique;
      if (phase == 'real_ping' && tcpAlive > 0) return tcpAlive;
      if (phase == 'chain_test' && pingHealthy > 0) return pingHealthy;
      if (phase == 'speed_test') {
        if (chainHealthy > 0) return speedTotal > 0 ? speedTotal : chainHealthy;
        if (pingHealthy > 0) return pingHealthy;
      }
      return totalUnique;
    }
    if (phase == 'speed_test' && pingHealthy > 0) return pingHealthy;
    return totalUnique;
  }

  factory ScanProgress.fromJson(Map<String, dynamic> json) {
    return ScanProgress(
      phase: (json['phase'] as String?) ?? 'idle',
      message: (json['message'] as String?) ?? '',
      error: (json['error'] as String?) ?? '',
      totalRaw: (json['totalRaw'] as num?)?.toInt() ?? 0,
      totalParsed: (json['totalParsed'] as num?)?.toInt() ?? 0,
      totalUnique: (json['totalUnique'] as num?)?.toInt() ?? 0,
      tcpChecked: (json['tcpChecked'] as num?)?.toInt() ?? 0,
      tcpAlive: (json['tcpAlive'] as num?)?.toInt() ?? 0,
      pingChecked: (json['pingChecked'] as num?)?.toInt() ?? 0,
      pingHealthy: (json['pingHealthy'] as num?)?.toInt() ?? 0,
      chainChecked: (json['chainChecked'] as num?)?.toInt() ?? 0,
      chainHealthy: (json['chainHealthy'] as num?)?.toInt() ?? 0,
      speedChecked: (json['speedChecked'] as num?)?.toInt() ?? 0,
      speedHealthy: (json['speedHealthy'] as num?)?.toInt() ?? 0,
      speedTotal: (json['speedTotal'] as num?)?.toInt() ?? 0,
      directSpeedBytesPerSec:
          (json['directSpeedBytesPerSec'] as num?)?.toInt() ?? 0,
      elapsedMs: (json['elapsedMs'] as num?)?.toInt() ?? 0,
      running: (json['running'] as bool?) ?? false,
      mainConfigRemark:
          (json['mainConfigRemark'] as String?) ?? 'PL4 - Cloudflare',
    );
  }
}

/// The Psiphon server a connection runs over. [ip] is empty until it is known.
class PsiphonRoute {
  const PsiphonRoute(
    this.transport,
    this.ip, {
    this.country = '',
    this.cloudflare = false,
  });

  final String transport;
  final String ip;

  /// Two letters: where [ip] leads.
  final String country;

  /// Whether [ip] is one of Cloudflare's.
  final bool cloudflare;

  RouteServer get server => RouteServer(
    country: country,
    cloudflare: cloudflare,
    address: ip,
    details: [
      if (transport.isNotEmpty)
        transport.startsWith('FRONTED') ? 'Through a CDN' : 'Direct',
    ],
  );
}

class EngineStatus {
  final ProxyChainItem? torResult;
  final WarpRoute? warpRoute;
  final PsiphonRoute? psiphonRoute;

  /// The VPN Gate server in use.
  final VpnGateRelay? vpnGateRelay;

  const EngineStatus({
    this.torResult,
    this.warpRoute,
    this.psiphonRoute,
    this.vpnGateRelay,
    this.connected = false,
    this.connectedAtMs = 0,
    this.connecting = false,
    this.mode = TunnelMode.tun,
    this.activeChainId = '',
    this.activeLabel = '',
    this.activeHopAddr = '',
    this.socksPort = 2020,
    this.httpPort = 2020,
    this.allowLan = true,
    this.dnsThroughProxy = false,
    this.killSwitchActive = false,
    this.killSwitchLocked = false,
    this.selectedAppsOnly = false,
    this.isElevated = false,
    this.platform = '',
    this.uplinkBytes = 0,
    this.downlinkBytes = 0,
    this.uplinkBytesPerSec = 0,
    this.downlinkBytesPerSec = 0,
    this.trouble = RouteTrouble.none,
    this.error = '',
  });

  final bool connected;
  final int connectedAtMs;
  final bool connecting;
  final TunnelMode mode;
  final String activeChainId;
  final String activeLabel;
  final String activeHopAddr;
  final int socksPort;
  final int httpPort;
  final bool allowLan;
  final bool dnsThroughProxy;
  final bool killSwitchActive;
  final bool killSwitchLocked;

  /// The lock holds back the selected apps, and the others are still online.
  final bool selectedAppsOnly;
  final bool isElevated;
  final String platform;
  final int uplinkBytes;
  final int downlinkBytes;
  final int uplinkBytesPerSec;
  final int downlinkBytesPerSec;

  final RouteTrouble trouble;
  final String error;

  factory EngineStatus.fromJson(Map<String, dynamic> json) {
    return EngineStatus(
      torResult: json['torResult'] is Map<String, dynamic>
          ? ProxyChainItem.torResult(json['torResult'] as Map<String, dynamic>)
          : null,
      warpRoute: switch (json['warpRoute']) {
        final Map<String, dynamic> r => WarpRoute(
          r['variant'] as String? ?? '',
          r['endpoint'] as String? ?? '',
          country: r['country'] as String? ?? '',
        ),
        _ => null,
      },
      psiphonRoute: switch (json['psiphonRoute']) {
        final Map<String, dynamic> r => PsiphonRoute(
          r['transport'] as String? ?? '',
          r['ip'] as String? ?? '',
          country: r['country'] as String? ?? '',
          cloudflare: r['cloudflare'] == true,
        ),
        _ => null,
      },
      vpnGateRelay: VpnGateRelay.parse(json['vpnGateRelay']),
      connected: (json['connected'] as bool?) ?? false,
      connectedAtMs: (json['connectedAtMs'] as num?)?.toInt() ?? 0,
      connecting: (json['connecting'] as bool?) ?? false,
      mode: TunnelMode.fromWire(json['mode'] as String?),
      activeChainId: (json['activeChainId'] as String?) ?? '',
      activeLabel: (json['activeLabel'] as String?) ?? '',
      activeHopAddr: (json['activeHopAddr'] as String?) ?? '',
      socksPort: (json['socksPort'] as num?)?.toInt() ?? 2020,
      httpPort: (json['httpPort'] as num?)?.toInt() ?? 2020,
      allowLan: (json['allowLan'] as bool?) ?? true,
      dnsThroughProxy: (json['dnsThroughProxy'] as bool?) ?? false,
      killSwitchActive: (json['killSwitchActive'] as bool?) ?? false,
      killSwitchLocked: (json['killSwitchLocked'] as bool?) ?? false,
      selectedAppsOnly: (json['selectedAppsOnly'] as bool?) ?? false,
      isElevated: (json['isElevated'] as bool?) ?? false,
      platform: (json['platform'] as String?) ?? '',
      uplinkBytes: (json['uplinkBytes'] as num?)?.toInt() ?? 0,
      downlinkBytes: (json['downlinkBytes'] as num?)?.toInt() ?? 0,
      uplinkBytesPerSec: (json['uplinkBytesPerSec'] as num?)?.toInt() ?? 0,
      downlinkBytesPerSec: (json['downlinkBytesPerSec'] as num?)?.toInt() ?? 0,
      trouble: RouteTrouble.values.asNameMap()[json['trouble']] ??
          RouteTrouble.none,
      error: (json['error'] as String?) ?? '',
    );
  }
}

class PortProcess {
  const PortProcess({
    required this.pid,
    required this.name,
    this.exePath = '',
    this.protocol = '',
    this.localAddr = '',
    this.protected = false,
    this.self = false,
  });

  final int pid;
  final String name;
  final String exePath;
  final String protocol;
  final String localAddr;
  final bool protected;
  final bool self;

  String get displayLabel => name.isNotEmpty ? '$name (PID $pid)' : 'PID $pid';

  factory PortProcess.fromJson(Map<String, dynamic> json) {
    return PortProcess(
      pid: (json['pid'] as num?)?.toInt() ?? 0,
      name: (json['name'] as String?) ?? '',
      exePath: (json['exePath'] as String?) ?? '',
      protocol: (json['protocol'] as String?) ?? '',
      localAddr: (json['localAddr'] as String?) ?? '',
      protected: (json['protected'] as bool?) ?? false,
      self: (json['self'] as bool?) ?? false,
    );
  }
}

class PortFreeResult {
  const PortFreeResult({
    required this.port,
    this.processes = const [],
    this.killed = const [],
    this.accessDenied = const [],
    this.blocked = const [],
    this.portFree = false,
    this.error = '',
  });

  final int port;
  final List<PortProcess> processes;
  final List<PortProcess> killed;
  final List<PortProcess> accessDenied;
  final List<PortProcess> blocked;
  final bool portFree;
  final String error;

  factory PortFreeResult.fromJson(Map<String, dynamic> json) {
    List<PortProcess> parseList(String key) {
      final raw = json[key] as List<dynamic>?;
      if (raw == null) return const [];
      return raw
          .whereType<Map<String, dynamic>>()
          .map(PortProcess.fromJson)
          .toList();
    }

    return PortFreeResult(
      port: (json['port'] as num?)?.toInt() ?? 0,
      processes: parseList('processes'),
      killed: parseList('killed'),
      accessDenied: parseList('accessDenied'),
      blocked: parseList('blocked'),
      portFree: (json['portFree'] as bool?) ?? false,
      error: (json['error'] as String?) ?? '',
    );
  }
}

/// Extracts the conflicting local port from a bind / port-in-use error message,
/// or returns `null` if [error] does not describe a local port bind failure.
int? extractPortConflict(String error) {
  final trimmed = error.trim();
  if (trimmed.isEmpty) return null;
  final lower = trimmed.toLowerCase();
  if (lower.contains('out of range')) return null;

  final bool looksLikeBindFailure =
      lower.contains('already in use') ||
      lower.contains('only one usage of each socket address') ||
      lower.contains('forbidden by its access permissions') ||
      lower.contains('failed to listen') ||
      (lower.contains('bind:') && lower.contains('permission denied'));
  if (!looksLikeBindFailure) return null;

  final patterns = <RegExp>[
    RegExp(r'\bport\s+(\d{1,5})\b', caseSensitive: false),
    RegExp(
      r'failed to listen\s+(?:tcp|udp)\s+on\s+(\d{1,5})\b',
      caseSensitive: false,
    ),
    RegExp(r':(\d{1,5})\s*(?::\s*bind:|>|\s|$)', caseSensitive: false),
  ];

  for (final re in patterns) {
    final m = re.firstMatch(trimmed);
    if (m != null) {
      final parsed = int.tryParse(m.group(1) ?? '');
      if (parsed != null && parsed >= 1 && parsed <= 65535) {
        return parsed;
      }
    }
  }
  return null;
}

int compareBridgesFastest(ProxyChainItem a, ProxyChainItem b) {
  if (a.failed != b.failed) return a.failed ? 1 : -1;
  if (a.speedBytesPerSec != b.speedBytesPerSec) {
    return b.speedBytesPerSec.compareTo(a.speedBytesPerSec);
  }
  return a.chainDelayMs.compareTo(b.chainDelayMs);
}

String formatBytes(int bytes) {
  if (bytes < 1024) return '$bytes B';
  if (bytes < 1024 * 1024) return '${(bytes / 1024).toStringAsFixed(1)} KB';
  if (bytes < 1024 * 1024 * 1024) {
    return '${(bytes / (1024 * 1024)).toStringAsFixed(2)} MB';
  }
  return '${(bytes / (1024 * 1024 * 1024)).toStringAsFixed(2)} GB';
}

String formatBandwidth(int bytesPerSec) {
  final safe = bytesPerSec < 0 ? 0 : bytesPerSec;
  return '${formatBytes(safe)}/s';
}

String formatRelativeTime(int timestampMs, {DateTime? now}) {
  if (timestampMs <= 0) return '';
  final current = now ?? DateTime.now();
  final then = DateTime.fromMillisecondsSinceEpoch(timestampMs);
  final diff = current.difference(then);
  if (diff.isNegative || diff.inSeconds < 60) {
    return 'Just now';
  }
  if (diff.inMinutes < 60) {
    final m = diff.inMinutes;
    return m == 1 ? '1 minute ago' : '$m minutes ago';
  }
  if (diff.inHours < 24) {
    final h = diff.inHours;
    return h == 1 ? '1 hour ago' : '$h hours ago';
  }
  final d = diff.inDays;
  return d == 1 ? '1 day ago' : '$d days ago';
}

String? formatScannedRelativeLabel(
  int explicitScannedAtMs, [
  Iterable<ProxyChainItem> items = const [],
  DateTime? now,
]) {
  int ts = explicitScannedAtMs;
  if (ts <= 0) {
    for (final item in items) {
      if (item.testedAt > ts) ts = item.testedAt;
    }
  }
  if (ts <= 0) return null;
  final rel = formatRelativeTime(ts, now: now);
  if (rel.isEmpty) return null;
  return rel == 'Just now' ? 'Scanned just now' : 'Scanned $rel';
}

enum RoutingAction {
  proxy('proxy', 'Proxy', 'Send through proxy'),
  direct('direct', 'Direct', 'Bypass proxy'),
  block('block', 'Block', 'Drop connection');

  const RoutingAction(this.wireValue, this.label, this.subtitle);
  final String wireValue;
  final String label;
  final String subtitle;

  static RoutingAction fromWire(String? value) {
    return switch (value?.toLowerCase().trim()) {
      'direct' => RoutingAction.direct,
      'block' => RoutingAction.block,
      _ => RoutingAction.proxy,
    };
  }
}

int _nextRoutingRuleSeq = 0;

class RoutingRule {
  const RoutingRule({
    required this.id,
    required this.name,
    this.enabled = true,
    this.action = RoutingAction.proxy,
    this.domains = const [],
    this.ips = const [],
    this.processes = const [],
    this.ports = '',
    this.network = '',
    this.protocols = const [],
    this.systemPreset = false,
  });

  final String id;
  final String name;
  final bool enabled;
  final RoutingAction action;
  final List<String> domains;
  final List<String> ips;
  final List<String> processes;
  final String ports;
  final String network;
  final List<String> protocols;
  final bool systemPreset;

  /// Built-in `"iran"` rule can be toggled on/off but cannot be edited or deleted.
  bool get isLockedBuiltin => id == kDefaultIranRuleId;

  bool get hasProcessRule => processes.isNotEmpty;

  static String newId() =>
      'rule-${DateTime.now().microsecondsSinceEpoch}-${_nextRoutingRuleSeq++}';

  /// What the user has to correct in this rule, or null. xray refuses the
  /// whole config over one bad port or IP.
  String? get problem {
    if (normalizeRulePorts(ports) == null) {
      return 'Port "${ports.trim()}" is not valid. '
          'Use numbers like 443, 80,443 or 1000-2000.';
    }
    for (final ip in ips) {
      if (!isValidRuleIp(ip)) {
        return '"$ip" is not an IP address. '
            'Use one like 1.1.1.1, 10.20.0.0/16 or geoip:ir.';
      }
    }
    return null;
  }

  String get summary {
    final parts = <String>[];
    if (processes.isNotEmpty) {
      parts.add('App: ${processes.join(', ')}');
    }
    if (domains.isNotEmpty) {
      parts.add(
        'Domain: ${domains.take(2).join(', ')}${domains.length > 2 ? ' +${domains.length - 2}' : ''}',
      );
    }
    if (ips.isNotEmpty) {
      parts.add(
        'IP: ${ips.take(2).join(', ')}${ips.length > 2 ? ' +${ips.length - 2}' : ''}',
      );
    }
    if (ports.trim().isNotEmpty) {
      parts.add('Port: ${ports.trim()}');
    }
    if (network.trim().isNotEmpty) {
      parts.add(network.trim().toUpperCase());
    }
    if (protocols.isNotEmpty) {
      parts.add(protocols.join(', '));
    }
    return parts.isEmpty ? 'Empty rule' : parts.join(' · ');
  }

  RoutingRule copyWith({
    String? id,
    String? name,
    bool? enabled,
    RoutingAction? action,
    List<String>? domains,
    List<String>? ips,
    List<String>? processes,
    String? ports,
    String? network,
    List<String>? protocols,
    bool? systemPreset,
  }) {
    return RoutingRule(
      id: id ?? this.id,
      name: name ?? this.name,
      enabled: enabled ?? this.enabled,
      action: action ?? this.action,
      domains: domains ?? this.domains,
      ips: ips ?? this.ips,
      processes: processes ?? this.processes,
      ports: ports ?? this.ports,
      network: network ?? this.network,
      protocols: protocols ?? this.protocols,
      systemPreset: systemPreset ?? this.systemPreset,
    );
  }

  factory RoutingRule.fromJson(Map<String, dynamic> json) {
    List<String> strList(dynamic raw) {
      if (raw is! List) return const [];
      return raw
          .map((e) => e.toString().trim())
          .where((e) => e.isNotEmpty)
          .toList();
    }

    final domains = strList(json['domains'] ?? json['domain']);
    final ips = strList(json['ips'] ?? json['ip']);
    final processes = strList(json['processes'] ?? json['process']);
    final protocols = strList(json['protocols'] ?? json['protocol']);

    final rawId = '${json['id'] ?? ''}'.trim();
    return RoutingRule(
      id: rawId.isNotEmpty ? rawId : newId(),
      name: (json['name'] as String?) ?? (json['remarks'] as String?) ?? 'Rule',
      enabled: (json['enabled'] as bool?) ?? true,
      action: RoutingAction.fromWire(
        (json['action'] as String?) ?? (json['outboundTag'] as String?),
      ),
      domains: domains,
      ips: ips,
      processes: processes,
      ports: '${json['ports'] ?? json['port'] ?? ''}',
      network: (json['network'] as String?) ?? '',
      protocols: protocols,
      systemPreset: (json['systemPreset'] as bool?) ?? false,
    );
  }

  Map<String, dynamic> toJson() => {
    'id': id,
    'name': name,
    'enabled': enabled,
    'action': action.wireValue,
    if (domains.isNotEmpty) 'domains': domains,
    if (ips.isNotEmpty) 'ips': ips,
    if (processes.isNotEmpty) 'processes': processes,
    if (ports.trim().isNotEmpty) 'ports': ports.trim(),
    if (network.trim().isNotEmpty) 'network': network.trim(),
    if (protocols.isNotEmpty) 'protocols': protocols,
    if (systemPreset) 'systemPreset': true,
  };

  Map<String, dynamic> toV2rayNJson() => {
    'remarks': name,
    'enabled': enabled,
    'outboundTag': action.wireValue,
    if (domains.isNotEmpty) 'domain': domains,
    if (ips.isNotEmpty) 'ip': ips,
    if (processes.isNotEmpty) 'process': processes,
    if (ports.trim().isNotEmpty) 'port': ports.trim(),
    if (network.trim().isNotEmpty) 'network': network.trim(),
    if (protocols.isNotEmpty) 'protocol': protocols,
  };
}

class RoutingConfig {
  const RoutingConfig({
    this.presetId = 'custom',
    this.domainStrategy = 'IPIfNonMatch',
    this.finalAction = RoutingAction.proxy,
    this.rules = const [],
    this.directDns = '',
  });

  final String presetId;
  final String domainStrategy;
  final RoutingAction finalAction;
  final List<RoutingRule> rules;

  /// Resolver for the domains of direct rules, reached without the tunnel.
  /// Empty uses the system's DNS, an IP uses that server, and 'off' sends
  /// those lookups through the tunnel.
  final String directDns;

  bool get hasEnabledProcessRules =>
      rules.any((r) => r.enabled && r.processes.isNotEmpty);

  int get enabledRuleCount => rules.where((r) => r.enabled).length;

  static RoutingConfig defaultIranDirect() => kDefaultIranDirectRouting;

  // Keep the shortcut out of editable rules, exports and saved defaults.
  RoutingConfig forMode(TunnelMode mode, List<String> apps) {
    if (mode != TunnelMode.selectedApps) return this;
    return copyWith(
      finalAction: RoutingAction.direct,
      rules: [
        ...rules,
        if (apps.isNotEmpty)
          RoutingRule(
            id: 'selected-apps',
            name: 'Selected apps',
            processes: apps,
          ),
      ],
    );
  }

  RoutingConfig copyWith({
    String? presetId,
    String? domainStrategy,
    RoutingAction? finalAction,
    List<RoutingRule>? rules,
    String? directDns,
  }) {
    return RoutingConfig(
      presetId: presetId ?? this.presetId,
      domainStrategy: domainStrategy ?? this.domainStrategy,
      finalAction: finalAction ?? this.finalAction,
      rules: rules ?? this.rules,
      directDns: directDns ?? this.directDns,
    );
  }

  factory RoutingConfig.fromJson(Map<String, dynamic> json) {
    final rawRules = json['rules'];
    var parsedRules = rawRules is List
        ? rawRules
              .whereType<Map<String, dynamic>>()
              .map(RoutingRule.fromJson)
              .toList()
        : <RoutingRule>[];
    parsedRules = _migrateLegacyPresetRules(parsedRules);
    if (!parsedRules.any((r) => r.id == kDefaultIranRuleId)) {
      parsedRules = [
        ...parsedRules,
        kDefaultIranRule.copyWith(enabled: rawRules is! List),
      ];
    }
    final rawPresetId = (json['presetId'] as String?) ?? 'custom';
    final normalizedPresetId =
        rawPresetId == 'iran_direct' || rawPresetId.isEmpty
        ? 'custom'
        : rawPresetId;
    final finalRaw = RoutingAction.fromWire(json['finalAction'] as String?);
    return RoutingConfig(
      presetId: normalizedPresetId,
      domainStrategy: (json['domainStrategy'] as String?) ?? 'IPIfNonMatch',
      finalAction: finalRaw == RoutingAction.block
          ? RoutingAction.proxy
          : finalRaw,
      rules: parsedRules,
      directDns: ((json['directDns'] as String?) ?? '').trim(),
    );
  }

  /// Migrates v1 preset rules persisted in older state.json files
  /// (`preset-block-ads`, split `preset-iran-domains` / `preset-iran-ips`)
  /// into the single unified `"iran"` rule while preserving user-added rules.
  static List<RoutingRule> _migrateLegacyPresetRules(List<RoutingRule> rules) {
    final hasLegacyPreset = rules.any(
      (r) =>
          r.id == 'preset-block-ads' ||
          r.id == 'preset-iran-domains' ||
          r.id == 'preset-iran-ips',
    );
    if (!hasLegacyPreset) {
      return rules;
    }

    RoutingRule? oldIranDom;
    RoutingRule? oldIranIp;
    RoutingRule? existingUnifiedIran;
    for (final r in rules) {
      if (r.id == 'preset-iran-domains') oldIranDom = r;
      if (r.id == 'preset-iran-ips') oldIranIp = r;
      if (r.id == 'default-iran') existingUnifiedIran = r;
    }

    final merged = <RoutingRule>[];
    var insertedIran = existingUnifiedIran != null;
    for (final r in rules) {
      if (r.id == 'preset-block-ads') {
        continue;
      }
      if (r.id == 'preset-iran-domains' || r.id == 'preset-iran-ips') {
        if (!insertedIran) {
          insertedIran = true;
          merged.add(
            kDefaultIranRule.copyWith(
              enabled:
                  (oldIranDom?.enabled ?? false) ||
                  (oldIranIp?.enabled ?? false),
            ),
          );
        }
        continue;
      }
      merged.add(r);
    }
    return merged;
  }

  Map<String, dynamic> toJson() => {
    'presetId': presetId,
    'domainStrategy': domainStrategy,
    'finalAction': finalAction == RoutingAction.direct ? 'direct' : 'proxy',
    'rules': rules.map((r) => r.toJson()).toList(),
    if (directDns.isNotEmpty) 'directDns': directDns,
  };
}

/// Whether [value] is acceptable for [RoutingConfig.directDns]: empty,
/// 'system', 'off', or an IP address.
bool isValidDirectDns(String value) {
  final v = value.trim().toLowerCase();
  if (v.isEmpty || v == 'system' || v == 'off') return true;
  return InternetAddress.tryParse(v) != null;
}

/// [value] the way xray reads it ("80,443,1000-2000"), or null when a part is
/// not a port or a range.
String? normalizeRulePorts(String value) {
  final parts = <String>[];
  for (final part in value.split(',')) {
    if (part.trim().isEmpty) continue;
    final ends = part.split('-').map((e) => e.trim()).toList();
    if (ends.length > 2 || !ends.every(RegExp(r'^\d{1,5}$').hasMatch)) {
      return null;
    }
    final ports = ends.map(int.parse).toList();
    if (ports.last > 65535 || ports.first > ports.last) return null;
    parts.add(ports.join('-'));
  }
  return parts.join(',');
}

/// Whether [value] can stand in [RoutingRule.ips]: an address, a range like
/// 10.0.0.0/8, a geo entry, or a `#` comment, which the core skips.
bool isValidRuleIp(String value) {
  final v = value.trim();
  if (v.isEmpty || v.startsWith('#')) return true;
  if (v.startsWith('geoip:')) return RegExp(r'^geoip:!?[^\s!]+$').hasMatch(v);
  if (v.startsWith('ext:') || v.startsWith('ext-ip:')) {
    return RegExp(r'^ext(-ip)?:[^:]+:[^:]+$').hasMatch(v);
  }
  final slash = v.indexOf('/');
  final host = slash < 0 ? v : v.substring(0, slash);
  final address = host.contains('%') ? null : InternetAddress.tryParse(host);
  if (address == null) return false;
  final isV4 = address.type == InternetAddressType.IPv4;
  // Go refuses leading zeros in IPv4 parts, some systems accept them.
  if (isV4 && address.rawAddress.join('.') != host) return false;
  if (slash < 0) return true;
  final mask = v.substring(slash + 1);
  return RegExp(r'^\d{1,3}$').hasMatch(mask) &&
      int.parse(mask) <= (isV4 ? 32 : 128);
}

class GeoSourceOption {
  const GeoSourceOption({
    required this.id,
    required this.name,
    required this.description,
    this.urlTemplate = '',
  });

  final String id;
  final String name;
  final String description;
  final String urlTemplate;

  factory GeoSourceOption.fromJson(Map<String, dynamic> json) {
    return GeoSourceOption(
      id: (json['id'] as String?) ?? '',
      name: (json['name'] as String?) ?? '',
      description: (json['description'] as String?) ?? '',
      urlTemplate: (json['urlTemplate'] as String?) ?? '',
    );
  }
}

class GeoDataConfig {
  const GeoDataConfig({
    this.providerId = 'chocolate4u',
    this.customUrl = '',
    this.autoUpdateHours = 24,
  });

  final String providerId;
  final String customUrl;
  final int autoUpdateHours;

  GeoDataConfig copyWith({
    String? providerId,
    String? customUrl,
    int? autoUpdateHours,
  }) {
    return GeoDataConfig(
      providerId: providerId ?? this.providerId,
      customUrl: customUrl ?? this.customUrl,
      autoUpdateHours: autoUpdateHours ?? this.autoUpdateHours,
    );
  }

  factory GeoDataConfig.fromJson(Map<String, dynamic> json) {
    final hours = (json['autoUpdateHours'] as num?)?.toInt();
    final rawPid = ((json['providerId'] as String?) ?? 'chocolate4u').trim();
    return GeoDataConfig(
      providerId: rawPid.isEmpty ? 'chocolate4u' : rawPid,
      customUrl: (json['customUrl'] as String?) ?? '',
      autoUpdateHours: (hours != null && hours >= 0) ? hours : 24,
    );
  }

  Map<String, dynamic> toJson() => {
    'providerId': providerId,
    'customUrl': customUrl,
    'autoUpdateHours': autoUpdateHours,
  };
}

class GeoDataStatus {
  const GeoDataStatus({
    this.providerId = 'chocolate4u',
    this.customUrl = '',
    this.autoUpdateHours = 24,
    this.dataDir = '',
    this.hasGeoip = false,
    this.hasGeosite = false,
    this.geoipSize = 0,
    this.geositeSize = 0,
    this.isSeededLite = true,
    this.lastUpdatedAt = 0,
    this.updating = false,
    this.lastError = '',
    this.geoipCodes = const [],
    this.geositeCodes = const [],
    this.providers = const [],
  });

  final String providerId;
  final String customUrl;
  final int autoUpdateHours;
  final String dataDir;
  final bool hasGeoip;
  final bool hasGeosite;
  final int geoipSize;
  final int geositeSize;
  final bool isSeededLite;
  final int lastUpdatedAt;
  final bool updating;
  final String lastError;
  final List<String> geoipCodes;
  final List<String> geositeCodes;
  final List<GeoSourceOption> providers;

  factory GeoDataStatus.fromJson(Map<String, dynamic> json) {
    List<String> strList(dynamic raw) {
      if (raw is! List) return const [];
      return raw.map((e) => e.toString()).toList();
    }

    final rawProviders = json['providers'];
    final parsedProviders = rawProviders is List
        ? rawProviders
              .whereType<Map<String, dynamic>>()
              .map(GeoSourceOption.fromJson)
              .toList()
        : <GeoSourceOption>[];

    return GeoDataStatus(
      providerId: (json['providerId'] as String?) ?? 'chocolate4u',
      customUrl: (json['customUrl'] as String?) ?? '',
      autoUpdateHours: (json['autoUpdateHours'] as num?)?.toInt() ?? 24,
      dataDir: (json['dataDir'] as String?) ?? '',
      hasGeoip: (json['hasGeoip'] as bool?) ?? false,
      hasGeosite: (json['hasGeosite'] as bool?) ?? false,
      geoipSize: (json['geoipSize'] as num?)?.toInt() ?? 0,
      geositeSize: (json['geositeSize'] as num?)?.toInt() ?? 0,
      isSeededLite: (json['isSeededLite'] as bool?) ?? true,
      lastUpdatedAt: (json['lastUpdatedAt'] as num?)?.toInt() ?? 0,
      updating: (json['updating'] as bool?) ?? false,
      lastError: (json['lastError'] as String?) ?? '',
      geoipCodes: strList(json['geoipCodes']),
      geositeCodes: strList(json['geositeCodes']),
      providers: parsedProviders,
    );
  }
}

class RunningProcess {
  const RunningProcess({
    required this.name,
    this.label = '',
    this.exePath = '',
    this.icon = '',
    this.count = 1,
    this.group = '',
    this.helpers = const [],
  });

  final String name;
  final String label;
  final String exePath;

  /// Where the icon is, when it is not in the program.
  final String icon;

  /// How many of it run. A closed app has 0.
  final int count;

  /// 'open', 'recent', 'system', 'background', or empty for the rest.
  final String group;

  String get shownName => label.isEmpty ? name : label;

  /// Programs with other names that selecting this one covers too.
  final List<RunningProcess> helpers;

  factory RunningProcess.fromJson(Map<String, dynamic> json) {
    return RunningProcess(
      name: (json['name'] as String?) ?? '',
      label: (json['label'] as String?) ?? '',
      exePath: (json['exePath'] as String?) ?? '',
      icon: (json['icon'] as String?) ?? '',
      count: (json['count'] as num?)?.toInt() ?? 1,
      group: (json['group'] as String?) ?? '',
      helpers: [
        for (final helper in (json['helpers'] as List?) ?? const [])
          if (helper is Map<String, dynamic>) RunningProcess.fromJson(helper),
      ],
    );
  }
}

const String kDefaultIranRuleId = 'default-iran';

const RoutingRule kDefaultIranRule = RoutingRule(
  id: kDefaultIranRuleId,
  name: 'iran',
  enabled: true,
  action: RoutingAction.direct,
  domains: ['geosite:ir'],
  ips: ['geoip:ir'],
);

const RoutingConfig kDefaultIranDirectRouting = RoutingConfig(
  presetId: 'custom',
  domainStrategy: 'IPIfNonMatch',
  finalAction: RoutingAction.proxy,
  rules: [kDefaultIranRule],
);
