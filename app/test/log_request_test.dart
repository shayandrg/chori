import 'dart:convert';
import 'dart:io';

import 'package:chori_connect/services/activation.dart';
import 'package:chori_connect/services/app_storage.dart';
import 'package:chori_connect/services/log_request.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('Logs go out once per request, and again after a failure', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    addTearDown(() => server.close(force: true));
    var request = '';
    var refuse = false;
    var background = false;
    final sent = <String>[];
    server.listen((req) async {
      final body = jsonDecode(await utf8.decoder.bind(req).join()) as Map;
      expect(body['code'], 'K7M9P2XQ');
      expect(body['service'], 'logs');
      if (body['data'] == null) {
        req.response.write(
          jsonEncode({'ok': true, 'request': request, 'next': 20}),
        );
      } else {
        expect(body['request'], request);
        expect(body['device'], 'Windows 1');
        if (!refuse) {
          sent.add(utf8.decode(gzip.decode(base64Decode(body['data']))));
        }
        req.response.write(jsonEncode({'ok': !refuse}));
      }
      await req.response.close();
    });
    final dir = await Directory.systemTemp.createTemp('chori_logs');
    addTearDown(() => dir.delete(recursive: true));
    LogRequests start() => LogRequests(
      service: ActivationService(url: 'http://127.0.0.1:${server.port}/exec'),
      device: 'Windows 1',
      readLogs: () async => 'the logs',
      code: () => 'K7M9P2XQ',
      inBackground: () => background,
      lastFile: () async => File('${dir.path}/last'),
    );

    final requests = start();
    expect(await requests.check('K7M9P2XQ'), isFalse);
    expect(requests.pause, const Duration(seconds: 20));
    background = true;
    expect(requests.pause, const Duration(minutes: 5));
    request = 'first';
    refuse = true;
    expect(await requests.check('K7M9P2XQ'), isFalse);
    refuse = false;
    expect(await requests.check('K7M9P2XQ'), isTrue);
    expect(await requests.check('K7M9P2XQ'), isFalse);
    expect(await start().check('K7M9P2XQ'), isFalse);
    request = 'second';
    expect(await start().check('K7M9P2XQ'), isTrue);
    expect(sent, ['the logs', 'the logs']);
  });

  test('Sending logs can be turned off', () {
    expect(const AppSettingsData().sendLogs, isTrue);
    final off = const AppSettingsData().copyWith(sendLogs: false);
    expect(AppSettingsData.fromJson(off.toJson()).sendLogs, isFalse);
  });
}
