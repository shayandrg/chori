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
import 'package:chori_connect/widgets/glass.dart';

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

/// Stands in for the core. A WARP or Psiphon connect waits until [finishWarp] or
/// a cancel.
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
  };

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
      case '/api/warp/test' || '/api/psiphon/test':
        scans.add(req.uri.path.contains('warp') ? 'warp' : 'psiphon');
        tests.add(jsonDecode(body) as Map<String, dynamic>);
        _test = Completer<Object>();
        reply = await _test!.future;
        if (reply is String) {
          res.statusCode = 400;
          reply = {'error': reply};
        }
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
                    () => route = v.isWarp ? RouteMode.warp : route,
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
      expect(route, mode);
      expect(find.text('Ready to start $name'), findsOneWidget);
      expect(find.text('Connect'), findsOneWidget);
      expect(
        find.byTooltip('$name connects to the selected exit server'),
        findsOneWidget,
      );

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
      String query = '',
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
            searchQuery: query,
            sortMode: ChainSortMode.fastest,
            onSortChanged: (_) {},
            onSelectChain: (item) => picked = item,
            onShareItem: (_) {},
            onStartScan: () {},
            onOpenImport: () {},
          ),
        ),
      ),
    );
    final row = find.byKey(const ValueKey('route_row_managed-warp'));

    await show();
    final tiles = [
      for (final f in ['all', 'fragment', 'cdn', 'bridge', 'warp', 'psiphon'])
        tester.getSize(find.byKey(ValueKey('route_filter_$f'))),
    ];
    expect(tiles.every((s) => s.width >= 70 && s.height == 32), isTrue);
    // The status is only read out. On screen the tile is just the name.
    expect(find.text('Not tested'), findsNothing);
    expect(find.bySemanticsLabel('WARP, Not tested'), findsOneWidget);
    expect(row, findsNothing);
    expect(find.text('No routes yet'), findsOneWidget);
    await show(mode: RouteMode.warp);
    expect(row, findsOneWidget);
    await show(chains: const [_bridge]);
    expect(row, findsOneWidget);
    await show(chains: const [_bridge], query: 'bridge');
    expect(row, findsNothing);

    await show(mode: RouteMode.warp, active: 'managed-warp');
    expect(find.text('WARP  In use'), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('route_filter_warp')));
    await tester.pumpAndSettle();
    expect(row, findsNothing);
    for (final name in warpVariantNames.values) {
      expect(find.text(name), findsOneWidget);
    }
    expect(find.text('Scan WARP'), findsNothing);
    expect(find.bySemanticsLabel('WARP, In use'), findsOneWidget);
    expect(find.byKey(const ValueKey('full_scan_button')), findsOneWidget);
    expect(find.byKey(const ValueKey('pin_managed-warp')), findsNothing);
    expect(find.byKey(const ValueKey('share_managed-warp')), findsNothing);
    await tester.tap(find.text('MASQUE HTTP/2'));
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
          await tester.tap(find.byKey(ValueKey('route_row_warp_$variant')));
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
        final button = find.byKey(const ValueKey('full_scan_button'));
        Future<void> testWarp() async {
          await tester.tap(find.byKey(const ValueKey('routes_more_menu')));
          await tester.pump();
          await tester.pump(const Duration(milliseconds: 500));
          await tester.tap(find.text('Scan WARP'));
          await tester.pump(const Duration(milliseconds: 500));
        }
        final stop = find.byKey(const ValueKey('full_scan_stop_button'));
        Finder tile(String status) => find.byWidgetPredicate(
          (w) =>
              w is Semantics &&
              w.key == const ValueKey('route_filter_warp') &&
              w.properties.label!.endsWith(', $status'),
        );
        Finder row(String variant, String text) => find.descendant(
          of: find.byKey(ValueKey('route_row_warp_$variant')),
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
        expect(find.text('Not tested'), findsNWidgets(3));

        await testWarp();
        await until(() => core.testWaiting);
        expect(shows('Starting WARP'), isTrue);
        expect(tile('Testing'), findsOneWidget);
        core.testing(['h3', 'wg'], []);
        await until(() => shows('Testing MASQUE HTTP/3, WireGuard'));
        expect(row('h3', 'Testing'), findsOneWidget);
        core.testing(['h3'], [wireGuard]);
        await until(() => row('wg', '3.00 MB/s').evaluate().isNotEmpty);
        expect(row('wg', '188.114.99.230:8854'), findsOneWidget);
        core.finishTest({
          'results': [wireGuard, http3],
        });
        await until(() => button.evaluate().isNotEmpty);
        // A failed one is just its name and a dash.
        expect(row('h3', '—'), findsOneWidget);
        expect(find.text('No WARP gateway answered'), findsNothing);
        expect(row('h3', 'Not tested'), findsNothing);
        expect(tile('1 route'), findsOneWidget);
        expect(tile('3.00 MB/s'), findsNothing);
        expect(shows('Tested just now'), isTrue);
        double top(String v) =>
            tester.getTopLeft(find.byKey(ValueKey('route_row_warp_$v'))).dy;
        expect(top('wg'), lessThan(top('h3')));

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
        expect(find.text('Not tested'), findsNWidgets(3));

        expect(core.tests, hasLength(4));
        expect(core.connects, isEmpty);
        expect(core.disconnects, 0);
        expect(core.active, 'hop-1');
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
        const before = ['direct', 'cdn', 'fragment', 'bridge', 'warp'];
        await until(() => powerSays('Disconnect'));
        await tester.tap(find.text('Routes').hitTestable());
        await tester.pump(const Duration(milliseconds: 500));

        await tester.tap(rescan);
        await until(() => core.testWaiting);
        expect(core.scans, before);
        core.finishTest('WARP is not reachable on this network');
        await until(() => core.scans.last == 'psiphon' && core.testWaiting);
        core.finishTest('Psiphon could not connect');
        await until(() => rescan.evaluate().isNotEmpty);
        expect(core.scans, [
          ...before,
          'psiphon',
          if (Platform.isWindows) 'tor',
        ]);
        expect(core.active, 'hop-1');

        core.scans.clear();
        for (final tab in ['warp', if (Platform.isWindows) 'tor']) {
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

  testWidgets('All lists Tor and says why it failed', (tester) async {
    await tester.binding.setSurfaceSize(const Size(360, 640));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    ProxyChainItem? picked;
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
            activeTorMethod: activeMethod,
            torResult: result,
            torError: error,
            warpTests: warp,
            searchQuery: '',
            sortMode: ChainSortMode.fastest,
            onSortChanged: (_) {},
            onSelectChain: (item) => picked = item,
            onStartScan: () {},
            onOpenImport: () {},
          ),
        ),
      ),
    );
    final row = find.byKey(const ValueKey('route_row_managed-tor'));
    final circuit = find.byKey(const ValueKey('tor_circuit_button'));

    await show();
    if (!Platform.isWindows) {
      expect(row, findsNothing);
      return;
    }
    expect(row, findsOneWidget);
    expect(circuit, findsNothing);
    expect(find.byKey(const ValueKey('pin_managed-tor')), findsNothing);
    expect(find.text('Not tested yet'), findsOneWidget);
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
    expect(find.text(reason), findsOneWidget);
    expect(find.bySemanticsLabel('Tor, Not working'), findsOneWidget);
    double top(Finder f) => tester.getTopLeft(f).dy;
    final untested = top(find.text('Not tested yet'));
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
    expect(circuit, findsOneWidget);

    await show(active: 'managed-tor', activeMethod: 'obfs4');
    expect(row, findsNothing);
    expect(tester.takeException(), isNull);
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
        await until(() => core.active == 'hop-2' && core.testWaiting);
        core.finishTest('WARP is not reachable on this network');
        await until(() => core.scans.last == 'psiphon' && core.testWaiting);
        core.finishTest('Psiphon could not connect');
        await until(() => rescan.evaluate().isNotEmpty);
        expect(core.scans, [
          'direct',
          'cdn',
          'fragment',
          'bridge',
          'warp',
          'psiphon',
          if (Platform.isWindows) 'tor',
        ]);
        expect(core.active, 'hop-2');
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
        const before = ['direct', 'cdn', 'fragment', 'bridge', 'warp'];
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
        await until(() => rescan.evaluate().isNotEmpty);
        expect(core.scans, [
          ...before,
          'psiphon',
          if (Platform.isWindows) 'tor',
        ]);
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
          find.byKey(const ValueKey('managed_route_icon')),
          findsOneWidget,
        );

        await tester.tap(power);
        await until(() => core.disconnects == 1 && powerSays('Connect'));
      },
    );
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
        final button = find.byKey(const ValueKey('full_scan_button'));
        Future<void> testPsiphon() async {
          await tester.tap(find.byKey(const ValueKey('routes_more_menu')));
          await tester.pump();
          await tester.pump(const Duration(milliseconds: 500));
          await tester.tap(find.text('Scan Psiphon'));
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
        await until(() => powerSays('Disconnect'));
        await tester.tap(find.text('Routes').hitTestable());
        await tester.pump(const Duration(milliseconds: 500));
        expect(row, findsOneWidget);
        await tester.tap(find.byKey(const ValueKey('route_filter_psiphon')));
        await tester.pump(const Duration(milliseconds: 500));
        expect(inRow('Not tested'), findsOneWidget);
        expect(find.text('Scan Psiphon'), findsNothing);
        expect(find.byKey(const ValueKey('pin_managed-psiphon')), findsNothing);
        expect(find.byKey(const ValueKey('share_managed-psiphon')), findsNothing);

        await testPsiphon();
        await until(() => core.testWaiting);
        expect(inRow('Starting Psiphon'), findsOneWidget);
        expect(tile('Testing'), findsOneWidget);
        core.stage('Finding a Psiphon server');
        await until(() => inRow('Finding a Psiphon server').evaluate().isNotEmpty);
        core.finishTest({
          'transport': 'FRONTED-MEEK-OSSH',
          'speedBytesPerSec': 3 * 1024 * 1024,
          'testedAt': DateTime.now().millisecondsSinceEpoch,
        });
        await until(() => button.evaluate().isNotEmpty);
        expect(inRow('3.00 MB/s'), findsOneWidget);
        expect(inRow('Reached through a CDN'), findsOneWidget);
        expect(tile('1 route'), findsOneWidget);
        expect(shows('Tested just now'), isTrue);

        await testPsiphon();
        await until(() => core.testWaiting);
        await tester.tap(find.byKey(const ValueKey('full_scan_stop_button')));
        await until(() => button.evaluate().isNotEmpty);
        expect(core.cancels, 1);
        expect(inRow('3.00 MB/s'), findsOneWidget);

        await testPsiphon();
        await until(() => core.testWaiting);
        core.finishTest('No Psiphon server answered');
        await until(() => tile('Not working').evaluate().isNotEmpty);
        expect(find.text('No Psiphon server answered'), findsNothing);
        expect(inRow('Not tested'), findsNothing);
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
          () => inRow('203.0.113.7 through a CDN').evaluate().isNotEmpty,
        );
      },
    );
  });
}
