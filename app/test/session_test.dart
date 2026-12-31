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
  Future<void> forgetRoutes(List<String> ids) async => forgotten.addAll(ids);

  @override
  Future<void> stopSavedRetest() async => savedRetestStops++;

  @override
  Future<void> stopDirectSpeedTest() async {}

  @override
  Future<void> stopCdnScan() async {}

  @override
  Future<void> stopFragmentScan() async {}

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
  }) async => retested.addAll(items);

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
