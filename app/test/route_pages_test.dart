import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:chori_connect/models/models.dart';
import 'package:chori_connect/theme/app_theme.dart';
import 'package:chori_connect/widgets/chain_list_panel.dart';
import 'package:chori_connect/widgets/country_flag.dart';
import 'package:chori_connect/widgets/glass.dart';

final int _now = DateTime.now().millisecondsSinceEpoch;

ProxyChainItem _route(
  String id,
  String label,
  String address, {
  String protocol = 'vless',
  String network = 'ws',
  String remark = '',
  String country = '',
  bool cloudflare = false,
  Map<String, dynamic> rawJson = const {},
}) => ProxyChainItem(
  index: 1,
  label: label,
  country: country,
  cloudflare: cloudflare,
  hop: ConfigNode(
    id: id,
    protocol: protocol,
    network: network,
    remark: remark,
    address: address,
    port: 443,
    rawUri: '',
    rawJson: rawJson,
  ),
  hopDelayMs: 90,
  chainDelayMs: 90,
  speedBytesPerSec: 700 * 1024,
  testedAt: _now,
);

/// The name and the second line of the one route each page has.
final _expected = {
  'fragment': ('Fragment 105', '104.18.139.67 · TLS 48B'),
  'cdn': ('Cloudflare 1', '192.0.2.38 · VLESS WS'),
  'bridge': ('Bridge 11', '198.51.100.7 · Shadowsocks TCP'),
  'warp': ('WARP HTTP/2', '162.159.198.218 · MASQUE TCP'),
  'psiphon': ('Psiphon', 'Through a CDN'),
  'vpnGate': ('vpn395594089', '203.0.113.5 · OpenVPN UDP'),
  if (kTorSupported) 'tor': ('Tor direct', '203.0.113.8'),
};
const _countries = {
  'fragment': 'US',
  'cdn': 'CA',
  'bridge': 'GB',
  'warp': 'US',
  'vpnGate': 'BY',
  'tor': 'FR',
};


Widget _panel({required bool scanned, List<String>? calls, bool busy = false}) => MaterialApp(
  theme: ChoriTheme.build(Brightness.dark),
  home: Scaffold(
    body: ChainListPanel(
      chains: [
        if (scanned)
          _route(
            'hop-11',
            'Bridge 11',
            '198.51.100.7',
            protocol: 'shadowsocks',
            network: 'tcp',
            remark: '\u{1F1EC}\u{1F1E7} Join the channel',
          ),
      ],
      cdnItems: [
        if (scanned)
          _route('cdn-cf-1', 'Cloudflare 1', '192.0.2.38', country: 'CA'),
      ],
      fragmentItems: [
        if (scanned)
          _route(
            'frag-tls-record-48',
            'Fragment 105',
            '104.18.139.67',
            country: 'US',
            cloudflare: true,
            rawJson: const {
              'fragment': {'layer': 'tls', 'tlsMode': 'record_48'},
            },
          ),
      ],
      warpTests: !scanned
          ? const WarpTests()
          : WarpTests(
              results: {
                'h2': WarpResult(
                  endpoint: '162.159.198.218:443',
                  country: 'US',
                  speedBytesPerSec: 1335102,
                  testedAt: _now,
                ),
              },
            ),
      psiphonTest: !scanned
          ? const PsiphonTest()
          : PsiphonTest(
              protocol: 'FRONTED-MEEK-OSSH',
              speedBytesPerSec: 23022,
              testedAt: _now,
            ),
      vpnGateTests: !scanned
          ? const VpnGateTests()
          : VpnGateTests(
              working: [
                ProxyChainItem.vpnGateRoute(
                  const [
                    VpnGateRelay(
                      host: 'vpn395594089.opengw.net',
                      ip: '203.0.113.5',
                      method: 'openvpn-udp',
                      country: 'BY',
                    ),
                  ],
                  speedBytesPerSec: 90000,
                  testedAt: _now,
                ),
              ],
              testedAt: _now,
            ),
      torResult: !scanned
          ? null
          : ProxyChainItem.torResult({
              'method': 'direct',
              'speedBytesPerSec': 1338376,
              'testedAt': _now,
              'circuits': [
                {
                  'id': '5',
                  'attached': true,
                  'relays': [
                    {'ip': '203.0.113.8', 'country': 'FR'},
                    {'ip': '203.0.113.9', 'country': 'US'},
                    {'ip': '203.0.113.10', 'country': 'DE'},
                  ],
                },
              ],
            }),
      progress: ScanProgress(running: busy),
      selectedChain: null,
      selectedRouteMode: RouteMode.auto,
      activeChainId: '',
      sortMode: ChainSortMode.fastest,
      onSortChanged: (_) {},
      onSelectChain: (c) => calls?.add('Select ${c.label}'),
      onToggleSaveChain: (c) => calls?.add('Save ${c.label}'),
      onToggleSaveCdn: (c) => calls?.add('Save ${c.label}'),
      onToggleSaveFragment: (c) => calls?.add('Save ${c.label}'),
      onStartScan: () => calls?.add('Scan Bridges'),
      onStartCdnScan: () => calls?.add('Scan CDN'),
      onStartFragmentScan: () => calls?.add('Scan Fragment'),
      onTestWarp: () => calls?.add('Scan WARP'),
      onTestPsiphon: () => calls?.add('Scan Psiphon'),
      onTestVpnGate: () => calls?.add('Scan VPN Gate'),
      onScanTor: () => calls?.add('Scan Tor'),
      onRetestCdn: () => calls?.add('Re-test CDN'),
      onRetestFragment: () => calls?.add('Re-test Fragment'),
      onRetestBridges: () => calls?.add('Re-test Bridge'),
      onRetestWarp: () => calls?.add('Re-test WARP'),
      onRetestPsiphon: () => calls?.add('Re-test Psiphon'),
      onRetestVpnGate: () => calls?.add('Re-test VPN Gate'),
      onRetestTor: () => calls?.add('Re-test Tor'),
      onRetestAll: () => calls?.add('Re-test all'),
      onTestDirectSpeed: () => calls?.add('Re-test internet speed'),
      onClearCdn: () => calls?.add('Clear CDN'),
      onClearFragment: () => calls?.add('Clear Fragment'),
      onClearBridges: () => calls?.add('Clear Bridge'),
      onClearWarp: () => calls?.add('Clear WARP'),
      onClearPsiphon: () => calls?.add('Clear Psiphon'),
      onClearVpnGate: () => calls?.add('Clear VPN Gate'),
      onClearTor: () => calls?.add('Clear Tor'),
      onShareItem: (c) => calls?.add('Share ${c.label}'),
      onRetestItem: (c) => calls?.add('Re-test ${c.label}'),
      onRemoveItem: (c) => calls?.add('Remove ${c.label}'),
      onClearAll: () => calls?.add('Clear all'),
      onOpenImport: () {},
    ),
  ),
);

void main() {
  Finder rows() => find.byWidgetPredicate(
    (w) => w.key is ValueKey<String> && '${w.key}'.contains('route_row_'),
  );

  testWidgets('Every route page has the same layout and wording', (
    tester,
  ) async {
    await tester.binding.setSurfaceSize(const Size(420, 900));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await tester.pumpWidget(_panel(scanned: true));

    Set<double>? speedEdges;
    List<String?>? allMenu;
    for (final page in ['all', ..._expected.keys]) {
      await tester.tap(find.byKey(ValueKey('route_filter_$page')));
      await tester.pumpAndSettle();

      expect(find.text('Fastest'), findsNothing, reason: page);
      expect(find.text('In order found'), findsNothing, reason: page);
      expect(find.text('Scanned just now'), findsOneWidget, reason: page);
      expect(find.textContaining('Tested'), findsNothing, reason: page);
      if (page == 'all') {
        expect(find.byKey(const ValueKey('method_scan_button_all')), findsNothing);
      } else {
        expect(
          find.byKey(ValueKey('method_scan_button_$page')),
          findsOneWidget,
          reason: page,
        );
        expect(
          find.byKey(ValueKey('method_scan_menu_$page')),
          findsOneWidget,
          reason: page,
        );
      }

      final edges = <double>{};
      for (final MapEntry(:key, value: (name, server)) in _expected.entries) {
        if (page != 'all' && page != key) continue;
        final row = find.ancestor(of: find.text(name), matching: rows());
        final title = find.descendant(of: row, matching: find.text(name));
        final line = find.descendant(of: row, matching: find.byType(FlagText));
        final info = tester.widget<FlagText>(line);
        expect(info.text, server, reason: '$page $key');
        expect(info.country, _countries[key] ?? '', reason: '$page $key');
        expect(info.path, key == 'tor' ? ['FR', 'US', 'DE'] : isEmpty);
        expect(
          info.cloudflare,
          ['fragment', 'warp'].contains(key),
          reason: '$page $key',
        );
        expect(
          tester.getTopLeft(line).dy,
          greaterThan(tester.getTopLeft(title).dy),
        );
        expect(tester.getSize(row).height, tester.getSize(rows().first).height);
        // Their own scan covers the only route of these two.
        expect(
          find.descendant(
            of: row,
            matching: find.byTooltip('Options for $name'),
          ),
          ['psiphon', 'tor'].contains(key) ? findsNothing : findsOneWidget,
          reason: '$page $key',
        );
        edges.add(
          tester
              .getTopRight(
                find.descendant(of: row, matching: find.textContaining('B/s')),
              )
              .dx,
        );
      }
      speedEdges ??= edges;
      expect(edges, speedEdges, reason: page);
      expect(edges, hasLength(1), reason: page);

      await tester.tap(find.byKey(const ValueKey('routes_more_menu')));
      await tester.pumpAndSettle();
      final labels = [
        for (final row in tester.widgetList<GlassMenuRow>(
          find.byType(GlassMenuRow),
        ))
          row.label,
      ];
      allMenu ??= labels;
      expect(labels, allMenu, reason: page);
      expect(labels, ['Re-test all', 'Re-test internet speed', 'Clear all']);
      await tester.tapAt(const Offset(10, 890));
      await tester.pumpAndSettle();

      if (page != 'all') {
        await tester.tap(find.byKey(ValueKey('method_scan_menu_$page')));
        await tester.pumpAndSettle();
        final methodLabels = [
          for (final row in tester.widgetList<GlassMenuRow>(
            find.byType(GlassMenuRow),
          ))
            row.label,
        ];
        expect(methodLabels, ['Re-test', 'Clear'], reason: page);
        await tester.tapAt(const Offset(10, 890));
        await tester.pumpAndSettle();
      }
    }
    expect(tester.takeException(), isNull);
  });

  testWidgets('The row menu acts on its route', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 900));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final calls = <String>[];
    await tester.pumpWidget(_panel(scanned: true, calls: calls));
    List<String> menu() => [
      for (final row in tester.widgetList<GlassMenuRow>(
        find.byType(GlassMenuRow),
      ))
        row.label,
    ];
    const all = ['Re-test', 'Save', 'Share', 'Remove'];
    for (final (id, name, actions) in [
      ('hop-11', 'Bridge 11', all),
      ('cdn-cf-1', 'Cloudflare 1', all),
      ('frag-tls-record-48', 'Fragment 105', all),
      ('managed-warp_h2', 'WARP HTTP/2', ['Re-test']),
      (
        'managed-vpngate_vpn395594089.opengw.net/openvpn-udp',
        'vpn395594089',
        ['Re-test', 'Remove'],
      ),
    ]) {
      for (final action in actions) {
        await tester.tap(find.byKey(ValueKey('route_menu_$id')));
        await tester.pumpAndSettle();
        expect(menu(), actions, reason: name);
        await tester.tap(find.text(action));
        await tester.pumpAndSettle();
        expect(calls.last, '$action $name');
      }
    }
    // None of them connected.
    expect(calls, hasLength(15));

    // A scan has to end first.
    await tester.pumpWidget(_panel(scanned: true, calls: calls, busy: true));
    await tester.tap(find.byKey(const ValueKey('route_menu_hop-11')));
    await tester.pump(const Duration(seconds: 1));
    expect(
      {
        for (final row in tester.widgetList<GlassMenuRow>(
          find.byType(GlassMenuRow),
        ))
          row.label: row.enabled,
      },
      {'Re-test': false, 'Save': true, 'Share': true, 'Remove': false},
    );
  });

  testWidgets('A page without routes offers its scan', (tester) async {
    await tester.binding.setSurfaceSize(const Size(420, 900));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await tester.pumpWidget(_panel(scanned: false));
    for (final MapEntry(key: page, value: (what, button)) in {
      'all': ('No routes yet', 'Scan all'),
      'fragment': ('No Fragment routes yet', 'Scan Fragment'),
      'cdn': ('No CDN routes yet', 'Scan CDN'),
      'bridge': ('No Bridge routes yet', 'Scan Bridges'),
      'vpnGate': ('No VPN Gate routes yet', 'Scan VPN Gate'),
      if (kTorSupported) 'tor': ('No Tor routes yet', 'Scan Tor'),
    }.entries) {
      await tester.tap(find.byKey(ValueKey('route_filter_$page')));
      await tester.pumpAndSettle();
      expect(find.text(what), findsOneWidget, reason: page);
      expect(
        find.descendant(
          of: find.byKey(ValueKey('empty_scan_$page')),
          matching: find.text(button),
        ),
        findsOneWidget,
        reason: page,
      );
    }
    // Their routes are known before any scan.
    for (final (page, count) in [('warp', 3), ('psiphon', 1)]) {
      await tester.tap(find.byKey(ValueKey('route_filter_$page')));
      await tester.pumpAndSettle();
      expect(find.text('Not scanned yet'), findsOneWidget, reason: page);
      expect(rows(), findsNWidgets(count), reason: page);
    }
    expect(tester.takeException(), isNull);
  });

  testWidgets('Only the button that started the scan shows Stop', (
    tester,
  ) async {
    await tester.binding.setSurfaceSize(const Size(420, 900));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final stops = <String>[];

    Widget build({bool fullScan = false, bool bridgeScan = false}) =>
        MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          home: Scaffold(
            body: ChainListPanel(
              chains: [
                _route('hop-11', 'Bridge 11', '198.51.100.7'),
              ],
              cdnItems: [
                _route('cdn-cf-1', 'Cloudflare 1', '192.0.2.38'),
              ],
              progress: ScanProgress(running: bridgeScan),
              isFullScanning: fullScan,
              selectedChain: null,
              activeChainId: '',
              sortMode: ChainSortMode.fastest,
              onSortChanged: (_) {},
              onSelectChain: (_) {},
              onStartScan: () {},
              onStartCdnScan: () {},
              onStartFullScan: () {},
              onStopScan: () => stops.add('bridge'),
              onStopCdnScan: () => stops.add('cdn'),
              onOpenImport: () {},
            ),
          ),
        );

    // Bridge scan started alone: Bridge button shows Stop; Scan all & CDN are disabled.
    await tester.pumpWidget(build(bridgeScan: true));
    await tester.tap(find.byKey(const ValueKey('route_filter_bridge')));
    await tester.pump();
    expect(find.byKey(const ValueKey('method_scan_stop_bridge')), findsOneWidget);
    expect(find.byKey(const ValueKey('full_scan_stop_button')), findsNothing);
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
    await tester.tap(find.byKey(const ValueKey('method_scan_stop_bridge')));
    expect(stops, ['bridge']);

    await tester.tap(find.byKey(const ValueKey('route_filter_cdn')));
    await tester.pump();
    expect(find.byKey(const ValueKey('method_scan_stop_cdn')), findsNothing);
    expect(
      tester
          .widget<InkWell>(find.byKey(const ValueKey('method_scan_button_cdn')))
          .onTap,
      isNull,
    );
    expect(
      tester
          .widget<InkWell>(find.byKey(const ValueKey('method_scan_menu_cdn')))
          .onTap,
      isNull,
    );

    // Full scan started: Scan all shows Stop; method buttons & arrows are disabled.
    await tester.pumpWidget(build(fullScan: true));
    await tester.pump();
    expect(find.byKey(const ValueKey('full_scan_stop_button')), findsOneWidget);
    expect(find.byKey(const ValueKey('method_scan_stop_cdn')), findsNothing);
    expect(
      tester
          .widget<InkWell>(find.byKey(const ValueKey('method_scan_button_cdn')))
          .onTap,
      isNull,
    );
    expect(
      tester
          .widget<InkWell>(find.byKey(const ValueKey('method_scan_menu_cdn')))
          .onTap,
      isNull,
    );
  });
}
