import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

import 'package:chori_connect/services/core_client.dart';

/// A core that only has an event stream.
class _Core {
  _Core(this._server) {
    _server.listen((socket) {
      _sockets.add(socket);
      socket.listen((_) {}, onError: (_) {});
      final event =
          'data: ${jsonEncode({'type': 'status', 'payload': {}})}\n\n';
      socket.write(
        'HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n'
        'Transfer-Encoding: chunked\r\n\r\n'
        '${event.length.toRadixString(16)}\r\n$event\r\n',
      );
    });
  }

  static Future<_Core> start() async =>
      _Core(await ServerSocket.bind('127.0.0.1', 0));

  final ServerSocket _server;
  final _sockets = <Socket>[];

  DaemonEndpoint get endpoint =>
      DaemonEndpoint(port: _server.port, token: 'secret1');

  void drop() {
    for (final socket in _sockets) {
      socket.destroy();
    }
    _sockets.clear();
  }

  Future<void> stop() async {
    await _server.close();
    drop();
  }
}

void main() {
  late StreamController<void> statuses;
  late StreamIterator<void> status;
  late List<Object> errors;
  late CoreClient client;

  Future<void> listen(_Core core) async {
    statuses = StreamController();
    status = StreamIterator(statuses.stream);
    errors = [];
    client = CoreClient(core.endpoint);
    client.listenEvents(
      onProgress: (_) {},
      onChainFound: (_) {},
      onChainsSnapshot: (_) {},
      onStatus: (_) => statuses.add(null),
      onError: errors.add,
    );
    expect(await status.moveNext(), isTrue);
  }

  test('A core that restarts on purpose causes no error', () async {
    final first = await _Core.start();
    await listen(first);
    late _Core second;
    await client.restartCore(() async {
      await first.stop();
      // Longer than the wait before the first new try.
      await Future<void>.delayed(const Duration(milliseconds: 1300));
      second = await _Core.start();
      return second.endpoint;
    });
    expect(await status.moveNext(), isTrue);
    expect(errors, isEmpty);
    client.dispose();
    await second.stop();
  });

  test('A restart that fails is an error', () async {
    final core = await _Core.start();
    await listen(core);
    final restart = client.restartCore(() async {
      await core.stop();
      throw StateError('no core');
    });
    await expectLater(restart, throwsStateError);
    await Future<void>.delayed(const Duration(milliseconds: 2500));
    expect(errors, isNotEmpty);
    client.dispose();
  });

  test('A dropped stream comes back without an error', () async {
    final core = await _Core.start();
    await listen(core);
    core.drop();
    expect(await status.moveNext(), isTrue);
    expect(errors, isEmpty);
    client.dispose();
    await core.stop();
  });

  test('A core that is gone is an error', () async {
    final core = await _Core.start();
    await listen(core);
    await core.stop();
    await Future<void>.delayed(const Duration(milliseconds: 3500));
    expect(errors, isNotEmpty);
    client.dispose();
  });

  test('No message shows the token', () {
    expect(
      withoutToken('uri = http://127.0.0.1:1/api/events?token=1f6ae5'),
      'uri = http://127.0.0.1:1/api/events?token=...',
    );
  });
}
