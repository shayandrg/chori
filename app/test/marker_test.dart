import 'dart:convert';
import 'dart:io';

import 'package:chori_connect/services/core_client.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  Future<(CoreClient, List<String>)> core({Object? marker}) async {
    final calls = <String>[];
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    addTearDown(() => server.close(force: true));
    server.listen((req) async {
      calls.add('${req.uri.path} ${await utf8.decoder.bind(req).join()}'.trim());
      if (marker == null) req.response.statusCode = HttpStatus.notFound;
      req.response.write(jsonEncode(marker ?? {}));
      await req.response.close();
    });
    return (
      CoreClient(DaemonEndpoint(port: server.port, token: 'tok')),
      calls,
    );
  }

  test('The VPN service hands its marker to the scanning core', () async {
    const marker = {'address': '@chori-x', 'token': 't'};
    final (service, _) = await core(marker: marker);
    final (scanner, calls) = await core(marker: const {});
    await service.shareMarkerWith(scanner);
    expect(calls, ['/api/marker/use ${jsonEncode(marker)}']);
  });

  test('A service without a marker does not stop the connection', () async {
    final (service, _) = await core();
    final (scanner, calls) = await core(marker: const {});
    await service.shareMarkerWith(scanner);
    expect(calls, isEmpty);
  });
}
