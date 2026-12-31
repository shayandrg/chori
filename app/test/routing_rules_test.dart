import 'dart:async';
import 'dart:convert';

import 'package:chori_connect/models/models.dart';
import 'package:chori_connect/services/core_client.dart';
import 'package:chori_connect/theme/app_theme.dart';
import 'package:chori_connect/widgets/routing_page.dart';
import 'package:flutter/material.dart';
import 'package:flutter/semantics.dart';
import 'package:flutter_test/flutter_test.dart';

const _work = RoutingRule(id: 'work', name: 'Work', domains: ['work.example']);

class _Host {
  RoutingConfig routing;
  GeoDataConfig geo;
  int backs = 0;
  int saves = 0;
  bool visible = true;
  final Future<void> Function(RoutingConfig)? validate;

  _Host({
    List<RoutingRule> rules = const [_work],
    this.geo = const GeoDataConfig(),
    this.validate,
  }) : routing = RoutingConfig(rules: [...rules, kDefaultIranRule]);

  Future<void> show(WidgetTester tester) async {
    await tester.binding.setSurfaceSize(const Size(900, 2000));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await tester.pumpWidget(
      MaterialApp(
        theme: ChoriTheme.build(Brightness.dark),
        home: Scaffold(
          body: StatefulBuilder(
            builder: (_, update) => RoutingPage(
              routing: routing,
              geoDataConfig: geo,
              geoStatus: const GeoDataStatus(hasGeoip: true, hasGeosite: true),
              currentMode: TunnelMode.tun,
              visible: visible,
              onBack: () => backs++,
              onRoutingChanged: (next) => update(() {
                routing = next;
                saves++;
              }),
              onGeoConfigChanged: (next) => update(() => geo = next),
              onUpdateGeoNow: () async {},
              onFetchProcesses: () async => const [],
              onValidateRouting: validate,
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
  }
}

Finder _key(String k) => find.byKey(ValueKey(k));

Future<void> _saveRule(WidgetTester tester) async {
  await tester.tap(_key('save_routing_rule_button'));
  await tester.pumpAndSettle();
}

Future<void> _type(WidgetTester tester, String key, String text) async {
  await tester.ensureVisible(_key(key));
  await tester.enterText(_key(key), text);
}

Future<void> _pickMore(WidgetTester tester, String label) async {
  await tester.tap(find.byTooltip('More'));
  await tester.pumpAndSettle();
  await tester.tap(find.text(label));
  await tester.pumpAndSettle();
}

Future<void> _import(WidgetTester tester, Object rules) async {
  await _pickMore(tester, 'Import v2rayN JSON');
  await tester.enterText(
    find.descendant(
      of: find.byType(AlertDialog),
      matching: find.byType(TextField),
    ),
    jsonEncode(rules),
  );
  await tester.tap(find.text('Import'));
  await tester.pumpAndSettle();
}

void main() {
  test('rule ports are read the way xray reads them', () {
    expect(normalizeRulePorts(''), '');
    expect(normalizeRulePorts('443'), '443');
    expect(normalizeRulePorts(' 80 , 0443, 1000 - 2000 ,'), '80,443,1000-2000');
    expect(normalizeRulePorts('0-65535'), '0-65535');
    for (final bad in ['abc', '70000', '20-10', '1-2-3', '80;443', '-5', '80 443']) {
      expect(normalizeRulePorts(bad), isNull, reason: bad);
    }
  });

  test('rule IPs are addresses, ranges or geo entries', () {
    for (final ok in [
      '1.1.1.1',
      '10.0.0.0/8',
      '::1',
      '2001:db8::/32',
      'geoip:ir',
      'geoip:!ir',
      'ext:custom.dat:tag',
      '# note',
    ]) {
      expect(isValidRuleIp(ok), isTrue, reason: ok);
    }
    for (final bad in [
      '1.2.3',
      '1.2.3.4/33',
      '1.2.3.4/',
      '01.2.3.4',
      'example.com',
      'geoip:',
      'ext:custom.dat',
      '1.1.1.1-1.1.1.9',
    ]) {
      expect(isValidRuleIp(bad), isFalse, reason: bad);
    }
  });

  testWidgets('A bad port or IP stays in the editor until it is corrected', (
    tester,
  ) async {
    final host = _Host();
    await host.show(tester);
    await tester.tap(_key('add_routing_rule_button'));
    await tester.pumpAndSettle();

    await _type(tester, 'rule_port_field', '70000');
    await _saveRule(tester);
    expect(find.textContaining('Port "70000" is not valid.'), findsOneWidget);
    expect(host.saves, 0);

    await _type(tester, 'rule_port_field', '80, 443');
    await _type(tester, 'rule_ip_field', '1.2.3');
    await _saveRule(tester);
    expect(find.textContaining('"1.2.3" is not an IP address.'), findsOneWidget);
    expect(host.saves, 0);

    await tester.tap(find.byIcon(Icons.cancel));
    await tester.pumpAndSettle();
    await _saveRule(tester);
    expect(host.saves, 1);
    expect(host.routing.rules.first.ports, '80,443');
    expect(host.routing.rules.first.ips, isEmpty);
  });

  testWidgets('A rule the core refuses is not applied', (tester) async {
    RoutingConfig? checked;
    var refuse = true;
    final host = _Host(
      validate: (config) async {
        checked = config;
        if (refuse) throw const CoreApiException('list tag not found');
      },
    );
    await host.show(tester);
    await tester.tap(find.text('Work'));
    await tester.pumpAndSettle();
    await _saveRule(tester);
    expect(
      find.text('This rule does not work: list tag not found'),
      findsOneWidget,
    );
    expect(host.saves, 0);
    // Another broken rule must not block this one.
    expect(checked!.rules.map((r) => r.id), ['work']);

    refuse = false;
    await _saveRule(tester);
    expect(host.saves, 1);
    expect(_key('save_routing_rule_button'), findsNothing);
  });

  testWidgets('A core that does not answer does not block saving', (
    tester,
  ) async {
    final host = _Host(validate: (_) => Completer<void>().future);
    await host.show(tester);
    await tester.tap(find.text('Work'));
    await tester.pumpAndSettle();
    await tester.tap(_key('save_routing_rule_button'));
    await tester.pump(const Duration(seconds: 6));
    await tester.pumpAndSettle();
    expect(host.saves, 1);
  });

  testWidgets('Closing the editor during the check only closes the editor', (
    tester,
  ) async {
    final answer = Completer<void>();
    final host = _Host(validate: (_) => answer.future);
    await host.show(tester);
    await tester.tap(find.text('Work'));
    await tester.pumpAndSettle();
    await tester.tap(_key('save_routing_rule_button'));
    await tester.pump();
    await tester.tap(find.text('Cancel'));
    await tester.pump(const Duration(milliseconds: 20));
    answer.complete();
    await tester.pumpAndSettle();
    expect(find.byType(RoutingPage), findsOneWidget);
    expect(host.saves, 0);
  });

  testWidgets('Editing keeps what the editor does not show', (tester) async {
    const rule = RoutingRule(
      id: 'bt',
      name: 'Torrents',
      enabled: false,
      protocols: ['bittorrent'],
      systemPreset: true,
    );
    final host = _Host(rules: const [rule]);
    await host.show(tester);
    await tester.tap(find.text('Torrents'));
    await tester.pumpAndSettle();
    await _type(tester, 'rule_name_field', '');
    await _saveRule(tester);
    final saved = host.routing.rules.first;
    expect(saved.id, 'bt');
    expect(saved.enabled, isFalse);
    expect(saved.protocols, ['bittorrent']);
    expect(saved.systemPreset, isTrue);
    expect(saved.name, 'Proxy bittorrent');
  });

  testWidgets('Import gives new ids and accepts numeric ports', (tester) async {
    final host = _Host();
    await host.show(tester);
    await _import(tester, [
      {'id': 'work', 'remarks': 'One', 'port': 443, 'outboundTag': 'direct'},
      {'id': 'work', 'remarks': 'Two', 'port': '80, 81'},
    ]);
    expect(tester.takeException(), isNull);
    final rules = host.routing.rules;
    expect(rules.map((r) => r.name), ['One', 'Two', 'Work', 'iran']);
    expect(rules.map((r) => r.id).toSet().length, 4);
    expect(rules[0].ports, '443');
    expect(rules[1].ports, '80,81');
  });

  testWidgets('Import with one bad rule changes nothing', (tester) async {
    final host = _Host();
    await host.show(tester);
    await _import(tester, [
      {'remarks': 'Good', 'port': '443'},
      {'remarks': 'Broken', 'ip': ['10.0.0.0/99']},
    ]);
    expect(host.saves, 0);
    expect(find.textContaining('Rule "Broken": "10.0.0.0/99"'), findsOneWidget);
  });

  testWidgets('Reset asks first when it would delete rules', (tester) async {
    final host = _Host();
    await host.show(tester);
    await _pickMore(tester, 'Reset to Default');
    expect(find.textContaining('This deletes your rule'), findsOneWidget);
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    expect(host.saves, 0);

    await _pickMore(tester, 'Reset to Default');
    await tester.tap(_key('confirm_reset_routing_button'));
    await tester.pumpAndSettle();
    expect(host.routing.rules.map((r) => r.id), [kDefaultIranRuleId]);

    await _pickMore(tester, 'Reset to Default');
    expect(find.byType(AlertDialog), findsNothing);
    expect(host.saves, 2);
  });

  testWidgets('The LAN row is above the rules it wins over', (tester) async {
    await _Host().show(tester);
    expect(
      tester.getTopLeft(find.text('Local & LAN Networks')).dy,
      lessThan(tester.getTopLeft(find.text('Work')).dy),
    );
  });

  for (final system in [true, false]) {
    testWidgets(
      '${system ? 'The system' : 'The page'} back button saves the DNS first',
      (tester) async {
        final host = _Host();
        await host.show(tester);
        await _type(tester, 'direct_dns_field', '9.9.9.9');
        if (system) {
          await tester.binding.handlePopRoute();
        } else {
          tester
              .widget<IconButton>(_key('routing_back_button'))
              .onPressed!();
        }
        expect(host.routing.directDns, '9.9.9.9');
        expect(host.backs, 1);
        await tester.pumpAndSettle();
        expect(host.saves, 1);
      },
    );
  }

  testWidgets('A page that is not on screen leaves the back button alone', (
    tester,
  ) async {
    final host = _Host()..visible = false;
    await host.show(tester);
    await tester.binding.handlePopRoute();
    await tester.pumpAndSettle();
    expect(host.backs, 0);
  });

  testWidgets('The geo URL is saved once, when it is finished', (tester) async {
    final host = _Host(geo: const GeoDataConfig(providerId: 'custom'));
    await host.show(tester);
    await _type(tester, 'custom_geo_url_field', ' https://a.example/{0}.dat ');
    await tester.pump();
    expect(host.geo.customUrl, isEmpty);
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(host.geo.customUrl, 'https://a.example/{0}.dat');
    expect(
      tester
          .widget<TextField>(_key('custom_geo_url_field'))
          .controller!
          .text,
      'https://a.example/{0}.dat',
    );
  });

  testWidgets('Each rule switch is read out with its name', (tester) async {
    final handle = tester.ensureSemantics();
    await _Host().show(tester);
    for (final (key, name) in [
      ('toggle_rule_work', 'Work'),
      ('toggle_rule_$kDefaultIranRuleId', 'iran'),
    ]) {
      final data = tester.getSemantics(_key(key)).getSemanticsData();
      expect(data.label, name);
      expect(data.hasAction(SemanticsAction.tap), isTrue);
    }
    handle.dispose();
  });
}
