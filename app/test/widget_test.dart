import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:math' as math;
import 'dart:ui' as ui;

import 'package:flutter/foundation.dart';
import 'package:flutter/gestures.dart';
import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:chori_connect/main.dart';
import 'package:chori_connect/models/models.dart';
import 'package:chori_connect/services/app_storage.dart';
import 'package:chori_connect/services/core_client.dart';
import 'package:chori_connect/services/desktop_tray.dart';
import 'package:chori_connect/services/startup_service.dart';
import 'package:chori_connect/theme/app_theme.dart';
import 'package:chori_connect/widgets/chain_list_panel.dart';
import 'package:chori_connect/widgets/config_sheet.dart';
import 'package:chori_connect/widgets/connection_deck.dart';
import 'package:chori_connect/widgets/country_flag.dart';
import 'package:chori_connect/widgets/glass.dart';
import 'package:chori_connect/widgets/glass_bottom_nav.dart';
import 'package:chori_connect/widgets/route_icons.dart';
import 'package:chori_connect/widgets/routing_page.dart';

IconData? _methodIcon(WidgetTester tester) => tester
    .widget<Icon>(find.byKey(const ValueKey('route_method_icon')))
    .icon;

void main() {
  test('System proxy is desktop only, including saved selections', () {
    for (final os in ['android', 'ios']) {
      expect(TunnelMode.availableFor(os), [TunnelMode.localProxy, TunnelMode.tun, if (os == 'android') TunnelMode.selectedApps]);
      expect(TunnelMode.fromSaved('system_proxy', os), TunnelMode.tun);
      expect(TunnelMode.fromSaved('local_proxy', os), TunnelMode.localProxy);
    }
    expect(TunnelMode.availableFor('windows'), TunnelMode.values);
    expect(TunnelMode.fromSaved('system_proxy', 'windows'), TunnelMode.systemProxy);
  });

  testWidgets(
    'ConnectionDeck shows status, route tiles, Route/Mode pickers above one Connect button',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 720));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      const chain1 = ProxyChainItem(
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

      TunnelMode mode = TunnelMode.localProxy;
      ProxyChainItem? selected;
      EngineStatus status = const EngineStatus(
        platform: 'windows',
        isElevated: true,
      );
      bool busy = false;
      String mainUri = kCloudflareMainConfigUri;
      late void Function(VoidCallback) rebuild;

      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.light),
          home: Scaffold(
            body: StatefulBuilder(
              builder: (context, setState) {
                rebuild = setState;
                return ConnectionDeck(
                  status: status,
                  progress: const ScanProgress(),
                  selectedChain: selected,
                  selectedMode: mode,
                  selectedRouteMode: RouteMode.bridge,
                  chains: selected == null ? const [] : [selected!],
                  mainConfigUri: mainUri,
                  proxyPort: 2020,
                  allowLan: true,
                  busyConnecting: busy,
                  connectError: '',
                  onModeChanged: (m) => setState(() => mode = m),
                  onToggleConnect: () {},
                  onSelectChain: (c) => setState(() => selected = c),
                );
              },
            ),
          ),
        ),
      );

      expect(find.text('Not connected'), findsOneWidget);
      expect(find.text('No routes yet'), findsOneWidget);
      expect(find.text('You'), findsOneWidget);
      expect(find.text('No Bridge'), findsOneWidget);
      expect(find.text('Poland 4'), findsOneWidget);
      expect(find.text('Route'), findsOneWidget);
      expect(find.text('Mode'), findsOneWidget);
      expect(find.text('Local Proxy'), findsOneWidget);
      expect(find.text('Local HTTP/SOCKS5 on :2020'), findsNothing);
      expect(find.byTooltip('Show menu'), findsNothing);
      expect(find.textContaining('ms'), findsNothing);
      expect(
        find.byKey(const ValueKey('route_mode_dropdown')),
        findsOneWidget,
      );
      expect(find.byTooltip('Show menu'), findsNothing);
      final tunnelMenu = tester.widget<PopupMenuButton<Object>>(
        find.byKey(const ValueKey('tunnel_mode_dropdown')),
      );
      expect(tunnelMenu.tooltip, '');

      // Status and route path sit above; the Route and Mode pickers share one row
      // right above the full-width Connect button at the bottom.
      final routeModeRect = tester.getRect(
        find.byKey(const ValueKey('route_mode_dropdown')),
      );
      final tunnelRect = tester.getRect(
        find.byKey(const ValueKey('tunnel_mode_dropdown')),
      );
      final powerRect = tester.getRect(
        find.byKey(const ValueKey('power_connect_button')),
      );
      final titleRect = tester.getRect(find.text('Not connected'));
      final exitLabelRect = tester.getRect(find.text('Poland 4'));
      expect(routeModeRect.top, tunnelRect.top);
      expect(routeModeRect.left, lessThan(tunnelRect.left));
      expect(powerRect.top, greaterThan(routeModeRect.bottom));
      expect(powerRect.bottom, greaterThan(660));
      expect(powerRect.height, 52);
      // Mode is a little wider than Route ("System proxy" vs "Auto"); both
      // together span the Connect button.
      expect(
        powerRect.width,
        closeTo(routeModeRect.width + tunnelRect.width + 8, 1),
      );
      expect(tunnelRect.width, greaterThan(routeModeRect.width));
      expect(titleRect.bottom, lessThan(exitLabelRect.top));
      expect(exitLabelRect.bottom, lessThan(routeModeRect.top));
      expect(find.byKey(const ValueKey('desktop_pc_icon')), findsOneWidget);
      expect(_methodIcon(tester), RouteMode.bridge.icon);
      expect(
        find.byKey(const ValueKey('server_internet_icon')),
        findsOneWidget,
      );

      // Ready with no routes: primary off-white "Scan and Connect" button, enabled
      final ElevatedButton readyBtn = tester.widget(
        find.byKey(const ValueKey('power_connect_button')),
      );
      expect(readyBtn.onPressed, isNotNull);
      expect(find.text('Scan and Connect'), findsOneWidget);
      expect(
        readyBtn.style?.backgroundColor?.resolve({}),
        ChoriPalette.light.accent,
      );

      // Ready with a route: button shows "Connect"
      rebuild(() {
        selected = chain1;
      });
      await tester.pump();
      expect(find.text('Connect'), findsOneWidget);

      // Connecting: disabled, spinner + label
      rebuild(() {
        busy = true;
      });
      await tester.pump();
      final ElevatedButton busyBtn = tester.widget(
        find.byKey(const ValueKey('power_connect_button')),
      );
      expect(busyBtn.onPressed, isNull);
      expect(find.text('Connecting'), findsWidgets);

      // Connected: quiet Disconnect button, live clock, unboxed bandwidth
      rebuild(() {
        busy = false;
        status = const EngineStatus(
          connected: true,
          mode: TunnelMode.localProxy,
          platform: 'windows',
          isElevated: true,
          uplinkBytesPerSec: 2048,
          downlinkBytesPerSec: 1572864,
        );
      });
      await tester.pump();
      final ElevatedButton connectedBtn = tester.widget(
        find.byKey(const ValueKey('power_connect_button')),
      );
      expect(connectedBtn.onPressed, isNotNull);
      expect(find.text('Connected'), findsOneWidget);
      expect(find.text('Disconnect'), findsOneWidget);
      // Quiet fill inside the dock: translucent glass fill on light theme.
      expect(
        connectedBtn.style?.backgroundColor?.resolve({}),
        const Color(0x0A000000),
      );
      expect(find.byKey(const ValueKey('connected_clock')), findsOneWidget);
      expect(find.text('Download'), findsNothing);
      expect(find.text('Upload'), findsNothing);
      expect(
        find.byKey(const ValueKey('download_bandwidth_item')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('upload_bandwidth_item')),
        findsOneWidget,
      );
      expect(find.text('1.50 MB/s'), findsOneWidget);
      expect(find.text('2.0 KB/s'), findsOneWidget);
      expect(find.textContaining('HTTP / SOCKS5 Proxy:'), findsNothing);
      expect(find.textContaining('ms'), findsNothing);
      final bridgeMenu = tester.widget<PopupMenuButton<String>>(
        find.byKey(const ValueKey('bridge_route_dropdown')),
      );
      expect(bridgeMenu.tooltip, '');

      final clockText = tester.widget<Text>(
        find.byKey(const ValueKey('connected_clock')),
      );
      expect(clockText.data, matches(RegExp(r'^\d\d:\d\d:\d\d$')));

      // Recreate the clock with a session already running in the daemon.
      rebuild(() => status = const EngineStatus());
      await tester.pump();
      rebuild(() {
        status = EngineStatus.fromJson({
          'connected': true,
          'connectedAtMs': DateTime.now()
              .subtract(const Duration(minutes: 42, seconds: 10))
              .millisecondsSinceEpoch,
        });
      });
      await tester.pump();
      expect(find.textContaining('00:42:'), findsOneWidget);

      // Config label variants
      rebuild(() => mainUri = kFastlyMainConfigUri);
      await tester.pump();
      expect(find.text('Poland 4'), findsOneWidget);

      rebuild(() => mainUri = 'vless://custom@example.com:443#Custom');
      await tester.pump();
      expect(find.text('Custom'), findsOneWidget);

      // Mode picker lists the three modes with their descriptions and switches
      await tester.tap(find.byKey(const ValueKey('tunnel_mode_dropdown')));
      await tester.pumpAndSettle();
      expect(find.text('System proxy'), findsOneWidget);
      expect(find.text(TunnelMode.localProxy.subtitle), findsOneWidget);
      expect(find.text(TunnelMode.systemProxy.subtitle), findsOneWidget);
      expect(find.text(TunnelMode.tun.subtitle), findsOneWidget);
      expect(find.text('127.0.0.1 · 0.0.0.0'), findsOneWidget);
      expect(find.text('Proxy'), findsOneWidget);
      expect(find.text('VPN'), findsOneWidget);
      for (final heading in ['Proxy', 'VPN']) {
        final row = find.ancestor(
          of: find.text(heading),
          matching: find.byType(Row),
        );
        final divider = find.descendant(
          of: row,
          matching: find.byType(Divider),
        );
        expect(divider, findsOneWidget);
        expect(
          (tester.getCenter(divider).dy -
                  tester.getCenter(find.text(heading)).dy)
              .abs(),
          lessThan(2),
        );
      }
      expect(find.text('Tunnel everything'), findsOneWidget);
      await tester.tap(find.text('System proxy').last);
      await tester.pumpAndSettle();
      expect(mode, TunnelMode.systemProxy);

      await tester.tap(find.byKey(const ValueKey('tunnel_mode_dropdown')));
      await tester.pumpAndSettle();
      expect(find.text('Proxy Port'), findsOneWidget);
      expect(find.text('2020'), findsOneWidget);
      await tester.tap(find.text('System VPN').last);
      await tester.pumpAndSettle();
      expect(mode, TunnelMode.tun);
      expect(find.text('Whole device needs admin rights'), findsNothing);

      await tester.pumpWidget(const SizedBox.shrink());
    },
  );

  testWidgets(
    'ChainListPanel shows one Routes list with filters, rows, selection, and bridge sort',
    (WidgetTester tester) async {
      ProxyChainItem? selected;
      final chain1 = const ProxyChainItem(
        index: 1,
        label: 'Bridge 1',
        hop: ConfigNode(
          id: 'hop-1',
          protocol: 'vless',
          remark: 'DE-Edge',
          address: '198.51.100.1',
          port: 443,
          network: 'ws',
          rawUri: 'vless://x@198.51.100.1:443?type=ws',
        ),
        hopDelayMs: 95,
        chainDelayMs: 185,
        testedAt: 1,
      );
      final chain2 = const ProxyChainItem(
        index: 2,
        label: 'Bridge 2',
        hop: ConfigNode(
          id: 'hop-2',
          protocol: 'trojan',
          remark: 'NL-Core',
          address: '198.51.100.2',
          port: 443,
          network: 'grpc',
          rawUri: 'trojan://x@198.51.100.2:443?type=grpc',
        ),
        hopDelayMs: 120,
        chainDelayMs: 240,
        testedAt: 2,
      );

      ChainSortMode sortMode = ChainSortMode.fastest;
      ProxyChainItem? torResult;
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: StatefulBuilder(
              builder: (context, setState) {
                return ChainListPanel(
                  torResult: torResult,
                  onScanTor: () => setState(() {
                    torResult = EngineStatus.fromJson({
                      'torResult': {
                        'testedAt': DateTime.now().millisecondsSinceEpoch,
                        'speedBytesPerSec': 1048576,
                        'circuits': [
                          {
                            'id': '1',
                            'relays': [
                              {'ip': '192.0.2.1', 'country': 'NL'},
                              {'ip': '192.0.2.2', 'country': 'DE'},
                              {'ip': '192.0.2.3', 'country': 'PL'},
                            ],
                          },
                          {
                            'id': '2',
                            'relays': [
                              {'ip': '192.0.2.4', 'country': 'FR'},
                              {'ip': '192.0.2.5', 'country': 'GB'},
                              {'ip': '192.0.2.6', 'country': 'IE'},
                            ],
                          },
                        ],
                      },
                    }).torResult;
                  }),
                  chains: [chain1, chain2],
                  progress: const ScanProgress(phase: 'done'),
                  selectedChain: selected,
                  activeChainId: '',
                  sortMode: sortMode,
                  onSortChanged: (m) => setState(() => sortMode = m),
                  onSelectChain: (c) => setState(() => selected = c),
                  onStartScan: () {},
                  onOpenImport: () {},
                );
              },
            ),
          ),
        ),
      );

      expect(find.byType(TextField), findsNothing);
      expect(find.text('Routes'), findsOneWidget);
      expect(find.text('2 working'), findsNothing);
      expect(find.byKey(const ValueKey('full_scan_button')), findsOneWidget);
      expect(find.byKey(const ValueKey('routes_more_menu')), findsOneWidget);
      for (final f in ['all', 'fragment', 'cdn', 'bridge']) {
        expect(find.byKey(ValueKey('route_filter_$f')), findsOneWidget);
      }
      expect(find.text('Fastest'), findsNothing);
      expect(find.text('Pinned'), findsNothing);

      // Both bridges are listed, fastest first, with speed only: no ping,
      // protocol, address or remark noise.
      expect(find.text('Bridge 1'), findsOneWidget);
      expect(find.text('Bridge 2'), findsOneWidget);
      expect(
        tester.getTopLeft(find.text('Bridge 1')).dy,
        lessThan(tester.getTopLeft(find.text('Bridge 2')).dy),
      );
      expect(find.text('185 ms'), findsNothing);
      expect(find.text('240 ms'), findsNothing);
      expect(find.text('VLESS'), findsNothing);
      expect(find.text('198.51.100.1:443'), findsNothing);
      expect(find.textContaining('DE-Edge'), findsNothing);

      await tester.tap(find.text('Bridge 1'));
      await tester.pumpAndSettle();
      expect(selected?.hop.id, 'hop-1');

      final torTab = find.byKey(const ValueKey('route_filter_tor'));
      if (kTorSupported) {
        await tester.tap(torTab);
        await tester.pumpAndSettle();
        expect(find.byKey(const ValueKey('full_scan_button')), findsOneWidget);
        expect(find.byKey(const ValueKey('routes_more_menu')), findsOneWidget);
        expect(find.byKey(const ValueKey('route_row_managed-tor')), findsNothing);
        expect(find.text('Bridge 1'), findsNothing);
        await tester.tap(find.byKey(const ValueKey('empty_scan_tor')));
        await tester.pumpAndSettle();
        expect(find.text('Fastest'), findsNothing);
        expect(find.byKey(const ValueKey('method_scan_button_tor')), findsOneWidget);
        expect(find.text('Scanned just now'), findsOneWidget);
        expect(find.text('192.0.2.1'), findsNothing);
        expect(tester.getSize(find.byKey(const ValueKey('route_row_managed-tor'))).height, greaterThanOrEqualTo(56));
        await tester.tap(find.byTooltip('Show Tor circuit'));
        await tester.pumpAndSettle();
        expect(find.text('192.0.2.1'), findsOneWidget);
        expect(find.text('192.0.2.2'), findsOneWidget);
        expect(find.text('192.0.2.3'), findsOneWidget);
        expect(find.text('Last used'), findsOneWidget);
        expect(find.byTooltip('Next path'), findsNothing);
        expect(find.text('192.0.2.4'), findsNothing);
        await tester.tap(find.byTooltip('Close'));
        await tester.pumpAndSettle();
        expect(
          find.descendant(
            of: find.byKey(const ValueKey('route_row_managed-tor')),
            matching: find.text('1.00 MB/s'),
          ),
          findsOneWidget,
        );
        expect(find.byKey(const ValueKey('route_menu_managed-tor')), findsNothing);
        await tester.tap(find.byKey(const ValueKey('method_scan_button_tor')));
        await tester.pumpAndSettle();
        expect(find.byKey(const ValueKey('route_row_managed-tor')), findsOneWidget);
        await tester.tap(find.byKey(const ValueKey('route_row_managed-tor')));
        await tester.pumpAndSettle();
        expect(selected?.isTor, isTrue);
      } else {
        expect(torTab, findsNothing);
      }

      // CDN filter is empty and offers a scan
      await tester.tap(find.byKey(const ValueKey('route_filter_cdn')));
      await tester.pumpAndSettle();
      expect(find.text('No CDN routes yet'), findsOneWidget);
      expect(find.byKey(const ValueKey('empty_scan_cdn')), findsNothing);

      // Bridge filter shows the method split button instead of Fastest label
      await tester.tap(find.byKey(const ValueKey('route_filter_bridge')));
      await tester.pumpAndSettle();
      expect(find.text('Fastest'), findsNothing);
      expect(find.byKey(const ValueKey('method_scan_button_bridge')), findsOneWidget);
      expect(find.byKey(const ValueKey('method_scan_menu_bridge')), findsOneWidget);
    },
  );

  testWidgets(
    'ChoriConnectApp uses dark theme on mobile & desktop without theme toggle',
    (WidgetTester tester) async {
      await HttpOverrides.runWithHttpOverrides(() async {
        final server = await tester.runAsync(
          () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
        );
        if (server == null) fail('failed to bind mock server');
        server.idleTimeout = null;
        server.listen((req) async {
          if (req.uri.path == '/api/status') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'connected': false, 'platform': 'windows'}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/main-config') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'id': 'm1',
                  'protocol': 'vless',
                  'remark': 'PL4 - Cloudflare',
                  'address': 'tonami.exmpl.test',
                  'port': 2087,
                  'rawUri': kDefaultMainConfigUri,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/events') {
            req.response.headers.set('Content-Type', 'text/event-stream');
            req.response.write(': ping\n\n');
            await req.response.flush();
            await req.response.close();
            return;
          }
          req.response.statusCode = HttpStatus.notFound;
          await req.response.close();
        });

        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 't'),
        );
        await tester.binding.setSurfaceSize(const Size(420, 720));
        addTearDown(() => tester.binding.setSurfaceSize(null));

        await tester.pumpWidget(
          ChoriConnectApp(
            clientOverride: client,
            storageOverride: MemoryAppStorage(),
          ),
        );
        for (int i = 0; i < 30; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          if (find.text('Settings').evaluate().isNotEmpty) break;
        }

        // Top bar is removed
        expect(find.text('chori'), findsNothing);

        // Settings tab has no theme toggle and stays in dark mode on mobile & desktop
        await tester.tap(find.text('Settings'));
        await tester.pumpAndSettle();
        expect(find.text('Dark Appearance'), findsNothing);
        expect(find.text('Appearance'), findsNothing);
        expect(
          Theme.of(tester.element(find.byType(SettingsPage))).brightness,
          Brightness.dark,
        );

        await tester.binding.setSurfaceSize(const Size(1280, 800));
        await tester.pumpAndSettle();
        expect(
          Theme.of(tester.element(find.byType(SettingsPage))).brightness,
          Brightness.dark,
        );

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.runAsync(() async {
          client.dispose();
          await server.close(force: true);
        });
      }, _PassthroughHttpOverrides());
    },
  );

  test('CoreClient encodes UTF-8 remarks, proxyPort/allowLan, and surfaces clean port errors', () async {
    await HttpOverrides.runWithHttpOverrides(() async {
      final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
      addTearDown(() => server.close(force: true));

      Map<String, dynamic>? lastBody;
      bool rejectOccupied = false;
      server.listen((req) async {
        final body = await utf8.decoder.bind(req).join();
        lastBody = jsonDecode(body) as Map<String, dynamic>;
        if (rejectOccupied) {
          req.response
            ..statusCode = HttpStatus.badRequest
            ..headers.contentType = ContentType.json
            ..write(
              jsonEncode({
                'error': "port 2020 can't be used because it is already in use",
              }),
            )
            ..close();
          return;
        }
        req.response
          ..statusCode = HttpStatus.ok
          ..headers.contentType = ContentType.json
          ..write(
            jsonEncode({
              'connected': true,
              'mode': 'local_proxy',
              'httpPort': 2020,
              'socksPort': 2020,
              'allowLan': true,
            }),
          )
          ..close();
      });

      final client = CoreClient(
        DaemonEndpoint(port: server.port, token: 'tok'),
      );
      addTearDown(client.dispose);

      const chain = ProxyChainItem(
        index: 1,
        label: 'Bridge 1',
        hop: ConfigNode(
          id: 'h1',
          protocol: 'shadowsocks',
          remark: '🔥Join Telegram:@example🟣',
          address: '198.51.100.148',
          port: 40647,
          rawUri: 'ss://abc@198.51.100.148:40647#🔥Join+Telegram:@example🟣',
          rawJson: {
            'id': 'h1',
            'protocol': 'shadowsocks',
            'remark': '🔥Join Telegram:@example🟣',
            'address': '198.51.100.148',
            'port': 40647,
            'rawUri':
                'ss://abc@198.51.100.148:40647#🔥Join+Telegram:@example🟣',
          },
        ),
        hopDelayMs: 90,
        chainDelayMs: 180,
        testedAt: 1,
      );

      final status = await client.connect(
        chain: chain,
        mode: TunnelMode.localProxy,
        mainConfigUri: kDefaultMainConfigUri,
        proxyPort: 2020,
        allowLan: true,
      );
      expect(
        (lastBody?['hop'] as Map<String, dynamic>)['remark'],
        '🔥Join Telegram:@example🟣',
      );
      expect(lastBody?['httpPort'], 2020);
      expect(lastBody?['socksPort'], 2020);
      expect(lastBody?['allowLan'], isTrue);
      expect(status.connected, isTrue);
      expect(status.httpPort, 2020);
      expect(status.allowLan, isTrue);

      rejectOccupied = true;
      await expectLater(
        () => client.connect(
          chain: chain,
          mode: TunnelMode.localProxy,
          mainConfigUri: kDefaultMainConfigUri,
          proxyPort: 2020,
          allowLan: true,
        ),
        throwsA(
          predicate(
            (e) =>
                e.toString() ==
                "port 2020 can't be used because it is already in use",
          ),
        ),
      );
    }, _PassthroughHttpOverrides());
  });

  testWidgets(
    'ConfigSettingsDialog omits removed fields, defaults new values, saves, and resets',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 900));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      SourceSettingsResult? saved;
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Builder(
              builder: (context) {
                return ElevatedButton(
                  onPressed: () async {
                    saved = await showDialog<SourceSettingsResult>(
                      context: context,
                      builder: (_) => const ConfigSettingsDialog(
                        mainConfigUri: kDefaultMainConfigUri,
                        bootstrapProxy: '',
                        dnsServer: '1.1.1.1',
                      ),
                    );
                  },
                  child: const Text('Open'),
                );
              },
            ),
          ),
        ),
      );

      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();

      // Removed fields must not appear
      expect(find.text('Subscription Source URL'), findsNothing);
      expect(find.textContaining('Ping Concurrency'), findsNothing);
      expect(
        find.textContaining('Or Paste Config Lines Directly'),
        findsNothing,
      );

      expect(find.text('Max Tor scans (1-20)'),
          kTorSupported ? findsOneWidget : findsNothing);
      // New & updated fields and defaults
      expect(find.text('Proxy port'), findsOneWidget);
      expect(find.text('Allow LAN devices'), findsOneWidget);
      expect(find.text('Max bridges'), findsOneWidget);
      expect(find.text('TCP Concurrency'), findsOneWidget);
      expect(find.text('Chain Concurrency'), findsOneWidget);
      expect(find.text('Real Ping Workers (1-64)'), findsOneWidget);

      final portField = find.byWidgetPredicate(
        (w) => w is TextField && w.decoration?.hintText == '2020',
      );
      final maxBridgesField = find.descendant(
        of: find
            .ancestor(
              of: find.text('Max bridges'),
              matching: find.byType(Column),
            )
            .first,
        matching: find.byType(TextField),
      );
      final tcpField = find.byWidgetPredicate(
        (w) => w is TextField && w.decoration?.hintText == '100',
      );
      expect(tester.widget<TextField>(portField).controller?.text, '2020');
      expect(tester.widget<TextField>(tcpField).controller?.text, '100');
      expect(tester.widget<TextField>(maxBridgesField).controller?.text, '10');

      await tester.ensureVisible(portField);
      await tester.enterText(portField, '2080');
      final lanSwitch = find.byKey(const ValueKey('allow_lan_switch'));
      await tester.ensureVisible(lanSwitch);
      await tester.tap(lanSwitch);
      await tester.pumpAndSettle();

      await tester.tap(find.text('Save Settings'));
      await tester.pumpAndSettle();

      expect(saved, isNotNull);
      expect(saved!.proxyPort, 2080);
      expect(saved!.allowLan, isFalse);
      expect(saved!.runAtStartup, isFalse);
      expect(saved!.maxWorkingChains, 10);
      expect(saved!.tcpConcurrency, 100);
      expect(saved!.chainConcurrency, 10);
      expect(saved!.pingWorkers, 8);
      expect(saved!.pingTimeoutMs, 3200);

      // Re-open, modify, and verify Reset Defaults restores defaults
      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();
      await tester.ensureVisible(portField);
      await tester.enterText(portField, '3030');
      await tester.tap(find.text('Reset Defaults'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Save Settings'));
      await tester.pumpAndSettle();

      expect(saved!.proxyPort, 2020);
      expect(saved!.allowLan, isTrue);
      expect(saved!.maxWorkingChains, 10);
      expect(saved!.tcpConcurrency, 100);
      expect(saved!.chainConcurrency, 10);
      expect(saved!.pingWorkers, 8);
      expect(saved!.mainConfigUri, kCloudflareMainConfigUri);
    },
  );

  testWidgets(
    'ConfigSettingsDialog presets default to PL4 - Cloudflare, support PL4 - Fastly, and open text field for Custom Config',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(480, 900));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      String currentMainUri = kDefaultMainConfigUri;
      expect(kDefaultMainConfigUri, kCloudflareMainConfigUri);

      SourceSettingsResult? saved;
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Builder(
              builder: (context) {
                return ElevatedButton(
                  onPressed: () async {
                    saved = await showDialog<SourceSettingsResult>(
                      context: context,
                      builder: (_) => ConfigSettingsDialog(
                        mainConfigUri: currentMainUri,
                        bootstrapProxy: '',
                        dnsServer: '1.1.1.1',
                      ),
                    );
                  },
                  child: const Text('Open'),
                );
              },
            ),
          ),
        ),
      );

      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();

      final cfFinder = find.text('PL4 - Cloudflare');
      final fastlyFinder = find.text('PL4 - Fastly');
      final customFinder = find.text('Custom Config');
      final customInputFinder = find.byWidgetPredicate(
        (w) =>
            w is TextField &&
            w.decoration?.hintText == 'vless://, vmess:// or trojan:// link',
      );

      expect(cfFinder, findsOneWidget);
      expect(fastlyFinder, findsOneWidget);
      expect(customFinder, findsOneWidget);
      expect(customInputFinder, findsNothing);

      await tester.tap(find.text('Save Settings'));
      await tester.pumpAndSettle();
      expect(saved!.mainConfigUri, kCloudflareMainConfigUri);

      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();
      await tester.tap(fastlyFinder);
      await tester.pumpAndSettle();
      expect(customInputFinder, findsNothing);
      await tester.tap(find.text('Save Settings'));
      await tester.pumpAndSettle();
      expect(saved!.mainConfigUri, kFastlyMainConfigUri);
      currentMainUri = saved!.mainConfigUri;

      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();
      await tester.tap(customFinder);
      await tester.pumpAndSettle();
      expect(customInputFinder, findsOneWidget);

      const customUri = 'vless://custom-id@example.com:443?security=tls#MyExit';
      await tester.enterText(customInputFinder, customUri);
      await tester.tap(find.text('Save Settings'));
      await tester.pumpAndSettle();
      expect(saved!.mainConfigUri, customUri);
      currentMainUri = saved!.mainConfigUri;

      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();
      expect(customInputFinder, findsOneWidget);
      expect(
        tester.widget<TextField>(customInputFinder).controller?.text,
        customUri,
      );

      await tester.tap(find.text('Reset Defaults'));
      await tester.pumpAndSettle();
      expect(customInputFinder, findsNothing);
      await tester.tap(find.text('Save Settings'));
      await tester.pumpAndSettle();
      expect(saved!.mainConfigUri, kCloudflareMainConfigUri);
    },
  );

  test('FileAppStorage saves and reloads bridges, settings, and connection state across restarts', () async {
    final tempDir = await Directory.systemTemp.createTemp(
      'chori_storage_test_',
    );
    addTearDown(() => tempDir.delete(recursive: true));
    final file = File('${tempDir.path}${Platform.pathSeparator}state.json');

    final storage1 = FileAppStorage(file: file);
    const bridge = ProxyChainItem(
      index: 1,
      label: 'Bridge 1',
      hop: ConfigNode(
        id: 'b1',
        protocol: 'vless',
        remark: 'Frankfurt-1',
        address: '198.51.100.5',
        port: 443,
        rawUri: 'vless://id@198.51.100.5:443#Frankfurt-1',
      ),
      hopDelayMs: 80,
      chainDelayMs: 160,
      testedAt: 123456,
    );

    await storage1.save(
      const AppStateData(
        settings: AppSettingsData(
          proxyPort: 2025,
          allowLan: false,
          maxWorkingChains: 15,
          tcpConcurrency: 120,
          chainConcurrency: 12,
        ),
        bridges: [bridge],
        selectedBridgeId: 'b1',
        selectedMode: TunnelMode.systemProxy,
        wasConnected: true,
      ),
    );

    // Overwrite once more to verify atomic rename works repeatedly on Windows
    await storage1.save(
      const AppStateData(
        settings: AppSettingsData(
          proxyPort: 2026,
          allowLan: true,
          maxWorkingChains: 10,
          tcpConcurrency: 100,
          chainConcurrency: 10,
        ),
        bridges: [bridge],
        selectedBridgeId: 'b1',
        selectedMode: TunnelMode.systemProxy,
        wasConnected: true,
      ),
    );

    final storage2 = FileAppStorage(file: file);
    final loaded = await storage2.load();
    expect(loaded.bridges.length, 1);
    expect(loaded.bridges.first.label, 'Bridge 1');
    expect(loaded.bridges.first.hop.id, 'b1');
    expect(loaded.settings.proxyPort, 2026);
    expect(loaded.settings.allowLan, isTrue);
    expect(loaded.selectedBridgeId, 'b1');
    expect(loaded.selectedMode, TunnelMode.systemProxy);
    expect(loaded.wasConnected, isTrue);
  });

  testWidgets(
    'ChoriConnectApp restores bridges and auto-reconnects to last mode and bridge on open',
    (WidgetTester tester) async {
      await HttpOverrides.runWithHttpOverrides(() async {
        final server = await tester.runAsync(
          () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
        );
        if (server == null) fail('failed to bind mock server');
        server.idleTimeout = null;

        Map<String, dynamic>? connectPayload;
        int connectResponses = 0;
        bool disconnectCalled = false;
        bool scanStarted = false;
        server.listen((req) async {
          if (req.uri.path == '/api/status') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'connected': false, 'platform': 'windows'}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/main-config') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'id': 'm1',
                  'protocol': 'vless',
                  'remark': 'PL4 - Cloudflare',
                  'address': 'tonami.exmpl.test',
                  'port': 2087,
                  'rawUri': kDefaultMainConfigUri,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/connect') {
            final body = await utf8.decoder.bind(req).join();
            connectPayload = jsonDecode(body) as Map<String, dynamic>;
            final cid = connectPayload?['chainId'] ?? 'b1';
            await (req.response
                  ..statusCode = HttpStatus.ok
                  ..headers.contentType = ContentType.json
                  ..write(
                    jsonEncode({
                      'connected': true,
                      'mode': 'system_proxy',
                      'activeChainId': cid,
                      'httpPort': 2020,
                      'socksPort': 2020,
                      'allowLan': true,
                      'platform': 'windows',
                    }),
                  ))
                .close();
            connectResponses++;
            return;
          }
          if (req.uri.path == '/api/disconnect') {
            disconnectCalled = true;
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'connected': false, 'platform': 'windows'}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/scan/start') {
            scanStarted = true;
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'ok': true}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/events') {
            req.response.headers.set('Content-Type', 'text/event-stream');
            req.response.write(': ping\n\n');
            await req.response.flush();
            await req.response.close();
            return;
          }
          req.response.statusCode = HttpStatus.notFound;
          await req.response.close();
        });

        const savedBridge = ProxyChainItem(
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
        const savedBridge2 = ProxyChainItem(
          index: 2,
          label: 'Bridge 2',
          hop: ConfigNode(
            id: 'b2',
            protocol: 'vless',
            remark: 'Backup-Hop',
            address: '198.51.100.10',
            port: 443,
            rawUri: 'vless://id@198.51.100.10:443#Backup-Hop',
          ),
          hopDelayMs: 90,
          chainDelayMs: 190,
          testedAt: 2,
        );

        final storage = MemoryAppStorage(
          const AppStateData(
            settings: AppSettingsData(proxyPort: 2020, allowLan: true),
            bridges: [savedBridge, savedBridge2],
            selectedBridgeId: 'b1',
            selectedMode: TunnelMode.systemProxy,
            selectedRouteMode: RouteMode.bridge,
            wasConnected: true,
          ),
        );

        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 'tok'),
        );
        await tester.binding.setSurfaceSize(const Size(420, 720));
        addTearDown(() => tester.binding.setSurfaceSize(null));

        await tester.pumpWidget(
          ChoriConnectApp(clientOverride: client, storageOverride: storage),
        );
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 25)),
          );
          await tester.pump();
          if (find.text('Connected').evaluate().isNotEmpty) break;
        }

        // Default center tab is Connect with inline route & no proxy text
        expect(find.byKey(const ValueKey('nav_scan')), findsOneWidget);
        expect(find.byKey(const ValueKey('nav_connect')), findsOneWidget);
        expect(find.byKey(const ValueKey('nav_settings')), findsOneWidget);
        expect(find.text('Disconnect'), findsOneWidget);
        expect(find.text('Connected'), findsOneWidget);
        expect(find.text('You'), findsOneWidget);
        expect(find.text('Poland 4'), findsOneWidget);
        expect(find.textContaining('System Proxy ·'), findsNothing);
        expect(find.textContaining('HTTP / SOCKS5 Proxy:'), findsNothing);
        expect(find.text('DNS queries route inside Xray tunnel'), findsNothing);
        expect(connectPayload, isNotNull);
        expect(connectPayload?['chainId'], 'b1');
        expect(connectPayload?['mode'], 'system_proxy');
        expect(connectPayload?['httpPort'], 2020);
        expect(connectPayload?['allowLan'], isTrue);

        // Change bridge in dropdown while connected -> hot-swaps without disconnecting
        await tester.tap(find.byKey(const ValueKey('bridge_route_dropdown')));
        await tester.pumpAndSettle();
        await tester.tap(find.text('Bridge 2 (190 ms)').last);
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 25));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          if (connectPayload?['chainId'] == 'b2' &&
              connectResponses >= 2 &&
              find.text('Connected').evaluate().isNotEmpty &&
              find.text('Bridge 2').evaluate().isNotEmpty) {
            await tester.runAsync(
              () => Future<void>.delayed(const Duration(milliseconds: 20)),
            );
            await tester.pump();
            break;
          }
        }
        expect(disconnectCalled, isFalse);
        expect(connectPayload?['chainId'], 'b2');
        expect(find.text('Connected'), findsOneWidget);

        // Switch to Routes tab: one list with both bridges, the active one marked In use
        await tester.tap(find.byKey(const ValueKey('nav_scan')));
        await tester.pumpAndSettle();
        expect(find.text('2 working'), findsNothing);
        expect(find.text('Bridge 1'), findsOneWidget);
        expect(find.text('Bridge 2  In use'), findsOneWidget);

        await tester.tap(find.byKey(const ValueKey('route_filter_bridge')));
        await tester.pumpAndSettle();
        await tester.tap(find.byKey(const ValueKey('method_scan_button_bridge')));
        await tester.pump();
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 30)),
        );
        await tester.pump();
        expect(scanStarted, isTrue);

        // Switch to Settings tab (use pump since scan indicator is animating)
        await tester.tap(find.text('Settings'));
        await tester.pump(const Duration(milliseconds: 100));
        expect(find.text('Save Settings'), findsNothing);
        expect(find.text('Reset to defaults'), findsOneWidget);
        expect(find.byKey(const ValueKey('settings_app_version')), findsOneWidget);
        expect(
          tester.getRect(find.byKey(const ValueKey('settings_app_version'))).top,
          greaterThan(
            tester
                .getRect(find.byKey(const ValueKey('reset_default_settings_button')))
                .bottom,
          ),
        );

        // Switch back to center Connect tab: active bridge stays displayed during scan
        await tester.tap(find.byKey(const ValueKey('nav_connect')));
        await tester.pump(const Duration(milliseconds: 100));
        expect(find.text('Connected'), findsOneWidget);
        expect(find.text('Bridge 2'), findsOneWidget);

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.runAsync(() async {
          client.dispose();
          await server.close(force: true);
        });
      }, _PassthroughHttpOverrides());
    },
  );

  testWidgets(
    'Failed bridge hot-swap reverts UI to active bridge and allows retry',
    (WidgetTester tester) async {
      await HttpOverrides.runWithHttpOverrides(() async {
        final server = await tester.runAsync(
          () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
        );
        if (server == null) fail('failed to bind mock server');
        server.idleTimeout = null;

        bool failBridge2 = true;
        final List<String> requestedChains = [];
        server.listen((req) async {
          if (req.uri.path == '/api/status') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'connected': false, 'platform': 'windows'}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/main-config') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'id': 'm1',
                  'protocol': 'vless',
                  'remark': 'PL4 - Cloudflare',
                  'address': 'tonami.exmpl.test',
                  'port': 2087,
                  'rawUri': kDefaultMainConfigUri,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/connect') {
            final body = await utf8.decoder.bind(req).join();
            final payload = jsonDecode(body) as Map<String, dynamic>;
            final cid = (payload['chainId'] as String?) ?? '';
            requestedChains.add(cid);
            if (cid == 'b2' && failBridge2) {
              req.response
                ..statusCode = HttpStatus.badRequest
                ..headers.contentType = ContentType.json
                ..write(jsonEncode({'error': 'swap failed'}))
                ..close();
              return;
            }
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'connected': true,
                  'mode': 'local_proxy',
                  'activeChainId': cid,
                  'httpPort': 2020,
                  'socksPort': 2020,
                  'allowLan': true,
                  'platform': 'windows',
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/events') {
            req.response.headers.set('Content-Type', 'text/event-stream');
            req.response.write(': ping\n\n');
            await req.response.flush();
            await req.response.close();
            return;
          }
          req.response.statusCode = HttpStatus.notFound;
          await req.response.close();
        });

        const b1 = ProxyChainItem(
          index: 1,
          label: 'Bridge 1',
          hop: ConfigNode(
            id: 'b1',
            protocol: 'vless',
            remark: 'Hop-1',
            address: '198.51.100.9',
            port: 443,
            rawUri: 'vless://id@198.51.100.9:443#Hop-1',
          ),
          hopDelayMs: 70,
          chainDelayMs: 140,
          testedAt: 1,
        );
        const b2 = ProxyChainItem(
          index: 2,
          label: 'Bridge 2',
          hop: ConfigNode(
            id: 'b2',
            protocol: 'vless',
            remark: 'Hop-2',
            address: '198.51.100.10',
            port: 443,
            rawUri: 'vless://id@198.51.100.10:443#Hop-2',
          ),
          hopDelayMs: 90,
          chainDelayMs: 190,
          testedAt: 2,
        );

        final storage = MemoryAppStorage(
          const AppStateData(
            settings: AppSettingsData(proxyPort: 2020, allowLan: true),
            bridges: [b1, b2],
            selectedBridgeId: 'b1',
            selectedMode: TunnelMode.localProxy,
            selectedRouteMode: RouteMode.bridge,
            wasConnected: true,
          ),
        );

        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 'tok'),
        );
        await tester.binding.setSurfaceSize(const Size(420, 720));
        addTearDown(() => tester.binding.setSurfaceSize(null));

        await tester.pumpWidget(
          ChoriConnectApp(clientOverride: client, storageOverride: storage),
        );
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 25)),
          );
          await tester.pump();
          if (find.text('Connected').evaluate().isNotEmpty) break;
        }
        expect(find.text('Bridge 1'), findsOneWidget);

        // Attempt switch to Bridge 2 -> fails, UI reverts to Bridge 1 and shows error
        await tester.tap(find.byKey(const ValueKey('bridge_route_dropdown')));
        await tester.pumpAndSettle();
        await tester.tap(find.text('Bridge 2 (190 ms)').last);
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 25));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          if (find.text('swap failed').evaluate().isNotEmpty) break;
        }
        expect(find.text('swap failed'), findsOneWidget);
        expect(find.text('Bridge 1'), findsOneWidget);
        expect(requestedChains, ['b1', 'b2']);

        // Retry Bridge 2 after fixing server -> succeeds and switches to Bridge 2
        failBridge2 = false;
        await tester.tap(find.byKey(const ValueKey('bridge_route_dropdown')));
        await tester.pumpAndSettle();
        await tester.tap(find.text('Bridge 2 (190 ms)').last);
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 25));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          if (requestedChains.length == 3 &&
              find.text('Connected').evaluate().isNotEmpty &&
              find.text('Bridge 2').evaluate().isNotEmpty) {
            break;
          }
        }
        expect(requestedChains, ['b1', 'b2', 'b2']);
        expect(find.text('Connected'), findsOneWidget);
        expect(find.text('Bridge 2'), findsOneWidget);

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.runAsync(() async {
          client.dispose();
          await server.close(force: true);
        });
      }, _PassthroughHttpOverrides());
    },
  );

  testWidgets(
    'ChoriGlassBottomNav renders a plain three-tab bar with selection and status icons',
    (WidgetTester tester) async {
      int tab = 1;
      bool connected = false;
      bool connecting = false;
      bool blocked = false;
      bool scanning = false;
      late void Function(VoidCallback) rebuild;

      await tester.binding.setSurfaceSize(const Size(1280, 800));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      await tester.pumpWidget(
        StatefulBuilder(
          builder: (context, setState) {
            rebuild = setState;
            return MaterialApp(
              theme: ChoriTheme.build(Brightness.dark),
              home: Scaffold(
                body: const SizedBox.expand(),
                bottomNavigationBar: ChoriGlassBottomNav(
                  currentIndex: tab,
                  isConnected: connected,
                  isConnecting: connecting,
                  isBlocked: blocked,
                  isScanning: scanning,
                  onChanged: (idx) => setState(() => tab = idx),
                ),
              ),
            );
          },
        ),
      );

      // Liquid glass is active on Android too.
      expect(find.byType(BackdropFilter), findsOneWidget);
      expect(find.text('Routes'), findsOneWidget);
      expect(find.text('Connect'), findsOneWidget);
      expect(find.text('Settings'), findsOneWidget);

      // Bar spans the window; the tabs are capped at 520px and centered
      expect(tester.getSize(find.byType(ChoriGlassBottomNav)).width, 1280);
      final double tabsWidth =
          tester.getRect(find.byKey(const ValueKey('nav_settings'))).right -
          tester.getRect(find.byKey(const ValueKey('nav_scan'))).left;
      expect(tabsWidth, lessThanOrEqualTo(520.0));
      // A 60px bar floating 16px above the bottom edge.
      expect(tester.getSize(find.byType(ChoriGlassBottomNav)).height, 76);
      expect(
        tester.getRect(find.byKey(const ValueKey('nav_scan'))).bottom,
        lessThanOrEqualTo(800 - 16 - 6),
      );

      bool isSelected(String key) => tester
          .widget<Semantics>(
            find
                .descendant(
                  of: find.byKey(ValueKey(key)),
                  matching: find.byType(Semantics),
                )
                .first,
          )
          .properties
          .selected!;
      expect(isSelected('nav_connect'), isTrue);
      expect(isSelected('nav_scan'), isFalse);

      await tester.tap(find.byKey(const ValueKey('nav_scan')));
      await tester.pumpAndSettle();
      expect(tab, 0);
      expect(isSelected('nav_scan'), isTrue);

      await tester.tap(find.byKey(const ValueKey('nav_settings')));
      await tester.pumpAndSettle();
      expect(tab, 2);
      expect(isSelected('nav_settings'), isTrue);

      expect(
        find.descendant(
          of: find.byKey(const ValueKey('nav_scan')),
          matching: find.byType(AutoRouteIcon),
        ),
        findsOneWidget,
      );
      expect(find.text('Scanning'), findsNothing);
      final Rect routesIdleRect = tester.getRect(
        find.byKey(const ValueKey('nav_scan_routes_row')),
      );

      // Status indicator: Connect icon reflects connection status (no circle dot);
      // Routes moves down and shows centered animated radar + "Scanning" label
      // while scanning.
      Icon connectIcon() => tester.widget<Icon>(
        find.descendant(
          of: find.byKey(const ValueKey('nav_connect')),
          matching: find.byType(Icon),
        ),
      );

      final semanticsHandle = tester.ensureSemantics();
      expect(find.bySemanticsLabel('Connect'), findsOneWidget);
      expect(connectIcon().icon, Icons.power_settings_new_rounded);
      expect(connectIcon().color, const Color(0xFFD2D6DF));

      rebuild(() {
        connecting = true;
      });
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 300));
      expect(find.bySemanticsLabel('Connect, connecting'), findsOneWidget);
      expect(connectIcon().icon, Icons.power_settings_new_rounded);
      expect(connectIcon().color, ChoriPalette.dark.warning);

      rebuild(() {
        connecting = false;
        blocked = true;
      });
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 300));
      expect(find.bySemanticsLabel('Connect, blocked'), findsOneWidget);
      expect(connectIcon().icon, Icons.block_rounded);
      expect(connectIcon().color, ChoriPalette.dark.danger);

      rebuild(() {
        blocked = false;
        connected = true;
        scanning = true;
      });
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 350));
      expect(find.bySemanticsLabel('Connect, connected'), findsOneWidget);
      expect(find.bySemanticsLabel('Routes, scanning'), findsOneWidget);
      expect(connectIcon().icon, Icons.power_settings_new_rounded);
      expect(connectIcon().color, ChoriPalette.dark.success);
      final dots = tester
          .widgetList<Container>(find.byType(Container))
          .where((c) => c.decoration is BoxDecoration)
          .map((c) => c.decoration! as BoxDecoration)
          .where((d) => d.shape == BoxShape.circle)
          .toList();
      expect(dots, isEmpty);
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('nav_scan')),
          matching: find.byType(ScanningRadarIcon),
        ),
        findsOneWidget,
      );
      expect(find.text('Scanning'), findsOneWidget);
      final Rect navScanSlot = tester.getRect(
        find.byKey(const ValueKey('nav_scan')),
      );
      final Rect scanningRowRect = tester.getRect(
        find.byKey(const ValueKey('nav_scan_scanning_row')),
      );
      final Rect routesScanningRect = tester.getRect(
        find.byKey(const ValueKey('nav_scan_routes_row')),
      );
      expect(
        scanningRowRect.center.dx,
        closeTo(navScanSlot.center.dx, 0.5),
      );
      expect(
        routesScanningRect.center.dx,
        closeTo(navScanSlot.center.dx, 0.5),
      );
      expect(routesScanningRect.height, lessThan(routesIdleRect.height));
      expect(routesScanningRect.center.dy, greaterThan(routesIdleRect.center.dy));
      expect(scanningRowRect.center.dy, lessThan(routesScanningRect.center.dy));
      for (final (key, label) in [
        ('nav_connect', 'Connect'),
        ('nav_settings', 'Settings'),
      ]) {
        final slotRect = tester.getRect(find.byKey(ValueKey(key)));
        final rowRect = tester.getRect(
          find.descendant(
            of: find.byKey(ValueKey(key)),
            matching: find.byType(Row),
          ),
        );
        final iconRect = tester.getRect(
          find.descendant(
            of: find.byKey(ValueKey(key)),
            matching: find.byType(Icon),
          ),
        );
        final textRect = tester.getRect(
          find.descendant(
            of: find.byKey(ValueKey(key)),
            matching: find.text(label),
          ),
        );
        expect(rowRect.center.dx, closeTo(slotRect.center.dx, 0.5));
        expect(iconRect.center.dy, closeTo(slotRect.center.dy, 0.5));
        expect(textRect.center.dy, closeTo(slotRect.center.dy, 1.5));
      }
      semanticsHandle.dispose();

      // Each tab is clickable across its whole slot, shows a pointer, and
      // paints no hover fill: the lens is the only feedback.
      final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
      await mouse.addPointer(location: Offset.zero);
      addTearDown(mouse.removePointer);
      for (final (key, idx) in [
        ('nav_scan', 0),
        ('nav_connect', 1),
        ('nav_settings', 2),
      ]) {
        final slot = tester.getRect(find.byKey(ValueKey(key)));
        expect(slot.height, greaterThanOrEqualTo(44));
        // Near the left edge, well away from the label; the pill's rounded
        // corners themselves are outside the shape.
        final corner = slot.centerLeft + const Offset(6, 0);
        await mouse.moveTo(corner);
        await tester.pump();
        expect(
          RendererBinding.instance.mouseTracker.debugDeviceActiveCursor(1),
          SystemMouseCursors.click,
        );
        final ink = tester.widget<InkWell>(
          find.descendant(
            of: find.byKey(ValueKey(key)),
            matching: find.byType(InkWell),
          ),
        );
        expect(
          ink.overlayColor?.resolve({WidgetState.hovered}),
          Colors.transparent,
        );
        await tester.tapAt(corner);
        await tester.pump(const Duration(milliseconds: 450));
        expect(tab, idx);
      }
    },
  );

  test('AppSettingsData defaults closeBehavior to minimizeToTray and FileAppStorage persists exitApp', () async {
    const defaults = AppSettingsData();
    expect(defaults.closeBehavior, CloseButtonBehavior.minimizeToTray);
    expect(
      AppSettingsData.fromJson(const {}).closeBehavior,
      CloseButtonBehavior.minimizeToTray,
    );

    final tempDir = await Directory.systemTemp.createTemp(
      'chori_close_behavior_',
    );
    addTearDown(() => tempDir.delete(recursive: true));
    final file = File('${tempDir.path}${Platform.pathSeparator}state.json');

    final storage1 = FileAppStorage(file: file);
    await storage1.save(
      const AppStateData(
        settings: AppSettingsData(closeBehavior: CloseButtonBehavior.exitApp),
      ),
    );

    final storage2 = FileAppStorage(file: file);
    final loaded = await storage2.load();
    expect(loaded.settings.closeBehavior, CloseButtonBehavior.exitApp);
  });

  testWidgets(
    'ConfigSettingsDialog allows switching Close Button Behavior and resets to Minimize to Tray',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 900));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      SourceSettingsResult? saved;
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Builder(
              builder: (context) {
                return ElevatedButton(
                  onPressed: () async {
                    saved = await showDialog<SourceSettingsResult>(
                      context: context,
                      builder: (_) => const ConfigSettingsDialog(
                        mainConfigUri: kDefaultMainConfigUri,
                        bootstrapProxy: '',
                        dnsServer: '1.1.1.1',
                      ),
                    );
                  },
                  child: const Text('Open'),
                );
              },
            ),
          ),
        ),
      );

      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();

      final closeDropdown = find.byKey(
        const ValueKey('close_behavior_dropdown'),
      );
      await tester.ensureVisible(closeDropdown);
      await tester.pumpAndSettle();

      expect(find.text('Close button'), findsOneWidget);
      expect(find.text('Hide to tray'), findsOneWidget);
      // Lives in the App group, above the Advanced scanner settings
      expect(
        tester.getTopLeft(closeDropdown).dy,
        lessThan(tester.getTopLeft(find.text('Advanced')).dy),
      );
      final closeMenu = tester.widget<PopupMenuButton<CloseButtonBehavior>>(
        closeDropdown,
      );
      expect(closeMenu.tooltip, '');

      await tester.tap(closeDropdown);
      await tester.pumpAndSettle();
      expect(find.text('Quit'), findsOneWidget);
      await tester.tap(find.text('Quit').last);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Save Settings'));
      await tester.pumpAndSettle();
      expect(saved?.closeBehavior, CloseButtonBehavior.exitApp);

      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();
      await tester.ensureVisible(closeDropdown);
      await tester.pumpAndSettle();
      await tester.tap(closeDropdown);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Quit').last);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Reset Defaults'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Save Settings'));
      await tester.pumpAndSettle();
      expect(saved?.closeBehavior, CloseButtonBehavior.minimizeToTray);
    },
  );

  testWidgets(
    'ChoriConnectApp syncs tunnel mode and close behavior with desktop tray channel',
    (WidgetTester tester) async {
      await HttpOverrides.runWithHttpOverrides(() async {
        final server = await tester.runAsync(
          () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
        );
        if (server == null) fail('failed to bind mock server');
        server.idleTimeout = null;

        String currentMode = 'local_proxy';
        server.listen((req) async {
          if (req.uri.path == '/api/status') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'connected': false, 'platform': 'windows'}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/main-config') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'id': 'm1',
                  'protocol': 'vless',
                  'remark': 'PL4 - Cloudflare',
                  'address': 'tonami.exmpl.test',
                  'port': 2087,
                  'rawUri': kDefaultMainConfigUri,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/connect') {
            final body = await utf8.decoder.bind(req).join();
            final payload = jsonDecode(body) as Map<String, dynamic>;
            currentMode = (payload['mode'] as String?) ?? 'local_proxy';
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'connected': true,
                  'mode': currentMode,
                  'activeChainId': payload['chainId'] ?? 'b1',
                  'httpPort': 2020,
                  'socksPort': 2020,
                  'allowLan': true,
                  'platform': 'windows',
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/events') {
            req.response.headers.set('Content-Type', 'text/event-stream');
            req.response.write(': ping\n\n');
            await req.response.flush();
            await req.response.close();
            return;
          }
          req.response.statusCode = HttpStatus.notFound;
          await req.response.close();
        });

        final List<Map<String, dynamic>> traySyncCalls = [];
        final messenger =
            TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
        messenger.setMockMethodCallHandler(DesktopTrayService.channel, (
          call,
        ) async {
          if (call.method == 'syncState') {
            traySyncCalls.add(Map<String, dynamic>.from(call.arguments as Map));
          }
          return null;
        });
        addTearDown(
          () => messenger.setMockMethodCallHandler(
            DesktopTrayService.channel,
            null,
          ),
        );

        const bridge = ProxyChainItem(
          index: 1,
          label: 'Bridge 1',
          hop: ConfigNode(
            id: 'b1',
            protocol: 'vless',
            remark: 'Hop-1',
            address: '198.51.100.9',
            port: 443,
            rawUri: 'vless://id@198.51.100.9:443#Hop-1',
          ),
          hopDelayMs: 70,
          chainDelayMs: 140,
          testedAt: 1,
        );

        final storage = MemoryAppStorage(
          const AppStateData(
            settings: AppSettingsData(),
            bridges: [bridge],
            selectedBridgeId: 'b1',
            selectedMode: TunnelMode.localProxy,
            wasConnected: true,
          ),
        );

        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 'tok'),
        );
        await tester.binding.setSurfaceSize(const Size(420, 720));
        addTearDown(() => tester.binding.setSurfaceSize(null));

        await tester.pumpWidget(
          ChoriConnectApp(clientOverride: client, storageOverride: storage),
        );
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 25)),
          );
          await tester.pump();
          if (find.text('Connected').evaluate().isNotEmpty) break;
        }

        expect(traySyncCalls, isNotEmpty);
        expect(traySyncCalls.last['tunnelMode'], 'local_proxy');
        expect(traySyncCalls.last['closeBehavior'], 'minimize_to_tray');
        expect(traySyncCalls.last['connected'], isTrue);

        // Select Set System Proxy from tray menu -> syncs home page & reconnects core
        final ByteData? modeMsg = const StandardMethodCodec().encodeMethodCall(
          const MethodCall('onTunnelModeSelected', 'system_proxy'),
        );
        await tester.runAsync(
          () => messenger.handlePlatformMessage(
            DesktopTrayService.channel.name,
            modeMsg,
            (_) {},
          ),
        );
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          if (currentMode == 'system_proxy' &&
              find.text('System proxy').evaluate().isNotEmpty) {
            break;
          }
        }
        expect(currentMode, 'system_proxy');
        expect(find.text('System proxy'), findsOneWidget);
        expect(traySyncCalls.last['tunnelMode'], 'system_proxy');

        // Change Close Button Behavior in Settings -> syncs to tray channel
        await tester.tap(find.byKey(const ValueKey('nav_settings')));
        await tester.pump(const Duration(milliseconds: 250));
        final closeDropdown = find.byKey(
          const ValueKey('close_behavior_dropdown'),
        );
        await tester.ensureVisible(closeDropdown);
        await tester.pump(const Duration(milliseconds: 100));
        await tester.tap(closeDropdown);
        await tester.pump(const Duration(milliseconds: 200));
        await tester.pump(const Duration(milliseconds: 200));
        await tester.tap(find.text('Quit').last);
        await tester.pump(const Duration(milliseconds: 200));
        for (int i = 0; i < 20; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          if (traySyncCalls.last['closeBehavior'] == 'exit_app') break;
        }
        expect(traySyncCalls.last['closeBehavior'], 'exit_app');

        // Quit requested from tray menu completes cleanly
        final ByteData? quitMsg = const StandardMethodCodec().encodeMethodCall(
          const MethodCall('onQuitRequested'),
        );
        bool quitHandled = false;
        await tester.runAsync(
          () => messenger.handlePlatformMessage(
            DesktopTrayService.channel.name,
            quitMsg,
            (reply) {
              if (reply != null) {
                final decoded = const StandardMethodCodec().decodeEnvelope(
                  reply,
                );
                quitHandled = decoded == true;
              }
            },
          ),
        );
        expect(quitHandled, isTrue);

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.runAsync(() async {
          client.dispose();
          await server.close(force: true);
        });
      }, _PassthroughHttpOverrides());
    },
  );

  testWidgets(
    'SettingsPage auto-saves changes without Save button and resets defaults at bottom',
    (WidgetTester tester) async {
      await HttpOverrides.runWithHttpOverrides(() async {
        final server = await tester.runAsync(
          () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
        );
        if (server == null) fail('failed to bind mock server');
        server.idleTimeout = null;

        server.listen((req) async {
          if (req.uri.path == '/api/status') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'connected': false, 'platform': 'windows'}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/main-config') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'id': 'm1',
                  'protocol': 'vless',
                  'remark': 'PL4 - Cloudflare',
                  'address': 'tonami.exmpl.test',
                  'port': 2087,
                  'rawUri': kDefaultMainConfigUri,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/events') {
            req.response.headers.set('Content-Type', 'text/event-stream');
            req.response.write(': ping\n\n');
            await req.response.flush();
            await req.response.close();
            return;
          }
          req.response.statusCode = HttpStatus.notFound;
          await req.response.close();
        });

        final storage = MemoryAppStorage();
        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 'tok'),
        );
        await tester.binding.setSurfaceSize(const Size(420, 760));
        addTearDown(() => tester.binding.setSurfaceSize(null));

        await tester.pumpWidget(
          ChoriConnectApp(clientOverride: client, storageOverride: storage),
        );
        for (int i = 0; i < 30; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          if (find.text('Settings').evaluate().isNotEmpty) break;
        }

        await tester.tap(find.byKey(const ValueKey('nav_settings')));
        await tester.pumpAndSettle();

        // No Save button, appearance toggle, Saves as you go text, or Exit server box;
        // short groups, Advanced folded, and a quiet reset link at the end
        expect(find.text('Save Settings'), findsNothing);
        expect(find.text('Appearance'), findsNothing);
        expect(find.text('Dark Appearance'), findsNothing);
        expect(find.text('Saves as you go'), findsNothing);
        expect(find.text('Exit server'), findsNothing);
        expect(find.text('Connection'), findsOneWidget);
        expect(find.text('App'), findsOneWidget);
        expect(find.text('Advanced'), findsOneWidget);
        expect(find.text('Max bridges'), findsNothing);

        final connectionTop = tester.getTopLeft(find.text('Connection')).dy;
        final appTop = tester.getTopLeft(find.text('App')).dy;
        final advancedTop = tester.getTopLeft(find.text('Advanced')).dy;
        expect(appTop, greaterThan(connectionTop));
        expect(advancedTop, greaterThan(appTop));

        final resetFinder = find.byKey(
          const ValueKey('reset_default_settings_button'),
        );
        expect(find.text('Reset to defaults'), findsOneWidget);
        await tester.ensureVisible(resetFinder);
        await tester.pumpAndSettle();
        expect(
          tester.getTopLeft(resetFinder).dy,
          greaterThan(tester.getBottomLeft(find.text('Advanced')).dy),
        );

        // Advanced opens the scanner numbers and bootstrap proxy
        await tester.ensureVisible(find.text('Advanced'));
        await tester.tap(
          find.byKey(const ValueKey('advanced_settings_toggle')),
        );
        await tester.pumpAndSettle();
        expect(find.text('Max bridges'), findsOneWidget);
        expect(find.text('Bootstrap proxy'), findsOneWidget);
        expect(
          tester.getTopLeft(find.text('Bootstrap proxy')).dy,
          greaterThan(tester.getTopLeft(find.text('Max bridges')).dy),
        );

        // Edit Proxy Port, TCP Concurrency, and Allow LAN
        final portField = find.byWidgetPredicate(
          (w) => w is TextField && w.decoration?.hintText == '2020',
        );
        await tester.ensureVisible(portField);
        await tester.enterText(portField, '2080');
        await tester.pumpAndSettle();

        final tcpField = find.byWidgetPredicate(
          (w) => w is TextField && w.decoration?.hintText == '100',
        );
        await tester.ensureVisible(tcpField);
        await tester.enterText(tcpField, '5');
        await tester.pump();
        expect(tester.widget<TextField>(tcpField).controller?.text, '5');
        await tester.enterText(tcpField, '50');
        await tester.pumpAndSettle();
        expect(tester.widget<TextField>(tcpField).controller?.text, '50');

        final lanSwitch = find.descendant(
          of: find
              .ancestor(
                of: find.text('Allow LAN devices'),
                matching: find.byType(InkWell),
              )
              .first,
          matching: find.byType(Switch),
        );
        await tester.ensureVisible(lanSwitch);
        await tester.tap(lanSwitch);
        await tester.pumpAndSettle();

        final saved = await storage.load();
        expect(saved.settings.mainConfigUri, kCloudflareMainConfigUri);
        expect(saved.settings.proxyPort, 2080);
        expect(saved.settings.tcpConcurrency, 50);
        expect(saved.settings.allowLan, isFalse);

        // Tap Reset Default Settings and verify defaults are restored and saved
        await tester.ensureVisible(resetFinder);
        await tester.pumpAndSettle();
        await tester.tap(resetFinder);
        await tester.pumpAndSettle();

        final resetState = await storage.load();
        expect(resetState.settings.mainConfigUri, kCloudflareMainConfigUri);
        expect(resetState.settings.proxyPort, kDefaultProxyPort);
        expect(resetState.settings.tcpConcurrency, kDefaultTcpConcurrency);
        expect(resetState.settings.allowLan, kDefaultAllowLan);
        expect(resetState.settings.runAtStartup, isFalse);
        expect(resetState.settings.closeBehavior, kDefaultCloseBehavior);
        expect(
          tester.widget<TextField>(portField).controller?.text,
          '$kDefaultProxyPort',
        );
        expect(
          tester.widget<TextField>(tcpField).controller?.text,
          '$kDefaultTcpConcurrency',
        );

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.runAsync(() async {
          client.dispose();
          await server.close(force: true);
        });
      }, _PassthroughHttpOverrides());
    },
  );

  testWidgets(
    'Kill switch omits connected badge, shows fail-closed lock banner without disable button, and has no settings option',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 720));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      const chain1 = ProxyChainItem(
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

      EngineStatus status = const EngineStatus(
        connected: true,
        mode: TunnelMode.tun,
        platform: 'windows',
        isElevated: true,
        killSwitchActive: true,
        killSwitchLocked: false,
      );
      late void Function(VoidCallback) rebuild;

      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: StatefulBuilder(
              builder: (context, setState) {
                rebuild = setState;
                return ConnectionDeck(
                  status: status,
                  progress: const ScanProgress(),
                  selectedChain: chain1,
                  selectedMode: TunnelMode.tun,
                  chains: const [chain1],
                  busyConnecting: false,
                  connectError: '',
                  onModeChanged: (_) {},
                  onToggleConnect: () {},
                );
              },
            ),
          ),
        ),
      );

      expect(
        find.byKey(const ValueKey('kill_switch_active_badge')),
        findsNothing,
      );
      expect(find.text('Kill Switch Active'), findsNothing);
      expect(
        find.byKey(const ValueKey('kill_switch_locked_banner')),
        findsNothing,
      );

      // Unexpected drop -> Kill Switch Locked banner with no button to turn off kill switch
      rebuild(() {
        status = const EngineStatus(
          connected: false,
          mode: TunnelMode.tun,
          platform: 'windows',
          isElevated: true,
          killSwitchActive: true,
          killSwitchLocked: true,
          error: 'VPN tunnel interrupted (interface unavailable (poll flags 0x8)) — all traffic blocked to prevent direct leaks',
        );
      });
      await tester.pump();

      expect(
        find.textContaining('Reason: interface unavailable (poll flags 0x8)'),
        findsOneWidget,
      );
      expect(blockedReason('Tunnel reconnect failed'), isEmpty);
      expect(find.text('Traffic blocked'), findsOneWidget);
      expect(find.text('All traffic blocked'), findsOneWidget);
      expect(
        find.byKey(const ValueKey('kill_switch_locked_banner')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('disable_kill_switch_button')),
        findsNothing,
      );
      expect(find.text('Turn off kill switch'), findsNothing);

      // EngineStatus.fromJson parses killSwitchActive and killSwitchLocked safely
      final parsed = EngineStatus.fromJson({
        'connected': false,
        'killSwitchActive': true,
        'killSwitchLocked': true,
      });
      expect(parsed.killSwitchActive, isTrue);
      expect(parsed.killSwitchLocked, isTrue);
      expect(EngineStatus.fromJson(const {}).killSwitchActive, isFalse);
      expect(EngineStatus.fromJson(const {}).killSwitchLocked, isFalse);

      // SettingsPage must not expose any Kill Switch setting option
      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: SettingsPage(
              settings: const AppSettingsData(),
              onSave: (_, {bool immediate = true}) {},
            ),
          ),
        ),
      );
      expect(find.textContaining('Kill Switch'), findsNothing);
    },
  );

  testWidgets(
    'ChainListPanel saves and unsaves from the row menu without selecting, and puts saved routes first',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(360, 720));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      const fastChain = ProxyChainItem(
        index: 1,
        label: 'Bridge 1',
        hop: ConfigNode(
          id: 'hop-1',
          protocol: 'vless',
          remark: 'Fast-Unsaved-Node-Long-Remark',
          address: '198.51.100.1',
          port: 443,
          rawUri: 'vless://x@198.51.100.1:443',
        ),
        hopDelayMs: 50,
        chainDelayMs: 110,
        speedBytesPerSec: 2 * 1024 * 1024,
        testedAt: 1,
      );
      const slowChain = ProxyChainItem(
        index: 2,
        label: 'Bridge 2',
        hop: ConfigNode(
          id: 'hop-2',
          protocol: 'trojan',
          remark: 'Slower-Saved-Node',
          address: '198.51.100.2',
          port: 443,
          rawUri: 'trojan://x@198.51.100.2:443',
        ),
        hopDelayMs: 140,
        chainDelayMs: 280,
        speedBytesPerSec: 512 * 1024,
        testedAt: 2,
      );

      ProxyChainItem? selected;
      final List<ProxyChainItem> saved = [];
      List<ProxyChainItem> scanned = [fastChain, slowChain];
      late void Function(VoidCallback) rebuild;

      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: StatefulBuilder(
              builder: (context, setState) {
                rebuild = setState;
                return ChainListPanel(
                  chains: scanned,
                  savedChains: saved,
                  progress: const ScanProgress(phase: 'done'),
                  selectedChain: selected,
                  activeChainId: '',
                  searchQuery: '',
                  sortMode: ChainSortMode.fastest,
                  onSearchChanged: (_) {},
                  onSortChanged: (_) {},
                  onSelectChain: (c) => setState(() => selected = c),
                  onToggleSaveChain: (c) {
                    setState(() {
                      final idx = saved.indexWhere((s) => s.hop.id == c.hop.id);
                      if (idx >= 0) {
                        saved.removeAt(idx);
                      } else {
                        saved.add(c);
                      }
                    });
                  },
                  onStartScan: () {},
                  onOpenImport: () {},
                );
              },
            ),
          ),
        ),
      );

      // The fastest (Bridge 1) is above Bridge 2
      expect(find.text('Saved'), findsNothing);
      expect(
        tester.getTopLeft(find.text('Bridge 1')).dy,
        lessThan(tester.getTopLeft(find.text('Bridge 2')).dy),
      );

      // The menu ends the row, after the speed
      final menu2 = find.byKey(const ValueKey('route_menu_hop-2'));
      expect(
        tester.getTopLeft(menu2).dx,
        greaterThanOrEqualTo(tester.getTopRight(find.text('512.0 KB/s')).dx),
      );
      await tester.tap(menu2);
      await tester.pumpAndSettle();
      final p = ChoriTheme.paletteOf(tester.element(menu2));
      expect(tester.widget<Text>(find.text('Save')).style?.color, p.ink);
      expect(find.text('Unsave'), findsNothing);
      // Nothing to share with here
      expect(find.text('Share'), findsNothing);

      // Saving Bridge 2 does not select it and moves it to Saved
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      expect(selected, isNull);
      expect(saved.single.label, 'Bridge 2');
      expect(find.text('Saved'), findsOneWidget);
      expect(
        tester.getTopLeft(find.text('Bridge 2')).dy,
        lessThan(tester.getTopLeft(find.text('Bridge 1')).dy),
      );
      expect(
        tester.getTopLeft(find.text('Saved')).dy,
        lessThan(tester.getTopLeft(find.text('Bridge 2')).dy),
      );

      // Clearing scanned bridges still keeps Bridge 2 saved
      rebuild(() => scanned = []);
      await tester.pumpAndSettle();
      expect(find.text('Saved'), findsOneWidget);
      expect(find.text('Bridge 2'), findsOneWidget);
      expect(find.text('Bridge 1'), findsNothing);
      expect(find.text('0 working'), findsNothing);

      // Its menu now offers a red Unsave
      await tester.tap(menu2);
      await tester.pumpAndSettle();
      expect(find.text('Save'), findsNothing);
      expect(tester.widget<Text>(find.text('Unsave')).style?.color, p.danger);
      await tester.tap(find.text('Unsave'));
      await tester.pumpAndSettle();
      expect(saved, isEmpty);
      expect(selected, isNull);
    },
  );

  testWidgets(
    'ConnectionDeck bridge dropdown shows saved bridges first with bookmark icon',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 720));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      const b1 = ProxyChainItem(
        index: 1,
        label: 'Bridge 1',
        hop: ConfigNode(
          id: 'hop-1',
          protocol: 'vless',
          remark: 'Fast-Node',
          address: '198.51.100.1',
          port: 443,
          rawUri: 'vless://x@198.51.100.1:443',
        ),
        hopDelayMs: 60,
        chainDelayMs: 120,
        testedAt: 1,
      );
      const b2 = ProxyChainItem(
        index: 2,
        label: 'Bridge 2',
        hop: ConfigNode(
          id: 'hop-2',
          protocol: 'vless',
          remark: 'Saved-Node',
          address: '198.51.100.2',
          port: 443,
          rawUri: 'vless://x@198.51.100.2:443',
        ),
        hopDelayMs: 110,
        chainDelayMs: 220,
        testedAt: 2,
      );

      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: ConnectionDeck(
              status: const EngineStatus(platform: 'windows', isElevated: true),
              progress: const ScanProgress(),
              selectedChain: b1,
              selectedMode: TunnelMode.localProxy,
              selectedRouteMode: RouteMode.bridge,
              chains: const [b1, b2],
              savedChains: const [b2],
              busyConnecting: false,
              connectError: '',
              onModeChanged: (_) {},
              onToggleConnect: () {},
            ),
          ),
        ),
      );

      await tester.tap(find.byKey(const ValueKey('bridge_route_dropdown')));
      await tester.pumpAndSettle();

      expect(find.text('Bridge 2 (220 ms)'), findsOneWidget);
      expect(find.text('Bridge 1 (120 ms)'), findsOneWidget);
      expect(find.byIcon(Icons.bookmark_rounded), findsOneWidget);
      expect(
        tester.getTopLeft(find.text('Bridge 2 (220 ms)')).dy,
        lessThan(tester.getTopLeft(find.text('Bridge 1 (120 ms)')).dy),
      );
    },
  );

  test(
    'FileAppStorage saves and reloads savedBridges across restarts',
    () async {
      final tempDir = await Directory.systemTemp.createTemp(
        'chori_saved_bridges_',
      );
      addTearDown(() => tempDir.delete(recursive: true));
      final file = File('${tempDir.path}${Platform.pathSeparator}state.json');

      const savedBridge = ProxyChainItem(
        index: 2,
        label: 'Bridge 2',
        hop: ConfigNode(
          id: 'saved-1',
          protocol: 'trojan',
          remark: 'Saved-Relay',
          address: '198.51.100.22',
          port: 443,
          rawUri: 'trojan://pw@198.51.100.22:443#Saved-Relay',
        ),
        hopDelayMs: 85,
        chainDelayMs: 170,
        testedAt: 42,
      );

      final storage1 = FileAppStorage(file: file);
      await storage1.save(const AppStateData(savedBridges: [savedBridge]));

      final storage2 = FileAppStorage(file: file);
      final loaded = await storage2.load();
      expect(loaded.savedBridges.length, 1);
      expect(loaded.savedBridges.first.hop.id, 'saved-1');
      expect(loaded.savedBridges.first.hop.remark, 'Saved-Relay');
    },
  );

  testWidgets(
    'ChoriConnectApp persists bookmarked bridge, keeps it first on both pages, and retains it across Renew Scan',
    (WidgetTester tester) async {
      await HttpOverrides.runWithHttpOverrides(() async {
        final server = await tester.runAsync(
          () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
        );
        if (server == null) fail('failed to bind mock server');
        server.idleTimeout = null;

        server.listen((req) async {
          if (req.uri.path == '/api/status') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'connected': false, 'platform': 'windows'}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/main-config') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'id': 'm1',
                  'protocol': 'vless',
                  'remark': 'PL4 - Cloudflare',
                  'address': 'tonami.exmpl.test',
                  'port': 2087,
                  'rawUri': kDefaultMainConfigUri,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/countries') {
            final body =
                jsonDecode(await utf8.decodeStream(req)) as Map<String, dynamic>;
            expect(
              body['addresses'],
              unorderedEquals(['198.51.100.9', '198.51.100.10']),
            );
            req.response
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'countries': {'198.51.100.9': 'KZ'},
                  'cloudflare': ['198.51.100.9'],
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/scan/start') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'ok': true}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/events') {
            req.response.headers.set('Content-Type', 'text/event-stream');
            req.response.write(': ping\n\n');
            await req.response.flush();
            await req.response.close();
            return;
          }
          req.response.statusCode = HttpStatus.notFound;
          await req.response.close();
        });

        const b1 = ProxyChainItem(
          index: 1,
          label: 'Bridge 1',
          hop: ConfigNode(
            id: 'b1',
            protocol: 'vless',
            remark: 'Hop-1',
            address: '198.51.100.9',
            port: 443,
            rawUri: 'vless://id@198.51.100.9:443#Hop-1',
          ),
          hopDelayMs: 60,
          chainDelayMs: 120,
          testedAt: 1,
        );
        const b2 = ProxyChainItem(
          index: 2,
          label: 'Bridge 2',
          hop: ConfigNode(
            id: 'b2',
            protocol: 'vless',
            remark: '\u{1F1FA}\u{1F1E6} Hop-2',
            address: '198.51.100.10',
            port: 443,
            rawUri: 'vless://id@198.51.100.10:443#Hop-2',
          ),
          hopDelayMs: 100,
          chainDelayMs: 210,
          testedAt: 2,
          // Found by an older version, which asked where the traffic comes out.
          country: 'PL',
        );

        final storage = MemoryAppStorage(
          const AppStateData(
            bridges: [b1, b2],
            selectedBridgeId: 'b1',
            selectedMode: TunnelMode.localProxy,
            selectedRouteMode: RouteMode.bridge,
          ),
        );
        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 'tok'),
        );
        await tester.binding.setSurfaceSize(const Size(420, 720));
        addTearDown(() => tester.binding.setSurfaceSize(null));

        await tester.pumpWidget(
          ChoriConnectApp(clientOverride: client, storageOverride: storage),
        );
        for (int i = 0; i < 30; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          if (find.text('Not connected').evaluate().isNotEmpty) break;
        }

        // Go to Routes and save Bridge 2
        await tester.tap(find.byKey(const ValueKey('nav_scan')));
        await tester.pumpAndSettle();
        await tester.tap(find.byKey(const ValueKey('route_menu_b2')));
        await tester.pumpAndSettle();
        await tester.tap(find.text('Save'));
        await tester.pumpAndSettle();

        // The countries came from the core, without a scan
        for (
          int i = 0;
          i < 250 && (await storage.load()).bridges.first.country.isEmpty;
          i++
        ) {
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
        }
        await tester.pumpAndSettle();
        final countries = {
          for (final line in tester.widgetList<FlagText>(find.byType(FlagText)))
            line.text: line.country,
        };
        expect(countries['198.51.100.9 · VLESS TCP'], 'KZ');
        expect(countries['198.51.100.10 · VLESS TCP'], 'UA');

        // In storage and listed first under Saved
        final persisted = await storage.load();
        expect(persisted.savedBridges.map((c) => c.hop.id).toList(), ['b2']);
        expect(persisted.savedBridges.single.country, 'UA');
        expect(persisted.bridges.first.country, 'KZ');
        expect(persisted.bridges.first.cloudflare, isTrue);
        expect(persisted.savedBridges.single.cloudflare, isFalse);
        expect(find.text('Saved'), findsOneWidget);
        expect(
          tester.getTopLeft(find.text('Bridge 2')).dy,
          lessThan(tester.getTopLeft(find.text('Bridge 1')).dy),
        );

        // Go to Home page and verify dropdown lists Bridge 2 first
        await tester.tap(find.byKey(const ValueKey('nav_connect')));
        await tester.pumpAndSettle();
        await tester.tap(find.byKey(const ValueKey('bridge_route_dropdown')));
        await tester.pumpAndSettle();
        expect(
          tester.getTopLeft(find.text('Bridge 2 (210 ms)')).dy,
          lessThan(tester.getTopLeft(find.text('Bridge 1 (120 ms)')).dy),
        );
        await tester.tap(find.text('Bridge 2 (210 ms)').last);
        await tester.pumpAndSettle();

        // Scan Bridges clears scanned bridges, but saved Bridge 2 stays on both pages
        await tester.tap(find.byKey(const ValueKey('nav_scan')));
        await tester.pumpAndSettle();
        await tester.tap(find.byKey(const ValueKey('route_filter_bridge')));
        await tester.pumpAndSettle();
        await tester.tap(find.byKey(const ValueKey('method_scan_button_bridge')));
        await tester.pump();
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 20)),
        );
        await tester.pump();
        expect(find.text('0 working'), findsNothing);
        expect(find.text('Saved'), findsOneWidget);
        expect(find.text('Bridge 2'), findsOneWidget);
        expect(find.text('Bridge 1'), findsNothing);

        await tester.tap(find.byKey(const ValueKey('nav_connect')));
        await tester.pump(const Duration(milliseconds: 100));
        expect(find.text('Bridge 2'), findsOneWidget);

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.runAsync(() async {
          client.dispose();
          await server.close(force: true);
        });
      }, _PassthroughHttpOverrides());
    },
  );

  testWidgets(
    'Run at Startup defaults to off, toggles via StartupService channel, persists, and resets',
    (WidgetTester tester) async {
      expect(kDefaultRunAtStartup, isFalse);
      expect(const AppSettingsData().runAtStartup, isFalse);
      expect(AppSettingsData.fromJson(const {}).runAtStartup, isFalse);

      await HttpOverrides.runWithHttpOverrides(() async {
        final server = await tester.runAsync(
          () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
        );
        if (server == null) fail('failed to bind mock server');
        server.idleTimeout = null;
        server.listen((req) async {
          if (req.uri.path == '/api/status') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'connected': false, 'platform': 'windows'}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/main-config') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'id': 'm1',
                  'protocol': 'vless',
                  'remark': 'PL4 - Cloudflare',
                  'address': 'tonami.exmpl.test',
                  'port': 2087,
                  'rawUri': kDefaultMainConfigUri,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/events') {
            req.response.headers.set('Content-Type', 'text/event-stream');
            req.response.write(': ping\n\n');
            await req.response.flush();
            await req.response.close();
            return;
          }
          req.response.statusCode = HttpStatus.notFound;
          await req.response.close();
        });

        bool osStartupState = false;
        final List<bool> setCalls = [];
        final messenger =
            TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
        messenger.setMockMethodCallHandler(StartupService.channel, (
          call,
        ) async {
          if (call.method == 'isEnabled') {
            return osStartupState;
          }
          if (call.method == 'setEnabled') {
            final args = Map<Object?, Object?>.from(call.arguments as Map);
            final enabled = args['enabled'] as bool;
            osStartupState = enabled;
            setCalls.add(enabled);
            return enabled;
          }
          return null;
        });
        addTearDown(
          () =>
              messenger.setMockMethodCallHandler(StartupService.channel, null),
        );

        final storage = MemoryAppStorage();
        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 'tok'),
        );
        await tester.binding.setSurfaceSize(const Size(420, 760));
        addTearDown(() => tester.binding.setSurfaceSize(null));

        await tester.pumpWidget(
          ChoriConnectApp(clientOverride: client, storageOverride: storage),
        );
        for (int i = 0; i < 30; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          if (find.text('Settings').evaluate().isNotEmpty) break;
        }

        // Default is off and boot does not call setEnabled(true)
        expect(setCalls, isEmpty);

        await tester.tap(find.byKey(const ValueKey('nav_settings')));
        await tester.pumpAndSettle();

        final startupSwitchFinder = find.byKey(
          const ValueKey('run_at_startup_switch'),
        );
        await tester.ensureVisible(startupSwitchFinder);
        await tester.pumpAndSettle();
        expect(find.text('Run at startup'), findsOneWidget);
        expect(tester.widget<Switch>(startupSwitchFinder).value, isFalse);

        // Toggle ON
        await tester.tap(startupSwitchFinder);
        await tester.pumpAndSettle();
        expect(tester.widget<Switch>(startupSwitchFinder).value, isTrue);
        expect(setCalls, [true]);
        expect(osStartupState, isTrue);
        expect((await storage.load()).settings.runAtStartup, isTrue);

        // Reset Default Settings turns it back OFF
        final resetFinder = find.byKey(
          const ValueKey('reset_default_settings_button'),
        );
        await tester.ensureVisible(resetFinder);
        await tester.pumpAndSettle();
        await tester.tap(resetFinder);
        await tester.pumpAndSettle();
        expect(tester.widget<Switch>(startupSwitchFinder).value, isFalse);
        expect(setCalls, [true, false]);
        expect(osStartupState, isFalse);
        expect((await storage.load()).settings.runAtStartup, isFalse);

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.runAsync(() async {
          client.dispose();
          await server.close(force: true);
        });
      }, _PassthroughHttpOverrides());
    },
    // Other systems register the start themselves, without the channel.
    skip: !Platform.isWindows,
  );

  test(
    'StartupService.setLinuxAutostart creates and deletes desktop entry',
    () async {
      final tempDir = await Directory.systemTemp.createTemp('chori_autostart_');
      addTearDown(() => tempDir.delete(recursive: true));

      final service = StartupService.forTesting(linuxAutostartDir: tempDir);
      await service.setLinuxAutostart(true, executablePath: '/opt/chori/chori');
      final desktopFile = File(
        '${tempDir.path}${Platform.pathSeparator}chori-connect.desktop',
      );
      expect(await desktopFile.exists(), isTrue);
      final contents = await desktopFile.readAsString();
      expect(contents, contains('Exec="/opt/chori/chori"'));
      expect(contents, contains('X-GNOME-Autostart-enabled=true'));

      await service.setLinuxAutostart(false);
      expect(await desktopFile.exists(), isFalse);
    },
  );

  test('StartupService writes and removes the macOS launch agent', () async {
    final tempDir = await Directory.systemTemp.createTemp('chori_agents_');
    addTearDown(() => tempDir.delete(recursive: true));
    final service = StartupService.forTesting(macAgentsDir: tempDir);
    await service.setMacAgent(
      true,
      executablePath: '/Applications/a & b/chori.app/Contents/MacOS/chori',
    );
    final agent = File('${tempDir.path}/dev.choriconnect.chori.plist');
    final contents = await agent.readAsString();
    expect(
      contents,
      contains(
        '<string>/Applications/a &amp; b/chori.app/Contents/MacOS/chori</string>',
      ),
    );
    expect(contents, contains('<string>--startup</string>'));
    await service.setMacAgent(false);
    expect(await agent.exists(), isFalse);
  });

  testWidgets(
    'ConfigSettingsDialog exposes Speedtest Workers defaulting to 1 and Speedtest Timeout',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 900));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      SourceSettingsResult? saved;
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Builder(
              builder: (context) {
                return ElevatedButton(
                  onPressed: () async {
                    saved = await showDialog<SourceSettingsResult>(
                      context: context,
                      builder: (_) => const ConfigSettingsDialog(
                        mainConfigUri: kDefaultMainConfigUri,
                        bootstrapProxy: '',
                        dnsServer: '1.1.1.1',
                      ),
                    );
                  },
                  child: const Text('Open'),
                );
              },
            ),
          ),
        ),
      );

      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();

      expect(find.text('Speedtest Workers (1-16)'), findsOneWidget);
      expect(find.text('Speedtest Timeout (ms)'), findsOneWidget);

      final speedWorkersField = find.descendant(
        of: find
            .ancestor(
              of: find.text('Speedtest Workers (1-16)'),
              matching: find.byType(Column),
            )
            .first,
        matching: find.byType(TextField),
      );
      final speedTimeoutField = find.descendant(
        of: find
            .ancestor(
              of: find.text('Speedtest Timeout (ms)'),
              matching: find.byType(Column),
            )
            .first,
        matching: find.byType(TextField),
      );
      expect(tester.widget<TextField>(speedWorkersField).controller?.text, '1');
      expect(
        tester.widget<TextField>(speedTimeoutField).controller?.text,
        '10000',
      );

      await tester.ensureVisible(speedWorkersField);
      await tester.enterText(speedWorkersField, '3');
      await tester.ensureVisible(speedTimeoutField);
      await tester.enterText(speedTimeoutField, '7000');
      await tester.tap(find.text('Save Settings'));
      await tester.pumpAndSettle();

      expect(saved, isNotNull);
      expect(saved!.speedWorkers, 3);
      expect(saved!.speedTimeoutMs, 7000);

      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Reset Defaults'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Save Settings'));
      await tester.pumpAndSettle();

      expect(saved!.speedWorkers, 1);
      expect(saved!.speedTimeoutMs, 10000);
    },
  );

  testWidgets(
    'ChainListPanel sorts fastest by speedtest and shows only speed per row',
    (WidgetTester tester) async {
      const lowPingSlowSpeed = ProxyChainItem(
        index: 1,
        label: 'Bridge 1',
        hop: ConfigNode(
          id: 'hop-slow',
          protocol: 'vless',
          remark: 'LowPing-SlowSpeed',
          address: '198.51.100.1',
          port: 443,
          rawUri: 'vless://x@198.51.100.1:443',
        ),
        hopDelayMs: 40,
        chainDelayMs: 90,
        speedBytesPerSec: 256 * 1024,
        testedAt: 1,
      );
      const higherPingFastSpeed = ProxyChainItem(
        index: 2,
        label: 'Bridge 2',
        hop: ConfigNode(
          id: 'hop-fast',
          protocol: 'vless',
          remark: 'HighPing-FastSpeed',
          address: '198.51.100.2',
          port: 443,
          rawUri: 'vless://x@198.51.100.2:443',
        ),
        hopDelayMs: 120,
        chainDelayMs: 240,
        speedBytesPerSec: 2 * 1024 * 1024,
        testedAt: 2,
      );

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: ChainListPanel(
              chains: const [lowPingSlowSpeed, higherPingFastSpeed],
              progress: const ScanProgress(
                phase: 'done',
                chainChecked: 4,
                chainHealthy: 2,
                speedChecked: 2,
                speedHealthy: 2,
              ),
              selectedChain: null,
              activeChainId: '',
              searchQuery: '',
              sortMode: ChainSortMode.fastest,
              onSearchChanged: (_) {},
              onSortChanged: (_) {},
              onSelectChain: (_) {},
              onStartScan: () {},
              onOpenImport: () {},
            ),
          ),
        ),
      );

      // Every row shows its speed; no ping of any kind
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('route_row_hop-fast')),
          matching: find.text('2.00 MB/s'),
        ),
        findsOneWidget,
      );
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('route_row_hop-slow')),
          matching: find.text('256.0 KB/s'),
        ),
        findsOneWidget,
      );
      expect(find.text('240 ms'), findsNothing);
      expect(find.text('90 ms'), findsNothing);
      expect(find.textContaining('hop'), findsNothing);

      // Bridge 2 (2.00 MB/s) sorts above Bridge 1 (256.0 KB/s) despite higher ping
      expect(
        tester.getTopLeft(find.text('Bridge 2')).dy,
        lessThan(tester.getTopLeft(find.text('Bridge 1')).dy),
      );
    },
  );

  test(
    'CoreClient.startScan encodes speedWorkers and speedTimeoutMs',
    () async {
      await HttpOverrides.runWithHttpOverrides(() async {
        final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
        addTearDown(() => server.close(force: true));

        Map<String, dynamic>? lastBody;
        server.listen((req) async {
          final body = await utf8.decoder.bind(req).join();
          lastBody = jsonDecode(body) as Map<String, dynamic>;
          req.response
            ..statusCode = HttpStatus.accepted
            ..headers.contentType = ContentType.json
            ..write(jsonEncode({'phase': 'fetching', 'running': true}))
            ..close();
        });

        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 'tok'),
        );
        addTearDown(client.dispose);

        await client.startScan(
          sourceUrl: kDefaultSourceUrl,
          mainConfigUri: kDefaultMainConfigUri,
          speedWorkers: 1,
          speedTimeoutMs: 5000,
        );

        expect(lastBody, isNotNull);
        expect(lastBody!['speedWorkers'], 1);
        expect(lastBody!['speedTimeoutMs'], 5000);
      }, _PassthroughHttpOverrides());
    },
  );

  testWidgets(
    'ChainListPanel shows direct speed in the header and one scan status line',
    (WidgetTester tester) async {
      final oneHourAgoMs = DateTime.now()
          .subtract(const Duration(hours: 1, minutes: 5))
          .millisecondsSinceEpoch;

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: ChainListPanel(
              chains: const [],
              directSpeed: DirectSpeedStatus(
                running: false,
                speedBytesPerSec: 3 * 1024 * 1024 + 512 * 1024,
                testedAt: oneHourAgoMs,
              ),
              progress: const ScanProgress(
                phase: 'fetching',
                running: true,
                totalUnique: 42,
                chainHealthy: 5,
                chainChecked: 8,
                speedHealthy: 2,
                speedChecked: 3,
                directSpeedBytesPerSec: 3 * 1024 * 1024 + 512 * 1024,
              ),
              selectedChain: null,
              activeChainId: '',
              sortMode: ChainSortMode.fastest,
              onSortChanged: (_) {},
              onSelectChain: (_) {},
              onStartScan: () {},
              onOpenImport: () {},
            ),
          ),
        ),
      );

      // Direct internet speed sits in the header line without n working;
      // the running scan shows one status line with a count and a progress bar
      expect(find.text('Direct 3.50 MB/s'), findsOneWidget);
      expect(find.textContaining('working'), findsNothing);
      expect(find.byKey(const ValueKey('routes_scan_status')), findsOneWidget);
      expect(find.text('Scanning bridges · 0 of 42'), findsOneWidget);
      // Bridge scan started alone: Scan all stays visible but disabled
      expect(find.byKey(const ValueKey('full_scan_button')), findsOneWidget);
      expect(
        tester
            .widget<InkWell>(find.byKey(const ValueKey('full_scan_button')))
            .onTap,
        isNull,
      );
      expect(
        tester
            .widget<InkWell>(find.byKey(const ValueKey('routes_more_menu')))
            .onTap,
        isNull,
      );
      expect(
        find.byKey(const ValueKey('full_scan_stop_button')),
        findsNothing,
      );
      expect(find.text('Looking for routes'), findsOneWidget);
      expect(
        find.textContaining('Founded v2ray(s)', findRichText: true),
        findsNothing,
      );
      expect(
        find.textContaining('Bridge Ping', findRichText: true),
        findsNothing,
      );
    },
  );

  test('ConfigNode derives transportLabel and endpointLabel cleanly', () {
    const wsNode = ConfigNode(
      id: '1',
      protocol: 'vless',
      remark: 'Ignored',
      address: 'edge.example.com',
      port: 443,
      network: 'websocket',
      rawUri: 'vless://x@edge.example.com:443?type=ws',
    );
    expect(wsNode.transportLabel, 'WS');
    expect(wsNode.endpointLabel, 'edge.example.com:443');

    const uriFallbackNode = ConfigNode(
      id: '2',
      protocol: 'vless',
      remark: 'Ignored',
      address: '2001:db8::1',
      port: 8443,
      rawUri: 'vless://x@[2001:db8::1]:8443?type=xhttp',
    );
    expect(uriFallbackNode.transportLabel, 'XHTTP');
    expect(uriFallbackNode.endpointLabel, '[2001:db8::1]:8443');

    const defaultTcpNode = ConfigNode(
      id: '3',
      protocol: 'trojan',
      remark: 'Ignored',
      address: '198.51.100.3',
      port: 443,
      rawUri: 'trojan://pw@198.51.100.3:443',
    );
    expect(defaultTcpNode.transportLabel, 'TCP');
  });

  testWidgets(
    'ChainListPanel row has the name over the server, then pin and speed',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(360, 720));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      const ssBridge = ProxyChainItem(
        index: 13,
        label: 'Bridge 13',
        hop: ConfigNode(
          id: 'hop-13',
          protocol: 'shadowsocks',
          remark: 'Ignored-Remark',
          address: '198.51.100.81',
          port: 19999,
          network: 'tcp',
          rawUri: 'ss://method:pass@198.51.100.81:19999',
        ),
        hopDelayMs: 50,
        chainDelayMs: 110,
        speedBytesPerSec: 2663383, // ~2.54 MB/s
        testedAt: 1,
      );

      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: ChainListPanel(
              chains: const [ssBridge],
              progress: const ScanProgress(phase: 'done'),
              selectedChain: ssBridge,
              activeChainId: 'hop-13',
              sortMode: ChainSortMode.fastest,
              onSortChanged: (_) {},
              onSelectChain: (_) {},
              onStartScan: () {},
              onOpenImport: () {},
            ),
          ),
        ),
      );

      // Active dot, name + In use over the server, speed, menu. No ping, no chips.
      final titleFinder = find.text('Bridge 13  In use');
      expect(titleFinder, findsOneWidget);
      final titleRect = tester.getRect(titleFinder);
      final speedRect = tester.getRect(
        find.descendant(
          of: find.byKey(const ValueKey('route_row_hop-13')),
          matching: find.text('2.54 MB/s'),
        ),
      );
      expect(find.text('110 ms'), findsNothing);
      final menuRect = tester.getRect(
        find.byKey(const ValueKey('route_menu_hop-13')),
      );
      final rowRect = tester.getRect(
        find.byKey(const ValueKey('route_row_hop-13')),
      );
      expect(rowRect.height, 56);
      for (final r in [speedRect, menuRect]) {
        expect((r.center.dy - rowRect.center.dy).abs(), lessThan(4.0));
      }
      final serverRect = tester.getRect(
        find.textContaining('198.51.100.81 · '),
      );
      expect(serverRect.left, titleRect.left);
      expect(serverRect.top, greaterThanOrEqualTo(titleRect.bottom));
      expect(titleRect.right, lessThanOrEqualTo(speedRect.left));
      expect(speedRect.right, lessThanOrEqualTo(menuRect.left));
      expect(find.text('198.51.100.81:19999'), findsNothing);
      expect(find.text('SHADOWSOCKS'), findsNothing);
      expect(find.text('ACTIVE'), findsNothing);
      expect(find.text('Best'), findsNothing);
    },
  );

  testWidgets(
    'ChainListPanel updates scan metrics via progressListenable without parent rebuild',
    (WidgetTester tester) async {
      final notifier = ValueNotifier<ScanProgress>(
        const ScanProgress(
          phase: 'real_ping',
          running: true,
          totalUnique: 100,
          tcpAlive: 10,
          tcpChecked: 20,
          pingHealthy: 10,
          pingChecked: 20,
        ),
      );
      addTearDown(notifier.dispose);

      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: ChainListPanel(
              chains: const [],
              progress: notifier.value,
              progressListenable: notifier,
              selectedChain: null,
              activeChainId: '',
              sortMode: ChainSortMode.fastest,
              onSortChanged: (_) {},
              onSelectChain: (_) {},
              onStartScan: () {},
              onOpenImport: () {},
            ),
          ),
        ),
      );

      expect(find.text('Scanning bridges · 20 of 100'), findsOneWidget);
      LinearProgressIndicator bar() => tester.widget<LinearProgressIndicator>(
        find.descendant(
          of: find.byKey(const ValueKey('routes_scan_status')),
          matching: find.byType(LinearProgressIndicator),
        ),
      );
      expect(bar().value, closeTo(0.2, 0.001));

      notifier.value = const ScanProgress(
        phase: 'speed_test',
        running: true,
        totalUnique: 100,
        tcpAlive: 50,
        tcpChecked: 60,
        pingHealthy: 25,
        pingChecked: 50,
      );
      await tester.pump();

      expect(find.text('Scanning bridges · 60 of 100'), findsOneWidget);
      expect(bar().value, closeTo(0.6, 0.001));
    },
  );

  testWidgets(
    'Bridge scan advances progress past TCP prefilter into real_ping, chain_test, and speed_test',
    (WidgetTester tester) async {
      final notifier = ValueNotifier<ScanProgress>(
        const ScanProgress(
          phase: 'real_ping',
          running: true,
          totalUnique: 10732,
          tcpChecked: 10732,
          tcpAlive: 4878,
          pingChecked: 1240,
          pingHealthy: 200,
        ),
      );
      addTearDown(notifier.dispose);

      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: Column(
              children: [
                Expanded(
                  child: ChainListPanel(
                    chains: const [],
                    progress: notifier.value,
                    progressListenable: notifier,
                    selectedChain: null,
                    activeChainId: '',
                    sortMode: ChainSortMode.fastest,
                    onSortChanged: (_) {},
                    onSelectChain: (_) {},
                    onStartScan: () {},
                    onOpenImport: () {},
                  ),
                ),
                Expanded(
                  child: ConnectionDeck(
                    status: const EngineStatus(),
                    progress: notifier.value,
                    progressListenable: notifier,
                    selectedChain: null,
                    selectedMode: TunnelMode.localProxy,
                    busyConnecting: false,
                    connectError: '',
                    onModeChanged: (_) {},
                    onToggleConnect: () {},
                  ),
                ),
              ],
            ),
          ),
        ),
      );
      await tester.pump();

      LinearProgressIndicator bar() => tester.widget<LinearProgressIndicator>(
        find.descendant(
          of: find.byKey(const ValueKey('routes_scan_status')),
          matching: find.byType(LinearProgressIndicator),
        ),
      );

      expect(find.text('Testing bridges · 1,240 of 4,878'), findsOneWidget);
      expect(find.text('1,240 of 4,878 tested'), findsOneWidget);
      expect(bar().value, closeTo(1240 / 4878, 0.001));

      notifier.value = const ScanProgress(
        phase: 'chain_test',
        running: true,
        totalUnique: 10732,
        tcpChecked: 10732,
        tcpAlive: 4878,
        pingChecked: 4878,
        pingHealthy: 466,
        chainChecked: 120,
        chainHealthy: 12,
      );
      await tester.pump();

      expect(find.text('Testing chains · 120 of 466'), findsOneWidget);
      expect(find.text('120 of 466 tested'), findsOneWidget);
      expect(bar().value, closeTo(120 / 466, 0.001));

      notifier.value = const ScanProgress(
        phase: 'speed_test',
        running: true,
        totalUnique: 10732,
        tcpChecked: 10732,
        tcpAlive: 4878,
        pingChecked: 4878,
        pingHealthy: 466,
        chainChecked: 466,
        chainHealthy: 12,
        speedChecked: 3,
      );
      await tester.pump();

      expect(find.text('Speedtesting bridges · 3 of 12'), findsOneWidget);
      expect(find.text('3 of 12 tested'), findsOneWidget);
      expect(bar().value, closeTo(3 / 12, 0.001));
    },
  );

  testWidgets(
    'ConnectionDeck Route picker (Auto/CDN/Bridge) sits left of Mode and the center tile displays selected CDN address in center box',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 740));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      const cdn1 = ProxyChainItem(
        index: 1,
        label: 'Cloudflare 1',
        hop: ConfigNode(
          id: 'cdn-cf-192.0.2.38',
          protocol: 'vless',
          remark: 'Cloudflare · 192.0.2.38',
          address: '192.0.2.38',
          port: 2087,
          network: 'ws',
          rawUri: 'vless://id@192.0.2.38:2087?type=ws',
        ),
        hopDelayMs: 90,
        chainDelayMs: 90,
        speedBytesPerSec: 3 * 1024 * 1024,
        testedAt: 1,
      );
      const cdn2 = ProxyChainItem(
        index: 2,
        label: 'Fastly 1',
        hop: ConfigNode(
          id: 'cdn-fastly-www.gnome.org',
          protocol: 'vmess',
          remark: 'Fastly · www.gnome.org',
          address: 'www.gnome.org',
          port: 80,
          network: 'ws',
          rawUri: '',
        ),
        hopDelayMs: 110,
        chainDelayMs: 110,
        speedBytesPerSec: 1024 * 1024,
        testedAt: 2,
      );
      const bridge1 = ProxyChainItem(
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
        hopDelayMs: 100,
        chainDelayMs: 180,
        speedBytesPerSec: 512 * 1024,
        testedAt: 3,
      );

      RouteMode routeMode = RouteMode.auto;
      ProxyChainItem selectedCdn = cdn1;
      ProxyChainItem selectedBridge = bridge1;

      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: StatefulBuilder(
              builder: (context, setState) {
                final bool effIsCdn = routeMode != RouteMode.bridge;
                return ConnectionDeck(
                  status: const EngineStatus(
                    platform: 'windows',
                    isElevated: true,
                  ),
                  progress: const ScanProgress(),
                  selectedChain: selectedBridge,
                  selectedCdn: selectedCdn,
                  selectedMode: TunnelMode.localProxy,
                  selectedRouteMode: routeMode,
                  effectiveIsCdn: effIsCdn,
                  chains: const [bridge1],
                  cdnItems: const [cdn1, cdn2],
                  busyConnecting: false,
                  connectError: '',
                  onModeChanged: (_) {},
                  onRouteModeChanged: (rm) => setState(() => routeMode = rm),
                  onToggleConnect: () {},
                  onSelectCdn: (c) => setState(() {
                    selectedCdn = c;
                    routeMode = RouteMode.cdn;
                  }),
                  onSelectChain: (b) => setState(() {
                    selectedBridge = b;
                    routeMode = RouteMode.bridge;
                  }),
                );
              },
            ),
          ),
        ),
      );

      expect(find.text('Route'), findsOneWidget);
      expect(find.text('Auto'), findsOneWidget);
      expect(
        tester.getTopLeft(find.byKey(const ValueKey('route_mode_dropdown'))).dx,
        lessThan(
          tester
              .getTopLeft(find.byKey(const ValueKey('tunnel_mode_dropdown')))
              .dx,
        ),
      );

      // Center path box displays the selected CDN address and right box displays CDN provider
      expect(find.text('192.0.2.38'), findsOneWidget);
      expect(find.text('Cloudflare'), findsOneWidget);
      expect(_methodIcon(tester), RouteMode.cdn.icon);

      // Tapping CDN opens CDNs Page 2 without switching routeMode; tapping www.gnome.org selects CDN + switches mode
      await tester.tap(find.byKey(const ValueKey('route_mode_dropdown')));
      await tester.pumpAndSettle();
      expect(find.text('CDN'), findsOneWidget);
      expect(find.text('Bridge'), findsOneWidget);
      await tester.tap(find.text('CDN').last);
      await tester.pumpAndSettle();
      expect(routeMode, RouteMode.auto);
      expect(find.text('CDNs'), findsOneWidget);
      await tester.tap(find.text('www.gnome.org').last);
      await tester.pumpAndSettle();
      expect(routeMode, RouteMode.cdn);
      expect(find.text('www.gnome.org'), findsOneWidget);
      expect(find.text('Fastly'), findsOneWidget);

      // Tapping Bridge opens Bridges Page 2 without switching routeMode; tapping Bridge 1 selects Bridge + switches mode
      await tester.tap(find.byKey(const ValueKey('route_mode_dropdown')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Bridge').last);
      await tester.pumpAndSettle();
      expect(routeMode, RouteMode.cdn);
      expect(find.text('Bridges'), findsOneWidget);
      await tester.tap(find.text('Bridge 1').last);
      await tester.pumpAndSettle();
      expect(routeMode, RouteMode.bridge);
      expect(find.text('Bridge 1'), findsOneWidget);
      expect(find.text('Poland 4'), findsOneWidget);
    },
  );

  test('Tor scan limit persists and clamps out-of-range values', () {
    final settings = const AppSettingsData().copyWith(maxTorScans: 7);
    expect(AppSettingsData.fromJson(settings.toJson()).maxTorScans, 7);
    expect(AppSettingsData.fromJson({}).maxTorScans, 10);
    expect(AppSettingsData.fromJson({'maxTorScans': 3}).maxTorScans, 10);
    final explicit = const AppSettingsData(maxTorScans: 3);
    expect(AppSettingsData.fromJson(explicit.toJson()).maxTorScans, 3);
    expect(AppSettingsData.fromJson({'maxTorScans': 0}).maxTorScans, 1);
    expect(AppSettingsData.fromJson({'maxTorScans': 80}).maxTorScans, 20);
  });

  testWidgets('Tor can be selected without a scan on Windows', (tester) async {
    var route = RouteMode.auto;
    await tester.pumpWidget(
      MaterialApp(
        theme: ChoriTheme.build(Brightness.dark),
        home: Scaffold(
          body: StatefulBuilder(
            builder: (context, setState) => ConnectionDeck(
              status: const EngineStatus(platform: 'windows', isElevated: true),
              progress: const ScanProgress(),
              selectedChain: route == RouteMode.tor ? ProxyChainItem.tor : null,
              selectedMode: TunnelMode.localProxy,
              selectedRouteMode: route,
              chains: const [],
              busyConnecting: false,
              connectError: '',
              onModeChanged: (_) {},
              onRouteModeChanged: (value) => setState(() => route = value),
              onToggleConnect: () {},
            ),
          ),
        ),
      ),
    );
    await tester.tap(find.byKey(const ValueKey('route_mode_dropdown')));
    await tester.pumpAndSettle();
    final option = find.byKey(const ValueKey('route_mode_option_tor'));
    if (!kTorSupported) {
      expect(option, findsNothing);
      return;
    }
    await tester.ensureVisible(option);
    await tester.tap(option);
    await tester.pumpAndSettle();
    expect(route, RouteMode.tor);
    expect(RouteMode.fromWire(route.wireValue), route);
    expect(find.text('Ready to start Tor'), findsOneWidget);
    expect(find.text('Poland 4'), findsOneWidget);
    expect(find.text('Scan and Connect'), findsOneWidget);
  });

  test('Tor result survives a restart', () {
    final result = ProxyChainItem.torResult(const {
      'method': 'snowflake',
      'speedBytesPerSec': 2048,
      'testedAt': 7,
      'circuits': [
        {
          'id': '1',
          'relays': [
            {'ip': '192.0.2.1', 'country': 'NL'},
          ],
        },
      ],
    });
    final saved = jsonDecode(jsonEncode(AppStateData(torResult: result).toJson()));
    final restored = AppStateData.fromJson(saved as Map<String, dynamic>).torResult!;
    expect(restored.torMethod, 'snowflake');
    expect(restored.label, 'Tor Snowflake');
    expect(restored.speedBytesPerSec, 2048);
    expect(restored.torCircuits.single.relays.single.ip, '192.0.2.1');

    final live = ProxyChainItem.torResult(const {
      'method': 'snowflake',
      'speedBytesPerSec': 0,
      'testedAt': 0,
      'circuits': [
        {
          'id': '9',
          'relays': [
            {'ip': '192.0.2.9', 'country': 'SE'},
          ],
        },
      ],
    });
    expect(restored.sameCircuit(live), isFalse);
    final moved = restored.withCircuitsOf(live);
    expect(moved.sameCircuit(live), isTrue);
    expect(moved.server.address, '192.0.2.9');
    expect(moved.speedBytesPerSec, 2048);
    expect(AppStateData.fromJson(const {}).torResult, isNull);
  });

  testWidgets('Tor scans on the first connection only and Rescan never connects', (
    tester,
  ) async {
    if (!kTorSupported) return;
    await HttpOverrides.runWithHttpOverrides(() async {
      final server = (await tester.runAsync(
        () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
      ))!;
      server.idleTimeout = null;
      final connects = <Map<String, dynamic>>[];
      var scans = 0;
      var connected = false;
      var method = '';
      Map<String, dynamic> torResult(String name) => {
        'method': name,
        'speedBytesPerSec': 1048576,
        'testedAt': DateTime.now().millisecondsSinceEpoch,
        'circuits': null,
      };
      Map<String, dynamic> status() => {
        'connected': connected,
        'mode': 'local_proxy',
        'platform': 'windows',
        'httpPort': 2020,
        'socksPort': 2020,
        if (connected) 'activeChainId': 'managed-tor',
        if (connected) 'torResult': torResult(method),
      };
      server.listen((req) async {
        final res = req.response;
        final body = await utf8.decoder.bind(req).join();
        if (req.uri.path == '/api/events') {
          res.headers.contentType = ContentType('text', 'event-stream');
          res.bufferOutput = false;
          res.write(': ok\n\n');
          await res.flush();
          return;
        }
        res.headers.contentType = ContentType.json;
        Object reply = <String, dynamic>{};
        switch (req.uri.path) {
          case '/api/status':
            reply = status();
          case '/api/tor/scan':
            scans++;
            reply = torResult('webtunnel');
          case '/api/connect':
            final payload = jsonDecode(body) as Map<String, dynamic>;
            connects.add(payload);
            connected = true;
            method = payload['torScanLimit'] == 0
                ? payload['torMethod'] as String
                : 'obfs4';
            reply = status();
          case '/api/disconnect':
            connected = false;
            reply = status();
        }
        res.write(jsonEncode(reply));
        await res.close();
      });
      Future<void> settleUntil(bool Function() done) async {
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
      final storage = MemoryAppStorage(
        const AppStateData(
          selectedRouteMode: RouteMode.tor,
          selectedMode: TunnelMode.localProxy,
        ),
      );
      await tester.pumpWidget(
        ChoriConnectApp(
          clientOverride: CoreClient(
            DaemonEndpoint(port: server.port, token: 'tok'),
          ),
          storageOverride: storage,
        ),
      );
      bool shows(String text) => find.text(text).evaluate().isNotEmpty;
      final power = find.byKey(const ValueKey('power_connect_button'));

      await settleUntil(() => shows('Scan and Connect'));
      await tester.tap(power);
      await settleUntil(() => connected && shows('Disconnect'));
      expect(connects.single['torScanLimit'], 10);

      await tester.tap(power);
      // The bottom tab is labelled Connect too, so look inside the button.
      await settleUntil(
        () => find
            .descendant(of: power, matching: find.text('Connect'))
            .evaluate()
            .isNotEmpty,
      );
      await tester.tap(power);
      await settleUntil(() => connected && shows('Disconnect'));
      expect(connects.last['torScanLimit'], 0);
      expect(connects.last['torMethod'], 'obfs4');

      final panel = tester.widget<ChainListPanel>(
        find.byType(ChainListPanel, skipOffstage: false),
      );
      panel.onScanTor!();
      ProxyChainItem? found;
      await settleUntil(() {
        found = tester
            .widget<ChainListPanel>(
              find.byType(ChainListPanel, skipOffstage: false),
            )
            .torResult;
        return found?.torMethod == 'webtunnel';
      });
      expect(scans, 1);
      expect(connects, hasLength(2));
      expect(connected, isTrue);

      // Picking the new result is what switches to it.
      panel.onSelectChain(found!);
      await settleUntil(() => connects.length == 3);
      expect(connects.last['torScanLimit'], 0);
      expect(connects.last['torMethod'], 'webtunnel');
      expect((await storage.load()).torResult?.torMethod, 'webtunnel');
      await tester.runAsync(() => server.close(force: true));
    }, _PassthroughHttpOverrides());
  });

  testWidgets(
    'ChoriConnectApp Connect triggers Full Scan when unscanned and chains CDN, Fragment, then Bridges before auto-connecting',
    (WidgetTester tester) async {
      await HttpOverrides.runWithHttpOverrides(() async {
        final server = await tester.runAsync(
          () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
        );
        if (server == null) fail('failed to bind mock server');
        server.idleTimeout = null;

        final List<String> scanOrder = [];
        Map<String, dynamic>? connectPayload;
        HttpResponse? sseResp;
        bool extrasDone = false;

        const scannedCdn = {
          'index': 1,
          'label': 'Cloudflare 1',
          'hop': {
            'id': 'cdn-cf-cdn1.test',
            'protocol': 'vless',
            'remark': 'Cloudflare · cdn1.test',
            'address': 'cdn1.test',
            'port': 2087,
            'network': 'ws',
            'rawUri': 'vless://x@cdn1.test:2087?type=ws',
          },
          'hopDelayMs': 75,
          'chainDelayMs': 75,
          'speedBytesPerSec': 4194304,
          'testedAt': 1,
        };
        const scannedFragTcp = {
          'index': 100,
          'label': 'Fragment 100',
          'hop': {
            'id': 'frag-tcp-tlshello-10-20-1-3',
            'protocol': 'vless',
            'remark': 'TCP · tlshello · 10-20B · 1-3ms',
            'address': '192.0.2.38',
            'port': 2087,
            'network': 'ws',
            'sni': 'game.exmpl.test',
            'rawUri': 'vless://x@tonami.exmpl.test:2087?type=ws',
            'fragment': {
              'layer': 'tcp',
              'packets': 'tlshello',
              'length': '10-20',
              'interval': '1-3',
            },
          },
          'hopDelayMs': 85,
          'chainDelayMs': 85,
          'speedBytesPerSec': 2097152,
          'testedAt': 2,
        };
        const scannedFragTls = {
          'index': 101,
          'label': 'Fragment 101',
          'hop': {
            'id': 'frag-tls-sni-split',
            'protocol': 'vless',
            'remark': 'TLS · SNI Split',
            'address': '192.0.2.38',
            'port': 2087,
            'network': 'ws',
            'sni': 'game.exmpl.test',
            'rawUri': 'vless://x@tonami.exmpl.test:2087?type=ws',
            'fragment': {'layer': 'tls', 'tlsMode': 'sni_split'},
          },
          'hopDelayMs': 72,
          'chainDelayMs': 72,
          'speedBytesPerSec': 3145728,
          'testedAt': 3,
        };
        const scannedBridge = {
          'index': 1,
          'label': 'Bridge 1',
          'hop': {
            'id': 'b1',
            'protocol': 'vless',
            'remark': 'Bridge-Slow',
            'address': '198.51.100.5',
            'port': 443,
            'network': 'ws',
            'rawUri': 'vless://x@198.51.100.5:443?type=ws',
          },
          'hopDelayMs': 140,
          'chainDelayMs': 240,
          'speedBytesPerSec': 1048576,
          'testedAt': 2,
        };

        server.listen((req) async {
          if (req.uri.path == '/api/status') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'connected': false, 'platform': 'windows'}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/main-config') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'id': 'm1',
                  'protocol': 'vless',
                  'remark': 'PL4 - Cloudflare',
                  'address': 'tonami.exmpl.test',
                  'port': 2087,
                  'rawUri': kDefaultMainConfigUri,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/events') {
            req.response.bufferOutput = false;
            req.response.headers.contentType = ContentType(
              'text',
              'event-stream',
              charset: 'utf-8',
            );
            req.response.write(': ping\n\n');
            await req.response.flush();
            sseResp = req.response;
            return;
          }
          if (req.uri.path == '/api/speedtest/start') {
            scanOrder.add('speedtest');
            req.response
              ..statusCode = HttpStatus.accepted
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'running': true,
                  'speedBytesPerSec': 0,
                  'testedAt': 0,
                }),
              )
              ..close();
            Future<void>.delayed(const Duration(milliseconds: 25), () async {
              if (sseResp == null) return;
              sseResp!.write(
                'data: ${jsonEncode({
                  'type': 'direct_speed',
                  'payload': {'running': false, 'speedBytesPerSec': 5242880, 'testedAt': DateTime.now().millisecondsSinceEpoch},
                })}\n\n',
              );
              await sseResp!.flush();
            });
            return;
          }
          if (req.uri.path == '/api/cdn-scan/start') {
            scanOrder.add('cdn');
            req.response
              ..statusCode = HttpStatus.accepted
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'phase': 'real_ping', 'running': true}))
              ..close();
            Future<void>.delayed(const Duration(milliseconds: 30), () async {
              if (sseResp == null) return;
              sseResp!.write(
                'data: ${jsonEncode({'type': 'cdn_found', 'payload': scannedCdn})}\n\n',
              );
              sseResp!.write(
                'data: ${jsonEncode({
                  'type': 'cdn_progress',
                  'payload': {'phase': 'done', 'running': false, 'totalUnique': 9, 'pingChecked': 9, 'pingHealthy': 1, 'speedChecked': 1, 'speedHealthy': 1},
                })}\n\n',
              );
              await sseResp!.flush();
            });
            return;
          }
          if (req.uri.path == '/api/fragment-scan/start') {
            scanOrder.add('fragment');
            req.response
              ..statusCode = HttpStatus.accepted
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'phase': 'real_ping', 'running': true}))
              ..close();
            Future<void>.delayed(const Duration(milliseconds: 30), () async {
              if (sseResp == null) return;
              sseResp!.write(
                'data: ${jsonEncode({'type': 'fragment_found', 'payload': scannedFragTcp})}\n\n',
              );
              sseResp!.write(
                'data: ${jsonEncode({'type': 'fragment_found', 'payload': scannedFragTls})}\n\n',
              );
              sseResp!.write(
                'data: ${jsonEncode({
                  'type': 'fragment_progress',
                  'payload': {'phase': 'done', 'running': false, 'totalUnique': 18, 'pingChecked': 18, 'pingHealthy': 2, 'speedChecked': 2, 'speedHealthy': 2},
                })}\n\n',
              );
              await sseResp!.flush();
            });
            return;
          }
          if (req.uri.path == '/api/scan/start') {
            scanOrder.add('bridges');
            req.response
              ..statusCode = HttpStatus.accepted
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'phase': 'baseline_speed', 'running': true}))
              ..close();
            Future<void>.delayed(const Duration(milliseconds: 30), () async {
              if (sseResp == null) return;
              sseResp!.write(
                'data: ${jsonEncode({'type': 'chain_found', 'payload': scannedBridge})}\n\n',
              );
              sseResp!.write(
                'data: ${jsonEncode({
                  'type': 'progress',
                  'payload': {'phase': 'done', 'running': false, 'totalUnique': 1, 'speedChecked': 1, 'speedHealthy': 1},
                })}\n\n',
              );
              await sseResp!.flush();
            });
            return;
          }
          if (req.uri.path == '/api/connect') {
            final body = await utf8.decoder.bind(req).join();
            connectPayload = jsonDecode(body) as Map<String, dynamic>;
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'connected': true,
                  'mode': 'local_proxy',
                  'activeChainId': connectPayload?['chainId'] ?? '',
                  'httpPort': 2020,
                  'socksPort': 2020,
                  'allowLan': true,
                  'platform': 'windows',
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/warp/test' ||
              req.uri.path == '/api/psiphon/test' ||
              req.uri.path == '/api/vpngate/test' ||
              req.uri.path == '/api/tor/scan') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write('{}')
              ..close();
            if (req.uri.path == '/api/vpngate/test') {
              Future<void>.delayed(const Duration(milliseconds: 50), () {
                extrasDone = true;
              });
            }
            return;
          }
          req.response.statusCode = HttpStatus.notFound;
          await req.response.close();
        });

        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 'tok'),
        );
        await tester.binding.setSurfaceSize(const Size(420, 760));
        addTearDown(() => tester.binding.setSurfaceSize(null));

        await tester.pumpWidget(
          ChoriConnectApp(
            clientOverride: client,
            storageOverride: MemoryAppStorage(),
          ),
        );
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          if (find.text('Not connected').evaluate().isNotEmpty &&
              sseResp != null) {
            break;
          }
        }
        expect(sseResp, isNotNull);

        // Tap Scan and Connect with no scanned CDN, Fragment, or Bridge -> triggers Full Scan (Speedtest -> CDN -> Fragment -> Bridges) then auto-connects
        expect(find.text('Scan and Connect'), findsOneWidget);
        await tester.tap(find.byKey(const ValueKey('power_connect_button')));
        for (int i = 0; i < 80; i++) {
          await tester.pump(const Duration(milliseconds: 25));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 25)),
          );
          await tester.pump();
          if (scanOrder.contains('bridges') &&
              find.text('Connected').evaluate().isNotEmpty) {
            break;
          }
        }

        // The scan keeps running after connecting, let it finish.
        for (int i = 0; i < 40; i++) {
          if (extrasDone &&
              find.text('Connected').evaluate().isNotEmpty &&
              find
                  .byKey(const ValueKey('nav_scan_scanning_row'))
                  .evaluate()
                  .isEmpty) {
            break;
          }
          await tester.pump(const Duration(milliseconds: 100));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 25)),
          );
          await tester.pump();
        }
        expect(extrasDone, isTrue);
        expect(
          find.byKey(const ValueKey('nav_scan_scanning_row')),
          findsNothing,
        );
        expect(scanOrder, ['speedtest', 'cdn', 'fragment', 'bridges']);
        expect(connectPayload, isNotNull);
        expect(connectPayload?['chainId'], 'cdn-cf-cdn1.test');
        expect(connectPayload?['direct'], isTrue);
        expect(find.text('Connected'), findsOneWidget);
        expect(find.text('cdn1.test'), findsOneWidget);
        expect(find.text('Cloudflare'), findsOneWidget);

        // Verify Fragment card opens Fragments Page 2 without hot-swapping, then picking Fragment 101 switches VPN
        await tester.tap(find.byKey(const ValueKey('route_mode_dropdown')));
        await tester.pumpAndSettle();
        await tester.tap(find.text('Fragment').last);
        await tester.pumpAndSettle();
        expect(connectPayload?['chainId'], 'cdn-cf-cdn1.test');
        await tester.tap(find.text('Fragment 101').last);
        await tester.pumpAndSettle();
        for (int i = 0; i < 20; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          if (connectPayload?['chainId'] == 'frag-tls-sni-split') break;
        }
        expect(connectPayload?['chainId'], 'frag-tls-sni-split');
        expect(connectPayload?['direct'], isTrue);
        expect(_methodIcon(tester), RouteMode.fragment.icon);
        expect(find.text('Fragment 101'), findsOneWidget);

        // Routes page: one list, fastest first, direct speed in the header,
        // and filters that narrow to Fragment routes
        await tester.tap(find.byKey(const ValueKey('nav_scan')));
        for (int i = 0; i < 20; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          if (find.text('Fragment 101  In use').evaluate().isNotEmpty) break;
        }
        expect(find.text('Direct 5.00 MB/s'), findsOneWidget);
        expect(find.textContaining(RegExp(r'\d+\s+working')), findsNothing);
        expect(find.text('Fragment 101  In use'), findsOneWidget);
        expect(find.text('Fragment 100'), findsOneWidget);
        expect(find.text('Cloudflare 1'), findsOneWidget);
        expect(find.text('Bridge 1'), findsOneWidget);

        await tester.tap(find.byKey(const ValueKey('route_filter_fragment')));
        await tester.pump(const Duration(milliseconds: 200));
        expect(find.text('Fragment 101  In use'), findsOneWidget);
        expect(find.text('Fragment 100'), findsOneWidget);
        expect(find.text('Cloudflare 1'), findsNothing);
        expect(find.text('Bridge 1'), findsNothing);

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.runAsync(() async {
          client.dispose();
          await server.close(force: true);
        });
      }, _PassthroughHttpOverrides());
    },
  );

  test('FileAppStorage saves and reloads cdnItems, savedCdnItems, selectedCdnId, and selectedRouteMode', () async {
    final tempDir = await Directory.systemTemp.createTemp('chori_cdn_storage_');
    addTearDown(() => tempDir.delete(recursive: true));
    final file = File('${tempDir.path}${Platform.pathSeparator}state.json');

    const cdnItem = ProxyChainItem(
      index: 1,
      label: 'Cloudflare 1',
      hop: ConfigNode(
        id: 'cdn-cf-192.0.2.38',
        protocol: 'vless',
        remark: 'Cloudflare · 192.0.2.38',
        address: '192.0.2.38',
        port: 2087,
        network: 'ws',
        rawUri: 'vless://x@192.0.2.38:2087?type=ws',
      ),
      hopDelayMs: 80,
      chainDelayMs: 80,
      speedBytesPerSec: 2048000,
      testedAt: 100,
    );

    final storage1 = FileAppStorage(file: file);
    await storage1.save(
      const AppStateData(
        cdnItems: [cdnItem],
        savedCdnItems: [cdnItem],
        selectedCdnId: 'cdn-cf-192.0.2.38',
        selectedRouteMode: RouteMode.cdn,
      ),
    );

    final storage2 = FileAppStorage(file: file);
    final loaded = await storage2.load();
    expect(loaded.cdnItems.length, 1);
    expect(loaded.cdnItems.first.hop.address, '192.0.2.38');
    expect(loaded.savedCdnItems.length, 1);
    expect(loaded.selectedCdnId, 'cdn-cf-192.0.2.38');
    expect(loaded.selectedRouteMode, RouteMode.cdn);
  });

  test('FileAppStorage saves and reloads fragmentItems, savedFragmentItems, selectedFragmentId, and RouteMode.fragment', () async {
    final tempDir = await Directory.systemTemp.createTemp(
      'chori_frag_storage_',
    );
    addTearDown(() => tempDir.delete(recursive: true));
    final file = File('${tempDir.path}${Platform.pathSeparator}state.json');

    final fragItem = ProxyChainItem(
      index: 1,
      label: 'TLS · SNI Split',
      hop: ConfigNode.fromJson(const {
        'id': 'frag-tls-sni-split',
        'protocol': 'vless',
        'remark': 'TLS · SNI Split',
        'address': '192.0.2.38',
        'port': 2087,
        'network': 'ws',
        'sni': 'game.exmpl.test',
        'rawUri': 'vless://x@tonami.exmpl.test:2087?type=ws',
        'fragment': {'layer': 'tls', 'tlsMode': 'sni_split'},
      }),
      hopDelayMs: 68,
      chainDelayMs: 68,
      speedBytesPerSec: 8388608,
      testedAt: 200,
    );

    final storage1 = FileAppStorage(file: file);
    await storage1.save(
      AppStateData(
        fragmentItems: [fragItem],
        savedFragmentItems: [fragItem],
        selectedFragmentId: 'frag-tls-sni-split',
        selectedRouteMode: RouteMode.fragment,
      ),
    );

    final storage2 = FileAppStorage(file: file);
    final loaded = await storage2.load();
    expect(loaded.fragmentItems.length, 1);
    expect(loaded.fragmentItems.first.isFragment, isTrue);
    expect(loaded.fragmentItems.first.isTlsFragment, isTrue);
    expect(
      loaded.fragmentItems.first.toJson()['hop']['fragment']['tlsMode'],
      'sni_split',
    );
    expect(loaded.savedFragmentItems.length, 1);
    expect(loaded.selectedFragmentId, 'frag-tls-sni-split');
    expect(loaded.selectedRouteMode, RouteMode.fragment);
  });

  test('formatRelativeTime formats seconds, minutes, hours, and days', () {
    final now = DateTime(2026, 12, 11, 18, 0, 0);
    expect(
      formatRelativeTime(
        now.subtract(const Duration(seconds: 20)).millisecondsSinceEpoch,
        now: now,
      ),
      'Just now',
    );
    expect(
      formatRelativeTime(
        now.subtract(const Duration(minutes: 1)).millisecondsSinceEpoch,
        now: now,
      ),
      '1 minute ago',
    );
    expect(
      formatRelativeTime(
        now.subtract(const Duration(minutes: 15)).millisecondsSinceEpoch,
        now: now,
      ),
      '15 minutes ago',
    );
    expect(
      formatRelativeTime(
        now.subtract(const Duration(hours: 1)).millisecondsSinceEpoch,
        now: now,
      ),
      '1 hour ago',
    );
    expect(
      formatRelativeTime(
        now.subtract(const Duration(hours: 5)).millisecondsSinceEpoch,
        now: now,
      ),
      '5 hours ago',
    );
    expect(
      formatRelativeTime(
        now.subtract(const Duration(days: 2)).millisecondsSinceEpoch,
        now: now,
      ),
      '2 days ago',
    );
  });

  testWidgets(
    'ChainListPanel Rescan and the More menu invoke all actions, scoped to the filter',
    (WidgetTester tester) async {
      final List<String> calls = [];
      const cdn1 = ProxyChainItem(
        index: 1,
        label: 'Cloudflare 1',
        hop: ConfigNode(
          id: 'cdn-cf-1',
          protocol: 'vless',
          remark: 'CF',
          address: '192.0.2.38',
          port: 2087,
          rawUri: 'vless://x@192.0.2.38:2087',
        ),
        hopDelayMs: 60,
        chainDelayMs: 60,
        speedBytesPerSec: 1024 * 1024,
        testedAt: 1,
      );

      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: ChainListPanel(
              chains: const [],
              cdnItems: const [cdn1],
              savedCdnItems: const [cdn1],
              progress: const ScanProgress(),
              selectedChain: null,
              selectedCdn: cdn1,
              activeChainId: '',
              sortMode: ChainSortMode.fastest,
              onSortChanged: (_) {},
              onSelectChain: (_) {},
              onStartScan: () => calls.add('scan_bridges'),
              onStartCdnScan: () => calls.add('scan_cdn'),
              onStartFragmentScan: () => calls.add('scan_fragment'),
              onStartFullScan: () => calls.add('full_scan'),
              onRetestSaved: () => calls.add('retest_saved'),
              onClearSaved: () => calls.add('clear_saved'),
              onRetestAll: () => calls.add('retest_all'),
              onClearAll: () => calls.add('clear_all'),
              onOpenImport: () {},
            ),
          ),
        ),
      );

      // Rescan runs the full scan
      await tester.tap(find.byKey(const ValueKey('full_scan_button')));
      await tester.pumpAndSettle();
      expect(calls, ['full_scan']);

      // Scan all split button menu: all-routes actions only, no method-specific scans
      await tester.tap(find.byKey(const ValueKey('routes_more_menu')));
      await tester.pumpAndSettle();
      expect(find.text('Scan CDN'), findsNothing);
      expect(find.text('Scan Fragment'), findsNothing);
      expect(find.text('Scan Bridges'), findsNothing);
      expect(find.text('Re-test all'), findsOneWidget);
      expect(find.text('Re-test saved'), findsOneWidget);
      expect(find.text('Re-test internet speed'), findsOneWidget);
      expect(find.text('Clear all'), findsOneWidget);
      await tester.tap(find.text('Re-test all'));
      await tester.pumpAndSettle();
      expect(calls, ['full_scan', 'retest_all']);

      await tester.tap(find.byKey(const ValueKey('routes_more_menu')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Re-test saved'));
      await tester.pumpAndSettle();
      expect(calls.last, 'retest_saved');

      // The Scan all menu is the same on every page
      await tester.tap(find.byKey(const ValueKey('route_filter_cdn')));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('routes_more_menu')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Re-test all'));
      await tester.pumpAndSettle();
      expect(calls.last, 'retest_all');

      await tester.tap(find.byKey(const ValueKey('routes_more_menu')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Clear all'));
      await tester.pumpAndSettle();
      expect(calls.last, 'clear_all');

      // Per-method scan split button sits on the method tab
      await tester.tap(find.byKey(const ValueKey('method_scan_button_cdn')));
      await tester.pumpAndSettle();
      expect(calls.last, 'scan_cdn');
    },
  );

  testWidgets(
    'HomeScreen updates bandwidth via statusListenable and pauses updates while hidden',
    (WidgetTester tester) async {
      if (!Platform.isWindows) return;

      await HttpOverrides.runWithHttpOverrides(() async {
        final server = await tester.runAsync(
          () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
        );
        if (server == null) fail('failed to bind mock server');
        server.idleTimeout = null;

        HttpResponse? sseResp;
        final List<String> traySyncs = [];
        final List<Map<dynamic, dynamic>> hoverTexts = [];
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
            .setMockMethodCallHandler(DesktopTrayService.channel, (call) async {
              if (call.method == 'syncState') {
                traySyncs.add(jsonEncode(call.arguments));
              }
              if (call.method == 'setHoverText') {
                hoverTexts.add(call.arguments as Map<dynamic, dynamic>);
              }
              return null;
            });
        addTearDown(
          () => TestDefaultBinaryMessengerBinding
              .instance
              .defaultBinaryMessenger
              .setMockMethodCallHandler(DesktopTrayService.channel, null),
        );

        server.listen((req) async {
          if (req.uri.path == '/api/status') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'connected': true,
                  'mode': 'local_proxy',
                  'activeChainId': 'c1',
                  'activeLabel': 'Bridge 1',
                  'platform': 'windows',
                  'uplinkBytesPerSec': 1024,
                  'downlinkBytesPerSec': 2048,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/main-config') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'id': 'm1',
                  'protocol': 'vless',
                  'remark': 'PL4 - Cloudflare',
                  'address': 'tonami.exmpl.test',
                  'port': 2087,
                  'rawUri': kDefaultMainConfigUri,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/events') {
            req.response.bufferOutput = false;
            req.response.headers.contentType = ContentType(
              'text',
              'event-stream',
              charset: 'utf-8',
            );
            req.response.write(': ping\n\n');
            await req.response.flush();
            sseResp = req.response;
            return;
          }
          req.response.statusCode = HttpStatus.notFound;
          await req.response.close();
        });

        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 't'),
        );
        await tester.binding.setSurfaceSize(const Size(420, 720));
        addTearDown(() => tester.binding.setSurfaceSize(null));

        await tester.pumpWidget(
          ChoriConnectApp(
            clientOverride: client,
            storageOverride: MemoryAppStorage(),
          ),
        );
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          if (sseResp != null && find.text('2.0 KB/s').evaluate().isNotEmpty) {
            break;
          }
        }
        expect(sseResp, isNotNull);
        expect(find.text('2.0 KB/s'), findsOneWidget);
        final initialTrayCount = traySyncs.length;
        expect(jsonDecode(traySyncs.last)['badge'], 'proxy');
        expect(hoverTexts.last['title'], 'chori');
        expect(
          hoverTexts.last['tooltip'],
          'chori - Local Proxy\n↓ 2.0 KB/s  ↑ 1.0 KB/s',
        );

        // Bandwidth-only SSE status update updates bandwidth without redundant tray sync.
        await tester.runAsync(() async {
          sseResp!.write(
            'data: ${jsonEncode({
              'type': 'status',
              'payload': {'connected': true, 'mode': 'local_proxy', 'activeChainId': 'c1', 'activeLabel': 'Bridge 1', 'platform': 'windows', 'uplinkBytesPerSec': 4096, 'downlinkBytesPerSec': 1048576},
            })}\n\n',
          );
        });
        for (int i = 0; i < 30; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          if (find.text('1.00 MB/s').evaluate().isNotEmpty) break;
        }
        expect(find.text('1.00 MB/s'), findsOneWidget);
        expect(traySyncs.length, initialTrayCount);
        expect(hoverTexts.last['title'], 'chori');
        expect(
          hoverTexts.last['tooltip'],
          'chori - Local Proxy\n↓ 1.00 MB/s  ↑ 4.0 KB/s',
        );

        // A dropped VPN that comes back by itself leaves no error behind.
        for (final (status, shown, hidden) in [
          (
            {
              'connected': false,
              'killSwitchLocked': true,
              'mode': 'tun',
              'error':
                  'VPN tunnel interrupted (gone) — app proxy traffic blocked to prevent direct leaks',
            },
            'Traffic blocked',
            '1.00 MB/s',
          ),
          ({'connected': false}, 'Not connected', 'Traffic blocked'),
          (
            {'connected': false, 'killSwitchLocked': true, 'mode': 'tun'},
            'Traffic blocked',
            'Not connected',
          ),
          (
            {'connected': true, 'mode': 'local_proxy', 'activeChainId': 'c1', 'activeLabel': 'Bridge 1', 'platform': 'windows', 'uplinkBytesPerSec': 4096, 'downlinkBytesPerSec': 1048576},
            '1.00 MB/s',
            'Traffic blocked',
          ),
        ]) {
          await tester.runAsync(() async {
            sseResp!.write(
              'data: ${jsonEncode({'type': 'status', 'payload': status})}\n\n',
            );
          });
          for (int i = 0; i < 30; i++) {
            await tester.runAsync(
              () => Future<void>.delayed(const Duration(milliseconds: 20)),
            );
            await tester.pump(const Duration(milliseconds: 20));
            if (find.text(shown).evaluate().isNotEmpty) break;
          }
          expect(find.text(shown), findsOneWidget);
          expect(find.text(hidden), findsNothing);
          expect(find.textContaining('direct leaks'), findsNothing);
        }

        // Hide window -> bandwidth updates pause until restored.
        final messenger =
            TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
        await tester.runAsync(
          () => messenger.handlePlatformMessage(
            DesktopTrayService.channel.name,
            const StandardMethodCodec().encodeMethodCall(
              const MethodCall('onWindowVisibilityChanged', false),
            ),
            (_) {},
          ),
        );
        await tester.pump();
        await tester.runAsync(() async {
          sseResp!.write(
            'data: ${jsonEncode({
              'type': 'status',
              'payload': {'connected': true, 'mode': 'local_proxy', 'activeChainId': 'c1', 'activeLabel': 'Bridge 1', 'platform': 'windows', 'uplinkBytesPerSec': 8192, 'downlinkBytesPerSec': 2097152},
            })}\n\n',
          );
        });
        for (int i = 0; i < 8; i++) {
          await tester.pump(const Duration(milliseconds: 25));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 25)),
          );
          await tester.pump();
        }
        expect(find.text('1.00 MB/s'), findsOneWidget);
        expect(find.text('2.00 MB/s'), findsNothing);
        // The tray icon stays visible, so its tooltip keeps updating.
        expect(hoverTexts.last['title'], 'chori');
        expect(
          hoverTexts.last['tooltip'],
          'chori - Local Proxy\n↓ 2.00 MB/s  ↑ 8.0 KB/s',
        );

        for (final (status, badge, tooltip) in [
          (
            {'connected': true, 'mode': 'tun', 'activeChainId': 'c1'},
            'vpn',
            'chori - System VPN\n↓ 0 B/s  ↑ 0 B/s',
          ),
          (
            {'connected': false, 'killSwitchLocked': true},
            'blocked',
            'chori - Traffic blocked',
          ),
          ({'connected': false}, 'off', 'chori - Not connected'),
          (
            {
              'connected': true,
              'mode': 'local_proxy',
              'activeChainId': 'c1',
              'uplinkBytesPerSec': 8192,
              'downlinkBytesPerSec': 2097152,
            },
            'proxy',
            'chori - Local Proxy\n↓ 2.00 MB/s  ↑ 8.0 KB/s',
          ),
        ]) {
          await tester.runAsync(() async {
            sseResp!.write(
              'data: ${jsonEncode({'type': 'status', 'payload': status})}\n\n',
            );
          });
          for (int i = 0; i < 30; i++) {
            await tester.runAsync(
              () => Future<void>.delayed(const Duration(milliseconds: 20)),
            );
            await tester.pump();
            if (hoverTexts.last['tooltip'] == tooltip) break;
          }
          expect(hoverTexts.last['tooltip'], tooltip);
          expect(jsonDecode(traySyncs.last)['badge'], badge);
        }

        // Restore window -> latest deferred bandwidth flushes immediately.
        await tester.runAsync(
          () => messenger.handlePlatformMessage(
            DesktopTrayService.channel.name,
            const StandardMethodCodec().encodeMethodCall(
              const MethodCall('onWindowVisibilityChanged', true),
            ),
            (_) {},
          ),
        );
        await tester.pump();
        expect(find.text('2.00 MB/s'), findsOneWidget);

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.runAsync(() async {
          client.dispose();
          await server.close(force: true);
        });
      }, _PassthroughHttpOverrides());
    },
  );

  testWidgets(
    'ConnectionDeck has no vertical scroll and fits without overflow on any window size',
    (WidgetTester tester) async {
      addTearDown(() => tester.binding.setSurfaceSize(null));

      const sizes = [
        Size(280, 340),
        Size(360, 520),
        Size(420, 720),
        Size(1280, 800),
      ];

      for (final size in sizes) {
        await tester.binding.setSurfaceSize(size);
        await tester.pumpWidget(
          MaterialApp(
            theme: ChoriTheme.build(Brightness.dark),
            home: Scaffold(
              body: ConnectionDeck(
                status: EngineStatus(
                  connected: false,
                  killSwitchLocked: true,
                  platform: 'windows',
                  isElevated: false,
                  error:
                      'Tunnel reconnect failed (${'long cause ' * 30}) — app proxy traffic blocked',
                ),
                progress: const ScanProgress(),
                selectedChain: null,
                selectedMode: TunnelMode.tun,
                busyConnecting: false,
                connectError: 'Sample connection error banner',
                onModeChanged: (_) {},
                onToggleConnect: () {},
              ),
            ),
          ),
        );
        await tester.pump();
        expect(tester.takeException(), isNull, reason: 'Failed at $size');
        expect(
          find.descendant(
            of: find.byType(ConnectionDeck),
            matching: find.byType(Scrollable),
          ),
          findsNothing,
          reason: 'ConnectionDeck should not scroll at $size',
        );
      }
    },
  );

  testWidgets(
    'ConnectionDeck download/upload bandwidth items keep fixed position when speed text changes',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 720));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      final statusNotifier = ValueNotifier<EngineStatus>(
        const EngineStatus(
          connected: true,
          mode: TunnelMode.localProxy,
          platform: 'windows',
          isElevated: true,
          downlinkBytesPerSec: 0,
          uplinkBytesPerSec: 0,
        ),
      );
      addTearDown(statusNotifier.dispose);

      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: ConnectionDeck(
              status: statusNotifier.value,
              statusListenable: statusNotifier,
              progress: const ScanProgress(),
              selectedChain: null,
              selectedMode: TunnelMode.localProxy,
              busyConnecting: false,
              connectError: '',
              onModeChanged: (_) {},
              onToggleConnect: () {},
            ),
          ),
        ),
      );

      final initialDownRect = tester.getRect(
        find.byKey(const ValueKey('download_bandwidth_item')),
      );
      final initialUpRect = tester.getRect(
        find.byKey(const ValueKey('upload_bandwidth_item')),
      );
      final initialDownTextRight = tester
          .getTopRight(
            find.descendant(
              of: find.byKey(const ValueKey('download_bandwidth_item')),
              matching: find.byType(Text),
            ),
          )
          .dx;
      final initialUpTextLeft = tester
          .getTopLeft(
            find.descendant(
              of: find.byKey(const ValueKey('upload_bandwidth_item')),
              matching: find.byType(Text),
            ),
          )
          .dx;

      statusNotifier.value = const EngineStatus(
        connected: true,
        mode: TunnelMode.localProxy,
        platform: 'windows',
        isElevated: true,
        downlinkBytesPerSec: 123456789,
        uplinkBytesPerSec: 512340,
      );
      await tester.pump();

      expect(find.text('117.74 MB/s'), findsOneWidget);
      expect(find.text('500.3 KB/s'), findsOneWidget);
      expect(
        tester.getRect(find.byKey(const ValueKey('download_bandwidth_item'))),
        initialDownRect,
      );
      expect(
        tester.getRect(find.byKey(const ValueKey('upload_bandwidth_item'))),
        initialUpRect,
      );
      expect(
        tester
            .getTopRight(
              find.descendant(
                of: find.byKey(const ValueKey('download_bandwidth_item')),
                matching: find.byType(Text),
              ),
            )
            .dx,
        initialDownTextRight,
      );
      expect(
        tester
            .getTopLeft(
              find.descendant(
                of: find.byKey(const ValueKey('upload_bandwidth_item')),
                matching: find.byType(Text),
              ),
            )
            .dx,
        initialUpTextLeft,
      );
      // Download & Upload texts stay symmetric around the center gap (16px apart)
      expect(initialUpTextLeft - initialDownTextRight, closeTo(35.0, 2.0));
    },
  );

  testWidgets(
    'ChainListPanel empty filters show one short line and a secondary scan button',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 900));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: ChainListPanel(
              chains: const [],
              progress: const ScanProgress(),
              selectedChain: null,
              activeChainId: '',
              sortMode: ChainSortMode.fastest,
              onSortChanged: (_) {},
              onSelectChain: (_) {},
              onStartScan: () {},
              onStartCdnScan: () {},
              onStartFragmentScan: () {},
              onOpenImport: () {},
            ),
          ),
        ),
      );

      // No descriptions, just a short line and one secondary scan button per filter
      expect(find.textContaining('Fetch the config list'), findsNothing);
      expect(find.text('Open Settings'), findsNothing);
      const cases = {
        'all': ('No routes yet', 'Scan all'),
        'fragment': ('No Fragment routes yet', 'Scan Fragment'),
        'cdn': ('No CDN routes yet', 'Scan CDN'),
        'bridge': ('No Bridge routes yet', 'Scan Bridges'),
      };
      for (final entry in cases.entries) {
        await tester.tap(find.byKey(ValueKey('route_filter_${entry.key}')));
        await tester.pumpAndSettle();
        expect(find.text(entry.value.$1), findsOneWidget);
        final btn = find.byKey(ValueKey('empty_scan_${entry.key}'));
        expect(btn, findsOneWidget);
        expect(tester.widget(btn), isA<GlassButton>());
        expect(
          find.descendant(of: btn, matching: find.text(entry.value.$2)),
          findsOneWidget,
        );
      }
    },
  );

  testWidgets(
    'ConnectionDeck locks center box on Auto with tooltip, shows Recommended hint, Fragment exit PL4 - Cloudflare, and unclickable last box',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 740));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      int settingsTapCount = 0;
      int scanTapCount = 0;
      const frag1 = ProxyChainItem(
        index: 101,
        label: 'Fragment 101',
        hop: ConfigNode(
          id: 'frag-tls-sni-split',
          protocol: 'vless',
          remark: 'TLS · SNI Split',
          address: '192.0.2.38',
          port: 2087,
          network: 'ws',
          rawUri: 'vless://x@tonami.exmpl.test:2087?type=ws',
          rawJson: {
            'id': 'frag-tls-sni-split',
            'protocol': 'vless',
            'remark': 'TLS · SNI Split',
            'address': '192.0.2.38',
            'port': 2087,
            'network': 'ws',
            'fragment': {'layer': 'tls', 'tlsMode': 'sni_split'},
          },
        ),
        hopDelayMs: 68,
        chainDelayMs: 68,
        speedBytesPerSec: 3145728,
        testedAt: 200,
      );

      RouteMode routeMode = RouteMode.auto;
      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: StatefulBuilder(
              builder: (context, setState) {
                return ConnectionDeck(
                  status: const EngineStatus(
                    connected: true,
                    activeChainId: 'frag-tls-sni-split',
                    platform: 'windows',
                    isElevated: true,
                  ),
                  progress: const ScanProgress(),
                  selectedChain: null,
                  selectedFragment: frag1,
                  selectedMode: TunnelMode.localProxy,
                  selectedRouteMode: routeMode,
                  effectiveIsCdn: false,
                  effectiveIsFragment: true,
                  fragmentItems: const [frag1],
                  busyConnecting: false,
                  connectError: '',
                  onModeChanged: (_) {},
                  onRouteModeChanged: (m) => setState(() => routeMode = m),
                  onSelectFragment: (_) =>
                      setState(() => routeMode = RouteMode.fragment),
                  onToggleConnect: () {},
                  onGoToScan: () => scanTapCount++,
                  onGoToSettings: () => settingsTapCount++,
                );
              },
            ),
          ),
        ),
      );

      // The fragment exit shows the location and ignores taps.
      expect(find.text('Poland 4'), findsOneWidget);
      expect(find.text('Cloudflare'), findsNothing);
      await tester.tap(find.byKey(const ValueKey('server_internet_icon')));
      await tester.pump();
      expect(settingsTapCount, 0);

      // On Auto, center box has no dropdown arrow and shows locked tooltip
      expect(find.byKey(const ValueKey('bridge_route_dropdown')), findsNothing);
      expect(find.byIcon(Icons.arrow_drop_down), findsNothing);
      final tooltipWidget = tester.widget<Tooltip>(
        find.byKey(const ValueKey('auto_route_locked_tooltip')),
      );
      expect(
        tooltipWidget.message,
        'Switch Route from Auto to pick one yourself',
      );
      await tester.tap(find.text('Fragment 101'));
      await tester.pump();
      expect(scanTapCount, 0);

      // Route menu is a glass panel using GlassMenuRow, marks Auto bold with
      // green Recommended and verified badge
      await tester.tap(find.byKey(const ValueKey('route_mode_dropdown')));
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('route_mode_menu')), findsOneWidget);
      expect(find.text('Recommended'), findsOneWidget);
      final recText = tester.widget<Text>(find.text('Recommended'));
      expect(recText.style?.color, ChoriPalette.dark.success);
      expect(find.byType(VerifiedCheckFillIcon), findsOneWidget);
      final recIcon = tester.widget<VerifiedCheckFillIcon>(
        find.byType(VerifiedCheckFillIcon),
      );
      expect(recIcon.color, const Color(0xFF0095F6));
      await tester.tap(find.text('Fragment').last);
      await tester.pumpAndSettle();
      expect(routeMode, RouteMode.auto);
      await tester.tap(find.text('Fragment 101').last);
      await tester.pumpAndSettle();
      expect(routeMode, RouteMode.fragment);
      expect(
        find.byKey(const ValueKey('bridge_route_dropdown')),
        findsOneWidget,
      );
    },
  );

  testWidgets(
    'ChainListPanel shows one Stop during a scan, sorts all kinds together, and marks only in-use and selected rows',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 900));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      final nowMs = DateTime.now()
          .subtract(const Duration(minutes: 5))
          .millisecondsSinceEpoch;
      const fragBest = ProxyChainItem(
        index: 1,
        label: 'Fragment 1',
        hop: ConfigNode(
          id: 'frag-tls-sni-split',
          protocol: 'vless',
          remark: 'TLS · SNI Split',
          address: '192.0.2.38',
          port: 2087,
          network: 'ws',
          rawUri: 'vless://x@tonami.exmpl.test:2087?type=ws',
          rawJson: {
            'id': 'frag-tls-sni-split',
            'protocol': 'vless',
            'remark': 'TLS · SNI Split',
            'address': '192.0.2.38',
            'port': 2087,
            'network': 'ws',
            'fragment': {'layer': 'tls', 'tlsMode': 'sni_split'},
          },
        ),
        hopDelayMs: 77,
        chainDelayMs: 77,
        speedBytesPerSec: 4 * 1024 * 1024,
        testedAt: 1,
      );
      const bridgeInactive = ProxyChainItem(
        index: 1,
        label: 'Bridge 1',
        hop: ConfigNode(
          id: 'b1',
          protocol: 'vless',
          remark: 'Hop-1',
          address: '198.51.100.1',
          port: 443,
          network: 'ws',
          rawUri: 'vless://x@198.51.100.1:443?type=ws',
        ),
        hopDelayMs: 55,
        chainDelayMs: 110,
        speedBytesPerSec: 1024 * 1024,
        testedAt: 1,
      );

      const cdnSlower = ProxyChainItem(
        index: 1,
        label: 'Cloudflare 1',
        hop: ConfigNode(
          id: 'cdn-cf-1',
          protocol: 'vless',
          remark: 'CF',
          address: '172.67.73.99',
          port: 2087,
          network: 'ws',
          rawUri: 'vless://x@172.67.73.99:2087?type=ws',
        ),
        hopDelayMs: 65,
        chainDelayMs: 65,
        speedBytesPerSec: 2 * 1024 * 1024,
        testedAt: 1,
      );

      bool fullScanTapped = false;
      final List<String> stops = [];
      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: ChainListPanel(
              chains: const [bridgeInactive],
              cdnItems: const [cdnSlower],
              fragmentItems: const [fragBest],
              progress: const ScanProgress(phase: 'done'),
              fragmentProgress: const ScanProgress(
                phase: 'real_ping',
                running: true,
              ),
              directSpeed: DirectSpeedStatus(
                running: false,
                speedBytesPerSec: 6 * 1024 * 1024,
                testedAt: nowMs,
              ),
              selectedChain: bridgeInactive,
              selectedCdn: cdnSlower,
              selectedFragment: fragBest,
              activeChainId: 'frag-tls-sni-split',
              activeIsFragment: true,
              isFullScanning: false,
              sortMode: ChainSortMode.fastest,
              onSortChanged: (_) {},
              onSelectChain: (_) {},
              onStartScan: () {},
              onStartFullScan: () => fullScanTapped = true,
              onStopFragmentScan: () => stops.add('fragment'),
              onStopScan: () => stops.add('bridges'),
              onOpenImport: () {},
              selectedRouteMode: RouteMode.bridge,
            ),
          ),
        ),
      );

      // Fragment scan running alone: Scan all stays visible but disabled;
      // Stop appears on the Fragment tab's button.
      expect(find.byKey(const ValueKey('full_scan_button')), findsOneWidget);
      expect(
        tester
            .widget<InkWell>(find.byKey(const ValueKey('full_scan_button')))
            .onTap,
        isNull,
      );
      expect(
        find.byKey(const ValueKey('full_scan_stop_button')),
        findsNothing,
      );
      expect(find.text('Scanning Fragment'), findsOneWidget);
      await tester.tap(find.byKey(const ValueKey('route_filter_fragment')));
      await tester.pump();
      await tester.tap(find.byKey(const ValueKey('method_scan_stop_fragment')));
      await tester.pump();
      expect(fullScanTapped, isFalse);
      expect(stops, contains('fragment'));
      await tester.tap(find.byKey(const ValueKey('route_filter_all')));
      await tester.pump();

      // Direct speed sits in the header line without n working
      expect(find.text('Direct 6.00 MB/s'), findsOneWidget);
      expect(find.textContaining('working'), findsNothing);

      // One list sorted by speed: Fragment (4 MB/s), CDN (2 MB/s), Bridge (1 MB/s).
      // Rows carry no address, protocol or layer chips.
      final fragY = tester.getTopLeft(find.text('Fragment 1  In use')).dy;
      final cdnY = tester.getTopLeft(find.text('Cloudflare 1')).dy;
      final bridgeY = tester.getTopLeft(find.text('Bridge 1')).dy;
      expect(fragY, lessThan(cdnY));
      expect(cdnY, lessThan(bridgeY));
      expect(find.text('77 ms'), findsNothing);
      expect(find.text('192.0.2.38:2087'), findsNothing);
      expect(find.text('TLS-Layer'), findsNothing);
      expect(find.text('Best'), findsNothing);

      // Only the in-use row has the mint dot
      final mintDots = tester
          .widgetList<Container>(find.byType(Container))
          .where(
            (c) =>
                c.decoration is BoxDecoration &&
                (c.decoration! as BoxDecoration).shape == BoxShape.circle &&
                (c.decoration! as BoxDecoration).color ==
                    ChoriPalette.dark.success,
          );
      expect(mintDots.length, 1);

      // Route is Bridge, so only the selected bridge row is highlighted
      Color? rowFill(String id) => tester
          .widget<Material>(
            find
                .descendant(
                  of: find.byKey(ValueKey('route_row_$id')),
                  matching: find.byType(Material),
                )
                .first,
          )
          .color;
      expect(rowFill('b1'), ChoriPalette.dark.recessed);
      expect(rowFill('cdn-cf-1'), Colors.transparent);
      expect(rowFill('frag-tls-sni-split'), Colors.transparent);
    },
  );

  testWidgets(
    'ChoriConnectApp Auto mode picks fastest across modes and switches connected item after scans only if faster (not after direct speed)',
    (WidgetTester tester) async {
      await HttpOverrides.runWithHttpOverrides(() async {
        final server = await tester.runAsync(
          () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
        );
        if (server == null) fail('failed to bind mock server');
        server.idleTimeout = null;

        HttpResponse? sseResp;
        final List<String> connectedIds = [];
        const initialBridge = ProxyChainItem(
          index: 1,
          label: 'Bridge 1',
          hop: ConfigNode(
            id: 'b1',
            protocol: 'vless',
            remark: 'Hop-1',
            address: '198.51.100.1',
            port: 443,
            rawUri: 'vless://x@198.51.100.1:443',
          ),
          hopDelayMs: 90,
          chainDelayMs: 180,
          speedBytesPerSec: 2 * 1024 * 1024,
          testedAt: 1,
        );
        const slowerFrag = {
          'index': 100,
          'label': 'Fragment 100',
          'hop': {
            'id': 'frag-slow',
            'protocol': 'vless',
            'remark': 'TLS · SNI Split',
            'address': '192.0.2.38',
            'port': 2087,
            'network': 'ws',
            'rawUri': 'vless://x@tonami.exmpl.test:2087?type=ws',
            'fragment': {'layer': 'tls', 'tlsMode': 'sni_split'},
          },
          'hopDelayMs': 70,
          'chainDelayMs': 70,
          'speedBytesPerSec': 1048576,
          'testedAt': 2,
        };
        const fasterCdn = {
          'index': 1,
          'label': 'Cloudflare 1',
          'hop': {
            'id': 'cdn-fast',
            'protocol': 'vless',
            'remark': 'CF Fast',
            'address': '172.67.73.99',
            'port': 2087,
            'network': 'ws',
            'rawUri': 'vless://x@172.67.73.99:2087?type=ws',
          },
          'hopDelayMs': 60,
          'chainDelayMs': 60,
          'speedBytesPerSec': 5242880,
          'testedAt': 3,
        };

        server.listen((req) async {
          if (req.uri.path == '/api/status') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'connected': false, 'platform': 'windows'}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/main-config') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'id': 'm1',
                  'protocol': 'vless',
                  'remark': 'PL4 - Cloudflare',
                  'address': 'tonami.exmpl.test',
                  'port': 2087,
                  'rawUri': kDefaultMainConfigUri,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/events') {
            req.response.bufferOutput = false;
            req.response.headers.contentType = ContentType(
              'text',
              'event-stream',
              charset: 'utf-8',
            );
            req.response.write(': ping\n\n');
            await req.response.flush();
            sseResp = req.response;
            return;
          }
          if (req.uri.path == '/api/connect') {
            final body = await utf8.decoder.bind(req).join();
            final payload = jsonDecode(body) as Map<String, dynamic>;
            final cid = (payload['chainId'] as String?) ?? '';
            connectedIds.add(cid);
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'connected': true,
                  'mode': 'local_proxy',
                  'activeChainId': cid,
                  'httpPort': 2020,
                  'socksPort': 2020,
                  'allowLan': true,
                  'platform': 'windows',
                }),
              )
              ..close();
            return;
          }
          req.response.statusCode = HttpStatus.notFound;
          await req.response.close();
        });

        final storage = MemoryAppStorage(
          const AppStateData(
            bridges: [initialBridge],
            selectedBridgeId: 'b1',
            selectedRouteMode: RouteMode.auto,
            wasConnected: true,
          ),
        );
        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 'tok'),
        );
        await tester.binding.setSurfaceSize(const Size(420, 740));
        addTearDown(() => tester.binding.setSurfaceSize(null));

        await tester.pumpWidget(
          ChoriConnectApp(clientOverride: client, storageOverride: storage),
        );
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 25)),
          );
          await tester.pump();
          if (find.text('Connected').evaluate().isNotEmpty && sseResp != null) {
            break;
          }
        }
        expect(connectedIds, ['b1']);

        // 1. Direct speed test (faster than b1) must NOT switch connected item
        await tester.runAsync(() async {
          sseResp!.write(
            'data: ${jsonEncode({
              'type': 'direct_speed',
              'payload': {'running': true, 'speedBytesPerSec': 0, 'testedAt': 0},
            })}\n\n',
          );
          sseResp!.write(
            'data: ${jsonEncode({
              'type': 'direct_speed',
              'payload': {'running': false, 'speedBytesPerSec': 10485760, 'testedAt': 100},
            })}\n\n',
          );
        });
        for (int i = 0; i < 10; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
        }
        expect(connectedIds, ['b1']);

        // 2. Single Fragment scan finding a slower item (1 MB/s < 2 MB/s) must NOT switch
        await tester.runAsync(() async {
          sseResp!.write(
            'data: ${jsonEncode({
              'type': 'fragment_progress',
              'payload': {'phase': 'real_ping', 'running': true},
            })}\n\n',
          );
          sseResp!.write(
            'data: ${jsonEncode({'type': 'fragment_found', 'payload': slowerFrag})}\n\n',
          );
          sseResp!.write(
            'data: ${jsonEncode({
              'type': 'fragment_progress',
              'payload': {'phase': 'done', 'running': false},
            })}\n\n',
          );
        });
        for (int i = 0; i < 10; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
        }
        expect(connectedIds, ['b1']);

        // 3. Single CDN scan finding a faster item (5 MB/s > 2 MB/s) MUST switch to cdn-fast
        await tester.runAsync(() async {
          sseResp!.write(
            'data: ${jsonEncode({
              'type': 'cdn_progress',
              'payload': {'phase': 'real_ping', 'running': true},
            })}\n\n',
          );
          sseResp!.write(
            'data: ${jsonEncode({'type': 'cdn_found', 'payload': fasterCdn})}\n\n',
          );
          sseResp!.write(
            'data: ${jsonEncode({
              'type': 'cdn_progress',
              'payload': {'phase': 'done', 'running': false},
            })}\n\n',
          );
        });
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          if (connectedIds.length == 2 &&
              find.text('172.67.73.99').evaluate().isNotEmpty &&
              find.text('Connected').evaluate().isNotEmpty) {
            break;
          }
        }
        expect(connectedIds, ['b1', 'cdn-fast']);
        expect(find.text('172.67.73.99'), findsOneWidget);

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.runAsync(() async {
          client.dispose();
          await server.close(force: true);
        });
      }, _PassthroughHttpOverrides());
    },
  );

  testWidgets(
    'Glass blurs on all platforms, turns solid under high contrast, and the lens follows the tab',
    (tester) async {
      Future<void> pumpNav(int tab, {bool highContrast = false}) =>
          tester.pumpWidget(
            MaterialApp(
              theme: ChoriTheme.build(Brightness.dark),
              builder: (context, child) => MediaQuery(
                data: MediaQuery.of(
                  context,
                ).copyWith(highContrast: highContrast),
                child: child!,
              ),
              home: Scaffold(
                body: const StatusLight(status: LightStatus.on),
                bottomNavigationBar: ChoriGlassBottomNav(
                  currentIndex: tab,
                  isConnected: true,
                  isScanning: false,
                  onChanged: (_) {},
                ),
              ),
            ),
          );

      for (final platform in [TargetPlatform.android, TargetPlatform.windows]) {
        debugDefaultTargetPlatformOverride = platform;
        try {
          await tester.pumpWidget(const SizedBox.shrink());
          await pumpNav(1);
          expect(find.byType(BackdropFilter), findsOneWidget);
          expect(find.byType(GlassLens), findsOneWidget);
          final lensOnConnect = tester.getRect(find.byType(GlassLens));
          final connectRect = tester.getRect(
            find.byKey(const ValueKey('nav_connect')),
          );
          expect(lensOnConnect.center.dx, closeTo(connectRect.center.dx, 1));

          // The lens slides to the new tab instead of jumping.
          await pumpNav(2);
          await tester.pump(const Duration(milliseconds: 200));
          final midway = tester.getRect(find.byType(GlassLens)).center.dx;
          final settingsRect = tester.getRect(
            find.byKey(const ValueKey('nav_settings')),
          );
          expect(midway, greaterThan(connectRect.center.dx + 1));
          expect(midway, lessThan(settingsRect.center.dx - 1));
          await tester.pumpAndSettle();
          expect(
            tester.getRect(find.byType(GlassLens)).center.dx,
            closeTo(settingsRect.center.dx, 1),
          );
        } finally {
          debugDefaultTargetPlatformOverride = null;
        }
      }

      await pumpNav(1, highContrast: true);
      expect(find.byType(BackdropFilter), findsNothing);
    },
  );

  test('extractPortConflict detects port-in-use and bind permission errors', () {
    expect(
      extractPortConflict("port 10808 can't be used because it is already in use"),
      10808,
    );
    expect(
      extractPortConflict(
        'start xray instance: app/proxyman/inbound: failed to listen TCP on 10808 > '
        'transport/internet: failed to listen on address: 0.0.0.0:10808 > '
        'transport/internet/tcp: failed to listen TCP on 0.0.0.0:10808 > '
        'listen tcp 0.0.0.0:10808: bind: An attempt was made to access a socket '
        'in a way forbidden by its access permissions.',
      ),
      10808,
    );
    expect(
      extractPortConflict('listen tcp 127.0.0.1:2020: bind: address already in use'),
      2020,
    );
    expect(extractPortConflict('port 99999 is out of range (1-65535)'), isNull);
    expect(extractPortConflict('invalid hop node: bad uuid'), isNull);
    expect(extractPortConflict(''), isNull);
  });

  testWidgets(
    'ConnectionDeck shows Find & kill process button on port conflict errors',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 720));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      int? killedPort;
      int? adminKilledPort;
      bool needsAdmin = false;
      String detail = '';
      String errorMsg = "port 10808 can't be used because it is already in use";
      late void Function(VoidCallback) rebuild;

      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: StatefulBuilder(
              builder: (context, setState) {
                rebuild = setState;
                return ConnectionDeck(
                  status: const EngineStatus(platform: 'windows'),
                  progress: const ScanProgress(),
                  selectedChain: null,
                  selectedMode: TunnelMode.localProxy,
                  proxyPort: 10808,
                  busyConnecting: false,
                  connectError: errorMsg,
                  portConflictNeedsAdmin: needsAdmin,
                  portConflictDetail: detail,
                  onModeChanged: (_) {},
                  onToggleConnect: () {},
                  onFindAndKillPort: (port) => killedPort = port,
                  onKillPortAsAdmin: (port) => adminKilledPort = port,
                  onGoToSettings: () {},
                );
              },
            ),
          ),
        ),
      );

      expect(find.byKey(const ValueKey('connect_error_notice')), findsOneWidget);
      expect(find.byKey(const ValueKey('find_kill_port_button')), findsOneWidget);
      expect(find.text('Find & kill process'), findsOneWidget);
      expect(find.text('Change port'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('find_kill_port_button')));
      expect(killedPort, 10808);

      // Admin escalation state swaps action button to Stop as admin & connect
      rebuild(() {
        needsAdmin = true;
        detail = 'Found xray.exe (PID 4242) using port 10808.';
      });
      await tester.pump();
      expect(find.byKey(const ValueKey('kill_port_admin_button')), findsOneWidget);
      expect(find.text('Found xray.exe (PID 4242) using port 10808.'), findsOneWidget);
      await tester.tap(find.byKey(const ValueKey('kill_port_admin_button')));
      expect(adminKilledPort, 10808);

      // Non-port error should not show port kill buttons
      rebuild(() {
        needsAdmin = false;
        detail = '';
        errorMsg = 'invalid hop node: missing uuid';
      });
      await tester.pump();
      expect(find.byKey(const ValueKey('find_kill_port_button')), findsNothing);
      expect(find.byKey(const ValueKey('kill_port_admin_button')), findsNothing);
    },
  );

  testWidgets(
    'Clicking Proxy Port in Mode popup navigates to Settings and focuses Proxy port',
    (WidgetTester tester) async {
      await HttpOverrides.runWithHttpOverrides(() async {
        final server = await tester.runAsync(
          () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
        );
        if (server == null) fail('failed to bind mock server');
        server.idleTimeout = null;
        bool shutdownCalled = false;
        final allowShutdownFinish = Completer<void>();
        server.listen((req) async {
          if (req.uri.path == '/api/status') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'connected': false, 'platform': 'windows', 'isElevated': true}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/sysproxy/reconcile') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'ok': true}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/shutdown') {
            shutdownCalled = true;
            await allowShutdownFinish.future;
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'ok': true}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/main-config') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'id': 'm1',
                  'protocol': 'vless',
                  'remark': 'PL4 - Cloudflare',
                  'address': 'tonami.exmpl.test',
                  'port': 2087,
                  'rawUri': kDefaultMainConfigUri,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/events') {
            req.response.headers.set('Content-Type', 'text/event-stream');
            req.response.write(': ping\n\n');
            await req.response.flush();
            await req.response.close();
            return;
          }
          req.response.statusCode = HttpStatus.notFound;
          await req.response.close();
        });

        final storage = MemoryAppStorage(
          const AppStateData(
            settings: AppSettingsData(proxyPort: 2025),
            selectedMode: TunnelMode.localProxy,
          ),
        );
        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 't'),
        );
        await tester.binding.setSurfaceSize(const Size(420, 720));
        addTearDown(() => tester.binding.setSurfaceSize(null));

        await tester.pumpWidget(
          ChoriConnectApp(clientOverride: client, storageOverride: storage),
        );
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 25));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 25)),
          );
          await tester.pump();
          if (find.byKey(const ValueKey('tunnel_mode_dropdown')).evaluate().isNotEmpty) {
            break;
          }
        }
        await tester.pumpAndSettle();

        // Open Mode menu, see divider + Proxy Port 2025, tap Proxy Port
        await tester.tap(find.byKey(const ValueKey('tunnel_mode_dropdown')));
        await tester.pumpAndSettle();
        expect(find.text('Local Proxy'), findsWidgets);
        expect(find.text('System VPN'), findsOneWidget);
        expect(find.text('Proxy Port'), findsOneWidget);
        expect(find.text('2025'), findsOneWidget);

        await tester.tap(find.text('Proxy Port'));
        await tester.pumpAndSettle();

        // Should now be on Settings page with Proxy port visible
        expect(find.text('Proxy port'), findsOneWidget);

        // Trigger safe shutdown via tray channel and verify Shutting down... UI appears while /api/shutdown runs
        bool quitDone = false;
        final quitFuture = tester
            .runAsync(
              () => TestDefaultBinaryMessengerBinding
                  .instance
                  .defaultBinaryMessenger
                  .handlePlatformMessage(
                    DesktopTrayService.channel.name,
                    DesktopTrayService.channel.codec.encodeMethodCall(
                      const MethodCall('onQuitRequested'),
                    ),
                    (_) {},
                  ),
            )
            .whenComplete(() {
              quitDone = true;
            });

        for (int i = 0; i < 20; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          if (find.byKey(const ValueKey('shutting_down_view')).evaluate().isNotEmpty) {
            break;
          }
        }
        expect(find.byKey(const ValueKey('shutting_down_view')), findsOneWidget);
        expect(find.textContaining('Shutting down'), findsOneWidget);

        allowShutdownFinish.complete();
        await quitFuture;
        await tester.pump();
        expect(quitDone, isTrue);
        expect(shutdownCalled, isTrue);

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.runAsync(() async {
          await server.close(force: true);
        });
      }, _PassthroughHttpOverrides());
    },
  );

  testWidgets(
    'Selecting Local Proxy or System VPN reconciles OS proxy off, and startup/shutdown pass proxyPort',
    (WidgetTester tester) async {
      await HttpOverrides.runWithHttpOverrides(() async {
        final server = await tester.runAsync(
          () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
        );
        if (server == null) fail('failed to bind mock server');
        server.idleTimeout = null;

        final reconcileCalls = <Map<String, dynamic>>[];
        Map<String, dynamic>? shutdownBody;

        server.listen((req) async {
          final bodyText = req.method == 'POST'
              ? await utf8.decoder.bind(req).join()
              : '';
          if (req.uri.path == '/api/status') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'connected': false, 'platform': 'windows', 'isElevated': true}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/sysproxy/reconcile') {
            if (bodyText.isNotEmpty) {
              reconcileCalls.add(
                jsonDecode(bodyText) as Map<String, dynamic>,
              );
            }
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'ok': true}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/shutdown') {
            if (bodyText.isNotEmpty) {
              shutdownBody = jsonDecode(bodyText) as Map<String, dynamic>;
            }
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'ok': true}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/main-config') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'id': 'm1',
                  'protocol': 'vless',
                  'remark': 'PL4 - Cloudflare',
                  'address': 'tonami.exmpl.test',
                  'port': 2087,
                  'rawUri': kDefaultMainConfigUri,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/events') {
            req.response.headers.set('Content-Type', 'text/event-stream');
            req.response.write(': ping\n\n');
            await req.response.flush();
            await req.response.close();
            return;
          }
          req.response.statusCode = HttpStatus.notFound;
          await req.response.close();
        });

        final storage = MemoryAppStorage(
          const AppStateData(
            settings: AppSettingsData(proxyPort: 2025),
            selectedMode: TunnelMode.tun,
            wasConnected: false,
          ),
        );
        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 't'),
        );
        await tester.binding.setSurfaceSize(const Size(420, 720));
        addTearDown(() => tester.binding.setSurfaceSize(null));

        await tester.pumpWidget(
          ChoriConnectApp(clientOverride: client, storageOverride: storage),
        );
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 25));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 25)),
          );
          await tester.pump();
          if (find.byKey(const ValueKey('tunnel_mode_dropdown')).evaluate().isNotEmpty &&
              reconcileCalls.isNotEmpty) {
            break;
          }
        }
        await tester.pumpAndSettle();

        // Startup in VPN mode reconciled expectSystemProxy=false with proxyPort=2025
        expect(reconcileCalls.length, 1);
        expect(reconcileCalls.last['expectSystemProxy'], isFalse);
        expect(reconcileCalls.last['proxyPort'], 2025);

        Future<void> waitForReconcileCount(int expectedCount) async {
          for (int i = 0; i < 40; i++) {
            if (reconcileCalls.length >= expectedCount) break;
            await tester.pump(const Duration(milliseconds: 25));
            await tester.runAsync(
              () => Future<void>.delayed(const Duration(milliseconds: 25)),
            );
            await tester.pump();
          }
        }

        // Switch to System proxy (disconnected), then back to Local Proxy
        await tester.tap(find.byKey(const ValueKey('tunnel_mode_dropdown')));
        await tester.pumpAndSettle();
        await tester.tap(find.text('System proxy').last);
        await tester.pumpAndSettle();
        expect(reconcileCalls.length, 1);

        await tester.tap(find.byKey(const ValueKey('tunnel_mode_dropdown')));
        await tester.pumpAndSettle();
        await tester.tap(find.text('Local Proxy').last);
        await tester.pumpAndSettle();
        await waitForReconcileCount(2);
        expect(reconcileCalls.length, 2);
        expect(reconcileCalls.last['expectSystemProxy'], isFalse);
        expect(reconcileCalls.last['proxyPort'], 2025);

        // Switch to System VPN -> reconciles OS proxy off again
        await tester.tap(find.byKey(const ValueKey('tunnel_mode_dropdown')));
        await tester.pumpAndSettle();
        await tester.tap(find.text('System VPN').last);
        await tester.pumpAndSettle();
        await waitForReconcileCount(3);
        expect(reconcileCalls.length, 3);
        expect(reconcileCalls.last['expectSystemProxy'], isFalse);
        expect(reconcileCalls.last['proxyPort'], 2025);

        // Trigger shutdown and verify proxyPort is sent to /api/shutdown
        bool quitDone = false;
        unawaited(
          TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
              .handlePlatformMessage(
                DesktopTrayService.channel.name,
                DesktopTrayService.channel.codec.encodeMethodCall(
                  const MethodCall('onQuitRequested'),
                ),
                (_) {},
              )
              .whenComplete(() {
                quitDone = true;
              }),
        );
        for (int i = 0; i < 60; i++) {
          if (shutdownBody != null && quitDone) {
            break;
          }
          await tester.pump(const Duration(milliseconds: 25));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 25)),
          );
          await tester.pump();
        }
        expect(shutdownBody, {'proxyPort': 2025});
        expect(quitDone, isTrue);

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.runAsync(() async {
          await server.close(force: true);
        });
      }, _PassthroughHttpOverrides());
    },
  );

  testWidgets(
    'Routing subpage opens inside Settings tab, keeps bottom nav on Settings, and returns via Back or active tab',
    (WidgetTester tester) async {
      await HttpOverrides.runWithHttpOverrides(() async {
        final server = await tester.runAsync(
          () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
        );
        if (server == null) fail('failed to bind mock server');
        server.idleTimeout = null;
        server.listen((HttpRequest req) async {
          if (req.uri.path == '/api/events') {
            req.response.headers.set('Content-Type', 'text/event-stream');
            req.response.write(': ping\n\n');
            await req.response.flush();
            await req.response.close();
            return;
          }
          req.response.statusCode = HttpStatus.ok;
          req.response.headers.contentType = ContentType.json;
          if (req.uri.path == '/api/status') {
            req.response.write(
              jsonEncode({'connected': false, 'platform': 'windows', 'isElevated': true}),
            );
          } else if (req.uri.path == '/api/geo/status') {
            req.response.write(
              jsonEncode({
                'hasGeoip': true,
                'hasGeosite': true,
                'geoipSize': 36000,
                'geositeSize': 1900000,
                'isSeededLite': true,
              }),
            );
          } else if (req.uri.path == '/api/main-config') {
            req.response.write(
              jsonEncode({
                'id': 'm1',
                'protocol': 'vless',
                'remark': 'PL4 - Cloudflare',
                'address': 'tonami.exmpl.test',
                'port': 2087,
                'rawUri': kDefaultMainConfigUri,
              }),
            );
          } else {
            req.response.write(jsonEncode({'ok': true}));
          }
          await req.response.close();
        });

        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 't'),
        );
        final storage = MemoryAppStorage();
        await tester.binding.setSurfaceSize(const Size(480, 780));
        addTearDown(() => tester.binding.setSurfaceSize(null));

        await tester.pumpWidget(
          ChoriConnectApp(clientOverride: client, storageOverride: storage),
        );
        for (int i = 0; i < 30; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          if (find.byKey(const ValueKey('nav_settings')).evaluate().isNotEmpty) {
            break;
          }
        }

        // Open Settings tab -> tap Rules & Geo Databases
        await tester.tap(find.byKey(const ValueKey('nav_settings')));
        await tester.pumpAndSettle();

        final routingRow = find.text('Rules & Geo Databases');
        await tester.ensureVisible(routingRow);
        await tester.pumpAndSettle();
        await tester.tap(routingRow);
        await tester.pumpAndSettle();

        // Routing page is shown with floating header & bottom nav keeping Settings (2) active.
        expect(find.byKey(const ValueKey('routing_header')), findsOneWidget);
        final bottomNav = tester.widget<ChoriGlassBottomNav>(
          find.byType(ChoriGlassBottomNav),
        );
        expect(bottomNav.currentIndex, 2);

        // Tapping Back returns to Settings page cleanly.
        await tester.tap(find.byKey(const ValueKey('routing_back_button')));
        await tester.pumpAndSettle();
        expect(find.byKey(const ValueKey('routing_header')), findsNothing);
        expect(find.text('Rules & Geo Databases'), findsOneWidget);

        // Re-open Routing, then tap the active Settings nav item -> pops back to Settings root.
        await tester.tap(find.text('Rules & Geo Databases'));
        await tester.pumpAndSettle();
        expect(find.byKey(const ValueKey('routing_header')), findsOneWidget);

        await tester.tap(find.byKey(const ValueKey('nav_settings')));
        await tester.pumpAndSettle();
        expect(find.byKey(const ValueKey('routing_header')), findsNothing);
        expect(find.text('Rules & Geo Databases'), findsOneWidget);

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.runAsync(() async {
          client.dispose();
          await server.close(force: true);
        });
      }, _PassthroughHttpOverrides());
    },
  );

  testWidgets(
    'Connect nav uses power icon and buttons/clickables show pointer cursor on hover',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(640, 860));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
      await mouse.addPointer(location: Offset.zero);
      addTearDown(mouse.removePointer);

      Future<void> expectClickCursor(Finder finder, String reason) async {
        await tester.ensureVisible(finder);
        await tester.pump();
        final center = tester.getCenter(finder);
        await mouse.moveTo(center);
        await tester.pump();
        expect(
          RendererBinding.instance.mouseTracker.debugDeviceActiveCursor(1),
          SystemMouseCursors.click,
          reason: reason,
        );
      }

      const sampleBridge = ProxyChainItem(
        index: 1,
        label: 'Bridge 1',
        hop: ConfigNode(
          id: 'b1',
          protocol: 'vless',
          remark: 'Bridge 1',
          address: '1.2.3.4',
          port: 443,
          rawUri: 'vless://id@1.2.3.4:443#Bridge1',
        ),
        hopDelayMs: 60,
        chainDelayMs: 120,
        testedAt: 123456,
        speedBytesPerSec: 1024 * 1024,
      );

      // 1. Connect nav icon + ConnectionDeck buttons/dropdowns
      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            bottomNavigationBar: ChoriGlassBottomNav(
              currentIndex: 1,
              isConnected: false,
              isScanning: false,
              onChanged: (_) {},
            ),
            body: ConnectionDeck(
              status: const EngineStatus(connected: false),
              progress: const ScanProgress(),
              selectedChain: sampleBridge,
              selectedMode: TunnelMode.localProxy,
              selectedRouteMode: RouteMode.bridge,
              chains: const [sampleBridge],
              busyConnecting: false,
              connectError: '',
              onModeChanged: (_) {},
              onRouteModeChanged: (_) {},
              onToggleConnect: () {},
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(
        find.descendant(
          of: find.byKey(const ValueKey('nav_connect')),
          matching: find.byIcon(Icons.power_settings_new_rounded),
        ),
        findsOneWidget,
      );

      await expectClickCursor(
        find.byKey(const ValueKey('power_connect_button')),
        'Connect ElevatedButton should show pointer cursor',
      );
      await expectClickCursor(
        find.byKey(const ValueKey('route_mode_dropdown')),
        'Route picker PopupMenuButton should show pointer cursor',
      );
      await expectClickCursor(
        find.byKey(const ValueKey('tunnel_mode_dropdown')),
        'Mode picker PopupMenuButton should show pointer cursor',
      );
      await expectClickCursor(
        find.byKey(const ValueKey('bridge_route_dropdown')),
        'Active route PopupMenuButton should show pointer cursor',
      );

      // 2. SettingsPage clickables
      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: SettingsPage(
              settings: const AppSettingsData(),
              onSave: (_, {immediate = true}) {},
              onOpenRouting: () {},
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      await expectClickCursor(
        find.byKey(const ValueKey('allow_lan_switch')),
        'Switch should show pointer cursor',
      );
      await expectClickCursor(
        find.text('Rules & Geo Databases'),
        'Plain clickable row should show pointer cursor',
      );
      await expectClickCursor(
        find.byKey(const ValueKey('close_behavior_dropdown')),
        'Close behavior dropdown should show pointer cursor',
      );
      await expectClickCursor(
        find.byKey(const ValueKey('advanced_settings_toggle')),
        'Advanced toggle InkWell should show pointer cursor',
      );
      await expectClickCursor(
        find.byKey(const ValueKey('reset_default_settings_button')),
        'Reset TextButton should show pointer cursor',
      );

      // 3. ChainListPanel clickables
      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: ChainListPanel(
              chains: const [sampleBridge],
              progress: const ScanProgress(),
              selectedChain: null,
              activeChainId: '',
              sortMode: ChainSortMode.fastest,
              onSortChanged: (_) {},
              onSelectChain: (_) {},
              onToggleSaveChain: (_) {},
              onStartScan: () {},
              onStopScan: () {},
              onOpenImport: () {},
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      await expectClickCursor(
        find.byKey(const ValueKey('full_scan_button')),
        'Rescan OutlinedButton should show pointer cursor',
      );
      await expectClickCursor(
        find.byKey(const ValueKey('routes_more_menu')),
        'More PopupMenuButton should show pointer cursor',
      );
      await expectClickCursor(
        find.byKey(const ValueKey('route_filter_all')),
        'Filter tab InkWell should show pointer cursor',
      );
      await expectClickCursor(
        find.byKey(const ValueKey('route_menu_b1')),
        'Route menu button should show pointer cursor',
      );
      await expectClickCursor(
        find.text('Bridge 1'),
        'Route row InkWell should show pointer cursor',
      );
    },
  );

  testWidgets(
    'ChainListPanel and ConnectionDeck show pingChecked progress for CDN scans',
    (WidgetTester tester) async {
      final cdnNotifier = ValueNotifier<ScanProgress>(
        const ScanProgress(
          phase: 'real_ping',
          running: true,
          totalUnique: 18,
          pingChecked: 7,
        ),
      );
      addTearDown(cdnNotifier.dispose);

      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: Column(
              children: [
                Expanded(
                  child: ChainListPanel(
                    chains: const [],
                    progress: const ScanProgress(),
                    cdnProgress: cdnNotifier.value,
                    cdnProgressListenable: cdnNotifier,
                    selectedChain: null,
                    activeChainId: '',
                    sortMode: ChainSortMode.fastest,
                    onSortChanged: (_) {},
                    onSelectChain: (_) {},
                    onStartScan: () {},
                    onOpenImport: () {},
                  ),
                ),
                Expanded(
                  child: ConnectionDeck(
                    status: const EngineStatus(),
                    progress: const ScanProgress(),
                    cdnProgress: cdnNotifier.value,
                    cdnProgressListenable: cdnNotifier,
                    selectedChain: null,
                    selectedMode: TunnelMode.localProxy,
                    busyConnecting: false,
                    connectError: '',
                    onModeChanged: (_) {},
                    onToggleConnect: () {},
                  ),
                ),
              ],
            ),
          ),
        ),
      );
      await tester.pump();

      expect(find.text('Scanning CDN · 7 of 18'), findsOneWidget);
      expect(find.text('7 of 18 tested'), findsOneWidget);

      cdnNotifier.value = const ScanProgress(
        phase: 'speed_test',
        running: true,
        totalUnique: 18,
        pingChecked: 18,
      );
      await tester.pump();

      expect(find.text('Scanning CDN · 18 of 18'), findsOneWidget);
      expect(find.text('18 of 18 tested'), findsOneWidget);
    },
  );

  testWidgets(
    'ChoriConnectApp connects to the first working route when the direct speed test is blocked',
    (WidgetTester tester) async {
      await HttpOverrides.runWithHttpOverrides(() async {
        final server = (await tester.runAsync(
          () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
        ))!;
        server.idleTimeout = null;
        HttpResponse? sse;
        final paths = <String>[];
        final connectedIds = <String>[];

        server.listen((req) async {
          final path = req.uri.path;
          paths.add(path);
          if (path == '/api/events') {
            req.response.bufferOutput = false;
            req.response.headers.contentType = ContentType(
              'text',
              'event-stream',
              charset: 'utf-8',
            );
            req.response.write(': ping\n\n');
            await req.response.flush();
            sse = req.response;
            return;
          }
          Map<String, dynamic>? reply = switch (path) {
            '/api/status' => {'connected': false, 'platform': 'windows'},
            '/api/main-config' => {
              'id': 'm1',
              'protocol': 'vless',
              'address': 'tonami.exmpl.test',
              'port': 2087,
              'rawUri': kDefaultMainConfigUri,
            },
            '/api/speedtest/start' => {'running': true},
            '/api/cdn-scan/start' => {'phase': 'real_ping', 'running': true},
            '/api/disconnect' => {'connected': false, 'platform': 'windows'},
            _ => null,
          };
          if (path == '/api/connect') {
            final body = jsonDecode(await utf8.decoder.bind(req).join()) as Map;
            connectedIds.add(body['chainId'] as String);
            reply = {
              'connected': true,
              'mode': 'local_proxy',
              'activeChainId': body['chainId'],
              'platform': 'windows',
            };
          }
          req.response
            ..statusCode = reply == null ? HttpStatus.notFound : HttpStatus.ok
            ..headers.contentType = ContentType.json
            ..write(jsonEncode(reply ?? {}))
            ..close();
        });

        Future<void> pumpUntil(bool Function() done) async {
          for (int i = 0; i < 50 && !done(); i++) {
            await tester.pump(const Duration(milliseconds: 20));
            await tester.runAsync(
              () => Future<void>.delayed(const Duration(milliseconds: 20)),
            );
            await tester.pump();
          }
        }

        Future<void> send(String type, Object payload) => tester.runAsync(
          () async => sse!.write(
            'data: ${jsonEncode({'type': type, 'payload': payload})}\n\n',
          ),
        );

        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 'tok'),
        );
        await tester.binding.setSurfaceSize(const Size(420, 760));
        addTearDown(() => tester.binding.setSurfaceSize(null));
        await tester.pumpWidget(
          ChoriConnectApp(
            clientOverride: client,
            storageOverride: MemoryAppStorage(),
          ),
        );
        await pumpUntil(
          () =>
              sse != null &&
              find.text('Scan and Connect').evaluate().isNotEmpty,
        );
        await tester.tap(find.byKey(const ValueKey('power_connect_button')));
        await pumpUntil(() => paths.contains('/api/speedtest/start'));

        await send('direct_speed', {
          'running': false,
          'speedBytesPerSec': -1,
          'testedAt': 100,
          'error': 'all speedtest mirrors failed',
        });
        await pumpUntil(() => paths.contains('/api/cdn-scan/start'));
        expect(paths, contains('/api/cdn-scan/start'));

        await send('cdn_snapshot', [
          {
            'index': 1,
            'label': 'Cloudflare 1',
            'hop': {
              'id': 'cdn-only',
              'protocol': 'vless',
              'address': '192.0.2.10',
              'port': 2087,
              'network': 'ws',
              'rawUri': 'vless://x@192.0.2.10:2087?type=ws',
            },
            'hopDelayMs': 900,
            'chainDelayMs': 900,
            'speedBytesPerSec': 20000,
            'testedAt': 1,
          },
        ]);
        await pumpUntil(() => find.text('Connected').evaluate().isNotEmpty);
        expect(connectedIds, ['cdn-only']);
        expect(find.text('Connected'), findsOneWidget);

        // Clearing the list also drops the connected route.
        await send('cdn_progress', {'phase': 'stopped', 'running': false});
        await pumpUntil(() => false);
        tester
            .widget<ChainListPanel>(
              find.byType(ChainListPanel, skipOffstage: false),
            )
            .onClearAll!();
        await pumpUntil(
          () => find.text('Scan and Connect').evaluate().isNotEmpty,
        );
        expect(paths, contains('/api/disconnect'));
        expect(find.text('Scan and Connect'), findsOneWidget);

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.runAsync(() async {
          client.dispose();
          await server.close(force: true);
        });
      }, _PassthroughHttpOverrides());
    },
  );

  testWidgets(
    'ChoriConnectApp Auto mode connects mid-scan to a good route slower than direct, continues scan, and hot-swaps on the fly without disconnecting',
    (WidgetTester tester) async {
      await HttpOverrides.runWithHttpOverrides(() async {
        final server = await tester.runAsync(
          () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
        );
        if (server == null) fail('failed to bind mock server');
        server.idleTimeout = null;

        HttpResponse? sseResp;
        final List<String> connectedIds = [];
        final List<String> scanOrder = [];
        bool disconnectCalled = false;
        bool stopScanCalled = false;

        const slowCdn = {
          'index': 1,
          'label': 'Cloudflare 1',
          'hop': {
            'id': 'cdn-slow',
            'protocol': 'vless',
            'remark': 'Cloudflare · slow',
            'address': '192.0.2.10',
            'port': 2087,
            'network': 'ws',
            'rawUri': 'vless://x@192.0.2.10:2087?type=ws',
          },
          'hopDelayMs': 90,
          'chainDelayMs': 90,
          'speedBytesPerSec': 1048576, // 1 MB/s (not above half of direct)
          'testedAt': 1,
        };
        const fastCdn = {
          'index': 2,
          'label': 'Cloudflare 2',
          'hop': {
            'id': 'cdn-fast',
            'protocol': 'vless',
            'remark': 'Cloudflare · fast',
            'address': '192.0.2.20',
            'port': 2087,
            'network': 'ws',
            'rawUri': 'vless://x@192.0.2.20:2087?type=ws',
          },
          'hopDelayMs': 60,
          'chainDelayMs': 60,
          'speedBytesPerSec': 1572864, // 1.5 MB/s (> half of 2 MB/s direct)
          'testedAt': 2,
        };
        const midFrag = {
          'index': 100,
          'label': 'Fragment 100',
          'hop': {
            'id': 'frag-mid',
            'protocol': 'vless',
            'remark': 'TLS · SNI Split',
            'address': '192.0.2.30',
            'port': 2087,
            'network': 'ws',
            'rawUri': 'vless://x@tonami.exmpl.test:2087?type=ws',
            'fragment': {'layer': 'tls', 'tlsMode': 'sni_split'},
          },
          'hopDelayMs': 70,
          'chainDelayMs': 70,
          'speedBytesPerSec': 1310720, // 1.25 MB/s (< 1.5 MB/s current)
          'testedAt': 3,
        };
        const fasterBridge = {
          'index': 1,
          'label': 'Bridge 1',
          'hop': {
            'id': 'bridge-faster',
            'protocol': 'vless',
            'remark': 'DE-Turbo',
            'address': '198.51.100.77',
            'port': 443,
            'network': 'ws',
            'rawUri': 'vless://x@198.51.100.77:443?type=ws',
          },
          'hopDelayMs': 50,
          'chainDelayMs': 110,
          'speedBytesPerSec': 6291456, // 6 MB/s (> 1.5 MB/s current)
          'testedAt': 4,
        };

        server.listen((req) async {
          if (req.uri.path == '/api/status') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'connected': false, 'platform': 'windows'}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/main-config') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'id': 'm1',
                  'protocol': 'vless',
                  'remark': 'PL4 - Cloudflare',
                  'address': 'tonami.exmpl.test',
                  'port': 2087,
                  'rawUri': kDefaultMainConfigUri,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/events') {
            req.response.bufferOutput = false;
            req.response.headers.contentType = ContentType(
              'text',
              'event-stream',
              charset: 'utf-8',
            );
            req.response.write(': ping\n\n');
            await req.response.flush();
            sseResp = req.response;
            return;
          }
          if (req.uri.path == '/api/speedtest/start') {
            scanOrder.add('speedtest');
            req.response
              ..statusCode = HttpStatus.accepted
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'running': true,
                  'speedBytesPerSec': 0,
                  'testedAt': 0,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/cdn-scan/start') {
            scanOrder.add('cdn');
            req.response
              ..statusCode = HttpStatus.accepted
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'phase': 'real_ping', 'running': true}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/fragment-scan/start') {
            scanOrder.add('fragment');
            req.response
              ..statusCode = HttpStatus.accepted
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'phase': 'real_ping', 'running': true}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/scan/start') {
            scanOrder.add('bridges');
            req.response
              ..statusCode = HttpStatus.accepted
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'phase': 'fetching', 'running': true}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/scan/stop' ||
              req.uri.path == '/api/cdn-scan/stop' ||
              req.uri.path == '/api/fragment-scan/stop') {
            stopScanCalled = true;
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'stopped': true}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/disconnect') {
            disconnectCalled = true;
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'connected': false, 'platform': 'windows'}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/connect') {
            final body = await utf8.decoder.bind(req).join();
            final payload = jsonDecode(body) as Map<String, dynamic>;
            final cid = (payload['chainId'] as String?) ?? '';
            connectedIds.add(cid);
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'connected': true,
                  'mode': 'local_proxy',
                  'activeChainId': cid,
                  'httpPort': 2020,
                  'socksPort': 2020,
                  'allowLan': true,
                  'platform': 'windows',
                }),
              )
              ..close();
            return;
          }
          req.response.statusCode = HttpStatus.notFound;
          await req.response.close();
        });

        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 'tok'),
        );
        await tester.binding.setSurfaceSize(const Size(420, 760));
        addTearDown(() => tester.binding.setSurfaceSize(null));

        await tester.pumpWidget(
          ChoriConnectApp(
            clientOverride: client,
            storageOverride: MemoryAppStorage(),
          ),
        );
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          if (find.text('Scan and Connect').evaluate().isNotEmpty &&
              sseResp != null) {
            break;
          }
        }
        expect(find.text('Scan and Connect'), findsOneWidget);

        // Tap Scan and Connect -> starts direct speed test
        await tester.tap(find.byKey(const ValueKey('power_connect_button')));
        for (int i = 0; i < 20; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          if (scanOrder.contains('speedtest')) break;
        }
        expect(scanOrder, ['speedtest']);

        // Direct speed finishes at 2 MB/s -> starts CDN scan
        await tester.runAsync(() async {
          sseResp!.write(
            'data: ${jsonEncode({
              'type': 'direct_speed',
              'payload': {'running': false, 'speedBytesPerSec': 2097152, 'testedAt': 100},
            })}\n\n',
          );
        });
        for (int i = 0; i < 20; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          if (scanOrder.contains('cdn')) break;
        }
        expect(scanOrder, ['speedtest', 'cdn']);

        // First CDN (1 MB/s, not above half of direct) must NOT trigger connect
        await tester.runAsync(() async {
          sseResp!.write(
            'data: ${jsonEncode({
              'type': 'cdn_snapshot',
              'payload': [slowCdn],
            })}\n\n',
          );
        });
        for (int i = 0; i < 10; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
        }
        expect(connectedIds, isEmpty);

        // Second CDN (1.5 MB/s, slower than direct but good) connects IMMEDIATELY while CDN scan is still running
        await tester.runAsync(() async {
          sseResp!.write(
            'data: ${jsonEncode({
              'type': 'cdn_snapshot',
              'payload': [fastCdn, slowCdn],
            })}\n\n',
          );
        });
        for (int i = 0; i < 30; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          if (connectedIds.length == 1 &&
              find.text('Connected').evaluate().isNotEmpty &&
              find.text('192.0.2.20').evaluate().isNotEmpty) {
            break;
          }
        }
        expect(connectedIds, ['cdn-fast']);
        expect(find.text('Connected'), findsOneWidget);
        expect(find.text('192.0.2.20'), findsOneWidget);
        expect(stopScanCalled, isFalse);
        final Element clockElementBefore = tester.element(
          find.byKey(const ValueKey('connected_clock')),
        );

        // CDN scan finishes -> continues to Fragment scan (scan not stopped)
        await tester.runAsync(() async {
          sseResp!.write(
            'data: ${jsonEncode({
              'type': 'cdn_progress',
              'payload': {'phase': 'done', 'running': false, 'totalUnique': 2, 'pingChecked': 2, 'speedChecked': 2, 'speedHealthy': 2},
            })}\n\n',
          );
        });
        for (int i = 0; i < 20; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          if (scanOrder.contains('fragment')) break;
        }
        expect(scanOrder, ['speedtest', 'cdn', 'fragment']);

        // Fragment (1.25 MB/s < 1.5 MB/s current) must NOT switch
        await tester.runAsync(() async {
          sseResp!.write(
            'data: ${jsonEncode({
              'type': 'fragment_snapshot',
              'payload': [midFrag],
            })}\n\n',
          );
          sseResp!.write(
            'data: ${jsonEncode({
              'type': 'fragment_progress',
              'payload': {'phase': 'done', 'running': false, 'totalUnique': 1, 'pingChecked': 1, 'speedChecked': 1, 'speedHealthy': 1},
            })}\n\n',
          );
        });
        for (int i = 0; i < 20; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          if (scanOrder.contains('bridges')) break;
        }
        expect(scanOrder, ['speedtest', 'cdn', 'fragment', 'bridges']);
        expect(connectedIds, ['cdn-fast']);

        // Bridge scan finds faster bridge (6 MB/s > 1.5 MB/s) DURING scan -> hot-swaps on the fly!
        await tester.runAsync(() async {
          sseResp!.write(
            'data: ${jsonEncode({'type': 'chain_found', 'payload': fasterBridge})}\n\n',
          );
        });
        for (int i = 0; i < 30; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 20)),
          );
          await tester.pump();
          expect(find.text('Reconnecting'), findsNothing);
          if (connectedIds.length == 2 &&
              find.text('Bridge 1').evaluate().isNotEmpty) {
            break;
          }
        }
        expect(connectedIds, ['cdn-fast', 'bridge-faster']);
        expect(disconnectCalled, isFalse);
        expect(stopScanCalled, isFalse);
        expect(find.text('Connected'), findsOneWidget);
        expect(find.text('Reconnecting'), findsNothing);
        expect(find.text('Bridge 1'), findsOneWidget);
        // Connected clock must stay mounted across hot-swap (no disconnect/reset)
        expect(
          tester.element(find.byKey(const ValueKey('connected_clock'))),
          same(clockElementBefore),
        );

        // Bridge scan completes
        await tester.runAsync(() async {
          sseResp!.write(
            'data: ${jsonEncode({
              'type': 'progress',
              'payload': {'phase': 'done', 'running': false, 'totalUnique': 1, 'speedChecked': 1, 'speedHealthy': 1},
            })}\n\n',
          );
        });
        await tester.pump(const Duration(milliseconds: 50));
        expect(connectedIds, ['cdn-fast', 'bridge-faster']);

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.runAsync(() async {
          client.dispose();
          await server.close(force: true);
        });
      }, _PassthroughHttpOverrides());
    },
  );

  testWidgets(
    'StatusLight gradient fills bottom pixel row cleanly at fractional DPI',
    (tester) async {
      tester.view.devicePixelRatio = 1.25;
      tester.view.physicalSize = const Size(525, 901);
      addTearDown(tester.view.reset);

      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: const Stack(
            children: [
              Positioned.fill(child: StatusLight(status: LightStatus.on)),
              Scaffold(
                backgroundColor: Colors.transparent,
                body: SizedBox.expand(),
              ),
            ],
          ),
        ),
      );
      await tester.pumpAndSettle();

      final boundary = tester.renderObject<RenderRepaintBoundary>(
        find.descendant(
          of: find.byType(StatusLight),
          matching: find.byType(RepaintBoundary),
        ),
      );
      final byteData = await tester.runAsync(() async {
        final image = await boundary.toImage(pixelRatio: 1.25);
        final data = await image.toByteData(
          format: ui.ImageByteFormat.rawRgba,
        );
        image.dispose();
        return data;
      });
      expect(byteData, isNotNull);
      final bytes = byteData!.buffer.asUint8List();
      final int w = 525;
      final int h = 901;
      expect(bytes.length, w * h * 4);

      // Check the very last pixel row (y = h - 1) across multiple columns.
      for (final x in [0, w ~/ 2, w - 1]) {
        final int offset = ((h - 1) * w + x) * 4;
        final int r = bytes[offset];
        final int g = bytes[offset + 1];
        final int b = bytes[offset + 2];
        final int a = bytes[offset + 3];
        expect(a, 255);
        // Dark LightStatus.on target bottom color is 0xFF1A4D3F (r=26, g=77, b=63),
        // not canvas base 0xFF0B0D14 (r=11, g=13, b=20).
        expect(r, closeTo(0x1A, 3));
        expect(g, closeTo(0x4D, 3));
        expect(b, closeTo(0x3F, 3));
      }
    },
  );

  testWidgets(
    'DesktopTrayService sends setDevMode and isDev flag over method channel',
    (WidgetTester tester) async {
      final calls = <MethodCall>[];
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(DesktopTrayService.channel, (call) async {
            calls.add(call);
            return null;
          });
      addTearDown(() {
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
            .setMockMethodCallHandler(DesktopTrayService.channel, null);
      });

      await DesktopTrayService.instance.removeTrayIcon();
      await DesktopTrayService.instance.setDevMode(true);
      await DesktopTrayService.instance.syncState(
        tunnelMode: TunnelMode.localProxy,
        busyConnecting: false,
        closeBehavior: CloseButtonBehavior.minimizeToTray,
        connected: false,
        isDev: true,
      );

      if (Platform.isWindows) {
        expect(
          calls.any(
            (c) =>
                c.method == 'setDevMode' &&
                (c.arguments as Map)['isDev'] == true,
          ),
          isTrue,
        );
        expect(
          calls.any(
            (c) =>
                c.method == 'syncState' &&
                (c.arguments as Map)['isDev'] == true,
          ),
          isTrue,
        );
      }
      await DesktopTrayService.instance.removeTrayIcon();
    },
  );

  test('TunnelMode defaults to System VPN across models and storage', () {
    expect(TunnelMode.fromWire(null), TunnelMode.tun);
    expect(TunnelMode.fromWire(''), TunnelMode.tun);
    expect(TunnelMode.fromWire('tun'), TunnelMode.tun);
    expect(TunnelMode.fromWire('local_proxy'), TunnelMode.localProxy);
    expect(TunnelMode.fromWire('system_proxy'), TunnelMode.systemProxy);

    expect(const AppStateData().selectedMode, TunnelMode.tun);
    expect(AppStateData.fromJson(const {}).selectedMode, TunnelMode.tun);
    expect(
      AppStateData.fromJson({'selectedMode': 'local_proxy'}).selectedMode,
      TunnelMode.localProxy,
    );

    expect(const EngineStatus().mode, TunnelMode.tun);
    expect(EngineStatus.fromJson(const {}).mode, TunnelMode.tun);

    expect(TunnelMode.localProxy.subtitleFor(), '127.0.0.1 · 0.0.0.0');
    expect(TunnelMode.tun.subtitleFor(), 'Tunnel everything');
    expect(
      TunnelMode.systemProxy.subtitleFor(operatingSystem: 'windows'),
      'Windows proxy',
    );
    expect(
      TunnelMode.systemProxy.subtitleFor(
        operatingSystem: 'linux',
        osReleaseContent: 'PRETTY_NAME="Ubuntu 24.04 LTS"\nNAME="Ubuntu"\nID=ubuntu\n',
      ),
      'Ubuntu proxy',
    );
    expect(
      TunnelMode.systemProxy.subtitleFor(
        operatingSystem: 'linux',
        osReleaseContent: 'ID=debian\n',
      ),
      'Debian proxy',
    );
    expect(
      TunnelMode.systemProxy.subtitleFor(
        operatingSystem: 'linux',
        osReleaseContent: '',
      ),
      'Linux proxy',
    );
    expect(
      TunnelMode.systemProxy.subtitleFor(operatingSystem: 'macos'),
      'macOS proxy',
    );
    expect(
      TunnelMode.systemProxy.subtitleFor(operatingSystem: 'android'),
      'Android proxy',
    );
  });

  testWidgets(
    'Mobile ConnectionDeck hides Mode picker and stretches Route picker; SettingsPage shows Mode',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(420, 720));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      TunnelMode mode = TunnelMode.tun;
      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: ConnectionDeck(
              status: const EngineStatus(),
              progress: const ScanProgress(),
              selectedChain: null,
              selectedMode: mode,
              busyConnecting: false,
              connectError: '',
              showModePicker: false,
              onModeChanged: (m) => mode = m,
              onToggleConnect: () {},
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.byKey(const ValueKey('route_mode_dropdown')), findsOneWidget);
      expect(find.byKey(const ValueKey('tunnel_mode_dropdown')), findsNothing);
      expect(find.text('Mode'), findsNothing);

      final routeRect = tester.getRect(
        find.byKey(const ValueKey('route_mode_dropdown')),
      );
      final powerRect = tester.getRect(
        find.byKey(const ValueKey('power_connect_button')),
      );
      expect(routeRect.width, closeTo(powerRect.width, 1));

      // Desktop SettingsPage omits Mode row; mobile SettingsPage shows it above Proxy port
      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: SettingsPage(
              settings: const AppSettingsData(),
              currentMode: mode,
              showTunnelMode: false,
              onModeChanged: (m) => mode = m,
              onSave: (_, {bool immediate = true}) {},
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(
        find.byKey(const ValueKey('settings_tunnel_mode_dropdown')),
        findsNothing,
      );

      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: StatefulBuilder(
              builder: (context, setState) {
                return SettingsPage(
                  settings: const AppSettingsData(),
                  currentMode: mode,
                  showTunnelMode: true,
                  onModeChanged: (m) => setState(() => mode = m),
                  onSave: (_, {bool immediate = true}) {},
                );
              },
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(
        find.byKey(const ValueKey('settings_tunnel_mode_dropdown')),
        findsOneWidget,
      );
      expect(find.text('Mode'), findsOneWidget);
      expect(find.text('System VPN'), findsOneWidget);
      expect(
        tester.getTopLeft(find.text('Mode')).dy,
        lessThan(tester.getTopLeft(find.text('Proxy port')).dy),
      );

      await tester.tap(
        find.byKey(const ValueKey('settings_tunnel_mode_dropdown')),
      );
      await tester.pumpAndSettle();
      expect(find.text('127.0.0.1 · 0.0.0.0'), findsOneWidget);
      expect(find.text(TunnelMode.systemProxy.subtitle), findsOneWidget);
      expect(find.text('Tunnel everything'), findsOneWidget);
      await tester.tap(find.text('Local Proxy').last);
      await tester.pumpAndSettle();
      expect(mode, TunnelMode.localProxy);
      expect(find.text('Local Proxy'), findsOneWidget);
    },
  );

  testWidgets(
    'Mobile ChoriConnectApp defaults Mode to System VPN, moves Mode to Settings, persists, and resets',
    (WidgetTester tester) async {
      await HttpOverrides.runWithHttpOverrides(() async {
        final server = await tester.runAsync(
          () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
        );
        if (server == null) fail('failed to bind mock server');
        server.idleTimeout = null;

        final connectModes = <String>[];
        server.listen((req) async {
          final body = req.method == 'POST'
              ? await utf8.decoder.bind(req).join()
              : '';
          if (req.uri.path == '/api/status') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'connected': false, 'platform': 'android'}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/main-config') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'id': 'm1',
                  'protocol': 'vless',
                  'remark': 'PL4 - Cloudflare',
                  'address': 'tonami.exmpl.test',
                  'port': 2087,
                  'rawUri': kDefaultMainConfigUri,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/sysproxy/reconcile') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'ok': true}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/connect') {
            final payload = jsonDecode(body) as Map<String, dynamic>;
            final m = (payload['mode'] as String?) ?? '';
            connectModes.add(m);
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'connected': true,
                  'mode': m,
                  'activeChainId': payload['chainId'] ?? '',
                  'platform': 'android',
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/events') {
            req.response.headers.set('Content-Type', 'text/event-stream');
            req.response.write(': ping\n\n');
            await req.response.flush();
            await req.response.close();
            return;
          }
          req.response.statusCode = HttpStatus.notFound;
          await req.response.close();
        });

        const bridge = ProxyChainItem(
          index: 1,
          label: 'Bridge 1',
          hop: ConfigNode(
            id: 'b1',
            protocol: 'vless',
            remark: 'DE-1',
            address: '198.51.100.1',
            port: 443,
            rawUri: 'vless://x@198.51.100.1:443',
          ),
          hopDelayMs: 50,
          chainDelayMs: 110,
          speedBytesPerSec: 1024 * 1024,
          testedAt: 1,
        );

        final storage = MemoryAppStorage(
          const AppStateData(bridges: [bridge], selectedBridgeId: 'b1'),
        );
        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 'tok'),
        );
        await tester.binding.setSurfaceSize(const Size(420, 720));
        addTearDown(() => tester.binding.setSurfaceSize(null));

        await tester.pumpWidget(
          ChoriConnectApp(
            clientOverride: client,
            storageOverride: storage,
            isMobileOverride: true,
          ),
        );
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 25));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 25)),
          );
          await tester.pump();
          if (find.text('Not connected').evaluate().isNotEmpty) break;
        }

        // Homepage has no Mode dropdown on mobile
        expect(find.byKey(const ValueKey('route_mode_dropdown')), findsOneWidget);
        expect(find.byKey(const ValueKey('tunnel_mode_dropdown')), findsNothing);

        // Connecting uses default VPN mode ('tun')
        await tester.tap(find.byKey(const ValueKey('power_connect_button')));
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 25));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 25)),
          );
          await tester.pump();
          if (find.text('Connected').evaluate().isNotEmpty) break;
        }
        expect(connectModes, ['tun']);

        // Open Settings -> Mode is there defaulting to System VPN; switch to Local Proxy
        await tester.tap(find.byKey(const ValueKey('nav_settings')));
        await tester.pumpAndSettle();
        expect(
          find.byKey(const ValueKey('settings_tunnel_mode_dropdown')),
          findsOneWidget,
        );
        expect(find.text('System VPN'), findsOneWidget);

        await tester.tap(
          find.byKey(const ValueKey('settings_tunnel_mode_dropdown')),
        );
        await tester.pumpAndSettle();
        await tester.tap(find.text('Local Proxy').last);
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 25));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 25)),
          );
          await tester.pump();
          if (connectModes.length >= 2) {
            final saved = await tester.runAsync(() => storage.load());
            if (saved?.selectedMode == TunnelMode.localProxy) break;
          }
        }
        expect(connectModes, ['tun', 'local_proxy']);
        expect((await storage.load()).selectedMode, TunnelMode.localProxy);

        // Reset to defaults restores System VPN ('tun')
        final resetFinder = find.byKey(
          const ValueKey('reset_default_settings_button'),
        );
        await tester.ensureVisible(resetFinder);
        await tester.pumpAndSettle();
        await tester.tap(resetFinder);
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 25));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 25)),
          );
          await tester.pump();
          if (connectModes.length >= 3) {
            final saved = await tester.runAsync(() => storage.load());
            if (saved?.selectedMode == TunnelMode.tun &&
                find.text('System VPN').evaluate().isNotEmpty) {
              break;
            }
          }
        }
        expect(connectModes, ['tun', 'local_proxy', 'tun']);
        expect((await storage.load()).selectedMode, TunnelMode.tun);
        expect(find.text('System VPN'), findsOneWidget);

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.runAsync(() async {
          client.dispose();
          await server.close(force: true);
        });
      }, _PassthroughHttpOverrides());
    },
  );

  testWidgets(
    'ChoriConnectApp with startInTray defers UI updates until tray restores window',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(960, 720));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      await HttpOverrides.runWithHttpOverrides(() async {
        final server = await tester.runAsync(
          () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
        );
        if (server == null) fail('failed to bind mock server');
        server.idleTimeout = null;
        HttpResponse? sseResp;
        server.listen((req) async {
          if (req.uri.path == '/api/status') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'connected': true,
                  'mode': 'local_proxy',
                  'activeChainId': 'c1',
                  'activeLabel': 'Bridge 1',
                  'platform': 'windows',
                  'isElevated': true,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/geodata/status') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'hasGeoip': true, 'hasGeosite': true}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/geodata/config') {
            await req.drain<void>();
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'hasGeoip': true, 'hasGeosite': true}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/main-config') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'id': 'm1',
                  'protocol': 'vless',
                  'remark': 'PL4 - Cloudflare',
                  'address': 'tonami.exmpl.test',
                  'port': 2087,
                  'rawUri': kDefaultMainConfigUri,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/events') {
            req.response.bufferOutput = false;
            req.response.headers.contentType = ContentType(
              'text',
              'event-stream',
              charset: 'utf-8',
            );
            req.response.write(': ping\n\n');
            await req.response.flush();
            sseResp = req.response;
            return;
          }
          req.response
            ..statusCode = HttpStatus.ok
            ..headers.contentType = ContentType.json
            ..write('{}')
            ..close();
        });

        final storage = MemoryAppStorage(
          const AppStateData(
            bridges: [
              ProxyChainItem(
                index: 1,
                label: 'Bridge 1',
                hop: ConfigNode(
                  id: 'c1',
                  protocol: 'vless',
                  remark: 'DE-Edge',
                  address: '198.51.100.1',
                  port: 443,
                  rawUri: 'vless://x@198.51.100.1:443',
                ),
                hopDelayMs: 90,
                chainDelayMs: 170,
                testedAt: 1,
              ),
            ],
            selectedBridgeId: 'c1',
            selectedMode: TunnelMode.localProxy,
          ),
        );
        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 'tok'),
        );
        final messenger =
            TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
        messenger.setMockMethodCallHandler(DesktopTrayService.channel, (
          call,
        ) async {
          return null;
        });
        addTearDown(
          () => messenger.setMockMethodCallHandler(
            DesktopTrayService.channel,
            null,
          ),
        );

        await tester.pumpWidget(
          ChoriConnectApp(
            clientOverride: client,
            storageOverride: storage,
            isMobileOverride: false,
            startInTray: true,
          ),
        );
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 25));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 25)),
          );
          await tester.pump();
          if (sseResp != null &&
              find.text('Connected').evaluate().isNotEmpty) {
            break;
          }
        }
        expect(sseResp, isNotNull);
        expect(find.text('Connected'), findsOneWidget);

        // Background SSE bandwidth update is deferred while hidden in tray.
        await tester.runAsync(() async {
          sseResp!.write(
            'data: ${jsonEncode({
              'type': 'status',
              'payload': {
                'connected': true,
                'mode': 'local_proxy',
                'activeChainId': 'c1',
                'activeLabel': 'Bridge 1',
                'platform': 'windows',
                'uplinkBytesPerSec': 4096,
                'downlinkBytesPerSec': 3145728,
              },
            })}\n\n',
          );
        });
        for (int i = 0; i < 8; i++) {
          await tester.pump(const Duration(milliseconds: 25));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 25)),
          );
          await tester.pump();
        }
        expect(find.text('3.00 MB/s'), findsNothing);

        // Opening the window from tray flushes deferred updates immediately.
        await tester.runAsync(
          () => messenger.handlePlatformMessage(
            DesktopTrayService.channel.name,
            const StandardMethodCodec().encodeMethodCall(
              const MethodCall('onWindowVisibilityChanged', true),
            ),
            (_) {},
          ),
        );
        await tester.pump();
        expect(find.text('3.00 MB/s'), findsOneWidget);

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.runAsync(() async {
          client.dispose();
          await server.close(force: true);
        });
      }, _PassthroughHttpOverrides());
    },
  );

  testWidgets(
    'All tabs render cleanly without overflow across narrow phone, tablet portrait, and tablet landscape',
    (WidgetTester tester) async {
      addTearDown(() => tester.binding.setSurfaceSize(null));

      const sampleBridge = ProxyChainItem(
        index: 1,
        label: 'Bridge 1',
        hop: ConfigNode(
          id: 'b1',
          protocol: 'vless',
          remark: 'DE-Edge',
          address: '198.51.100.1',
          port: 443,
          rawUri: 'vless://id@198.51.100.1:443#Bridge1',
        ),
        hopDelayMs: 65,
        chainDelayMs: 140,
        speedBytesPerSec: 2 * 1024 * 1024,
        testedAt: 1,
      );

      const sizes = [
        Size(320, 568), // Small phone
        Size(360, 640), // Standard phone
        Size(800, 1280), // Tablet portrait
        Size(1024, 600), // Compact tablet landscape
        Size(1280, 800), // Tablet landscape / desktop
      ];

      for (final size in sizes) {
        await tester.binding.setSurfaceSize(size);

        // 1. ConnectionDeck + ChoriGlassBottomNav (with 1.25x text scaling)
        await tester.pumpWidget(
          MediaQuery(
            data: MediaQueryData(
              size: size,
              textScaler: const TextScaler.linear(1.25),
            ),
            child: MaterialApp(
              theme: ChoriTheme.build(Brightness.dark),
              home: Scaffold(
                extendBody: true,
                bottomNavigationBar: ChoriGlassBottomNav(
                  currentIndex: 1,
                  isConnected: true,
                  isScanning: false,
                  onChanged: (_) {},
                ),
                body: SafeArea(
                  top: false,
                  left: false,
                  right: false,
                  child: ConnectionDeck(
                    status: const EngineStatus(
                      connected: true,
                      mode: TunnelMode.tun,
                      activeChainId: 'b1',
                      activeLabel: 'Bridge 1',
                      downlinkBytesPerSec: 1500000,
                      uplinkBytesPerSec: 250000,
                    ),
                    progress: const ScanProgress(),
                    selectedChain: sampleBridge,
                    selectedMode: TunnelMode.tun,
                    selectedRouteMode: RouteMode.bridge,
                    chains: const [sampleBridge],
                    busyConnecting: false,
                    connectError: '',
                    onModeChanged: (_) {},
                    onRouteModeChanged: (_) {},
                    onToggleConnect: () {},
                    showModePicker: false,
                  ),
                ),
              ),
            ),
          ),
        );
        await tester.pump();
        expect(tester.takeException(), isNull, reason: 'Connect failed at $size');
        expect(
          tester.getSize(find.byKey(const ValueKey('connect_dock'))).width,
          lessThanOrEqualTo(520.0),
          reason: 'Connect dock should stay capped on $size',
        );

        // 2. ChainListPanel (Routes tab)
        await tester.pumpWidget(
          MediaQuery(
            data: MediaQueryData(
              size: size,
              textScaler: const TextScaler.linear(1.25),
            ),
            child: MaterialApp(
              theme: ChoriTheme.build(Brightness.dark),
              home: Scaffold(
                body: ChainListPanel(
                  chains: const [sampleBridge],
                  progress: const ScanProgress(),
                  selectedChain: sampleBridge,
                  activeChainId: 'b1',
                  sortMode: ChainSortMode.fastest,
                  onSortChanged: (_) {},
                  onSelectChain: (_) {},
                  onStartScan: () {},
                  onOpenImport: () {},
                ),
              ),
            ),
          ),
        );
        await tester.pump();
        expect(tester.takeException(), isNull, reason: 'Routes failed at $size');
        if (size.width >= 800) {
          expect(
            tester.getSize(find.byKey(const ValueKey('routes_header'))).width,
            lessThanOrEqualTo(680.0),
            reason: 'Routes header should be centered and capped on tablet $size',
          );
        }

        // 3. SettingsPage
        await tester.pumpWidget(
          MediaQuery(
            data: MediaQueryData(
              size: size,
              textScaler: const TextScaler.linear(1.25),
            ),
            child: MaterialApp(
              theme: ChoriTheme.build(Brightness.dark),
              home: Scaffold(
                body: SettingsPage(
                  settings: const AppSettingsData(),
                  showTunnelMode: true,
                  onModeChanged: (_) {},
                  onOpenRouting: () {},
                  onSave: (_, {immediate = true}) {},
                ),
              ),
            ),
          ),
        );
        await tester.pump();
        expect(
          tester.takeException(),
          isNull,
          reason: 'Settings failed at $size',
        );

        // 4. RoutingPage
        await tester.pumpWidget(
          MediaQuery(
            data: MediaQueryData(
              size: size,
              textScaler: const TextScaler.linear(1.25),
            ),
            child: MaterialApp(
              theme: ChoriTheme.build(Brightness.dark),
              home: Scaffold(
                body: RoutingPage(
                  routing: RoutingConfig.defaultIranDirect(),
                  geoDataConfig: const GeoDataConfig(),
                  geoStatus: const GeoDataStatus(),
                  currentMode: TunnelMode.tun,
                  onRoutingChanged: (_) {},
                  onGeoConfigChanged: (_) {},
                  onUpdateGeoNow: () async {},
                  onFetchProcesses: () async => const [],
                ),
              ),
            ),
          ),
        );
        await tester.pump();
        expect(
          tester.takeException(),
          isNull,
          reason: 'Routing failed at $size',
        );
        if (size.width >= 800) {
          expect(
            tester.getSize(find.byKey(const ValueKey('routing_header'))).width,
            lessThanOrEqualTo(680.0),
            reason: 'Routing header should be centered and capped on tablet $size',
          );
        }
      }
    },
  );

  testWidgets(
    'ConnectionDeck inside IndexedStack horizontally centers hero and dock on tall portrait and tablet sizes',
    (WidgetTester tester) async {
      addTearDown(() => tester.binding.setSurfaceSize(null));

      const sampleBridge = ProxyChainItem(
        index: 1,
        label: 'Fragment 108',
        hop: ConfigNode(
          id: 'b1',
          protocol: 'vless',
          remark: 'PL4 - Cloudflare',
          address: '198.51.100.1',
          port: 443,
          rawUri: 'vless://id@198.51.100.1:443#Bridge1',
        ),
        hopDelayMs: 65,
        chainDelayMs: 140,
        speedBytesPerSec: 2 * 1024 * 1024,
        testedAt: 1,
      );

      for (final size in const [
        Size(1080, 1920),
        Size(800, 1280),
        Size(1280, 800),
      ]) {
        await tester.binding.setSurfaceSize(size);
        await tester.pumpWidget(
          MediaQuery(
            data: MediaQueryData(size: size),
            child: MaterialApp(
              theme: ChoriTheme.build(Brightness.dark),
              home: Scaffold(
                extendBody: true,
                bottomNavigationBar: ChoriGlassBottomNav(
                  currentIndex: 1,
                  isConnected: true,
                  isScanning: false,
                  onChanged: (_) {},
                ),
                body: IndexedStack(
                  index: 1,
                  sizing: StackFit.expand,
                  children: [
                    const SizedBox.shrink(),
                    SafeArea(
                      top: false,
                      left: false,
                      right: false,
                      child: ConnectionDeck(
                        status: const EngineStatus(
                          connected: true,
                          mode: TunnelMode.localProxy,
                          activeChainId: 'b1',
                          activeLabel: 'Fragment 108',
                          downlinkBytesPerSec: 261,
                          uplinkBytesPerSec: 0,
                        ),
                        progress: const ScanProgress(),
                        selectedChain: sampleBridge,
                        selectedMode: TunnelMode.localProxy,
                        selectedRouteMode: RouteMode.auto,
                        chains: const [sampleBridge],
                        busyConnecting: false,
                        connectError: '',
                        onModeChanged: (_) {},
                        onRouteModeChanged: (_) {},
                        onToggleConnect: () {},
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),
        );
        await tester.pump();
        expect(tester.takeException(), isNull, reason: 'Failed at $size');
        expect(
          tester.getSize(find.byKey(const ValueKey('connect_dock'))).width,
          closeTo(520.0, 0.5),
          reason: 'Dock width should be 520px at $size',
        );
        expect(
          tester.getCenter(find.byKey(const ValueKey('connect_dock'))).dx,
          closeTo(size.width / 2, 1.0),
          reason: 'Dock should be centered horizontally at $size',
        );
        expect(
          tester
              .getCenter(find.byKey(const ValueKey('connect_status_title')))
              .dx,
          closeTo(size.width / 2, 1.0),
          reason: 'Hero status title should be centered horizontally at $size',
        );
      }
    },
  );

  testWidgets(
    'Routes page puts count before tab title, relative scanned time per tab, test status above tabs, taller Rescan button, and Bridge menu without Re-test/Clear bridges',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(480, 820));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      final now = DateTime.now();
      final allAt = now.subtract(const Duration(minutes: 1)).millisecondsSinceEpoch;
      final fragAt = now.subtract(const Duration(minutes: 4)).millisecondsSinceEpoch;
      final cdnAt = now.subtract(const Duration(minutes: 9)).millisecondsSinceEpoch;
      final bridgeAt = now.subtract(const Duration(minutes: 15)).millisecondsSinceEpoch;

      const frag = ProxyChainItem(
        index: 1,
        label: 'Fragment 1',
        hop: ConfigNode(
          id: 'frag-tls-1',
          protocol: 'vless',
          remark: 'TLS',
          address: '198.51.100.1',
          port: 443,
          rawUri: 'vless://x@198.51.100.1:443',
        ),
        hopDelayMs: 60,
        chainDelayMs: 60,
        speedBytesPerSec: 3 * 1024 * 1024,
        testedAt: 1,
      );
      const cdn = ProxyChainItem(
        index: 1,
        label: 'Cloudflare 1',
        hop: ConfigNode(
          id: 'cdn-cf-1',
          protocol: 'vless',
          remark: 'CF',
          address: '192.0.2.38',
          port: 2087,
          rawUri: 'vless://x@192.0.2.38:2087',
        ),
        hopDelayMs: 80,
        chainDelayMs: 80,
        speedBytesPerSec: 2 * 1024 * 1024,
        testedAt: 2,
      );
      const bridge = ProxyChainItem(
        index: 1,
        label: 'Bridge 1',
        hop: ConfigNode(
          id: 'hop-1',
          protocol: 'vless',
          remark: 'DE-Edge',
          address: '198.51.100.2',
          port: 443,
          rawUri: 'vless://x@198.51.100.2:443',
        ),
        hopDelayMs: 90,
        chainDelayMs: 140,
        speedBytesPerSec: 1024 * 1024,
        testedAt: 3,
      );

      final calls = <String>[];

      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: ChainListPanel(
              chains: const [bridge],
              cdnItems: const [cdn],
              fragmentItems: const [frag],
              allScannedAt: allAt,
              fragmentScannedAt: fragAt,
              cdnScannedAt: cdnAt,
              bridgeScannedAt: bridgeAt,
              progress: const ScanProgress(),
              selectedChain: bridge,
              activeChainId: '',
              sortMode: ChainSortMode.fastest,
              onSortChanged: (_) {},
              onSelectChain: (_) {},
              onStartScan: () {},
              onRetestBridges: () => calls.add('retest_bridges'),
              onClearBridges: () => calls.add('clear_bridges'),
              onClearAll: () => calls.add('clear_all'),
              onOpenImport: () {},
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      // Scan all button uses compact size matching the method button
      final rescanRect = tester.getRect(find.byKey(const ValueKey('full_scan_button')));
      expect(rescanRect.height, equals(32));

      expect(find.text('Scan all'), findsOneWidget);

      // Each method is one line: its route count, then its name.
      final allTab = find.byKey(const ValueKey('route_filter_all'));
      final fragTab = find.byKey(const ValueKey('route_filter_fragment'));
      expect(
        tester.getTopLeft(find.descendant(of: allTab, matching: find.text('3'))).dx,
        lessThan(
          tester.getTopLeft(find.descendant(of: allTab, matching: find.text('All'))).dx,
        ),
      );
      expect(
        tester.getTopLeft(find.descendant(of: fragTab, matching: find.text('1'))).dx,
        lessThan(
          tester.getTopLeft(find.descendant(of: fragTab, matching: find.text('Fragment'))).dx,
        ),
      );

      // All tab shows Scanned 1 minute ago right-aligned without Fastest label
      expect(find.text('Fastest'), findsNothing);
      final allScannedRect = tester.getRect(find.text('Scanned 1 minute ago'));
      expect(allScannedRect.right, greaterThan(300));

      // Fragment, CDN, and Bridge tabs each show their method split button and relative scanned time
      await tester.tap(fragTab);
      await tester.pumpAndSettle();
      expect(find.text('Scanned 4 minutes ago'), findsOneWidget);
      final fragBtnRect = tester.getRect(find.byKey(const ValueKey('method_scan_button_fragment')));
      expect(fragBtnRect.height, equals(rescanRect.height));
      final fragScannedRect = tester.getRect(find.text('Scanned 4 minutes ago'));
      expect(fragScannedRect.left, greaterThan(fragBtnRect.right));
      expect((fragScannedRect.center.dy - fragBtnRect.center.dy).abs(), lessThan(4.0));

      await tester.tap(find.byKey(const ValueKey('route_filter_cdn')));
      await tester.pumpAndSettle();
      expect(find.text('Scanned 9 minutes ago'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('route_filter_bridge')));
      await tester.pumpAndSettle();
      expect(find.text('Scanned 15 minutes ago'), findsOneWidget);

      // Bridge split button menu offers Re-test and Clear for Bridge
      await tester.tap(find.byKey(const ValueKey('method_scan_menu_bridge')));
      await tester.pumpAndSettle();
      expect(find.text('Re-test'), findsOneWidget);
      expect(find.text('Clear'), findsOneWidget);
      await tester.tap(find.text('Re-test'));
      await tester.pumpAndSettle();
      expect(calls, ['retest_bridges']);

      await tester.tap(find.byKey(const ValueKey('method_scan_menu_bridge')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Clear'));
      await tester.pumpAndSettle();
      expect(calls, ['retest_bridges', 'clear_bridges']);

      // Scan all menu shows all-route actions only and Clear all
      await tester.tap(find.byKey(const ValueKey('routes_more_menu')));
      await tester.pumpAndSettle();
      expect(
        find.descendant(
          of: find.byType(GlassMenu<VoidCallback>),
          matching: find.text('Scan Bridges'),
        ),
        findsNothing,
      );
      expect(find.text('Clear all'), findsOneWidget);
      await tester.tap(find.text('Clear all'));
      await tester.pumpAndSettle();
      expect(calls, ['retest_bridges', 'clear_bridges', 'clear_all']);

      // When scanning, status & progress bar sit ABOVE the filter tabs
      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: ChainListPanel(
              chains: const [bridge],
              progress: const ScanProgress(
                phase: 'real_ping',
                running: true,
                totalUnique: 10,
                tcpChecked: 4,
              ),
              selectedChain: bridge,
              activeChainId: '',
              sortMode: ChainSortMode.fastest,
              onSortChanged: (_) {},
              onSelectChain: (_) {},
              onStartScan: () {},
              onOpenImport: () {},
            ),
          ),
        ),
      );
      await tester.pump();
      final statusRect = tester.getRect(find.byKey(const ValueKey('routes_scan_status')));
      final tabsRect = tester.getRect(find.byKey(const ValueKey('route_filter_all')));
      expect(statusRect.bottom, lessThanOrEqualTo(tabsRect.top));
    },
  );

  testWidgets(
    'ConnectionDeck Route popup matches button width, selects whole cards with white bg, no check/arrow icons, and second menu shows Saved + Scanned sections with scrollbar and plain names',
    (WidgetTester tester) async {
      await tester.binding.setSurfaceSize(const Size(900, 760));
      addTearDown(() => tester.binding.setSurfaceSize(null));

      final now = DateTime.now();
      final cdnScannedAt = now.subtract(const Duration(minutes: 3)).millisecondsSinceEpoch;
      final fragScannedAt = now.subtract(const Duration(minutes: 7)).millisecondsSinceEpoch;
      final bridgeScannedAt = now.millisecondsSinceEpoch;

      const cdn1 = ProxyChainItem(
        index: 1,
        label: 'Cloudflare 1',
        hop: ConfigNode(
          id: 'cdn-cf-1',
          protocol: 'vless',
          remark: 'CF-1',
          address: '192.0.2.38',
          port: 2087,
          rawUri: 'vless://x@192.0.2.38:2087',
        ),
        hopDelayMs: 60,
        chainDelayMs: 60,
        speedBytesPerSec: 3 * 1024 * 1024,
        testedAt: 1,
      );
      const cdn2 = ProxyChainItem(
        index: 2,
        label: 'Fastly 1',
        hop: ConfigNode(
          id: 'cdn-fastly-1',
          protocol: 'vmess',
          remark: 'FS-1',
          address: 'cdn.example.net',
          port: 80,
          rawUri: '',
        ),
        hopDelayMs: 90,
        chainDelayMs: 90,
        speedBytesPerSec: 2 * 1024 * 1024,
        testedAt: 2,
      );
      const frag1 = ProxyChainItem(
        index: 1,
        label: 'Fragment 1',
        hop: ConfigNode(
          id: 'frag-tls-1',
          protocol: 'vless',
          remark: 'SNI Split',
          address: '192.0.2.10',
          port: 443,
          rawUri: '',
        ),
        hopDelayMs: 70,
        chainDelayMs: 70,
        speedBytesPerSec: 4 * 1024 * 1024,
        testedAt: 3,
      );
      const bridge1 = ProxyChainItem(
        index: 1,
        label: 'Bridge 1',
        hop: ConfigNode(
          id: 'b1',
          protocol: 'vless',
          remark: 'DE-Edge',
          address: '198.51.100.5',
          port: 443,
          rawUri: 'vless://x@198.51.100.5:443',
        ),
        hopDelayMs: 85,
        chainDelayMs: 140,
        speedBytesPerSec: 1024 * 1024,
        testedAt: 4,
      );

      ProxyChainItem? pickedCdn;
      ProxyChainItem? pickedFragment;
      ProxyChainItem? pickedBridge;
      RouteMode? openedRoutesFor;
      RouteMode routeMode = RouteMode.auto;

      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: StatefulBuilder(
              builder: (context, setState) {
                return ConnectionDeck(
                  status: const EngineStatus(),
                  progress: const ScanProgress(),
                  selectedChain: bridge1,
                  selectedCdn: cdn1,
                  selectedFragment: frag1,
                  selectedMode: TunnelMode.localProxy,
                  selectedRouteMode: routeMode,
                  effectiveIsCdn: routeMode == RouteMode.cdn,
                  effectiveIsFragment:
                      routeMode == RouteMode.fragment ||
                      routeMode == RouteMode.auto,
                  chains: const [bridge1],
                  cdnItems: const [cdn2],
                  savedCdnItems: const [cdn1],
                  fragmentItems: const [frag1],
                  cdnScannedAt: cdnScannedAt,
                  fragmentScannedAt: fragScannedAt,
                  bridgeScannedAt: bridgeScannedAt,
                  busyConnecting: false,
                  connectError: '',
                  onModeChanged: (_) {},
                  onRouteModeChanged: (m) => setState(() => routeMode = m),
                  onOpenRoutesForMode: (m) => setState(() => openedRoutesFor = m),
                  onSelectCdn: (c) => setState(() {
                    pickedCdn = c;
                    routeMode = RouteMode.cdn;
                  }),
                  onSelectFragment: (f) => setState(() {
                    pickedFragment = f;
                    routeMode = RouteMode.fragment;
                  }),
                  onSelectChain: (b) => setState(() {
                    pickedBridge = b;
                    routeMode = RouteMode.bridge;
                  }),
                  onToggleConnect: () {},
                );
              },
            ),
          ),
        ),
      );

      final routeButtonRect = tester.getRect(
        find.byKey(const ValueKey('route_mode_dropdown')),
      );
      final dockRect = tester.getRect(
        find.byKey(const ValueKey('connect_dock')),
      );
      await tester.tap(find.byKey(const ValueKey('route_mode_dropdown')));
      await tester.pumpAndSettle();

      final menuPanel = find.byKey(const ValueKey('route_mode_menu'));
      expect(menuPanel, findsOneWidget);
      final menuRect = tester.getRect(menuPanel);
      // Automatic width expands beyond button width so Recommended never wraps/clips
      expect(menuRect.width, greaterThanOrEqualTo(routeButtonRect.width));
      // 8px gap between popup menu and bottom dock box (matching dock's 8px internal spacing)
      expect(dockRect.top - menuRect.bottom, closeTo(8.0, 0.5));
      expect(find.byIcon(Icons.check_rounded), findsNothing);

      // Auto row uses GlassMenuRow with bold "Auto", green "Recommended", and Instagram blue verified badge
      final autoRow = find.byKey(const ValueKey('route_mode_option_auto'));
      expect(find.descendant(of: menuPanel, matching: find.byType(GlassMenuRow)), findsNWidgets(kTorSupported ? 8 : 7));
      final autoLabelText = tester.widget<Text>(
        find.descendant(of: autoRow, matching: find.text('Auto')),
      );
      expect(autoLabelText.style?.fontWeight, FontWeight.w700);
      final recommendedText = tester.widget<Text>(
        find.descendant(of: autoRow, matching: find.text('Recommended')),
      );
      expect(recommendedText.style?.color, ChoriPalette.dark.success);
      final verifiedBadgeFinder = find.descendant(
        of: autoRow,
        matching: find.byType(VerifiedCheckFillIcon),
      );
      expect(verifiedBadgeFinder, findsOneWidget);
      expect(
        tester.widget<VerifiedCheckFillIcon>(verifiedBadgeFinder).color,
        const Color(0xFF0095F6),
      );
      expect(
        tester.getTopLeft(verifiedBadgeFinder).dx,
        greaterThan(
          tester.getTopRight(find.descendant(of: autoRow, matching: find.text('Recommended'))).dx,
        ),
      );
      expect(
        find.descendant(of: autoRow, matching: find.text('Fragment 1')),
        findsOneWidget,
      );
      expect(
        tester.getTopLeft(find.descendant(of: autoRow, matching: find.text('Fragment 1'))).dy,
        greaterThan(
          tester.getTopLeft(find.descendant(of: autoRow, matching: find.text('Auto'))).dy,
        ),
      );
      expect(
        find.descendant(of: autoRow, matching: find.byIcon(Icons.chevron_right_rounded)),
        findsNothing,
      );

      // Counts sit on the right of CDN/Fragment/Bridge cards (not Auto), with arrow right to the right of count
      expect(find.descendant(of: menuPanel, matching: find.text('4')), findsNothing);
      expect(find.descendant(of: autoRow, matching: find.text('4')), findsNothing);
      expect(find.descendant(of: menuPanel, matching: find.text('2')), findsOneWidget);
      expect(find.descendant(of: menuPanel, matching: find.text('1')), findsNWidgets(2));
      expect(
        find.descendant(of: menuPanel, matching: find.byIcon(Icons.chevron_right_rounded)),
        findsNWidgets(5),
      );
      final cdnRow = find.byKey(const ValueKey('route_mode_option_cdn'));
      final cdnLabelRect = tester.getRect(
        find.descendant(of: cdnRow, matching: find.text('CDN')),
      );
      final cdnCountRect = tester.getRect(
        find.descendant(of: cdnRow, matching: find.text('2')),
      );
      final cdnArrowRect = tester.getRect(
        find.descendant(of: cdnRow, matching: find.byIcon(Icons.chevron_right_rounded)),
      );
      expect(cdnCountRect.left, greaterThan(cdnLabelRect.right));
      expect(cdnArrowRect.left, greaterThan(cdnCountRect.right));

      // Auto is selected with Settings GlassMenu selection tint
      BoxDecoration? rowBg(Key key) {
        final ink = tester.widget<Ink>(
          find.descendant(of: find.byKey(key), matching: find.byType(Ink)),
        );
        return ink.decoration as BoxDecoration?;
      }
      expect(rowBg(const ValueKey('route_mode_option_auto'))?.color, const Color(0x24FFFFFF));
      expect(rowBg(const ValueKey('route_mode_option_cdn'))?.color, isNull);

      // Tap whole CDN card -> Page 2 slides in without changing active routeMode (stays Auto)
      await tester.tap(cdnRow);
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 110));
      final page1MidRect = tester.getRect(find.byKey(const ValueKey('route_page_modes')));
      final page2MidRect = tester.getRect(find.byKey(const ValueKey('route_page_cdn')));
      final forwardMidMenuRect = tester.getRect(menuPanel);
      expect(page2MidRect.left, closeTo(page1MidRect.right, 0.5));
      await tester.pumpAndSettle();
      final cdnMenuRect = tester.getRect(menuPanel);
      // Submenu minWidth is Page 1 width; if content is wider it expands smoothly without shrinking below Page 1
      expect(cdnMenuRect.width, greaterThanOrEqualTo(menuRect.width));
      expect(forwardMidMenuRect.width, greaterThanOrEqualTo(menuRect.width - 0.5));
      expect(forwardMidMenuRect.width, lessThanOrEqualTo(cdnMenuRect.width + 0.5));
      expect(
        forwardMidMenuRect.height,
        greaterThan(math.min(menuRect.height, cdnMenuRect.height)),
      );
      expect(
        forwardMidMenuRect.height,
        lessThan(math.max(menuRect.height, cdnMenuRect.height)),
      );

      // Method tap only opens submenu; VPN routeMode remains Auto until a real item is selected
      expect(routeMode, RouteMode.auto);
      expect(find.byKey(const ValueKey('route_page_modes')), findsNothing);
      expect(find.byKey(const ValueKey('route_page_cdn')), findsOneWidget);
      expect(find.byKey(const ValueKey('route_submenu_back_button')), findsOneWidget);
      expect(find.byKey(const ValueKey('route_submenu_open_routes_button')), findsOneWidget);
      expect(find.descendant(of: menuPanel, matching: find.text('CDNs')), findsOneWidget);
      expect(find.byIcon(Icons.arrow_back_rounded), findsOneWidget);
      expect(find.byIcon(Icons.open_in_new_rounded), findsOneWidget);
      expect(find.byIcon(Icons.check_rounded), findsNothing);
      expect(dockRect.top - tester.getRect(menuPanel).bottom, closeTo(8.0, 0.5));

      // Header has separate circular back button (glassy), plural title, and transparent circular external-link button
      final backMat = tester.widget<Material>(
        find.ancestor(
          of: find.byKey(const ValueKey('route_submenu_back_button')),
          matching: find.byType(Material),
        ).first,
      );
      expect(backMat.shape, isA<CircleBorder>());
      final openRoutesMat = tester.widget<Material>(
        find.ancestor(
          of: find.byKey(const ValueKey('route_submenu_open_routes_button')),
          matching: find.byType(Material),
        ).first,
      );
      expect(openRoutesMat.shape, isA<CircleBorder>());
      expect(
        tester.getTopRight(find.byKey(const ValueKey('route_submenu_back_button'))).dx,
        lessThan(tester.getTopLeft(find.descendant(of: menuPanel, matching: find.text('CDNs'))).dx),
      );
      expect(
        tester.getTopLeft(find.byKey(const ValueKey('route_submenu_open_routes_button'))).dx,
        greaterThan(tester.getTopRight(find.descendant(of: menuPanel, matching: find.text('CDNs'))).dx),
      );

      // Single explicit Scrollbar (desktop implicit Scrollable scrollbar disabled),
      // Saved & Scanned section headers using RouteSectionLabel, plain names + speed subtitle
      final scrollbarFinder = find.descendant(
        of: menuPanel,
        matching: find.byType(Scrollbar),
      );
      expect(scrollbarFinder, findsOneWidget);
      final scrollbar = tester.widget<Scrollbar>(scrollbarFinder);
      expect(scrollbar.thumbVisibility, isTrue);
      expect(
        find.descendant(of: menuPanel, matching: find.bySubtype<RawScrollbar>()),
        findsOneWidget,
      );
      await tester.drag(
        find.descendant(
          of: menuPanel,
          matching: find.byType(SingleChildScrollView),
        ),
        const Offset(0, -20),
      );
      await tester.pump(const Duration(milliseconds: 50));
      expect(scrollbarFinder, findsOneWidget);
      expect(
        find.descendant(of: menuPanel, matching: find.bySubtype<RawScrollbar>()),
        findsOneWidget,
      );
      expect(
        find.descendant(of: menuPanel, matching: find.byType(RouteSectionLabel)),
        findsNWidgets(2),
      );
      expect(find.descendant(of: menuPanel, matching: find.text('Saved')), findsOneWidget);
      expect(
        find.descendant(of: menuPanel, matching: find.text('Scanned 3 minutes ago')),
        findsOneWidget,
      );
      // Since active route is still Auto, neither CDN row shows active selection tint yet
      expect(rowBg(const ValueKey('route_submenu_item_cdn-cf-1'))?.color, isNull);
      expect(rowBg(const ValueKey('route_submenu_item_cdn-fastly-1'))?.color, isNull);
      expect(find.descendant(of: menuPanel, matching: find.text('192.0.2.38')), findsOneWidget);
      expect(find.descendant(of: menuPanel, matching: find.textContaining('3.00 MB/s')), findsOneWidget);
      expect(find.descendant(of: menuPanel, matching: find.text('cdn.example.net')), findsOneWidget);
      expect(find.descendant(of: menuPanel, matching: find.textContaining('2.00 MB/s')), findsOneWidget);
      expect(
        tester.getTopLeft(find.descendant(of: menuPanel, matching: find.textContaining('3.00 MB/s'))).dy,
        greaterThan(
          tester.getTopLeft(find.descendant(of: menuPanel, matching: find.text('192.0.2.38'))).dy,
        ),
      );
      expect(find.descendant(of: menuPanel, matching: find.textContaining('ms')), findsNothing);
      expect(find.descendant(of: menuPanel, matching: find.text('Cloudflare 1')), findsNothing);

      // Tap back button -> Page 1 pushes Page 2 back in lockstep and Auto remains selected
      await tester.tap(find.byKey(const ValueKey('route_submenu_back_button')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 110));
      final backMidMenuRect = tester.getRect(menuPanel);
      expect(
        tester.getRect(find.byKey(const ValueKey('route_page_cdn'))).left,
        closeTo(
          tester.getRect(find.byKey(const ValueKey('route_page_modes'))).right,
          0.5,
        ),
      );
      expect(
        backMidMenuRect.height,
        greaterThan(math.min(menuRect.height, cdnMenuRect.height)),
      );
      expect(
        backMidMenuRect.height,
        lessThan(math.max(menuRect.height, cdnMenuRect.height)),
      );
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('route_page_modes')), findsOneWidget);
      expect(find.byKey(const ValueKey('route_page_cdn')), findsNothing);
      expect(rowBg(const ValueKey('route_mode_option_auto'))?.color, const Color(0x24FFFFFF));
      expect(rowBg(const ValueKey('route_mode_option_cdn'))?.color, isNull);

      // Tap Bridge card (narrower submenu content) -> inherits Page 1 width with zero width jump mid-slide or settled
      await tester.tap(find.byKey(const ValueKey('route_mode_option_bridge')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 110));
      expect(tester.getRect(menuPanel).width, closeTo(menuRect.width, 0.5));
      await tester.pumpAndSettle();
      expect(find.descendant(of: menuPanel, matching: find.text('Bridges')), findsOneWidget);
      expect(tester.getRect(menuPanel).width, closeTo(menuRect.width, 0.5));
      await tester.tap(find.byKey(const ValueKey('route_submenu_back_button')));
      await tester.pumpAndSettle();

      // Tap Fragment card -> slides to Fragments page without changing routeMode; picking Fragment 1 switches routeMode
      await tester.tap(find.byKey(const ValueKey('route_mode_option_fragment')));
      await tester.pumpAndSettle();
      expect(routeMode, RouteMode.auto);
      expect(find.descendant(of: menuPanel, matching: find.text('Fragments')), findsOneWidget);
      expect(
        find.descendant(of: menuPanel, matching: find.text('Scanned 7 minutes ago')),
        findsOneWidget,
      );
      expect(
        find.descendant(of: menuPanel, matching: find.text('Fragment 1')),
        findsOneWidget,
      );
      expect(
        find.descendant(of: menuPanel, matching: find.textContaining('4.00 MB/s')),
        findsOneWidget,
      );
      expect(
        find.descendant(of: menuPanel, matching: find.text('SNI Split')),
        findsNothing,
      );
      await tester.tap(
        find.descendant(of: menuPanel, matching: find.text('Fragment 1')),
      );
      await tester.pumpAndSettle();

      expect(pickedFragment?.hop.id, 'frag-tls-1');
      expect(pickedCdn, isNull);
      expect(pickedBridge, isNull);
      expect(routeMode, RouteMode.fragment);
      expect(find.byKey(const ValueKey('route_mode_menu')), findsNothing);

      // Reopen Route popup, open Fragments -> Fragment 1 is now highlighted, external link opens Routes for Fragment
      await tester.tap(find.byKey(const ValueKey('route_mode_dropdown')));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('route_mode_option_fragment')));
      await tester.pumpAndSettle();
      expect(rowBg(const ValueKey('route_submenu_item_frag-tls-1'))?.color, const Color(0x24FFFFFF));
      await tester.tap(find.byKey(const ValueKey('route_submenu_open_routes_button')));
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('route_mode_menu')), findsNothing);
      expect(openedRoutesFor, RouteMode.fragment);
    },
  );

  testWidgets(
    'HomeScreen centers app UI within 860px max height on tall screens while preserving full-height phone layout',
    (WidgetTester tester) async {
      await HttpOverrides.runWithHttpOverrides(() async {
        final server = await tester.runAsync(
          () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
        );
        server!;
        server.listen((req) async {
          if (req.uri.path == '/api/status') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(jsonEncode({'connected': false, 'platform': 'windows'}))
              ..close();
            return;
          }
          if (req.uri.path == '/api/main-config') {
            req.response
              ..statusCode = HttpStatus.ok
              ..headers.contentType = ContentType.json
              ..write(
                jsonEncode({
                  'id': 'm1',
                  'protocol': 'vless',
                  'remark': 'PL4 - Cloudflare',
                  'address': 'tonami.exmpl.test',
                  'port': 2087,
                  'rawUri': kDefaultMainConfigUri,
                }),
              )
              ..close();
            return;
          }
          if (req.uri.path == '/api/events') {
            req.response.headers.set('Content-Type', 'text/event-stream');
            req.response.write(': ping\n\n');
            await req.response.flush();
            await req.response.close();
            return;
          }
          req.response
            ..statusCode = HttpStatus.ok
            ..headers.contentType = ContentType.json
            ..write(jsonEncode({'ok': true}))
            ..close();
        });

        final client = CoreClient(
          DaemonEndpoint(port: server.port, token: 'tok'),
        );
        final storage = MemoryAppStorage();

        addTearDown(() async {
          tester.binding.setSurfaceSize(null);
          client.dispose();
          await tester.runAsync(() => server.close(force: true));
        });

        await tester.binding.setSurfaceSize(const Size(1080, 1920));
        await tester.pumpWidget(
          ChoriConnectApp(clientOverride: client, storageOverride: storage),
        );
        for (int i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 25)),
          );
          await tester.pump();
          if (find.byKey(const ValueKey('nav_connect')).evaluate().isNotEmpty) {
            break;
          }
        }
        expect(find.byKey(const ValueKey('nav_connect')), findsOneWidget);

        // Tall portrait screen (1080x1920): whole stage centered at 860px max height.
        final scaffoldRectPortrait = tester.getRect(find.byType(Scaffold));
        expect(scaffoldRectPortrait.height, closeTo(860.0, 0.5));
        expect(scaffoldRectPortrait.top, closeTo((1920.0 - 860.0) / 2, 1.0));
        expect(scaffoldRectPortrait.bottom, closeTo((1920.0 + 860.0) / 2, 1.0));

        final navRectPortrait = tester.getRect(
          find.byType(ChoriGlassBottomNav),
        );
        expect(navRectPortrait.bottom, closeTo(scaffoldRectPortrait.bottom, 0.5));
        expect(navRectPortrait.center.dx, closeTo(540.0, 1.0));
        expect(
          tester.getCenter(find.byKey(const ValueKey('connect_dock'))).dx,
          closeTo(540.0, 1.0),
        );
        expect(
          tester
              .getCenter(find.byKey(const ValueKey('connect_status_title')))
              .dx,
          closeTo(540.0, 1.0),
        );

        final navPillRect = tester.getRect(
          find.descendant(
            of: find.byType(ChoriGlassBottomNav),
            matching: find.byType(Glass),
          ).first,
        );
        expect(navPillRect.width, closeTo(kChoriContentMaxWidth, 0.5));
        expect(
          tester.getSize(find.byKey(const ValueKey('connect_dock'))).width,
          closeTo(kChoriContentMaxWidth, 0.5),
        );

        // Switch across tabs inside centered stage and verify matching 520px width.
        await tester.tap(find.byKey(const ValueKey('nav_scan')));
        await tester.pumpAndSettle();
        expect(tester.takeException(), isNull);
        expect(
          tester.getSize(find.byKey(const ValueKey('routes_header'))).width,
          closeTo(kChoriContentMaxWidth, 0.5),
        );
        await tester.tap(find.byKey(const ValueKey('nav_settings')));
        await tester.pumpAndSettle();
        expect(tester.takeException(), isNull);
        expect(
          tester.getSize(find.byKey(const ValueKey('settings_content'))).width,
          closeTo(kChoriContentMaxWidth, 0.5),
        );
        await tester.tap(find.byKey(const ValueKey('nav_connect')));
        await tester.pumpAndSettle();
        expect(tester.takeException(), isNull);

        // Landscape fullscreen desktop (1920x1080): centered within 860px height.
        await tester.binding.setSurfaceSize(const Size(1920, 1080));
        await tester.pumpAndSettle();
        final scaffoldRectLandscape = tester.getRect(find.byType(Scaffold));
        expect(scaffoldRectLandscape.height, closeTo(860.0, 0.5));
        expect(scaffoldRectLandscape.top, closeTo(110.0, 1.0));
        expect(
          tester.getRect(find.byType(ChoriGlassBottomNav)).bottom,
          closeTo(970.0, 1.0),
        );
        expect(
          tester.getCenter(find.byKey(const ValueKey('connect_dock'))).dx,
          closeTo(960.0, 1.0),
        );

        // Phone with system bars (412x915 logical dp, 40dp top + 24dp bottom -> usable height 851 <= 860): sits edge-to-edge.
        final double dpr = tester.view.devicePixelRatio;
        tester.view.padding = FakeViewPadding(
          top: 40 * dpr,
          bottom: 24 * dpr,
        );
        addTearDown(tester.view.resetPadding);
        await tester.binding.setSurfaceSize(const Size(412, 915));
        await tester.pumpAndSettle();
        expect(
          tester.getRect(find.byType(ChoriGlassBottomNav)).bottom,
          closeTo(915.0, 0.5),
        );

        await tester.pumpWidget(const SizedBox.shrink());
        await tester.pump(const Duration(seconds: 20));
        await tester.runAsync(() async {
          client.dispose();
          await server.close(force: true);
        });
      }, _PassthroughHttpOverrides());
    },
  );
}

class _PassthroughHttpOverrides extends HttpOverrides {}
