import 'dart:io';

import 'package:flutter/services.dart';

/// Whether the app runs on a TV or a TV box, where a remote is the only input.
class TvMode {
  TvMode._();

  /// Tries the TV version on a phone or a phone emulator.
  static const bool _forced = bool.fromEnvironment('CHORI_TV');

  static bool active = false;

  /// Google TV leaves out Android's VPN settings, some TV boxes keep them.
  static bool hasVpnSettings = true;

  static Future<void> detect() async {
    if (!Platform.isAndroid) return;
    const bridge = MethodChannel('dev.choriconnect/bridge');
    try {
      active = _forced || (await bridge.invokeMethod<bool>('isTv') ?? false);
      if (active) {
        hasVpnSettings =
            await bridge.invokeMethod<bool>('hasVpnSettings') ?? true;
      }
    } on PlatformException catch (_) {
    } on MissingPluginException catch (_) {}
  }
}
