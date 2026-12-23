import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:chori_connect/models/models.dart';
import 'package:chori_connect/theme/app_theme.dart';
import 'package:chori_connect/widgets/connection_deck.dart';
import 'package:chori_connect/widgets/route_icons.dart';

void main() {
  Future<void> pumpHome(
    WidgetTester tester,
    RouteMode mode, {
    ProxyChainItem? cdn,
    ProxyChainItem? fragment,
    ProxyChainItem? chain,
  }) async {
    await tester.binding.setSurfaceSize(const Size(420, 720));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await tester.pumpWidget(
      MaterialApp(
        theme: ChoriTheme.build(Brightness.dark),
        home: Scaffold(
          body: ConnectionDeck(
            status: const EngineStatus(),
            progress: const ScanProgress(),
            selectedChain: chain,
            selectedCdn: cdn,
            selectedFragment: fragment,
            effectiveIsCdn: cdn != null,
            effectiveIsFragment: fragment != null,
            cdnItems: [?cdn],
            fragmentItems: [?fragment],
            chains: [?chain],
            selectedMode: TunnelMode.localProxy,
            selectedRouteMode: mode,
            busyConnecting: false,
            connectError: '',
            onModeChanged: (_) {},
            onToggleConnect: () {},
          ),
        ),
      ),
    );
    await tester.pump(const Duration(milliseconds: 100));
  }

  IconData? centerIcon(WidgetTester tester) => tester
      .widget<Icon>(find.byKey(const ValueKey('route_method_icon')))
      .icon;

  ProxyChainItem route(String id) => ProxyChainItem(
    index: 1,
    label: 'Route',
    country: '',
    hop: ConfigNode(
      id: id,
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

  testWidgets('The center box has the icon of the method in the route menu', (
    tester,
  ) async {
    for (final mode in RouteMode.values) {
      if (mode == RouteMode.auto) continue;
      if (mode == RouteMode.tor && !Platform.isWindows) continue;
      await pumpHome(tester, mode);
      final center = centerIcon(tester);
      await tester.tap(find.byKey(const ValueKey('route_mode_dropdown')));
      await tester.pumpAndSettle();
      final row = find.byKey(ValueKey('route_mode_option_${mode.name}'));
      final icon = tester.widget<Icon>(
        find.descendant(of: row, matching: find.byType(Icon)).first,
      );
      expect(center, icon.icon, reason: mode.name);
      await tester.tapAt(Offset.zero);
      await tester.pumpAndSettle();
      expect(row, findsNothing);
    }
  });

  testWidgets('Auto has the icon of the route it picked', (tester) async {
    await pumpHome(tester, RouteMode.auto);
    expect(centerIcon(tester), RouteMode.bridge.icon);
    await pumpHome(tester, RouteMode.auto, cdn: route('cdn-1'));
    expect(centerIcon(tester), RouteMode.cdn.icon);
    await pumpHome(tester, RouteMode.auto, fragment: route('frag-1'));
    expect(centerIcon(tester), RouteMode.fragment.icon);
    await pumpHome(tester, RouteMode.auto, chain: route('hop-1'));
    expect(centerIcon(tester), RouteMode.bridge.icon);
  });
}
