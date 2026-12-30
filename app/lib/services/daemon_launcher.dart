import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/services.dart';

import '../models/models.dart';
import 'activation.dart';
import 'core_client.dart';
import 'mac_helper.dart';

class _TunnelBusy implements Exception {
  const _TunnelBusy();

  @override
  String toString() => 'VPN service busy or unavailable.';
}

class DaemonLauncher {
  static const MethodChannel _androidChannel = MethodChannel(
    'dev.choriconnect/bridge',
  );

  Process? _process;
  Socket? _tunnel;
  Future<void>? _tunnelClosed;
  StreamSubscription<String>? _stdoutSub;
  StreamSubscription<String>? _stderrSub;

  /// Called when a running core exits without [stop].
  void Function()? onDied;

  bool get isAndroid => Platform.isAndroid;

  Future<DaemonEndpoint> start({bool linuxTunnel = false}) async {
    if (Platform.isAndroid) {
      final raw = await _androidChannel.invokeMethod<String>('startDaemon');
      if (raw == null || raw.isEmpty) {
        throw StateError('Android bridge returned empty daemon metadata');
      }
      final map = jsonDecode(raw) as Map<String, dynamic>;
      return DaemonEndpoint(
        port: (map['port'] as num).toInt(),
        token: map['token'] as String,
      );
    }

    await stop();

    if (linuxTunnel) {
      // systemd refuses a second session until the last one is really gone.
      for (var tries = 1; ; tries++) {
        try {
          return await _startLinuxTunnel();
        } on _TunnelBusy {
          if (tries == 6) rethrow;
          await Future<void>.delayed(const Duration(seconds: 1));
        }
      }
    }

    final exePath = _findCoreExecutable();
    if (exePath == null) {
      throw StateError(
        'Could not locate core daemon executable (chori-core.exe / chori-core).',
      );
    }

    final helper = macHelper;
    final viaHelper = helper != null && await helper.isInstalled();
    final proc = await Process.start(
      viaHelper ? MacHelper.installedPath : exePath,
      [
        if (viaHelper) ...['run', exePath],
        '--addr',
        '127.0.0.1:0',
        '--watch-stdin',
      ],
      workingDirectory: File(exePath).parent.path,
    );
    _process = proc;

    final ready = Completer<DaemonEndpoint>();
    var started = false;
    final stderrLines = <String>[];

    _stdoutSub = proc.stdout
        .transform(utf8.decoder)
        .transform(const LineSplitter())
        .listen(
          (line) {
            if (!ready.isCompleted && line.startsWith('CHORI_READY ')) {
              try {
                final map = jsonDecode(
                  line.substring('CHORI_READY '.length),
                ) as Map<String, dynamic>;
                ready.complete(
                  DaemonEndpoint(
                    port: (map['port'] as num).toInt(),
                    token: map['token'] as String,
                  ),
                );
              } catch (e) {
                ready.completeError(
                  StateError('Invalid chori-core handshake: $e'),
                );
              }
            }
          },
          onError: (Object err) {
            if (!ready.isCompleted) {
              ready.completeError(err);
            }
          },
        );

    _stderrSub = proc.stderr
        .transform(utf8.decoder)
        .transform(const LineSplitter())
        .listen((line) {
          if (stderrLines.length < 20) {
            stderrLines.add(line);
          }
        });

    unawaited(
      proc.exitCode.then((code) {
        if (!ready.isCompleted) {
          final details = stderrLines.isEmpty
              ? ''
              : ': ${stderrLines.join(' | ')}';
          ready.completeError(
            StateError('chori-core exited early with code $code$details'),
          );
        }
        if (identical(_process, proc)) {
          _process = null;
          if (started) onDied?.call();
        }
      }),
    );

    try {
      final endpoint = await ready.future.timeout(
        const Duration(seconds: 12),
        onTimeout: () {
          throw TimeoutException('Timed out waiting for chori-core startup');
        },
      );
      started = true;
      return endpoint;
    } catch (_) {
      await stop();
      rethrow;
    }
  }

  // systemd hands the connected socket to chori-core as stdin/stdout.
  // Keep the read side open until the core finishes its route cleanup.
  Future<DaemonEndpoint> _startLinuxTunnel() async {
    const name = kIsDevBuild ? 'chori-dev-tunnel' : 'chori-tunnel';
    const path = '/run/$name.sock';
    final address = InternetAddress(path, type: InternetAddressType.unix);
    final Socket socket;
    try {
      socket = await Socket.connect(
        address,
        0,
        timeout: const Duration(seconds: 5),
      );
    } on SocketException catch (error) {
      if (error.osError?.errorCode == 13) {
        throw StateError('VPN access requires membership in the sudo group.');
      }
      throw StateError(
        'VPN service unavailable. Install the chori package or run '
        'sudo ./install-tunnel.sh ${kIsDevBuild ? "--dev" : "--standalone"} '
        'from the Linux bundle.',
      );
    }
    _tunnel = socket;
    final ready = Completer<DaemonEndpoint>();
    var started = false;
    final closed = Completer<void>();
    _tunnelClosed = closed.future;
    socket
        .cast<List<int>>()
        .transform(utf8.decoder)
        .transform(const LineSplitter())
        .listen(
          (line) {
            const prefix = 'CHORI_READY ';
            if (ready.isCompleted || !line.startsWith(prefix)) return;
            try {
              final data = jsonDecode(
                line.substring(prefix.length),
              ) as Map<String, dynamic>;
              ready.complete(
                DaemonEndpoint(
                  port: (data['port'] as num).toInt(),
                  token: data['token'] as String,
                ),
              );
            } catch (error) {
              ready.completeError(error);
            }
          },
          onError: (Object error) {
            if (!ready.isCompleted) ready.completeError(error);
          },
          onDone: () {
            if (!ready.isCompleted) {
              ready.completeError(
                const _TunnelBusy(),
              );
            }
            closed.complete();
            if (identical(_tunnel, socket) && started) {
              _tunnel = null;
              _tunnelClosed = null;
              socket.destroy();
              onDied?.call();
            }
          },
        );
    try {
      final endpoint = await ready.future.timeout(const Duration(seconds: 12));
      started = true;
      return endpoint;
    } catch (_) {
      await stop();
      rethrow;
    }
  }

  static String _androidRequest({
    required ProxyChainItem chain,
    required TunnelMode mode,
    required String mainConfigUri,
    required bool direct,
    required int proxyPort,
    required bool allowLan,
    required String dnsServer,
    RoutingConfig? routing,
    int torScanLimit = 0,
    int torSpeedTimeoutMs = 10000,
  }) => jsonEncode({
    'chainId': chain.hop.id,
    if (chain.isTor) ...{
      'torMethod': chain.torMethod,
      'torScanLimit': torScanLimit,
      'torSpeedTimeoutMs': torSpeedTimeoutMs,
    },
    if (chain.warpVariant.isNotEmpty) 'warpVariant': chain.warpVariant,
    if (chain.relays.isNotEmpty)
      'relays': [for (final r in chain.relays) r.toJson()],
    if (chain.relayPicked) 'relayPicked': true,
    'hop': chain.hop.toJson(),
    'mainConfigUri': ActiveConfigs.resolve(mainConfigUri),
    'mode': mode.wireValue,
    'direct': direct,
    'earlyData': ActiveConfigs.takesEarlyData(mainConfigUri, direct: direct),
    'socksPort': proxyPort,
    'httpPort': proxyPort,
    'allowLan': allowLan,
    'tunName': 'chori0',
    'dnsServer': dnsServer,
    if (routing != null) 'routing': routing.toJson(),
  });

  /// Tells the VPN service which route to restore after the core switched to it
  /// without a new VPN interface.
  Future<void> rememberAndroidVpn({
    required ProxyChainItem chain,
    required TunnelMode mode,
    required String mainConfigUri,
    required bool direct,
    required int proxyPort,
    required bool allowLan,
    required String dnsServer,
    RoutingConfig? routing,
  }) async {
    if (mode != TunnelMode.tun) return;
    try {
      await _androidChannel.invokeMethod<void>('rememberVpn', {
        'requestJson': _androidRequest(
          chain: chain,
          mode: mode,
          mainConfigUri: mainConfigUri,
          direct: direct,
          proxyPort: proxyPort,
          allowLan: allowLan,
          dnsServer: dnsServer,
          routing: routing,
        ),
      });
    } catch (_) {}
  }

  Future<EngineStatus> connectAndroidVpn({
    required ProxyChainItem chain,
    required TunnelMode mode,
    required String mainConfigUri,
    bool direct = false,
    int proxyPort = 2020,
    bool allowLan = true,
    String dnsServer = '1.1.1.1',
    RoutingConfig? routing,
    int torScanLimit = 0,
    int torSpeedTimeoutMs = 10000,
  }) async {
    final reqJson = _androidRequest(
      chain: chain,
      mode: mode,
      mainConfigUri: mainConfigUri,
      direct: direct,
      proxyPort: proxyPort,
      allowLan: allowLan,
      dnsServer: dnsServer,
      routing: routing,
      torScanLimit: torScanLimit,
      torSpeedTimeoutMs: torSpeedTimeoutMs,
    );
    final raw = await _androidChannel.invokeMethod<String>('connectVpn', {
      'requestJson': reqJson,
    });
    if (raw == null || raw.isEmpty) {
      throw StateError('Android VPN start returned empty status');
    }
    return EngineStatus.fromJson(jsonDecode(raw) as Map<String, dynamic>);
  }

  Future<void> disconnectAndroidVpn() async {
    await _androidChannel.invokeMethod('disconnectVpn');
  }

  /// Whether Android blocks apps without the VPN by itself, or null if it is
  /// not running.
  Future<bool?> isAndroidVpnBlockOn() async {
    try {
      return await _androidChannel.invokeMethod<bool>('vpnLockdown');
    } catch (_) {
      return null;
    }
  }

  Future<void> openAndroidVpnSettings() async {
    try {
      await _androidChannel.invokeMethod<bool>('openVpnSettings');
    } catch (_) {}
  }

  /// Drops the request that Android would restart the VPN with.
  Future<void> forgetAndroidVpn() async {
    if (!Platform.isAndroid) return;
    try {
      await _androidChannel.invokeMethod<void>('forgetVpn');
    } on PlatformException catch (_) {
    } on MissingPluginException catch (_) {}
  }

  Future<void> stop() async {
    final tunnel = _tunnel;
    final closed = _tunnelClosed;
    _tunnel = null;
    _tunnelClosed = null;
    if (tunnel != null) {
      try {
        await tunnel.close();
        // The core gives up on a slow cleanup after 6 seconds.
        await closed?.timeout(const Duration(seconds: 8));
      } on IOException {
        // The service already closed its end.
      } on TimeoutException {
        // Force local cleanup if systemd is still stopping the unit.
      } finally {
        tunnel.destroy();
      }
    }
    final proc = _process;
    _process = null;
    await _stdoutSub?.cancel();
    _stdoutSub = null;
    await _stderrSub?.cancel();
    _stderrSub = null;
    if (proc == null) return;

    try {
      await proc.stdin.close();
    } catch (_) {}

    try {
      await proc.exitCode.timeout(const Duration(seconds: 2));
    } catch (_) {
      proc.kill(ProcessSignal.sigterm);
      try {
        await proc.exitCode.timeout(const Duration(seconds: 1));
      } catch (_) {
        proc.kill(ProcessSignal.sigkill);
      }
    }
  }

  /// Null on other systems, and in builds that have no helper.
  MacHelper? get macHelper {
    final core = Platform.isMacOS ? _findCoreExecutable() : null;
    if (core == null) return null;
    final path = '${File(core).parent.path}/chori-helper';
    return File(path).existsSync() ? MacHelper(path) : null;
  }

  String? _findCoreExecutable() {
    final exeName = Platform.isWindows ? 'chori-core.exe' : 'chori-core';
    final exeDir = File(Platform.resolvedExecutable).parent.path;
    final candidates = [
      if (Platform.isMacOS)
        '${File(exeDir).parent.path}/Resources/core/$exeName',
      '$exeDir${Platform.pathSeparator}$exeName',
      '$exeDir${Platform.pathSeparator}bin${Platform.pathSeparator}$exeName',
      '${Directory.current.path}${Platform.pathSeparator}core${Platform.pathSeparator}build${Platform.pathSeparator}$exeName',
      '${Directory.current.parent.path}${Platform.pathSeparator}core${Platform.pathSeparator}build${Platform.pathSeparator}$exeName',
    ];
    for (final path in candidates) {
      if (File(path).existsSync()) {
        return path;
      }
    }
    return null;
  }
}
