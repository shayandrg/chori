import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:chori_connect/main.dart';
import 'package:chori_connect/models/models.dart';
import 'package:chori_connect/services/app_storage.dart';
import 'package:chori_connect/services/core_client.dart';
import 'package:chori_connect/services/daemon_launcher.dart';
import 'package:chori_connect/services/desktop_tray.dart';
import 'package:chori_connect/widgets/chain_list_panel.dart';
import 'package:chori_connect/widgets/config_sheet.dart';
import 'package:chori_connect/widgets/connection_deck.dart';

import 'frame_count.dart';

ProxyChainItem _bridge(int n, {int speed = 0, int testedAt = 1}) =>
    ProxyChainItem(
      index: n,
      label: 'Bridge $n',
      hop: ConfigNode(
        id: 'b$n',
        protocol: 'vless',
        remark: 'Hop-$n',
        address: '198.51.100.$n',
        port: 443,
        rawUri: 'vless://id@198.51.100.$n:443#Hop-$n',
      ),
      hopDelayMs: 70,
      chainDelayMs: 140,
      speedBytesPerSec: speed,
      testedAt: testedAt,
    );

const _off = EngineStatus(platform: 'windows', isElevated: true);
const _blocked = EngineStatus(
  platform: 'windows',
  isElevated: true,
  mode: TunnelMode.tun,
  killSwitchActive: true,
  killSwitchLocked: true,
);

typedef _Connect = ({String id, TunnelMode mode, List<String>? apps});

/// Answers a connect or disconnect at once, or once its gate opens.
class _FakeCore extends CoreClient {
  _FakeCore(this.status) : super(const DaemonEndpoint(port: 1, token: 't'));

  EngineStatus status;
  final connects = <_Connect>[];
  final forgotten = <String>[];
  int disconnects = 0;
  int savedRetestStops = 0;
  final retested = <ProxyChainItem>[];
  bool failing = false;
  Completer<void>? connectGate;
  Completer<void>? disconnectGate;

  late void Function(ScanProgress) progress;
  late void Function(ProxyChainItem) found;
  late void Function(List<ProxyChainItem>) snapshot;
  late void Function(DirectSpeedStatus) directSpeed;
  late void Function(ScanProgress) savedProgress;
  late void Function(EngineStatus) report;
  late void Function(ScanProgress) fragmentProgress;
  late void Function(List<ProxyChainItem>) fragmentSnapshot;
  late void Function(ScanProgress) cdnProgress;

  /// The routes of each pick, and what the next picks answer.
  final picks = <List<String>>[];
  final pickAnswers = <String>[];

  /// Every test and scan that was asked for, in order.
  final calls = <String>[];
  bool scansHang = false;
  WarpResult? warpAnswer;

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);

  @override
  Future<EngineStatus> getStatus() async => status;

  @override
  void listenEvents({
    required void Function(ScanProgress) onProgress,
    required void Function(ProxyChainItem) onChainFound,
    required void Function(List<ProxyChainItem>) onChainsSnapshot,
    void Function(ScanProgress)? onCdnProgress,
    void Function(ProxyChainItem)? onCdnFound,
    void Function(List<ProxyChainItem>)? onCdnSnapshot,
    void Function(ScanProgress)? onFragmentProgress,
    void Function(ProxyChainItem)? onFragmentFound,
    void Function(List<ProxyChainItem>)? onFragmentSnapshot,
    void Function(DirectSpeedStatus)? onDirectSpeed,
    void Function(TorScanProgress)? onTorScan,
    void Function(String)? onConnectStage,
    void Function(Map<String, WarpResult>, Set<String>)? onWarpTest,
    void Function(VpnGateTests)? onVpnGateTest,
    void Function(ScanProgress)? onSavedProgress,
    void Function(ProxyChainItem, bool)? onSavedItemTested,
    void Function(GeoDataStatus)? onGeoDataStatus,
    required void Function(EngineStatus) onStatus,
    required void Function(Object) onError,
  }) {
    progress = onProgress;
    found = onChainFound;
    snapshot = onChainsSnapshot;
    directSpeed = onDirectSpeed!;
    savedProgress = onSavedProgress!;
    report = onStatus;
    fragmentProgress = onFragmentProgress!;
    fragmentSnapshot = onFragmentSnapshot!;
    cdnProgress = onCdnProgress!;
  }

  @override
  Future<EngineStatus> connect({
    required ProxyChainItem chain,
    required TunnelMode mode,
    required String mainConfigUri,
    int torScanLimit = 0,
    int torSpeedTimeoutMs = 0,
    bool direct = false,
    int proxyPort = 2020,
    bool allowLan = true,
    String dnsServer = '1.1.1.1',
    RoutingConfig? routing,
    List<String>? selectedApps,
  }) async {
    connects.add((id: chain.hop.id, mode: mode, apps: selectedApps));
    await connectGate?.future;
    if (failing) throw const CoreApiException('no network');
    return status = EngineStatus(
      connected: true,
      mode: mode,
      platform: 'windows',
      isElevated: true,
      activeChainId: chain.hop.id,
    );
  }

  @override
  Future<EngineStatus> disconnect() async {
    disconnects++;
    await disconnectGate?.future;
    return status = _off;
  }

  @override
  Future<({String id, List<String> failed})> pickRoute({
    required List<ProxyChainItem> items,
    required String mainConfigUri,
  }) async {
    final ids = [for (final item in items) item.hop.id];
    picks.add(ids);
    calls.add('pick');
    final id = pickAnswers.isEmpty ? '' : pickAnswers.removeAt(0);
    return (id: id, failed: ids.where((other) => other != id).toList());
  }

  @override
  Future<void> startFragmentScan({
    int pingWorkers = 1,
    int speedWorkers = 1,
    int pingTimeoutMs = 0,
    int speedTimeoutMs = 0,
    String layer = '',
    List<ProxyChainItem> items = const [],
  }) async {
    calls.add('fragment');
    if (!scansHang) fragmentProgress(const ScanProgress(phase: 'done'));
  }

  @override
  Future<void> startCdnScan({
    int pingWorkers = 8,
    int speedWorkers = 1,
    int pingTimeoutMs = 0,
    int speedTimeoutMs = 0,
    List<ProxyChainItem> items = const [],
  }) async {
    calls.add('cdn');
    if (!scansHang) cdnProgress(const ScanProgress(phase: 'done'));
  }

  @override
  Future<Map<String, WarpResult>> testWarp({
    required String mainConfigUri,
    int speedTimeoutMs = 0,
    WarpRoute? only,
  }) async {
    calls.add('warp');
    final answer = warpAnswer;
    if (answer == null) throw const CoreApiException('no gateway answered');
    return {'masque': answer};
  }

  @override
  Future<PsiphonTest> testPsiphon({
    required String mainConfigUri,
    int speedTimeoutMs = 0,
  }) async {
    calls.add('psiphon');
    throw const CoreApiException('no server answered');
  }

  @override
  Future<VpnGateTests> testVpnGate({
    required String mainConfigUri,
    int speedTimeoutMs = 0,
    int maxResults = 0,
    VpnGateRelay? only,
  }) async {
    calls.add('vpngate');
    return const VpnGateTests();
  }

  @override
  Future<ProxyChainItem> scanTor({
    required String mainConfigUri,
    required int limit,
    int speedTimeoutMs = 0,
  }) async {
    calls.add('tor');
    throw const CoreApiException('Tor did not start');
  }

  @override
  Future<void> cancelStart() async {}

  @override
  Future<void> stopTorScan() async {}

  @override
  Future<void> forgetRoutes(List<String> ids) async => forgotten.addAll(ids);

  @override
  Future<void> stopSavedRetest() async => savedRetestStops++;

  @override
  Future<void> stopDirectSpeedTest() async {}

  @override
  Future<void> stopCdnScan() async {
    calls.add('stop cdn');
    cdnProgress(const ScanProgress(phase: 'stopped'));
  }

  @override
  Future<void> stopFragmentScan() async {
    calls.add('stop fragment');
    fragmentProgress(const ScanProgress(phase: 'stopped'));
  }

  @override
  Future<void> stopScan() async {}

  @override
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
    retested.addAll(items);
    if (items.isNotEmpty) return;
    calls.add('bridge');
    if (!scansHang) progress(const ScanProgress(phase: 'done'));
  }

  @override
  Future<GeoDataStatus> setGeoDataConfig(GeoDataConfig config) async =>
      const GeoDataStatus();

  @override
  Future<ConfigNode> parseMainConfig(String uri) async => _bridge(1).hop;

  @override
  Future<void> reconcileSystemProxy({
    required bool expectSystemProxy,
    required int proxyPort,
  }) async {}
}

class _FakeLauncher extends DaemonLauncher {
  @override
  Future<DaemonEndpoint> start({bool linuxTunnel = false}) async =>
      const DaemonEndpoint(port: 2, token: 'u');

  @override
  Future<void> stop() async {}
}

void main() {
  Future<void> settle(WidgetTester tester, [int ms = 200]) async {
    await tester.pump(Duration(milliseconds: ms));
    await tester.pump(const Duration(milliseconds: 200));
  }

  Future<(_FakeCore, _FakeLauncher, MemoryAppStorage)> open(
    WidgetTester tester, {
    EngineStatus status = _off,
    RouteMode route = RouteMode.bridge,
    bool wasConnected = false,
    bool failing = false,
    List<ProxyChainItem> fragments = const [],
    AppSettingsData settings = const AppSettingsData(),
  }) async {
    await tester.binding.setSurfaceSize(const Size(420, 760));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final core = _FakeCore(status)..failing = failing;
    final launcher = _FakeLauncher();
    final storage = MemoryAppStorage(
      AppStateData(
        settings: settings,
        bridges: [_bridge(1, speed: 1000), _bridge(2, speed: 900)],
        fragmentItems: fragments,
        selectedBridgeId: 'b1',
        selectedRouteMode: route,
        selectedMode: TunnelMode.tun,
        selectedApps: const ['browser.exe'],
        wasConnected: wasConnected,
      ),
    );
    await tester.pumpWidget(
      ChoriConnectApp(
        clientOverride: core,
        launcherOverride: launcher,
        storageOverride: storage,
        isMobileOverride: false,
      ),
    );
    final deck = find.byType(ConnectionDeck);
    for (var i = 0; i < 60 && deck.evaluate().isEmpty; i++) {
      // Starting up reads the real startup setting.
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 20)),
      );
      await tester.pump(const Duration(milliseconds: 20));
    }
    await settle(tester);
    return (core, launcher, storage);
  }

  T widgetOf<T extends Widget>(WidgetTester tester) =>
      tester.widget<T>(find.byType(T, skipOffstage: false));

  Future<void> pressConnect(WidgetTester tester) async {
    await tester.tap(find.byKey(const ValueKey('power_connect_button')));
    await settle(tester);
  }

  Future<void> pickModeInTray(WidgetTester tester, TunnelMode mode) async {
    await tester.binding.defaultBinaryMessenger.handlePlatformMessage(
      DesktopTrayService.channel.name,
      const StandardMethodCodec().encodeMethodCall(
        MethodCall('onTunnelModeSelected', mode.wireValue),
      ),
      (_) {},
    );
    await settle(tester);
  }

  testWidgets('A scan does not redraw the window at the speed of the screen', (
    tester,
  ) async {
    final (core, _, _) = await open(tester);
    // The change to a new state is animated at full speed for a moment.
    Future<void> rest() async {
      for (var i = 0; i < 10; i++) {
        await settle(tester);
      }
    }

    core.progress(
      const ScanProgress(phase: 'speed_test', running: true, totalUnique: 100),
    );
    for (final tab in ['nav_scan', 'nav_connect', 'nav_settings']) {
      await tester.tap(find.byKey(ValueKey(tab)));
      await rest();
      expect(await framesPerSecond(tester), inInclusiveRange(20, 27));

      // Ten found routes a second add their own frames and nothing more.
      final frames = await framesPerSecond(
        tester,
        onStep: (step) {
          if (step % 25 == 0) core.found(_bridge(3 + step % 7, speed: step));
        },
      );
      expect(frames, inInclusiveRange(20, 40), reason: tab);
    }
    core.progress(const ScanProgress(phase: 'done'));
    await rest();
    expect(await framesPerSecond(tester), lessThan(3));
  });

  testWidgets('A route picked while another starts is connected next', (
    tester,
  ) async {
    final (core, _, storage) = await open(tester);
    core.connectGate = Completer();
    await pressConnect(tester);
    expect(core.connects.map((c) => c.id), ['b1']);

    widgetOf<ChainListPanel>(tester).onSelectChain(_bridge(2));
    await settle(tester);
    core.connectGate!.complete();
    await settle(tester);
    expect(core.connects.map((c) => c.id), ['b1', 'b2']);
    expect(core.status.activeChainId, 'b2');
    expect((await storage.load()).selectedBridgeId, 'b2');
  });

  testWidgets('Going back to the route that is starting does not repeat it', (
    tester,
  ) async {
    final (core, _, _) = await open(tester);
    core.connectGate = Completer();
    await pressConnect(tester);
    widgetOf<ChainListPanel>(tester).onSelectChain(_bridge(1));
    await settle(tester);
    core.connectGate!.complete();
    await settle(tester);
    expect(core.connects.map((c) => c.id), ['b1']);
  });

  testWidgets('A mode picked in the tray while connecting is used', (
    tester,
  ) async {
    final (core, _, storage) = await open(tester);
    core.connectGate = Completer();
    await pressConnect(tester);
    await pickModeInTray(tester, TunnelMode.localProxy);
    core.connectGate!.complete();
    await settle(tester);
    expect(core.connects.map((c) => c.mode), [
      TunnelMode.tun,
      TunnelMode.localProxy,
    ]);
    expect((await storage.load()).selectedMode, TunnelMode.localProxy);
  });

  testWidgets('A faster route found during a disconnect does not reconnect', (
    tester,
  ) async {
    final (core, _, _) = await open(tester, route: RouteMode.auto);
    await pressConnect(tester);
    expect(core.connects.length, 1);
    core.progress(const ScanProgress(phase: 'speed_test', running: true));
    await settle(tester);

    core.disconnectGate = Completer();
    widgetOf<ConnectionDeck>(tester).onToggleConnect();
    await settle(tester);
    expect(core.disconnects, 1);
    core.found(_bridge(3, speed: 90000000));
    await settle(tester);
    core.disconnectGate!.complete();
    await settle(tester);
    expect(core.connects.length, 1);
    expect(core.status.connected, isFalse);
  });

  EngineStatus broken(
    String id, [
    RouteTrouble trouble = RouteTrouble.dead,
  ]) => EngineStatus(
    connected: true,
    trouble: trouble,
    mode: TunnelMode.tun,
    platform: 'windows',
    isElevated: true,
    activeChainId: id,
  );

  ProxyChainItem fragment(String id, {int speed = 200, int? testedAt}) =>
      ProxyChainItem(
        index: 100,
        label: 'Fragment $id',
        hop: ConfigNode.fromJson({
          'id': 'frag-$id',
          'protocol': 'vless',
          'remark': id,
          'address': '198.51.100.9',
          'port': 2087,
          'fragment': const {'layer': 'tls', 'tlsMode': 'sni_split'},
        }),
        hopDelayMs: 300,
        chainDelayMs: 300,
        speedBytesPerSec: speed,
        testedAt: testedAt ?? DateTime.now().millisecondsSinceEpoch + 60000,
      );

  final notice = find.byKey(const ValueKey('route_trouble_notice'));
  Finder says(String text) =>
      find.descendant(of: notice, matching: find.textContaining(text));
  String title(WidgetTester tester) => tester
      .widget<Text>(find.byKey(const ValueKey('connect_status_title')))
      .data!;

  testWidgets('Auto leaves a route that carries nothing', (tester) async {
    final (core, _, _) = await open(tester, route: RouteMode.auto);
    await pressConnect(tester);
    expect(core.connects.map((c) => c.id), ['b1']);
    expect(notice, findsNothing);

    core.pickAnswers.add('b2');
    core.report(broken('b1'));
    await settle(tester);
    expect(core.picks, [
      ['b2'],
    ]);
    expect(core.connects.map((c) => c.id), ['b1', 'b2']);
    expect(core.connects.last.mode, TunnelMode.tun);
    expect(core.disconnects, 0);
    expect(core.calls, ['pick']);
    expect(notice, findsNothing);
    expect(find.textContaining('Now using Bridge'), findsOneWidget);

    // The fast route that carried nothing must not win again.
    core.progress(const ScanProgress(phase: 'speed_test', running: true));
    core.found(_bridge(3, speed: 500));
    await settle(tester);
    expect(core.connects.length, 2);

    // A test that passed later clears it.
    core.found(
      _bridge(
        1,
        speed: 1000,
        testedAt: DateTime.now().millisecondsSinceEpoch + 60000,
      ),
    );
    await settle(tester);
    expect(core.connects.map((c) => c.id), ['b1', 'b2', 'b1']);
  });

  testWidgets('Auto keeps its route while the internet is down', (
    tester,
  ) async {
    final (core, _, _) = await open(tester, route: RouteMode.auto);
    await pressConnect(tester);
    core.report(broken('b1', RouteTrouble.offline));
    await settle(tester);
    await tester.pump(const Duration(minutes: 5));
    expect(core.calls, isEmpty);
    expect(core.connects.length, 1);
    expect(title(tester), 'No internet');
    expect(says('Your internet is down'), findsOneWidget);
    expect(says('time.ir and digikala.com'), findsOneWidget);
    expect(find.byKey(const ValueKey('find_route_button')), findsNothing);

    core.report(core.status);
    await settle(tester);
    expect(title(tester), 'Connected');
    expect(notice, findsNothing);
  });

  testWidgets('A search ends when the internet goes down', (tester) async {
    final (core, _, storage) = await open(
      tester,
      route: RouteMode.auto,
      fragments: [fragment('old', testedAt: 1)],
    );
    await pressConnect(tester);
    core.scansHang = true;
    core.report(broken('b1'));
    await settle(tester);
    expect(core.calls, ['pick', 'bridge']);
    core.report(broken('b1', RouteTrouble.offline));
    await settle(tester, 700);
    core.progress(const ScanProgress(phase: 'stopped'));
    await settle(tester, 700);
    await tester.pump(const Duration(minutes: 5));
    expect(core.calls, ['pick', 'bridge']);
    expect(core.connects.length, 1);
    expect(says('Your internet is down'), findsOneWidget);
    // The bridges from before are back.
    expect((await storage.load()).bridges.map((r) => r.hop.id), ['b1', 'b2']);
  });

  testWidgets('Auto tests its own method first, then all others', (
    tester,
  ) async {
    final (core, _, storage) = await open(
      tester,
      route: RouteMode.auto,
      fragments: [
        fragment('1', speed: 9000, testedAt: 1),
        fragment('2', speed: 10, testedAt: 1),
      ],
    );
    await pressConnect(tester);
    expect(core.connects.map((c) => c.id), ['frag-1']);

    core.scansHang = true;
    core.report(broken('frag-1'));
    await settle(tester);
    expect(title(tester), 'Finding a route');
    expect(says('No data gets through this route'), findsOneWidget);
    expect(says('Testing Fragment now'), findsOneWidget);
    core.scansHang = false;
    core.fragmentProgress(const ScanProgress(phase: 'done'));
    for (var i = 0; i < 20; i++) {
      await settle(tester);
    }
    expect(core.calls, [
      'pick',
      'fragment',
      'pick',
      'cdn',
      'warp',
      'psiphon',
      'vpngate',
      'tor',
      'bridge',
    ]);
    expect(core.picks, [
      ['frag-2'],
      ['b1', 'b2'],
    ]);
    expect(core.connects.length, 1);
    expect(core.disconnects, 0);

    // Nothing works, and the routes from before are still there.
    expect(title(tester), 'Route not working');
    expect(says('It tries again at'), findsOneWidget);
    final saved = await storage.load();
    expect(saved.fragmentItems.length, 2);
    expect(saved.bridges.length, 2);

    // The next search starts by itself and leaves the bridge scan out.
    core.calls.clear();
    core.pickAnswers.addAll(['', 'b2']);
    await tester.pump(const Duration(minutes: 2));
    for (var i = 0; i < 5; i++) {
      await settle(tester);
    }
    expect(core.calls, ['pick', 'fragment', 'pick']);
    expect(core.connects.map((c) => c.id), ['frag-1', 'b2']);
    expect((await storage.load()).selectedRouteMode, RouteMode.auto);
  });

  testWidgets('Auto takes the first route a scan finds', (tester) async {
    final (core, _, storage) = await open(
      tester,
      route: RouteMode.auto,
      fragments: [fragment('1', speed: 9000, testedAt: 1)],
    );
    await pressConnect(tester);
    core.scansHang = true;
    // With a little traffic left, a quick test would prove nothing.
    core.report(broken('frag-1', RouteTrouble.weak));
    await settle(tester);
    expect(core.calls, ['fragment']);
    expect(says('Almost no data gets through'), findsOneWidget);

    core.fragmentProgress(
      const ScanProgress(phase: 'speed_test', running: true),
    );
    core.fragmentSnapshot([fragment('new')]);
    await settle(tester, 400);
    // Slower than the failed one, and still taken.
    expect(core.connects.map((c) => c.id), ['frag-1', 'frag-new']);
    expect(notice, findsNothing);

    // The scan goes on and may still find a faster one.
    core.fragmentSnapshot([fragment('new'), fragment('faster', speed: 5000)]);
    await settle(tester);
    expect(core.connects.last.id, 'frag-faster');
    core.fragmentProgress(const ScanProgress(phase: 'done'));
    await settle(tester, 500);
    expect(core.calls, ['fragment']);
    expect((await storage.load()).selectedRouteMode, RouteMode.auto);
  });

  testWidgets('A scan without results does not hold up the search', (
    tester,
  ) async {
    final (core, _, _) = await open(
      tester,
      route: RouteMode.auto,
      fragments: [fragment('1', speed: 9000, testedAt: 1)],
    );
    await pressConnect(tester);
    core.scansHang = true;
    core.report(broken('frag-1', RouteTrouble.weak));
    for (var i = 0; i < 190; i++) {
      await settle(tester);
    }
    expect(core.calls, ['fragment', 'stop fragment', 'cdn']);
    core.report(core.status);
    await settle(tester, 700);
  });

  testWidgets('Auto stays on when it lands on WARP', (tester) async {
    final (core, _, storage) = await open(
      tester,
      route: RouteMode.auto,
      fragments: [fragment('1', speed: 9000, testedAt: 1)],
    );
    await pressConnect(tester);
    core.warpAnswer = WarpResult(
      endpoint: '198.51.100.7:443',
      speedBytesPerSec: 700,
      testedAt: DateTime.now().millisecondsSinceEpoch + 60000,
    );
    core.report(broken('frag-1', RouteTrouble.weak));
    for (var i = 0; i < 6; i++) {
      await settle(tester);
    }
    expect(core.calls, ['fragment', 'cdn', 'warp']);
    expect(core.connects.last.id, ProxyChainItem.warp.hop.id);
    expect(widgetOf<ConnectionDeck>(tester).selectedChain!.isWarp, isTrue);
    expect((await storage.load()).selectedRouteMode, RouteMode.auto);

    // A slower route does not replace it.
    core.progress(const ScanProgress(phase: 'speed_test', running: true));
    core.found(
      _bridge(
        4,
        speed: 100,
        testedAt: DateTime.now().millisecondsSinceEpoch + 60000,
      ),
    );
    await settle(tester);
    expect(core.connects.last.id, ProxyChainItem.warp.hop.id);

    // A faster route that fails to connect must not turn Auto off.
    core.failing = true;
    core.found(
      _bridge(
        3,
        speed: 90000,
        testedAt: DateTime.now().millisecondsSinceEpoch + 60000,
      ),
    );
    await settle(tester);
    expect(core.connects.last.id, 'b3');
    expect((await storage.load()).selectedRouteMode, RouteMode.auto);
  });

  testWidgets('A route the user picked stays until they switch to Auto', (
    tester,
  ) async {
    final (core, _, storage) = await open(tester);
    await pressConnect(tester);
    core.report(broken('b1'));
    await settle(tester);
    await tester.pump(const Duration(minutes: 5));
    expect(core.calls, isEmpty);
    expect(core.connects.length, 1);
    expect(title(tester), 'Route not working');
    expect(says('does not change a route you picked'), findsOneWidget);

    core.pickAnswers.add('b2');
    await tester.tap(find.text('Switch to Auto'));
    await settle(tester);
    expect(core.calls, ['pick']);
    expect(core.connects.map((c) => c.id), ['b1', 'b2']);
    expect((await storage.load()).selectedRouteMode, RouteMode.auto);
  });

  testWidgets('Disconnecting ends the search', (tester) async {
    final (core, _, _) = await open(
      tester,
      route: RouteMode.auto,
      fragments: [fragment('1', speed: 9000, testedAt: 1)],
    );
    await pressConnect(tester);
    core.scansHang = true;
    core.report(broken('frag-1'));
    await settle(tester);
    widgetOf<ConnectionDeck>(tester).onToggleConnect();
    await settle(tester, 700);
    await tester.pump(const Duration(minutes: 20));
    expect(core.calls, ['fragment', 'stop fragment']);
    expect(core.connects.length, 1);
    expect(notice, findsNothing);
  });

  testWidgets('A core that died during tests leaves none of them running', (
    tester,
  ) async {
    final (core, launcher, _) = await open(tester);
    core
      ..directSpeed(
        const DirectSpeedStatus(running: true, speedBytesPerSec: 5, testedAt: 7),
      )
      ..savedProgress(const ScanProgress(phase: 'real_ping', running: true));
    await settle(tester);
    expect(widgetOf<ChainListPanel>(tester).directSpeed.running, isTrue);

    launcher.onDied!();
    await settle(tester);
    final panel = widgetOf<ChainListPanel>(tester);
    expect(panel.directSpeed.running, isFalse);
    expect(panel.directSpeed.testedAt, 7);
    expect(panel.savedProgress.running, isFalse);
    expect(core.endpoint.port, 2);
  });

  testWidgets('Connect works while saved routes are tested again', (
    tester,
  ) async {
    final (core, _, _) = await open(tester);
    core.savedProgress(const ScanProgress(phase: 'real_ping', running: true));
    await settle(tester);
    expect(
      find.descendant(
        of: find.byKey(const ValueKey('power_connect_button')),
        matching: find.text('Connect'),
      ),
      findsOneWidget,
    );
    await pressConnect(tester);
    expect(core.savedRetestStops, 1);
    expect(core.connects.length, 1);
  });

  testWidgets('Repeated old results keep the time they were tested', (
    tester,
  ) async {
    final (core, _, storage) = await open(tester);
    core.snapshot([_bridge(1, testedAt: 5000), _bridge(2, testedAt: 4000)]);
    await settle(tester, 2000);
    expect((await storage.load()).bridgeScannedAt, 5000);
  });

  testWidgets('A re-test drops only the routes that failed', (tester) async {
    final (core, _, storage) = await open(tester);
    List<String> listed() => [
      for (final c in widgetOf<ChainListPanel>(tester).chains) c.hop.id,
    ];
    widgetOf<ChainListPanel>(tester).onRetestAll!();
    await settle(tester);
    expect(core.retested.length, 2);
    expect(listed(), ['b1', 'b2']);
    expect((await storage.load()).bridges.length, 2);

    core.snapshot([_bridge(2, speed: 900, testedAt: 5000)]);
    await settle(tester);
    expect(listed(), ['b2']);
    expect(widgetOf<ChainListPanel>(tester).selectedChain?.hop.id, 'b2');

    core.snapshot(const []);
    await settle(tester, 2000);
    expect(listed(), isEmpty);
    expect(widgetOf<ChainListPanel>(tester).selectedChain, isNull);
  });

  testWidgets('Cleared routes are cleared in the core too', (tester) async {
    final (core, _, _) = await open(tester);
    widgetOf<ChainListPanel>(tester).onClearAll!();
    await settle(tester);
    expect(core.forgotten, ['b1', 'b2']);
  });

  testWidgets('A blocked VPN retries in the mode that is selected now', (
    tester,
  ) async {
    final (core, _, storage) = await open(
      tester,
      status: _blocked,
      wasConnected: true,
      failing: true,
    );
    expect(core.connects.last.apps, isNull);
    await pickModeInTray(tester, TunnelMode.selectedApps);
    await settle(tester, 2100);
    await settle(tester, 4100);
    expect(core.connects.last.mode, TunnelMode.tun);
    expect(core.connects.last.apps, ['browser.exe']);
    expect((await storage.load()).selectedMode, TunnelMode.selectedApps);
    core.failing = false;
    await settle(tester, 30100);
    expect(core.status.connected, isTrue);
  });

  testWidgets('Resetting the settings keeps the routing rules', (tester) async {
    const rule = RoutingRule(
      id: 'mine',
      name: 'My rule',
      domains: ['domain:example.com'],
      action: RoutingAction.direct,
    );
    final (_, _, storage) = await open(
      tester,
      settings: const AppSettingsData(
        speedWorkers: 3,
        routing: RoutingConfig(rules: [rule]),
      ),
    );
    widgetOf<SettingsPage>(tester).onResetDefaults!();
    await settle(tester, 2000);
    final saved = (await storage.load()).settings;
    expect(saved.speedWorkers, const AppSettingsData().speedWorkers);
    expect(saved.routing.rules.map((r) => r.id), ['mine']);
  });
}
