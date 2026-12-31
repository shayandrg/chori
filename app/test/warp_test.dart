import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:chori_connect/main.dart';
import 'package:chori_connect/models/models.dart';
import 'package:chori_connect/services/app_storage.dart';
import 'package:chori_connect/services/core_client.dart';
import 'package:chori_connect/theme/app_theme.dart';
import 'package:chori_connect/widgets/chain_list_panel.dart';
import 'package:chori_connect/widgets/connection_deck.dart';
import 'package:chori_connect/widgets/country_flag.dart';
import 'package:chori_connect/widgets/glass.dart';
import 'package:chori_connect/widgets/route_icons.dart';

const _bridge = ProxyChainItem(
  index: 1,
  label: 'Bridge 1',
  hop: ConfigNode(
    id: 'hop-1',
    protocol: 'vless',
    remark: 'DE-Edge',
    address: '198.51.100.1',
    port: 443,
    rawUri: 'vless://x@198.51.100.1:443',
  ),
  hopDelayMs: 95,
  chainDelayMs: 185,
  testedAt: 1,
);

class _RealHttp extends HttpOverrides {}

Map<String, dynamic> _relay(
  String name,
  String method,
  int speed, {
  String ip = '203.0.113.9',
}) => {
  'host': '$name.opengw.net',
  'ip': ip,
  'country': 'JP',
  'method': method,
  'port': 1377,
  'delayMs': 400,
  'speedBytesPerSec': speed,
  'testedAt': 1,
};

/// Stands in for the core. A connect to a route with its own tunnel waits until
/// [finishWarp] or a cancel.
class _FakeCore {
  _FakeCore(this.server) {
    server.idleTimeout = null;
    server.listen(_serve);
  }

  final HttpServer server;
  final connects = <Map<String, dynamic>>[];
  String active = '';
  int cancels = 0;
  int disconnects = 0;
  HttpResponse? _events;
  final tests = <Map<String, dynamic>>[];
  Completer<Object>? _test;

  bool get testWaiting => _test != null && !_test!.isCompleted;
  void finishTest(Object result) => _test!.complete(result);
  Completer<String>? _warp;

  bool get warpWaiting => _warp != null && !_warp!.isCompleted;
  bool get streaming => _events != null;

  void finishWarp([String error = '']) => _warp!.complete(error);

  final scans = <String>[];
  Future<void> _sending = Future.value();

  /// Sent when the CDN scan starts, like the state a reconnected stream repeats.
  Map<String, dynamic>? bridgesDuringCdn;

  /// Found by the bridge scan.
  ProxyChainItem? foundBridge;

  /// Requests without an answer yet.
  int open = 0;

  void _emit(String type, Map<String, dynamic> payload) {
    _sending = _sending.then((_) {
      _events!.write(
        'data: ${jsonEncode({'type': type, 'payload': payload})}\n\n',
      );
      return _events!.flush();
    });
  }

  void stage(String text) => _emit('connect_stage', {'stage': text});

  void testing(List<String> variants, List<Object> results) =>
      _emit('warp_test', {'testing': variants, 'results': results});

  void testingRelays(int checked, List<Object> results) => _emit(
    'vpngate_test',
    {'total': 340, 'checked': checked, 'results': results},
  );

  final retested = <String>[];
  final forgotten = <String>[];

  void finishRetest(ProxyChainItem result, {required bool alive}) {
    _emit('saved_item_tested', {'item': result.toJson(), 'alive': alive});
    _emit('saved_progress', {'phase': 'done', 'running': false});
  }

  void _directSpeed() {
    _emit('direct_speed', {'running': true});
    _emit('direct_speed', {
      'running': false,
      'speedBytesPerSec': 9000000,
      'testedAt': 1,
    });
  }

  void _scan(String name, String type) {
    scans.add(name);
    _emit(type, {'phase': 'real_ping', 'running': true});
    if (foundBridge case final found? when name == 'bridge') {
      _emit('chain_found', found.toJson());
    }
    _emit(type, {'phase': 'done', 'running': false});
  }

  Map<String, dynamic> _status() => {
    'connected': active.isNotEmpty,
    'mode': 'local_proxy',
    'platform': 'windows',
    'httpPort': 2020,
    'socksPort': 2020,
    'activeChainId': active,
    if (active == 'managed-warp') ...{
      'activeLabel': 'WARP HTTP/3',
      'warpRoute': {
        'variant': connects.lastOrNull?['warpVariant'] ?? 'h3',
        'endpoint': '162.159.198.1:443',
      },
    },
    if (active == 'managed-psiphon')
      'psiphonRoute': {'transport': 'FRONTED-MEEK-OSSH', 'ip': '203.0.113.7'},
    if (active == 'managed-vpngate')
      'vpnGateRelay':
          vpnGateRelay ??
          (connects.last['relays'] as List?)?.first ??
          _relay('found', 'sstp', 0),
  };

  /// The server in use, when it is not the first one asked for.
  Map<String, dynamic>? vpnGateRelay;

  /// The connection moves to another VPN Gate server by itself.
  void moveTo(Map<String, dynamic> relay) {
    vpnGateRelay = relay;
    _emit('status', _status());
  }

  Future<void> _serve(HttpRequest req) async {
    final res = req.response;
    final body = await utf8.decoder.bind(req).join();
    if (req.uri.path == '/api/events') {
      res.headers.contentType = ContentType('text', 'event-stream');
      res.bufferOutput = false;
      res.write(': ok\n\n');
      await res.flush();
      _events = res;
      return;
    }
    open++;
    res.headers.contentType = ContentType.json;
    Object reply = <String, dynamic>{};
    switch (req.uri.path) {
      case '/api/status':
        reply = _status();
      case '/api/connect':
        final payload = jsonDecode(body) as Map<String, dynamic>;
        connects.add(payload);
        var error = '';
        if ('${payload['chainId']}'.startsWith('managed-')) {
          _warp = Completer<String>();
          error = await _warp!.future;
        }
        if (error.isEmpty) {
          active = payload['chainId'] as String;
          reply = _status();
        } else {
          res.statusCode = 500;
          reply = {'error': error};
        }
      case '/api/connect/cancel':
        cancels++;
        if (warpWaiting) _warp!.complete('context canceled');
        if (testWaiting) _test!.complete('context canceled');
      case '/api/speedtest/start':
        scans.add('direct');
        _directSpeed();
      case '/api/cdn-scan/start':
        if (bridgesDuringCdn case final old?) _emit('progress', old);
        _scan('cdn', 'cdn_progress');
      case '/api/fragment-scan/start':
        _scan('fragment', 'fragment_progress');
      case '/api/scan/start':
        _scan('bridge', 'progress');
      case '/api/tor/scan':
        scans.add('tor');
        _directSpeed();
        await Future<void>.delayed(const Duration(milliseconds: 100));
        reply = {'method': 'direct', 'speedBytesPerSec': 500000, 'testedAt': 1};
      case '/api/warp/test' || '/api/psiphon/test' || '/api/vpngate/test':
        scans.add(req.uri.pathSegments[1]);
        tests.add(jsonDecode(body) as Map<String, dynamic>);
        _test = Completer<Object>();
        reply = await _test!.future;
        if (reply is String) {
          res.statusCode = 400;
          reply = {'error': reply};
        }
      case '/api/saved-retest/start':
        final payload = jsonDecode(body) as Map<String, dynamic>;
        for (final item in payload['items'] as List) {
          retested.add('${(item as Map)['label']}');
        }
        _emit('saved_progress', {'phase': 'real_ping', 'running': true});
      case '/api/routes/forget':
        forgotten.addAll(
          ((jsonDecode(body) as Map)['ids'] as List).cast<String>(),
        );
      case '/api/disconnect':
        disconnects++;
        active = '';
        reply = _status();
    }
    res.write(jsonEncode(reply));
    await res.close();
    open--;
  }
}

/// One working route of each kind that Re-test all covers.
final _knownRoutes = (
  warp: const WarpTests(
    results: {'wg': WarpResult(speedBytesPerSec: 2048, testedAt: 1)},
  ),
  psiphon: const PsiphonTest(speedBytesPerSec: 2048, testedAt: 1),
  vpnGate: VpnGateTests.parse({
    'results': [_relay('a', 'ssl', 90000)],
    'testedAt': 1,
  }),
  tor: ProxyChainItem.torResult(const {
    'method': 'obfs4',
    'speedBytesPerSec': 2048,
    'testedAt': 1,
  }),
);

void main() {
  test('WARP is a saved route mode on every platform', () {
    expect(RouteMode.fromWire('warp'), RouteMode.warp);
    final saved = jsonDecode(
      jsonEncode(
        const AppStateData(selectedRouteMode: RouteMode.warp).toJson(),
      ),
    );
    expect(
      AppStateData.fromJson(saved as Map<String, dynamic>).selectedRouteMode,
      RouteMode.warp,
    );
    expect(ProxyChainItem.warp.isWarp, isTrue);
    expect(ProxyChainItem.warp.isTor || ProxyChainItem.warp.isCdn, isFalse);
    expect(ProxyChainItem.warpRoute('').label, 'WARP');
    expect(ProxyChainItem.warpRoute('wg').label, 'WARP WireGuard');
  });

  test('Psiphon is a saved route mode on every platform', () {
    expect(RouteMode.fromWire('psiphon'), RouteMode.psiphon);
    expect(ProxyChainItem.psiphon.hasHelper, isTrue);
    expect(ProxyChainItem.psiphon.isWarp || ProxyChainItem.psiphon.isTor, isFalse);
    const test = PsiphonTest(
      protocol: 'FRONTED-MEEK-OSSH',
      speedBytesPerSec: 5,
      testedAt: 7,
      stage: 'Testing speed',
    );
    final json = jsonEncode(const AppStateData(psiphonTest: test).toJson());
    final saved = AppStateData.fromJson(jsonDecode(json) as Map<String, dynamic>);
    expect(saved.psiphonTest.protocol, 'FRONTED-MEEK-OSSH');
    expect(saved.psiphonTest.working?.speedBytesPerSec, 5);
    expect(saved.psiphonTest.running, isFalse);
  });

  for (final (brightness, mode, item) in [
    for (final b in Brightness.values) ...[
      (b, RouteMode.warp, ProxyChainItem.warp),
      (b, RouteMode.psiphon, ProxyChainItem.psiphon),
      (b, RouteMode.vpnGate, ProxyChainItem.vpnGate),
    ],
  ]) {
    final name = mode.label;
    testWidgets('$name can be picked and started (${brightness.name})', (
      tester,
    ) async {
      await tester.binding.setSurfaceSize(const Size(360, 640));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      var route = RouteMode.auto;
      String? stage;
      var cancels = 0;
      late StateSetter rebuild;
      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(brightness),
          home: Scaffold(
            body: StatefulBuilder(
              builder: (context, setState) {
                rebuild = setState;
                return ConnectionDeck(
                  status: const EngineStatus(platform: 'windows'),
                  progress: const ScanProgress(),
                  selectedChain: route == mode ? item : null,
                  selectedMode: TunnelMode.localProxy,
                  selectedRouteMode: route,
                  busyConnecting: stage != null,
                  connectStage: stage,
                  onCancelStart: () => cancels++,
                  connectError: '',
                  onModeChanged: (_) {},
                  warpTests: const WarpTests(
                    results: {'wg': WarpResult(speedBytesPerSec: 2048)},
                  ),
                  onRouteModeChanged: (v) => setState(() => route = v),
                  onSelectChain: (v) => setState(
                    () => route = v.isWarp
                        ? RouteMode.warp
                        : v.isVpnGate
                        ? RouteMode.vpnGate
                        : route,
                  ),
                  onToggleConnect: () {},
                );
              },
            ),
          ),
        ),
      );
      await tester.tap(find.byKey(const ValueKey('route_mode_dropdown')));
      await tester.pumpAndSettle();
      final option = find.byKey(ValueKey('route_mode_option_${mode.name}'));
      await tester.ensureVisible(option);
      await tester.tap(option);
      await tester.pumpAndSettle();
      if (mode == RouteMode.warp) {
        await tester.tap(
          find.byKey(
            const ValueKey('route_submenu_item_managed-warp-wg'),
          ),
        );
        await tester.pumpAndSettle();
      }
      if (mode == RouteMode.vpnGate) {
        await tester.tap(find.text('Fastest server'));
        await tester.pumpAndSettle();
      }
      expect(route, mode);
      expect(find.text('Ready to start $name'), findsOneWidget);
      expect(find.text('Connect'), findsOneWidget);
      expect(
        find.byTooltip('$name connects to the selected exit server'),
        mode == RouteMode.vpnGate ? findsNothing : findsOneWidget,
      );
      if (mode == RouteMode.vpnGate) {
        expect(find.text('Any server'), findsOneWidget);
      }

      rebuild(() => stage = '');
      await tester.pump();
      expect(find.text('Starting $name'), findsOneWidget);
      rebuild(() => stage = 'Trying WARP over HTTP/3');
      await tester.pump();
      expect(find.text('Trying WARP over HTTP/3'), findsOneWidget);
      expect(find.bySemanticsLabel('Cancel $name'), findsOneWidget);
      await tester.tap(find.byKey(const ValueKey('power_connect_button')));
      expect(cancels, 1);
      expect(tester.takeException(), isNull);
    });
  }

  testWidgets('Routes lists WARP without a scan', (tester) async {
    await tester.binding.setSurfaceSize(const Size(360, 640));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    ProxyChainItem? picked;
    Future<void> show({
      List<ProxyChainItem> chains = const [],
      RouteMode mode = RouteMode.bridge,
      String active = '',
    }) => tester.pumpWidget(
      MaterialApp(
        theme: ChoriTheme.build(Brightness.dark),
        home: Scaffold(
          body: ChainListPanel(
            chains: chains,
            progress: const ScanProgress(),
            selectedChain: null,
            selectedRouteMode: mode,
            activeChainId: active,
            sortMode: ChainSortMode.fastest,
            onSortChanged: (_) {},
            onSelectChain: (item) => picked = item,
            onShareItem: (_) {},
            onStartScan: () {},
          ),
        ),
      ),
    );
    final row = find.byKey(const ValueKey('route_row_managed-warp'));

    await show();
    final tiles = [
      for (final f in [
        'all',
        'fragment',
        'cdn',
        'bridge',
        'warp',
        'psiphon',
        'vpnGate',
      ])
        tester.getSize(find.byKey(ValueKey('route_filter_$f'))),
    ];
    expect(tiles.every((s) => s.width >= 70 && s.height == 32), isTrue);
    // The status is only read out. On screen the tile is just the name.
    expect(find.text('Not scanned'), findsNothing);
    expect(find.bySemanticsLabel('WARP, Not scanned'), findsOneWidget);
    expect(row, findsNothing);
    expect(find.text('No routes yet'), findsOneWidget);
    await show(mode: RouteMode.warp);
    expect(row, findsOneWidget);
    await show(chains: const [_bridge]);
    expect(row, findsOneWidget);

    await show(mode: RouteMode.warp, active: 'managed-warp');
    expect(find.text('WARP  In use'), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('route_filter_warp')));
    await tester.pumpAndSettle();
    expect(find.text('Current route'), findsOneWidget);
    expect(row, findsOneWidget);
    // Tall enough to build every row.
    await tester.binding.setSurfaceSize(const Size(360, 1000));
    await tester.pumpAndSettle();
    for (final name in warpVariantNames.values) {
      expect(find.text(name), findsOneWidget);
    }
    await tester.binding.setSurfaceSize(const Size(360, 640));
    await tester.pumpAndSettle();
    expect(find.text('Scan WARP'), findsOneWidget);
    expect(find.byKey(const ValueKey('method_scan_button_warp')), findsOneWidget);
    expect(find.bySemanticsLabel('WARP, In use'), findsOneWidget);
    expect(find.byKey(const ValueKey('full_scan_button')), findsOneWidget);
    expect(find.byKey(const ValueKey('route_menu_managed-warp')), findsNothing);
    await tester.tap(find.text('WARP HTTP/2'));
    expect(picked?.isWarp, isTrue);
    expect(picked?.warpVariant, 'h2');
    expect(tester.takeException(), isNull);
  });

  Future<void> runApp(
    WidgetTester tester,
    AppStateData state,
    Future<void> Function(
      _FakeCore core,
      Future<void> Function(bool Function()) until,
    )
    body, {
    String active = '',
  }) => HttpOverrides.runWithHttpOverrides(() async {
    final server = (await tester.runAsync(
      () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
    ))!;
    final core = _FakeCore(server)..active = active;
    Future<void> until(bool Function() done) async {
      for (var i = 0; i < 100 && !done(); i++) {
        await tester.pump(const Duration(milliseconds: 20));
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 20)),
        );
      }
      await tester.pump(const Duration(milliseconds: 400));
      expect(done(), isTrue);
    }

    await tester.binding.setSurfaceSize(const Size(420, 760));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await tester.pumpWidget(
      ChoriConnectApp(
        clientOverride: CoreClient(
          DaemonEndpoint(port: server.port, token: 'tok'),
        ),
        storageOverride: MemoryAppStorage(state),
      ),
    );
    await until(() => core.streaming);
    await body(core, until);
    // The app may still be sending requests, one after the other. Each holds a
    // timeout timer that would outlive the test.
    for (var quiet = 0; quiet < 5; quiet = core.open == 0 ? quiet + 1 : 0) {
      await tester.pump(const Duration(milliseconds: 20));
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 20)),
      );
    }
    await tester.runAsync(() => server.close(force: true));
  }, _RealHttp());

  final power = find.byKey(const ValueKey('power_connect_button'));
  bool powerSays(String text) =>
      find.descendant(of: power, matching: find.text(text)).evaluate().isNotEmpty;
  bool shows(String text) => find.text(text).evaluate().isNotEmpty;

  testWidgets('WARP connects, reports its stage and can be cancelled', (
    tester,
  ) async {
    await runApp(
      tester,
      const AppStateData(
        selectedRouteMode: RouteMode.warp,
        selectedMode: TunnelMode.localProxy,
        savedBridges: [_bridge],
      ),
      (core, until) async {
        await until(() => powerSays('Connect'));
        await tester.tap(power);
        await until(() => core.warpWaiting && powerSays('Cancel'));
        expect(core.connects.single['chainId'], 'managed-warp');
        expect(core.connects.single['direct'], false);
        core.stage('Registering with WARP');
        await until(() => shows('Registering with WARP'));

        await tester.tap(power);
        await until(() => core.cancels == 1 && powerSays('Connect'));
        expect(shows('context canceled'), isFalse);
        expect(shows('Ready to start WARP'), isTrue);

        await tester.tap(power);
        await until(() => core.warpWaiting && powerSays('Cancel'));
        core.finishWarp();
        await until(() => powerSays('Disconnect'));
        expect(shows('WARP HTTP/3'), isTrue);

        await tester.tap(power);
        await until(() => core.disconnects == 1 && powerSays('Connect'));
      },
    );
  });

  testWidgets('The home page route menu lists the WARP options that work', (
    tester,
  ) async {
    await runApp(
      tester,
      AppStateData(
        selectedRouteMode: RouteMode.bridge,
        selectedMode: TunnelMode.localProxy,
        savedBridges: const [_bridge],
        selectedBridgeId: 'hop-1',
        warpTests: WarpTests(
          results: WarpResult.parse(const [
            {'variant': 'h2', 'speedBytesPerSec': 1048576, 'testedAt': 1},
            {'variant': 'wg', 'speedBytesPerSec': 3145728, 'testedAt': 1},
            {'variant': 'h3', 'error': 'No WARP gateway answered', 'testedAt': 1},
          ]),
        ),
      ),
      active: 'hop-1',
      (core, until) async {
        Finder option(String variant) =>
            find.byKey(
              ValueKey('route_submenu_item_managed-warp-$variant'),
            );
        Finder inside(Finder row, String text) =>
            find.descendant(of: row, matching: find.text(text));
        Future<void> tap(Finder target) async {
          await tester.tap(target);
          await tester.pump();
          await tester.pump(const Duration(milliseconds: 400));
        }

        Future<void> openWarp() async {
          await tap(find.byKey(const ValueKey('route_mode_dropdown')));
          await tap(find.byKey(const ValueKey('route_mode_option_warp')));
        }

        await until(() => powerSays('Disconnect'));
        await openWarp();
        expect(core.connects, isEmpty);
        expect(inside(option('wg'), '3.00 MB/s'), findsOneWidget);
        expect(inside(option('h2'), '1.00 MB/s'), findsOneWidget);
        expect(option('h3'), findsNothing);
        expect(find.text('Automatic'), findsNothing);
        double top(String v) => tester.getTopLeft(option(v)).dy;
        expect(top('wg'), lessThan(top('h2')));

        await tap(option('wg'));
        await until(() => core.warpWaiting && powerSays('Cancel'));
        expect(core.connects.single['chainId'], 'managed-warp');
        expect(core.connects.single['warpVariant'], 'wg');
        core.finishWarp();
        await until(() => powerSays('Disconnect'));
        expect(
          tester
              .widget<ConnectionDeck>(find.byType(ConnectionDeck))
              .selectedWarpVariant,
          'wg',
        );

        await openWarp();
        expect(tester.widget<GlassMenuRow>(option('wg')).selected, isTrue);
        expect(tester.widget<GlassMenuRow>(option('h2')).selected, isFalse);
        await tap(option('h2'));
        await until(() => core.connects.length == 2 && core.warpWaiting);
        expect(core.connects.last['warpVariant'], 'h2');
        core.finishWarp();
        await until(() => powerSays('Disconnect'));
      },
    );
  });

  testWidgets('A route is re-tested and removed from its own menu', (
    tester,
  ) async {
    ProxyChainItem bridge(int n, int speed) => ProxyChainItem(
      index: n,
      label: 'Bridge $n',
      hop: ConfigNode(
        id: 'hop-$n',
        protocol: 'vless',
        remark: 'Hop $n',
        address: '198.51.100.$n',
        port: 443,
        rawUri: 'vless://x@198.51.100.$n:443',
      ),
      hopDelayMs: speed > 0 ? 95 : -1,
      chainDelayMs: speed > 0 ? 185 : -1,
      speedBytesPerSec: speed,
      testedAt: 1,
    );
    await runApp(
      tester,
      AppStateData(
        selectedRouteMode: RouteMode.bridge,
        selectedMode: TunnelMode.localProxy,
        bridges: [bridge(1, 3145728), bridge(2, 2097152)],
        savedBridges: [bridge(1, 3145728)],
        selectedBridgeId: 'hop-1',
        bridgeScannedAt: 1,
      ),
      active: 'hop-1',
      (core, until) async {
        await until(() => powerSays('Disconnect'));
        await tester.tap(find.byKey(const ValueKey('nav_scan')));
        await until(() => shows('Bridge 2'));
        await tester.tap(find.byKey(const ValueKey('route_filter_bridge')));
        await tester.pumpAndSettle();

        Future<void> choose(int n, String action) async {
          await tester.tap(find.byKey(ValueKey('route_menu_hop-$n')));
          await tester.pumpAndSettle();
          await tester.tap(find.text(action));
          await tester.pump(const Duration(milliseconds: 400));
        }

        await choose(2, 'Re-test');
        await until(() => core.retested.length == 1);
        expect(core.retested, ['Bridge 2']);
        expect(shows('Re-testing Bridge 2'), isTrue);
        expect(shows('Scanning'), isTrue);
        expect(shows('3.00 MB/s'), isTrue);
        core.finishRetest(bridge(2, 0), alive: false);
        await until(
          () => shows('Not working') && !shows('Re-testing Bridge 2'),
        );
        expect(shows('2.00 MB/s'), isFalse);

        await choose(2, 'Re-test');
        await until(() => core.retested.length == 2);
        core.finishRetest(bridge(2, 4194304), alive: true);
        await until(
          () => shows('4.00 MB/s') && !shows('Re-testing Bridge 2'),
        );
        expect(shows('Not working'), isFalse);

        await choose(2, 'Remove');
        await until(() => core.forgotten.length == 1);
        expect(core.forgotten, ['hop-2']);
        expect(shows('Bridge 2'), isFalse);
        expect(core.disconnects, 0);

        // Saved and in use.
        await choose(1, 'Remove');
        await until(
          () => core.disconnects == 1 && core.forgotten.length == 2,
        );
        expect(core.forgotten, ['hop-2', 'hop-1']);
        expect(shows('No Bridge routes yet'), isTrue);
      },
    );
  });

  testWidgets('A cancelled or failed switch to WARP keeps the bridge', (
    tester,
  ) async {
    await runApp(
      tester,
      const AppStateData(
        selectedRouteMode: RouteMode.bridge,
        selectedMode: TunnelMode.localProxy,
        savedBridges: [_bridge],
        selectedBridgeId: 'hop-1',
      ),
      active: 'hop-1',
      (core, until) async {
        ConnectionDeck deck() => tester.widget(find.byType(ConnectionDeck));
        await until(() => powerSays('Disconnect'));

        deck().onRouteModeChanged!(RouteMode.warp);
        await until(() => core.warpWaiting && powerSays('Cancel'));
        await tester.tap(power);
        await until(() => core.cancels == 1 && powerSays('Disconnect'));
        expect(core.disconnects, 0);
        expect(deck().selectedRouteMode, RouteMode.bridge);
        expect(deck().connectError, isEmpty);

        deck().onRouteModeChanged!(RouteMode.warp);
        await until(() => core.warpWaiting);
        core.finishWarp('WARP is not reachable on this network.');
        await until(() => powerSays('Disconnect'));
        expect(deck().selectedRouteMode, RouteMode.bridge);
        expect(deck().connectError, contains('not reachable'));

        // Picking a bridge again stops a WARP start that is still running.
        deck().onRouteModeChanged!(RouteMode.warp);
        await until(() => core.warpWaiting);
        final other = ProxyChainItem(
          index: 2,
          label: 'Bridge 2',
          hop: ConfigNode.fromJson({..._bridge.hop.toJson(), 'id': 'hop-2'}),
          hopDelayMs: 90,
          chainDelayMs: 180,
          testedAt: 1,
        );
        deck().onSelectChain!(other);
        await until(() => core.active == 'hop-2');
        expect(core.cancels, 2);
        expect(deck().selectedRouteMode, RouteMode.bridge);
      },
    );
  });

  testWidgets('Picking WARP on Routes switches to it', (tester) async {
    await runApp(
      tester,
      const AppStateData(
        selectedRouteMode: RouteMode.bridge,
        selectedMode: TunnelMode.localProxy,
        savedBridges: [_bridge],
        selectedBridgeId: 'hop-1',
      ),
      active: 'hop-1',
      (core, until) async {
        await until(() => powerSays('Disconnect'));
        await tester.tap(find.text('Routes').hitTestable());
        await tester.pump(const Duration(milliseconds: 500));
        await tester.tap(find.byKey(const ValueKey('route_filter_warp')));
        await tester.pump(const Duration(milliseconds: 500));
        ConnectionDeck deck() => tester.widget(find.byType(ConnectionDeck));
        Future<void> pick(String variant) async {
          await tester.tap(find.text('Routes').hitTestable().last);
          await tester.pump(const Duration(milliseconds: 500));
          await tester.tap(find.byKey(ValueKey('route_row_managed-warp_$variant')));
        }

        await pick('wg');
        await until(() => core.warpWaiting && powerSays('Cancel'));
        expect(power.hitTestable(), findsOneWidget);

        // Another variant replaces the one that is still starting.
        await pick('h2');
        await until(() => core.connects.length == 2 && core.warpWaiting);
        expect(core.cancels, 1);
        core.finishWarp();
        await until(() => powerSays('Disconnect'));
        expect(core.active, 'managed-warp');
        await pick('h3');
        await until(() => core.connects.length == 3 && core.warpWaiting);
        core.finishWarp();
        await until(() => powerSays('Disconnect'));
        await pick('h3');
        await tester.pump(const Duration(milliseconds: 500));
        expect(core.connects.map((c) => c['warpVariant']), ['wg', 'h2', 'h3']);

        // WARP in the route menu goes back to whichever variant works.
        deck().onRouteModeChanged!(RouteMode.warp);
        await tester.pump(const Duration(milliseconds: 500));
        expect(core.connects, hasLength(3));
        await tester.tap(power);
        await until(() => core.disconnects == 1 && powerSays('Connect'));
        await tester.tap(power);
        await until(() => core.warpWaiting);
        expect(core.connects.last.containsKey('warpVariant'), isFalse);
        core.finishWarp();
        await until(() => powerSays('Disconnect'));
      },
    );
  });

  testWidgets('The WARP page tests every variant without connecting', (
    tester,
  ) async {
    await runApp(
      tester,
      const AppStateData(
        selectedRouteMode: RouteMode.bridge,
        selectedMode: TunnelMode.localProxy,
        savedBridges: [_bridge],
        selectedBridgeId: 'hop-1',
      ),
      active: 'hop-1',
      (core, until) async {
        final button = find.byKey(const ValueKey('method_scan_button_warp'));
        Future<void> testWarp() async {
          await tester.tap(button);
          await tester.pump(const Duration(milliseconds: 500));
        }
        final stop = find.byKey(const ValueKey('method_scan_stop_warp'));
        Finder tile(String status) => find.byWidgetPredicate(
          (w) =>
              w is Semantics &&
              w.key == const ValueKey('route_filter_warp') &&
              w.properties.label!.endsWith(', $status'),
        );
        Finder row(String variant, String text) => find.descendant(
          of: find.byKey(ValueKey('route_row_managed-warp_$variant')),
          matching: find.text(text),
        );
        final now = DateTime.now().millisecondsSinceEpoch;
        final wireGuard = {
          'variant': 'wg',
          'endpoint': '188.114.99.230:8854',
          'speedBytesPerSec': 3 * 1024 * 1024,
          'testedAt': now,
        };
        final http3 = {
          'variant': 'h3',
          'speedBytesPerSec': 0,
          'error': 'No WARP gateway answered',
          'testedAt': now,
        };
        await until(() => powerSays('Disconnect'));
        // Tall enough to build every row.
        await tester.binding.setSurfaceSize(const Size(420, 1100));
        await tester.pump();
        await tester.tap(find.text('Routes').hitTestable());
        await tester.pump(const Duration(milliseconds: 500));
        await tester.tap(find.byKey(const ValueKey('route_filter_warp')));
        await tester.pump(const Duration(milliseconds: 500));
        double top(Finder f) => tester.getTopLeft(f).dy;
        double rowTop(String v) =>
            top(find.byKey(ValueKey('route_row_managed-warp_$v')));
        final untested = find.text('Not scanned yet');
        for (final variant in warpVariantNames.keys) {
          expect(rowTop(variant), greaterThan(top(untested)));
        }

        await testWarp();
        await until(() => core.testWaiting);
        expect(shows('Scanning WARP'), isTrue);
        expect(tile('Scanning'), findsOneWidget);
        core.testing(['h3', 'wg'], []);
        await until(() => shows('Scanning WARP HTTP/3, WARP WireGuard'));
        expect(row('h3', 'Scanning'), findsOneWidget);
        core.testing(['h3'], [wireGuard]);
        await until(() => row('wg', '3.00 MB/s').evaluate().isNotEmpty);
        expect(
          find.descendant(
            of: find.byKey(const ValueKey('route_row_managed-warp_wg')),
            matching: find.byWidgetPredicate(
              (w) => w is FlagText && w.text == '188.114.99.230 · UDP 8854',
            ),
          ),
          findsOneWidget,
        );
        core.finishTest({
          'results': [wireGuard, http3],
        });
        await until(() => button.evaluate().isNotEmpty);
        // A failed one is just its name and a dash.
        expect(row('h3', '—'), findsOneWidget);
        expect(find.text('No WARP gateway answered'), findsNothing);
        expect(tile('1 route'), findsOneWidget);
        expect(tile('3.00 MB/s'), findsNothing);
        expect(shows('Scanned just now'), isTrue);
        expect(rowTop('wg'), lessThan(top(find.text('Not working'))));
        expect(rowTop('h3'), greaterThan(top(find.text('Not working'))));
        expect(rowTop('h3'), lessThan(top(untested)));
        expect(rowTop('h2'), greaterThan(top(untested)));

        await testWarp();
        await until(() => core.testWaiting);
        await tester.tap(stop);
        await until(() => button.evaluate().isNotEmpty);
        expect(core.cancels, 1);
        expect(row('wg', '3.00 MB/s'), findsOneWidget);
        expect(shows('context canceled'), isFalse);

        // A variant that stops working loses its old speed.
        await testWarp();
        await until(() => core.testWaiting);
        core.finishTest({
          'results': [
            {...http3, 'variant': 'wg'},
          ],
        });
        await until(() => tile('Not working').evaluate().isNotEmpty);
        expect(row('wg', '3.00 MB/s'), findsNothing);

        await testWarp();
        await until(() => core.testWaiting);
        core.finishTest('no exit config: activate the app first');
        await until(() => shows('no exit config: activate the app first'));

        await tester.tap(find.byKey(const ValueKey('routes_more_menu')));
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 500));
        expect(find.text('Clear WARP'), findsNothing);
        await tester.tap(find.text('Clear all'));
        await tester.pump(const Duration(milliseconds: 500));
        expect(find.text('Not working'), findsNothing);
        for (final variant in warpVariantNames.keys) {
          expect(rowTop(variant), greaterThan(top(untested)));
        }

        expect(core.tests, hasLength(4));
        expect(core.connects, isEmpty);
        expect(core.disconnects, 0);
        expect(core.active, 'hop-1');
      },
    );
  });

  testWidgets('Clear all sets Auto and stays connected on the fastest saved route', (
    tester,
  ) async {
    const tempFrag = ProxyChainItem(
      index: 1,
      label: 'Fragment 1',
      hop: ConfigNode(
        id: 'frag-temp',
        protocol: 'vless',
        remark: 'Fragment 1',
        address: '192.0.2.20',
        port: 443,
        rawUri: '',
      ),
      hopDelayMs: 50,
      chainDelayMs: 50,
      speedBytesPerSec: 3 * 1024 * 1024,
      testedAt: 1,
    );
    await runApp(
      tester,
      const AppStateData(
        selectedRouteMode: RouteMode.fragment,
        selectedMode: TunnelMode.localProxy,
        savedBridges: [_bridge],
        fragmentItems: [tempFrag],
        selectedFragmentId: 'frag-temp',
      ),
      active: 'frag-temp',
      (core, until) async {
        await until(() => powerSays('Disconnect'));
        await tester.tap(find.text('Routes').hitTestable());
        await tester.pump(const Duration(milliseconds: 500));
        await tester.tap(find.byKey(const ValueKey('routes_more_menu')));
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 500));
        await tester.tap(find.text('Clear all'));
        await until(() => core.active == 'hop-1');
        expect(core.disconnects, 0);
        expect(core.active, 'hop-1');
        await tester.tap(find.text('Connect').hitTestable());
        await tester.pump(const Duration(milliseconds: 500));
        expect(find.text('Auto'), findsOneWidget);
      },
    );
  });

  test('WARP results are saved, but not a skipped one', () {
    final tests = const WarpTests().update(
      WarpResult.parse([
        {
          'variant': 'wg',
          'endpoint': '188.114.99.230:8854',
          'speedBytesPerSec': 5,
          'testedAt': 7,
        },
        {'variant': 'h2', 'skipped': true, 'error': 'Disconnect to test this one'},
      ]),
      const {},
    );
    final json = jsonEncode(
      AppStateData(warpTests: tests, warpVariant: 'wg').toJson(),
    );
    final saved = AppStateData.fromJson(jsonDecode(json) as Map<String, dynamic>);
    expect(saved.warpVariant, 'wg');
    expect(saved.warpTests.results.keys, ['wg']);
    expect(saved.warpTests.working.single.label, 'WARP WireGuard');
    expect(saved.warpTests.results['wg']!.endpoint, '188.114.99.230:8854');

    // Skipping a variant keeps what is known about it.
    final again = tests.update({'wg': const WarpResult(skipped: true)}, const {});
    expect(again.results['wg']!.speedBytesPerSec, 5);
  });

  testWidgets('Rescan covers every method and Stop ends it', (tester) async {
    await runApp(
      tester,
      const AppStateData(
        selectedRouteMode: RouteMode.bridge,
        selectedMode: TunnelMode.localProxy,
        savedBridges: [_bridge],
        selectedBridgeId: 'hop-1',
      ),
      active: 'hop-1',
      (core, until) async {
        final rescan = find.byKey(const ValueKey('full_scan_button'));
        final stop = find.byKey(const ValueKey('full_scan_stop_button'));
        const before = ['direct', 'cdn', 'fragment', 'warp'];
        await until(() => powerSays('Disconnect'));
        await tester.tap(find.text('Routes').hitTestable());
        await tester.pump(const Duration(milliseconds: 500));

        await tester.tap(rescan);
        await until(() => core.testWaiting);
        expect(core.scans, before);
        core.finishTest('WARP is not reachable on this network');
        await until(() => core.scans.last == 'psiphon' && core.testWaiting);
        core.finishTest('Psiphon could not connect');
        await until(() => core.scans.last == 'vpngate' && core.testWaiting);
        core.finishTest('No VPN Gate server answered');
        await until(() => rescan.evaluate().isNotEmpty);
        expect(core.scans, [
          ...before,
          'psiphon',
          if (kTorSupported) 'tor',
          'bridge',
          'vpngate',
        ]);
        expect(core.active, 'hop-1');

        core.scans.clear();
        for (final tab in ['warp', if (kTorSupported) 'tor']) {
          await tester.tap(find.byKey(ValueKey('route_filter_$tab')));
          await tester.pump(const Duration(milliseconds: 500));
          await tester.tap(rescan);
          await until(() => core.testWaiting);
          await tester.tap(stop);
          await until(() => rescan.evaluate().isNotEmpty);
          expect(core.scans, before);
          core.scans.clear();
        }
      },
    );
  });

  testWidgets('All lists Tor, and its page says why it failed', (tester) async {
    await tester.binding.setSurfaceSize(const Size(360, 640));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    ProxyChainItem? picked;
    Map<String, dynamic> circuit(String id, String middle) => {
      'id': id,
      'relays': [
        {'ip': '203.0.113.7', 'country': 'FR'},
        {'ip': '203.0.113.8', 'country': middle},
        {'ip': '203.0.113.9', 'country': 'DE'},
      ],
    };
    Future<void> show({
      String error = '',
      String active = '',
      String activeMethod = '',
      ProxyChainItem? result,
      WarpTests warp = const WarpTests(),
    }) => tester.pumpWidget(
      MaterialApp(
        theme: ChoriTheme.build(Brightness.dark),
        home: Scaffold(
          body: ChainListPanel(
            chains: const [_bridge],
            progress: const ScanProgress(),
            selectedChain: null,
            selectedRouteMode: RouteMode.bridge,
            activeChainId: active,
            activeTor: activeMethod.isEmpty
                ? null
                : ProxyChainItem.torResult({
                    'method': activeMethod,
                    'speedBytesPerSec': 0,
                    'testedAt': 0,
                    'circuits': [circuit('8', 'NL'), circuit('7', 'SE')],
                  }),
            torResult: result,
            torError: error,
            warpTests: warp,
            sortMode: ChainSortMode.fastest,
            onSortChanged: (_) {},
            onSelectChain: (item) => picked = item,
            onStartScan: () {},
          ),
        ),
      ),
    );
    final row = find.byKey(const ValueKey('route_row_managed-tor'));
    final button = find.byKey(const ValueKey('tor_circuit_button'));

    await show();
    if (!kTorSupported) {
      expect(row, findsNothing);
      return;
    }
    expect(row, findsOneWidget);
    expect(button, findsNothing);
    expect(find.byKey(const ValueKey('route_menu_managed-tor')), findsNothing);
    expect(find.text('Not scanned yet'), findsOneWidget);
    expect(find.text('Not working'), findsNothing);
    expect(find.bySemanticsLabel('Tor, Not scanned'), findsOneWidget);
    await tester.tap(row);
    expect(picked?.isTor, isTrue);

    const reason =
        'Tor is unreachable on this network, directly and over every bridge type';
    await show(
      error: reason,
      warp: const WarpTests(
        results: {'wg': WarpResult(error: 'No gateway', testedAt: 1)},
      ),
    );
    expect(find.text(reason), findsNothing);
    expect(find.bySemanticsLabel('Tor, Not working'), findsOneWidget);
    double top(Finder f) => tester.getTopLeft(f).dy;
    final untested = top(find.text('Not scanned yet'));
    expect(top(find.text('Not working')), lessThan(top(row)));
    expect(top(row), lessThan(untested));
    expect(
      top(find.byKey(const ValueKey('route_row_managed-warp'))),
      lessThan(untested),
    );
    expect(
      top(find.byKey(const ValueKey('route_row_managed-psiphon'))),
      greaterThan(untested),
    );

    await show(
      result: ProxyChainItem.torResult(const {
        'method': 'obfs4',
        'speedBytesPerSec': 2048,
        'testedAt': 1,
      }),
    );
    expect(find.text('Tor obfs4'), findsOneWidget);
    expect(row, findsOneWidget);
    expect(button, findsOneWidget);

    await show(active: 'managed-tor', activeMethod: 'obfs4');
    expect(find.text('Current route'), findsOneWidget);
    expect(find.text('Tor obfs4  In use'), findsOneWidget);
    expect(find.text('Not working'), findsNothing);
    final line = tester.widget<FlagText>(
      find.descendant(of: row, matching: find.byType(FlagText)),
    );
    expect(line.path, ['FR', 'NL', 'DE']);
    expect(line.text, '203.0.113.7');

    // Only the circuit in use, and no way to page to the others.
    await tester.tap(button);
    await tester.pumpAndSettle();
    expect(find.text('Middle relay'), findsOneWidget);
    expect(find.text('NL'), findsOneWidget);
    expect(find.text('SE'), findsNothing);
    expect(find.byTooltip('Next path'), findsNothing);
    await tester.tap(find.byTooltip('Close'));
    await tester.pumpAndSettle();

    await show(error: reason);
    await tester.tap(find.byKey(const ValueKey('route_filter_tor')));
    await tester.pump();
    expect(find.text(reason), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('Re-test all covers every method and Stop ends it', (tester) async {
    await runApp(
      tester,
      AppStateData(
        selectedRouteMode: RouteMode.bridge,
        selectedMode: TunnelMode.localProxy,
        savedBridges: const [_bridge],
        selectedBridgeId: 'hop-1',
        warpTests: _knownRoutes.warp,
        psiphonTest: _knownRoutes.psiphon,
        vpnGateTests: _knownRoutes.vpnGate,
        torResult: _knownRoutes.tor,
      ),
      active: 'hop-1',
      (core, until) async {
        final rescan = find.byKey(const ValueKey('full_scan_button'));
        final stop = find.byKey(const ValueKey('full_scan_stop_button'));
        Future<void> retestAll() async {
          core.scans.clear();
          core.retested.clear();
          await tester.tap(find.byKey(const ValueKey('routes_more_menu')));
          await tester.pump();
          await tester.pump(const Duration(milliseconds: 500));
          await tester.tap(find.text('Re-test all'));
          await until(() => core.retested.isNotEmpty);
        }

        await until(() => powerSays('Disconnect'));
        await tester.tap(find.text('Routes').hitTestable());
        await tester.pump(const Duration(milliseconds: 500));

        await retestAll();
        expect(core.scans, isEmpty);
        core.finishRetest(_bridge, alive: true);
        await until(() => core.testWaiting);
        core._emit('saved_progress', {'phase': 'done', 'running': false});
        core.finishTest('WARP is not reachable on this network');
        await until(() => core.scans.last == 'psiphon' && core.testWaiting);
        core.finishTest('Psiphon could not connect');
        await until(() => core.scans.last == 'vpngate' && core.testWaiting);
        core.finishTest('No VPN Gate server answered');
        await until(() => rescan.evaluate().isNotEmpty);
        expect(core.scans, [
          'warp',
          'psiphon',
          'vpngate',
          if (kTorSupported) 'tor',
        ]);
        expect(core.active, 'hop-1');

        await retestAll();
        core._emit('saved_progress', {
          'phase': 'error',
          'running': false,
          'error': 'failed',
        });
        await until(() => core.testWaiting);
        await tester.tap(stop);
        await until(() => rescan.evaluate().isNotEmpty);
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 600)),
        );
        await tester.pump();
        expect(core.scans, ['warp']);
      },
    );
  });

  testWidgets('Connect during Re-test all ends it and connects', (tester) async {
    await runApp(
      tester,
      AppStateData(
        selectedRouteMode: RouteMode.bridge,
        selectedMode: TunnelMode.localProxy,
        savedBridges: const [_bridge],
        selectedBridgeId: 'hop-1',
        warpTests: _knownRoutes.warp,
        psiphonTest: _knownRoutes.psiphon,
        vpnGateTests: _knownRoutes.vpnGate,
        torResult: _knownRoutes.tor,
      ),
      (core, until) async {
        await until(() => powerSays('Connect'));
        await tester.tap(find.text('Routes').hitTestable());
        await tester.pump(const Duration(milliseconds: 500));
        await tester.tap(find.byKey(const ValueKey('routes_more_menu')));
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 500));
        await tester.tap(find.text('Re-test all'));
        await until(() => core.retested.isNotEmpty);
        core.finishRetest(_bridge, alive: true);
        await until(() => core.testWaiting);

        await tester.tap(find.text('Connect').hitTestable().last);
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 500));
        await tester.tap(power);
        await until(() => core.active == 'hop-1');
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 600)),
        );
        await tester.pump();
        expect(core.scans, ['warp']);
      },
    );
  });

  testWidgets('Rescan goes on to Tor after Auto switches route', (tester) async {
    await runApp(
      tester,
      const AppStateData(
        selectedRouteMode: RouteMode.auto,
        selectedMode: TunnelMode.localProxy,
        savedBridges: [_bridge],
        selectedBridgeId: 'hop-1',
      ),
      active: 'hop-1',
      (core, until) async {
        final rescan = find.byKey(const ValueKey('full_scan_button'));
        await until(() => powerSays('Disconnect'));
        await tester.tap(find.text('Routes').hitTestable());
        await tester.pump(const Duration(milliseconds: 500));

        core.foundBridge = ProxyChainItem(
          index: 2,
          label: 'Bridge 2',
          hop: ConfigNode.fromJson({..._bridge.hop.toJson(), 'id': 'hop-2'}),
          hopDelayMs: 40,
          chainDelayMs: 80,
          speedBytesPerSec: 6000000,
          testedAt: 1,
        );
        await tester.tap(rescan);
        await until(
          () =>
              core.scans.isNotEmpty &&
              core.scans.last == 'warp' &&
              core.testWaiting,
        );
        core.finishTest('WARP is not reachable on this network');
        await until(() => core.scans.last == 'psiphon' && core.testWaiting);
        core.finishTest('Psiphon could not connect');
        await until(
          () =>
              core.active == 'hop-2' &&
              core.scans.last == 'vpngate' &&
              core.testWaiting,
        );
        core.finishTest('No VPN Gate server answered');
        await until(() => rescan.evaluate().isNotEmpty);
        expect(core.scans, [
          'direct',
          'cdn',
          'fragment',
          'warp',
          'psiphon',
          if (kTorSupported) 'tor',
          'bridge',
          'vpngate',
        ]);
        expect(core.active, 'hop-2');
      },
    );
  });

  testWidgets('A method that a disconnect cut short is scanned again', (
    tester,
  ) async {
    await runApp(
      tester,
      const AppStateData(
        selectedRouteMode: RouteMode.bridge,
        selectedMode: TunnelMode.localProxy,
        savedBridges: [_bridge],
        selectedBridgeId: 'hop-1',
      ),
      active: 'hop-1',
      (core, until) async {
        await until(() => powerSays('Disconnect'));
        await tester.tap(find.text('Routes').hitTestable());
        await tester.pump(const Duration(milliseconds: 500));
        await tester.tap(find.byKey(const ValueKey('full_scan_button')));
        await until(() => core.testWaiting);
        await tester.tap(find.text('Connect').hitTestable().last);
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 500));
        await tester.tap(power);
        await until(() => core.disconnects == 1);
        core.finishTest('context canceled');
        await until(
          () => core.scans.where((s) => s == 'warp').length == 2 &&
              core.testWaiting,
        );
        core.finishTest('WARP is not reachable on this network');
        await until(() => core.scans.last == 'psiphon' && core.testWaiting);
        core.finishTest('Psiphon could not connect');
        await until(() => core.scans.last == 'vpngate' && core.testWaiting);
        core.finishTest('No VPN Gate server answered');
        await until(() => core.open == 0 && !core.testWaiting);
      },
    );
  });

  testWidgets('A repeated scan state does not cut Rescan short', (tester) async {
    await runApp(
      tester,
      const AppStateData(
        selectedRouteMode: RouteMode.bridge,
        selectedMode: TunnelMode.localProxy,
        savedBridges: [_bridge],
        selectedBridgeId: 'hop-1',
      ),
      active: 'hop-1',
      (core, until) async {
        final rescan = find.byKey(const ValueKey('full_scan_button'));
        const before = ['direct', 'cdn', 'fragment', 'warp'];
        await until(() => powerSays('Disconnect'));
        await tester.tap(find.text('Routes').hitTestable());
        await tester.pump(const Duration(milliseconds: 500));

        core.bridgesDuringCdn = {'phase': 'stopped', 'running': false};
        await tester.tap(rescan);
        await until(() => core.testWaiting);
        expect(core.scans, before);

        for (final type in ['progress', 'cdn_progress', 'fragment_progress']) {
          core._emit(type, {'phase': 'done', 'running': false});
        }
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 100)),
        );
        await tester.pump(const Duration(milliseconds: 100));
        core.finishTest('WARP is not reachable on this network');
        await until(() => core.scans.contains('psiphon') && core.testWaiting);
        core.finishTest('Psiphon could not connect');
        await until(() => core.scans.last == 'vpngate' && core.testWaiting);
        core.finishTest('No VPN Gate server answered');
        await until(() => rescan.evaluate().isNotEmpty);
        expect(core.scans, [
          ...before,
          'psiphon',
          if (kTorSupported) 'tor',
          'bridge',
          'vpngate',
        ]);
      },
    );
  });

  testWidgets('Connect scan with no routes still scans every method', (
    tester,
  ) async {
    await runApp(
      tester,
      const AppStateData(
        selectedRouteMode: RouteMode.auto,
        selectedMode: TunnelMode.localProxy,
      ),
      (core, until) async {
        await until(() => powerSays('Scan and Connect'));
        await tester.tap(power);
        await until(() => core.scans.contains('warp') && core.testWaiting);
        core.finishTest('WARP is not reachable on this network');
        await until(() => core.scans.contains('psiphon') && core.testWaiting);
        core.finishTest('Psiphon could not connect');
        await until(() => core.scans.last == 'vpngate' && core.testWaiting);
        core.finishTest('No VPN Gate server answered');
        if (kTorSupported) {
          await until(() => core.scans.contains('tor'));
        }
        await until(
          () => find
              .textContaining('No working CDN, Fragment, Bridge, WARP')
              .evaluate()
              .isNotEmpty,
        );
        expect(core.scans, [
          'direct',
          'cdn',
          'fragment',
          'warp',
          'psiphon',
          if (kTorSupported) 'tor',
          'bridge',
          'vpngate',
        ]);
      },
    );
  });

  testWidgets('Routes Scan all auto-connects when only saved routes exist', (
    tester,
  ) async {
    await runApp(
      tester,
      const AppStateData(
        selectedRouteMode: RouteMode.auto,
        selectedMode: TunnelMode.localProxy,
        savedBridges: [_bridge],
      ),
      (core, until) async {
        await until(() => powerSays('Connect'));
        await tester.tap(find.text('Routes').hitTestable());
        await tester.pump(const Duration(milliseconds: 500));
        await tester.tap(find.byKey(const ValueKey('full_scan_button')));
        await until(() => core.scans.contains('warp') && core.testWaiting);
        core._emit('fragment_found', {
          'index': 1,
          'label': 'Fragment 1',
          'hop': {
            'id': 'frag-test-1',
            'protocol': 'vless',
            'remark': 'Fragment 1',
            'address': '192.0.2.10',
            'port': 443,
            'rawUri': '',
          },
          'hopDelayMs': 100,
          'chainDelayMs': 100,
          'speedBytesPerSec': 2 * 1024 * 1024,
          'testedAt': 1,
        });
        await until(() => core.active == 'frag-test-1');
        expect(core.active, 'frag-test-1');
        core.finishTest('WARP is not reachable on this network');
        await until(() => core.scans.contains('psiphon') && core.testWaiting);
        core.finishTest('Psiphon could not connect');
        await until(() => core.scans.last == 'vpngate' && core.testWaiting);
        core.finishTest('No VPN Gate server answered');
        await until(() => find.byKey(const ValueKey('full_scan_button')).evaluate().isNotEmpty);
      },
    );
  });

  testWidgets('Psiphon connects, reports its stage and can be cancelled', (
    tester,
  ) async {
    await runApp(
      tester,
      const AppStateData(
        selectedRouteMode: RouteMode.bridge,
        selectedMode: TunnelMode.localProxy,
        savedBridges: [_bridge],
        selectedBridgeId: 'hop-1',
      ),
      active: 'hop-1',
      (core, until) async {
        ConnectionDeck deck() => tester.widget(find.byType(ConnectionDeck));
        await until(() => powerSays('Disconnect'));

        deck().onRouteModeChanged!(RouteMode.psiphon);
        await until(() => core.warpWaiting && powerSays('Cancel'));
        expect(core.connects.single['chainId'], 'managed-psiphon');
        expect(core.connects.single['direct'], false);
        core.stage('Finding a Psiphon server');
        await until(() => shows('Finding a Psiphon server'));
        await tester.tap(power);
        await until(() => core.cancels == 1 && powerSays('Disconnect'));
        expect(deck().selectedRouteMode, RouteMode.bridge);
        expect(deck().connectError, isEmpty);

        // Picking WARP instead stops a Psiphon start that is still running.
        deck().onRouteModeChanged!(RouteMode.psiphon);
        await until(() => core.warpWaiting);
        deck().onRouteModeChanged!(RouteMode.warp);
        await until(() => core.connects.length == 3 && core.warpWaiting);
        expect(core.cancels, 2);
        core.finishWarp();
        await until(() => core.active == 'managed-warp');

        await until(() => powerSays('Disconnect'));
        deck().onRouteModeChanged!(RouteMode.psiphon);
        await until(() => core.connects.length == 4 && core.warpWaiting);
        core.finishWarp();
        await until(() => core.active == 'managed-psiphon');
        await until(() => powerSays('Disconnect'));
        expect(deck().selectedRouteMode, RouteMode.psiphon);
        expect(shows('Psiphon'), isTrue);
        expect(
          tester
              .widget<Icon>(find.byKey(const ValueKey('route_method_icon')))
              .icon,
          RouteIcons.psiphon,
        );

        await tester.tap(power);
        await until(() => core.disconnects == 1 && powerSays('Connect'));
      },
    );
  });

  test('VPN Gate servers survive a restart', () {
    final tests = const VpnGateTests().start().finish(
      VpnGateTests.parse({
        'results': [
          _relay('a', 'ssl', 90000, ip: '203.0.113.1'),
          _relay('b', 'l2tp', 80000, ip: '203.0.113.2'),
          _relay('c', 'pptp', 70000), // a protocol this version does not know
          _relay('d', 'ssl', 10 * 1024), // too slow to count
        ],
      }),
      7,
    );
    final json = jsonEncode(
      AppStateData(
        selectedRouteMode: RouteMode.vpnGate,
        vpnGateTests: tests,
        vpnGateRelay: tests.working.last.relays.first,
      ).toJson(),
    );
    final saved = AppStateData.fromJson(jsonDecode(json) as Map<String, dynamic>);
    expect(saved.selectedRouteMode, RouteMode.vpnGate);
    expect(saved.vpnGateRelay?.id, 'b.opengw.net/l2tp');
    expect(saved.vpnGateTests.testedAt, 7);
    expect(
      saved.vpnGateTests.working.map((i) => i.label),
      ['a', 'b'],
    );
    expect(saved.vpnGateTests.working.first.speedBytesPerSec, 90000);

    List<String> order(VpnGateRelay? first) => [
      for (final r in saved.vpnGateTests.route(first).relays) r.name,
    ];
    expect(order(null), ['a', 'b']);
    expect(order(saved.vpnGateRelay), ['b', 'a']);
    expect(const VpnGateTests().route(null).relays, isEmpty);
    expect(saved.vpnGateTests.route(null).relayPicked, isFalse);
    expect(saved.vpnGateTests.route(saved.vpnGateRelay).relayPicked, isTrue);

    // A scan that had to stop says why, and does not lose the known servers.
    final stopped = saved.vpnGateTests.start().finish(
      VpnGateTests.parse({'error': 'The scan stopped', 'results': []}),
      9,
    );
    expect(stopped.error, 'The scan stopped');
    expect(stopped.running, isFalse);
    expect(stopped.testedAt, 7);
    expect(stopped.working.length, 2);
  });

  test('VPN Gate keeps only the fastest servers up to maxResults', () {
    final raw = {
      'results': [
        for (var i = 1; i <= 14; i++)
          {
            'host': 's$i.opengw.net',
            'ip': '192.0.2.$i',
            'method': 'ssl',
            'port': 443,
            'delayMs': 50,
            'speedBytesPerSec': i * 100000,
            'testedAt': i,
          },
      ],
      'checked': 14,
      'total': 14,
    };
    final parsed = VpnGateTests.parse(raw, maxResults: VpnGateTests.defaultMaxResults);
    expect(parsed.working, hasLength(VpnGateTests.defaultMaxResults));
    expect(parsed.working.first.speedBytesPerSec, 14 * 100000);
    expect(parsed.working.last.speedBytesPerSec, 5 * 100000);
    expect(parsed.checked, 14);
    expect(parsed.total, 14);

    final custom = VpnGateTests.parse(raw, maxResults: 4);
    expect(custom.working, hasLength(4));
    expect(custom.working.first.speedBytesPerSec, 14 * 100000);
    expect(custom.working.last.speedBytesPerSec, 11 * 100000);
  });

  testWidgets('VPN Gate shows its scan and connects to the chosen server', (
    tester,
  ) async {
    await runApp(
      tester,
      const AppStateData(
        selectedRouteMode: RouteMode.bridge,
        selectedMode: TunnelMode.localProxy,
        savedBridges: [_bridge],
        selectedBridgeId: 'hop-1',
      ),
      (core, until) async {
        final node = find.byKey(const ValueKey('bridge_route_dropdown'));
        bool nodeSays(String name) => find
            .descendant(
              of: node,
              matching: find.byWidgetPredicate(
                (w) => w is FlagText && w.text == name && w.country == 'JP',
              ),
            )
            .evaluate()
            .isNotEmpty;
        await until(() => powerSays('Connect'));
        await tester.tap(find.text('Routes').hitTestable());
        await tester.pump(const Duration(milliseconds: 500));
        await tester.tap(find.byKey(const ValueKey('route_filter_vpnGate')));
        await tester.pump(const Duration(milliseconds: 500));
        expect(shows('No VPN Gate routes yet'), isTrue);

        await tester.tap(find.byKey(const ValueKey('empty_scan_vpnGate')));
        await until(() => core.testWaiting);
        final slow = _relay('slow', 'sstp', 200000, ip: '203.0.113.2');
        core.testingRelays(120, [slow]);
        await until(
          () => shows('Scanning VPN Gate · 120 of 340'),
        );
        core.finishTest({
          'total': 340,
          'checked': 340,
          'results': [
            _relay('fast', 'ssl', 900000, ip: '203.0.113.1'),
            slow,
            _relay('crawling', 'ssl', 9000, ip: '203.0.113.3'),
          ],
        });
        await until(() => shows('fast'));
        expect(shows('Fastest'), isFalse);
        expect(shows('Fastest server'), isFalse);
        expect(shows('crawling'), isFalse);
        final row = find.byKey(
          const ValueKey('route_row_managed-vpngate_slow.opengw.net/sstp'),
        );
        final line = tester.widget<FlagText>(
          find.descendant(of: row, matching: find.byType(FlagText)),
        );
        expect((line.country, line.text), ('JP', '203.0.113.2 · SSTP'));
        for (final text in ['slow', '195.3 KB/s']) {
          expect(
            find.descendant(of: row, matching: find.text(text)),
            findsOneWidget,
          );
        }
        expect(core.connects, isEmpty);

        await tester.tap(row);
        await until(() => powerSays('Connect'));
        await tester.tap(power);
        await until(() => core.warpWaiting && powerSays('Cancel'));
        final connect = core.connects.single;
        expect(connect['chainId'], 'managed-vpngate');
        expect(connect['relayPicked'], true);
        expect(
          [for (final r in connect['relays'] as List) r['host']],
          ['slow.opengw.net', 'fast.opengw.net'],
        );
        core.stage('Connecting to slow');
        await until(() => shows('Connecting to slow'));
        core.finishWarp();
        await until(() => powerSays('Disconnect') && nodeSays('slow'));
        expect(shows('VPN Gate'), isTrue);

        // The core moves to another server and only its status says so.
        core.moveTo(_relay('fast', 'ssl', 0, ip: '203.0.113.1'));
        await until(() => nodeSays('fast'));
        core.moveTo(slow);
        await until(() => nodeSays('slow'));
        core.vpnGateRelay = null;

        // The menu under the method changes the server.
        await tester.tap(node);
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 500));
        Finder option(String text) => find.byWidgetPredicate(
          (w) => w is FlagText && w.text == text && w.country == 'JP',
        );
        expect(option('203.0.113.2 · SSTP · 195.3 KB/s'), findsOneWidget);
        await tester.tap(option('203.0.113.1 · SSL-VPN · 878.9 KB/s'));
        await until(() => core.connects.length == 2 && core.warpWaiting);
        expect(
          (core.connects.last['relays'] as List).first['host'],
          'fast.opengw.net',
        );
        core.finishWarp();
        await until(() => powerSays('Disconnect') && nodeSays('fast'));

        // A picked server that fails is named, not silently replaced.
        ConnectionDeck deck() => tester.widget(find.byType(ConnectionDeck));
        core.vpnGateRelay = _relay('fast', 'ssl', 0, ip: '203.0.113.1');
        deck().onSelectChain!(deck().vpnGateTests.working.last);
        await until(() => core.connects.length == 3 && core.warpWaiting);
        core.finishWarp();
        await until(
          () => shows(
            'slow did not connect. Using fast instead.',
          ),
        );
        expect(nodeSays('fast'), isTrue);
        expect(deck().selectedVpnGateRelay?.ip, '203.0.113.1');
        await tester.pump(const Duration(seconds: 7));
        await tester.pump(const Duration(seconds: 1));
        expect(tester.takeException(), isNull);
      },
    );
  });

  testWidgets('A VPN Gate server is re-tested and removed from its menu', (
    tester,
  ) async {
    final slow = _relay('slow', 'sstp', 200000, ip: '203.0.113.2');
    final fast = _relay('fast', 'ssl', 900000, ip: '203.0.113.1');
    await runApp(
      tester,
      AppStateData(
        selectedRouteMode: RouteMode.vpnGate,
        selectedMode: TunnelMode.localProxy,
        vpnGateTests: VpnGateTests.parse({
          'results': [fast, slow],
          'testedAt': 1,
        }),
        vpnGateRelay: VpnGateRelay.parse(fast),
      ),
      (core, until) async {
        await until(() => powerSays('Connect'));
        await tester.tap(power);
        await until(() => core.warpWaiting);
        core.finishWarp();
        await until(() => powerSays('Disconnect'));
        await tester.tap(find.text('Routes').hitTestable());
        await tester.pump(const Duration(milliseconds: 500));
        await tester.tap(find.byKey(const ValueKey('route_filter_vpnGate')));
        await tester.pump(const Duration(milliseconds: 500));

        Finder row(String name, String method, String text) => find.descendant(
          of: find.byKey(
            ValueKey('route_row_managed-vpngate_$name.opengw.net/$method'),
          ),
          matching: find.text(text),
        );
        Future<void> choose(String id, String action) async {
          await tester.tap(
            find.byKey(ValueKey('route_menu_managed-vpngate_$id')),
          );
          await tester.pumpAndSettle();
          expect(find.text('Save'), findsNothing);
          expect(find.text('Share'), findsNothing);
          await tester.tap(find.text(action));
          await tester.pump(const Duration(milliseconds: 400));
        }

        const slowId = 'slow.opengw.net/sstp', fastId = 'fast.opengw.net/ssl';
        await choose(slowId, 'Re-test');
        await until(() => core.testWaiting);
        expect(core.tests.single['relay'], {
          'host': 'slow.opengw.net',
          'ip': '203.0.113.2',
          'country': 'JP',
          'method': 'sstp',
          'port': 1377,
        });
        await until(() => shows('Re-testing slow'));
        expect(row('slow', 'sstp', 'Scanning'), findsOneWidget);
        expect(find.text('Scanning'), findsOneWidget);
        // Its progress must not pass for the result of a whole scan.
        core.testingRelays(1, [slow]);
        core.finishTest({'total': 1, 'checked': 1, 'results': <Object>[]});
        await until(() => shows('Not working'));
        expect(row('slow', 'sstp', '—'), findsOneWidget);
        expect(row('fast', 'ssl', '878.9 KB/s'), findsOneWidget);

        await choose(slowId, 'Re-test');
        await until(() => core.testWaiting);
        await tester.tap(find.byKey(const ValueKey('method_scan_stop_vpnGate')));
        await until(() => core.cancels == 1 && !shows('Re-testing slow'));
        expect(shows('context canceled'), isFalse);
        expect(shows('Not working'), isTrue);

        await choose(slowId, 'Re-test');
        await until(() => core.testWaiting);
        core.finishTest({
          'results': [
            {...slow, 'speedBytesPerSec': 400000},
          ],
        });
        await until(() => shows('390.6 KB/s'));
        expect(shows('Not working'), isFalse);

        await choose(slowId, 'Remove');
        await until(() => !shows('390.6 KB/s'));
        expect(core.disconnects, 0);

        // The one in use.
        await choose(fastId, 'Remove');
        await until(() => core.disconnects == 1);
        await until(() => shows('No VPN Gate routes yet'));
        final deck = tester.widget<ConnectionDeck>(
          find.byType(ConnectionDeck, skipOffstage: false),
        );
        expect(deck.selectedVpnGateRelay, isNull);
      },
    );
  });

  testWidgets('A WARP option is re-tested over the address on its row', (
    tester,
  ) async {
    await runApp(
      tester,
      AppStateData(
        selectedRouteMode: RouteMode.bridge,
        selectedMode: TunnelMode.localProxy,
        savedBridges: const [_bridge],
        selectedBridgeId: 'hop-1',
        warpTests: WarpTests(
          results: WarpResult.parse(const [
            {
              'variant': 'h2',
              'endpoint': '162.159.198.218:443',
              'speedBytesPerSec': 1048576,
              'testedAt': 1,
            },
            {'variant': 'h3', 'error': 'No WARP gateway answered', 'testedAt': 1},
          ]),
        ),
      ),
      (core, until) async {
        await until(() => powerSays('Connect'));
        await tester.binding.setSurfaceSize(const Size(420, 1100));
        await tester.pump();
        await tester.tap(find.text('Routes').hitTestable());
        await tester.pump(const Duration(milliseconds: 500));
        await tester.tap(find.byKey(const ValueKey('route_filter_warp')));
        await tester.pump(const Duration(milliseconds: 500));

        Finder menu(String variant) =>
            find.byKey(ValueKey('route_menu_managed-warp_$variant'));
        Finder row(String variant, String text) => find.descendant(
          of: find.byKey(ValueKey('route_row_managed-warp_$variant')),
          matching: find.text(text),
        );
        Future<void> retest(String variant) async {
          await tester.tap(menu(variant));
          await tester.pumpAndSettle();
          expect(find.text('Remove'), findsNothing);
          expect(find.text('Save'), findsNothing);
          await tester.tap(find.text('Re-test'));
          await until(() => core.testWaiting);
        }

        // Nothing is known about WireGuard yet.
        expect(menu('wg'), findsNothing);

        await retest('h2');
        expect(core.tests.last['warp'], {
          'variant': 'h2',
          'endpoint': '162.159.198.218:443',
        });
        await until(() => shows('Re-testing WARP HTTP/2'));
        expect(row('h2', 'Scanning'), findsOneWidget);
        core.finishTest({
          'results': [
            {
              'variant': 'h2',
              'endpoint': '162.159.198.218:443',
              'speedBytesPerSec': 2097152,
              'testedAt': 2,
            },
          ],
        });
        await until(() => row('h2', '2.00 MB/s').evaluate().isNotEmpty);
        expect(row('h3', '—'), findsOneWidget);

        // One without an address looks for a gateway.
        await retest('h3');
        expect(core.tests.last['warp'], {'variant': 'h3', 'endpoint': ''});
        core.finishTest({
          'results': [
            {'variant': 'h3', 'skipped': true, 'error': 'x', 'testedAt': 3},
          ],
        });
        await until(
          () => shows('Disconnect from WARP to re-test WARP HTTP/3'),
        );
        expect(row('h2', '2.00 MB/s'), findsOneWidget);
      },
    );
  });

  test('A VPN Gate server that failed its re-test stays failed', () {
    final slow = _relay('slow', 'sstp', 200000);
    final fast = _relay('fast', 'ssl', 900000);
    final id = VpnGateRelay.parse(slow)!.id;
    var tests = VpnGateTests.parse({
      'results': [fast, slow],
      'testedAt': 7,
    });
    tests = tests.replace(
      id,
      VpnGateTests.failedRoute(VpnGateRelay.parse(slow)!),
    );
    final json = jsonEncode(AppStateData(vpnGateTests: tests).toJson());
    final saved = AppStateData.fromJson(
      jsonDecode(json) as Map<String, dynamic>,
    ).vpnGateTests;
    expect([for (final i in saved.working) i.label], ['fast']);
    expect(saved.failed.single.label, 'slow');
    expect(saved.failed.single.failed, isTrue);
    expect(saved.testedAt, 7);
    // Connecting does not fall back to it.
    expect([for (final r in saved.route(null).relays) r.name], ['fast']);

    // A new scan decides again.
    final scan = VpnGateTests.parse({
      'results': [slow],
    });
    expect(saved.start().failed, hasLength(1));
    expect(saved.start().update(scan).failed, isEmpty);
    expect(saved.start().finish(scan, 9).failed, isEmpty);
    expect(saved.replace(id).failed, isEmpty);
  });

  testWidgets('The Psiphon page tests it without connecting', (tester) async {
    await runApp(
      tester,
      const AppStateData(
        selectedRouteMode: RouteMode.bridge,
        selectedMode: TunnelMode.localProxy,
        savedBridges: [_bridge],
        selectedBridgeId: 'hop-1',
      ),
      active: 'hop-1',
      (core, until) async {
        final button = find.byKey(const ValueKey('method_scan_button_psiphon'));
        Future<void> testPsiphon() async {
          await tester.tap(button);
          await tester.pump(const Duration(milliseconds: 500));
        }
        final row = find.byKey(const ValueKey('route_row_managed-psiphon'));
        Finder tile(String status) => find.byWidgetPredicate(
          (w) =>
              w is Semantics &&
              w.key == const ValueKey('route_filter_psiphon') &&
              w.properties.label!.endsWith(', $status'),
        );
        Finder inRow(String text) =>
            find.descendant(of: row, matching: find.text(text));
        Finder inRowServer(String text) => find.descendant(
          of: row,
          matching: find.byWidgetPredicate(
            (w) => w is FlagText && w.text == text,
          ),
        );
        await until(() => powerSays('Disconnect'));
        await tester.tap(find.text('Routes').hitTestable());
        await tester.pump(const Duration(milliseconds: 500));
        expect(row, findsOneWidget);
        await tester.tap(find.byKey(const ValueKey('route_filter_psiphon')));
        await tester.pump(const Duration(milliseconds: 500));
        expect(find.text('Not scanned yet'), findsOneWidget);
        expect(row, findsOneWidget);
        expect(find.text('Scan Psiphon'), findsOneWidget);
        expect(find.byKey(const ValueKey('method_scan_button_psiphon')), findsOneWidget);
        expect(find.byKey(const ValueKey('route_menu_managed-psiphon')), findsNothing);

        await testPsiphon();
        await until(() => core.testWaiting);
        expect(shows('Scanning Psiphon'), isTrue);
        expect(inRow('Scanning'), findsOneWidget);
        expect(tile('Scanning'), findsOneWidget);
        core.stage('Finding a Psiphon server');
        await until(() => shows('Finding a Psiphon server'));
        core.finishTest({
          'transport': 'FRONTED-MEEK-OSSH',
          'speedBytesPerSec': 3 * 1024 * 1024,
          'testedAt': DateTime.now().millisecondsSinceEpoch,
        });
        await until(() => button.evaluate().isNotEmpty);
        expect(inRow('3.00 MB/s'), findsOneWidget);
        expect(inRowServer('Through a CDN'), findsOneWidget);
        expect(tile('1 route'), findsOneWidget);
        expect(shows('Scanned just now'), isTrue);

        await testPsiphon();
        await until(() => core.testWaiting);
        await tester.tap(find.byKey(const ValueKey('method_scan_stop_psiphon')));
        await until(() => button.evaluate().isNotEmpty);
        expect(core.cancels, 1);
        expect(inRow('3.00 MB/s'), findsOneWidget);

        await testPsiphon();
        await until(() => core.testWaiting);
        core.finishTest('No Psiphon server answered');
        await until(() => tile('Not working').evaluate().isNotEmpty);
        expect(find.text('No Psiphon server answered'), findsNothing);
        expect(shows('Not working'), isTrue);
        expect(inRow('—'), findsOneWidget);
        expect(inRow('3.00 MB/s'), findsNothing);
        expect(core.scans, ['psiphon', 'psiphon', 'psiphon']);
        expect(core.connects, isEmpty);

        await tester.tap(row);
        await until(() => core.warpWaiting && powerSays('Cancel'));
        expect(core.connects.single['chainId'], 'managed-psiphon');
        core.finishWarp();
        await until(() => core.active == 'managed-psiphon');
        await tester.tap(find.text('Routes').hitTestable());
        await until(
          () => inRowServer('203.0.113.7 · Through a CDN').evaluate().isNotEmpty,
        );
      },
    );
  });
}
