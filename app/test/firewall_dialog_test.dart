import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:chori_connect/services/core_client.dart';
import 'package:chori_connect/theme/app_theme.dart';
import 'package:chori_connect/widgets/firewall_dialog.dart';

void main() {
  const title = 'Windows Firewall blocks chori';
  const refused = FirewallState(incoming: true);
  const noInternet = FirewallState(outgoing: true);
  late FirewallState now;
  late int asked;
  late int allowed;

  Future<void> open(WidgetTester tester, {bool fails = false}) async {
    asked = allowed = 0;
    await tester.pumpWidget(
      MaterialApp(
        theme: ChoriTheme.build(Brightness.dark),
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () => showFirewallDialog(
              context,
              state: now,
              load: () async => now,
              ask: () async {
                asked++;
                return now;
              },
              allowOutgoing: () async {
                allowed++;
                if (fails) throw const CoreApiException('no');
                return now = const FirewallState();
              },
            ),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    expect(find.text(title), findsOneWidget);
  }

  test('A refused popup only matters while sharing', () {
    expect(refused.when(sharing: false).blocked, isFalse);
    expect(refused.when(sharing: true).incoming, isTrue);
    expect(noInternet.when(sharing: false).outgoing, isTrue);
  });

  testWidgets('It stays after a refusal and closes once allowed', (
    tester,
  ) async {
    await tester.binding.setSurfaceSize(const Size(360, 640));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    now = refused;
    await open(tester);
    await tester.pump(const Duration(seconds: 5));
    expect(find.text(title), findsOneWidget);

    await tester.tap(find.text('Show popup again'));
    await tester.pumpAndSettle();
    expect(asked, 1);
    expect(find.text(title), findsOneWidget);

    now = const FirewallState();
    await tester.pump(const Duration(seconds: 1));
    await tester.pumpAndSettle();
    expect(find.text(title), findsNothing);
    expect(find.text('open'), findsOneWidget);
  });

  testWidgets('Not now closes it', (tester) async {
    now = refused;
    await open(tester);
    await tester.tap(find.text('Not now'));
    await tester.pumpAndSettle();
    expect(find.text(title), findsNothing);
    await tester.pump(const Duration(seconds: 3));
  });

  testWidgets('A rule against the internet is changed by chori', (
    tester,
  ) async {
    now = noInternet;
    await open(tester);
    await tester.tap(find.text('Allow'));
    await tester.pumpAndSettle();
    expect(allowed, 1);
    expect(find.text(title), findsNothing);
  });

  testWidgets('A failure says how to do it by hand', (tester) async {
    now = noInternet;
    await open(tester, fails: true);
    await tester.tap(find.text('Allow'));
    await tester.pumpAndSettle();
    expect(find.textContaining('Open Windows Security'), findsOneWidget);
    await tester.tap(find.text('Not now'));
    await tester.pumpAndSettle();
  });
}
