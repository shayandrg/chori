import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:chori_connect/main.dart';
import 'package:chori_connect/models/models.dart';
import 'package:chori_connect/services/app_storage.dart';
import 'package:chori_connect/services/core_client.dart';
import 'package:chori_connect/services/daemon_launcher.dart';
import 'package:chori_connect/theme/app_theme.dart';
import 'package:chori_connect/widgets/config_sheet.dart';
import 'package:chori_connect/widgets/connection_deck.dart';

const _bridge = ProxyChainItem(
  index: 1,
  label: 'Bridge 1',
  hop: ConfigNode(
    id: 'b1',
    protocol: 'vless',
    remark: 'Saved-Hop',
    address: '198.51.100.9',
    port: 443,
    rawUri: 'vless://id@198.51.100.9:443#Saved-Hop',
  ),
  hopDelayMs: 70,
  chainDelayMs: 140,
  testedAt: 1,
);

const _off = EngineStatus(platform: 'windows', isElevated: true);

/// What a new core reports when a dead one left its firewall block behind.
const _leftBlocked = EngineStatus(
  platform: 'windows',
  isElevated: true,
  mode: TunnelMode.tun,
  killSwitchActive: true,
  killSwitchLocked: true,
  error: 'chori stopped while the VPN was on, so all traffic is blocked',
);

class _FakeCore extends CoreClient {
  _FakeCore(this.status) : super(const DaemonEndpoint(port: 1, token: 't'));

  EngineStatus status;
  int failures = 0;
  bool dead = false;
  int connects = 0;
  List<String>? selectedApps;
  int disconnects = 0;

  /// Reported while connecting, as the Linux VPN service does.
  EngineStatus? foundOnConnect;
  void Function(EngineStatus)? _onStatus;

  void push(EngineStatus next) => _onStatus?.call(status = next);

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
  }) => _onStatus = onStatus;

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
    connects++;
    this.selectedApps = selectedApps;
    if (foundOnConnect case final found?) push(found);
    if (failures > 0) {
      failures--;
      throw const CoreApiException('no network');
    }
    return status = EngineStatus(
      connected: true,
      mode: mode,
      platform: 'windows',
      isElevated: true,
      activeChainId: chain.hop.id,
      killSwitchActive: true,
    );
  }

  @override
  Future<EngineStatus> disconnect() async {
    if (dead) throw const CoreApiException('connection refused');
    disconnects++;
    return status = _off;
  }

  @override
  Future<GeoDataStatus> setGeoDataConfig(GeoDataConfig config) async =>
      const GeoDataStatus();

  @override
  Future<ConfigNode> parseMainConfig(String uri) async => _bridge.hop;

  @override
  Future<void> reconcileSystemProxy({
    required bool expectSystemProxy,
    required int proxyPort,
  }) async {}
}

class _FakeLauncher extends DaemonLauncher {
  int starts = 0;
  Completer<DaemonEndpoint> next = Completer();

  @override
  Future<DaemonEndpoint> start({bool linuxTunnel = false}) {
    starts++;
    return next.future;
  }

  @override
  Future<void> stop() async {}
}

void main() {
  Future<(_FakeCore, _FakeLauncher, MemoryAppStorage)> open(
    WidgetTester tester,
    EngineStatus status, {
    TunnelMode mode = TunnelMode.tun,
    EngineStatus? foundOnConnect,
  }) async {
    await tester.binding.setSurfaceSize(const Size(420, 760));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final core = _FakeCore(status)..foundOnConnect = foundOnConnect;
    final launcher = _FakeLauncher();
    final storage = MemoryAppStorage(
      AppStateData(
        bridges: const [_bridge],
        selectedBridgeId: 'b1',
        selectedRouteMode: RouteMode.bridge,
        selectedMode: mode,
        selectedApps: const ['browser.exe'],
        wasConnected: true,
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
    // Starting up reads the real startup setting.
    for (int i = 0; i < 60 && core.connects == 0; i++) {
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 20)),
      );
      await tester.pump(const Duration(milliseconds: 20));
    }
    await tester.pump(const Duration(milliseconds: 100));
    return (core, launcher, storage);
  }

  Future<void> settle(WidgetTester tester, [int ms = 200]) async {
    await tester.pump(Duration(milliseconds: ms));
    await tester.pump(const Duration(milliseconds: 200));
  }

  testWidgets('A VPN whose core died stays blocked until it is back', (
    tester,
  ) async {
    final (core, launcher, storage) = await open(tester, _off);
    expect(core.connects, 1);
    expect(find.text('Connected'), findsOneWidget);

    launcher.onDied!();
    await settle(tester);
    expect(launcher.starts, 1);
    expect(find.text('All traffic blocked'), findsOneWidget);
    expect(find.textContaining('Reason: chori-core stopped'), findsOneWidget);
    expect((await storage.load()).wasConnected, isTrue);

    core
      ..status = _leftBlocked
      ..failures = 2;
    launcher.next.complete(const DaemonEndpoint(port: 2, token: 'u'));
    await settle(tester);
    expect(core.endpoint.port, 2);
    expect(core.connects, 2);
    expect(find.text('All traffic blocked'), findsOneWidget);
    expect((await storage.load()).wasConnected, isTrue);

    await settle(tester, 2100);
    expect(core.connects, 3);
    await settle(tester, 4100);
    expect(core.connects, 4);
    expect(find.text('Connected'), findsOneWidget);
    expect(find.text('All traffic blocked'), findsNothing);

    await tester.pump(const Duration(minutes: 1));
    expect(core.connects, 4);
  });

  testWidgets('Only the user can lift the block', (tester) async {
    final (core, launcher, storage) = await open(tester, _off);
    launcher.onDied!();
    core
      ..status = _leftBlocked
      ..failures = 1000;
    launcher.next.complete(const DaemonEndpoint(port: 2, token: 'u'));
    await settle(tester);
    await tester.pump(const Duration(minutes: 5));
    await settle(tester);
    expect(core.connects, greaterThan(8));
    expect(core.disconnects, 0);
    expect(find.text('Traffic blocked'), findsOneWidget);

    await tester.tap(find.byKey(const ValueKey('stop_blocking_button')));
    await settle(tester);
    expect(core.disconnects, 1);
    expect(find.text('Not connected'), findsOneWidget);
    expect((await storage.load()).wasConnected, isFalse);
    final tries = core.connects;
    await tester.pump(const Duration(minutes: 5));
    expect(core.connects, tries);
  });

  testWidgets('A new launch reconnects a VPN that is still blocked', (
    tester,
  ) async {
    final (core, _, _) = await open(tester, _leftBlocked);
    expect(core.connects, 1);
    expect(find.text('Connected'), findsOneWidget);
  });

  testWidgets('A block found while connecting is forgotten once connected', (
    tester,
  ) async {
    final notice = find.textContaining('chori stopped while the VPN was on');
    final (core, _, _) = await open(tester, _off, foundOnConnect: _leftBlocked);
    expect(core.connects, 1);
    expect(find.text('Connected'), findsOneWidget);
    expect(notice, findsNothing);

    // The event can also arrive after the answer to the connect.
    final connected = core.status;
    core.push(_leftBlocked);
    await settle(tester);
    expect(notice, findsOneWidget);
    core.push(connected);
    await settle(tester);
    expect(notice, findsNothing);
  });

  testWidgets('A dropped VPN is remembered for the next launch', (
    tester,
  ) async {
    final (core, _, storage) = await open(tester, _off);
    core.push(_leftBlocked);
    await settle(tester);
    expect(find.text('All traffic blocked'), findsOneWidget);
    expect((await storage.load()).wasConnected, isTrue);
  });

  testWidgets('A proxy session whose core died reconnects', (tester) async {
    final (core, launcher, _) = await open(
      tester,
      _off,
      mode: TunnelMode.localProxy,
    );
    launcher.onDied!();
    await settle(tester);
    expect(find.text('All traffic blocked'), findsNothing);
    core.status = _off;
    launcher.next.complete(const DaemonEndpoint(port: 2, token: 'u'));
    await settle(tester);
    expect(core.connects, 2);
    expect(find.text('Connected'), findsOneWidget);
  });

  Future<void> pickMode(WidgetTester tester, String label) async {
    await tester.tap(find.byKey(const ValueKey('tunnel_mode_dropdown')));
    await tester.pumpAndSettle();
    await tester.tap(find.text(label).last);
    await settle(tester, 400);
  }

  testWidgets('Leaving VPN mode lifts the block of a dropped VPN', (
    tester,
  ) async {
    final (core, _, storage) = await open(tester, _off);
    core.push(_leftBlocked);
    await settle(tester);
    expect(find.text('All traffic blocked'), findsOneWidget);

    await pickMode(tester, 'Selected apps');
    expect(core.disconnects, 0);
    expect(find.text('All traffic blocked'), findsOneWidget);

    await pickMode(tester, 'Local Proxy');
    expect(core.disconnects, 1);
    expect(find.text('Not connected'), findsOneWidget);
    expect((await storage.load()).selectedMode, TunnelMode.localProxy);
    await tester.pump(const Duration(minutes: 5));
    expect(core.connects, 1);
  });

  testWidgets('A block found in proxy mode is lifted', (tester) async {
    final (core, _, _) = await open(
      tester,
      _leftBlocked,
      mode: TunnelMode.localProxy,
    );
    await settle(tester);
    expect(core.disconnects, 1);
    expect(find.text('Connected'), findsOneWidget);
    expect(find.text('All traffic blocked'), findsNothing);
  });

  testWidgets('Leaving VPN mode while the core is dead lifts the block', (
    tester,
  ) async {
    final (core, launcher, _) = await open(tester, _off);
    launcher.onDied!();
    await settle(tester);
    core.dead = true;
    await pickMode(tester, 'Local Proxy');
    expect(core.disconnects, 0);

    core
      ..dead = false
      ..status = _leftBlocked;
    launcher.next.complete(const DaemonEndpoint(port: 2, token: 'u'));
    await settle(tester);
    expect(core.disconnects, 1);
    expect(core.connects, 1);
    expect(find.text('Not connected'), findsOneWidget);
  });

  testWidgets('The kill switch shows as on and cannot be changed', (
    tester,
  ) async {
    final semantics = tester.ensureSemantics();
    for (final mode in TunnelMode.values) {
      var saves = 0;
      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: SettingsPage(
              settings: const AppSettingsData(),
              currentMode: mode,
              onSave: (_, {bool immediate = true}) => saves++,
            ),
          ),
        ),
      );
      final row = find.byKey(const ValueKey('kill_switch_row'));
      await tester.ensureVisible(row);
      final knob = find.descendant(of: row, matching: find.byType(Switch));
      await tester.tap(knob, warnIfMissed: false);
      await tester.tap(find.text('Kill switch'), warnIfMissed: false);
      await tester.pumpAndSettle();
      expect(tester.widget<Switch>(knob).value, isTrue);
      expect(tester.widget<Switch>(knob).onChanged, isNull);
      expect(saves, 0);
      expect(
        tester.getSemantics(row),
        matchesSemantics(
          label:
              'Kill switch\nStops apps from going online if the VPN drops. It '
              'only works in VPN mode and can\'t be turned off.',
          hasToggledState: true,
          isToggled: true,
          hasEnabledState: true,
          isEnabled: false,
        ),
      );
    }
    semantics.dispose();
  });

  testWidgets('Settings lead to the Android block for a stopped app', (
    tester,
  ) async {
    bool? on;
    var opened = 0;
    Widget page(TunnelMode mode, {bool running = false}) => MaterialApp(
      theme: ChoriTheme.build(Brightness.dark),
      home: Scaffold(
        body: SettingsPage(
          settings: const AppSettingsData(),
          currentMode: mode,
          onSave: (_, {bool immediate = true}) {},
          vpnBlock: VpnBlockSetting(
            vpnRunning: running,
            isOn: () async => on,
            onOpenVpnSettings: () => opened++,
          ),
        ),
      ),
    );
    await tester.pumpWidget(page(TunnelMode.localProxy));
    expect(find.byKey(const ValueKey('vpn_block_row')), findsNothing);

    await tester.pumpWidget(page(TunnelMode.tun));
    await tester.pumpAndSettle();
    expect(find.text('Off'), findsNothing);

    on = false;
    await tester.pumpWidget(page(TunnelMode.tun, running: true));
    await tester.pumpAndSettle();
    expect(find.text('Off'), findsOneWidget);
    expect(find.textContaining('Always-on VPN'), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('vpn_block_row')));
    expect(opened, 1);

    on = true;
    for (final state in [
      AppLifecycleState.inactive,
      AppLifecycleState.hidden,
      AppLifecycleState.inactive,
      AppLifecycleState.resumed,
    ]) {
      tester.binding.handleAppLifecycleStateChanged(state);
    }
    await tester.pumpAndSettle();
    expect(find.text('On'), findsOneWidget);
    expect(find.textContaining('Always-on VPN'), findsNothing);
  });

  testWidgets('Disconnecting never says Reconnecting', (tester) async {
    for (final connected in [true, false]) {
      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: ConnectionDeck(
              status: EngineStatus(
                mode: TunnelMode.tun,
                connected: connected,
                killSwitchLocked: !connected,
              ),
              progress: const ScanProgress(),
              selectedChain: null,
              selectedMode: TunnelMode.tun,
              chains: const [],
              busyConnecting: true,
              disconnecting: true,
              connectStage: '',
              connectError: '',
              onModeChanged: (_) {},
              onToggleConnect: () {},
            ),
          ),
        ),
      );
      expect(find.text('Disconnecting'), findsNWidgets(2));
      expect(find.text('Reconnecting'), findsNothing);
      expect(find.text('Connecting'), findsNothing);
      expect(
        find.byKey(const ValueKey('kill_switch_locked_banner')),
        findsNothing,
      );
    }
  });

  testWidgets('Switching routes does not look like a dropped VPN', (
    tester,
  ) async {
    Widget deck({required bool busy, required String error}) => MaterialApp(
      theme: ChoriTheme.build(Brightness.dark),
      home: Scaffold(
        body: ConnectionDeck(
          status: EngineStatus(
            mode: TunnelMode.tun,
            killSwitchActive: true,
            killSwitchLocked: true,
            error: error,
          ),
          progress: const ScanProgress(),
          selectedChain: null,
          selectedMode: TunnelMode.tun,
          chains: const [],
          busyConnecting: busy,
          connectError: error,
          onModeChanged: (_) {},
          onToggleConnect: () {},
        ),
      ),
    );
    const blocked = 'all traffic blocked to prevent direct leaks';
    final banner = find.byKey(const ValueKey('kill_switch_locked_banner'));

    await tester.pumpWidget(
      deck(busy: true, error: 'Reconnecting the VPN — $blocked'),
    );
    expect(banner, findsNothing);
    expect(find.textContaining('direct leaks'), findsNothing);

    await tester.pumpWidget(
      deck(busy: false, error: 'Reconnecting the VPN — $blocked'),
    );
    expect(banner, findsOneWidget);

    await tester.pumpWidget(
      deck(busy: true, error: 'The VPN was interrupted — $blocked'),
    );
    expect(banner, findsOneWidget);
  });

  testWidgets('A dropped VPN for selected apps does not claim to block all', (
    tester,
  ) async {
    final status = EngineStatus.fromJson(const {
      'mode': 'tun',
      'killSwitchActive': true,
      'killSwitchLocked': true,
      'selectedAppsOnly': true,
      'error':
          'VPN tunnel interrupted (card is gone) — your selected apps are '
          'blocked to prevent direct leaks',
    });
    await tester.pumpWidget(
      MaterialApp(
        theme: ChoriTheme.build(Brightness.dark),
        home: Scaffold(
          body: ConnectionDeck(
            status: status,
            progress: const ScanProgress(),
            selectedChain: null,
            selectedMode: TunnelMode.selectedApps,
            chains: const [],
            busyConnecting: false,
            connectError: status.error,
            onModeChanged: (_) {},
            onToggleConnect: () {},
          ),
        ),
      ),
    );
    expect(find.text('Selected apps blocked'), findsOneWidget);
    expect(find.text('All traffic blocked'), findsNothing);
    expect(find.textContaining('Reason: card is gone'), findsOneWidget);
  });

  testWidgets('Only the selected-apps mode limits the VPN', (tester) async {
    final (all, _, _) = await open(tester, _off);
    expect(all.connects, 1);
    expect(all.selectedApps, isNull);
    await tester.pumpWidget(const SizedBox());

    final (some, _, _) = await open(
      tester,
      _off,
      mode: TunnelMode.selectedApps,
    );
    expect(some.connects, 1);
    expect(some.selectedApps, ['browser.exe']);
  });
}
