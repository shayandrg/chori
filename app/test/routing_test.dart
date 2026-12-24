import 'dart:convert';
import 'dart:io';

import 'package:chori_connect/models/models.dart';
import 'package:chori_connect/services/app_storage.dart';
import 'package:chori_connect/theme/app_theme.dart';
import 'package:chori_connect/widgets/glass.dart';
import 'package:chori_connect/widgets/routing_page.dart';
import 'package:chori_connect/widgets/app_picker.dart';
import 'package:flutter/gestures.dart';
import 'package:flutter/services.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  const tray = MethodChannel('dev.choriconnect/desktop_tray');
    final png = base64Decode(
      'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=',
    );
  void mockIcons(WidgetTester tester) {
    final messenger = tester.binding.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(tray, (call) async =>
        call.arguments == 'notes.exe' ? png : null);
    addTearDown(() => messenger.setMockMethodCallHandler(tray, null));
  }

  testWidgets('Compact picker keeps search separate from custom app names', (tester) async {
    mockIcons(tester);
    tester.view.physicalSize = const Size(360, 640);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    await tester.pumpWidget(MaterialApp(
      theme: ChoriTheme.build(Brightness.dark),
      home: MediaQuery(
        data: const MediaQueryData(
          size: Size(360, 640),
          viewInsets: EdgeInsets.only(bottom: 300),
        ),
        child: ProcessPickerDialog(
          onFetchProcesses: () async => const [RunningProcess(name: 'notes.exe')],
        ),
      ),
    ));
    await tester.pumpAndSettle();
    expect(find.byType(SliverGrid), findsOneWidget);
    await tester.enterText(find.byType(TextField).first, 'music');
    await tester.pumpAndSettle();
    expect(find.text('No apps found'), findsOneWidget);
    expect(tester.widget<ElevatedButton>(find.byType(ElevatedButton)).onPressed, isNull);
    await tester.enterText(find.byKey(const ValueKey('custom_app_name')), 'music.exe');
    await tester.pumpAndSettle();
    expect(find.text('Add (1)'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('Windows picker normalizes paths and only caches successful icons',
      (tester) async {
    const channel = MethodChannel('dev.choriconnect/desktop_tray');
    final messenger = tester.binding.defaultBinaryMessenger;
    final requests = <String>[];
    messenger.setMockMethodCallHandler(channel, (call) async {
      expect(call.method, 'appIcon');
      requests.add(call.arguments as String);
      return requests.length == 1 ? null : png;
    });
    addTearDown(() => messenger.setMockMethodCallHandler(channel, null));

    const name = 'icon-test.exe';
    const process = RunningProcess(name: name, exePath: 'C:/Test Apps/$name');
    Future<List<RunningProcess>> fetch() async => const [process];
    Future<void> show(Widget child) async {
      await tester.pumpWidget(MaterialApp(
        theme: ChoriTheme.build(Brightness.dark),
        home: Scaffold(body: child),
      ));
      await tester.pumpAndSettle();
    }

    await show(ProcessPickerDialog(onFetchProcesses: fetch));
    expect(requests, [r'C:\Test Apps\icon-test.exe']);
    final box = SelectedAppsBox(
      apps: const [name],
      onChanged: (_) {},
      onFetchProcesses: fetch,
    );
    await show(box);
    expect(find.byType(Image), findsOneWidget);
    final asked = requests.length;
    await show(ProcessPickerDialog(onFetchProcesses: fetch));
    expect(find.byType(Image), findsOneWidget);
    await show(box);
    expect(find.byType(Image), findsOneWidget);
    expect(requests.length, asked);
  }, skip: !Platform.isWindows);

  testWidgets('A closed app keeps its icon', (tester) async {
    final messenger = tester.binding.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(tray, (call) async => const [
      r'C:\Closed\closed-test.exe',
      r'shell:AppsFolder\Store_1!App',
    ].contains(call.arguments) ? png : null);
    addTearDown(() => messenger.setMockMethodCallHandler(tray, null));
    var found = const <RunningProcess>[];
    await tester.pumpWidget(MaterialApp(
      theme: ChoriTheme.build(Brightness.dark),
      home: Scaffold(body: SelectedAppsBox(
        apps: const ['closed-test.exe', 'store-test.exe', 'gone-test.exe'],
        onChanged: (_) {},
        onFetchProcesses: () async => found,
      )),
    ));
    await tester.pumpAndSettle();
    expect(find.byType(Image), findsNothing);
    // The core answers late.
    found = const [
      RunningProcess(name: 'closed-test.exe', exePath: 'C:/Closed/closed-test.exe', count: 0),
      RunningProcess(
        name: 'Store-Test.exe',
        exePath: 'C:/Store/store-test.exe',
        icon: r'shell:AppsFolder\Store_1!App',
        count: 0,
      ),
    ];
    await tester.pump(const Duration(seconds: 3));
    await tester.pumpAndSettle();
    expect(find.byType(Image), findsNWidgets(2));
    expect(find.text('G'), findsOneWidget);
  }, skip: !Platform.isWindows);

  testWidgets('Picker keeps the order of the core and names closed apps', (tester) async {
    mockIcons(tester);
    await tester.pumpWidget(MaterialApp(
      theme: ChoriTheme.build(Brightness.dark),
      home: ProcessPickerDialog(onFetchProcesses: () async => const [
        RunningProcess(name: 'olk.exe', label: 'Outlook', exePath: 'C:/Mail/olk.exe', group: 'open'),
        RunningProcess(name: 'zed.exe', label: 'Zed Mail', exePath: 'C:/Zed/zed.exe', count: 0, group: 'recent'),
        RunningProcess(
          name: 'code.exe',
          label: 'Code Editor',
          exePath: 'C:/Code/code.exe',
          count: 0,
          helpers: [
            RunningProcess(name: 'tray.exe', label: 'Code Tray', count: 0),
            RunningProcess(name: 'lsp.exe', count: 0),
          ],
        ),
        RunningProcess(name: 'tray.exe', label: 'Code Tray', count: 0),
        RunningProcess(name: 'lsp.exe', count: 0),
        RunningProcess(name: 'agent.exe', exePath: 'C:/Agent/agent.exe'),
        RunningProcess(name: 'audiodg.exe'),
      ]),
    ));
    await tester.pumpAndSettle();
    final tips = [
      for (final tip in tester.widgetList<Tooltip>(find.descendant(
        of: find.byType(SliverGrid),
        matching: find.byType(Tooltip),
      )))
        if (!tip.message!.startsWith('Also')) tip.message,
    ];
    expect(tips, [
      'Outlook\nolk.exe',
      'Zed Mail\nzed.exe',
      'Code Editor\ncode.exe',
      'Code Tray\ntray.exe',
      'agent.exe',
      'audiodg.exe',
    ]);
    double top(String text) => tester.getTopLeft(find.text(text)).dy;
    expect(top('Open'), lessThan(top('Recently used')));
    expect(top('Recently used'), lessThan(top('Other apps')));
    expect(tester.getCenter(find.byTooltip('Zed Mail\nzed.exe')).dy,
        allOf(greaterThan(top('Recently used')), lessThan(top('Other apps'))));
    // An app comes first when its name matches, not only its folder.
    await tester.enterText(find.byType(TextField).first, 'agent');
    await tester.pumpAndSettle();
    expect(find.byTooltip('agent.exe'), findsOneWidget);
    expect(find.text('Other apps'), findsNothing);
    expect(find.byTooltip('Outlook\nolk.exe'), findsNothing);
    await tester.enterText(find.byType(TextField).first, 'mail');
    await tester.pumpAndSettle();
    expect(tester.getCenter(find.byTooltip('Zed Mail\nzed.exe')).dx,
        lessThan(tester.getCenter(find.byTooltip('Outlook\nolk.exe')).dx));
    await tester.tap(find.byTooltip('List view'));
    await tester.enterText(find.byType(TextField).first, '');
    await tester.pumpAndSettle();
    expect(tester.getCenter(find.text('Outlook')).dy,
        lessThan(tester.getCenter(find.text('Code Editor')).dy));
    await tester.enterText(find.byType(TextField).first, 'outl');
    await tester.pumpAndSettle();
    expect(find.byType(CheckboxListTile), findsOneWidget);
    expect(find.text('Outlook'), findsOneWidget);
    expect(find.text('olk.exe'), findsOneWidget);
    await tester.tap(find.text('Outlook'));
    await tester.pumpAndSettle();
    expect(find.text('Add (1)'), findsOneWidget);
  });

  testWidgets('System apps show only when asked for, in their own section', (tester) async {
    mockIcons(tester);
    tester.view.physicalSize = const Size(433, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(MaterialApp(
      theme: ChoriTheme.build(Brightness.dark),
      home: ProcessPickerDialog(onFetchProcesses: () async => const [
        RunningProcess(name: 'chat.exe', label: 'Chat', group: 'open'),
        RunningProcess(name: 'mail.exe', label: 'Mail', count: 0),
        RunningProcess(name: 'tool.exe', exePath: 'C:/Kit/tool.exe'),
        RunningProcess(
          name: 'explorer.exe',
          label: 'Files',
          group: 'system',
          helpers: [RunningProcess(name: 'tool.exe', exePath: 'C:/Kit/tool.exe')],
        ),
        RunningProcess(name: 'time.exe', label: 'Clock', count: 0, group: 'system'),
        RunningProcess(name: 'daemon.exe', group: 'background'),
      ]),
    ));
    await tester.pumpAndSettle();
    final box = find.byKey(const ValueKey('show_system_apps'));
    expect(tester.widget<CheckboxListTile>(box).value, isFalse);
    expect(find.text('Clock'), findsNothing);
    expect(find.text('System apps'), findsNothing);
    expect(find.text('daemon'), findsNothing);
    // The hidden app that brings it along must not hide it too.
    expect(find.text('tool'), findsOneWidget);
    await tester.enterText(find.byType(TextField).first, 'clock');
    await tester.pumpAndSettle();
    expect(find.text('Only hidden apps match'), findsOneWidget);
    await tester.enterText(find.byType(TextField).first, 'nothing');
    await tester.pumpAndSettle();
    expect(find.text('No apps found'), findsOneWidget);
    await tester.enterText(find.byType(TextField).first, '');

    await tester.tap(box);
    await tester.pumpAndSettle();
    double top(String text) => tester.getTopLeft(find.text(text)).dy;
    expect(top('Other apps'), lessThan(top('System apps')));
    expect(top('Mail'), lessThan(top('System apps')));
    expect(top('Files'), greaterThan(top('System apps')));
    await tester.scrollUntilVisible(find.text('daemon'), 40, scrollable: find.descendant(
        of: find.byType(CustomScrollView), matching: find.byType(Scrollable)));
    await tester.pumpAndSettle();
    expect(top('Background programs'), greaterThan(top('Clock')));
    expect(top('daemon'), greaterThan(top('Background programs')));
    await tester.tap(find.text('Clock'));
    await tester.pumpAndSettle();
    await tester.tap(box);
    await tester.pumpAndSettle();
    expect(find.text('Files'), findsNothing);
    expect(find.text('Clock'), findsOneWidget); // it is selected
    expect(find.text('Add (1)'), findsOneWidget);
  });

  testWidgets('Long app names keep every square the same size', (tester) async {
    mockIcons(tester);
    addTearDown(tester.view.reset);
    tester.view.devicePixelRatio = 1;
    const names = [
      'Ed',
      'Application Verifier (X64), Application Verifier (WOW), Windows PowerShell (x86)',
      'averyveryveryveryverylongnamewithoutanyspaceinit',
    ];
    for (final (width, scale) in [(360.0, 1.0), (433.0, 1.0), (433.0, 2.0)]) {
      tester.view.physicalSize = Size(width, 740);
      await tester.pumpWidget(MaterialApp(
        key: UniqueKey(),
        theme: ChoriTheme.build(Brightness.dark),
        builder: (context, child) => MediaQuery(
          data: MediaQuery.of(context).copyWith(textScaler: TextScaler.linear(scale)),
          child: child!,
        ),
        home: ProcessPickerDialog(onFetchProcesses: () async => [
          for (final (i, name) in names.indexed)
            RunningProcess(name: '$i.exe', label: name, helpers: const [RunningProcess(name: 'h.exe')]),
          const RunningProcess(name: 'Tool.EXE'),
        ]),
      ));
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull);
      expect(find.text('Tool'), findsOneWidget);
      final squares = [
        for (final (i, name) in names.indexed) tester.getRect(find.byTooltip('$name\n$i.exe')),
      ];
      for (final (i, name) in names.indexed) {
        expect(squares[i].width, moreOrLessEquals(squares.first.width));
        expect(squares[i].height, moreOrLessEquals(squares.first.height));
        final text = tester.getRect(find.text(name));
        expect(squares[i].inflate(0.01).expandToInclude(text), squares[i].inflate(0.01));
        // The circle must not cover the name.
        final circle = tester.getRect(find.descendant(
            of: find.byTooltip('$name\n$i.exe'), matching: find.byTooltip('Also includes h.exe')));
        expect(circle.bottom, lessThanOrEqualTo(text.top));
      }

      // Only a name that does not fit slides, and only under the mouse.
      final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
      await mouse.addPointer(location: Offset.zero);
      await mouse.moveTo(squares.first.center);
      await tester.pumpAndSettle();
      expect(find.text(names.first), findsOneWidget);
      await mouse.moveTo(squares[1].center);
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      final slides = find.text(names[1]);
      expect(slides, findsNWidgets(2));
      final start = tester.getRect(slides.first);
      expect(start.left, moreOrLessEquals(squares[1].left + 6, epsilon: 0.1));
      expect(start.height, lessThan(20 * scale));
      await tester.pump(const Duration(seconds: 2));
      expect(tester.getRect(slides.first).left, lessThan(start.left - 50));
      final tip = tester.getRect(find.text('${names[1]}\n1.exe'));
      expect(tip.overlaps(squares[1]), isFalse);
      expect(tester.takeException(), isNull);
      await mouse.moveTo(Offset.zero);
      await tester.pumpAndSettle();
      expect(slides, findsOneWidget);
      await mouse.removePointer();
    }
  });

  testWidgets('Names stay still when the system wants no motion', (tester) async {
    mockIcons(tester);
    const name = 'An app with a name that is much too long for its square';
    await tester.pumpWidget(MaterialApp(
      theme: ChoriTheme.build(Brightness.dark),
      builder: (context, child) => MediaQuery(
        data: MediaQuery.of(context).copyWith(disableAnimations: true),
        child: child!,
      ),
      home: ProcessPickerDialog(
          onFetchProcesses: () async => const [RunningProcess(name: 'a.exe', label: name)]),
    ));
    await tester.pumpAndSettle();
    final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
    await mouse.addPointer(location: Offset.zero);
    await mouse.moveTo(tester.getCenter(find.text(name)));
    await tester.pumpAndSettle();
    expect(find.text(name), findsOneWidget);
    await mouse.removePointer();
  });

  const server = RunningProcess(
    name: 'language_server.exe',
    exePath: 'C:/Programs/antigravity/resources/bin/language_server.exe',
  );
  const editor = RunningProcess(
    name: 'Antigravity.exe',
    exePath: 'C:/Programs/antigravity/Antigravity.exe',
    helpers: [
      server,
      RunningProcess(name: 'crash.exe', exePath: 'C:/Programs/antigravity/crash.exe'),
    ],
  );

  testWidgets('Picker shows helpers on their app instead of on their own', (tester) async {
    mockIcons(tester);
    await tester.pumpWidget(MaterialApp(
      theme: ChoriTheme.build(Brightness.dark),
      home: ProcessPickerDialog(onFetchProcesses: () async => const [
        editor,
        RunningProcess(name: 'crash.exe', exePath: 'C:/Programs/antigravity/crash.exe'),
        server,
        RunningProcess(name: 'notes.exe'),
      ]),
    ));
    await tester.pumpAndSettle();
    final grid = find.byType(SliverGrid);
    Finder tile(String name) => find.descendant(of: grid, matching: find.byTooltip(name));
    expect(tile('Antigravity.exe'), findsOneWidget);
    expect(tile('notes.exe'), findsOneWidget);
    expect(tile('language_server.exe'), findsNothing);
    expect(find.text('+2'), findsOneWidget);

    await tester.tap(find.text('+2'));
    await tester.pumpAndSettle();
    expect(find.text('Included with Antigravity.exe'), findsOneWidget);
    expect(find.text('language_server.exe'), findsOneWidget);
    expect(find.text(Platform.isWindows ? r'resources\bin' : 'resources/bin'), findsOneWidget);
    expect(find.text('Same folder'), findsOneWidget);
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pumpAndSettle();
    expect(find.text('Included with Antigravity.exe'), findsNothing);
    expect(find.text('Add'), findsOneWidget, reason: 'the badge selected the app');

    final search = find.byType(TextField).first;
    await tester.enterText(search, 'antigravity');
    await tester.pumpAndSettle();
    expect(tile('Antigravity.exe'), findsOneWidget);
    expect(tile('language_server.exe'), findsNothing);
    await tester.enterText(search, 'language');
    await tester.pumpAndSettle();
    expect(tile('Antigravity.exe'), findsOneWidget);
    expect(tile('language_server.exe'), findsOneWidget);
    await tester.enterText(search, '');
    await tester.tap(find.byTooltip('List view'));
    await tester.pumpAndSettle();
    expect(find.text('+2'), findsOneWidget);
    expect(find.byType(CheckboxListTile), findsNWidgets(2));
    expect(tester.takeException(), isNull);
  }, skip: Platform.isAndroid);

  testWidgets('Selected apps keep showing what comes with them', (tester) async {
    mockIcons(tester);
    var running = const <RunningProcess>[];
    await tester.pumpWidget(MaterialApp(
      theme: ChoriTheme.build(Brightness.light),
      home: Scaffold(body: SelectedAppsBox(
        apps: const ['antigravity', 'notes.exe'],
        onChanged: (_) {},
        onFetchProcesses: () async => running,
      )),
    ));
    await tester.pumpAndSettle();
    expect(find.text('+2'), findsNothing);
    // The core answers late.
    running = const [editor, server, RunningProcess(name: 'notes.exe')];
    await tester.pump(const Duration(seconds: 3));
    await tester.pumpAndSettle();
    expect(find.text('+2'), findsOneWidget);
    // The app closes, and its helpers with it.
    running = const [
      RunningProcess(name: 'Antigravity.exe', exePath: 'C:/Programs/antigravity/Antigravity.exe', count: 0),
      RunningProcess(name: 'notes.exe'),
    ];
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
    await tester.pumpAndSettle();
    await tester.tap(find.text('+2'));
    await tester.pumpAndSettle();
    expect(find.text('language_server.exe'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  test('Helpers of a running program are read', () {
    final app = RunningProcess.fromJson(const {
      'name': 'Antigravity.exe',
      'label': 'Antigravity',
      'icon': 'shell:x',
      'count': 0,
      'helpers': [{'name': 'language_server.exe', 'exePath': 'C:/a/b.exe', 'count': 1}],
    });
    expect([app.shownName, app.icon, app.count], ['Antigravity', 'shell:x', 0]);
    expect(app.helpers.single.name, 'language_server.exe');
    expect(RunningProcess.fromJson(const {'name': 'a.exe'}).helpers, isEmpty);
  });

  testWidgets('Selected apps shortcut adds, deduplicates and removes apps', (tester) async {
    mockIcons(tester);
    var apps = <String>[];
    await tester.pumpWidget(MaterialApp(
      theme: ChoriTheme.build(Brightness.dark),
      home: Scaffold(body: StatefulBuilder(
        builder: (_, update) => RoutingPage(
          routing: RoutingConfig.defaultIranDirect(),
          geoDataConfig: const GeoDataConfig(),
          geoStatus: const GeoDataStatus(hasGeoip: true, hasGeosite: true),
          currentMode: TunnelMode.selectedApps,
          selectedApps: apps,
          onSelectedAppsChanged: (next) => update(() => apps = next),
          onRoutingChanged: (_) => fail('Edited saved rules'),
          onGeoConfigChanged: (_) {},
          onUpdateGeoNow: () async {},
          onFetchProcesses: () async => const [RunningProcess(name: 'chat.exe')],
        ),
      )),
    ));
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('selected_apps_direct_banner')), findsOneWidget);
    expect(find.byKey(const ValueKey('process_vpn_required_banner')), findsNothing);
    final banner = find.byKey(const ValueKey('selected_apps_direct_banner'));
    final message = find.descendant(of: banner, matching: find.byType(Text));
    expect(tester.getCenter(message).dy, closeTo(tester.getCenter(banner).dy, 0.5));
    final fallback = find.text('All other traffic');
    expect(tester.getTopLeft(banner).dy, greaterThan(tester.getBottomLeft(fallback).dy));
    final add = find.byTooltip('Add apps');
    await Scrollable.ensureVisible(tester.element(add), alignment: 0.5);
    await tester.tap(add);
    await tester.pumpAndSettle();
    await tester.tap(find.descendant(
      of: find.byType(SliverGrid), matching: find.byTooltip('chat.exe'),
    ));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Add (1)'));
    await tester.pumpAndSettle();
    expect(apps, ['chat.exe']);
    await tester.tap(find.text('Selected apps'));
    await tester.tap(find.byKey(const ValueKey('chat.exe')));
    await tester.pumpAndSettle();
    expect(find.byType(ProcessPickerDialog), findsNothing);
    final plus = find.ancestor(of: find.byIcon(Icons.add_rounded), matching: find.byType(InkWell));
    expect(tester.widget<InkWell>(plus.first).mouseCursor, SystemMouseCursors.click);
    await tester.tap(add);
    await tester.pumpAndSettle();
    await tester.tap(find.descendant(
      of: find.byType(SliverGrid), matching: find.byTooltip('chat.exe'),
    ));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('List view'));
    await tester.pumpAndSettle();
    expect(tester.widget<CheckboxListTile>(find.byType(CheckboxListTile)).value, isTrue);
    await tester.enterText(find.byKey(const ValueKey('custom_app_name')), 'music.exe');
    await tester.pumpAndSettle();
    await tester.tap(find.text('Add (2)'));
    await tester.pumpAndSettle();
    expect(apps, ['chat.exe', 'music.exe']);
    final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
    await mouse.addPointer();
    await mouse.moveTo(tester.getCenter(find.byKey(const ValueKey('chat.exe'))));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('Remove chat.exe'));
    await tester.pumpAndSettle();
    expect(apps, ['music.exe']);
    await mouse.removePointer();
  });

  test('Selected apps uses a final proxy rule without editing saved routing', () {
    const saved = AppStateData(
      selectedMode: TunnelMode.selectedApps,
      selectedApps: ['chat.exe'],
    );
    final state = AppStateData.fromJson(saved.toJson());
    expect(state.selectedMode, TunnelMode.selectedApps);
    expect(state.selectedMode.transport, TunnelMode.tun);
    expect(state.selectedMode.subtitle, 'Tunnel only your selected apps');
    final base = state.settings.routing;
    final active = base.forMode(state.selectedMode, state.selectedApps);
    expect(active.rules.take(base.rules.length), base.rules);
    expect(active.rules.last.processes, ['chat.exe']);
    expect(active.rules.last.action, RoutingAction.proxy);
    expect(active.finalAction, RoutingAction.direct);
    expect(base.forMode(state.selectedMode, []).rules, base.rules);
    expect(base.forMode(TunnelMode.tun, state.selectedApps), same(base));
    expect(base.finalAction, RoutingAction.proxy);
  });

  test('AppSettingsData defaults to single iran rule and Chocolate4U 24h auto-update', () {
    const settings = AppSettingsData();
    expect(settings.routing.domainStrategy, 'IPIfNonMatch');
    expect(settings.routing.finalAction, RoutingAction.proxy);
    expect(settings.routing.rules.length, 1);

    final iranRule = settings.routing.rules.first;
    expect(iranRule.name, 'iran');
    expect(iranRule.enabled, isTrue);
    expect(iranRule.action, RoutingAction.direct);
    expect(iranRule.domains, ['geosite:ir']);
    expect(iranRule.ips, ['geoip:ir']);

    expect(settings.geoDataConfig.providerId, 'chocolate4u');
    expect(settings.geoDataConfig.autoUpdateHours, 24);

    final roundTrip = AppStateData.fromJson(
      const AppStateData(settings: settings).toJson(),
    );
    expect(roundTrip.settings.routing.rules.length, 1);
    expect(roundTrip.settings.routing.rules.first.name, 'iran');
    expect(roundTrip.settings.geoDataConfig.providerId, 'chocolate4u');
  });

  test('RoutingRule parses v2rayN JSON format cleanly', () {
    final rule = RoutingRule.fromJson({
      'remarks': 'iran',
      'outboundTag': 'direct',
      'domain': ['geosite:ir'],
      'ip': ['geoip:ir'],
      'process': ['Telegram.exe'],
      'enabled': true,
    });
    expect(rule.name, 'iran');
    expect(rule.action, RoutingAction.direct);
    expect(rule.domains, ['geosite:ir']);
    expect(rule.ips, ['geoip:ir']);
    expect(rule.processes, ['Telegram.exe']);
    expect(rule.hasProcessRule, isTrue);
  });

  test('RoutingConfig.fromJson migrates legacy Block Ads and split Iran presets into one iran rule', () {
    final migrated = RoutingConfig.fromJson({
      'presetId': 'iran_direct',
      'domainStrategy': 'IPIfNonMatch',
      'finalAction': 'proxy',
      'rules': [
        {
          'id': 'preset-block-ads',
          'name': 'Block Ads',
          'enabled': true,
          'action': 'block',
          'domains': ['geosite:category-ads-all'],
          'systemPreset': true,
        },
        {
          'id': 'preset-iran-domains',
          'name': 'Iranian Websites (Direct)',
          'enabled': true,
          'action': 'direct',
          'domains': ['geosite:ir'],
          'systemPreset': true,
        },
        {
          'id': 'preset-iran-ips',
          'name': 'Iranian IPs & Banks (Direct)',
          'enabled': true,
          'action': 'direct',
          'ips': ['geoip:ir'],
          'systemPreset': true,
        },
        {
          'id': 'user-custom-1',
          'name': 'Work',
          'enabled': true,
          'action': 'direct',
          'domains': ['company.com'],
        },
      ],
    });

    expect(migrated.presetId, 'custom');
    expect(migrated.rules.length, 2);
    expect(migrated.rules[0].id, 'default-iran');
    expect(migrated.rules[0].name, 'iran');
    expect(migrated.rules[0].domains, ['geosite:ir']);
    expect(migrated.rules[0].ips, ['geoip:ir']);
    expect(migrated.rules[0].action, RoutingAction.direct);
    expect(migrated.rules[1].id, 'user-custom-1');
    expect(migrated.rules[1].name, 'Work');
  });

  testWidgets('RoutingPage shows unified iran rule, divided rule editor, VPN warning, and geo update', (
    WidgetTester tester,
  ) async {
    await tester.binding.setSurfaceSize(const Size(720, 820));
    addTearDown(() => tester.binding.setSurfaceSize(null));

    RoutingConfig routing = RoutingConfig.defaultIranDirect();
    GeoDataConfig geoCfg = const GeoDataConfig();
    TunnelMode mode = TunnelMode.localProxy;
    bool updatedGeo = false;

    await tester.pumpWidget(
      MaterialApp(
        theme: ChoriTheme.build(Brightness.dark),
        home: Scaffold(
          body: StatefulBuilder(
            builder: (context, setState) {
            return RoutingPage(
              routing: routing,
              geoDataConfig: geoCfg,
              geoStatus: const GeoDataStatus(
                hasGeoip: true,
                hasGeosite: true,
                geoipSize: 36324,
                geositeSize: 1941391,
                isSeededLite: true,
              ),
              currentMode: mode,
              onRoutingChanged: (next) => setState(() => routing = next),
              onGeoConfigChanged: (next) => setState(() => geoCfg = next),
              onUpdateGeoNow: () async {
                updatedGeo = true;
              },
              onFetchProcesses: () async => const [
                RunningProcess(name: 'Discord.exe', exePath: 'C:/Apps/Discord.exe'),
              ],
              onSwitchToVpnMode: () async => setState(() => mode = TunnelMode.tun),
              );
            },
          ),
        ),
      ),
    );

    expect(find.text('iran'), findsOneWidget);
    expect(find.text('Block Ads'), findsNothing);
    expect(find.text('Preset'), findsNothing);
    expect(find.byKey(const ValueKey('process_vpn_required_banner')), findsNothing);

    // Open Add Rule dialog and verify section order & removed chips
    await tester.tap(find.byKey(const ValueKey('add_routing_rule_button')));
    await tester.pumpAndSettle();

    expect(find.text('geosite:telegram'), findsNothing);
    expect(find.text('geosite:youtube'), findsNothing);
    expect(find.text('geosite:openai'), findsNothing);
    expect(find.text('bittorrent'), findsNothing);

    final domainY = tester.getTopLeft(find.byKey(const ValueKey('editor_section_domain'))).dy;
    final ipY = tester.getTopLeft(find.byKey(const ValueKey('editor_section_ip'))).dy;
    final portY = tester.getTopLeft(find.byKey(const ValueKey('editor_section_port'))).dy;
    final processY = tester.getTopLeft(find.byKey(const ValueKey('editor_section_process'))).dy;
    final protocolY = tester.getTopLeft(find.byKey(const ValueKey('editor_section_protocol'))).dy;
    expect(ipY, greaterThan(domainY));
    expect(portY, greaterThan(ipY));
    expect(processY, greaterThan(portY));
    expect(protocolY, greaterThan(processY));

    final procField = find.byKey(const ValueKey('rule_process_field'));
    await tester.ensureVisible(procField);
    if (Platform.isWindows || Platform.isLinux || Platform.isMacOS) {
      final pickBtn = find.byKey(const ValueKey('pick_process_button'));
      final procDesc = find.text(
        'Match app executable or folder path (like Proxifier)',
      );
      expect(
        tester.getTopLeft(pickBtn).dy,
        greaterThan(tester.getBottomLeft(procDesc).dy),
      );
      expect(
        tester.getBottomLeft(pickBtn).dy,
        lessThanOrEqualTo(tester.getTopLeft(procField).dy),
      );
    }
    expect(find.text('All'), findsOneWidget);
    expect(find.text('TCP & UDP'), findsNothing);
    await tester.enterText(procField, 'Discord.exe');
    await tester.tap(find.byKey(const ValueKey('save_routing_rule_button')));
    await tester.pumpAndSettle();

    expect(routing.hasEnabledProcessRules, isTrue);
    expect(routing.rules.first.processes, ['Discord.exe']);
    expect(find.text('VPN only'), findsOneWidget);
    expect(find.byKey(const ValueKey('process_vpn_required_banner')), findsOneWidget);

    // Verify card layout: [drag handle] [title] [badge] ... [toggle] and no arrow/trash icons on card.
    final rulesListFinder = find.byKey(const ValueKey('routing_rules_list'));
    expect(
      find.descendant(
        of: rulesListFinder,
        matching: find.byIcon(Icons.keyboard_arrow_up_rounded),
      ),
      findsNothing,
    );
    expect(
      find.descendant(
        of: rulesListFinder,
        matching: find.byIcon(Icons.keyboard_arrow_down_rounded),
      ),
      findsNothing,
    );
    expect(
      find.descendant(
        of: rulesListFinder,
        matching: find.byIcon(Icons.delete_outline_rounded),
      ),
      findsNothing,
    );

    final firstRule = routing.rules.first;
    final dragLeft = tester
        .getTopLeft(find.byKey(ValueKey('drag_rule_${firstRule.id}')))
        .dx;
    final titleFinder = find.text(firstRule.name);
    final titleRight = tester.getTopRight(titleFinder).dx;
    final badgeFinder = find.descendant(
      of: find.byKey(ValueKey('routing_rule_${firstRule.id}')),
      matching: find.text(firstRule.action.label.toUpperCase()),
    );
    final badgeLeft = tester.getTopLeft(badgeFinder).dx;
    final badgeRight = tester.getTopRight(badgeFinder).dx;
    final toggleLeft = tester
        .getTopLeft(find.byKey(ValueKey('toggle_rule_${firstRule.id}')))
        .dx;
    expect(dragLeft, lessThan(tester.getTopLeft(titleFinder).dx));
    expect(badgeLeft, greaterThan(titleRight));
    expect(toggleLeft, greaterThan(badgeRight));

    // Switching to System VPN clears the warning banner
    await tester.tap(find.text('Switch to VPN'));
    await tester.pumpAndSettle();
    expect(mode, TunnelMode.tun);
    expect(find.byKey(const ValueKey('process_vpn_required_banner')), findsNothing);

    // Drag first rule down past second rule to verify drag-and-drop reorder
    expect(routing.rules.length, 2);
    final secondRuleId = routing.rules[1].id;
    final secondRect = tester.getRect(
      find.byKey(ValueKey('routing_rule_$secondRuleId')),
    );
    final dragStart = tester.getCenter(
      find.byKey(ValueKey('drag_rule_${firstRule.id}')),
    );
    await tester.timedDragFrom(
      dragStart,
      Offset(0, secondRect.bottom - dragStart.dy + 12),
      const Duration(milliseconds: 300),
    );
    await tester.pumpAndSettle();
    expect(routing.rules[0].id, secondRuleId);
    expect(routing.rules[1].id, firstRule.id);

    // Tap existing rule -> editor shows Delete left of Cancel and Save Rule, and deletes it
    await tester.tap(find.byKey(ValueKey('routing_rule_${firstRule.id}')));
    await tester.pumpAndSettle();

    // Floating label on first input must not clip above the dialog scroll viewport.
    final scrollRect = tester.getRect(
      find.descendant(
        of: find.byType(Dialog),
        matching: find.byType(SingleChildScrollView),
      ),
    );
    final labelTop = tester.getTopLeft(find.text('Rule Name (optional)')).dy;
    expect(labelTop, greaterThanOrEqualTo(scrollRect.top));

    final deleteBtn = find.byKey(const ValueKey('delete_routing_rule_button'));
    final cancelBtn = find.text('Cancel');
    final saveBtn = find.byKey(const ValueKey('save_routing_rule_button'));
    expect(deleteBtn, findsOneWidget);
    expect(
      tester.getTopRight(deleteBtn).dx,
      lessThan(tester.getTopLeft(cancelBtn).dx),
    );
    expect(
      tester.getTopRight(cancelBtn).dx,
      lessThan(tester.getTopLeft(saveBtn).dx),
    );

    await tester.tap(deleteBtn);
    await tester.pumpAndSettle();
    expect(routing.rules.length, 1);
    expect(routing.rules.first.id, secondRuleId);

    // Scroll to Geo Databases section and click Update Now
    final updateBtn = find.byKey(const ValueKey('update_geodata_button'));
    await tester.dragUntilVisible(
      updateBtn,
      find.byKey(const ValueKey('routing_page_list')),
      const Offset(0, -200),
    );
    await tester.ensureVisible(updateBtn);
    await tester.pumpAndSettle();
    await tester.tap(updateBtn);
    await tester.pumpAndSettle();
    expect(updatedGeo, isTrue);
  });

  testWidgets('RoutingPage uses transparent shell header without nested StatusLight', (
    WidgetTester tester,
  ) async {
    bool backed = false;
    await tester.pumpWidget(
      MaterialApp(
        theme: ChoriTheme.build(Brightness.dark),
        home: RoutingPage(
          routing: RoutingConfig.defaultIranDirect(),
          geoDataConfig: const GeoDataConfig(),
          geoStatus: const GeoDataStatus(hasGeoip: true, hasGeosite: true),
          currentMode: TunnelMode.tun,
          onBack: () => backed = true,
          onRoutingChanged: (_) {},
          onGeoConfigChanged: (_) {},
          onUpdateGeoNow: () async {},
          onFetchProcesses: () async => const [],
        ),
      ),
    );
    await tester.pump();

    expect(find.byKey(const ValueKey('routing_header')), findsOneWidget);
    expect(find.byType(StatusLight), findsNothing);
    await tester.tap(find.byKey(const ValueKey('routing_back_button')));
    await tester.pump();
    expect(backed, isTrue);
  });

  testWidgets('Builtin iran rule is locked against edit/delete and only toggles on/off', (
    WidgetTester tester,
  ) async {
    await tester.binding.setSurfaceSize(const Size(720, 820));
    addTearDown(() => tester.binding.setSurfaceSize(null));

    RoutingConfig routing = RoutingConfig.defaultIranDirect();

    await tester.pumpWidget(
      MaterialApp(
        theme: ChoriTheme.build(Brightness.dark),
        home: Scaffold(
          body: StatefulBuilder(
            builder: (context, setState) {
              return RoutingPage(
                routing: routing,
                geoDataConfig: const GeoDataConfig(),
                geoStatus: const GeoDataStatus(hasGeoip: true, hasGeosite: true),
                currentMode: TunnelMode.tun,
                onRoutingChanged: (next) => setState(() => routing = next),
                onGeoConfigChanged: (_) {},
                onUpdateGeoNow: () async {},
                onFetchProcesses: () async => const [],
              );
            },
          ),
        ),
      ),
    );

    expect(find.byKey(const ValueKey('lock_rule_default-iran')), findsOneWidget);
    expect(find.byKey(const ValueKey('drag_rule_default-iran')), findsNothing);

    // Uses the same locked layout as Local & Everything Else:
    // [Lock] [DIRECT] [iran / summary] [Switch]
    final iranRowFinder = find.byKey(const ValueKey('routing_rule_default-iran'));
    final lockLeft = tester
        .getTopLeft(find.byKey(const ValueKey('lock_rule_default-iran')))
        .dx;
    final badgeFinder = find.descendant(
      of: iranRowFinder,
      matching: find.text('DIRECT'),
    );
    final badgeRight = tester.getTopRight(badgeFinder).dx;
    final titleLeft = tester.getTopLeft(find.text('iran')).dx;
    final switchLeft = tester
        .getTopLeft(find.byKey(const ValueKey('toggle_rule_default-iran')))
        .dx;
    expect(lockLeft, lessThan(tester.getTopLeft(badgeFinder).dx));
    expect(badgeRight, lessThan(titleLeft));
    expect(titleLeft, lessThan(switchLeft));

    // Tapping the iran row does not open the edit/delete dialog.
    await tester.tap(find.byKey(const ValueKey('routing_rule_default-iran')));
    await tester.pumpAndSettle();
    expect(find.byType(Dialog), findsNothing);
    expect(find.byKey(const ValueKey('delete_routing_rule_button')), findsNothing);

    // Switch still toggles the iran rule off and back on.
    await tester.tap(find.byKey(const ValueKey('toggle_rule_default-iran')));
    await tester.pumpAndSettle();
    expect(routing.rules.length, 1);
    expect(routing.rules.first.id, kDefaultIranRuleId);
    expect(routing.rules.first.enabled, isFalse);

    await tester.tap(find.byKey(const ValueKey('toggle_rule_default-iran')));
    await tester.pumpAndSettle();
    expect(routing.rules.first.enabled, isTrue);
  });

  test('RoutingConfig.fromJson restores missing default-iran rule as disabled', () {
    final restored = RoutingConfig.fromJson({
      'presetId': 'custom',
      'domainStrategy': 'IPIfNonMatch',
      'finalAction': 'proxy',
      'rules': [
        {
          'id': 'user-1',
          'name': 'Work',
          'enabled': true,
          'action': 'direct',
          'domains': ['company.com'],
        },
      ],
    });

    expect(restored.rules.length, 2);
    expect(restored.rules[0].id, 'user-1');
    expect(restored.rules[1].id, kDefaultIranRuleId);
    expect(restored.rules[1].name, 'iran');
    expect(restored.rules[1].enabled, isFalse);
  });

  test('directDns survives a save and reload, and stays out of JSON when empty', () {
    final cfg = RoutingConfig.defaultIranDirect().copyWith(directDns: '178.22.122.100');
    final restored = RoutingConfig.fromJson(cfg.toJson());
    expect(restored.directDns, '178.22.122.100');
    expect(RoutingConfig.defaultIranDirect().toJson().containsKey('directDns'), isFalse);
    expect(RoutingConfig.fromJson(const {}).directDns, '');
  });

  test('isValidDirectDns accepts empty, off and IP addresses only', () {
    expect(isValidDirectDns(''), isTrue);
    expect(isValidDirectDns(' off '), isTrue);
    expect(isValidDirectDns('System'), isTrue);
    expect(isValidDirectDns('192.168.1.1'), isTrue);
    expect(isValidDirectDns('2001:4860:4860::8888'), isTrue);
    expect(isValidDirectDns('dns.example.com'), isFalse);
    expect(isValidDirectDns('1.2.3'), isFalse);
  });
}
