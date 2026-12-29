import 'package:chori_connect/services/app_log.dart';
import 'package:chori_connect/services/core_client.dart';
import 'package:chori_connect/services/live_log.dart';
import 'package:chori_connect/theme/app_theme.dart';
import 'package:chori_connect/widgets/logs_page.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

class _Core extends CoreClient {
  _Core() : super(const DaemonEndpoint(port: 1, token: 't'));
  int run = 1;
  List<String> log = [];

  @override
  Future<({List<String> lines, int next, int run})> logLines(int after) async =>
      (
        lines: log.sublist(after > log.length ? 0 : after),
        next: log.length,
        run: run,
      );
}

String _line(int second, String text) =>
    '2026-12-29 10:00:${'$second'.padLeft(2, '0')}.000 $text';

void main() {
  test('Every line comes once, also after the core restarts', () async {
    final core = _Core()..log = [_line(1, 'a')];
    final live = LiveLog(() => [core]);
    expect(await live.next(), [_line(1, 'a')]);
    expect(await live.next(), isEmpty);
    core
      ..run = 2
      ..log = [_line(1, 'a'), _line(2, 'b'), _line(3, 'c')];
    expect(await live.next(), [_line(2, 'b'), _line(3, 'c')]);
    expect(LiveLog(() => []).next(), throwsStateError);
  });

  test('What the app says waits for the core', () async {
    AppLog.add('early');
    expect(AppLog.waiting, 'early');
    final sent = <String>[];
    AppLog.sink = (text) async => sent.add(text);
    addTearDown(() => AppLog.sink = null);
    await pumpEventQueue();
    AppLog.add('late');
    await pumpEventQueue();
    expect(sent, ['early', 'late']);
    expect(AppLog.waiting, '');
  });

  testWidgets('The log is live, and stops moving while the user reads', (
    tester,
  ) async {
    await tester.binding.setSurfaceSize(const Size(360, 640));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    var fresh = [for (var i = 0; i < 60; i++) _line(i, 'line $i')];
    var fails = false;
    var back = 0;
    await tester.pumpWidget(
      MaterialApp(
        theme: ChoriTheme.build(Brightness.dark),
        home: Scaffold(
          body: LogsPage(
            onBack: () => back++,
            load: () async {
              if (fails) throw const CoreApiException('no');
              final lines = fresh;
              fresh = [];
              return lines;
            },
          ),
        ),
      ),
    );
    await tester.pump();
    expect(find.text('Live'), findsOneWidget);
    expect(find.text('10:00:59.000 line 59'), findsOneWidget);

    fresh = [_line(59, 'newer')];
    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
    expect(find.text('10:00:59.000 newer'), findsOneWidget);

    await tester.drag(
      find.byKey(const ValueKey('logs_list')),
      const Offset(0, 300),
    );
    await tester.pump();
    expect(find.text('Paused while you scroll'), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('logs_newest_button')));
    await tester.pump();
    expect(find.text('Live'), findsOneWidget);

    fails = true;
    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
    expect(find.text('Not available, trying again'), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('logs_back_button')));
    expect(back, 1);
    expect(tester.takeException(), isNull);
  });
}
