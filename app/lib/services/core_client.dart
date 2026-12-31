import 'dart:async';
import 'dart:convert';
import 'dart:io';

import '../models/models.dart';
import 'activation.dart';

class CoreApiException implements Exception {
  const CoreApiException(this.message);
  final String message;

  /// The core kept the running Android VPN because the change needs a new one.
  bool get needsNewVpn => message.contains('needs a new VPN interface');

  @override
  String toString() => message;
}

class DaemonEndpoint {
  const DaemonEndpoint({required this.port, required this.token});
  final int port;
  final String token;
}

/// What Windows Firewall refuses to chori.
class FirewallState {
  const FirewallState({this.incoming = false, this.outgoing = false});

  factory FirewallState.fromJson(Map<String, dynamic> json) => FirewallState(
    incoming: json['in'] == true,
    outgoing: json['out'] == true,
  );

  /// chori-core was not accepted in the popup Windows shows.
  final bool incoming;

  /// A rule stops connections to the internet.
  final bool outgoing;

  bool get blocked => incoming || outgoing;

  /// Only sharing takes incoming connections. The VPN works without them.
  FirewallState when({required bool sharing}) =>
      FirewallState(incoming: incoming && sharing, outgoing: outgoing);
}

/// An error of a [CoreClient] request holds its address, with the token.
String withoutToken(String error) =>
    error.replaceAll(RegExp(r'token=\w+'), 'token=...');

class CoreClient {
  CoreClient(this.endpoint)
    : _http = HttpClient()..connectionTimeout = const Duration(seconds: 5);

  DaemonEndpoint endpoint;
  final HttpClient _http;
  HttpClient? _sseHttp;
  StreamSubscription<String>? _sseSub;
  Timer? _sseReconnectTimer;
  bool _disposed = false;
  bool _listening = false;
  bool _paused = false;
  int _sseRetryAttempt = 0;
  Future<void> Function()? _openEvents;

  /// Restarts the core on purpose with [start], without an event stream error.
  Future<void> restartCore(Future<DaemonEndpoint> Function() start) async {
    var next = endpoint;
    _paused = true;
    try {
      await _closeEvents();
      next = await start();
    } finally {
      moveTo(next);
    }
  }

  /// Points this client, and its event stream, at a restarted core.
  void moveTo(DaemonEndpoint next) {
    endpoint = next;
    _paused = false;
    _sseReconnectTimer?.cancel();
    _sseRetryAttempt = 0;
    if (_listening) unawaited(_openEvents?.call());
  }

  Uri _uri(String path, [Map<String, String>? query]) {
    return Uri(
      scheme: 'http',
      host: '127.0.0.1',
      port: endpoint.port,
      path: path,
      queryParameters: query,
    );
  }

  Future<Map<String, dynamic>> _request(
    String method,
    String path, {
    Map<String, dynamic>? body,
    Map<String, String>? query,
    Duration timeout = const Duration(seconds: 15),
  }) async {
    Future<Map<String, dynamic>> exec() async {
      final req = await _http.openUrl(method, _uri(path, query));
      req.headers.set('Authorization', 'Bearer ${endpoint.token}');
      req.headers.set('Content-Type', 'application/json; charset=utf-8');
      if (body != null) {
        final bytes = utf8.encode(jsonEncode(body));
        req.contentLength = bytes.length;
        req.add(bytes);
      }
      final resp = await req.close();
      final raw = await resp.transform(utf8.decoder).join();
      final decoded = raw.isNotEmpty
          ? (jsonDecode(raw) as Map<String, dynamic>)
          : <String, dynamic>{};
      if (resp.statusCode >= 400) {
        throw CoreApiException(
          (decoded['error'] as String?) ?? 'HTTP ${resp.statusCode}',
        );
      }
      return decoded;
    }

    return exec().timeout(
      timeout,
      onTimeout: () => throw const CoreApiException('Request timed out'),
    );
  }

  Future<EngineStatus> getStatus() async {
    final json = await _request('GET', '/api/status');
    return EngineStatus.fromJson(json);
  }

  Future<ConfigNode> parseMainConfig(String uri) async {
    final json = await _request('GET', '/api/main-config', query: {'uri': ActiveConfigs.resolve(uri)});
    return ConfigNode.fromJson(json);
  }

  Future<void> startScan({
    required String sourceUrl,
    required String mainConfigUri,
    String rawContent = '',
    String bootstrapProxy = '',
    int maxWorkingChains = 0,
    int pingWorkers = 8,
    int pingConcurrency = 0,
    int tcpConcurrency = 0,
    int chainConcurrency = 0,
    int speedWorkers = 1,
    int pingTimeoutMs = 0,
    int speedTimeoutMs = 0,
    int directSpeedBytesPerSec = 0,
    List<ProxyChainItem> items = const [],
  }) async {
    await _request(
      'POST',
      '/api/scan/start',
      body: {
        'sourceUrl': sourceUrl,
        'mainConfigUri': ActiveConfigs.resolve(mainConfigUri),
        if (rawContent.trim().isNotEmpty) 'rawContent': rawContent,
        if (bootstrapProxy.trim().isNotEmpty) 'bootstrapProxy': bootstrapProxy,
        if (maxWorkingChains > 0) 'maxWorkingChains': maxWorkingChains,
        if (pingWorkers > 0) 'pingWorkers': pingWorkers,
        if (pingConcurrency > 0) 'pingConcurrency': pingConcurrency,
        if (tcpConcurrency > 0) 'tcpConcurrency': tcpConcurrency,
        if (chainConcurrency > 0) 'chainConcurrency': chainConcurrency,
        if (speedWorkers > 0) 'speedWorkers': speedWorkers,
        if (pingTimeoutMs > 0) 'pingTimeoutMs': pingTimeoutMs,
        if (speedTimeoutMs > 0) 'speedTimeoutMs': speedTimeoutMs,
        if (directSpeedBytesPerSec > 0)
          'directSpeedBytesPerSec': directSpeedBytesPerSec,
        if (items.isNotEmpty) 'items': items.map((e) => e.toJson()).toList(),
      },
    );
  }

  Future<void> stopScan() async {
    await _request('POST', '/api/scan/stop');
  }

  Future<void> startCdnScan({
    int pingWorkers = 8,
    int speedWorkers = 1,
    int pingTimeoutMs = 0,
    int speedTimeoutMs = 0,
    List<ProxyChainItem> items = const [],
  }) async {
    await _request(
      'POST',
      '/api/cdn-scan/start',
      body: {
        'cloudflareUri': ActiveConfigs.resolve(kCloudflareMainConfigUri),
        'fastlyUri': ActiveConfigs.resolve(kFastlyMainConfigUri),
        'cloudflareAddresses':
            ActiveConfigs.current?.cloudflareAddresses ?? const <String>[],
        'fastlyAddresses':
            ActiveConfigs.current?.fastlyAddresses ?? const <String>[],
        if (pingWorkers > 0) 'pingWorkers': pingWorkers,
        if (speedWorkers > 0) 'speedWorkers': speedWorkers,
        if (pingTimeoutMs > 0) 'pingTimeoutMs': pingTimeoutMs,
        if (speedTimeoutMs > 0) 'speedTimeoutMs': speedTimeoutMs,
        if (items.isNotEmpty) 'items': items.map((e) => e.toJson()).toList(),
      },
    );
  }

  Future<void> stopCdnScan() async {
    await _request('POST', '/api/cdn-scan/stop');
  }

  Future<void> startFragmentScan({
    int pingWorkers = 1,
    int speedWorkers = 1,
    int pingTimeoutMs = 0,
    int speedTimeoutMs = 0,
    String layer = '',
    List<ProxyChainItem> items = const [],
  }) async {
    await _request(
      'POST',
      '/api/fragment-scan/start',
      body: {
        'cloudflareUri': ActiveConfigs.resolve(kCloudflareMainConfigUri),
        'addresses':
            ActiveConfigs.current?.cloudflareAddresses ?? const <String>[],
        if (pingWorkers > 0) 'pingWorkers': pingWorkers,
        if (speedWorkers > 0) 'speedWorkers': speedWorkers,
        if (pingTimeoutMs > 0) 'pingTimeoutMs': pingTimeoutMs,
        if (speedTimeoutMs > 0) 'speedTimeoutMs': speedTimeoutMs,
        if (layer.trim().isNotEmpty) 'layer': layer.trim(),
        if (items.isNotEmpty) 'items': items.map((e) => e.toJson()).toList(),
      },
    );
  }

  Future<void> stopFragmentScan() async {
    await _request('POST', '/api/fragment-scan/stop');
  }

  Future<void> startDirectSpeedTest({int speedTimeoutMs = 0}) async {
    await _request(
      'POST',
      '/api/speedtest/start',
      body: {if (speedTimeoutMs > 0) 'speedTimeoutMs': speedTimeoutMs},
    );
  }

  Future<void> stopDirectSpeedTest() async {
    await _request('POST', '/api/speedtest/stop');
  }

  Future<void> startSavedRetest({
    required List<ProxyChainItem> items,
    required String mainConfigUri,
    int pingWorkers = 8,
    int speedWorkers = 1,
    int pingTimeoutMs = 0,
    int speedTimeoutMs = 0,
  }) async {
    await _request(
      'POST',
      '/api/saved-retest/start',
      body: {
        'items': items.map((e) => e.toJson()).toList(),
        'mainConfigUri': ActiveConfigs.resolve(mainConfigUri),
        if (pingWorkers > 0) 'pingWorkers': pingWorkers,
        if (speedWorkers > 0) 'speedWorkers': speedWorkers,
        if (pingTimeoutMs > 0) 'pingTimeoutMs': pingTimeoutMs,
        if (speedTimeoutMs > 0) 'speedTimeoutMs': speedTimeoutMs,
      },
    );
  }

  Future<void> stopSavedRetest() async {
    await _request('POST', '/api/saved-retest/stop');
  }

  /// Tests [items] in their order until one carries traffic. Returns the ID of
  /// that one, or an empty ID, and the IDs of those that failed before it.
  Future<({String id, List<String> failed})> pickRoute({
    required List<ProxyChainItem> items,
    required String mainConfigUri,
  }) async {
    final json = await _request(
      'POST',
      '/api/routes/pick',
      timeout: const Duration(seconds: 90),
      body: {
        'items': items.map((e) => e.toJson()).toList(),
        'mainConfigUri': ActiveConfigs.resolve(mainConfigUri),
      },
    );
    return (
      id: json['id'] as String? ?? '',
      failed: ((json['failed'] as List?) ?? const []).cast<String>(),
    );
  }

  /// Drops routes from the scan results, so the core does not send them again.
  Future<void> forgetRoutes(List<String> ids) async {
    await _request('POST', '/api/routes/forget', body: {'ids': ids});
  }

  /// Where each of [addresses], IPs or host names, leads. Unknown ones are left
  /// out.
  Future<Map<String, Place>> placesOf(Iterable<String> addresses) async {
    final json = await _request(
      'POST',
      '/api/countries',
      timeout: const Duration(minutes: 1),
      body: {'addresses': addresses.toList()},
    );
    final countries = json['countries'] as Map<String, dynamic>;
    final cloudflare = (json['cloudflare'] as List?) ?? const [];
    return {
      for (final address in {...countries.keys, ...cloudflare.cast<String>()})
        address: Place(
          country: countries[address] as String? ?? '',
          cloudflare: cloudflare.contains(address),
        ),
    };
  }

  Future<ExportResult> exportRoute({
    required ProxyChainItem item,
    required String mainConfigUri,
    required bool direct,
    String dnsServer = '1.1.1.1',
  }) async {
    final json = await _request(
      'POST',
      '/api/export',
      body: {
        'label': item.label,
        'hop': item.hop.toJson(),
        'mainConfigUri': direct ? '' : ActiveConfigs.resolve(mainConfigUri),
        'direct': direct,
        'dnsServer': dnsServer,
      },
    );
    return ExportResult.fromJson(json);
  }

  /// The two-letter country this device is online in, asked outside any VPN.
  /// Empty when it is unknown.
  Future<String> homeCountry() async {
    final json = await _request(
      'GET',
      '/api/home-country',
      timeout: const Duration(seconds: 30),
    );
    return json['country'] as String? ?? '';
  }

  /// The address other devices on the local network reach this computer at.
  /// Empty without a network.
  Future<String> lanIp() async {
    return (await _request('GET', '/api/lan-ip'))['ip'] as String? ?? '';
  }

  Future<List<TorCircuit>> torCircuits() async {
    return TorCircuit.parse(await _request('GET', '/api/tor/circuits'));
  }

  /// Finds the fastest way to reach Tor. Does not connect or disconnect.
  Future<ProxyChainItem> scanTor({
    required String mainConfigUri,
    required int limit,
    int speedTimeoutMs = 10000,
  }) async {
    return ProxyChainItem.torResult(
      await _request(
        'POST',
        '/api/tor/scan',
        timeout: _torTimeout(limit),
        body: {
          'mainConfigUri': ActiveConfigs.resolve(mainConfigUri),
          'torScanLimit': limit,
          'torSpeedTimeoutMs': speedTimeoutMs,
        },
      ),
    );
  }

  static Duration _torTimeout(int scanLimit) =>
      Duration(seconds: 210 + 35 * scanLimit);

  Future<void> stopTorScan() async {
    await _request('POST', '/api/tor/stop');
  }

  /// Tests every WARP variant, or only the one of [only] over its gateway.
  /// Results also arrive one by one over `onWarpTest`.
  Future<Map<String, WarpResult>> testWarp({
    required String mainConfigUri,
    int speedTimeoutMs = 10000,
    WarpRoute? only,
  }) async {
    final json = await _request(
      'POST',
      '/api/warp/test',
      // The HTTP/2 and HTTP/3 variants run one after the other, then each is
      // measured.
      timeout: const Duration(minutes: 6),
      body: {
        'mainConfigUri': ActiveConfigs.resolve(mainConfigUri),
        'speedTimeoutMs': speedTimeoutMs,
        if (only != null)
          'warp': {'variant': only.variant, 'endpoint': only.endpoint},
      },
    );
    return WarpResult.parse(json['results']);
  }

  Future<PsiphonTest> testPsiphon({
    required String mainConfigUri,
    int speedTimeoutMs = 10000,
  }) async => PsiphonTest.parse(
    await _request(
      'POST',
      '/api/psiphon/test',
      timeout: const Duration(seconds: 150),
      body: {
        'mainConfigUri': ActiveConfigs.resolve(mainConfigUri),
        'speedTimeoutMs': speedTimeoutMs,
      },
    ),
  );

  /// Tests every protocol of every VPN Gate server, or only [only]. Progress
  /// also arrives over `onVpnGateTest`.
  Future<VpnGateTests> testVpnGate({
    required String mainConfigUri,
    int speedTimeoutMs = 10000,
    int maxResults = 0,
    VpnGateRelay? only,
  }) async => VpnGateTests.parse(
    await _request(
      'POST',
      '/api/vpngate/test',
      // A few hundred servers, of which many only time out.
      timeout: Duration(minutes: only == null ? 25 : 2),
      body: {
        'mainConfigUri': ActiveConfigs.resolve(mainConfigUri),
        'speedTimeoutMs': speedTimeoutMs,
        if (maxResults > 0) 'maxResults': maxResults,
        if (only != null) 'relay': only.toJson(),
      },
    ),
    maxResults: maxResults > 0 ? maxResults : null,
  );

  /// Ends the start or test of a route with its own tunnel. A connected route
  /// stays up.
  Future<void> cancelStart() async {
    await _request('POST', '/api/connect/cancel');
  }

  /// Lets [other] keep its scans out of the VPN that this Linux service runs.
  /// Failing only makes scans less accurate, so it must not stop a connection.
  Future<void> shareMarkerWith(CoreClient other) async {
    try {
      final marker = await _request('POST', '/api/marker/share');
      await other._request('POST', '/api/marker/use', body: marker);
    } catch (_) {}
  }

  Future<EngineStatus> connect({
    int torScanLimit = 0,
    int torSpeedTimeoutMs = 10000,
    required ProxyChainItem chain,
    required TunnelMode mode,
    required String mainConfigUri,
    bool direct = false,
    int proxyPort = 2020,
    bool allowLan = true,
    String dnsServer = '1.1.1.1',
    RoutingConfig? routing,
    List<String>? selectedApps,
  }) async {
    final json = await _request(
      'POST',
      '/api/connect',
      // The first VPN connection also sets up the network card.
      timeout: chain.isTor
          ? _torTimeout(torScanLimit)
          // WARP needs up to 100 s to find a transport, Psiphon 130 s for a
          // server. VPN Gate tries servers for 3 minutes.
          : Duration(
              seconds: chain.isVpnGate
                  ? 300
                  : chain.hasHelper
                  ? 150
                  : 90,
            ),
      body: {
        'chainId': chain.hop.id,
        if (chain.isTor) ...{
          'torMethod': chain.torMethod,
          'torScanLimit': torScanLimit,
          'torSpeedTimeoutMs': torSpeedTimeoutMs,
        },
        if (chain.warpVariant.isNotEmpty) 'warpVariant': chain.warpVariant,
        if (chain.relays.isNotEmpty)
          'relays': [for (final r in chain.relays) r.toJson()],
        if (chain.relayPicked) 'relayPicked': true,
        'hop': chain.hop.toJson(),
        'mainConfigUri': ActiveConfigs.resolve(mainConfigUri),
        'mode': mode.wireValue,
        'direct': direct,
        'earlyData': ActiveConfigs.takesEarlyData(mainConfigUri, direct: direct),
        'socksPort': proxyPort,
        'httpPort': proxyPort,
        'allowLan': allowLan,
        'tunName': 'chori0',
        'dnsServer': dnsServer,
        if (routing != null) 'routing': routing.toJson(),
        // Only these apps use the VPN and are blocked without it.
        'selectedApps': ?selectedApps,
      },
    );
    return EngineStatus.fromJson(json);
  }

  Future<EngineStatus> disconnect() async {
    final json = await _request('POST', '/api/disconnect');
    return EngineStatus.fromJson(json);
  }

  /// [keepBlock] leaves other apps blocked after a VPN session, for when the
  /// app restarts and reconnects.
  Future<void> shutdown({int? proxyPort, bool keepBlock = false}) async {
    await _request(
      'POST',
      '/api/shutdown',
      body: {
        if (proxyPort != null && proxyPort > 0) 'proxyPort': proxyPort,
        if (keepBlock) 'keepBlock': true,
      },
      timeout: const Duration(seconds: 8),
    );
  }

  Future<void> disableProxyForVpn() async {
    await _request('POST', '/api/sysproxy/disable-for-vpn');
  }

  Future<void> reconcileSystemProxy({
    required bool expectSystemProxy,
    required int proxyPort,
  }) async {
    await _request(
      'POST',
      '/api/sysproxy/reconcile',
      body: {
        'expectSystemProxy': expectSystemProxy,
        'proxyPort': proxyPort,
      },
    );
  }

  /// The logs without the sites the user visits.
  Future<String> diagnostics() async =>
      (await _request('GET', '/api/diag'))['text'] as String;

  /// The log from line [after] on, the number of the line after those, and
  /// which run of the core counts them.
  Future<({List<String> lines, int next, int run})> logLines(int after) async {
    final json = await _request('GET', '/api/log', query: {'after': '$after'});
    return (
      lines: (json['lines'] as List).cast<String>(),
      next: json['next'] as int,
      run: json['run'] as int,
    );
  }

  Future<void> addLog(String text) =>
      _request('POST', '/api/log', body: {'text': text});

  Future<FirewallState> getFirewall() async =>
      FirewallState.fromJson(await _request('GET', '/api/firewall'));

  /// Makes Windows show its firewall popup for chori-core again.
  Future<FirewallState> askFirewall() async =>
      FirewallState.fromJson(await _request('POST', '/api/firewall/ask'));

  Future<FirewallState> allowOutgoing() async => FirewallState.fromJson(
    await _request(
      'POST',
      '/api/firewall/allow-outgoing',
      timeout: const Duration(seconds: 30),
    ),
  );

  Future<PortFreeResult> freePort({
    required int port,
    bool allowLan = true,
    bool kill = true,
  }) async {
    final json = await _request(
      'POST',
      '/api/port/free',
      body: {'port': port, 'allowLan': allowLan, 'kill': kill},
    );
    return PortFreeResult.fromJson(json);
  }

  Future<GeoDataStatus> getGeoDataStatus() async {
    final json = await _request('GET', '/api/geodata/status');
    return GeoDataStatus.fromJson(json);
  }

  Future<GeoDataStatus> setGeoDataConfig(GeoDataConfig config) async {
    final json = await _request(
      'POST',
      '/api/geodata/config',
      body: config.toJson(),
    );
    return GeoDataStatus.fromJson(json);
  }

  Future<GeoDataStatus> updateGeoData() async {
    final json = await _request(
      'POST',
      '/api/geodata/update',
      timeout: const Duration(seconds: 120),
    );
    return GeoDataStatus.fromJson(json);
  }

  Future<List<RunningProcess>> listRunningProcesses() async {
    // The first list of installed apps can take a while on a slow disk.
    final json = await _request(
      'GET',
      '/api/processes',
      timeout: const Duration(seconds: 40),
    );
    final raw = json['processes'];
    if (raw is! List) return const [];
    return raw
        .whereType<Map<String, dynamic>>()
        .map(RunningProcess.fromJson)
        .where((p) => p.name.isNotEmpty)
        .toList();
  }

  Future<void> validateRouting({
    required RoutingConfig routing,
    required TunnelMode mode,
  }) async {
    await _request(
      'POST',
      '/api/routing/validate',
      body: {'mode': mode.wireValue, 'routing': routing.toJson()},
    );
  }

  void listenEvents({
    required void Function(ScanProgress progress) onProgress,
    required void Function(ProxyChainItem chain) onChainFound,
    required void Function(List<ProxyChainItem> snapshot) onChainsSnapshot,
    void Function(ScanProgress progress)? onCdnProgress,
    void Function(ProxyChainItem item)? onCdnFound,
    void Function(List<ProxyChainItem> snapshot)? onCdnSnapshot,
    void Function(ScanProgress progress)? onFragmentProgress,
    void Function(ProxyChainItem item)? onFragmentFound,
    void Function(List<ProxyChainItem> snapshot)? onFragmentSnapshot,
    void Function(DirectSpeedStatus status)? onDirectSpeed,
    void Function(TorScanProgress progress)? onTorScan,
    void Function(String stage)? onConnectStage,
    void Function(Map<String, WarpResult> results, Set<String> testing)?
    onWarpTest,
    void Function(VpnGateTests tests)? onVpnGateTest,
    void Function(ScanProgress progress)? onSavedProgress,
    void Function(ProxyChainItem item, bool alive)? onSavedItemTested,
    void Function(GeoDataStatus status)? onGeoDataStatus,
    required void Function(EngineStatus status) onStatus,
    required void Function(Object error) onError,
  }) async {
    await stopEvents();
    if (_disposed) return;
    _listening = true;
    _sseRetryAttempt = 0;

    late Future<void> Function() openSseStream;

    void scheduleReconnect() {
      if (!_listening || _paused || _disposed) return;
      if (_sseReconnectTimer?.isActive ?? false) return;
      final delaySec = (1 << _sseRetryAttempt).clamp(1, 10);
      if (_sseRetryAttempt < 4) _sseRetryAttempt++;
      _sseReconnectTimer = Timer(Duration(seconds: delaySec), () {
        if (!_listening || _disposed) return;
        unawaited(openSseStream());
      });
    }

    openSseStream = () async {
      await _sseSub?.cancel();
      _sseSub = null;
      _sseHttp?.close(force: true);
      _sseHttp = null;
      if (!_listening || _disposed) return;

      final httpClient = HttpClient()
        ..connectionTimeout = const Duration(seconds: 5);
      _sseHttp = httpClient;
      try {
        final req = await httpClient.getUrl(
          _uri('/api/events', {'token': endpoint.token}),
        );
        req.headers.set('Accept', 'text/event-stream');
        final resp = await req.close();
        if (!_listening || _disposed) {
          httpClient.close(force: true);
          return;
        }
        _sseRetryAttempt = 0;
        _sseSub = resp
            .transform(utf8.decoder)
            .transform(const LineSplitter())
            .listen(
              (line) {
                if (!line.startsWith('data: ')) return;
                final raw = line.substring(6).trim();
                if (raw.isEmpty) return;
                try {
                  final env = jsonDecode(raw) as Map<String, dynamic>;
                  final type = env['type'] as String?;
                  final payload = env['payload'];
                  switch (type) {
                    case 'progress':
                      if (payload is Map<String, dynamic>) {
                        onProgress(ScanProgress.fromJson(payload));
                      }
                    case 'chain_found':
                      if (payload is Map<String, dynamic>) {
                        onChainFound(ProxyChainItem.fromJson(payload));
                      }
                    case 'chains_snapshot':
                      if (payload is List) {
                        onChainsSnapshot(
                          payload
                              .whereType<Map<String, dynamic>>()
                              .map(ProxyChainItem.fromJson)
                              .toList(),
                        );
                      }
                    case 'cdn_progress':
                      if (payload is Map<String, dynamic>) {
                        onCdnProgress?.call(ScanProgress.fromJson(payload));
                      }
                    case 'cdn_found':
                      if (payload is Map<String, dynamic>) {
                        onCdnFound?.call(ProxyChainItem.fromJson(payload));
                      }
                    case 'cdn_snapshot':
                      if (payload is List) {
                        onCdnSnapshot?.call(
                          payload
                              .whereType<Map<String, dynamic>>()
                              .map(ProxyChainItem.fromJson)
                              .toList(),
                        );
                      }
                    case 'fragment_progress':
                      if (payload is Map<String, dynamic>) {
                        onFragmentProgress?.call(
                          ScanProgress.fromJson(payload),
                        );
                      }
                    case 'fragment_found':
                      if (payload is Map<String, dynamic>) {
                        onFragmentFound?.call(ProxyChainItem.fromJson(payload));
                      }
                    case 'fragment_snapshot':
                      if (payload is List) {
                        onFragmentSnapshot?.call(
                          payload
                              .whereType<Map<String, dynamic>>()
                              .map(ProxyChainItem.fromJson)
                              .toList(),
                        );
                      }
                    case 'tor_scan':
                      if (payload is Map<String, dynamic>) {
                        onTorScan?.call(TorScanProgress.fromJson(payload));
                      }
                    case 'connect_stage':
                      if (payload is Map<String, dynamic>) {
                        onConnectStage?.call(payload['stage'] as String? ?? '');
                      }
                    case 'warp_test':
                      if (payload is Map<String, dynamic>) {
                        onWarpTest?.call(WarpResult.parse(payload['results']), {
                          for (final v in payload['testing'] as List? ?? const [])
                            v as String,
                        });
                      }
                    case 'vpngate_test':
                      onVpnGateTest?.call(VpnGateTests.parse(payload));
                    case 'direct_speed':
                      if (payload is Map<String, dynamic>) {
                        onDirectSpeed?.call(
                          DirectSpeedStatus.fromJson(payload),
                        );
                      }
                    case 'saved_progress':
                      if (payload is Map<String, dynamic>) {
                        onSavedProgress?.call(ScanProgress.fromJson(payload));
                      }
                    case 'saved_item_tested':
                      if (payload is Map<String, dynamic>) {
                        final rawItem = payload['item'];
                        if (rawItem is Map<String, dynamic>) {
                          onSavedItemTested?.call(
                            ProxyChainItem.fromJson(rawItem),
                            (payload['alive'] as bool?) ?? false,
                          );
                        }
                      }
                    case 'status':
                      if (payload is Map<String, dynamic>) {
                        onStatus(EngineStatus.fromJson(payload));
                      }
                    case 'geodata_status':
                      if (payload is Map<String, dynamic>) {
                        onGeoDataStatus?.call(GeoDataStatus.fromJson(payload));
                      }
                  }
                } catch (_) {
                  // Ignore malformed SSE event line
                }
              },
              // Only worth a message when the core does not answer again.
              onError: (_) => scheduleReconnect(),
              onDone: scheduleReconnect,
              cancelOnError: true,
            );
      } catch (e) {
        if (!_paused && !_disposed) onError(e);
        scheduleReconnect();
      }
    };

    _openEvents = openSseStream;
    await openSseStream();
  }

  Future<void> stopEvents() async {
    _listening = false;
    await _closeEvents();
  }

  Future<void> _closeEvents() async {
    _sseReconnectTimer?.cancel();
    _sseReconnectTimer = null;
    await _sseSub?.cancel();
    _sseSub = null;
    _sseHttp?.close(force: true);
    _sseHttp = null;
  }

  void dispose() {
    _disposed = true;
    _listening = false;
    _sseReconnectTimer?.cancel();
    _sseReconnectTimer = null;
    _sseSub?.cancel();
    _sseHttp?.close(force: true);
    _http.close(force: true);
  }
}
