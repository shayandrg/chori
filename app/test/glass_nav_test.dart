import 'package:chori_connect/theme/app_theme.dart';
import 'package:chori_connect/widgets/glass.dart';
import 'package:chori_connect/widgets/glass_bottom_nav.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  Future<List<int>> pumpNav(
    WidgetTester tester, {
    bool reduceMotion = false,
  }) async {
    final picked = <int>[];
    int tab = 1;
    await tester.pumpWidget(
      StatefulBuilder(
        builder: (context, setState) => MaterialApp(
          theme: ChoriTheme.build(Brightness.dark),
          builder: (context, child) => MediaQuery(
            data: MediaQuery.of(context)
                .copyWith(disableAnimations: reduceMotion),
            child: child!,
          ),
          home: Scaffold(
            bottomNavigationBar: ChoriGlassBottomNav(
              currentIndex: tab,
              isConnected: false,
              isScanning: false,
              onChanged: (i) => setState(() {
                tab = i;
                picked.add(i);
              }),
            ),
          ),
        ),
      ),
    );
    return picked;
  }

  double centerOf(WidgetTester tester, Finder f) => tester.getRect(f).center.dx;
  final connect = find.byKey(const ValueKey('nav_connect'));
  final settings = find.byKey(const ValueKey('nav_settings'));

  testWidgets('dragging the lens to another tab selects it once', (
    tester,
  ) async {
    final picked = await pumpNav(tester);
    final distance = centerOf(tester, settings) - centerOf(tester, connect);
    await tester.drag(connect, Offset(distance, 0));
    await tester.pumpAndSettle();
    expect(picked, [2]);
    expect(
      centerOf(tester, find.byType(GlassLens)),
      closeTo(centerOf(tester, settings), 1),
    );
  });

  testWidgets('a short drag returns the lens to the current tab', (
    tester,
  ) async {
    final picked = await pumpNav(tester);
    await tester.drag(connect, const Offset(40, 0));
    await tester.pumpAndSettle();
    expect(picked, isEmpty);
    expect(
      centerOf(tester, find.byType(GlassLens)),
      closeTo(centerOf(tester, connect), 1),
    );
  });

  testWidgets('holding a tab moves the lens there and selects on release', (
    tester,
  ) async {
    final picked = await pumpNav(tester);
    final gesture = await tester.startGesture(tester.getCenter(settings));
    await tester.pumpAndSettle();
    expect(picked, isEmpty);
    expect(
      centerOf(tester, find.byType(GlassLens)),
      closeTo(centerOf(tester, settings), 1),
    );
    await gesture.up();
    await tester.pumpAndSettle();
    expect(picked, [2]);
  });

  testWidgets('a held lens follows the pointer and lands on the nearest tab', (
    tester,
  ) async {
    final picked = await pumpNav(tester);
    final routes = find.byKey(const ValueKey('nav_scan'));
    final gesture = await tester.startGesture(tester.getCenter(settings));
    await tester.pumpAndSettle();
    // Stop a little past the Routes center: the lens stays under the pointer.
    final stop = tester.getCenter(routes) + const Offset(20, 0);
    for (var i = 1; i <= 10; i++) {
      await gesture.moveTo(
        Offset.lerp(tester.getCenter(settings), stop, i / 10)!,
      );
      await tester.pump(const Duration(milliseconds: 16));
    }
    await tester.pumpAndSettle();
    expect(picked, isEmpty);
    expect(centerOf(tester, find.byType(GlassLens)), closeTo(stop.dx, 2));
    await gesture.up();
    await tester.pumpAndSettle();
    expect(picked, [0]);
    expect(
      centerOf(tester, find.byType(GlassLens)),
      closeTo(centerOf(tester, routes), 1),
    );
  });

  testWidgets('reduced motion moves the selection without animating', (
    tester,
  ) async {
    await pumpNav(tester, reduceMotion: true);
    await tester.tap(settings);
    await tester.pump();
    expect(
      centerOf(tester, find.byType(GlassLens)),
      closeTo(centerOf(tester, settings), 1),
    );
  });
}
