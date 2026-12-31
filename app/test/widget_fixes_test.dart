import 'package:chori_connect/models/models.dart';
import 'package:chori_connect/services/app_storage.dart';
import 'package:chori_connect/theme/app_theme.dart';
import 'package:chori_connect/widgets/app_picker.dart';
import 'package:chori_connect/widgets/chain_list_panel.dart';
import 'package:chori_connect/widgets/config_sheet.dart';
import 'package:chori_connect/widgets/connection_deck.dart';
import 'package:chori_connect/widgets/glass.dart';
import 'package:chori_connect/widgets/route_share_dialog.dart';
import 'package:flutter/material.dart';
import 'package:flutter/semantics.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

Finder _key(String k) => find.byKey(ValueKey(k));

Future<void> _pump(
  WidgetTester tester,
  Widget child, {
  Size size = const Size(420, 740),
  double textScale = 1,
}) async {
  await tester.binding.setSurfaceSize(size);
  addTearDown(() => tester.binding.setSurfaceSize(null));
  await tester.pumpWidget(
    MaterialApp(
      theme: ChoriTheme.build(Brightness.dark),
      builder: (context, page) => MediaQuery(
        data: MediaQuery.of(
          context,
        ).copyWith(textScaler: TextScaler.linear(textScale)),
        child: page!,
      ),
      home: Scaffold(body: child),
    ),
  );
  await tester.pump(const Duration(milliseconds: 300));
}

ConnectionDeck _deck({
  String error = '',
  String uri = kCloudflareMainConfigUri,
  VoidCallback? onConnect,
  RouteMode mode = RouteMode.auto,
  List<ProxyChainItem> chains = const [],
  ProxyChainItem? selected,
  ValueChanged<ProxyChainItem>? onSelectChain,
  EngineStatus status = const EngineStatus(),
  bool busy = false,
}) => ConnectionDeck(
  status: status,
  progress: const ScanProgress(),
  mainConfigUri: uri,
  chains: chains,
  selectedChain: selected,
  selectedRouteMode: mode,
  onSelectChain: onSelectChain,
  selectedMode: TunnelMode.localProxy,
  showModePicker: true,
  busyConnecting: busy,
  connectError: error,
  onModeChanged: (_) {},
  onToggleConnect: onConnect ?? () {},
);

ProxyChainItem _bridge(int i) => ProxyChainItem(
  index: i,
  label: 'Bridge $i',
  hop: ConfigNode(
    id: 'hop-$i',
    protocol: 'vless',
    remark: 'Bridge $i',
    address: '198.51.100.$i',
    port: 443,
    rawUri: 'vless://x@198.51.100.$i:443',
  ),
  hopDelayMs: 100,
  chainDelayMs: 100 + i,
  speedBytesPerSec: 1024 * 1024,
  testedAt: 1,
);

class _Settings {
  AppSettingsData settings = const AppSettingsData();
  final saved = <SourceSettingsResult>[];

  Widget build() => StatefulBuilder(
    builder: (_, update) => SettingsPage(
      settings: settings,
      onSave: (r, {bool immediate = true}) => update(() {
        saved.add(r);
        settings = settings.copyWith(
          proxyPort: r.proxyPort,
          dnsServer: r.dnsServer,
        );
      }),
    ),
  );
}

void main() {
  group('Connect page', () {
    testWidgets('cuts a long error and shows all of it on request', (
      tester,
    ) async {
      final error = List.filled(60, 'dial tcp: connection refused').join(' ');
      await _pump(tester, _deck(error: error));
      final notice = _key('connect_error_notice');
      final short = tester.getSize(notice).height;
      expect(short, lessThan(200));
      await tester.tap(find.text('Show full text'));
      await tester.pumpAndSettle();
      expect(tester.getSize(notice).height, greaterThan(short * 2));
      expect(find.text('Show less'), findsOneWidget);

      await _pump(tester, _deck(error: 'No route works.'));
      expect(find.text('Show full text'), findsNothing);
      expect(find.text('Show less'), findsNothing);
    });

    testWidgets('has a Connect button that a screen reader can press', (
      tester,
    ) async {
      final handle = tester.ensureSemantics();
      var taps = 0;
      await _pump(tester, _deck(onConnect: () => taps++));
      final node = tester.getSemantics(
        find.bySemanticsLabel('Scan and Connect'),
      );
      expect(node.getSemanticsData().hasAction(SemanticsAction.tap), isTrue);
      node.owner!.performAction(node.id, SemanticsAction.tap);
      await tester.pump();
      expect(taps, 1);

      await _pump(tester, _deck(busy: true));
      expect(
        tester.getSemantics(_key('power_connect_button')),
        isSemantics(isButton: true, hasEnabledState: true, isEnabled: false),
      );
      handle.dispose();
    });

    testWidgets('opens with a config name that is not valid UTF-8', (
      tester,
    ) async {
      await _pump(tester, _deck(uri: 'vless://id@example.com:443#%C9%CD'));
      expect(tester.takeException(), isNull);
      expect(_key('power_connect_button'), findsOneWidget);
    });

    testWidgets('keeps the picked route when the list changes meanwhile', (
      tester,
    ) async {
      final picked = <String>[];
      Widget deck(List<ProxyChainItem> chains) => _deck(
        mode: RouteMode.bridge,
        chains: chains,
        selected: chains.isEmpty ? null : chains.first,
        onSelectChain: (c) => picked.add(c.hop.id),
      );
      await _pump(tester, deck([_bridge(1), _bridge(2)]));
      await tester.tap(_key('bridge_route_dropdown'));
      await tester.pumpAndSettle();
      await _pump(tester, deck(const []));
      expect(_key('bridge_route_dropdown'), findsNothing);
      await tester.tap(find.textContaining('Bridge 2').last);
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull);
      expect(picked, ['hop-2']);
    });

    testWidgets('names the icon buttons of the route menu', (tester) async {
      await _pump(
        tester,
        ConnectionDeck(
          status: const EngineStatus(),
          progress: const ScanProgress(),
          chains: [_bridge(1)],
          selectedChain: null,
          selectedMode: TunnelMode.localProxy,
          showModePicker: true,
          busyConnecting: false,
          connectError: '',
          onRouteModeChanged: (_) {},
          onOpenRoutesForMode: (_) {},
          onModeChanged: (_) {},
          onToggleConnect: () {},
        ),
      );
      await tester.tap(_key('route_mode_dropdown'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Bridge').last);
      await tester.pumpAndSettle();
      expect(find.byTooltip('Back'), findsOneWidget);
      expect(find.byTooltip('Open in Routes'), findsOneWidget);
    });
  });

  group('Settings fields', () {
    testWidgets('save once, when the field loses focus', (tester) async {
      final host = _Settings();
      await _pump(tester, host.build(), size: const Size(900, 1600));
      final port = find.byWidgetPredicate(
        (w) => w is TextField && w.decoration?.hintText == '$kDefaultProxyPort',
      );
      for (final text in ['9', '99', '99999']) {
        await tester.enterText(port, text);
        await tester.pump();
      }
      expect(host.saved, isEmpty);
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(host.saved.map((r) => r.proxyPort), [65535]);
      expect(tester.widget<TextField>(port).controller!.text, '65535');

      // Nothing to save, but the empty field shows the DNS in use again.
      final dns = find.byWidgetPredicate(
        (w) => w is TextField && w.decoration?.hintText == '1.1.1.1',
      );
      await tester.enterText(dns, '');
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(host.saved.length, 1);
      expect(tester.widget<TextField>(dns).controller!.text, '1.1.1.1');
    });

    testWidgets('save when the app is hidden during typing', (tester) async {
      final host = _Settings();
      await _pump(tester, host.build(), size: const Size(900, 1600));
      await tester.enterText(
        find.byWidgetPredicate(
          (w) => w is TextField && w.decoration?.hintText == '1.1.1.1',
        ),
        '9.9.9.9',
      );
      for (final s in [AppLifecycleState.inactive, AppLifecycleState.hidden]) {
        tester.binding.handleAppLifecycleStateChanged(s);
      }
      addTearDown(() {
        for (final s in [
          AppLifecycleState.inactive,
          AppLifecycleState.resumed,
        ]) {
          tester.binding.handleAppLifecycleStateChanged(s);
        }
      });
      await tester.pump();
      expect(host.saved.map((r) => r.dnsServer), ['9.9.9.9']);
    });

    testWidgets('have named switches', (tester) async {
      final handle = tester.ensureSemantics();
      await _pump(tester, _Settings().build(), size: const Size(900, 1600));
      expect(
        tester.getSemantics(_key('allow_lan_switch')).getSemanticsData().label,
        'Allow LAN devices',
      );
      handle.dispose();
    });
  });

  testWidgets('Menu rows grow with large text', (tester) async {
    await _pump(
      tester,
      const SingleChildScrollView(
        child: GlassMenu<int>(
          items: [
            GlassMenuHeading('Proxy'),
            GlassMenuOption(value: 1, label: 'One', subtitle: 'First option'),
            GlassMenuNote(label: 'Note', subtitle: 'Only tells something'),
          ],
        ),
      ),
      textScale: 2.5,
    );
    expect(tester.takeException(), isNull);
    expect(
      tester.getSize(find.byType(GlassMenuRow)).height,
      greaterThan(56),
    );
  });

  testWidgets('Menu rows keep their size at normal text size', (tester) async {
    const menu = GlassMenu<int>(
      items: [
        GlassMenuHeading('Proxy'),
        GlassMenuOption(value: 1, label: 'One', subtitle: 'First option'),
        GlassMenuGap(),
        GlassMenuOption(value: 2, label: 'Two'),
        GlassMenuNote(label: 'Note'),
      ],
    );
    await _pump(tester, const SingleChildScrollView(child: menu));
    expect(tester.getSize(find.byType(GlassMenu<int>)).height, menu.height);
  });

  testWidgets('Share dialog scrolls in a short window', (tester) async {
    await _pump(
      tester,
      Builder(
        builder: (context) => TextButton(
          onPressed: () => showDialog<void>(
            context: context,
            builder: (_) => ShareDialog(
              title: 'Bridge 1',
              subtitle: '198.51.100.1:443',
              load: () async => const ExportResult(
                remark: 'Bridge 1',
                shareUri: 'vless://x@198.51.100.1:443',
                xrayJson: '{}',
                note: '',
              ),
            ),
          ),
          child: const Text('open'),
        ),
      ),
      size: const Size(360, 380),
      textScale: 1.5,
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
    await tester.ensureVisible(_key('share_primary_copy'));
    await tester.pumpAndSettle();
    expect(
      tester.getRect(_key('share_primary_copy')).bottom,
      lessThanOrEqualTo(380),
    );
  });

  testWidgets('A method tab can be pressed by a screen reader', (tester) async {
    final handle = tester.ensureSemantics();
    await _pump(
      tester,
      ChainListPanel(
        chains: const [],
        progress: const ScanProgress(),
        selectedChain: null,
        activeChainId: '',
        sortMode: ChainSortMode.fastest,
        onSortChanged: (_) {},
        onSelectChain: (_) {},
        onStartScan: () {},
      ),
    );
    final data = tester
        .getSemantics(find.bySemanticsLabel('WARP, Not scanned'))
        .getSemanticsData();
    expect(data.hasAction(SemanticsAction.tap), isTrue);
    handle.dispose();
  });

  testWidgets('Tab reaches the remove button of an app', (tester) async {
    tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
      const MethodChannel('dev.choriconnect/desktop_tray'),
      (_) async => null,
    );
    var apps = ['chat.exe'];
    await _pump(
      tester,
      StatefulBuilder(
        builder: (_, update) => SelectedAppsBox(
          apps: apps,
          onChanged: (next) => update(() => apps = next),
          onFetchProcesses: () async => const [],
        ),
      ),
    );
    final remove = find.byTooltip('Remove chat.exe');
    double opacity() => tester
        .widget<Opacity>(
          find.ancestor(of: remove, matching: find.byType(Opacity)).first,
        )
        .opacity;
    expect(opacity(), 0);
    for (var i = 0; i < 10 && opacity() == 0; i++) {
      await tester.sendKeyEvent(LogicalKeyboardKey.tab);
      await tester.pump();
    }
    expect(opacity(), 1);
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pump();
    expect(apps, isEmpty);
  });
}
