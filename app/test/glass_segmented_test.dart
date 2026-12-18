import 'package:chori_connect/theme/app_theme.dart';
import 'package:chori_connect/widgets/glass.dart';
import 'package:chori_connect/widgets/glass_segmented.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  const labels = ['All', 'Fragment', 'CDN', 'Bridge'];

  Future<List<int>> pump(WidgetTester tester, {double? segmentWidth}) async {
    final picked = <int>[];
    int selected = 0;
    await tester.pumpWidget(
      MaterialApp(
        theme: ChoriTheme.build(Brightness.dark),
        home: Scaffold(
          body: StatefulBuilder(
            builder: (context, setState) {
              void pick(int i) => setState(() {
                selected = i;
                picked.add(i);
              });
              final control = GlassSegmented(
                selected: selected,
                onChanged: pick,
                segmentWidth: segmentWidth,
                children: [
                  for (int i = 0; i < labels.length; i++)
                    GlassSegmentItem(
                      key: ValueKey('seg_$i'),
                      label: labels[i],
                      selected: i == selected,
                      onTap: () => pick(i),
                    ),
                ],
              );
              // An open-height column, like the Routes header, or the end of
              // a row, like the default rule.
              return segmentWidth == null
                  ? Column(children: [control])
                  : Row(
                      children: [
                        const Expanded(child: Text('Rule')),
                        control,
                      ],
                    );
            },
          ),
        ),
      ),
    );
    return picked;
  }

  Finder seg(int i) => find.byKey(ValueKey('seg_$i'));
  double pillX(WidgetTester tester) =>
      tester.getRect(find.byType(GlassLens)).center.dx;

  testWidgets('segments fill the control and keep a usable height', (
    tester,
  ) async {
    await pump(tester);
    for (int i = 0; i < labels.length; i++) {
      expect(tester.getSize(seg(i)).height, greaterThanOrEqualTo(30));
    }
    expect(
      tester.getSize(seg(0)).width,
      closeTo(tester.getSize(seg(3)).width, 0.5),
    );
  });

  testWidgets('tap selects, and a held drag lands on the nearest segment', (
    tester,
  ) async {
    final picked = await pump(tester);
    await tester.tap(seg(2));
    await tester.pumpAndSettle();
    expect(picked, [2]);
    expect(pillX(tester), closeTo(tester.getCenter(seg(2)).dx, 1));

    final gesture = await tester.startGesture(tester.getCenter(seg(2)));
    await tester.pumpAndSettle();
    for (int i = 1; i <= 8; i++) {
      await gesture.moveTo(
        Offset.lerp(tester.getCenter(seg(2)), tester.getCenter(seg(0)), i / 8)!,
      );
      await tester.pump(const Duration(milliseconds: 16));
    }
    await gesture.up();
    await tester.pumpAndSettle();
    expect(picked, [2, 0]);
    expect(pillX(tester), closeTo(tester.getCenter(seg(0)).dx, 1));
  });

  testWidgets('a fixed segment width fits at the end of a row', (tester) async {
    await pump(tester, segmentWidth: 70);
    expect(tester.takeException(), isNull);
    expect(tester.getSize(seg(0)).width, closeTo(70, 0.5));
  });
}
