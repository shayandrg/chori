import 'dart:convert';

import 'package:flutter/gestures.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:chori_connect/models/country_names.dart';
import 'package:chori_connect/models/models.dart';
import 'package:chori_connect/services/app_storage.dart';
import 'package:chori_connect/theme/app_theme.dart';
import 'package:chori_connect/widgets/country_flag.dart';
import 'package:chori_connect/widgets/glass.dart';
import 'package:chori_connect/widgets/route_icons.dart';

void main() {
  // Without its font a flag is twice as wide as on a real screen.
  setUpAll(
    () => (FontLoader('TorCountryFlags')
          ..addFont(rootBundle.load('assets/TwemojiCountryFlags.ttf')))
        .load(),
  );

  Future<void> show(WidgetTester tester, Widget child) => tester.pumpWidget(
    MaterialApp(
      theme: ChoriTheme.build(Brightness.dark),
      home: Scaffold(body: Center(child: child)),
    ),
  );

  testWidgets('The logo is left of the flag, on the same line', (tester) async {
    await show(
      tester,
      const FlagText('104.16.6.70 · TCP', country: 'AM', cloudflare: true),
    );
    final logo = tester.getRect(find.byType(CloudflareLogo));
    final flag = tester.getRect(find.byType(CountryFlag));
    expect(logo.right, lessThan(flag.left));
    expect(logo.center.dy, closeTo(flag.center.dy, 1));
    expect(find.bySemanticsLabel(RegExp('Cloudflare')), findsWidgets);

    // Still Cloudflare when nobody said which datacenter it is.
    await show(tester, const FlagText('104.16.6.70', cloudflare: true));
    expect(find.byType(CloudflareLogo), findsOneWidget);
    expect(find.byType(CountryFlag), findsNothing);

    await show(tester, const FlagText('192.0.2.9', country: 'NL'));
    expect(find.byType(CloudflareLogo), findsNothing);
  });

  testWidgets('A long line with a logo and a flag ends in dots', (
    tester,
  ) async {
    await show(
      tester,
      const SizedBox(
        width: 120,
        child: FlagText(
          '104.16.6.70 · TCP 1-3 · 20-40B · 5-10ms',
          country: 'AM',
          cloudflare: true,
          style: TextStyle(fontSize: 12),
        ),
      ),
    );
    expect(tester.takeException(), isNull);
    expect(tester.getSize(find.byType(FlagText)).width, 120);
  });

  testWidgets('Hovering a flag or the logo names it and the row still works', (
    tester,
  ) async {
    var taps = 0;
    await show(
      tester,
      GlassMenuRow(
        label: 'Fragment 108',
        subtitle: '104.16.6.70',
        country: 'AM',
        cloudflare: true,
        onTap: () => taps++,
      ),
    );
    expect(find.text('Armenia'), findsNothing);
    final flag = tester.getCenter(find.byType(CountryFlag));
    final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
    await mouse.addPointer(location: Offset.zero);
    addTearDown(mouse.removePointer);
    await mouse.moveTo(flag);
    await tester.pump(const Duration(milliseconds: 300));
    await tester.pumpAndSettle();
    expect(find.text('Armenia'), findsOneWidget);

    final logo = tester.getCenter(find.byType(CloudflareLogo));
    expect(find.text('Cloudflare'), findsNothing);
    await mouse.moveTo(logo);
    await tester.pump(const Duration(milliseconds: 300));
    await tester.pumpAndSettle();
    expect(find.text('Cloudflare'), findsOneWidget);
    expect(find.text('Armenia'), findsNothing);

    await tester.tapAt(flag);
    await tester.tapAt(logo);
    expect(taps, 2);
  });

  test('Every flag has a name', () {
    expect(countryName('DE'), 'Germany');
    expect(countryName('US'), 'United States');
    expect(countryName('??'), '??');
  });

  test('A route keeps its Cloudflare mark in storage', () {
    final route = ProxyChainItem.fromJson(const {
      'label': 'Fragment 108',
      'hop': {'id': 'frag-tcp-1', 'address': '104.16.6.70'},
      'country': 'AM',
      'cloudflare': true,
    });
    final restored = ProxyChainItem.fromJson(
      jsonDecode(jsonEncode(route.toJson())) as Map<String, dynamic>,
    );
    expect(restored.server.country, 'AM');
    expect(restored.server.cloudflare, isTrue);
    expect(restored.withPlace(const Place()).server.cloudflare, isFalse);
  });

  test('WARP gateways are Cloudflare, Psiphon servers can be', () {
    const warp = WarpRoute('h2', '162.159.198.218:443', country: 'DE');
    expect(warp.server.cloudflare, isTrue);
    expect(const WarpRoute('h2', '').server.cloudflare, isFalse);
    final psiphon = EngineStatus.fromJson(const {
      'psiphonRoute': {'ip': '104.16.6.70', 'country': 'AM', 'cloudflare': true},
    }).psiphonRoute!;
    expect(psiphon.server.cloudflare, isTrue);
  });

  test('Countries from before version 3 are dropped', () {
    Map<String, dynamic> state(int version) => {
      'version': version,
      'savedFragmentItems': [
        {
          'label': 'Fragment 108',
          'hop': {'id': 'frag-tcp-1', 'address': '104.16.6.70'},
          'country': 'US',
        },
      ],
      'warpResults': [
        {
          'variant': 'h2',
          'endpoint': '162.159.198.218:443',
          'country': 'US',
          'speedBytesPerSec': 9,
        },
      ],
    };
    for (final (version, country) in [(2, ''), (3, 'US')]) {
      final data = AppStateData.fromJson(state(version));
      expect(data.savedFragmentItems.single.country, country);
      expect(data.warpTests.results['h2']!.country, country);
      expect(data.warpTests.results['h2']!.speedBytesPerSec, 9);
    }
    expect(const AppStateData().toJson()['version'], 3);
  });
}
