import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'activation.dart';

/// Sends the logs when the admin asks for them in the Telegram bot. The app has
/// to ask for requests, because Google can't reach it.
class LogRequests {
  LogRequests({
    required this.service,
    required this.device,
    required this.readLogs,
    required this.code,
    this.inBackground,
    this.lastFile,
  });

  final ActivationService service;
  final String device;
  final Future<String> Function() readLogs;

  /// The user's code, or null while nothing may be sent.
  final String? Function() code;

  /// A phone with chori out of sight asks less often, to save its battery.
  final bool Function()? inBackground;

  /// Remembers the last answered request, so a restart does not send it again.
  final Future<File> Function()? lastFile;

  static const _pause = Duration(seconds: 30);
  static const _backgroundPause = Duration(minutes: 5);

  Duration _next = _pause;
  Timer? _timer;
  String? _last;
  bool _busy = false;
  bool _stopped = false;

  /// How long to wait after the last check. The server can change it.
  Duration get pause => (inBackground?.call() ?? false) && _next < _backgroundPause
      ? _backgroundPause
      : _next;

  /// Checks now, and then again and again.
  Future<void> run() async {
    _timer?.cancel();
    if (_stopped || _busy) return;
    final code = this.code();
    if (code != null) await check(code);
    _timer?.cancel();
    if (!_stopped) _timer = Timer(pause, run);
  }

  void stop() {
    _stopped = true;
    _timer?.cancel();
    service.closePolling();
  }

  /// Returns true if logs were sent. Failures are left for the next check.
  Future<bool> check(String code) async {
    if (_busy) return false;
    _busy = true;
    try {
      final open = await service.pendingLogRequest(code, device);
      _next = open.next == null
          ? _pause
          : Duration(seconds: open.next!.clamp(10, 3600));
      if (open.id.isEmpty || open.id == await _loadLast()) return false;
      final logs = gzip.encode(utf8.encode(await readLogs()));
      await service.sendLogs(code, open.id, device, logs);
      _last = open.id;
      await (await lastFile?.call())?.writeAsString(open.id);
      return true;
    } catch (_) {
      return false;
    } finally {
      _busy = false;
    }
  }

  Future<String> _loadLast() async {
    if (_last case final last?) return last;
    try {
      return _last = (await (await lastFile?.call())?.readAsString()) ?? '';
    } catch (_) {
      return '';
    }
  }
}
