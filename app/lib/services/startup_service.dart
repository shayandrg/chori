import 'dart:convert';
import 'dart:io';

import 'package:flutter/services.dart';

String get appLaunchPath => Platform.resolvedExecutable;

/// Manages OS auto-start registration for desktop platforms.
///
/// On Windows this delegates to the native runner via [channel] so registry
/// changes execute in-process without spawning a shell. On Linux it manages an
/// XDG `.desktop` entry under `$XDG_CONFIG_HOME/autostart`, and on macOS a
/// launch agent.
class StartupService {
  StartupService._()
    : _linuxAutostartDirOverride = null,
      _macAgentsDirOverride = null;

  /// Creates an instance with custom autostart directories for testing.
  StartupService.forTesting({
    Directory? linuxAutostartDir,
    Directory? macAgentsDir,
  }) : _linuxAutostartDirOverride = linuxAutostartDir,
       _macAgentsDirOverride = macAgentsDir;

  static const MethodChannel channel = MethodChannel(
    'dev.choriconnect/startup',
  );

  static final StartupService instance = StartupService._();

  final Directory? _linuxAutostartDirOverride;
  final Directory? _macAgentsDirOverride;

  Future<bool?> isEnabled() async {
    if (Platform.isWindows) {
      try {
        return await channel.invokeMethod<bool>('isEnabled');
      } on MissingPluginException {
        // Expected in unit/widget tests without the Windows runner.
        return null;
      } catch (_) {
        return null;
      }
    }
    if (Platform.isLinux) {
      try {
        return await _linuxDesktopFile().exists();
      } catch (_) {
        return null;
      }
    }
    if (Platform.isMacOS) {
      try {
        return await _macAgentFile().exists();
      } catch (_) {
        return null;
      }
    }
    return null;
  }

  Future<void> setEnabled(bool enabled) async {
    if (Platform.isWindows) {
      try {
        await channel.invokeMethod<bool>('setEnabled', {'enabled': enabled});
      } on MissingPluginException {
        // Expected in unit/widget tests without the Windows runner.
      }
      return;
    }
    if (Platform.isLinux) {
      await setLinuxAutostart(enabled);
    }
    if (Platform.isMacOS) {
      await setMacAgent(enabled);
    }
  }

  /// Writes or removes the XDG autostart `.desktop` file on Linux (exposed for
  /// platform-independent unit testing as well).
  Future<void> setLinuxAutostart(bool enabled, {String? executablePath}) async {
    final file = _linuxDesktopFile();
    if (!enabled) {
      if (await file.exists()) {
        await file.delete();
      }
      return;
    }
    final exe = executablePath ?? appLaunchPath;
    final escapedExe = exe.replaceAll('"', '\\"');
    await file.parent.create(recursive: true);
    await file.writeAsString(
      '[Desktop Entry]\n'
      'Type=Application\n'
      'Name=chori\n'
      'Exec="$escapedExe" --startup\n'
      'Terminal=false\n'
      'Categories=Network;\n'
      'X-GNOME-Autostart-enabled=true\n',
      flush: true,
    );
  }

  /// Writes or removes the launch agent, which macOS reads at the next login.
  Future<void> setMacAgent(bool enabled, {String? executablePath}) async {
    final file = _macAgentFile();
    if (!enabled) {
      if (await file.exists()) await file.delete();
      return;
    }
    final exe = const HtmlEscape(
      HtmlEscapeMode.element,
    ).convert(executablePath ?? appLaunchPath);
    await file.parent.create(recursive: true);
    await file.writeAsString('''
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>dev.choriconnect.chori</string>
	<key>ProgramArguments</key>
	<array>
		<string>$exe</string>
		<string>--startup</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>ProcessType</key>
	<string>Interactive</string>
</dict>
</plist>
''', flush: true);
  }

  File _macAgentFile() {
    final dir =
        _macAgentsDirOverride?.path ??
        '${Platform.environment['HOME']}/Library/LaunchAgents';
    return File('$dir/dev.choriconnect.chori.plist');
  }

  File _linuxDesktopFile() {
    if (_linuxAutostartDirOverride != null) {
      return File(
        '${_linuxAutostartDirOverride.path}${Platform.pathSeparator}chori-connect.desktop',
      );
    }
    final xdg = Platform.environment['XDG_CONFIG_HOME'];
    final home = Platform.environment['HOME'];
    final String configBase;
    if (xdg != null && xdg.isNotEmpty) {
      configBase = xdg;
    } else if (home != null && home.isNotEmpty) {
      configBase = '$home/.config';
    } else {
      configBase = Directory.systemTemp.path;
    }
    return File('$configBase/autostart/chori-connect.desktop');
  }
}
