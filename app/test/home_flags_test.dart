import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:chori_connect/models/models.dart';
import 'package:chori_connect/theme/app_theme.dart';
import 'package:chori_connect/widgets/connection_deck.dart';
import 'package:chori_connect/widgets/country_flag.dart';
import 'package:chori_connect/widgets/route_icons.dart';

void main() {
  // Without its font a flag is twice as wide as on a real screen.
  setUpAll(
    () => (FontLoader('TorCountryFlags')
          ..addFont(rootBundle.load('assets/TwemojiCountryFlags.ttf')))
        .load(),
  );

  /// The flags of the three boxes: this device, the route and the server.
  Future<List<String>> flags(
    WidgetTester tester, {
    RouteMode mode = RouteMode.bridge,
    ProxyChainItem? chain,
    ProxyChainItem? fragment,
    EngineStatus status = const EngineStatus(),
    WarpTests warpTests = const WarpTests(),
    String variant = '',
    String config = kDefaultMainConfigUri,
    String home = 'IR',
    String customExit = '',
  }) async {
    await tester.binding.setSurfaceSize(const Size(420, 620));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await tester.pumpWidget(
      MaterialApp(
        theme: ChoriTheme.build(Brightness.dark),
        home: Scaffold(
          body: ConnectionDeck(
            status: status,
            progress: const ScanProgress(),
            selectedChain: chain,
            selectedFragment: fragment,
            effectiveIsFragment: fragment != null,
            fragmentItems: [?fragment],
            selectedMode: TunnelMode.localProxy,
            selectedRouteMode: mode,
            warpTests: warpTests,
            selectedWarpVariant: variant,
            chains: const [],
            mainConfigUri: config,
            homeCountry: home,
            customExit: Place(country: customExit),
            busyConnecting: false,
            connectError: '',
            onModeChanged: (_) {},
            onToggleConnect: () {},
          ),
        ),
      ),
    );
    await tester.pump(const Duration(milliseconds: 100));
    expect(tester.takeException(), isNull);
    return [
      for (final f in tester.widgetList<CountryFlag>(find.byType(CountryFlag)))
        f.country,
    ];
  }

  const bridge = ProxyChainItem(
    index: 1,
    label: 'Bridge 1',
    country: 'NL',
    hop: ConfigNode(
      id: 'hop-1',
      protocol: 'vless',
      remark: '',
      address: '192.0.2.9',
      port: 443,
      rawUri: '',
    ),
    hopDelayMs: 1,
    chainDelayMs: 1,
    testedAt: 1,
  );
  const custom = 'vless://id@192.0.2.1:443#Mine';

  testWidgets('Each homepage box has the flag of its place', (tester) async {
    expect(await flags(tester, chain: bridge), ['IR', 'NL', 'PL']);
    expect(
      await flags(tester, chain: bridge, config: custom, customExit: 'FR'),
      ['IR', 'NL', 'FR'],
    );
    // Fragment always ends at the built-in server.
    expect(
      await flags(
        tester,
        mode: RouteMode.fragment,
        config: custom,
        customExit: 'FR',
        fragment: ProxyChainItem(
          index: 1,
          label: 'Fragment 105',
          country: 'US',
          hop: ConfigNode.fromJson({
            ...bridge.hop.toJson(),
            'id': 'frag-tls-1',
          }),
          hopDelayMs: 1,
          chainDelayMs: 1,
          testedAt: 1,
        ),
      ),
      ['IR', 'US', 'PL'],
    );
  });

  testWidgets('The flag is on the bottom right corner of the box', (
    tester,
  ) async {
    await flags(tester, chain: bridge);
    final flag = tester.getRect(find.byType(CountryFlag).last);
    final icon = tester.getRect(
      find.byKey(const ValueKey('server_internet_icon')),
    );
    expect(flag.right, greaterThan(icon.right));
    expect(flag.bottom, greaterThan(icon.bottom));
    expect(flag.left, greaterThan(icon.center.dx));
    expect(flag.top, greaterThan(icon.center.dy));
  });

  testWidgets('Only a route over Cloudflare has its logo, left of the flag', (
    tester,
  ) async {
    await flags(tester, chain: bridge);
    expect(find.byType(CloudflareLogo), findsNothing);

    await flags(
      tester,
      chain: bridge.withPlace(const Place(country: 'AM', cloudflare: true)),
    );
    final logo = tester.getRect(find.byType(CloudflareLogo));
    final flag = tester.getRect(find.byType(CountryFlag).at(1));
    final icon = tester.getRect(find.byKey(const ValueKey('route_method_icon')));
    expect(logo.right, lessThan(flag.left));
    expect(logo.center.dy, closeTo(flag.center.dy, 1));
    expect(logo.top, greaterThan(icon.bottom - 1));
    expect(flag.right, greaterThan(icon.right));
  });

  testWidgets('WARP and Psiphon show the gateway that is in use', (
    tester,
  ) async {
    const tested = WarpTests(
      results: {'h2': WarpResult(country: 'US', speedBytesPerSec: 9)},
    );
    Future<List<String>> warp(EngineStatus status, String variant) => flags(
      tester,
      mode: RouteMode.warp,
      chain: ProxyChainItem.warp,
      status: status,
      warpTests: tested,
      variant: variant,
    );
    expect(await warp(const EngineStatus(), 'h2'), ['IR', 'US', 'PL']);
    expect(await warp(const EngineStatus(), ''), ['IR', '', 'PL']);
    expect(
      await warp(
        const EngineStatus(
          connected: true,
          warpRoute: WarpRoute('h2', '192.0.2.3:443', country: 'DE'),
        ),
        'h2',
      ),
      ['IR', 'DE', 'PL'],
    );
    expect(
      await flags(
        tester,
        mode: RouteMode.psiphon,
        chain: ProxyChainItem.psiphon,
        status: const EngineStatus(
          connected: true,
          psiphonRoute: PsiphonRoute('OSSH', '192.0.2.7', country: 'CA'),
        ),
      ),
      ['IR', 'CA', 'PL'],
    );
  });

  testWidgets('An unknown country leaves the corner empty', (tester) async {
    await flags(tester, home: '');
    expect(
      find.descendant(
        of: find.byType(CountryFlag).first,
        matching: find.byType(Text),
      ),
      findsNothing,
    );
  });
}
