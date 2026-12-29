import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:chori_connect/main.dart';
import 'package:chori_connect/models/models.dart';
import 'package:chori_connect/services/core_client.dart';
import 'package:chori_connect/services/tv_mode.dart';
import 'package:chori_connect/widgets/glass_bottom_nav.dart';
import 'package:chori_connect/widgets/logs_page.dart';
import 'package:chori_connect/widgets/tv_remote.dart';

class _IdleCore extends CoreClient {
  _IdleCore() : super(const DaemonEndpoint(port: 1, token: 't'));

  @override
  Future<EngineStatus> getStatus() async => const EngineStatus();

  @override
  Future<({List<String> lines, int next, int run})> logLines(int after) async =>
      (lines: ['2026-12-29 10:00:00.000 hello'], next: 1, run: 1);
}

Future<void> _press(WidgetTester tester, LogicalKeyboardKey key) async {
  await tester.sendKeyEvent(key);
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 400));
}

Future<void> _openField(WidgetTester tester, {String text = ''}) async {
  await tester.pumpWidget(
    MaterialApp(
      builder: (context, child) => TvRemote(child: child!),
      home: Scaffold(
        body: Column(
          children: [
            TextButton(onPressed: () {}, child: const Text('Above')),
            TextField(
              autofocus: true,
              controller: TextEditingController(text: text),
            ),
            TextButton(onPressed: () {}, child: const Text('Below')),
          ],
        ),
      ),
    ),
  );
  await tester.pump();
  await tester.pump();
}

bool _focused(WidgetTester tester, Finder finder) =>
    Focus.of(tester.element(finder)).hasPrimaryFocus;

void main() {
  testWidgets('arrows leave a text field', (tester) async {
    await _openField(tester, text: 'abc');
    await _press(tester, LogicalKeyboardKey.arrowDown);
    expect(_focused(tester, find.text('Below')), isTrue);
    await _press(tester, LogicalKeyboardKey.arrowUp);
    await _press(tester, LogicalKeyboardKey.arrowUp);
    expect(_focused(tester, find.text('Above')), isTrue);
  });

  testWidgets('the keyboard waits for OK', (tester) async {
    await _openField(tester);
    expect(tester.testTextInput.isVisible, isFalse);
    await _press(tester, LogicalKeyboardKey.select);
    expect(tester.testTextInput.isVisible, isTrue);
  });

  testWidgets('a field moves above the keyboard while typing', (tester) async {
    await tester.binding.setSurfaceSize(const Size(960, 540));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await tester.pumpWidget(
      MaterialApp(
        builder: (context, child) => TvRemote(child: child!),
        home: Scaffold(
          body: Center(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                const TextField(autofocus: true),
                TextButton(onPressed: () {}, child: const Text('Continue')),
              ],
            ),
          ),
        ),
      ),
    );
    await tester.pump();
    final field = find.byType(TextField);
    final resting = tester.getRect(field);
    await _press(tester, LogicalKeyboardKey.select);
    expect(tester.getRect(field).bottom, lessThan(540 * 0.54));
    await _press(tester, LogicalKeyboardKey.arrowDown);
    expect(tester.getRect(field), resting);
  });

  testWidgets('controls inside a pressable row can be reached', (tester) async {
    Widget row(String name) => InkWell(
      onTap: () {},
      child: Row(
        children: [
          TextButton(onPressed: () {}, child: Text('$name up')),
          Expanded(child: Text(name)),
          TextButton(onPressed: () {}, child: Text('$name off')),
        ],
      ),
    );
    await tester.pumpWidget(
      MaterialApp(
        builder: (context, child) => TvRemote(child: child!),
        home: Scaffold(body: Column(children: [row('One'), row('Two')])),
      ),
    );
    await tester.pump();
    await tester.pump();
    expect(_focused(tester, find.text('One')), isTrue);

    await _press(tester, LogicalKeyboardKey.arrowRight);
    expect(_focused(tester, find.text('One up')), isTrue);
    await _press(tester, LogicalKeyboardKey.arrowRight);
    expect(_focused(tester, find.text('One off')), isTrue);
    await _press(tester, LogicalKeyboardKey.arrowDown);
    expect(_focused(tester, find.text('Two')), isTrue);

    await _press(tester, LogicalKeyboardKey.arrowRight);
    await _press(tester, LogicalKeyboardKey.arrowRight);
    await _press(tester, LogicalKeyboardKey.arrowLeft);
    expect(_focused(tester, find.text('Two up')), isTrue);
    await _press(tester, LogicalKeyboardKey.arrowLeft);
    expect(_focused(tester, find.text('Two')), isTrue);
    await _press(tester, LogicalKeyboardKey.arrowUp);
    expect(_focused(tester, find.text('One')), isTrue);
  });

  testWidgets('down does not skip a control on the other side', (tester) async {
    TextButton button(String name) =>
        TextButton(onPressed: () {}, child: Text(name));
    await tester.pumpWidget(
      MaterialApp(
        builder: (context, child) => TvRemote(child: child!),
        home: Scaffold(
          body: Column(
            children: [
              Align(alignment: Alignment.centerLeft, child: button('Back')),
              Align(alignment: Alignment.centerRight, child: button('Switch')),
              Row(
                mainAxisAlignment: MainAxisAlignment.spaceBetween,
                children: [button('Left'), button('Right')],
              ),
            ],
          ),
        ),
      ),
    );
    await tester.pump();
    await tester.pump();
    expect(_focused(tester, find.text('Back')), isTrue);
    await _press(tester, LogicalKeyboardKey.arrowDown);
    expect(_focused(tester, find.text('Switch')), isTrue);
    await _press(tester, LogicalKeyboardKey.arrowDown);
    expect(_focused(tester, find.text('Right')), isTrue);
    await _press(tester, LogicalKeyboardKey.arrowUp);
    await _press(tester, LogicalKeyboardKey.arrowUp);
    expect(_focused(tester, find.text('Back')), isTrue);
  });

  testWidgets('holding down goes through a whole list before leaving it', (
    tester,
  ) async {
    await tester.binding.setSurfaceSize(const Size(400, 300));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await tester.pumpWidget(
      MaterialApp(
        builder: (context, child) => TvRemote(child: child!),
        home: Scaffold(
          body: Column(
            children: [
              Expanded(
                child: ListView.builder(
                  itemCount: 40,
                  itemExtent: 120,
                  itemBuilder: (_, i) => TextButton(
                    autofocus: i == 0,
                    onPressed: () {},
                    child: Text('Row $i'),
                  ),
                ),
              ),
              TextButton(onPressed: () {}, child: const Text('Cancel')),
            ],
          ),
        ),
      ),
    );
    await tester.pump();
    await tester.pump();

    final cancel = find.text('Cancel');
    var presses = 0;
    while (!_focused(tester, cancel) && presses < 400) {
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
      await tester.pump(const Duration(milliseconds: 50));
      presses++;
      if (_focused(tester, cancel)) break;
    }
    expect(presses, greaterThanOrEqualTo(40));
    await tester.pumpAndSettle();
    await _press(tester, LogicalKeyboardKey.arrowUp);
    expect(_focused(tester, find.text('Row 39')), isTrue);
  });

  testWidgets('a list inside a scrolling page is not skipped', (tester) async {
    TextButton button(String name) =>
        TextButton(onPressed: () {}, child: Text(name));
    await tester.pumpWidget(
      MaterialApp(
        builder: (context, child) => TvRemote(child: child!),
        home: Scaffold(
          body: SingleChildScrollView(
            child: Column(
              children: [
                button('Search'),
                SizedBox(
                  height: 100,
                  child: ListView(children: [button('App 1'), button('App 2')]),
                ),
                button('Custom'),
              ],
            ),
          ),
        ),
      ),
    );
    await tester.pump();
    await tester.pump();
    for (final name in ['Search', 'App 1', 'App 2', 'Custom']) {
      expect(_focused(tester, find.text(name)), isTrue, reason: name);
      await _press(tester, LogicalKeyboardKey.arrowDown);
    }
  });

  testWidgets('focus moves on when the focused control goes away', (
    tester,
  ) async {
    late StateSetter update;
    var showFirst = true;
    await tester.pumpWidget(
      MaterialApp(
        builder: (context, child) => TvRemote(child: child!),
        home: Scaffold(
          body: StatefulBuilder(
            builder: (context, setState) {
              update = setState;
              return Column(
                children: [
                  if (showFirst)
                    TextButton(
                      autofocus: true,
                      onPressed: () {},
                      child: const Text('First'),
                    ),
                  TextButton(onPressed: () {}, child: const Text('Second')),
                ],
              );
            },
          ),
        ),
      ),
    );
    await tester.pump();
    expect(_focused(tester, find.text('First')), isTrue);
    update(() => showFirst = false);
    await tester.pump();
    await tester.pump();
    await tester.pump();
    expect(_focused(tester, find.text('Second')), isTrue);
  });

  testWidgets('a remote reaches every tab, and Back returns to Connect', (
    tester,
  ) async {
    TvMode.active = true;
    addTearDown(() => TvMode.active = false);
    await tester.binding.setSurfaceSize(const Size(960, 540));
    addTearDown(() => tester.binding.setSurfaceSize(null));

    await tester.pumpWidget(
      ChoriConnectApp(
        clientOverride: _IdleCore(),
        isMobileOverride: true,
      ),
    );
    final button = find.byKey(const ValueKey('power_connect_button'));
    for (var i = 0; i < 60 && button.evaluate().isEmpty; i++) {
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 20)),
      );
      await tester.pump(const Duration(milliseconds: 20));
    }
    await tester.pump();
    await tester.pump();
    int tab() => tester
        .widget<ChoriGlassBottomNav>(find.byType(ChoriGlassBottomNav))
        .currentIndex;

    expect(
      _focused(
        tester,
        find.descendant(
          of: button,
          matching: find.byType(Row),
        ),
      ),
      isTrue,
    );

    await _press(tester, LogicalKeyboardKey.arrowDown);
    await _press(tester, LogicalKeyboardKey.arrowRight);
    await _press(tester, LogicalKeyboardKey.select);
    expect(tab(), 2);

    // Down has nowhere to go from the bottom bar.
    await _press(tester, LogicalKeyboardKey.arrowDown);
    expect(_focused(tester, find.text('Settings').last), isTrue);

    final rules = find.text('Rules & Geo Databases');
    await tester.ensureVisible(rules);
    Focus.of(tester.element(rules)).requestFocus();
    await tester.pump(const Duration(milliseconds: 400));
    await _press(tester, LogicalKeyboardKey.select);
    await tester.pump();
    expect(
      _focused(tester, find.byIcon(Icons.arrow_back_rounded)),
      isTrue,
    );
    await tester.binding.handlePopRoute();
    await tester.pump(const Duration(milliseconds: 400));
    await tester.pump();
    expect(tab(), 2);
    expect(_focused(tester, rules), isTrue);

    await tester.binding.handlePopRoute();
    await tester.pump(const Duration(milliseconds: 400));
    expect(tab(), 1);
  });

  testWidgets('the Logs page opens from Settings and closes again', (
    tester,
  ) async {
    await tester.pumpWidget(
      ChoriConnectApp(clientOverride: _IdleCore(), isMobileOverride: false),
    );
    Future<void> settle() async {
      for (var i = 0; i < 6; i++) {
        await tester.pump(const Duration(milliseconds: 100));
      }
    }

    final nav = find.byKey(const ValueKey('nav_settings'));
    for (var i = 0; i < 60 && nav.evaluate().isEmpty; i++) {
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 20)),
      );
      await tester.pump(const Duration(milliseconds: 20));
    }
    final row = find.byKey(const ValueKey('open_logs_row'));
    final page = find.byType(LogsPage);
    await tester.tap(nav);
    await settle();
    for (final leave in [
      () => tester.tap(find.byKey(const ValueKey('logs_back_button'))),
      () => tester.tap(nav),
      () => tester.binding.handlePopRoute(),
    ]) {
      await tester.ensureVisible(row);
      await settle();
      await tester.tap(row);
      await settle();
      expect(page, findsOneWidget);
      expect(find.text('10:00:00.000 hello'), findsOneWidget);
      await leave();
      await settle();
      expect(page, findsNothing);
    }
  });
}
