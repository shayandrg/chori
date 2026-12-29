import 'dart:io';

/// What the user reads when the VPN helper could not be installed.
class MacHelperException implements Exception {
  const MacHelperException(this.message);
  final String message;

  @override
  String toString() => message;
}

/// The small root program that VPN mode needs on macOS. It asks for the Mac's
/// password once, when the user first connects in VPN mode.
class MacHelper {
  const MacHelper(this.bundled);

  /// The copy that comes with the app.
  final String bundled;

  /// The copy that macOS runs. Programs that it starts pass the VPN's firewall.
  static const installedPath =
      '/Library/PrivilegedHelperTools/dev.choriconnect.helper';

  /// Whether an installed helper fits this version and this user.
  Future<bool> isInstalled() async {
    try {
      return (await Process.run(bundled, const ['installed'])).exitCode == 0;
    } on ProcessException {
      return false;
    }
  }

  Future<void> install() async {
    final user = await Process.run('/usr/bin/id', const ['-u']);
    final res = await Process.run('/usr/bin/osascript', [
      '-e',
      'on run argv',
      '-e',
      'do shell script (quoted form of item 1 of argv) & " install " & (quoted form of item 2 of argv) with prompt (item 3 of argv) with administrator privileges',
      '-e',
      'end run',
      bundled,
      '${user.stdout}'.trim(),
      'chori needs to install its VPN helper. You only do this once.',
    ]);
    final error = installError(res.exitCode, '${res.stderr}');
    if (error != null) throw MacHelperException(error);
  }

  static String? installError(int exitCode, String stderr) {
    if (exitCode == 0) return null;
    if (stderr.contains('(-128)')) {
      return 'VPN mode needs your Mac password once. Connect again to enter it, or pick a proxy mode.';
    }
    final detail = stderr
        .trim()
        .replaceFirst(RegExp(r'^\d+:\d+: execution error: '), '')
        .replaceFirst(RegExp(r' \(-?\d+\)$'), '');
    return 'Couldn\'t install the VPN helper: $detail';
  }
}
