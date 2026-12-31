import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:crypto/crypto.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';

import 'app_storage.dart';

/// Empty in local builds, which turns updates off.
const String kAppVersion = String.fromEnvironment('CHORI_VERSION');
const String _kReleasesUrl = 'https://github.com/shayandrg/chori/releases';

enum UpdatePhase {
  idle,
  checking,
  upToDate,

  /// A release exists that this build cannot install by itself.
  available,
  downloading,
  ready,
  installing,
  failed,
}

@immutable
class UpdateState {
  const UpdateState(this.phase, {this.version, this.progress});

  final UpdatePhase phase;

  /// The release this state is about, null before one was found.
  final String? version;

  /// 0 to 1 while downloading, null when the size is unknown.
  final double? progress;
}

/// Downloads new releases in the background and installs them on request.
class UpdateService {
  UpdateService({
    required this.proxyPort,
    this.version = kAppVersion,
    this.releasesUrl = _kReleasesUrl,
    Directory? dir,
    String? platform,
  }) : _dirOverride = dir,
       _platform = platform ?? Platform.operatingSystem;

  static const _bridge = MethodChannel('dev.choriconnect/bridge');
  static const _requestTimeout = Duration(seconds: 30);

  /// Local proxy port while connected, otherwise null.
  final int? Function() proxyPort;
  final String version;
  final String releasesUrl;
  final Directory? _dirOverride;
  final String _platform;

  final ValueNotifier<UpdateState> state = ValueNotifier(
    const UpdateState(UpdatePhase.idle),
  );
  Timer? _timer;
  File? _file;
  String _fileHash = '';
  bool _checking = false;
  bool _manual = false;
  bool _disposed = false;

  bool get _enabled => version.isNotEmpty && _platform != 'linux';

  void start() {
    if (!_enabled) return;
    unawaited(check());
    _timer = Timer.periodic(const Duration(hours: 1), (_) => check());
  }

  void dispose() {
    _disposed = true;
    _timer?.cancel();
    state.dispose();
  }

  void _set(UpdatePhase phase, {String? version, double? progress}) {
    if (_disposed) return;
    state.value = UpdateState(phase, version: version, progress: progress);
  }

  /// A [manual] check joins one that is already running. It also reports a
  /// failure, which a background check only does once a download has started.
  /// The next check resumes the download.
  Future<void> check({bool manual = false}) async {
    if (_disposed || state.value.phase == UpdatePhase.installing) return;
    if (!manual && !_enabled) return;
    if (manual) _manual = true;
    if (_checking) return;
    _checking = true;
    final before = state.value;
    if (before.phase != UpdatePhase.ready) _set(UpdatePhase.checking);
    final http = HttpClient()
      ..connectionTimeout = const Duration(seconds: 15)
      ..findProxy = (_) {
        final port = proxyPort();
        return port == null ? 'DIRECT' : 'PROXY 127.0.0.1:$port; DIRECT';
      };
    try {
      final res = await _get(
        http,
        Uri.parse('$releasesUrl/latest/download/latest.json'),
      );
      if (res.statusCode != 200) {
        throw HttpException('Update check answered ${res.statusCode}');
      }
      final manifest = jsonDecode(
        await res.transform(utf8.decoder).join().timeout(_requestTimeout),
      ) as Map<String, dynamic>;
      final latest = manifest['version'] as String;
      final entry = (manifest['files'] as Map<String, dynamic>)[_platform];
      if (_disposed || state.value.phase == UpdatePhase.installing) return;
      if (version.isNotEmpty && !isNewer(latest, version)) {
        _set(UpdatePhase.upToDate, version: latest);
        return;
      }
      if (entry == null || !_enabled) {
        _set(UpdatePhase.available, version: latest);
        return;
      }
      if (state.value.phase == UpdatePhase.ready &&
          state.value.version == latest &&
          await _file!.exists()) {
        return;
      }
      _set(UpdatePhase.downloading, version: latest);
      final hash = entry['sha256'] as String;
      final file = await _download(http, latest, entry['name'] as String, hash);
      if (file == null) throw const HttpException('Update download failed');
      _file = file;
      _fileHash = hash;
      _set(UpdatePhase.ready, version: latest);
    } catch (_) {
      if (_disposed) return;
      final now = state.value;
      if (before.phase == UpdatePhase.ready &&
          now.phase == UpdatePhase.downloading) {
        state.value = before;
      } else if (now.phase == UpdatePhase.downloading) {
        _set(UpdatePhase.failed, version: now.version);
      } else if (now.phase == UpdatePhase.checking) {
        if (_manual) {
          _set(UpdatePhase.failed);
        } else {
          state.value = before;
        }
      }
    } finally {
      http.close(force: true);
      _checking = false;
      _manual = false;
    }
  }

  Future<HttpClientResponse> _get(HttpClient http, Uri uri, [int from = 0]) async {
    final req = await http.getUrl(uri).timeout(_requestTimeout);
    if (from > 0) req.headers.set(HttpHeaders.rangeHeader, 'bytes=$from-');
    return req.close().timeout(_requestTimeout);
  }

  Future<File?> _download(
    HttpClient http,
    String latest,
    String name,
    String hash,
  ) async {
    final base = _dirOverride ?? await resolveAppDataDir();
    final dir = Directory('${base.path}${Platform.pathSeparator}updates');
    await dir.create(recursive: true);
    final file = File('${dir.path}${Platform.pathSeparator}$latest-$name');
    final part = File('${file.path}.part');
    await for (final old in dir.list()) {
      // The update that is ready stays usable until the newer one is complete.
      final keep = [file.path, part.path, _file?.path];
      if (!keep.contains(old.path)) {
        try {
          await old.delete(recursive: true);
        } catch (_) {}
      }
    }
    if (await file.exists()) {
      if (await _hashOf(file) == hash) return file;
      await file.delete();
    }

    final have = await part.exists() ? await part.length() : 0;
    final res = await _get(
      http,
      Uri.parse('$releasesUrl/download/v$latest/$name'),
      have,
    );
    if (res.statusCode == 200 || res.statusCode == 206) {
      final sink = part.openWrite(
        mode: res.statusCode == 206 ? FileMode.append : FileMode.write,
      );
      var received = res.statusCode == 206 ? have : 0;
      final total = res.contentLength < 0 ? 0 : received + res.contentLength;
      var shown = -1;
      try {
        await sink.addStream(
          res.timeout(const Duration(seconds: 60)).map((chunk) {
            received += chunk.length;
            final percent = total > 0 ? received * 100 ~/ total : -1;
            if (percent != shown) {
              shown = percent;
              _set(
                UpdatePhase.downloading,
                version: latest,
                progress: percent < 0 ? null : percent / 100,
              );
            }
            return chunk;
          }),
        );
      } finally {
        await sink.close();
      }
    } else if (res.statusCode != HttpStatus.requestedRangeNotSatisfiable) {
      return null;
    }
    if (await _hashOf(part) != hash) {
      await part.delete();
      return null;
    }
    return part.rename(file.path);
  }

  Future<String> _hashOf(File file) async =>
      (await sha256.bind(file.openRead()).first).toString();

  /// Installs the downloaded update. On desktop [quit] stops the app first and
  /// this call never returns.
  Future<void> install({required Future<void> Function() quit}) async {
    if (state.value.phase != UpdatePhase.ready) return;
    final version = state.value.version;
    final file = _file!;
    _set(UpdatePhase.installing, version: version);
    // Any program of this user can write here, and the installer runs as admin.
    if (!await file.exists() || await _hashOf(file) != _fileHash) {
      _set(UpdatePhase.idle);
      unawaited(check());
      throw StateError('The downloaded update was changed or removed.');
    }
    try {
      await _install(file, quit);
    } finally {
      _set(UpdatePhase.ready, version: version);
    }
  }

  Future<void> _install(File file, Future<void> Function() quit) async {
    if (Platform.isAndroid) {
      await _bridge.invokeMethod<bool>('installApk', {'path': file.path});
      return;
    }
    if (Platform.isWindows) {
      // The installer waits for this process to exit, then reopens the app.
      await Process.start(file.path, [
        '/VERYSILENT',
        '/SUPPRESSMSGBOXES',
        '/NORESTART',
        '/DIR=${File(Platform.resolvedExecutable).parent.path}',
      ], mode: ProcessStartMode.detached);
      await quit();
      exit(0);
    }
    if (Platform.isMacOS) {
      await _replaceMacApp(file, quit);
      exit(0);
    }
    throw UnsupportedError(
      'Self-update is not supported on ${Platform.operatingSystem}',
    );
  }

  /// Copies the new app next to this one, so that only a rename is left to do
  /// once this process has gone.
  Future<void> _replaceMacApp(File image, Future<void> Function() quit) async {
    final app = File(Platform.resolvedExecutable).parent.parent.parent.path;
    final next = '$app.new';
    final mount = await Directory.systemTemp.createTemp('chori-update');
    await _run('/usr/bin/hdiutil', [
      'attach',
      image.path,
      '-nobrowse',
      '-readonly',
      '-mountpoint',
      mount.path,
    ]);
    try {
      await _run('/bin/rm', ['-rf', next]);
      await _run('/usr/bin/ditto', ['${mount.path}/chori.app', next]);
    } finally {
      await _run('/usr/bin/hdiutil', ['detach', mount.path, '-force']);
      await mount.delete();
    }
    await Process.start('/bin/sh', [
      '-c',
      macSwapScript,
      'chori-update',
      '$pid',
      app,
    ], mode: ProcessStartMode.detached);
    await quit();
  }

  /// Takes the process to wait for and the app. It puts the old app back if the
  /// new one cannot take its place.
  @visibleForTesting
  static const macSwapScript = r'''
while kill -0 "$1" 2>/dev/null; do sleep 0.2; done
rm -rf "$2.old"
if mv "$2" "$2.old"; then mv "$2.new" "$2" || mv "$2.old" "$2"; fi
rm -rf "$2.old" "$2.new"
open "$2"
''';

  Future<void> _run(String program, List<String> args) async {
    final res = await Process.run(program, args);
    if (res.exitCode != 0) {
      throw StateError('Could not install the update: ${'${res.stderr}'.trim()}');
    }
  }

  static bool isNewer(String a, String b) {
    final x = a.split('.').map(int.parse).toList();
    final y = b.split('.').map(int.parse).toList();
    for (var i = 0; i < 3; i++) {
      if (x[i] != y[i]) return x[i] > y[i];
    }
    return false;
  }
}
