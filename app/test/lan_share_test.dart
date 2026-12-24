import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:chori_connect/models/models.dart';
import 'package:chori_connect/services/app_storage.dart';
import 'package:chori_connect/services/lan_ip.dart';
import 'package:chori_connect/theme/app_theme.dart';
import 'package:chori_connect/widgets/config_sheet.dart';
import 'package:chori_connect/widgets/route_share_dialog.dart';

void main() {
  final share = find.byKey(const ValueKey('share_lan_button'));
  final lanSwitch = find.byKey(const ValueKey('allow_lan_switch'));

  Widget settings({
    required Future<String> Function() loadLanIp,
    bool allowLan = true,
    bool isVisible = true,
    ValueChanged<String>? onShare,
  }) => MaterialApp(
    theme: ChoriTheme.build(Brightness.dark),
    home: Scaffold(
      body: SettingsPage(
        settings: AppSettingsData(allowLan: allowLan),
        onSave: (_, {bool immediate = true}) {},
        loadLanIp: loadLanIp,
        onShareLan: onShare ?? (_) {},
        isVisible: isVisible,
      ),
    ),
  );

  testWidgets('The LAN row shows the local IP and shares it', (tester) async {
    await tester.binding.setSurfaceSize(const Size(360, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    var ip = '192.168.1.20';
    final shared = <String>[];
    await tester.pumpWidget(
      settings(loadLanIp: () async => ip, onShare: shared.add),
    );
    await tester.pump();
    expect(find.text('192.168.1.20'), findsOneWidget);
    expect(find.byTooltip('Share config'), findsOneWidget);
    expect(
      tester.getCenter(share).dx,
      lessThan(tester.getTopLeft(lanSwitch).dx),
    );

    // The router gave out a new address since the page was opened.
    ip = '192.168.1.31';
    await tester.tap(share);
    await tester.pumpAndSettle();
    expect(shared, ['192.168.1.31']);
    expect(find.text('192.168.1.31'), findsOneWidget);
    expect(tester.widget<Switch>(lanSwitch).value, isTrue);

    await tester.tap(lanSwitch);
    await tester.pumpAndSettle();
    expect(share, findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets('Without a local network there is nothing to share', (
    tester,
  ) async {
    await tester.binding.setSurfaceSize(const Size(360, 1400));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await tester.pumpWidget(settings(loadLanIp: () async => ''));
    await tester.pump();
    expect(find.text('No local network'), findsOneWidget);
    expect(share, findsNothing);

    // A failed lookup says nothing about the network.
    await tester.pumpWidget(const SizedBox());
    await tester.pumpWidget(
      settings(loadLanIp: () async => throw Exception('core is restarting')),
    );
    await tester.pump();
    expect(find.text('No local network'), findsNothing);
    expect(share, findsNothing);
  });

  testWidgets('The local IP is looked up each time the page is shown', (
    tester,
  ) async {
    var lookups = 0;
    Future<String> load() async => '192.168.1.${++lookups}';
    await tester.pumpWidget(settings(loadLanIp: load, isVisible: false));
    await tester.pump();
    expect(lookups, 0);
    await tester.pumpWidget(settings(loadLanIp: load));
    await tester.pumpWidget(settings(loadLanIp: load));
    await tester.pump();
    expect(find.text('192.168.1.1'), findsOneWidget);
    await tester.pumpWidget(settings(loadLanIp: load, isVisible: false));
    await tester.pumpWidget(settings(loadLanIp: load));
    await tester.pump();
    expect(find.text('192.168.1.2'), findsOneWidget);
    expect(lookups, 2);
  });

  for (final brightness in Brightness.values) {
    testWidgets('The LAN dialog has a QR, both copies and the IP warning '
        '(${brightness.name})', (tester) async {
      await tester.binding.setSurfaceSize(const Size(340, 640));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      String? copied;
      tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
        SystemChannels.platform,
        (call) async {
          if (call.method == 'Clipboard.setData') {
            copied = (call.arguments as Map)['text'] as String;
          }
          return null;
        },
      );
      await tester.pumpWidget(
        MaterialApp(
          theme: ChoriTheme.build(brightness),
          home: Scaffold(
            body: ShareDialog(
              title: 'Share with LAN devices',
              subtitle: '192.168.1.20:2020',
              warning: 'If this IP changes, the config stops working.',
              load: () async => const ExportResult(
                remark: 'chori - LAN',
                shareUri: 'socks://192.168.1.20:2020#chori%20-%20LAN',
                xrayJson: '{"outbounds":[]}',
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('share_qr_canvas')), findsOneWidget);
      expect(find.text('Scan with any v2ray client'), findsOneWidget);
      expect(find.textContaining('If this IP changes'), findsOneWidget);
      await tester.tap(find.byKey(const ValueKey('share_primary_copy')));
      await tester.pump();
      expect(copied, 'socks://192.168.1.20:2020#chori%20-%20LAN');
      await tester.tap(find.byKey(const ValueKey('share_secondary_copy')));
      await tester.pump(const Duration(seconds: 3));
      expect(jsonDecode(copied!), {'outbounds': []});
      expect(tester.takeException(), isNull);
    });
  }

  test('Android shares the Wi-Fi or hotspot address only', () {
    expect(
      pickLanIp({
        'rmnet_data0': '10.120.4.9',
        'tun0': '172.19.0.1',
        'wlan0': '192.168.1.20',
      }),
      '192.168.1.20',
    );
    expect(pickLanIp({'rmnet_data0': '10.120.4.9', 'tun0': '10.0.0.2'}), '');
    expect(pickLanIp({'swlan0': '192.168.43.1'}), '192.168.43.1');
  });

  test('WARP and Psiphon rows have the flag of the IP they show', () {
    final tests = const WarpTests(
      results: {
        'h2': WarpResult(
          endpoint: '162.159.198.218:443',
          country: 'DE',
          speedBytesPerSec: 9000,
          testedAt: 1,
        ),
      },
    ).withPlaces(const {'162.159.198.218': Place(country: 'AM')});
    final restored = WarpTests(
      results: WarpResult.parse(jsonDecode(jsonEncode(tests.toJson()))),
    );
    expect(restored.working.single.server.country, 'AM');
    expect(restored.working.single.server.address, '162.159.198.218');

    final psiphon = EngineStatus.fromJson(const {
      'psiphonRoute': {'transport': 'OSSH', 'ip': '192.0.2.7', 'country': 'CA'},
    }).psiphonRoute!.server;
    expect((psiphon.country, psiphon.address), ('CA', '192.0.2.7'));
  });
}
