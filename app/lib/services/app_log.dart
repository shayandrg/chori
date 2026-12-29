import 'dart:async';

import 'package:flutter/foundation.dart';

/// Collects what the app itself has to say, and hands it to the log of the core
/// as soon as that runs.
class AppLog {
  static const _limit = 200;
  static final List<String> _waiting = [];
  static Future<void> Function(String text)? _send;
  static bool _busy = false;

  /// What the core has not taken yet.
  static String get waiting => _waiting.join('\n');

  static set sink(Future<void> Function(String text)? send) {
    _send = send;
    unawaited(_deliver());
  }

  static void add(String text) {
    if (_waiting.length >= _limit) _waiting.removeAt(0);
    _waiting.add(text);
    unawaited(_deliver());
  }

  /// In order. What fails stays for the next try.
  static Future<void> _deliver() async {
    if (_busy) return;
    _busy = true;
    try {
      while (_waiting.isNotEmpty) {
        final send = _send;
        if (send == null) return;
        final text = _waiting.first;
        await send(text);
        _waiting.remove(text);
      }
    } catch (_) {
      // The core is down. Reporting that here would only fill the queue.
    } finally {
      _busy = false;
    }
  }

  static void catchErrors() {
    final show = FlutterError.onError;
    FlutterError.onError = (details) {
      _error(details.exception, details.stack);
      show?.call(details);
    };
    PlatformDispatcher.instance.onError = (error, stack) {
      _error(error, stack);
      return false;
    };
  }

  static void _error(Object error, StackTrace? stack) {
    final where = '$stack'.split('\n').take(8).join('\n');
    add('ERROR $error\n$where');
  }
}
