import 'package:chori_connect/models/models.dart';
import 'package:chori_connect/theme/app_theme.dart';
import 'package:chori_connect/widgets/connection_deck.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

final _route = ProxyChainItem(
  index: 1,
  label: 'Fragment 1',
  hop: ConfigNode.fromJson(const {
    'id': 'frag-1',
    'protocol': 'vless',
    'remark': 'TLS',
    'address': '198.51.100.9',
    'port': 2087,
    'fragment': {'layer': 'tls', 'tlsMode': 'sni_split'},
  }),
  hopDelayMs: 300,
  chainDelayMs: 300,
  speedBytesPerSec: 200,
  testedAt: 1,
);

Widget troubleDeck(
  RouteTrouble trouble, {
  RouteSearch? search,
  RouteMode mode = RouteMode.auto,
  Brightness brightness = Brightness.dark,
  bool busy = false,
  VoidCallback? onFindRoute,
}) => MaterialApp(
  debugShowCheckedModeBanner: false,
  theme: ChoriTheme.build(brightness),
  home: Scaffold(
    body: ConnectionDeck(
      status: EngineStatus(
        connected: true,
        trouble: trouble,
        activeChainId: 'frag-1',
        connectedAtMs: DateTime.now().millisecondsSinceEpoch,
      ),
      progress: const ScanProgress(),
      selectedChain: null,
      selectedFragment: _route,
      effectiveIsFragment: true,
      selectedRouteMode: mode,
      selectedMode: TunnelMode.tun,
      showModePicker: true,
      busyConnecting: busy,
      connectError: '',
      search: search,
      onFindRoute: onFindRoute ?? () {},
      onModeChanged: (_) {},
      onToggleConnect: () {},
    ),
  ),
);

void main() {
  final notice = find.byKey(const ValueKey('route_trouble_notice'));
  final button = find.byKey(const ValueKey('find_route_button'));

  testWidgets('A working connection shows no message', (tester) async {
    await tester.pumpWidget(troubleDeck(RouteTrouble.none));
    expect(notice, findsNothing);
    expect(find.text('Connected'), findsOneWidget);
  });

  testWidgets('The message says when the next search starts', (tester) async {
    var pressed = 0;
    await tester.pumpWidget(
      troubleDeck(
        RouteTrouble.dead,
        search: RouteSearch(nextAt: DateTime(2027, 1, 1, 9, 5)),
        onFindRoute: () => pressed++,
      ),
    );
    expect(find.textContaining('tries again at 09:05'), findsOneWidget);
    await tester.tap(button);
    expect(pressed, 1);
  });

  testWidgets('Changing trouble is read out, and the button has a name', (
    tester,
  ) async {
    final semantics = tester.ensureSemantics();
    await tester.pumpWidget(
      troubleDeck(RouteTrouble.dead, mode: RouteMode.fragment),
    );
    expect(
      tester.getSemantics(notice),
      isSemantics(
        isLiveRegion: true,
        label:
            'No data gets through this route\nYour internet works. chori does '
            'not change a route you picked. Auto looks for one that works.',
      ),
    );
    expect(
      tester.getSemantics(button),
      isSemantics(label: 'Switch to Auto', isButton: true, isFocusable: true),
    );
    semantics.dispose();
  });

  testWidgets('A search that waits for a connect offers no button', (
    tester,
  ) async {
    await tester.pumpWidget(
      troubleDeck(
        RouteTrouble.dead,
        search: RouteSearch(nextAt: DateTime(2027)),
        busy: true,
      ),
    );
    expect(notice, findsOneWidget);
    expect(button, findsNothing);
  });

  for (final brightness in Brightness.values) {
    for (final size in const [Size(320, 480), Size(420, 760), Size(900, 1000)]) {
      testWidgets('Every message fits and is readable, $brightness at $size', (
        tester,
      ) async {
        await tester.binding.setSurfaceSize(size);
        addTearDown(() => tester.binding.setSurfaceSize(null));
        for (final (trouble, search, mode) in [
          (RouteTrouble.offline, null, RouteMode.auto),
          (
            RouteTrouble.dead,
            const RouteSearch(method: RouteMode.fragment),
            RouteMode.auto,
          ),
          (RouteTrouble.dead, const RouteSearch(), RouteMode.auto),
          (
            RouteTrouble.weak,
            RouteSearch(nextAt: DateTime(2027)),
            RouteMode.auto,
          ),
          (RouteTrouble.dead, null, RouteMode.fragment),
        ]) {
          await tester.pumpWidget(
            troubleDeck(
              trouble,
              search: search,
              mode: mode,
              brightness: brightness,
            ),
          );
          await tester.pump(const Duration(milliseconds: 400));
          expect(tester.takeException(), isNull);
          expect(notice, findsOneWidget);
          if (size.width > 320) {
            await expectLater(tester, meetsGuideline(textContrastGuideline));
          }
        }
      });
    }
  }
}
