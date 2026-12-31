import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:chori_connect/widgets/route_icons.dart';
import 'package:chori_connect/widgets/slow_ticker.dart';

import 'frame_count.dart';

void main() {
  const radar = ScanningRadarIcon(size: 16, color: Colors.white);
  const bar = SlowProgress(child: LinearProgressIndicator());
  const spinner = SlowProgress(child: CircularProgressIndicator());

  Future<void> show(WidgetTester tester, List<Widget> children) =>
      tester.pumpWidget(MaterialApp(home: Column(children: children)));

  testWidgets('one animation draws about 25 frames a second', (tester) async {
    for (final widget in [radar, bar, spinner]) {
      await show(tester, [widget]);
      await tester.pump(const Duration(seconds: 1));
      expect(await framesPerSecond(tester), inInclusiveRange(20, 26));
    }
  });

  testWidgets('several animations share their frames', (tester) async {
    await show(tester, [radar]);
    await tester.pump(const Duration(milliseconds: 13));
    await show(tester, [radar, bar]);
    await tester.pump(const Duration(milliseconds: 17));
    await show(tester, [radar, bar, spinner]);
    await tester.pump(const Duration(seconds: 1));
    expect(await framesPerSecond(tester), inInclusiveRange(20, 26));
  });

  testWidgets('the bar still moves at its normal speed', (tester) async {
    await show(tester, [bar]);
    await tester.pump();
    final theme = tester.widget<ProgressIndicatorTheme>(
      find.byType(ProgressIndicatorTheme),
    );
    final controller = theme.data.controller!;
    final start = controller.value;
    for (var i = 0; i < 225; i++) {
      await tester.pump(const Duration(milliseconds: 4));
    }
    // Half of the 1800 ms round, give or take one step.
    expect(controller.value - start, closeTo(0.5, 0.03));
  });

  testWidgets('a known value, a stopped radar and a hidden page draw nothing', (
    tester,
  ) async {
    await show(tester, [
      const SlowProgress(child: LinearProgressIndicator(value: 0.4)),
      const ScanningRadarIcon(size: 16, color: Colors.white, animate: false),
      const TickerMode(enabled: false, child: Column(children: [radar, bar])),
    ]);
    await tester.pump(const Duration(seconds: 1));
    expect(await framesPerSecond(tester), 0);
  });

  testWidgets('a bar stops when its value is known and starts again', (
    tester,
  ) async {
    await show(tester, [bar]);
    await tester.pump(const Duration(seconds: 1));
    await show(tester, [
      const SlowProgress(child: LinearProgressIndicator(value: 0.4)),
    ]);
    await tester.pump(const Duration(seconds: 1));
    expect(await framesPerSecond(tester), 0);
    await show(tester, [bar]);
    await tester.pump(const Duration(seconds: 1));
    expect(await framesPerSecond(tester), inInclusiveRange(20, 26));
  });
}
