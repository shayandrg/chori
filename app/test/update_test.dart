import 'dart:convert';
import 'dart:io';

import 'package:chori_connect/services/update_service.dart';
import 'package:chori_connect/theme/app_theme.dart';
import 'package:chori_connect/widgets/config_sheet.dart';
import 'package:chori_connect/widgets/glass.dart';
import 'package:chori_connect/widgets/update_button.dart';
import 'package:crypto/crypto.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  late HttpServer server;
  late Directory dir;
  final payload = List<int>.generate(50000, (i) => i % 251);
  var hash = '';
  var version = '';
  var serveFile = true;
  final ranges = <String?>[];

  setUp(() async {
    HttpOverrides.global = null;
    hash = sha256.convert(payload).toString();
    version = '1.10.0';
    serveFile = true;
    ranges.clear();
    dir = await Directory.systemTemp.createTemp('chori-update');
    server = await HttpServer.bind('127.0.0.1', 0);
    server.listen((req) async {
      if (req.uri.path.endsWith('latest.json')) {
        req.response.write(
          jsonEncode({
            'version': version,
            'files': {
              'windows': {'name': 'a.exe', 'sha256': hash},
            },
          }),
        );
      } else if (!serveFile) {
        req.response.statusCode = 404;
      } else {
        final range = req.headers.value('range');
        ranges.add(range);
        final from = range == null
            ? 0
            : int.parse(range.split('=')[1].split('-')[0]);
        if (from > 0) req.response.statusCode = 206;
        req.response.contentLength = payload.length - from;
        req.response.add(payload.sublist(from));
      }
      await req.response.close();
    });
  });

  tearDown(() async {
    await server.close(force: true);
    await dir.delete(recursive: true);
  });

  UpdateService service(String version, {String platform = 'windows'}) =>
      UpdateService(
        proxyPort: () => null,
        version: version,
        releasesUrl: 'http://127.0.0.1:${server.port}',
        dir: dir,
        platform: platform,
      );

  test('compares versions by number', () {
    expect(UpdateService.isNewer('1.10.0', '1.9.9'), isTrue);
    expect(UpdateService.isNewer('1.0.0', '1.0.0'), isFalse);
    expect(UpdateService.isNewer('1.0.9', '1.1.0'), isFalse);
  });

  test('downloads a newer version and resumes a partial file', () async {
    final part = File('${dir.path}/updates/1.10.0-a.exe.part');
    await part.create(recursive: true);
    await part.writeAsBytes(payload.sublist(0, 20000));
    final s = service('1.9.0');
    await s.check();
    expect(s.state.value.phase, UpdatePhase.ready);
    expect(s.state.value.version, '1.10.0');
    expect(ranges, ['bytes=20000-']);
    expect(
      await File('${dir.path}/updates/1.10.0-a.exe').readAsBytes(),
      payload,
    );
  });

  test('rejects a file with the wrong hash', () async {
    hash = 'bad';
    final s = service('1.9.0');
    await s.check();
    expect(s.state.value.phase, UpdatePhase.failed);
    expect(await Directory('${dir.path}/updates').list().isEmpty, isTrue);
  });

  test('keeps the ready update until a newer one is complete', () async {
    final s = service('1.9.0');
    await s.check();
    final ready = File('${dir.path}/updates/1.10.0-a.exe');
    version = '1.11.0';
    serveFile = false;
    await s.check();
    expect(s.state.value.phase, UpdatePhase.ready);
    expect(s.state.value.version, '1.10.0');
    expect(await ready.exists(), isTrue);

    serveFile = true;
    await s.check();
    expect(s.state.value.phase, UpdatePhase.ready);
    expect(s.state.value.version, '1.11.0');
  });

  test('does not run an installer that was swapped after the check', () async {
    final s = service('1.9.0');
    await s.check();
    await File('${dir.path}/updates/1.10.0-a.exe').writeAsString('swapped');
    serveFile = false;
    var quits = 0;
    await expectLater(
      s.install(quit: () async => quits++),
      throwsA(isA<StateError>()),
    );
    expect(quits, 0);
    expect(s.state.value.phase, isNot(UpdatePhase.ready));
    await s.check();
  });

  test('does nothing on the latest version, local build, or linux', () async {
    for (final v in ['1.10.0', '']) {
      final s = service(v);
      await s.check();
      expect(s.state.value.phase, isNot(UpdatePhase.ready));
    }
    final linux = service('1.9.0', platform: 'linux');
    await linux.check();
    expect(linux.state.value.phase, UpdatePhase.idle);
    expect(ranges, isEmpty);
  });

  test('a manual check joins a running one and reports progress', () async {
    final s = service('1.9.0');
    final seen = <UpdateState>[];
    s.state.addListener(() => seen.add(s.state.value));
    final background = s.check();
    await s.check(manual: true);
    await background;
    expect(ranges, hasLength(1));
    expect(seen.first.phase, UpdatePhase.checking);
    expect(seen.last.phase, UpdatePhase.ready);
    final progress = [for (final u in seen) ?u.progress];
    expect(progress.last, 1);
    expect(progress, [...progress]..sort());

    seen.clear();
    await s.check();
    expect(seen, isEmpty, reason: 'a finished download stays installable');
    expect(ranges, hasLength(1));
  });

  test('a manual check says what it found', () async {
    final latest = service('1.10.0');
    await latest.check(manual: true);
    expect(latest.state.value.phase, UpdatePhase.upToDate);
    expect(latest.state.value.version, '1.10.0');
    for (final s in [service(''), service('1.9.0', platform: 'linux')]) {
      await s.check(manual: true);
      expect(s.state.value.phase, UpdatePhase.available);
    }
    expect(ranges, isEmpty);
  });

  test('only a manual check reports that it could not connect', () async {
    final s = service('1.9.0');
    final joined = service('1.9.0');
    await server.close(force: true);
    await s.check();
    expect(s.state.value.phase, UpdatePhase.idle);
    await s.check(manual: true);
    expect(s.state.value.phase, UpdatePhase.failed);
    final background = joined.check();
    await joined.check(manual: true);
    await background;
    expect(joined.state.value.phase, UpdatePhase.failed);
  });

  test('a failed install can be tried again', () async {
    final s = service('1.9.0');
    await s.check();
    await File('${dir.path}/updates/1.10.0-a.exe').delete();
    await expectLater(s.install(quit: () async {}), throwsA(anything));
    // The missing file is downloaded again by itself.
    while (s.state.value.phase != UpdatePhase.ready) {
      await Future<void>.delayed(const Duration(milliseconds: 20));
    }
    expect(ranges, hasLength(2));
    expect(s.state.value.phase, UpdatePhase.ready);
  });

  testWidgets('settings button follows the updater', (tester) async {
    final state = ValueNotifier(const UpdateState(UpdatePhase.idle));
    var checks = 0;
    var installs = 0;
    tester.view.physicalSize = const Size(320, 640);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      MaterialApp(
        theme: ChoriTheme.build(Brightness.light),
        home: Scaffold(
          body: UpdateSection(
            state: state,
            currentVersion: '1.9.0',
            onCheck: () => checks++,
            onInstall: () => installs++,
          ),
        ),
      ),
    );
    final button = find.byKey(const ValueKey('settings_update_button'));
    double? spinner() => tester
        .widget<CircularProgressIndicator>(
          find.byType(CircularProgressIndicator),
        )
        .value;

    await tester.tap(button);
    expect(checks, 1);
    state.value = const UpdateState(UpdatePhase.checking);
    await tester.pump();
    expect(spinner(), isNull);

    state.value = const UpdateState(
      UpdatePhase.downloading,
      version: '1.10.0',
      progress: 0.42,
    );
    await tester.pump();
    expect(spinner(), 0.42);
    expect(find.text('42%'), findsOneWidget);
    expect(find.text('Current version: v1.9.0'), findsOneWidget);

    state.value = const UpdateState(UpdatePhase.ready, version: '1.10.0');
    await tester.pump();
    expect(find.text('Install'), findsOneWidget);
    await tester.tap(button);
    expect(installs, 1);
    expect(checks, 1);

    state.value = const UpdateState(UpdatePhase.upToDate, version: '1.9.0');
    await tester.pump();
    expect(find.text('v1.9.0 is the latest version'), findsOneWidget);
    expect(find.text('Check'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('shows the glass update bar at the top only when ready', (
    tester,
  ) async {
    final state = ValueNotifier(const UpdateState(UpdatePhase.downloading));
    var presses = 0;

    await tester.pumpWidget(
      MaterialApp(
        theme: ChoriTheme.build(Brightness.dark),
        home: Scaffold(
          body: SafeArea(
            bottom: false,
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                UpdateBar(
                  state: state,
                  onUpdate: () {
                    presses++;
                    state.value = const UpdateState(
                      UpdatePhase.installing,
                      version: '1.10.0',
                    );
                  },
                ),
                const Expanded(
                  child: Center(
                    key: ValueKey('body_content'),
                    child: Text('Body'),
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );

    expect(find.byKey(const ValueKey('update_bar')), findsNothing);
    expect(find.text('Update'), findsNothing);

    state.value = const UpdateState(UpdatePhase.ready, version: '1.10.0');
    await tester.pump();
    await tester.pumpAndSettle();

    expect(find.byKey(const ValueKey('update_bar')), findsOneWidget);
    expect(
      find.descendant(
        of: find.byKey(const ValueKey('update_bar')),
        matching: find.byType(Glass),
      ),
      findsNothing, // UpdateBar itself has key 'update_bar' on Glass
    );
    expect(
      tester.widget(find.byKey(const ValueKey('update_bar'))),
      isA<Glass>(),
    );
    expect(find.text('Update ready'), findsOneWidget);
    expect(find.text('v1.10.0 · Restart to apply'), findsOneWidget);
    expect(find.text('Update'), findsOneWidget);

    final barRect = tester.getRect(find.byKey(const ValueKey('update_bar')));
    final bodyRect = tester.getRect(find.byKey(const ValueKey('body_content')));
    expect(barRect.top, lessThan(bodyRect.top));

    await tester.tap(find.byKey(const ValueKey('update_button')));
    await tester.pump();
    expect(presses, 1);
    expect(find.text('Installing update'), findsOneWidget);
    expect(find.text('Updating...'), findsOneWidget);

    state.value = const UpdateState(UpdatePhase.ready, version: '1.10.0');
    await tester.pumpAndSettle();
    expect(find.text('Update ready'), findsOneWidget);
    expect(find.text('Update'), findsOneWidget);
  });
}
