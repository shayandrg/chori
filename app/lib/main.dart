import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:flutter/services.dart' show MethodChannel, PlatformException;

import 'models/models.dart';
import 'services/activation.dart';
import 'services/app_log.dart';
import 'services/app_storage.dart';
import 'services/core_client.dart';
import 'services/daemon_launcher.dart';
import 'services/mac_helper.dart';
import 'services/live_log.dart';
import 'services/log_request.dart';
import 'services/desktop_tray.dart';
import 'services/lan_ip.dart';
import 'services/startup_service.dart';
import 'services/tv_mode.dart';
import 'services/update_service.dart';
import 'theme/app_theme.dart';
import 'widgets/activation_gate.dart';
import 'widgets/app_picker.dart';
import 'widgets/chain_list_panel.dart';
import 'widgets/chori_logo.dart';
import 'widgets/config_sheet.dart';
import 'widgets/connection_deck.dart';
import 'widgets/firewall_dialog.dart';
import 'widgets/glass.dart';
import 'widgets/glass_bottom_nav.dart';
import 'widgets/route_share_dialog.dart';
import 'widgets/logs_page.dart';
import 'widgets/routing_page.dart';
import 'widgets/tv_remote.dart';
import 'widgets/update_button.dart';

Future<void> main(List<String> args) async {
  WidgetsFlutterBinding.ensureInitialized();
  AppLog.catchErrors();
  await TvMode.detect();
  runApp(ChoriConnectApp(startInTray: args.contains('--startup')));
}

class ChoriConnectApp extends StatefulWidget {
  const ChoriConnectApp({
    super.key,
    this.clientOverride,
    this.launcherOverride,
    this.storageOverride,
    this.isMobileOverride,
    this.startInTray = false,
  });

  final CoreClient? clientOverride;
  final DaemonLauncher? launcherOverride;
  final AppStorage? storageOverride;
  final bool? isMobileOverride;
  final bool startInTray;

  @override
  State<ChoriConnectApp> createState() => _ChoriConnectAppState();
}

class _ChoriConnectAppState extends State<ChoriConnectApp> {
  late final AppStorage _storage =
      widget.storageOverride ??
      (widget.clientOverride != null ? MemoryAppStorage() : FileAppStorage());
  final ActivationService _activation = ActivationService();

  @override
  void initState() {
    super.initState();
    DesktopTrayService.instance.windowVisible = !widget.startInTray;
    if (widget.clientOverride == null && kIsDevBuild) {
      unawaited(DesktopTrayService.instance.setDevMode(true));
    }
  }

  @override
  Widget build(BuildContext context) {
    final home = HomeScreen(
      clientOverride: widget.clientOverride,
      launcherOverride: widget.launcherOverride,
      storage: _storage,
      activationService: widget.clientOverride != null ? null : _activation,
      isMobileOverride: widget.isMobileOverride,
    );
    return MaterialApp(
      title: kIsDevBuild ? 'chori DEV' : 'chori',
      debugShowCheckedModeBanner: false,
      themeMode: ThemeMode.dark,
      theme: ChoriTheme.build(Brightness.dark),
      darkTheme: ChoriTheme.build(Brightness.dark),
      builder: TvMode.active
          ? (context, child) => TvRemote(child: child!)
          : null,
      // Widget tests pass a fake client and skip the code screen.
      home: widget.clientOverride != null
          ? home
          : ActivationGate(
              service: _activation,
              storage: _storage,
              child: home,
            ),
    );
  }
}

class HomeScreen extends StatefulWidget {
  const HomeScreen({
    super.key,
    required this.storage,
    this.clientOverride,
    this.launcherOverride,
    this.activationService,
    this.isMobileOverride,
  });

  final AppStorage storage;
  final CoreClient? clientOverride;
  final DaemonLauncher? launcherOverride;
  final ActivationService? activationService;
  final bool? isMobileOverride;

  @override
  State<HomeScreen> createState() => _HomeScreenState();
}

enum _FullScanStage {
  idle,
  direct,
  cdn,
  fragment,
  managedBeforeBridges,
  bridges,
  vpnGate,
}

class _HomeScreenState extends State<HomeScreen> with WidgetsBindingObserver {
  late final DaemonLauncher _launcher =
      widget.launcherOverride ?? DaemonLauncher();
  CoreClient? _client;
  late final UpdateService _updates = UpdateService(
    proxyPort: () => _status.connected ? _settings.proxyPort : null,
  );
  bool _updateSawConnected = false;

  // Center tab (index 1) is the main Connect page.
  int _currentTab = 1;
  bool _showingRouting = false;
  LiveLog? _liveLog;
  final FocusNode _logsRowFocus = FocusNode();
  final FocusNode _routingRowFocus = FocusNode();

  bool _initializing = true;
  bool _shuttingDown = false;
  String _shutdownStatus = 'Shutting down...';
  bool _disposed = false;
  String _initError = '';
  int _focusProxyPortTrigger = 0;
  RouteMode? _routesFilterMode;
  int _routesFilterTrigger = 0;

  EngineStatus _status = const EngineStatus();
  final ValueNotifier<EngineStatus> _statusNotifier =
      ValueNotifier<EngineStatus>(const EngineStatus());
  bool _windowVisible = DesktopTrayService.instance.windowVisible;
  bool _dirtyWhileHidden = false;
  ScanProgress _progress = const ScanProgress();
  final ValueNotifier<ScanProgress> _progressNotifier =
      ValueNotifier<ScanProgress>(const ScanProgress());
  ScanProgress _cdnProgress = const ScanProgress();
  final ValueNotifier<ScanProgress> _cdnProgressNotifier =
      ValueNotifier<ScanProgress>(const ScanProgress());
  ScanProgress _fragmentProgress = const ScanProgress();
  final ValueNotifier<ScanProgress> _fragmentProgressNotifier =
      ValueNotifier<ScanProgress>(const ScanProgress());
  ScanProgress _savedProgress = const ScanProgress();
  final ValueNotifier<ScanProgress> _savedProgressNotifier =
      ValueNotifier<ScanProgress>(const ScanProgress());
  ProxyChainItem? _torResult;
  TorScanProgress? _torProgress;
  bool _torScanPending = false;
  String _torScanError = '';
  DirectSpeedStatus _directSpeed = const DirectSpeedStatus();
  int _allScannedAt = 0;
  int _fragmentScannedAt = 0;
  int _cdnScannedAt = 0;
  int _bridgeScannedAt = 0;
  Timer? _persistDebounceTimer;
  Timer? _uiCoalesceTimer;
  final List<ProxyChainItem> _chains = [];
  final List<ProxyChainItem> _savedChains = [];
  final List<ProxyChainItem> _cdnItems = [];
  final List<ProxyChainItem> _savedCdnItems = [];
  final List<ProxyChainItem> _fragmentItems = [];
  final List<ProxyChainItem> _savedFragmentItems = [];
  List<ProxyChainItem>? _sortedChainsCache;
  List<ProxyChainItem>? _sortedSavedChainsCache;
  List<ProxyChainItem>? _sortedCdnCache;
  List<ProxyChainItem>? _sortedSavedCdnCache;
  List<ProxyChainItem>? _sortedFragCache;
  List<ProxyChainItem>? _sortedSavedFragCache;
  ProxyChainItem? _selectedChain;
  ProxyChainItem? _selectedCdn;
  ProxyChainItem? _selectedFragment;

  List<String> _selectedApps = const [];
  TunnelMode _selectedMode = TunnelMode.tun;
  RouteMode _routeMode = RouteMode.auto;
  String _autoPreferredKind = '';
  bool _isFullScan = false;

  /// Current stage of a full scan so repeated SSE snapshots cannot advance or
  /// cut short the wrong step.
  _FullScanStage _fullScanStage = _FullScanStage.idle;
  int _scanAllRun = 0;
  bool _isRetestingAll = false;
  bool get _scanningAll => _isFullScan || _isRetestingAll;

  /// The one route that is tested again from its own menu.
  ProxyChainItem? _retestingItem;
  int _retestAllStage = 0;
  bool _cancelMethodRetest = false;
  bool _autoConnectAfterFullScan = false;
  ({bool isCdn, bool isFragment, ProxyChainItem item})? _activeConnectedTarget;
  bool _wasConnected = false;
  bool _busyConnecting = false;

  /// When a route last failed or passed outside a scan, see [_routeKey].
  final Map<String, int> _failedAt = {};
  final Map<String, int> _passedAt = {};

  /// Older test results say little, because the network changed since.
  int _troubleAt = 0;

  /// Auto picked the live route, and not the user.
  bool _autoChoseLive = false;

  RouteSearch? _search;
  bool _finding = false;
  int _searchTries = 0;
  Timer? _searchAgain;
  Timer? _calm;
  RouteMode? _ownScan;
  DateTime? _bridgesSearchedAt;
  bool _disconnecting = false;
  bool _connectInFlight = false;

  /// What the start of a route with its own tunnel is doing. Null when none is
  /// running.
  String? _connectStage;
  ProxyChainItem _starting = ProxyChainItem.warp;

  /// The WARP variant Connect uses. Empty lets the core pick.
  String _warpVariant = '';
  WarpTests _warpTests = const WarpTests();
  PsiphonTest _psiphonTest = const PsiphonTest();
  VpnGateTests _vpnGateTests = const VpnGateTests();

  /// The VPN Gate server Connect uses. Null uses the fastest.
  VpnGateRelay? _vpnGateRelay;
  int _inFlightTargetSpeed = 0;

  /// The route and mode that [_connectBridge] is starting now.
  ({ProxyChainItem item, TunnelMode mode})? _inFlightTarget;
  int _connectEpoch = 0;
  String _connectError = '';
  bool _busyFreeingPort = false;
  String _portConflictDetail = '';
  bool _portConflictNeedsAdmin = false;
  List<PortProcess> _portConflictAdminProcesses = const [];
  ({
    ProxyChainItem item,
    TunnelMode mode,
    bool direct,
    ProxyChainItem? rollbackChain,
    TunnelMode? rollbackMode,
  })?
  _lastFailedConnect;
  ProxyChainItem? _pendingConnectChain;
  TunnelMode? _pendingConnectMode;
  bool _pendingConnectDirect = false;

  ChainSortMode _sortMode = ChainSortMode.fastest;

  AppSettingsData _settings = const AppSettingsData();
  GeoDataStatus _geoStatus = const GeoDataStatus();
  final ValueNotifier<GeoDataStatus> _geoStatusNotifier =
      ValueNotifier<GeoDataStatus>(const GeoDataStatus());
  final ValueNotifier<int> _routingUiTick = ValueNotifier<int>(0);
  Timer? _settingsEffectTimer;
  LogRequests? _logRequests;
  bool _pendingParseMainConfig = false;
  bool _pendingReconnectOnSettings = false;
  String? _connectedAndroidTunSignature;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    DesktopTrayService.instance.setHandlers(
      onTunnelModeSelected: (mode) {
        if (!mounted || _disposed || _initializing || _shuttingDown) return;
        unawaited(_onModeChanged(mode));
      },
      onQuitRequested: _handleQuitRequested,
      onWindowVisibilityChanged: _onWindowVisibilityChanged,
    );
    _boot();
    if (widget.clientOverride == null) {
      _updates.start();
      _statusNotifier.addListener(_checkUpdateOnConnect);
    }
    if (widget.activationService case final service?) {
      _logRequests = LogRequests(
        service: service,
        device: '${Platform.operatingSystem} $kAppVersion'.trim(),
        readLogs: _readLogs,
        code: () => _settings.sendLogs ? ActiveConfigs.current?.code : null,
        inBackground: () =>
            _isMobile &&
            WidgetsBinding.instance.lifecycleState != AppLifecycleState.resumed,
        lastFile: () async {
          final dir = (await resolveAppDataDir()).path;
          return File('$dir${Platform.pathSeparator}last_log_request');
        },
      );
    }
  }

  Iterable<CoreClient> _cores() => [?_client, ?_linuxTunClient];

  Future<String> _readLogs() async {
    final logs = <String>[];
    for (final core in _cores()) {
      try {
        logs.add(await core.diagnostics());
      } catch (e) {
        logs.add('A core did not answer: $e');
      }
    }
    if (logs.isEmpty) logs.add('The core is not running. $_initError');
    return [...logs, AppLog.waiting].join('\n');
  }

  bool get _isMobile =>
      widget.isMobileOverride ?? (Platform.isAndroid || Platform.isIOS);

  // GitHub may only be reachable once the tunnel is up.
  void _checkUpdateOnConnect() {
    final connected = _statusNotifier.value.connected;
    if (connected && !_updateSawConnected) unawaited(_updates.check());
    if (connected != _updateSawConnected) {
      // The open connection does not survive the change of route.
      widget.activationService?.closePolling();
      unawaited(_logRequests?.run());
    }
    _updateSawConnected = connected;
  }

  Future<void> _installUpdate() async {
    try {
      await _updates.install(
        quit: () => _handleQuitRequested(restarting: true),
      );
    } catch (_) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text('Could not install the update. Try again.'),
        ),
      );
    }
  }

  void _onWindowVisibilityChanged(bool visible) {
    if (_windowVisible == visible) return;
    _windowVisible = visible;
    if (!visible || !mounted || _disposed) return;
    _uiCoalesceTimer?.cancel();
    _uiCoalesceTimer = null;
    _statusNotifier.value = _status;
    _progressNotifier.value = _progress;
    _cdnProgressNotifier.value = _cdnProgress;
    _fragmentProgressNotifier.value = _fragmentProgress;
    _savedProgressNotifier.value = _savedProgress;
    if (_dirtyWhileHidden) {
      _dirtyWhileHidden = false;
      setState(() {});
    } else {
      // Refresh Scan panel offstage state if needed without rebuilding when unchanged.
      setState(() {});
    }
  }

  // The status light reads many fields, so keep the Windows icon in step with
  // every change instead of at each place that could move it.
  @override
  void setState(VoidCallback fn) {
    super.setState(fn);
    _syncTrayState();
  }

  void _scheduleUiRefresh({bool coalesce = false}) {
    if (!_windowVisible) {
      _dirtyWhileHidden = true;
      _syncTrayState();
      return;
    }
    if (coalesce) {
      if (_uiCoalesceTimer?.isActive ?? false) return;
      _uiCoalesceTimer = Timer(const Duration(milliseconds: 120), () {
        _uiCoalesceTimer = null;
        if (mounted && !_disposed && _windowVisible) {
          setState(() {});
        } else if (!_windowVisible) {
          _dirtyWhileHidden = true;
        }
      });
      return;
    }
    _uiCoalesceTimer?.cancel();
    _uiCoalesceTimer = null;
    setState(() {});
  }

  void _invalidateBridgeCaches() {
    _sortedChainsCache = null;
    _sortedSavedChainsCache = null;
  }

  void _invalidateCdnCaches() {
    _sortedCdnCache = null;
    _sortedSavedCdnCache = null;
  }

  void _invalidateFragCaches() {
    _sortedFragCache = null;
    _sortedSavedFragCache = null;
  }

  void _invalidateAllListCaches() {
    _invalidateBridgeCaches();
    _invalidateCdnCaches();
    _invalidateFragCaches();
  }

  List<ProxyChainItem> get _cachedSortedChains =>
      _sortedChainsCache ??= List<ProxyChainItem>.unmodifiable(
        _sortedChains(_chains, sortByIndexWhenOrderFound: true),
      );

  List<ProxyChainItem> get _cachedSortedSavedChains =>
      _sortedSavedChainsCache ??= List<ProxyChainItem>.unmodifiable(
        _sortedChains(_savedChains, sortByIndexWhenOrderFound: false),
      );

  List<ProxyChainItem> get _cachedSortedCdns =>
      _sortedCdnCache ??= List<ProxyChainItem>.unmodifiable(
        List<ProxyChainItem>.of(_cdnItems)..sort(compareBridgesFastest),
      );

  List<ProxyChainItem> get _cachedSortedSavedCdns =>
      _sortedSavedCdnCache ??= List<ProxyChainItem>.unmodifiable(
        List<ProxyChainItem>.of(_savedCdnItems)..sort(compareBridgesFastest),
      );

  List<ProxyChainItem> get _cachedSortedFrags =>
      _sortedFragCache ??= List<ProxyChainItem>.unmodifiable(
        List<ProxyChainItem>.of(_fragmentItems)..sort(compareBridgesFastest),
      );

  List<ProxyChainItem> get _cachedSortedSavedFrags =>
      _sortedSavedFragCache ??= List<ProxyChainItem>.unmodifiable(
        List<ProxyChainItem>.of(_savedFragmentItems)
          ..sort(compareBridgesFastest),
      );

  @override
  void dispose() {
    _disposed = true;
    _routingRowFocus.dispose();
    _logsRowFocus.dispose();
    _logRequests?.stop();
    AppLog.sink = null;
    _settingsEffectTimer?.cancel();
    _persistDebounceTimer?.cancel();
    _uiCoalesceTimer?.cancel();
    _searchAgain?.cancel();
    _calm?.cancel();
    if (Platform.isAndroid) _tile.setMethodCallHandler(null);
    _updates.dispose();
    _statusNotifier.dispose();
    _progressNotifier.dispose();
    _cdnProgressNotifier.dispose();
    _fragmentProgressNotifier.dispose();
    _savedProgressNotifier.dispose();
    _geoStatusNotifier.dispose();
    _routingUiTick.dispose();
    DesktopTrayService.instance.setHandlers();
    WidgetsBinding.instance.removeObserver(this);
    unawaited(_stopLinuxTunnel());
    _client?.dispose();
    _launcher.stop();
    super.dispose();
  }

  Future<void> _shutdownCore({bool restarting = false}) async {
    if (_client != null) {
      if (Platform.isLinux) {
        try {
          await _releaseLinuxTunnel(keepBlock: restarting);
        } catch (_) {}
      }
      if (Platform.isAndroid) {
        _connectedAndroidTunSignature = null;
        try {
          await _launcher.disconnectAndroidVpn().timeout(
            const Duration(seconds: 4),
          );
        } catch (_) {}
      }
      try {
        await _client!.shutdown(
          proxyPort: _settings.proxyPort,
          keepBlock: restarting,
        );
      } catch (_) {
        try {
          await _client!
              .reconcileSystemProxy(
                expectSystemProxy: false,
                proxyPort: _settings.proxyPort,
              )
              .timeout(const Duration(seconds: 2));
        } catch (_) {}
        try {
          await _client!.disconnect().timeout(const Duration(seconds: 3));
        } catch (_) {}
      }
    }
  }

  /// With [restarting], a VPN session leaves apps blocked until the new copy
  /// of the app has reconnected.
  Future<void> _handleQuitRequested({bool restarting = false}) async {
    if (_shuttingDown || _disposed) return;
    _pendingConnectChain = null;
    _pendingConnectMode = null;
    _pendingConnectDirect = false;
    _settingsEffectTimer?.cancel();
    _persistDebounceTimer?.cancel();
    _uiCoalesceTimer?.cancel();

    if (mounted) {
      setState(() {
        _shuttingDown = true;
        _shutdownStatus = 'Shutting down...';
      });
    }
    // Yield briefly so the UI paints the shutdown screen before blocking cleanups.
    await Future<void>.delayed(const Duration(milliseconds: 50));

    try {
      await _saveStateNow().timeout(const Duration(seconds: 2));
    } catch (_) {}

    if (_client != null && mounted) {
      setState(() {
        _shutdownStatus = 'Cleaning up network & proxy...';
      });
    }
    await _shutdownCore(restarting: restarting);
    await DesktopTrayService.instance.removeTrayIcon();

    _disposed = true;
    await _stopLinuxTunnel();
    _client?.dispose();
    await _launcher.stop();
  }

  static const _tile = MethodChannel('dev.choriconnect/tile');

  /// Does what a tap on the tile asked for while the app was closed.
  Future<bool> _checkTile() async {
    final turnOn = await _tile.invokeMethod<bool>('consume');
    if (turnOn == null || turnOn && _status.connected) return false;
    await _switchFromTile(turnOn);
    return true;
  }

  /// The VPN service can change state without the app, so a tap says which
  /// state it wants.
  Future<void> _switchFromTile(bool turnOn) async {
    if (!mounted || _disposed || _shuttingDown || _busyConnecting ||
        _status.connecting) return;
    if (!turnOn) {
      await _disconnect();
    } else if (_status.connected) {
      _syncTrayState();
    } else {
      await _toggleConnect();
    }
  }

  void _syncTrayState({bool closing = false}) {
    if (_shuttingDown && !closing) return;
    if (Platform.isAndroid && !_initializing) {
      unawaited(_tile.invokeMethod<void>('state', {
        'connected': _status.connected,
        'busy': _busyConnecting || _status.connecting,
      }));
    }
    unawaited(
      DesktopTrayService.instance.syncState(
        tunnelMode: _selectedMode,
        busyConnecting: _busyConnecting,
        closeBehavior: _settings.closeBehavior,
        connected: _status.connected,
        killSwitchLocked: _status.killSwitchLocked,
        isDev: kIsDevBuild,
        badge: _trayBadge,
      ),
    );
    _syncTrayHoverText();
  }

  TrayBadge get _trayBadge => switch (_lightStatus) {
    LightStatus.off => TrayBadge.off,
    LightStatus.finding => TrayBadge.finding,
    LightStatus.blocked => TrayBadge.blocked,
    LightStatus.on =>
      _status.mode == TunnelMode.tun ? TrayBadge.vpn : TrayBadge.proxy,
  };

  void _syncTrayHoverText() {
    const name = kIsDevBuild ? 'chori DEV' : 'chori';
    final light = _lightStatus;
    final speeds =
        '↓ ${formatBandwidth(_status.downlinkBytesPerSec)}  '
        '↑ ${formatBandwidth(_status.uplinkBytesPerSec)}';
    final activeMode = _selectedMode.transport == _status.mode
        ? _selectedMode
        : _status.mode;
    final state = switch (light) {
      _ when _status.connected && _status.trouble == RouteTrouble.offline =>
        'No internet',
      _ when light == LightStatus.finding && _routeStuck => 'Route not working',
      LightStatus.off => _disconnecting ? 'Disconnecting' : 'Not connected',
      LightStatus.finding => _busyConnecting ? 'Connecting' : 'Finding a route',
      LightStatus.blocked => 'Traffic blocked',
      LightStatus.on => '${activeMode.label}\n$speeds',
    };
    unawaited(
      DesktopTrayService.instance.setHoverText(
        title: name,
        tooltip: '$name - $state',
      ),
    );
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.detached) {
      // The Android VPN service can outlive its activity.
      if (Platform.isAndroid) {
        if (_persistDebounceTimer?.isActive ?? false) _persistState();
        return;
      }
      unawaited(_handleQuitRequested());
    }
  }

  AppStateData _snapshotState() {
    return AppStateData(
      settings: _settings,
      bridges: List<ProxyChainItem>.of(_chains),
      savedBridges: List<ProxyChainItem>.of(_savedChains),
      cdnItems: List<ProxyChainItem>.of(_cdnItems),
      savedCdnItems: List<ProxyChainItem>.of(_savedCdnItems),
      fragmentItems: List<ProxyChainItem>.of(_fragmentItems),
      savedFragmentItems: List<ProxyChainItem>.of(_savedFragmentItems),
      selectedBridgeId: _selectedChain?.hop.id ?? '',
      selectedCdnId: _selectedCdn?.hop.id ?? '',
      selectedFragmentId: _selectedFragment?.hop.id ?? '',
      selectedMode: _selectedMode,
      selectedApps: _selectedApps,
      selectedRouteMode: _routeMode,
      autoPreferredKind: _autoPreferredKind,
      wasConnected: _wasConnected,
      sortOrderFound: _sortMode == ChainSortMode.orderFound,
      directSpeedBytesPerSec: _directSpeed.speedBytesPerSec,
      directSpeedTestedAt: _directSpeed.testedAt,
      allScannedAt: _allScannedAt,
      fragmentScannedAt: _fragmentScannedAt,
      cdnScannedAt: _cdnScannedAt,
      bridgeScannedAt: _bridgeScannedAt,
      torResult: _torResult,
      warpTests: _warpTests,
      warpVariant: _warpVariant,
      psiphonTest: _psiphonTest,
      vpnGateTests: _vpnGateTests,
      vpnGateRelay: _vpnGateRelay,
    );
  }

  Future<void> _saveStateNow() {
    _persistDebounceTimer?.cancel();
    _persistDebounceTimer = null;
    return widget.storage.save(_snapshotState());
  }

  void _persistState() {
    unawaited(_saveStateNow());
  }

  void _schedulePersistState() {
    if (_persistDebounceTimer?.isActive ?? false) return;
    _persistDebounceTimer = Timer(const Duration(milliseconds: 1500), () {
      if (_disposed) return;
      _persistState();
    });
  }

  bool _isChainSaved(String hopId) {
    return hopId.isNotEmpty && _savedChains.any((c) => c.hop.id == hopId);
  }

  bool _isCdnSaved(String hopId) {
    return hopId.isNotEmpty && _savedCdnItems.any((c) => c.hop.id == hopId);
  }

  bool _isFragmentSaved(String hopId) {
    return hopId.isNotEmpty &&
        _savedFragmentItems.any((c) => c.hop.id == hopId);
  }

  ProxyChainItem? _firstAvailableBridge() {
    if (_savedChains.isNotEmpty) return _savedChains.first;
    final sorted = _sortedChains(_chains, sortByIndexWhenOrderFound: true);
    return sorted.isNotEmpty ? sorted.first : null;
  }

  ProxyChainItem? _firstAvailableCdn() {
    if (_savedCdnItems.isNotEmpty) return _savedCdnItems.first;
    final sorted = List<ProxyChainItem>.of(_cdnItems)
      ..sort(compareBridgesFastest);
    return sorted.isNotEmpty ? sorted.first : null;
  }

  ProxyChainItem? _fastestAvailableBridge() {
    final all = [..._savedChains, ..._chains];
    if (all.isEmpty) return null;
    all.sort(_compareLiveFastest);
    return all.first;
  }

  ProxyChainItem? _fastestAvailableCdn() {
    final all = [..._savedCdnItems, ..._cdnItems];
    if (all.isEmpty) return null;
    all.sort(_compareLiveFastest);
    return all.first;
  }

  ProxyChainItem? _firstAvailableFragment() {
    if (_savedFragmentItems.isNotEmpty) return _savedFragmentItems.first;
    final sorted = List<ProxyChainItem>.of(_fragmentItems)
      ..sort(compareBridgesFastest);
    return sorted.isNotEmpty ? sorted.first : null;
  }

  ProxyChainItem? _fastestAvailableFragment() {
    final all = [..._savedFragmentItems, ..._fragmentItems];
    if (all.isEmpty) return null;
    all.sort(_compareLiveFastest);
    return all.first;
  }

  ({bool isCdn, bool isFragment, ProxyChainItem item})?
  _fastestOverallTarget() {
    final cdn = _fastestAvailableCdn();
    final frag = _fastestAvailableFragment();
    final bridge = _fastestAvailableBridge();
    final candidates = <({bool isCdn, bool isFragment, ProxyChainItem item})>[
      if (cdn != null) (isCdn: true, isFragment: false, item: cdn),
      if (frag != null) (isCdn: false, isFragment: true, item: frag),
      if (bridge != null) (isCdn: false, isFragment: false, item: bridge),
    ];
    if (candidates.isEmpty) return null;
    candidates.sort((a, b) => _compareLiveFastest(a.item, b.item));
    return candidates.first;
  }

  ({bool isCdn, bool isFragment, ProxyChainItem item})?
  _fastestTargetForRouteMode() {
    final item = switch (_routeMode) {
      RouteMode.auto ||
      RouteMode.warp ||
      RouteMode.psiphon ||
      RouteMode.vpnGate ||
      RouteMode.tor => null,
      RouteMode.cdn => _fastestAvailableCdn(),
      RouteMode.fragment => _fastestAvailableFragment(),
      RouteMode.bridge => _fastestAvailableBridge(),
    };
    if (_routeMode == RouteMode.auto) return _fastestOverallTarget();
    if (item == null) return null;
    return (
      isCdn: _routeMode == RouteMode.cdn,
      isFragment: _routeMode == RouteMode.fragment,
      item: item,
    );
  }

  /// A route above this is worth connecting to before the scan ends: 1 MB/s,
  /// or half the direct speed on slower lines. Zero when direct is blocked.
  int get _goodRouteSpeed =>
      math.max(0, math.min(_directSpeed.speedBytesPerSec ~/ 2, 1024 * 1024));

  ({bool isCdn, bool isFragment, ProxyChainItem item})?
  _targetForActiveStatus() {
    if (!_status.connected || _status.activeChainId.isEmpty) return null;
    final activeId = _status.activeChainId;
    if (_activeStatusIsFragment) {
      final frag =
          _findFragmentById(activeId) ??
          (_activeConnectedTarget?.item.hop.id == activeId
              ? _activeConnectedTarget!.item
              : null);
      if (frag != null) {
        return (isCdn: false, isFragment: true, item: frag);
      }
    }
    if (_activeStatusIsCdn) {
      final cdn =
          _findCdnById(activeId) ??
          (_activeConnectedTarget?.item.hop.id == activeId
              ? _activeConnectedTarget!.item
              : null);
      if (cdn != null) {
        return (isCdn: true, isFragment: false, item: cdn);
      }
    }
    final bridge =
        _findChainById(activeId) ??
        (_activeConnectedTarget?.item.hop.id == activeId
            ? _activeConnectedTarget!.item
            : null);
    if (bridge != null) {
      return (isCdn: false, isFragment: false, item: bridge);
    }
    final managed = switch (_liveMethod) {
      RouteMode.warp => ProxyChainItem.warpRoute(
        _status.warpRoute?.variant ?? '',
        label: _status.activeLabel,
      ),
      RouteMode.psiphon => ProxyChainItem.psiphon,
      RouteMode.vpnGate => _vpnGateTests.route(_status.vpnGateRelay),
      RouteMode.tor => _activeTor ?? ProxyChainItem.tor,
      _ => null,
    };
    if (managed != null) {
      return (isCdn: false, isFragment: false, item: managed);
    }
    return _activeConnectedTarget;
  }

  ({bool isCdn, bool isFragment, ProxyChainItem item})? get _effectiveTarget {
    switch (_routeMode) {
      case RouteMode.cdn:
        final cdn = _selectedCdn ?? _firstAvailableCdn();
        if (cdn == null) return null;
        return (isCdn: true, isFragment: false, item: cdn);
      case RouteMode.fragment:
        final frag = _selectedFragment ?? _firstAvailableFragment();
        if (frag == null) return null;
        return (isCdn: false, isFragment: true, item: frag);
      case RouteMode.warp:
        return (
          isCdn: false,
          isFragment: false,
          item: _status.connected &&
                  _status.activeChainId == ProxyChainItem.warp.hop.id
              ? ProxyChainItem.warpRoute(
                  _warpVariant,
                  label: _status.activeLabel,
                )
              : ProxyChainItem.warpRoute(_warpVariant),
        );
      case RouteMode.psiphon:
        return (
          isCdn: false,
          isFragment: false,
          item: ProxyChainItem.psiphon,
        );
      case RouteMode.vpnGate:
        return (
          isCdn: false,
          isFragment: false,
          item: _vpnGateTests.route(
            _status.connected
                ? _status.vpnGateRelay ?? _vpnGateRelay
                : _vpnGateRelay,
          ),
        );
      case RouteMode.tor:
        return (
          isCdn: false,
          isFragment: false,
          item: _activeTor ?? _torResult ?? ProxyChainItem.tor,
        );
      case RouteMode.bridge:
        final bridge = _selectedChain ?? _firstAvailableBridge();
        if (bridge == null) return null;
        return (isCdn: false, isFragment: false, item: bridge);
      case RouteMode.auto:
        if (_status.connected) {
          return _targetForActiveStatus() ?? _fastestOverallTarget();
        }
        return _fastestOverallTarget();
    }
  }

  /// The method of the live route, which differs from the picked one in Auto.
  RouteMode get _liveMethod {
    final id = _status.activeChainId;
    if (id == ProxyChainItem.warp.hop.id) return RouteMode.warp;
    if (id == ProxyChainItem.psiphon.hop.id) return RouteMode.psiphon;
    if (id == ProxyChainItem.vpnGate.hop.id) return RouteMode.vpnGate;
    if (id == ProxyChainItem.tor.hop.id) return RouteMode.tor;
    if (_activeStatusIsCdn) return RouteMode.cdn;
    if (_activeStatusIsFragment) return RouteMode.fragment;
    return RouteMode.bridge;
  }

  /// The Tor method carrying traffic now, or null when Tor is not in use.
  ProxyChainItem? get _activeTor =>
      _status.connected && _status.activeChainId == ProxyChainItem.tor.hop.id
      ? _status.torResult
      : null;

  bool get _activeStatusIsCdn {
    final activeId = _status.activeChainId;
    if (activeId.isEmpty) return false;
    return activeId.startsWith('cdn-') ||
        _cdnItems.any((c) => c.hop.id == activeId) ||
        _savedCdnItems.any((c) => c.hop.id == activeId);
  }

  bool get _activeStatusIsFragment {
    final activeId = _status.activeChainId;
    if (activeId.isEmpty) return false;
    return activeId.startsWith('frag-') ||
        _fragmentItems.any((c) => c.hop.id == activeId) ||
        _savedFragmentItems.any((c) => c.hop.id == activeId);
  }

  bool get _activeStatusIsDirect =>
      _activeStatusIsCdn || _activeStatusIsFragment;

  void _toggleSaveFragment(ProxyChainItem item) {
    final id = item.hop.id;
    if (id.isEmpty) return;
    setState(() {
      final existingIdx = _savedFragmentItems.indexWhere((c) => c.hop.id == id);
      if (existingIdx >= 0) {
        _savedFragmentItems.removeAt(existingIdx);
        if (!_status.connected &&
            _selectedFragment?.hop.id == id &&
            !_fragmentItems.any((c) => c.hop.id == id)) {
          _selectedFragment = _savedFragmentItems.isNotEmpty
              ? _savedFragmentItems.first
              : (_fragmentItems.isNotEmpty ? _fragmentItems.first : null);
        }
      } else {
        _savedFragmentItems.add(item);
      }
      _invalidateFragCaches();
    });
    _persistState();
  }

  void _toggleSaveCdn(ProxyChainItem item) {
    final id = item.hop.id;
    if (id.isEmpty) return;
    setState(() {
      final existingIdx = _savedCdnItems.indexWhere((c) => c.hop.id == id);
      if (existingIdx >= 0) {
        _savedCdnItems.removeAt(existingIdx);
        if (!_status.connected &&
            _selectedCdn?.hop.id == id &&
            !_cdnItems.any((c) => c.hop.id == id)) {
          _selectedCdn = _savedCdnItems.isNotEmpty
              ? _savedCdnItems.first
              : (_cdnItems.isNotEmpty ? _cdnItems.first : null);
        }
      } else {
        _savedCdnItems.add(item);
      }
      _invalidateCdnCaches();
    });
    _persistState();
  }

  List<ProxyChainItem> _sortedChains(
    List<ProxyChainItem> items, {
    required bool sortByIndexWhenOrderFound,
  }) {
    final list = List<ProxyChainItem>.of(items);
    if (_sortMode == ChainSortMode.fastest) {
      list.sort(compareBridgesFastest);
    } else if (sortByIndexWhenOrderFound) {
      list.sort((a, b) => a.index.compareTo(b.index));
    }
    return list;
  }

  void _toggleSaveChain(ProxyChainItem item) {
    final id = item.hop.id;
    if (id.isEmpty) return;
    setState(() {
      final existingIdx = _savedChains.indexWhere((c) => c.hop.id == id);
      if (existingIdx >= 0) {
        _savedChains.removeAt(existingIdx);
        if (!_status.connected &&
            _selectedChain?.hop.id == id &&
            !_chains.any((c) => c.hop.id == id)) {
          _selectedChain = _savedChains.isNotEmpty
              ? _savedChains.first
              : (_chains.isNotEmpty ? _chains.first : null);
        }
      } else {
        _savedChains.add(item);
      }
      _invalidateBridgeCaches();
    });
    _persistState();
  }

  /// Two letters: where this device is online without a route, and where the
  /// server of a custom config is.
  String _homeCountry = '';
  Place _customExit = const Place();

  bool _askingHomeCountry = false;

  Future<void> _findHomeCountry() async {
    if (_homeCountry.isNotEmpty || _askingHomeCountry) return;
    _askingHomeCountry = true;
    try {
      final country = await _client!.homeCountry();
      if (mounted && country.isNotEmpty) {
        setState(() => _homeCountry = country);
      }
    } catch (_) {
      // The flag stays away until the next change of the connection.
    } finally {
      _askingHomeCountry = false;
    }
  }

  Future<void> _findExitCountry(String address) async {
    if (MainConfigPreset.fromUri(_settings.mainConfigUri) !=
        MainConfigPreset.custom) {
      return;
    }
    Place? place;
    try {
      place = (await _client!.placesOf([address]))[address];
    } catch (_) {
      // An old flag would be wrong for a new server.
    }
    if (mounted) setState(() => _customExit = place ?? const Place());
  }

  /// Some routes have no country yet, because nobody answered.
  bool _countriesMissing = false;

  /// Fills in where the address of each known route leads. A scan does it for
  /// the routes it finds.
  Future<void> _findCountries() async {
    _countriesMissing = false;
    final lists = [
      _savedChains,
      _chains,
      _savedCdnItems,
      _cdnItems,
      _savedFragmentItems,
      _fragmentItems,
    ];
    final asked = {
      for (final c in lists.expand((l) => l)) c.hop.address,
      for (final c in _warpTests.working) c.server.address,
    }..remove('');
    if (asked.isEmpty) return;
    final Map<String, Place> found;
    try {
      found = await _client!.placesOf(asked);
    } catch (_) {
      _countriesMissing = true;
      return;
    }
    if (!mounted) return;
    _countriesMissing = found.values.any((place) => place.country.isEmpty);
    // A host name that no longer exists has only the flag in a bridge's name.
    final named = {
      for (final c in lists.expand((l) => l))
        if (countryOfFlag(c.hop.remark) case final flag when flag.isNotEmpty)
          c.hop.address: flag,
    };
    ProxyChainItem update(ProxyChainItem c) {
      final address = c.hop.address;
      if (!asked.contains(address)) return c;
      final place = found[address];
      return c.withPlace(
        Place(
          country: place?.knownCountry ?? named[address] ?? c.country,
          cloudflare: place?.cloudflare ?? c.cloudflare,
        ),
      );
    }

    setState(() {
      for (final list in lists) {
        list.setAll(0, list.map(update).toList());
      }
      if (_selectedChain case final c?) _selectedChain = update(c);
      if (_selectedCdn case final c?) _selectedCdn = update(c);
      if (_selectedFragment case final c?) _selectedFragment = update(c);
      _warpTests = _warpTests.withPlaces(found);
      _invalidateAllListCaches();
    });
    _persistState();
  }

  Future<void> _boot() async {
    setState(() {
      _initializing = true;
      _initError = '';
    });

    final saved = await widget.storage.load();
    final osStartupEnabled = await StartupService.instance.isEnabled();
    if (!mounted) return;

    final effectiveSettings =
        (osStartupEnabled != null &&
            osStartupEnabled != saved.settings.runAtStartup)
        ? saved.settings.copyWith(runAtStartup: osStartupEnabled)
        : saved.settings;

    final allRestored = [...saved.savedBridges, ...saved.bridges];
    ProxyChainItem? restoredChain;
    if (allRestored.isNotEmpty) {
      restoredChain = allRestored.cast<ProxyChainItem?>().firstWhere(
        (b) => b?.hop.id == saved.selectedBridgeId,
        orElse: () => allRestored.first,
      );
    }

    final allRestoredCdn = [...saved.savedCdnItems, ...saved.cdnItems];
    ProxyChainItem? restoredCdn;
    if (allRestoredCdn.isNotEmpty) {
      restoredCdn = allRestoredCdn.cast<ProxyChainItem?>().firstWhere(
        (c) => c?.hop.id == saved.selectedCdnId,
        orElse: () => allRestoredCdn.first,
      );
    }

    final allRestoredFragments = [
      ...saved.savedFragmentItems,
      ...saved.fragmentItems,
    ];
    ProxyChainItem? restoredFragment;
    if (allRestoredFragments.isNotEmpty) {
      restoredFragment = allRestoredFragments
          .cast<ProxyChainItem?>()
          .firstWhere(
            (c) => c?.hop.id == saved.selectedFragmentId,
            orElse: () => allRestoredFragments.first,
          );
    }

    setState(() {
      _settings = effectiveSettings;
      _savedChains
        ..clear()
        ..addAll(saved.savedBridges);
      _chains
        ..clear()
        ..addAll(saved.bridges);
      _savedCdnItems
        ..clear()
        ..addAll(saved.savedCdnItems);
      _cdnItems
        ..clear()
        ..addAll(saved.cdnItems);
      _savedFragmentItems
        ..clear()
        ..addAll(saved.savedFragmentItems);
      _fragmentItems
        ..clear()
        ..addAll(saved.fragmentItems);
      _invalidateAllListCaches();
      _selectedChain = restoredChain;
      _selectedCdn = restoredCdn;
      _selectedFragment = restoredFragment;
      _selectedMode = saved.selectedMode;
      _selectedApps = saved.selectedApps;
      _routeMode = saved.selectedRouteMode;
      _autoPreferredKind = saved.autoPreferredKind;
      _wasConnected = saved.wasConnected;
      _sortMode = saved.sortOrderFound
          ? ChainSortMode.orderFound
          : ChainSortMode.fastest;
      if (saved.directSpeedTestedAt > 0 || saved.directSpeedBytesPerSec != 0) {
        _directSpeed = DirectSpeedStatus(
          running: false,
          speedBytesPerSec: saved.directSpeedBytesPerSec,
          testedAt: saved.directSpeedTestedAt,
        );
      }
      _allScannedAt = saved.allScannedAt;
      _fragmentScannedAt = saved.fragmentScannedAt;
      _cdnScannedAt = saved.cdnScannedAt;
      _bridgeScannedAt = saved.bridgeScannedAt;
      _torResult = saved.torResult;
      _warpTests = saved.warpTests;
      _warpVariant = saved.warpVariant;
      _psiphonTest = saved.psiphonTest;
      _vpnGateTests = saved.vpnGateTests.limit(_settings.maxVpnGateResults);
      _vpnGateRelay = saved.vpnGateRelay;
    });
    if (effectiveSettings.runAtStartup != saved.settings.runAtStartup) {
      _persistState();
    }
    if (effectiveSettings.runAtStartup) {
      unawaited(StartupService.instance.setEnabled(true).catchError((_) {}));
    }
    _syncTrayState();

    try {
      if (widget.clientOverride != null) {
        _client = widget.clientOverride;
      } else {
        final endpoint = await _launcher.start();
        if (_disposed) {
          await _launcher.stop();
          return;
        }
        _client = CoreClient(endpoint);
      }
      AppLog.sink = (text) => _client!.addLog(text);
      _launcher.onDied = () => unawaited(_reviveCore());
      _linuxTunLauncher.onDied = () => unawaited(_reviveCore(tunnel: true));

      final st = await _client!.getStatus();
      _client!.listenEvents(
        onProgress: (p) {
          if (!mounted) return;
          final bool wasRunning = _progress.running;
          final bool hasAnyBridges =
              _chains.isNotEmpty || _savedChains.isNotEmpty;
          final bool structuralChange =
              _progress.running != p.running ||
              (_progress.phase == 'idle') != (p.phase == 'idle') ||
              (_progress.phase == 'error') != (p.phase == 'error') ||
              _progress.mainConfigRemark != p.mainConfigRemark ||
              (!hasAnyBridges && _progress.message != p.message) ||
              (p.phase == 'error' && _progress.error != p.error);
          _progress = p;
          if (_windowVisible) {
            _progressNotifier.value = p;
          }
          if (structuralChange) {
            _scheduleUiRefresh();
          }
          if (wasRunning &&
              !p.running &&
              p.phase != 'stopped' &&
              p.phase != 'error') {
            _bridgeScannedAt = DateTime.now().millisecondsSinceEpoch;
          }
          if (wasRunning &&
              !p.running &&
              (_chains.isNotEmpty || _persistDebounceTimer != null)) {
            _persistState();
          }
          // A reconnected event stream repeats the state of every scan. Only
          // the end of the running stage moves a full scan on.
          if (wasRunning &&
              !p.running &&
              _isFullScan &&
              _fullScanStage == _FullScanStage.bridges) {
            _onFullScanBridgesDone(p.phase);
          } else if (!p.running && _isRetestingAll && _retestAllStage == 2) {
            if (p.phase == 'stopped') {
              _isRetestingAll = false;
              _scheduleUiRefresh();
            } else {
              unawaited(_advanceRetestAll(3));
            }
          } else if (wasRunning &&
              !p.running &&
              !_isFullScan &&
              !_isRetestingAll &&
              p.phase != 'stopped') {
            _maybeSwitchAutoToFasterAfterScan();
          }
        },
        onChainFound: (item) {
          if (!mounted) return;
          final existingIdx = _chains.indexWhere(
            (c) => c.hop.id == item.hop.id,
          );
          if (existingIdx >= 0) {
            _chains[existingIdx] = item;
          } else {
            _chains.add(item);
          }
          final savedIdx = _savedChains.indexWhere(
            (c) => c.hop.id == item.hop.id,
          );
          if (savedIdx >= 0) {
            _savedChains[savedIdx] = item;
          }
          if (_status.connected && _status.activeChainId == item.hop.id) {
            _selectedChain = item;
            if (!_activeStatusIsDirect) {
              _activeConnectedTarget = (
                isCdn: false,
                isFragment: false,
                item: item,
              );
            }
          } else {
            _selectedChain ??= item;
          }
          _bridgeScannedAt = DateTime.now().millisecondsSinceEpoch;
          _invalidateBridgeCaches();
          _scheduleUiRefresh(coalesce: _chains.length > 1);
          _schedulePersistState();
          _maybeAutoConnectOrSwitchDuringScan();
        },
        onChainsSnapshot: (list) {
          if (!mounted) return;
          _chains
            ..clear()
            ..addAll(list);
          _invalidateBridgeCaches();
          for (final item in list) {
            final savedIdx = _savedChains.indexWhere(
              (c) => c.hop.id == item.hop.id,
            );
            if (savedIdx >= 0) {
              _savedChains[savedIdx] = item;
            }
          }
          if (_status.connected && _status.activeChainId.isNotEmpty) {
            final active = _findChainById(_status.activeChainId);
            if (active != null) {
              _selectedChain = active;
              if (!_activeStatusIsDirect) {
                _activeConnectedTarget = (
                  isCdn: false,
                  isFragment: false,
                  item: active,
                );
              }
            }
          }
          final picked = _selectedChain?.hop.id;
          if (picked == null ||
              !_status.connected &&
                  !_isChainSaved(picked) &&
                  !list.any((c) => c.hop.id == picked)) {
            _selectedChain = _firstAvailableBridge();
          }
          if (list.isNotEmpty) _bridgeScannedAt = _lastTestedAt(list);
          _scheduleUiRefresh(coalesce: _chains.length > 1);
          _schedulePersistState();
          _maybeAutoConnectOrSwitchDuringScan();
        },
        onCdnProgress: (p) {
          if (!mounted) return;
          final bool wasRunning = _cdnProgress.running;
          final bool structuralChange =
              _cdnProgress.running != p.running ||
              (_cdnProgress.phase == 'idle') != (p.phase == 'idle') ||
              (_cdnProgress.phase == 'error') != (p.phase == 'error') ||
              (_cdnItems.isEmpty && _cdnProgress.message != p.message) ||
              (p.phase == 'error' && _cdnProgress.error != p.error);
          _cdnProgress = p;
          if (_windowVisible) {
            _cdnProgressNotifier.value = p;
          }
          if (structuralChange) {
            _scheduleUiRefresh();
          }
          if (wasRunning &&
              !p.running &&
              p.phase != 'stopped' &&
              p.phase != 'error') {
            _cdnScannedAt = DateTime.now().millisecondsSinceEpoch;
          }
          if (wasRunning &&
              !p.running &&
              (_cdnItems.isNotEmpty || _persistDebounceTimer != null)) {
            _persistState();
          }
          if (wasRunning &&
              !p.running &&
              _isFullScan &&
              _fullScanStage == _FullScanStage.cdn) {
            if (p.phase == 'stopped') {
              _isFullScan = false;
              _fullScanStage = _FullScanStage.idle;
              _autoConnectAfterFullScan = false;
              _scheduleUiRefresh();
            } else {
              _fullScanStage = _FullScanStage.fragment;
              unawaited(_startFragmentScan());
            }
          } else if (!p.running && _isRetestingAll && _retestAllStage == 0) {
            if (p.phase == 'stopped') {
              _isRetestingAll = false;
              _scheduleUiRefresh();
            } else {
              unawaited(_advanceRetestAll(1));
            }
          } else if (wasRunning &&
              !p.running &&
              !_isFullScan &&
              !_isRetestingAll &&
              p.phase != 'stopped') {
            _maybeSwitchAutoToFasterAfterScan();
          }
        },
        onCdnFound: (item) {
          if (!mounted) return;
          final existingIdx = _cdnItems.indexWhere(
            (c) => c.hop.id == item.hop.id,
          );
          if (existingIdx >= 0) {
            _cdnItems[existingIdx] = item;
          } else {
            _cdnItems.add(item);
          }
          _cdnItems.sort(compareBridgesFastest);
          final savedIdx = _savedCdnItems.indexWhere(
            (c) => c.hop.id == item.hop.id,
          );
          if (savedIdx >= 0) {
            _savedCdnItems[savedIdx] = item;
          }
          if (_status.connected && _status.activeChainId == item.hop.id) {
            _selectedCdn = item;
            if (_activeStatusIsCdn) {
              _activeConnectedTarget = (
                isCdn: true,
                isFragment: false,
                item: item,
              );
            }
          } else if (!(_status.connected && _activeStatusIsCdn) &&
              (_selectedCdn == null || !_isCdnSaved(_selectedCdn!.hop.id))) {
            _selectedCdn = _cdnItems.first;
          } else {
            _selectedCdn ??= item;
          }
          _cdnScannedAt = DateTime.now().millisecondsSinceEpoch;
          _invalidateCdnCaches();
          _scheduleUiRefresh(coalesce: _cdnItems.length > 1);
          _schedulePersistState();
          _maybeAutoConnectOrSwitchDuringScan();
        },
        onCdnSnapshot: (list) {
          if (!mounted) return;
          _cdnItems
            ..clear()
            ..addAll(list);
          _invalidateCdnCaches();
          for (final item in list) {
            final savedIdx = _savedCdnItems.indexWhere(
              (c) => c.hop.id == item.hop.id,
            );
            if (savedIdx >= 0) {
              _savedCdnItems[savedIdx] = item;
            }
          }
          if (_status.connected && _status.activeChainId.isNotEmpty) {
            final active = _findCdnById(_status.activeChainId);
            if (active != null) {
              _selectedCdn = active;
              if (_activeStatusIsCdn) {
                _activeConnectedTarget = (
                  isCdn: true,
                  isFragment: false,
                  item: active,
                );
              }
            }
          }
          final picked = _selectedCdn?.hop.id;
          if (picked == null ||
              !_status.connected &&
                  !_isCdnSaved(picked) &&
                  !list.any((c) => c.hop.id == picked)) {
            _selectedCdn = _firstAvailableCdn();
          }
          if (list.isNotEmpty) _cdnScannedAt = _lastTestedAt(list);
          _scheduleUiRefresh(coalesce: _cdnItems.length > 1);
          _schedulePersistState();
          _maybeAutoConnectOrSwitchDuringScan();
        },
        onFragmentProgress: (p) {
          if (!mounted) return;
          final bool wasRunning = _fragmentProgress.running;
          final bool structuralChange =
              _fragmentProgress.running != p.running ||
              (_fragmentProgress.phase == 'idle') != (p.phase == 'idle') ||
              (_fragmentProgress.phase == 'error') != (p.phase == 'error') ||
              (_fragmentItems.isEmpty &&
                  _fragmentProgress.message != p.message) ||
              (p.phase == 'error' && _fragmentProgress.error != p.error);
          _fragmentProgress = p;
          if (_windowVisible) {
            _fragmentProgressNotifier.value = p;
          }
          if (structuralChange) {
            _scheduleUiRefresh();
          }
          if (wasRunning &&
              !p.running &&
              p.phase != 'stopped' &&
              p.phase != 'error') {
            _fragmentScannedAt = DateTime.now().millisecondsSinceEpoch;
          }
          if (wasRunning &&
              !p.running &&
              (_fragmentItems.isNotEmpty || _persistDebounceTimer != null)) {
            _persistState();
          }
          if (wasRunning &&
              !p.running &&
              _isFullScan &&
              _fullScanStage == _FullScanStage.fragment) {
            _onFullScanFragmentDone(p.phase);
          } else if (!p.running && _isRetestingAll && _retestAllStage == 1) {
            if (p.phase == 'stopped') {
              _isRetestingAll = false;
              _scheduleUiRefresh();
            } else {
              unawaited(_advanceRetestAll(2));
            }
          } else if (wasRunning &&
              !p.running &&
              !_isFullScan &&
              !_isRetestingAll &&
              p.phase != 'stopped') {
            _maybeSwitchAutoToFasterAfterScan();
          }
        },
        onFragmentFound: (item) {
          if (!mounted) return;
          final existingIdx = _fragmentItems.indexWhere(
            (c) => c.hop.id == item.hop.id,
          );
          if (existingIdx >= 0) {
            _fragmentItems[existingIdx] = item;
          } else {
            _fragmentItems.add(item);
          }
          _fragmentItems.sort(compareBridgesFastest);
          final savedIdx = _savedFragmentItems.indexWhere(
            (c) => c.hop.id == item.hop.id,
          );
          if (savedIdx >= 0) {
            _savedFragmentItems[savedIdx] = item;
          }
          if (_status.connected && _status.activeChainId == item.hop.id) {
            _selectedFragment = item;
            if (_activeStatusIsFragment) {
              _activeConnectedTarget = (
                isCdn: false,
                isFragment: true,
                item: item,
              );
            }
          } else if (!(_status.connected && _activeStatusIsFragment) &&
              (_selectedFragment == null ||
                  !_isFragmentSaved(_selectedFragment!.hop.id))) {
            _selectedFragment = _fragmentItems.first;
          } else {
            _selectedFragment ??= item;
          }
          _fragmentScannedAt = DateTime.now().millisecondsSinceEpoch;
          _invalidateFragCaches();
          _scheduleUiRefresh(coalesce: _fragmentItems.length > 1);
          _schedulePersistState();
          _maybeAutoConnectOrSwitchDuringScan();
        },
        onFragmentSnapshot: (list) {
          if (!mounted) return;
          _fragmentItems
            ..clear()
            ..addAll(list);
          _invalidateFragCaches();
          for (final item in list) {
            final savedIdx = _savedFragmentItems.indexWhere(
              (c) => c.hop.id == item.hop.id,
            );
            if (savedIdx >= 0) {
              _savedFragmentItems[savedIdx] = item;
            }
          }
          if (_status.connected && _status.activeChainId.isNotEmpty) {
            final active = _findFragmentById(_status.activeChainId);
            if (active != null) {
              _selectedFragment = active;
              if (_activeStatusIsFragment) {
                _activeConnectedTarget = (
                  isCdn: false,
                  isFragment: true,
                  item: active,
                );
              }
            }
          }
          final picked = _selectedFragment?.hop.id;
          if (picked == null ||
              !_status.connected &&
                  !_isFragmentSaved(picked) &&
                  !list.any((c) => c.hop.id == picked)) {
            _selectedFragment = _firstAvailableFragment();
          }
          if (list.isNotEmpty) _fragmentScannedAt = _lastTestedAt(list);
          _scheduleUiRefresh(coalesce: _fragmentItems.length > 1);
          _schedulePersistState();
          _maybeAutoConnectOrSwitchDuringScan();
        },
        onTorScan: _handleTorScan,
        onConnectStage: _handleConnectStage,
        onWarpTest: _handleWarpTest,
        onVpnGateTest: _handleVpnGateTest,
        onDirectSpeed: (ds) {
          if (!mounted) return;
          final bool wasRunning = _directSpeed.running;
          _directSpeed = ds;
          _scheduleUiRefresh();
          if (!ds.running && wasRunning && ds.testedAt > 0) {
            _persistState();
          }
          // The Tor scan runs a speed test of its own.
          if (!ds.running &&
              wasRunning &&
              _isFullScan &&
              _fullScanStage == _FullScanStage.direct) {
            if (ds.error == 'stopped') {
              _isFullScan = false;
              _fullScanStage = _FullScanStage.idle;
              _autoConnectAfterFullScan = false;
              _scheduleUiRefresh();
            } else {
              _fullScanStage = _FullScanStage.cdn;
              unawaited(_startCdnScan());
            }
          }
        },
        onSavedProgress: (p) {
          if (!mounted) return;
          final bool wasRunning = _savedProgress.running;
          final bool structuralChange =
              _savedProgress.running != p.running ||
              (_savedProgress.phase == 'idle') != (p.phase == 'idle') ||
              (_savedProgress.phase == 'error') != (p.phase == 'error') ||
              (p.phase == 'error' && _savedProgress.error != p.error);
          _savedProgress = p;
          if (_windowVisible) {
            _savedProgressNotifier.value = p;
          }
          if (structuralChange) {
            _scheduleUiRefresh();
          }
          if (wasRunning && !p.running) {
            _retestingItem = null;
            if (_isRetestingAll && _retestAllStage == 3) {
              if (p.phase == 'stopped') {
                _isRetestingAll = false;
                _scheduleUiRefresh();
              } else {
                unawaited(_advanceRetestAll(4, failed: p.phase == 'error'));
              }
            }
            _persistState();
          }
        },
        onSavedItemTested: (item, alive) {
          if (!mounted) return;
          if (item.isCdn) {
            final idx = _savedCdnItems.indexWhere(
              (c) => c.hop.id == item.hop.id,
            );
            if (idx >= 0) _savedCdnItems[idx] = item;
            final scanIdx = _cdnItems.indexWhere(
              (c) => c.hop.id == item.hop.id,
            );
            if (scanIdx >= 0) _cdnItems[scanIdx] = item;
            if (_selectedCdn?.hop.id == item.hop.id) _selectedCdn = item;
            if (_status.connected &&
                _status.activeChainId == item.hop.id &&
                _activeStatusIsCdn) {
              _activeConnectedTarget = (
                isCdn: true,
                isFragment: false,
                item: item,
              );
            }
            _invalidateCdnCaches();
          } else if (item.isFragment) {
            final idx = _savedFragmentItems.indexWhere(
              (c) => c.hop.id == item.hop.id,
            );
            if (idx >= 0) _savedFragmentItems[idx] = item;
            final scanIdx = _fragmentItems.indexWhere(
              (c) => c.hop.id == item.hop.id,
            );
            if (scanIdx >= 0) _fragmentItems[scanIdx] = item;
            if (_selectedFragment?.hop.id == item.hop.id) {
              _selectedFragment = item;
            }
            if (_status.connected &&
                _status.activeChainId == item.hop.id &&
                _activeStatusIsFragment) {
              _activeConnectedTarget = (
                isCdn: false,
                isFragment: true,
                item: item,
              );
            }
            _invalidateFragCaches();
          } else {
            final idx = _savedChains.indexWhere((c) => c.hop.id == item.hop.id);
            if (idx >= 0) _savedChains[idx] = item;
            final scanIdx = _chains.indexWhere((c) => c.hop.id == item.hop.id);
            if (scanIdx >= 0) _chains[scanIdx] = item;
            if (_selectedChain?.hop.id == item.hop.id) _selectedChain = item;
            if (_status.connected &&
                _status.activeChainId == item.hop.id &&
                !_activeStatusIsDirect) {
              _activeConnectedTarget = (
                isCdn: false,
                isFragment: false,
                item: item,
              );
            }
            _invalidateBridgeCaches();
          }
          _scheduleUiRefresh();
          _schedulePersistState();
          if (alive) {
            _maybeAutoConnectOrSwitchDuringScan();
          }
        },
        onStatus: (st) {
          _coreAnswers();
          if (_linuxTunClient == null && !_linuxTunLost) _handleStatus(st);
        },
        onGeoDataStatus: (geo) {
          if (!mounted) return;
          _geoStatus = geo;
          _geoStatusNotifier.value = geo;
          _scheduleUiRefresh(coalesce: true);
        },
        onError: (err) {
          if (!mounted || _reviving) return;
          AppLog.add('Event stream: ${withoutToken('$err')}');
          _connectError = _kCoreSilent;
          _scheduleUiRefresh();
        },
      );

      try {
        final syncedGeo = await _client!.setGeoDataConfig(
          _settings.geoDataConfig,
        );
        if (mounted) {
          _geoStatus = syncedGeo;
          _geoStatusNotifier.value = syncedGeo;
        }
      } catch (_) {
        try {
          final fallbackGeo = await _client!.getGeoDataStatus();
          if (mounted) {
            _geoStatus = fallbackGeo;
            _geoStatusNotifier.value = fallbackGeo;
          }
        } catch (_) {}
      }

      try {
        final mainInfo = await _client!.parseMainConfig(
          _settings.mainConfigUri,
        );
        if (mounted) {
          unawaited(_findExitCountry(mainInfo.address));
          setState(() {
            _progress = _progress.withRemark(mainInfo.remark);
            _progressNotifier.value = _progress;
          });
        }
      } catch (_) {}

      if (!mounted) return;
      _status = st;
      _statusNotifier.value = st;
      setState(() {
        _initializing = false;
      });
      _syncTrayState();
      unawaited(_logRequests?.run());

      if (Platform.isAndroid) {
        _tile.setMethodCallHandler((call) async {
          if (call.method == 'toggle') {
            await _switchFromTile(call.arguments as bool);
          }
          if (call.method == 'checkPending') await _checkTile();
        });
        if (await _checkTile() || !mounted) return;
      }

      await _liftBlockOutsideVpn();
      if (!mounted) return;
      if (saved.wasConnected && !st.connected) {
        await _resumeConnection();
      } else {
        await _reconcileProxy(
          st.connected && st.mode == TunnelMode.systemProxy,
        );
      }
      if (mounted) {
        unawaited(_findCountries());
        unawaited(_findHomeCountry());
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _initializing = false;
        _initError = e.toString();
      });
      AppLog.add('The core did not start: $e');
      unawaited(_logRequests?.run());
    }
  }

  /// A reconnected event stream repeats old results, so "now" would be wrong.
  static int _lastTestedAt(List<ProxyChainItem> items) =>
      items.fold(0, (last, item) => math.max(last, item.testedAt));

  Future<void> _startScan({List<ProxyChainItem> items = const []}) async {
    if (_client == null) return;
    _ownScan = null;
    final bool isRetest = items.isNotEmpty;
    setState(() {
      if (!isRetest) {
        _chains.clear();
        _bridgeScannedAt = 0;
        _invalidateBridgeCaches();
        if (!_status.connected) {
          final selected = _selectedChain;
          if (selected == null || !_isChainSaved(selected.hop.id)) {
            _selectedChain = _savedChains.isNotEmpty ? _savedChains.first : null;
          }
        }
      }
      _connectError = '';
      _progress = ScanProgress(
        phase: isRetest ? 'real_ping' : 'fetching',
        running: true,
        message: isRetest
            ? 'Re-testing ${items.length} bridges...'
            : 'Downloading configs...',
        mainConfigRemark: _progress.mainConfigRemark,
      );
      _progressNotifier.value = _progress;
    });
    _persistState();
    try {
      await _client!.startScan(
        sourceUrl: kDefaultSourceUrl,
        mainConfigUri: _settings.mainConfigUri,
        bootstrapProxy: _settings.bootstrapProxy,
        maxWorkingChains: _settings.maxWorkingChains,
        pingWorkers: _settings.pingWorkers,
        tcpConcurrency: _settings.tcpConcurrency,
        chainConcurrency: _settings.chainConcurrency,
        speedWorkers: _settings.speedWorkers,
        pingTimeoutMs: _settings.pingTimeoutMs,
        speedTimeoutMs: _settings.speedTimeoutMs,
        directSpeedBytesPerSec: _directSpeed.speedBytesPerSec > 0
            ? _directSpeed.speedBytesPerSec
            : 0,
        items: items,
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _progress = ScanProgress(
          phase: 'error',
          error: e.toString(),
          mainConfigRemark: _progress.mainConfigRemark,
        );
        _progressNotifier.value = _progress;
      });
      if (_isFullScan && _fullScanStage == _FullScanStage.bridges) {
        _onFullScanBridgesDone('error');
      } else if (_isRetestingAll && _retestAllStage == 2) {
        unawaited(_advanceRetestAll(3));
      }
    }
  }

  Future<void> _startCdnScan({List<ProxyChainItem> items = const []}) async {
    if (_client == null) return;
    _ownScan = null;
    final bool isRetest = items.isNotEmpty;
    setState(() {
      if (!isRetest) {
        _cdnItems.clear();
        _cdnScannedAt = 0;
        _invalidateCdnCaches();
        if (!_status.connected) {
          final selected = _selectedCdn;
          if (selected == null || !_isCdnSaved(selected.hop.id)) {
            _selectedCdn = _savedCdnItems.isNotEmpty
                ? _savedCdnItems.first
                : null;
          }
        }
      }
      _connectError = '';
      _cdnProgress = ScanProgress(
        phase: 'real_ping',
        running: true,
        message: isRetest
            ? 'Re-testing ${items.length} CDN endpoints...'
            : 'Testing CDN endpoints...',
      );
      _cdnProgressNotifier.value = _cdnProgress;
    });
    _persistState();
    try {
      await _client!.startCdnScan(
        pingWorkers: _settings.pingWorkers,
        speedWorkers: _settings.speedWorkers,
        pingTimeoutMs: _settings.pingTimeoutMs,
        speedTimeoutMs: _settings.speedTimeoutMs,
        items: items,
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _cdnProgress = ScanProgress(phase: 'error', error: e.toString());
        _cdnProgressNotifier.value = _cdnProgress;
      });
      if (_isFullScan && _fullScanStage == _FullScanStage.cdn) {
        _fullScanStage = _FullScanStage.fragment;
        unawaited(_startFragmentScan());
      } else if (_isRetestingAll && _retestAllStage == 0) {
        unawaited(_advanceRetestAll(1));
      }
    }
  }

  Future<void> _stopCdnScan() async {
    _isFullScan = false;
    _fullScanStage = _FullScanStage.idle;
    _isRetestingAll = false;
    _autoConnectAfterFullScan = false;
    try {
      await _client?.stopCdnScan();
    } catch (_) {}
  }

  Future<void> _startFragmentScan({
    List<ProxyChainItem> items = const [],
  }) async {
    if (_client == null) return;
    _ownScan = null;
    final bool isRetest = items.isNotEmpty;
    setState(() {
      if (!isRetest) {
        _fragmentItems.clear();
        _fragmentScannedAt = 0;
        _invalidateFragCaches();
        if (!_status.connected) {
          final selected = _selectedFragment;
          if (selected == null || !_isFragmentSaved(selected.hop.id)) {
            _selectedFragment = _savedFragmentItems.isNotEmpty
                ? _savedFragmentItems.first
                : null;
          }
        }
      }
      _connectError = '';
      _fragmentProgress = ScanProgress(
        phase: 'real_ping',
        running: true,
        message: isRetest
            ? 'Re-testing ${items.length} fragment modes...'
            : 'Testing TCP & TLS fragment modes...',
      );
      _fragmentProgressNotifier.value = _fragmentProgress;
    });
    _persistState();
    try {
      await _client!.startFragmentScan(
        pingWorkers: _settings.pingWorkers,
        speedWorkers: _settings.speedWorkers,
        pingTimeoutMs: _settings.pingTimeoutMs,
        speedTimeoutMs: _settings.speedTimeoutMs,
        items: items,
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _fragmentProgress = ScanProgress(phase: 'error', error: e.toString());
        _fragmentProgressNotifier.value = _fragmentProgress;
      });
      if (_isFullScan && _fullScanStage == _FullScanStage.fragment) {
        _onFullScanFragmentDone('error');
      } else if (_isRetestingAll && _retestAllStage == 1) {
        unawaited(_advanceRetestAll(2));
      }
    }
  }

  Future<void> _stopFragmentScan() async {
    _isFullScan = false;
    _fullScanStage = _FullScanStage.idle;
    _isRetestingAll = false;
    _autoConnectAfterFullScan = false;
    try {
      await _client?.stopFragmentScan();
    } catch (_) {}
  }

  Future<void> _startDirectSpeedTest() async {
    if (_client == null) return;
    setState(() {
      _directSpeed = DirectSpeedStatus(
        running: true,
        speedBytesPerSec: 0,
        testedAt: _directSpeed.testedAt,
      );
    });
    try {
      await _client!.startDirectSpeedTest(
        speedTimeoutMs: _settings.speedTimeoutMs,
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _directSpeed = DirectSpeedStatus(
          running: false,
          speedBytesPerSec: -1,
          testedAt: DateTime.now().millisecondsSinceEpoch,
          error: e.toString(),
        );
      });
      _persistState();
      if (_isFullScan && _fullScanStage == _FullScanStage.direct) {
        _fullScanStage = _FullScanStage.cdn;
        unawaited(_startCdnScan());
      }
    }
  }

  Future<void> _stopDirectSpeedTest() async {
    _isFullScan = false;
    _fullScanStage = _FullScanStage.idle;
    _autoConnectAfterFullScan = false;
    try {
      await _client?.stopDirectSpeedTest();
    } catch (_) {}
  }

  Future<void> _startSavedRetest({List<ProxyChainItem>? itemsOverride}) async {
    if (_client == null) return;
    final items =
        itemsOverride ??
        <ProxyChainItem>[
          ..._savedCdnItems,
          ..._savedFragmentItems,
          ..._savedChains,
        ];
    if (items.isEmpty) {
      if (_isRetestingAll && _retestAllStage == 3) {
        unawaited(_advanceRetestAll(4));
      }
      return;
    }
    setState(() {
      _savedProgress = ScanProgress(
        phase: 'real_ping',
        running: true,
        totalUnique: items.length,
        message: 'Re-testing ${items.length} saved items...',
      );
      _savedProgressNotifier.value = _savedProgress;
    });
    try {
      await _client!.startSavedRetest(
        items: items,
        mainConfigUri: _settings.mainConfigUri,
        pingWorkers: _settings.pingWorkers,
        speedWorkers: _settings.speedWorkers,
        pingTimeoutMs: _settings.pingTimeoutMs,
        speedTimeoutMs: _settings.speedTimeoutMs,
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _retestingItem = null;
        _savedProgress = ScanProgress(phase: 'error', error: e.toString());
        _savedProgressNotifier.value = _savedProgress;
      });
      if (_isRetestingAll && _retestAllStage == 3) {
        unawaited(_advanceRetestAll(4, failed: true));
      }
    }
  }

  void _retestItem(ProxyChainItem item) {
    if (item.hasHelper) {
      unawaited(_retestHelper(item));
      return;
    }
    if (_anyRouteScanRunning) return;
    _retestingItem = item;
    unawaited(_startSavedRetest(itemsOverride: [item]));
  }

  Future<void> _stopSavedRetest() async {
    _isRetestingAll = false;
    try {
      await _client?.stopSavedRetest();
    } catch (_) {}
  }

  Future<void> _retestCdn() async {
    if (_cdnItems.isEmpty) return;
    await _startCdnScan(items: List<ProxyChainItem>.of(_cdnItems));
  }

  Future<void> _retestFragment() async {
    if (_fragmentItems.isEmpty) return;
    await _startFragmentScan(items: List<ProxyChainItem>.of(_fragmentItems));
  }

  Future<void> _retestBridges() async {
    if (_chains.isEmpty) return;
    await _startScan(items: List<ProxyChainItem>.of(_chains));
  }

  Future<void> _retestAll() async {
    if (_client == null) return;
    _scanAllRun++;
    setState(() {
      _isFullScan = false;
      _fullScanStage = _FullScanStage.idle;
      _isRetestingAll = true;
      _cancelMethodRetest = false;
      _autoConnectAfterFullScan = false;
      _connectError = '';
    });
    await _advanceRetestAll(0);
  }

  Future<void> _advanceRetestAll(int stage, {bool failed = false}) async {
    if (!mounted || !_isRetestingAll) return;
    if (stage <= 0 && _cdnItems.isNotEmpty) {
      _retestAllStage = 0;
      await _retestCdn();
      return;
    }
    if (stage <= 1 && _fragmentItems.isNotEmpty) {
      _retestAllStage = 1;
      await _retestFragment();
      return;
    }
    if (stage <= 2 && _chains.isNotEmpty) {
      _retestAllStage = 2;
      await _retestBridges();
      return;
    }
    if (stage <= 3) {
      final scannedIds = {
        ..._cdnItems.map((e) => e.hop.id),
        ..._fragmentItems.map((e) => e.hop.id),
        ..._chains.map((e) => e.hop.id),
      };
      final extraSaved = [
        ..._savedCdnItems,
        ..._savedFragmentItems,
        ..._savedChains,
      ].where((s) => !scannedIds.contains(s.hop.id)).toList();
      if (extraSaved.isNotEmpty) {
        _retestAllStage = 3;
        await _startSavedRetest(itemsOverride: extraSaved);
        return;
      }
    }
    final int run = _scanAllRun;
    _retestAllStage = 4;
    await _retestManagedRoutes();
    if (!mounted || _disposed || !_isRetestingAll || run != _scanAllRun) return;
    setState(() {
      _isRetestingAll = false;
      if (!failed) _allScannedAt = DateTime.now().millisecondsSinceEpoch;
    });
    _persistState();
    _maybeSwitchAutoToFasterAfterScan();
  }

  Future<void> _retestManagedRoutes() async {
    bool stopped() =>
        !mounted || _disposed || !_isRetestingAll || _cancelMethodRetest;
    if (_warpTests.working.isNotEmpty && !stopped()) {
      await _retestWarp(inScanAll: true);
    }
    if (_psiphonTest.working != null && !stopped()) {
      await _retestPsiphon(inScanAll: true);
    }
    if (_vpnGateTests.working.isNotEmpty && !stopped()) {
      await _retestVpnGate(inScanAll: true);
    }
    if (kTorSupported &&
        _torResult != null &&
        _torResult!.speedBytesPerSec > 0 &&
        !stopped()) {
      await _retestTor(inScanAll: true);
    }
  }

  /// Takes a route off the scanned and saved lists. If it is in use,
  /// disconnects.
  void _removeItem(ProxyChainItem item) {
    if (item.isVpnGate) {
      _removeVpnGateServer(item.variant);
      return;
    }
    final id = item.hop.id;
    final bool inUse = _status.connected && _status.activeChainId == id;
    setState(() {
      for (final list in [
        _cdnItems,
        _savedCdnItems,
        _fragmentItems,
        _savedFragmentItems,
        _chains,
        _savedChains,
      ]) {
        list.removeWhere((c) => c.hop.id == id);
      }
      // An emptied page offers a scan. It does not say that nothing worked.
      if (item.isCdn && _cdnItems.isEmpty) _cdnScannedAt = 0;
      if (item.isFragment && _fragmentItems.isEmpty) _fragmentScannedAt = 0;
      if (!item.isCdn && !item.isFragment && _chains.isEmpty) {
        _bridgeScannedAt = 0;
      }
      if (_selectedCdn?.hop.id == id) _selectedCdn = _firstAvailableCdn();
      if (_selectedFragment?.hop.id == id) {
        _selectedFragment = _firstAvailableFragment();
      }
      if (_selectedChain?.hop.id == id) {
        _selectedChain = _firstAvailableBridge();
      }
      _invalidateAllListCaches();
    });
    _persistState();
    unawaited(_client?.forgetRoutes([id]).catchError((_) {}));
    if (inUse) unawaited(_disconnect());
  }

  void _removeVpnGateServer(String id) {
    final bool inUse = _status.connected && _status.vpnGateRelay?.id == id;
    setState(() {
      _vpnGateTests = _vpnGateTests.replace(id);
      if (_vpnGateRelay?.id == id) _vpnGateRelay = null;
    });
    _persistState();
    if (inUse) unawaited(_disconnect());
  }

  void _clearCdn() => _clearScanned(cdn: true);

  void _clearFragment() => _clearScanned(fragment: true);

  void _clearBridges() => _clearScanned(bridge: true);

  void _clearWarp() {
    setState(() {
      _warpTests = const WarpTests();
      _warpVariant = '';
    });
    _persistState();
  }

  void _clearPsiphon() {
    setState(() {
      _psiphonTest = const PsiphonTest();
    });
    _persistState();
  }

  void _clearVpnGate() {
    setState(() {
      _vpnGateTests = const VpnGateTests();
      _vpnGateRelay = null;
    });
    _persistState();
  }

  void _clearTor() {
    setState(() {
      _torResult = null;
      _torScanError = '';
    });
    _persistState();
  }

  /// Saved routes survive. When the active route is cleared, either switches
  /// dynamically to the fastest remaining route (when [fallbackToAvailable] is
  /// true) or disconnects if none remain.
  void _clearScanned({
    bool cdn = false,
    bool fragment = false,
    bool bridge = false,
    bool fallbackToAvailable = false,
  }) {
    final activeId = _status.activeChainId;
    final bool activeCleared =
        _status.connected &&
        (_activeStatusIsFragment
            ? fragment && !_isFragmentSaved(activeId)
            : _activeStatusIsCdn
            ? cdn && !_isCdnSaved(activeId)
            : bridge && !_isChainSaved(activeId));
    final cleared = [
      if (cdn) ..._cdnItems,
      if (fragment) ..._fragmentItems,
      if (bridge) ..._chains,
    ];
    setState(() {
      if (cdn) {
        _cdnItems.clear();
        _cdnScannedAt = 0;
        _cdnProgress = const ScanProgress();
        _cdnProgressNotifier.value = _cdnProgress;
        if (!_isCdnSaved(_selectedCdn?.hop.id ?? '')) {
          _selectedCdn = _savedCdnItems.firstOrNull;
        }
      }
      if (fragment) {
        _fragmentItems.clear();
        _fragmentScannedAt = 0;
        _fragmentProgress = const ScanProgress();
        _fragmentProgressNotifier.value = _fragmentProgress;
        if (!_isFragmentSaved(_selectedFragment?.hop.id ?? '')) {
          _selectedFragment = _savedFragmentItems.firstOrNull;
        }
      }
      if (bridge) {
        _chains.clear();
        _bridgeScannedAt = 0;
        _progress = ScanProgress(mainConfigRemark: _progress.mainConfigRemark);
        _progressNotifier.value = _progress;
        if (!_isChainSaved(_selectedChain?.hop.id ?? '')) {
          _selectedChain = _savedChains.firstOrNull;
        }
      }
      _invalidateAllListCaches();
    });
    _persistState();
    if (cleared.isNotEmpty) {
      final ids = [for (final item in cleared) item.hop.id];
      unawaited(_client?.forgetRoutes(ids).catchError((_) {}));
    }
    if (activeCleared) {
      final fallback = fallbackToAvailable ? _fastestOverallTarget() : null;
      if (fallback != null) {
        unawaited(
          _connectBridge(
            fallback.item,
            _selectedMode,
            direct: fallback.isCdn || fallback.isFragment,
          ),
        );
      } else {
        unawaited(_disconnect());
      }
    }
  }

  void _clearAll() {
    _torResult = null;
    _torScanError = '';
    _warpTests = const WarpTests();
    _warpVariant = '';
    _psiphonTest = const PsiphonTest();
    _vpnGateTests = const VpnGateTests();
    _vpnGateRelay = null;
    _directSpeed = const DirectSpeedStatus();
    _allScannedAt = 0;
    _routeMode = RouteMode.auto;
    _autoPreferredKind = '';
    _clearScanned(
      cdn: true,
      fragment: true,
      bridge: true,
      fallbackToAvailable: true,
    );
  }

  /// True when there are no scanned/discovered routes yet (ignoring saved ones).
  bool get _hasNoScannedRoutes =>
      _cdnItems.isEmpty &&
      _fragmentItems.isEmpty &&
      _chains.isEmpty &&
      _warpTests.working.isEmpty &&
      _psiphonTest.working == null &&
      _vpnGateTests.working.isEmpty &&
      _torResult == null;

  Future<void> _startFullScan({bool autoConnect = false}) async {
    if (_client == null) return;
    _scanAllRun++;
    setState(() {
      _isFullScan = true;
      _fullScanStage = _FullScanStage.direct;
      _isRetestingAll = false;
      _autoConnectAfterFullScan = autoConnect || _hasNoScannedRoutes;
      _autoPreferredKind = '';
      _connectError = '';
    });
    // A speed test that already runs is the first stage too.
    if (!_directSpeed.running) await _startDirectSpeedTest();
  }

  void _onFullScanFragmentDone(String phase) {
    if (phase == 'stopped') {
      _isFullScan = false;
      _fullScanStage = _FullScanStage.idle;
      _autoConnectAfterFullScan = false;
      _persistState();
      _scheduleUiRefresh();
      return;
    }
    if (_autoConnectAfterFullScan && !_status.connected && !_connectInFlight) {
      final target = _effectiveTarget;
      if (target != null) {
        unawaited(
          _connectBridge(
            target.item,
            _selectedMode,
            direct: target.isCdn || target.isFragment,
          ),
        );
      }
    }
    unawaited(_scanManagedBeforeBridges());
  }

  Future<void> _scanManagedBeforeBridges() async {
    _fullScanStage = _FullScanStage.managedBeforeBridges;
    final bool finished = await _runInFullScan([
      _testWarp,
      _testPsiphon,
      if (kTorSupported) _scanTor,
    ]);
    if (!finished) return;
    _fullScanStage = _FullScanStage.bridges;
    await _startScan();
  }

  /// Returns false if the full scan was stopped.
  Future<bool> _runInFullScan(
    List<Future<void> Function({bool inScanAll})> tests,
  ) async {
    final int run = _scanAllRun;
    bool stopped() =>
        !mounted || _disposed || !_isFullScan || run != _scanAllRun;
    Future<void> connectSettled() async {
      while (!stopped() && (_connectInFlight || _disconnecting)) {
        await Future<void>.delayed(const Duration(milliseconds: 300));
      }
    }
    (int, int) session() => (_connectEpoch, _status.connectedAtMs);

    for (final test in tests) {
      // Connecting or disconnecting cuts a test short, so it gets one more go.
      for (var go = 0; go < 2; go++) {
        await connectSettled();
        if (stopped()) return false;
        final before = session();
        await test(inScanAll: true);
        if (!_connectInFlight && !_disconnecting && before == session()) break;
      }
    }
    await connectSettled();
    return !stopped();
  }

  void _onFullScanBridgesDone(String phase) {
    if (phase == 'stopped') {
      _isFullScan = false;
      _fullScanStage = _FullScanStage.idle;
      _autoConnectAfterFullScan = false;
      _persistState();
      _scheduleUiRefresh();
      return;
    }
    _fullScanStage = _FullScanStage.vpnGate;
    unawaited(_scanVpnGateAndFinish(bridgesFailed: phase == 'error'));
  }

  /// Runs VPN Gate as the last stage of a full scan (after bridges).
  Future<void> _scanVpnGateAndFinish({required bool bridgesFailed}) async {
    if (!await _runInFullScan([_testVpnGate])) return;
    final bool autoConnect = _autoConnectAfterFullScan;
    setState(() {
      _isFullScan = false;
      _fullScanStage = _FullScanStage.idle;
      _autoConnectAfterFullScan = false;
      if (!bridgesFailed) {
        _allScannedAt = DateTime.now().millisecondsSinceEpoch;
      }
    });
    _persistState();
    if (_status.connected || _connectInFlight) {
      _maybeSwitchAutoToFasterAfterScan();
      return;
    }
    if (autoConnect) {
      final target = _effectiveTarget;
      if (target != null) {
        unawaited(
          _connectBridge(
            target.item,
            _selectedMode,
            direct: target.isCdn || target.isFragment,
          ),
        );
      } else {
        setState(() {
          _connectError =
              'No working CDN, Fragment, Bridge, WARP, Psiphon, VPN Gate, or Tor endpoints found during scan.';
        });
      }
    }
  }

  Future<void> _stopScan() async {
    _isFullScan = false;
    _fullScanStage = _FullScanStage.idle;
    _isRetestingAll = false;
    _cancelMethodRetest = true;
    _autoConnectAfterFullScan = false;
    if (_routeTestRunning) await _cancelStart();
    if (_torScanPending) await _cancelTorScan();
    try {
      await _client?.stopDirectSpeedTest();
    } catch (_) {}
    try {
      await _client?.stopCdnScan();
    } catch (_) {}
    try {
      await _client?.stopFragmentScan();
    } catch (_) {}
    try {
      await _client?.stopSavedRetest();
    } catch (_) {}
    try {
      await _client?.stopScan();
    } catch (_) {}
  }

  bool get _anyRouteScanRunning =>
      _progress.running ||
      _cdnProgress.running ||
      _fragmentProgress.running ||
      _savedProgress.running ||
      _isFullScan ||
      _isRetestingAll;

  void _maybeAutoConnectOrSwitchDuringScan() {
    if (!mounted || _disposed || _finding) return;
    if (!_anyRouteScanRunning) return;
    if (_routeMode != RouteMode.auto && _status.connected) return;

    final fastest =
        (_isFullScan && _autoConnectAfterFullScan && !_status.connected)
        ? (_fastestTargetForRouteMode() ?? _fastestOverallTarget())
        : _fastestTargetForRouteMode();
    if (fastest == null || fastest.item.speedBytesPerSec <= 0) return;

    if (!_status.connected) {
      if (!_autoConnectAfterFullScan) return;
      if (fastest.item.speedBytesPerSec <= _goodRouteSpeed) return;
      if (_connectInFlight &&
          fastest.item.speedBytesPerSec <= _inFlightTargetSpeed) {
        return;
      }
      unawaited(
        _connectBridge(
          fastest.item,
          _selectedMode,
          direct: fastest.isCdn || fastest.isFragment,
        ),
      );
      return;
    }

    final current = _targetForActiveStatus();
    final int currentSpeed = current == null || _isDead(current.item)
        ? 0
        : current.item.speedBytesPerSec;
    final int thresholdSpeed = math.max(
      currentSpeed,
      _connectInFlight ? _inFlightTargetSpeed : 0,
    );
    if (fastest.item.speedBytesPerSec <= thresholdSpeed) return;
    if (_isDead(fastest.item)) return;

    final bool sameItem =
        fastest.item.hop.id == _status.activeChainId &&
        fastest.isCdn == _activeStatusIsCdn &&
        fastest.isFragment == _activeStatusIsFragment;
    if (sameItem) return;

    unawaited(
      _connectBridge(
        fastest.item,
        _selectedMode,
        direct: fastest.isCdn || fastest.isFragment,
        rollbackChain: current?.item,
        rollbackMode: _selectedMode,
      ),
    );
  }

  void _maybeSwitchAutoToFasterAfterScan() {
    if (!mounted || _disposed || _finding) return;
    if (_routeMode != RouteMode.auto || !_status.connected) return;
    final fastest = _fastestOverallTarget();
    if (fastest == null) return;

    final current = _targetForActiveStatus();
    final int currentSpeed = current == null || _isDead(current.item)
        ? 0
        : current.item.speedBytesPerSec;
    final int thresholdSpeed = math.max(
      currentSpeed,
      _connectInFlight ? _inFlightTargetSpeed : 0,
    );
    if (fastest.item.speedBytesPerSec <= thresholdSpeed) return;
    if (_isDead(fastest.item)) return;

    final bool sameItem =
        fastest.item.hop.id == _status.activeChainId &&
        fastest.isCdn == _activeStatusIsCdn &&
        fastest.isFragment == _activeStatusIsFragment;
    if (sameItem) return;

    unawaited(
      _connectBridge(
        fastest.item,
        _selectedMode,
        direct: fastest.isCdn || fastest.isFragment,
        rollbackChain: current?.item,
        rollbackMode: _selectedMode,
      ),
    );
  }

  String _routeKey(ProxyChainItem route) => '${route.hop.id}/${route.variant}';

  /// Whether the route failed and has not passed a test since.
  bool _isDead(ProxyChainItem route) {
    final key = _routeKey(route);
    final since = math.max(_troubleAt, _failedAt[key] ?? 0);
    return since > 0 &&
        math.max(route.testedAt, _passedAt[key] ?? 0) <= since;
  }

  int _compareLiveFastest(ProxyChainItem a, ProxyChainItem b) {
    final dead = _isDead(a);
    if (dead != _isDead(b)) return dead ? 1 : -1;
    return compareBridgesFastest(a, b);
  }

  bool get _autoNeedsRoute =>
      _routeMode == RouteMode.auto &&
      _status.connected &&
      _status.trouble.isRouteFault;

  /// Bridges come last. That scan sends thousands of handshakes to an exit
  /// server that all users share.
  static final List<RouteMode> _searchOrder = [
    RouteMode.cdn,
    RouteMode.fragment,
    RouteMode.warp,
    RouteMode.psiphon,
    RouteMode.vpnGate,
    if (kTorSupported) RouteMode.tor,
    RouteMode.bridge,
  ];

  /// Starts a search when Auto's route fails, and ends one that is not needed.
  void _followTrouble() {
    if (_autoNeedsRoute) {
      _calm?.cancel();
      _calm = null;
      unawaited(_findRoute());
      return;
    }
    if (!_status.connected) {
      _searchTries = 0;
    } else if (_searchTries > 0) {
      _calm ??= Timer(const Duration(minutes: 3), () {
        _searchTries = 0;
        _calm = null;
      });
    }
    _searchAgain?.cancel();
    if (!_finding && _search != null) {
      _search = null;
      _scheduleUiRefresh();
    }
  }

  void _showSearch(RouteSearch search) {
    if (!mounted || _disposed) return;
    setState(() => _search = search);
    _syncTrayState();
  }

  void _searchLater() {
    final wait = Duration(minutes: math.min(1 << _searchTries, 15));
    _searchAgain?.cancel();
    _searchAgain = Timer(wait, () => _findRoute(now: true));
    _showSearch(RouteSearch(nextAt: DateTime.now().add(wait)));
  }

  /// Replaces Auto's route: first with another one of the same method, then
  /// with one of the other methods. Each gets a quick test of the routes chori
  /// knows, then a scan. The old route stays up meanwhile, so that the VPN
  /// never opens.
  Future<void> _findRoute({bool now = false}) async {
    if (_finding ||
        !_autoNeedsRoute ||
        _connectInFlight ||
        _disconnecting ||
        _shuttingDown) {
      return;
    }
    if (now) _searchAgain?.cancel();
    if (_searchAgain?.isActive ?? false) return;
    // Routes that keep dying must not turn into scans without an end.
    if (!now && _searchTries > 3) return _searchLater();
    _finding = true;
    _searchTries++;
    final since = DateTime.now().millisecondsSinceEpoch;
    final epoch = _connectEpoch;
    final dead = _status.activeChainId;
    final current = _targetForActiveStatus()?.item;
    final order = [
      _liveMethod,
      ..._searchOrder.where((method) => method != _liveMethod),
    ];
    _troubleAt = since;
    if (current != null) _failedAt[_routeKey(current)] = since;
    bool wanted() =>
        mounted &&
        !_disposed &&
        _autoNeedsRoute &&
        !_connectInFlight &&
        !_disconnecting &&
        _connectEpoch == epoch &&
        _status.activeChainId == dead;
    AppLog.add(
      'Auto: ${_status.activeLabel} is ${_status.trouble.name}, '
      'testing ${order.map((method) => method.label).join(', ')}',
    );
    try {
      final own = _ownScan;
      if (own != null && _scanProgressOf(own).running) {
        await _stopMethodScan(own);
      }
      bool othersTest() =>
          _anyRouteScanRunning ||
          _directSpeed.running ||
          _routeTestRunning ||
          _torScanPending;
      if (othersTest()) _showSearch(const RouteSearch());
      while (wanted() && othersTest()) {
        final next = _freshRoute(null, since);
        if (next != null && await _moveTo(next)) return;
        await Future<void>.delayed(_searchTick);
      }
      for (final (i, method) in order.indexed) {
        if (!wanted()) return;
        _showSearch(RouteSearch(method: method));
        // A quick test also passes on a route that is nearly stuck.
        if (i < 2 && _status.trouble == RouteTrouble.dead) {
          final next = await _pickLiveRoute(
            i == 0 ? [method] : order.sublist(1),
            since,
          );
          if (!wanted()) return;
          if (next != null && await _moveTo(next)) return;
        }
        if (method == RouteMode.bridge) {
          final last = _bridgesSearchedAt;
          final start = DateTime.now();
          if (last != null &&
              start.difference(last) < const Duration(minutes: 30)) {
            continue;
          }
          _bridgesSearchedAt = start;
        }
        if (!await _searchMethod(method, since, wanted)) return;
      }
      AppLog.add('Auto: no method has a route that works');
    } catch (e) {
      AppLog.add('Auto could not look for another route: $e');
    } finally {
      _finding = false;
      if (mounted && !_disposed) {
        if (_autoNeedsRoute && !_connectInFlight) {
          _searchLater();
        } else {
          _search = null;
          _scheduleUiRefresh();
          _syncTrayState();
          _followTrouble();
        }
      }
    }
  }

  static const _searchTick = Duration(milliseconds: 300);

  ScanProgress _scanProgressOf(RouteMode method) => switch (method) {
    RouteMode.cdn => _cdnProgress,
    RouteMode.fragment => _fragmentProgress,
    RouteMode.bridge => _progress,
    _ => const ScanProgress(),
  };

  Future<void> _stopMethodScan(RouteMode method) async {
    try {
      await switch (method) {
        RouteMode.cdn => _client?.stopCdnScan(),
        RouteMode.fragment => _client?.stopFragmentScan(),
        RouteMode.bridge => _client?.stopScan(),
        RouteMode.tor => _cancelTorScan(),
        _ => _cancelStart(),
      };
    } catch (_) {}
  }

  /// Scans one method and moves to the first route that passes. Returns false
  /// if the search is over, either way.
  Future<bool> _searchMethod(
    RouteMode method,
    int since,
    bool Function() wanted,
  ) async {
    final (list, changed) = switch (method) {
      RouteMode.cdn => (_cdnItems, _invalidateCdnCaches),
      RouteMode.fragment => (_fragmentItems, _invalidateFragCaches),
      RouteMode.bridge => (_chains, _invalidateBridgeCaches),
      _ => (null, null),
    };
    final known = [...?list];
    final direct = method == RouteMode.cdn || method == RouteMode.fragment;
    final limit = direct
        ? const Duration(seconds: 75)
        : const Duration(minutes: 2);

    var starting = true;
    unawaited(
      switch (method) {
        RouteMode.cdn => _startCdnScan(),
        RouteMode.fragment => _startFragmentScan(),
        RouteMode.bridge => _startScan(),
        RouteMode.warp => _testWarp(),
        RouteMode.psiphon => _testPsiphon(),
        RouteMode.vpnGate => _testVpnGate(),
        _ => _scanTor(),
      }.whenComplete(() => starting = false),
    );
    if (list != null) _ownScan = method;

    var moved = false;
    var stopping = false;
    var left = limit;
    while (starting || _scanProgressOf(method).running) {
      final next = wanted() ? _freshRoute(method, since) : null;
      if (next != null && direct) {
        // The scan goes on, and Auto takes a faster route if it finds one.
        if (await _moveTo(next)) return false;
      } else if (!stopping &&
          (next != null || !wanted() || left <= Duration.zero)) {
        stopping = true;
        left = const Duration(seconds: 10);
        await _stopMethodScan(method);
      } else if (stopping && left <= Duration.zero) {
        break;
      }
      await Future<void>.delayed(_searchTick);
      left -= _searchTick;
    }
    if (!mounted || _disposed) return false;
    if (wanted()) {
      final next = _freshRoute(method, since);
      moved = next != null && await _moveTo(next);
    }
    if (!mounted || _disposed) return false;
    // Routes from before may work again, and this scan did not replace them.
    if (list != null && (stopping || list.isEmpty)) {
      final ids = {for (final route in list) route.hop.id};
      list.addAll(known.where((route) => !ids.contains(route.hop.id)));
      changed!();
      _scheduleUiRefresh();
      _persistState();
    }
    final stoppedByUser =
        !stopping && _scanProgressOf(method).phase == 'stopped';
    return !moved && !stoppedByUser;
  }

  /// The fastest route of [method] that passed a test after [since], or of any
  /// scan when [method] is null.
  ProxyChainItem? _freshRoute(RouteMode? method, int since) {
    final routes = [
      for (final route in _knownRoutes(
        method == null
            ? const [RouteMode.cdn, RouteMode.fragment, RouteMode.bridge]
            : [method],
      ))
        if (route.testedAt > since &&
            route.speedBytesPerSec > 0 &&
            !_isDead(route) &&
            (route.hasHelper ||
                route.isTor ||
                route.hop.id != _status.activeChainId))
          route,
    ]..sort(compareBridgesFastest);
    return routes.firstOrNull;
  }

  Iterable<ProxyChainItem> _knownRoutes(List<RouteMode> methods) sync* {
    for (final method in methods) {
      yield* switch (method) {
        RouteMode.cdn => _savedCdnItems.followedBy(_cdnItems),
        RouteMode.fragment => _savedFragmentItems.followedBy(_fragmentItems),
        RouteMode.bridge => _savedChains.followedBy(_chains),
        RouteMode.warp => _warpTests.working,
        RouteMode.psiphon => [?_psiphonTest.working],
        RouteMode.vpnGate => _vpnGateTests.working,
        RouteMode.tor => [?_torResult],
        RouteMode.auto => const [],
      };
    }
  }

  Future<bool> _moveTo(ProxyChainItem route) async {
    final direct = route.isCdn || route.isFragment;
    AppLog.add('Auto: moving to ${route.label}');
    await _connectBridge(
      route.isVpnGate ? _vpnGateTests.route(route.relays.firstOrNull) : route,
      _selectedMode,
      direct: direct,
      rollbackChain: _targetForActiveStatus()?.item,
      rollbackMode: _selectedMode,
    );
    if (!mounted || _disposed) return false;
    if (_status.connected &&
        _status.trouble == RouteTrouble.none &&
        _status.activeChainId == route.hop.id) {
      ScaffoldMessenger.of(context)
        ..clearSnackBars()
        ..showSnackBar(
          SnackBar(
            content: Text(
              'The last route stopped working. Now using '
              '${_liveMethod.label}: ${route.label}',
            ),
            duration: const Duration(seconds: 6),
          ),
        );
      return true;
    }
    _failedAt[_routeKey(route)] = DateTime.now().millisecondsSinceEpoch;
    setState(_clearConnectErrorLocked);
    return false;
  }

  /// Sends one small request through the best known routes of [methods], and
  /// returns the first that answers. Managed methods have no such test.
  Future<ProxyChainItem?> _pickLiveRoute(
    List<RouteMode> methods,
    int since,
  ) async {
    final perKind = methods.length == 1 ? 8 : 4;
    int failed(ProxyChainItem route) => _failedAt[_routeKey(route)] ?? 0;
    final kinds = [
      for (final method in methods)
        if (!method.isManaged)
          {
            for (final route in _knownRoutes([method]))
              if (failed(route) < since) route.hop.id: route,
          }.values.toList()
            // The ones that failed last time wait, so each search tries others.
            ..sort((a, b) {
              final order = failed(a).compareTo(failed(b));
              return order != 0 ? order : compareBridgesFastest(a, b);
            }),
    ]..removeWhere((kind) => kind.isEmpty);
    final routes = [
      for (var i = 0; i < perKind; i++)
        for (final kind in kinds)
          if (i < kind.length) kind[i],
    ];
    if (routes.isEmpty) return null;
    final result = await _client!.pickRoute(
      items: routes,
      mainConfigUri: _settings.mainConfigUri,
    );
    final now = DateTime.now().millisecondsSinceEpoch;
    ProxyChainItem? picked;
    for (final route in routes) {
      if (route.hop.id == result.id) {
        picked = route;
        _passedAt[_routeKey(route)] = now + 1;
      } else if (result.failed.contains(route.hop.id)) {
        _failedAt[_routeKey(route)] = now;
      }
    }
    return picked;
  }

  ProxyChainItem? _findChainById(String id) {
    if (id.isEmpty) return null;
    for (final c in _savedChains) {
      if (c.hop.id == id) return c;
    }
    for (final c in _chains) {
      if (c.hop.id == id) return c;
    }
    return null;
  }

  ProxyChainItem? _findCdnById(String id) {
    if (id.isEmpty) return null;
    for (final c in _savedCdnItems) {
      if (c.hop.id == id) return c;
    }
    for (final c in _cdnItems) {
      if (c.hop.id == id) return c;
    }
    return null;
  }

  ProxyChainItem? _findFragmentById(String id) {
    if (id.isEmpty) return null;
    for (final c in _savedFragmentItems) {
      if (c.hop.id == id) return c;
    }
    for (final c in _fragmentItems) {
      if (c.hop.id == id) return c;
    }
    return null;
  }

  /// Verifies activation before connecting when Google is reachable.
  /// Network failures are ignored unless this session already saw a disabled response.
  bool _refreshingUsage = false;

  Future<void> _refreshAccountUsage() async {
    final service = widget.activationService;
    final current = ActiveConfigs.current;
    if (_refreshingUsage || service == null || current == null) return;
    _refreshingUsage = true;
    try {
      final fresh = await service.fetch(current.code);
      if (!mounted || !identical(current, ActiveConfigs.current)) return;
      if (fresh.trafficUsedBytes == null) return;
      ActiveConfigs.updateAccount(fresh);
      await service.save(
        fresh.withScanReset(!fresh.sameLinks(current) || current.needsScanReset),
      );
    } catch (_) {
      // Keep the last known usage when the panel is unavailable.
    } finally {
      _refreshingUsage = false;
    }
  }

  bool _firewallOpen = false;

  /// Returns once the Windows popup is open. Connecting goes on meanwhile, so
  /// nobody has to answer before a connection at startup works.
  Future<void> _checkFirewall() async {
    final sharing = _settings.allowLan;
    Future<FirewallState> relevant(Future<FirewallState> state) async =>
        (await state).when(sharing: sharing);
    final client = _client;
    if (client == null || _firewallOpen) return;
    _firewallOpen = true;
    try {
      var state = await relevant(client.getFirewall());
      if (state.incoming) state = await relevant(client.askFirewall());
      if (!state.blocked || !mounted || _disposed) {
        _firewallOpen = false;
        return;
      }
      unawaited(
        showFirewallDialog(
          context,
          state: state,
          load: () => relevant(client.getFirewall()),
          ask: () => relevant(client.askFirewall()),
          allowOutgoing: () => relevant(client.allowOutgoing()),
        ).whenComplete(() => _firewallOpen = false),
      );
    } catch (_) {
      // The core logs the rules, so a failed check must not stop connecting.
      _firewallOpen = false;
    }
  }

  Future<String?> _checkActivationForConnect() async {
    final service = widget.activationService;
    final current = ActiveConfigs.current;
    if (service == null || current == null) return null;
    try {
      final fresh = await service.checkStatus(current.code);
      if (!identical(current, ActiveConfigs.current)) return null;
      ActiveConfigs.disabled = false;
      final linksChanged = !fresh.sameLinks(current);
      final accountChanged = fresh.name != current.name ||
          fresh.trafficUsedBytes != current.trafficUsedBytes;
      if (accountChanged) ActiveConfigs.updateAccount(fresh);
      if (linksChanged || accountChanged) {
        try {
          await service.save(
            fresh.withScanReset(linksChanged || current.needsScanReset),
          );
        } catch (_) {}
      }
      return null;
    } on ActivationException catch (e) {
      if (e.failure == ActivationFailure.network) {
        return ActiveConfigs.disabled
            ? const ActivationException(ActivationFailure.disabled).message
            : null;
      }
      ActiveConfigs.disabled = true;
      unawaited(_launcher.forgetAndroidVpn());
      return e.message;
    } catch (_) {
      return ActiveConfigs.disabled
          ? const ActivationException(ActivationFailure.disabled).message
          : null;
    }
  }

  void _showDisabledConnectError(String message) {
    setState(() {
      _connectError = message;
      _busyConnecting = false;
    });
    _routingUiTick.value++;
    _syncTrayState();
    if (_currentTab != 1) {
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(duration: const Duration(seconds: 6), content: Text(message)),
      );
    }
  }

  void _handleStatus(EngineStatus st) {
    if (!mounted) return;
    final bool droppedToLock = !st.connected && st.killSwitchLocked;
    final bool recovered =
        st.connected && !_status.connected && _status.killSwitchLocked;
    final bool structuralChange =
        _status.connected != st.connected ||
        _status.connectedAtMs != st.connectedAtMs ||
        _status.connecting != st.connecting ||
        _status.mode != st.mode ||
        _status.activeChainId != st.activeChainId ||
        _status.activeLabel != st.activeLabel ||
        _status.activeHopAddr != st.activeHopAddr ||
        _status.vpnGateRelay?.id != st.vpnGateRelay?.id ||
        _status.warpRoute?.endpoint != st.warpRoute?.endpoint ||
        _status.warpRoute?.country != st.warpRoute?.country ||
        _status.psiphonRoute?.ip != st.psiphonRoute?.ip ||
        _status.psiphonRoute?.country != st.psiphonRoute?.country ||
        !(st.torResult ?? ProxyChainItem.tor).sameCircuit(_status.torResult) ||
        _status.socksPort != st.socksPort ||
        _status.httpPort != st.httpPort ||
        _status.allowLan != st.allowLan ||
        _status.killSwitchActive != st.killSwitchActive ||
        _status.killSwitchLocked != st.killSwitchLocked ||
        _status.isElevated != st.isElevated ||
        _status.trouble != st.trouble ||
        _status.error != st.error;
    _dropBlockError(st);
    _status = st;
    _keepLastCircuit(st);
    if (structuralChange && _homeCountry.isEmpty && _client != null) {
      unawaited(_findHomeCountry());
    }
    if (structuralChange && _countriesMissing && _client != null) {
      unawaited(_findCountries());
    }
    // Android restores a dropped VPN with the same route and settings.
    if (!st.connected && !droppedToLock) {
      _activeConnectedTarget = null;
      _connectedAndroidTunSignature = null;
    }
    if (recovered) _wasConnected = true;
    if (droppedToLock) {
      // A lost VPN keeps apps blocked, so the next launch must reconnect too.
      _wasConnected = st.mode == TunnelMode.tun;
      if (st.error.isNotEmpty) {
        _connectError = st.error;
      }
    }
    if (_windowVisible) {
      _statusNotifier.value = st;
    }
    if (structuralChange || droppedToLock) {
      _scheduleUiRefresh();
    }
    if (droppedToLock || recovered) {
      _persistState();
    }
    _syncTrayState();
    _followTrouble();
  }

  /// Removes the reason for a block that is over in [next].
  void _dropBlockError(EngineStatus next) {
    if (!next.connected && next.killSwitchLocked) return;
    if (_connectError.contains('direct leaks') ||
        _status.killSwitchLocked && _connectError == _status.error) {
      _connectError = '';
    }
  }

  /// Remembers the Tor circuit in use, so that the Routes page still shows it
  /// after Tor is disconnected.
  void _keepLastCircuit(EngineStatus st) {
    final live = st.connected ? st.torResult : null;
    final last = _torResult;
    if (live?.torCircuit != null &&
        last != null &&
        last.torMethod == live!.torMethod &&
        !last.sameCircuit(live)) {
      _torResult = last.withCircuitsOf(live);
      _schedulePersistState();
    }
  }

  /// A VPN that is down and holds back every app on this device.
  bool get _vpnBlocks =>
      !_status.connected &&
      _status.killSwitchLocked &&
      _status.mode == TunnelMode.tun;

  /// Only VPN mode may hold other apps back, so leaving it ends the block.
  Future<void> _liftBlockOutsideVpn() async {
    if (_vpnBlocks && _selectedMode.transport != TunnelMode.tun) {
      await _disconnect();
    }
  }

  static const _kCoreSilent = 'chori-core does not answer. Trying again.';

  void _coreAnswers() {
    if (_connectError != _kCoreSilent) return;
    _connectError = '';
    _scheduleUiRefresh();
  }

  /// For when the core is gone, because nothing will report their end.
  void _dropRunningTests() {
    _scanAllRun++;
    _isFullScan = false;
    _fullScanStage = _FullScanStage.idle;
    _isRetestingAll = false;
    _cancelMethodRetest = true;
    _autoConnectAfterFullScan = false;
    _retestingItem = null;
    if (_progress.running) {
      _progress = ScanProgress(mainConfigRemark: _progress.mainConfigRemark);
      _progressNotifier.value = _progress;
    }
    if (_cdnProgress.running) {
      _cdnProgressNotifier.value = _cdnProgress = const ScanProgress();
    }
    if (_fragmentProgress.running) {
      _fragmentProgressNotifier.value = _fragmentProgress =
          const ScanProgress();
    }
    if (_savedProgress.running) {
      _savedProgressNotifier.value = _savedProgress = const ScanProgress();
    }
    if (_directSpeed.running) {
      _directSpeed = DirectSpeedStatus(
        speedBytesPerSec: _directSpeed.speedBytesPerSec,
        testedAt: _directSpeed.testedAt,
      );
    }
  }

  bool _reviving = false;

  /// Replaces a core that died. After a VPN session the block it left behind
  /// holds other apps back until the new core has reconnected.
  Future<void> _reviveCore({bool tunnel = false}) async {
    if (!mounted || _disposed || _shuttingDown) return;
    if (tunnel ? _linuxTunClient == null : _reviving) return;
    final resume = _wasConnected && !_disconnecting;
    final wasVpn = _status.mode == TunnelMode.tun &&
        (_status.connected || _status.killSwitchLocked);
    final selectedOnly = wasVpn &&
        Platform.isWindows &&
        _selectedMode == TunnelMode.selectedApps;
    final interrupted =
        (_connectInFlight || _autoConnectAfterFullScan) && !resume;
    final epoch = ++_connectEpoch;
    if (tunnel) {
      _linuxTunClient?.dispose();
      _linuxTunClient = null;
      _linuxTunLost = true;
    } else {
      _reviving = true;
      _dropRunningTests();
    }
    if (tunnel || !Platform.isLinux || !wasVpn) {
      _handleStatus(
        EngineStatus(
          mode: _status.mode,
          platform: _status.platform,
          isElevated: _status.isElevated,
          killSwitchActive: wasVpn,
          killSwitchLocked: wasVpn,
          selectedAppsOnly: selectedOnly,
          error: wasVpn
              ? 'VPN interrupted (chori-core stopped) — ${selectedOnly ? 'your selected apps are blocked' : 'all traffic blocked'} to prevent direct leaks'
              : '',
        ),
      );
    }
    if (!tunnel) {
      for (var wait = 1; ; wait = math.min(wait * 2, 30)) {
        try {
          _client!.moveTo(await _launcher.start());
          AppLog.add('The core had stopped and runs again');
          break;
        } catch (e) {
          if (!mounted || _disposed || _shuttingDown) return;
          setState(() => _connectError = 'chori-core did not start: $e');
        }
        await Future<void>.delayed(Duration(seconds: wait));
        if (!mounted || _disposed || _shuttingDown) return;
      }
      _reviving = false;
      if (_disposed || _shuttingDown) return _launcher.stop();
      try {
        await _linuxTunClient?.shareMarkerWith(_client!);
        await _client!.setGeoDataConfig(_settings.geoDataConfig);
        if (_linuxTunClient == null && !_linuxTunLost) {
          _handleStatus(await _client!.getStatus());
        }
      } catch (_) {}
      if (!mounted || _status.connected) return;
      setState(() {
        _clearConnectErrorLocked();
        if (interrupted) {
          _connectError = 'chori-core stopped while connecting. Try again.';
        }
      });
    }
    await _liftBlockOutsideVpn();
    if (resume && _connectEpoch == epoch) {
      await _resumeConnection();
    }
  }

  /// Reconnects after a restart. While a lost VPN keeps apps blocked, it tries
  /// again until it works or the user steps in.
  Future<void> _resumeConnection() async {
    await _reconcileProxy(
      _selectedMode == TunnelMode.systemProxy && _effectiveTarget != null,
    );
    await _retryWhileBlocked();
    if (!mounted || _disposed || _shuttingDown) return;
    if (!_status.connected || _status.mode != TunnelMode.systemProxy) {
      await _reconcileProxy(false);
    }
  }

  Future<void> _reconcileProxy(bool expectSystemProxy) async {
    try {
      await _client!.reconcileSystemProxy(
        expectSystemProxy: expectSystemProxy,
        proxyPort: _settings.proxyPort,
      );
    } catch (_) {}
  }

  Future<void> _retryWhileBlocked() async {
    final epoch = _connectEpoch;
    for (var wait = 2; ; wait = math.min(wait * 2, 30)) {
      final target = _effectiveTarget;
      if (target != null && !_connectInFlight && !_status.connected) {
        await _connectBridge(
          target.item,
          _selectedMode,
          direct: target.isCdn || target.isFragment,
        );
      }
      if (!mounted || _disposed || _connectEpoch != epoch) return;
      if (!_status.connected && _linuxTunClient != null) {
        try {
          _handleStatus(await _linuxTunClient!.getStatus());
        } catch (_) {}
      }
      if (_status.connected || !_status.killSwitchLocked) return;
      // Android's VPN service goes on trying by itself, even without the app.
      if (Platform.isAndroid) return;
      await Future<void>.delayed(Duration(seconds: wait));
      if (!mounted || _disposed || _connectEpoch != epoch) return;
      if (_status.connected || !_status.killSwitchLocked) return;
    }
  }

  final _linuxTunLauncher = DaemonLauncher();
  CoreClient? _linuxTunClient;

  /// The VPN service died and left its block in place.
  bool _linuxTunLost = false;

  /// Ends the VPN session, after which the service may exit. Without this the
  /// service keeps apps blocked, as it does when the app crashes.
  Future<void> _releaseLinuxTunnel({bool keepBlock = false}) async {
    if (_linuxTunLost && _linuxTunClient == null && !keepBlock) {
      _linuxTunClient = CoreClient(
        await _linuxTunLauncher.start(linuxTunnel: true),
      );
    }
    final client = _linuxTunClient;
    if (client == null) return;
    try {
      await client.shutdown(keepBlock: keepBlock);
      _linuxTunLost = false;
    } catch (_) {
      // A stuck service must not stay, or it answers the next connect. A new
      // one then removes what it left behind.
      await _stopLinuxTunnel();
      if (keepBlock || _linuxTunLost) rethrow;
      _linuxTunLost = true;
      return _releaseLinuxTunnel();
    }
    await _stopLinuxTunnel();
  }

  Future<void> _stopLinuxTunnel() async {
    _linuxTunClient?.dispose();
    _linuxTunClient = null;
    await _linuxTunLauncher.stop();
  }

  Future<void> _prepareLinuxConnection(TunnelMode mode, int epoch) async {
    if (mode != TunnelMode.tun) {
      await _releaseLinuxTunnel();
      return;
    }
    if (_linuxTunClient != null || (await _client!.getStatus()).isElevated) {
      return;
    }
    final endpoint = await _linuxTunLauncher.start(linuxTunnel: true);
    final client = CoreClient(endpoint);
    try {
      if (!(await client.getStatus()).isElevated) {
        throw StateError('Linux did not grant network administration access.');
      }
      if (_disposed || epoch != _connectEpoch) {
        throw StateError('Tunnel connection cancelled');
      }
      await client.setGeoDataConfig(_settings.geoDataConfig);
      await client.shareMarkerWith(_client!);
      if (_status.connected) await _client!.disconnect();
      if (_disposed || epoch != _connectEpoch) {
        throw StateError('Tunnel connection cancelled');
      }
      _linuxTunClient = client;
      _linuxTunLost = false;
      client.listenEvents(
        onProgress: (_) {},
        onChainFound: (_) {},
        onChainsSnapshot: (_) {},
        onStatus: (status) {
          if (_linuxTunClient != client) return;
          _coreAnswers();
          _handleStatus(status);
        },
        onConnectStage: _handleConnectStage,
        onWarpTest: _handleWarpTest,
        onVpnGateTest: _handleVpnGateTest,
        onTorScan: _handleTorScan,
        onError: (error) {
          if (_linuxTunClient != client || !mounted) return;
          AppLog.add('Tunnel event stream: ${withoutToken('$error')}');
          _connectError = _kCoreSilent;
          _scheduleUiRefresh();
        },
      );
    } catch (_) {
      client.dispose();
      await _linuxTunLauncher.stop();
      rethrow;
    }
  }

  /// VPN mode on macOS needs the helper, and a core that the helper started.
  Future<void> _prepareMacConnection(TunnelMode mode, int epoch) async {
    if (mode != TunnelMode.tun || (await _client!.getStatus()).isElevated) {
      return;
    }
    final helper = _launcher.macHelper;
    if (helper == null) {
      throw const MacHelperException(
        'This copy of chori has no VPN helper. Install chori again.',
      );
    }
    if (!await helper.isInstalled()) await helper.install();
    if (_disposed || epoch != _connectEpoch) {
      throw StateError('Tunnel connection cancelled');
    }
    if (_status.connected) await _client!.disconnect();
    await _client!.restartCore(_launcher.start);
    await _client!.setGeoDataConfig(_settings.geoDataConfig);
    if (!(await _client!.getStatus()).isElevated) {
      throw const MacHelperException(
        'The VPN helper did not start. Restart your Mac and try again.',
      );
    }
  }

  Future<void>? _linuxTunOpening;

  /// The VPN service has its own Tor folder. A scan there leaves it the relay
  /// list and the relays that answer, which the next connection starts from.
  Future<void> _openLinuxTunnelForScan() async {
    if (!Platform.isLinux ||
        widget.clientOverride != null ||
        _status.connected ||
        _linuxTunLost) {
      return;
    }
    try {
      await _prepareLinuxConnection(TunnelMode.tun, _connectEpoch);
    } catch (_) {
      // The scan works without the service. Connecting reports what is wrong.
    }
  }

  void _handleConnectStage(String stage) {
    if (!mounted) return;
    if (_connectStage != null) {
      setState(() => _connectStage = stage);
    } else if (_psiphonTest.running) {
      setState(() => _psiphonTest = _psiphonTest.withStage(stage));
    }
  }

  void _handleWarpTest(Map<String, WarpResult> results, Set<String> testing) {
    if (!mounted || !_warpTests.running) return;
    setState(() => _warpTests = _warpTests.update(results, testing));
  }

  void _handleTorScan(TorScanProgress progress) {
    if (!mounted || !_torScanPending) return;
    setState(() => _torProgress = progress);
  }

  void _handleVpnGateTest(VpnGateTests tests) {
    if (!mounted || !_vpnGateTests.running) return;
    setState(
      () => _vpnGateTests = _vpnGateTests.update(
        tests,
        maxResults: _settings.maxVpnGateResults,
      ),
    );
  }

  /// Unlike [_disconnect], this keeps a route that is already connected.
  Future<void> _cancelStart() async {
    _cancelMethodRetest = true;
    try {
      await (_linuxTunClient ?? _client)?.cancelStart();
    } catch (e) {
      if (mounted) setState(() => _connectError = e.toString());
    }
  }

  Future<void> _connectBridge(
    ProxyChainItem target,
    TunnelMode mode, {
    bool direct = false,
    ProxyChainItem? rollbackChain,
    TunnelMode? rollbackMode,
  }) async {
    if (_client == null || _disconnecting) return;
    if (_connectInFlight) {
      _pendingConnectChain = target;
      _pendingConnectMode = mode;
      _pendingConnectDirect = direct;
      _inFlightTargetSpeed = math.max(
        _inFlightTargetSpeed,
        target.speedBytesPerSec,
      );
      if (_connectStage != null &&
          (target.hop.id != _starting.hop.id ||
              target.variant != _starting.variant)) {
        unawaited(_cancelStart());
      }
      return;
    }

    ProxyChainItem nextTarget = target;
    TunnelMode nextMode = mode;
    bool nextDirect = direct;
    ProxyChainItem? prevChain = rollbackChain;
    TunnelMode? prevMode = rollbackMode;
    final int startEpoch = _connectEpoch;

    while (true) {
      bool switched = false;
      final routing = _settings.routing.forMode(nextMode, _selectedApps);
      final String? androidTunSig =
          (Platform.isAndroid && nextMode != TunnelMode.localProxy)
          ? '${nextMode.wireValue}|${_settings.proxyPort}|${_settings.allowLan}|${_settings.dnsServer}|${jsonEncode(routing.toJson())}'
          : null;
      final bool isHotSwap =
          _status.connected &&
          !(Platform.isAndroid &&
              nextMode != TunnelMode.localProxy &&
              (_status.mode != nextMode.transport ||
                  _connectedAndroidTunSignature != androidTunSig));
      // Only the first Tor connection scans. Later ones use the saved method.
      final bool scanTor = nextTarget.isTor &&
          nextTarget.torMethod.isEmpty &&
          _activeTor == null;
      _connectInFlight = true;
      _inFlightTarget = (item: nextTarget, mode: nextMode);
      _inFlightTargetSpeed = nextTarget.speedBytesPerSec;
      if (!isHotSwap || nextTarget.isTor || nextTarget.hasHelper) {
        setState(() {
          _busyConnecting = true;
          _clearConnectErrorLocked();
        });
        _routingUiTick.value++;
        _syncTrayState();
      } else if (_connectError.isNotEmpty) {
        setState(() {
          _clearConnectErrorLocked();
        });
      }

      try {
        void giveUp() {
          _connectInFlight = false;
          _inFlightTargetSpeed = 0;
          if (_busyConnecting) {
            setState(() => _busyConnecting = false);
            _routingUiTick.value++;
            _syncTrayState();
          }
        }

        // A route change alone needs no new answer.
        if (Platform.isWindows &&
            widget.clientOverride == null &&
            (!isHotSwap || (_settings.allowLan && !_status.allowLan))) {
          await _checkFirewall();
          if (!mounted || _disposed) return;
          if (_connectEpoch != startEpoch) return giveUp();
        }
        if (!isHotSwap) {
          final disabledMsg = await _checkActivationForConnect();
          if (!mounted || _disposed) return;
          if (_connectEpoch != startEpoch) return giveUp();
          if (disabledMsg != null) {
            _pendingConnectChain = null;
            _pendingConnectMode = null;
            _pendingConnectDirect = false;
            _connectInFlight = false;
            _inFlightTargetSpeed = 0;
            _showDisabledConnectError(disabledMsg);
            return;
          }
        } else if (ActiveConfigs.disabled) {
          _pendingConnectChain = null;
          _pendingConnectMode = null;
          _pendingConnectDirect = false;
          _connectInFlight = false;
          _inFlightTargetSpeed = 0;
          _showDisabledConnectError(
            const ActivationException(ActivationFailure.disabled).message,
          );
          return;
        }
        EngineStatus st;
        if (Platform.isLinux && widget.clientOverride == null) {
          await _linuxTunOpening;
          await _prepareLinuxConnection(nextMode.transport, startEpoch);
          if (nextMode.transport == TunnelMode.tun) {
            await _client!.disableProxyForVpn();
          }
        }
        if (Platform.isMacOS && widget.clientOverride == null) {
          await _prepareMacConnection(nextMode.transport, startEpoch);
        }
        if (nextTarget.hasHelper && mounted) {
          _starting = nextTarget;
          setState(() => _connectStage = '');
        }
        if (Platform.isAndroid && nextMode != TunnelMode.localProxy) {
          final tunSig = androidTunSig!;
          final bool canHotSwapAndroid =
              _status.connected &&
              _status.mode == nextMode.transport &&
              _connectedAndroidTunSignature == tunSig;
          if (scanTor) {
            setState(() {
              _torScanError = '';
              _torProgress = null;
              _torScanPending = true;
            });
          }
          EngineStatus? swapped;
          if (canHotSwapAndroid) {
            try {
              swapped = await _client!.connect(
                chain: nextTarget,
                torScanLimit: scanTor ? _settings.maxTorScans : 0,
                torSpeedTimeoutMs: _settings.speedTimeoutMs,
                mode: nextMode.transport,
                mainConfigUri: _settings.mainConfigUri,
                direct: nextDirect,
                proxyPort: _settings.proxyPort,
                allowLan: _settings.allowLan,
                dnsServer: _settings.dnsServer,
                routing: routing,
              );
            } on CoreApiException catch (e) {
              if (!e.needsNewVpn || _connectEpoch != startEpoch) rethrow;
            }
          }
          if (swapped != null) {
            st = swapped;
            unawaited(
              _launcher.rememberAndroidVpn(
                chain: nextTarget.isTor ? (st.torResult ?? nextTarget) : nextTarget,
                mode: nextMode.transport,
                mainConfigUri: _settings.mainConfigUri,
                direct: nextDirect,
                proxyPort: _settings.proxyPort,
                allowLan: _settings.allowLan,
                dnsServer: _settings.dnsServer,
                routing: routing,
              ),
            );
          } else {
            st = await _launcher.connectAndroidVpn(
              chain: nextTarget,
              torScanLimit: scanTor ? _settings.maxTorScans : 0,
              torSpeedTimeoutMs: _settings.speedTimeoutMs,
              mode: nextMode.transport,
              mainConfigUri: _settings.mainConfigUri,
              direct: nextDirect,
              proxyPort: _settings.proxyPort,
              allowLan: _settings.allowLan,
              dnsServer: _settings.dnsServer,
              routing: routing,
            );
            _connectedAndroidTunSignature = st.connected ? tunSig : null;
          }
        } else {
          if (Platform.isAndroid &&
              nextMode == TunnelMode.localProxy &&
              (_status.connected || _vpnBlocks) &&
              _status.mode != TunnelMode.localProxy) {
            _connectedAndroidTunSignature = null;
            await _launcher.disconnectAndroidVpn();
          }
          if (scanTor) {
            setState(() {
              _torScanError = '';
              _torProgress = null;
              _torScanPending = true;
            });
          }
          st = await (_linuxTunClient ?? _client!).connect(
            chain: nextTarget,
            torScanLimit: scanTor ? _settings.maxTorScans : 0,
            torSpeedTimeoutMs: _settings.speedTimeoutMs,
            mode: nextMode.transport,
            mainConfigUri: _settings.mainConfigUri,
            direct: nextDirect,
            proxyPort: _settings.proxyPort,
            allowLan: _settings.allowLan,
            dnsServer: _settings.dnsServer,
            routing: routing,
            selectedApps: nextMode == TunnelMode.selectedApps
                ? _selectedApps
                : null,
          );
        }
        if (!mounted || _disposed) return;
        if (_connectEpoch != startEpoch) {
          _pendingConnectChain = null;
          _pendingConnectMode = null;
          _pendingConnectDirect = false;
          _connectInFlight = false;
          _inFlightTargetSpeed = 0;
          if (_busyConnecting) {
            setState(() => _busyConnecting = false);
            _routingUiTick.value++;
            _syncTrayState();
          }
          return;
        }
        final wanted = nextTarget.relayPicked ? nextTarget.relays.first : null;
        final used = st.vpnGateRelay;
        final bool otherServer =
            wanted != null &&
            used != null &&
            used.id != wanted.id &&
            _pendingConnectChain == null;
        _statusNotifier.value = st;
        setState(() {
          // Linux reports a leftover block only once the connect has begun.
          _dropBlockError(st);
          _status = st;
          if (otherServer && _vpnGateRelay != null) _vpnGateRelay = used;
          if (st.connected) {
            _autoChoseLive = _routeMode == RouteMode.auto;
            if (scanTor) _torResult = st.torResult;
            _activeConnectedTarget = (
              isCdn: nextDirect && !nextTarget.isFragment,
              isFragment: nextDirect && nextTarget.isFragment,
              item: nextTarget.isTor
                  ? st.torResult ?? nextTarget
                  : nextTarget.isWarp
                  ? ProxyChainItem.warpRoute(
                      nextTarget.warpVariant,
                      label: st.activeLabel,
                      speedBytesPerSec: nextTarget.speedBytesPerSec,
                      testedAt: nextTarget.testedAt,
                    )
                  : nextTarget,
            );
            // A route picked during the start would otherwise be shown as live.
            if (nextTarget.hasHelper &&
                _routeMode != RouteMode.auto &&
                _pendingConnectChain == null) {
              _routeMode = _modeOfHelper(nextTarget);
            }
          } else {
            _activeConnectedTarget = null;
          }
          // A newer pick is connected next, so it stays selected.
          if (_pendingConnectChain == null) {
            if (nextDirect) {
              if (nextTarget.isFragment) {
                _selectedFragment = nextTarget;
              } else {
                _selectedCdn = nextTarget;
              }
            } else if (!nextTarget.isTor && !nextTarget.hasHelper) {
              _selectedChain = nextTarget;
            }
            _selectedMode = nextMode;
          }
          switched = st.connected;
          _wasConnected = st.connected;
          _lastFailedConnect = null;
        });
        if (otherServer) {
          ScaffoldMessenger.of(context)
            ..clearSnackBars()
            ..showSnackBar(
              SnackBar(
                content: Text(
                  '${wanted.name} did not connect. Using ${used.name} instead.',
                ),
                duration: const Duration(seconds: 6),
              ),
            );
        }
        _persistState();
        _syncTrayState();
      } catch (e) {
        if (!mounted || _disposed) return;
        if (_connectEpoch != startEpoch) {
          _pendingConnectChain = null;
          _pendingConnectMode = null;
          _pendingConnectDirect = false;
          _connectInFlight = false;
          _inFlightTargetSpeed = 0;
          if (_busyConnecting) {
            setState(() => _busyConnecting = false);
            _routingUiTick.value++;
            _syncTrayState();
          }
          return;
        }
        setState(() {
          _connectError =
              nextTarget.isTor && e.toString() == 'context canceled' ||
                  nextTarget.hasHelper && e.toString().contains('context canceled')
              ? ''
              : e is PlatformException && e.code == 'VPN_ERR'
                  ? (e.message ?? 'Could not start the Android VPN.')
                  : e.toString();
          _portConflictDetail = '';
          _portConflictNeedsAdmin = false;
          _portConflictAdminProcesses = const [];
          _lastFailedConnect = extractPortConflict(_connectError) != null
              ? (
                  item: nextTarget,
                  mode: nextMode,
                  direct: nextDirect,
                  rollbackChain: prevChain,
                  rollbackMode: prevMode,
                )
              : null;
          _wasConnected = _status.connected ||
              _status.killSwitchLocked && _status.mode == TunnelMode.tun;
          if (_status.connected) {
            if (_autoChoseLive && _liveMethod.isManaged) {
              _routeMode = RouteMode.auto;
            } else if (_status.activeChainId == ProxyChainItem.tor.hop.id) {
              _routeMode = RouteMode.tor;
            } else if (_status.activeChainId == ProxyChainItem.warp.hop.id) {
              _routeMode = RouteMode.warp;
              _warpVariant = '';
            } else if (_status.activeChainId == ProxyChainItem.psiphon.hop.id) {
              _routeMode = RouteMode.psiphon;
            } else if (_status.activeChainId == ProxyChainItem.vpnGate.hop.id) {
              _routeMode = RouteMode.vpnGate;
              _vpnGateRelay = null;
            } else if (_routeMode.isManaged) {
              _routeMode = _activeStatusIsCdn
                  ? RouteMode.cdn
                  : _activeStatusIsFragment ? RouteMode.fragment : RouteMode.bridge;
            }
            final activeBridge = _findChainById(_status.activeChainId);
            final activeCdn = _findCdnById(_status.activeChainId);
            final activeFragment = _findFragmentById(_status.activeChainId);
            if (activeFragment != null) {
              _selectedFragment = activeFragment;
            } else if (activeCdn != null) {
              _selectedCdn = activeCdn;
            } else if (activeBridge != null) {
              _selectedChain = activeBridge;
            } else if (prevChain != null &&
                (_status.activeChainId.isEmpty ||
                    prevChain.hop.id == _status.activeChainId)) {
              if (prevChain.isFragment) {
                _selectedFragment = prevChain;
              } else if (prevChain.isCdn) {
                _selectedCdn = prevChain;
              } else if (!prevChain.isTor && !prevChain.hasHelper) {
                _selectedChain = prevChain;
              }
            }
            if (prevMode != null) {
              _selectedMode = prevMode.transport == _status.mode ? prevMode : _status.mode;
            }
          }
        });
        _persistState();
        _syncTrayState();
      } finally {
        if (_connectStage != null && mounted && !_disposed) {
          setState(() => _connectStage = null);
        }
        if (scanTor && mounted && !_disposed) {
          setState(() {
            _torScanPending = false;
            _torProgress = null;
          });
        }
      }

      final queuedChain = _pendingConnectChain;
      final queuedMode = _pendingConnectMode;
      final queuedDirect = _pendingConnectDirect;
      _pendingConnectChain = null;
      _pendingConnectMode = null;
      _pendingConnectDirect = false;

      if (queuedChain != null &&
          queuedMode != null &&
          mounted &&
          !_disposed &&
          _connectEpoch == startEpoch) {
        final cur = _effectiveTarget;
        prevChain = cur?.item ?? _selectedChain;
        prevMode = switched ? nextMode : _selectedMode;
        nextTarget = queuedChain;
        nextMode = queuedMode;
        nextDirect = queuedDirect;
        continue;
      }

      _connectInFlight = false;
      _inFlightTargetSpeed = 0;
      if (mounted && !_disposed) {
        if (_busyConnecting) {
          setState(() => _busyConnecting = false);
        }
        _routingUiTick.value++;
        _syncTrayState();
        _followTrouble();
      }
      break;
    }
  }

  void _clearConnectErrorLocked() {
    _connectError = '';
    _portConflictDetail = '';
    _portConflictNeedsAdmin = false;
    _portConflictAdminProcesses = const [];
    _lastFailedConnect = null;
  }

  Future<void> _retryConnectionAfterPortFreed(
    ({
      ProxyChainItem item,
      TunnelMode mode,
      bool direct,
      ProxyChainItem? rollbackChain,
      TunnelMode? rollbackMode,
    })?
    failedConnect,
  ) async {
    if (!mounted || _disposed) return;
    if (failedConnect != null) {
      await _connectBridge(
        failedConnect.item,
        failedConnect.mode,
        direct: failedConnect.direct,
        rollbackChain: failedConnect.rollbackChain,
        rollbackMode: failedConnect.rollbackMode,
      );
      return;
    }
    final target = _effectiveTarget;
    if (target != null) {
      await _connectBridge(
        target.item,
        _selectedMode,
        direct: target.isCdn || target.isFragment,
      );
    }
  }

  Future<void> _findAndKillPortProcess(int port) async {
    if (_client == null || _busyConnecting || _busyFreeingPort) return;
    setState(() {
      _busyFreeingPort = true;
      _portConflictDetail = 'Looking up process on port $port...';
      _portConflictNeedsAdmin = false;
      _portConflictAdminProcesses = const [];
    });

    try {
      final res = await _client!.freePort(
        port: port,
        allowLan: _settings.allowLan,
        kill: true,
      );
      if (!mounted || _disposed) return;

      if (res.portFree) {
        final failedConnect = _lastFailedConnect;
        setState(() {
          _busyFreeingPort = false;
          _clearConnectErrorLocked();
        });
        if (res.killed.isNotEmpty) {
          final stopped = res.killed.map((p) => p.displayLabel).join(', ');
          ScaffoldMessenger.of(context)
            ..clearSnackBars()
            ..showSnackBar(
              SnackBar(
                content: Text('Stopped $stopped on port $port'),
                duration: const Duration(seconds: 3),
              ),
            );
        }
        await _retryConnectionAfterPortFreed(failedConnect);
        return;
      }

      if (res.accessDenied.isNotEmpty) {
        final names = res.accessDenied.map((p) => p.displayLabel).join(', ');
        setState(() {
          _busyFreeingPort = false;
          _portConflictNeedsAdmin = Platform.isWindows;
          _portConflictAdminProcesses = res.accessDenied;
          _portConflictDetail = Platform.isWindows
              ? 'Found $names using port $port, which needs administrator rights to stop.'
              : 'Found $names using port $port, but permission was denied.';
        });
        return;
      }

      if (res.blocked.isNotEmpty) {
        final hasSelf = res.blocked.any((p) => p.self);
        final names = res.blocked.map((p) => p.displayLabel).join(', ');
        setState(() {
          _busyFreeingPort = false;
          _portConflictNeedsAdmin = false;
          _portConflictDetail = hasSelf
              ? 'Port $port is held by Chori itself ($names). Disconnect first or change the port in Settings.'
              : 'Port $port is held by a protected system process ($names). Change the port in Settings.';
        });
        return;
      }

      if (res.processes.isEmpty) {
        setState(() {
          _busyFreeingPort = false;
          _portConflictNeedsAdmin = false;
          _portConflictDetail = Platform.isWindows
              ? 'No process found on port $port — Windows may be reserving this port range (WinNAT/Hyper-V). Try changing the port in Settings.'
              : 'No owning process was found on port $port, but the port is still unavailable.';
        });
        return;
      }

      final names = res.processes.map((p) => p.displayLabel).join(', ');
      setState(() {
        _busyFreeingPort = false;
        _portConflictNeedsAdmin = false;
        _portConflictDetail = res.error.isNotEmpty
            ? res.error
            : 'Found $names on port $port, but the port is still in use.';
      });
    } catch (e) {
      if (!mounted || _disposed) return;
      setState(() {
        _busyFreeingPort = false;
        _portConflictDetail = 'Failed to inspect port $port: $e';
      });
    }
  }

  Future<void> _killPortProcessAsAdmin(int port) async {
    if (_client == null || _busyConnecting || _busyFreeingPort) return;
    if (!Platform.isWindows || _portConflictAdminProcesses.isEmpty) return;

    final pids = _portConflictAdminProcesses
        .map((p) => p.pid)
        .where((pid) => pid > 4)
        .toList();
    if (pids.isEmpty) return;

    setState(() {
      _busyFreeingPort = true;
      _portConflictDetail = 'Stopping the app that uses this port...';
    });

    try {
      final res = await Process.run('taskkill', [
        '/F',
        for (final pid in pids) ...['/PID', '$pid'],
      ]);

      if (!mounted || _disposed) return;

      if (res.exitCode != 0) {
        setState(() {
          _busyFreeingPort = false;
          _portConflictDetail =
              'Could not stop ${_portConflictAdminProcesses.map((p) => p.displayLabel).join(', ')}.';
        });
        return;
      }

      PortFreeResult check = await _client!.freePort(
        port: port,
        allowLan: _settings.allowLan,
        kill: false,
      );
      for (var i = 0; i < 10 && !check.portFree; i++) {
        await Future<void>.delayed(const Duration(milliseconds: 100));
        if (!mounted || _disposed) return;
        check = await _client!.freePort(
          port: port,
          allowLan: _settings.allowLan,
          kill: false,
        );
      }
      if (!mounted || _disposed) return;

      if (check.portFree) {
        final stopped = _portConflictAdminProcesses
            .map((p) => p.displayLabel)
            .join(', ');
        final failedConnect = _lastFailedConnect;
        setState(() {
          _busyFreeingPort = false;
          _clearConnectErrorLocked();
        });
        ScaffoldMessenger.of(context)
          ..clearSnackBars()
          ..showSnackBar(
            SnackBar(
              content: Text('Stopped $stopped on port $port'),
              duration: const Duration(seconds: 3),
            ),
          );
        await _retryConnectionAfterPortFreed(failedConnect);
        return;
      }

      setState(() {
        _busyFreeingPort = false;
        _portConflictDetail =
            'Port $port is still in use after stopping the process.';
      });
    } catch (e) {
      if (!mounted || _disposed) return;
      setState(() {
        _busyFreeingPort = false;
        _portConflictDetail = 'Failed to stop process as admin: $e';
      });
    }
  }

  void _goToProxyPortSettings() {
    setState(() {
      _currentTab = 2;
      _showingRouting = false;
      _liveLog = null;
      _focusProxyPortTrigger++;
    });
  }

  Future<void> _disconnect() async {
    if (_disconnecting) return;
    _connectEpoch++;
    _autoConnectAfterFullScan = false;
    _pendingConnectChain = null;
    _pendingConnectMode = null;
    _pendingConnectDirect = false;
    setState(() {
      _busyConnecting = true;
      _disconnecting = true;
      _clearConnectErrorLocked();
    });
    _routingUiTick.value++;
    _syncTrayState();
    try {
      _connectedAndroidTunSignature = null;
      if (Platform.isAndroid) {
        await _launcher.disconnectAndroidVpn();
      }
      final EngineStatus st;
      if (_linuxTunClient != null || _linuxTunLost) {
        await _releaseLinuxTunnel();
        st = await _client!.getStatus();
      } else {
        st = await _client!.disconnect();
      }
      if (!mounted) return;
      _statusNotifier.value = st;
      setState(() {
        _status = st;
        _activeConnectedTarget = null;
        _wasConnected = false;
        _busyConnecting = false;
        _disconnecting = false;
      });
      _persistState();
      _syncTrayState();
      _followTrouble();
    } catch (e) {
      _disconnecting = false;
      if (!mounted) return;
      setState(() {
        _busyConnecting = false;
        _connectError = e.toString();
      });
      _syncTrayState();
    }
  }

  /// A route is up or on its way, so a new pick has to replace it.
  bool get _sessionLive =>
      !_disconnecting && (_status.connected || _connectInFlight);

  /// Whether the session ends up on [item] without another switch.
  bool _headedFor(ProxyChainItem item) {
    final starting = _inFlightTarget;
    if (_connectInFlight && starting != null) {
      return _pendingConnectChain == null &&
          starting.mode == _selectedMode &&
          starting.item.hop.id == item.hop.id &&
          starting.item.variant == item.variant;
    }
    return _status.activeChainId == item.hop.id &&
        (item.warpVariant.isEmpty ||
            item.warpVariant == _status.warpRoute?.variant) &&
        (!item.relayPicked || item.variant == _status.vpnGateRelay?.id);
  }

  Future<void> _toggleConnect() async {
    if (_client == null) return;
    if (_status.connected) {
      await _disconnect();
    } else if (_torScanPending && !_isFullScan) {
      await (_isRetestingAll ? _stopScan() : _cancelTorScan());
    } else if (_progress.running ||
        _cdnProgress.running ||
        _fragmentProgress.running ||
        _isFullScan) {
      await _stopScan();
      if (mounted) setState(() {});
    } else {
      final target = _effectiveTarget;
      if (target == null) {
        setState(() {
          _busyConnecting = true;
          _clearConnectErrorLocked();
        });
        final disabledMsg = await _checkActivationForConnect();
        if (!mounted || _disposed) return;
        if (disabledMsg != null) {
          _showDisabledConnectError(disabledMsg);
          return;
        }
        setState(() => _busyConnecting = false);
        if (_isRetestingAll) await _stopScan();
        await _startFullScan(autoConnect: true);
        return;
      }
      // The button still says Connect during these, so it also connects.
      if (_directSpeed.running || _savedProgress.running || _isRetestingAll) {
        await _stopScan();
        if (!mounted || _disposed) return;
      }
      await _connectBridge(
        target.item,
        _selectedMode,
        direct: target.isCdn || target.isFragment,
      );
    }
  }

  Future<void> _scanTor({bool inScanAll = false}) async {
    final client = _linuxTunClient ?? _client;
    if (client == null ||
        _connectInFlight ||
        _torScanPending ||
        (_anyRouteScanRunning && !inScanAll) ||
        _directSpeed.running) {
      return;
    }
    setState(() {
      _torScanPending = true;
      _torScanError = '';
      _torProgress = null;
    });
    try {
      if (_selectedMode.transport == TunnelMode.tun) {
        await (_linuxTunOpening = _openLinuxTunnelForScan());
      }
      final client = _linuxTunClient ?? _client;
      if (client == null || _disposed) return;
      final result = await client.scanTor(
        mainConfigUri: _settings.mainConfigUri,
        limit: _settings.maxTorScans,
        speedTimeoutMs: _settings.speedTimeoutMs,
      );
      if (!mounted || _disposed) return;
      setState(() => _torResult = result);
      _persistState();
    } catch (e) {
      if (!mounted || _disposed) return;
      // A stopped scan keeps the earlier result. A failed one proves it stale.
      if (e.toString() != 'context canceled') {
        setState(() {
          _torResult = null;
          _torScanError = e.toString();
        });
        _persistState();
      }
    } finally {
      if (mounted && !_disposed) {
        setState(() {
          _torScanPending = false;
          _torProgress = null;
        });
      }
    }
  }

  bool get _routeTestRunning =>
      _warpTests.running ||
      _psiphonTest.running ||
      _vpnGateTests.running ||
      (_retestingItem?.hasHelper ?? false);

  RouteMode _modeOfHelper(ProxyChainItem item) => item.isWarp
      ? RouteMode.warp
      : item.isVpnGate
      ? RouteMode.vpnGate
      : RouteMode.psiphon;

  bool _canTestRoute({required bool inScanAll}) =>
      !_connectInFlight &&
      !_routeTestRunning &&
      !_torScanPending &&
      (inScanAll || !_anyRouteScanRunning) &&
      !_directSpeed.running;

  Future<void> _testPsiphon({bool inScanAll = false}) async {
    final client = _linuxTunClient ?? _client;
    if (client == null || !_canTestRoute(inScanAll: inScanAll)) return;
    final last = _psiphonTest;
    setState(() => _psiphonTest = last.withStage(''));
    var next = last;
    try {
      next = await client.testPsiphon(
        mainConfigUri: _settings.mainConfigUri,
        speedTimeoutMs: _settings.speedTimeoutMs,
      );
    } catch (e) {
      if (!e.toString().contains('context canceled')) {
        next = PsiphonTest(
          error: e.toString(),
          testedAt: DateTime.now().millisecondsSinceEpoch,
        );
      }
    } finally {
      if (mounted && !_disposed) {
        setState(() => _psiphonTest = next);
        _persistState();
      }
    }
  }

  Future<void> _testWarp({bool inScanAll = false}) async {
    final client = _linuxTunClient ?? _client;
    if (client == null || !_canTestRoute(inScanAll: inScanAll)) return;
    setState(() => _warpTests = _warpTests.start());
    var error = '';
    try {
      final results = await client.testWarp(
        mainConfigUri: _settings.mainConfigUri,
        speedTimeoutMs: _settings.speedTimeoutMs,
      );
      if (!mounted || _disposed) return;
      _warpTests = _warpTests.update(results, const {});
    } catch (e) {
      if (e.toString() != 'context canceled') error = e.toString();
    } finally {
      if (mounted && !_disposed) {
        setState(() => _warpTests = _warpTests.stop(error));
        _persistState();
      }
    }
  }

  Future<void> _testVpnGate({bool inScanAll = false}) async {
    final client = _linuxTunClient ?? _client;
    if (client == null || !_canTestRoute(inScanAll: inScanAll)) return;
    setState(() => _vpnGateTests = _vpnGateTests.start());
    var next = _vpnGateTests.stop();
    try {
      final found = await client.testVpnGate(
        mainConfigUri: _settings.mainConfigUri,
        speedTimeoutMs: _settings.speedTimeoutMs,
        maxResults: _settings.maxVpnGateResults,
      );
      next = _vpnGateTests.finish(
        found,
        DateTime.now().millisecondsSinceEpoch,
        maxResults: _settings.maxVpnGateResults,
      );
    } catch (e) {
      next = _vpnGateTests.stop(
        e.toString().contains('context canceled') ? '' : e.toString(),
      );
    } finally {
      if (mounted && !_disposed) {
        setState(() => _vpnGateTests = next);
        _persistState();
      }
    }
  }

  Future<void> _retestWarp({bool inScanAll = false}) async {
    final client = _linuxTunClient ?? _client;
    final items = _warpTests.working;
    if (client == null ||
        items.isEmpty ||
        !_canTestRoute(inScanAll: inScanAll)) {
      return;
    }
    _cancelMethodRetest = false;
    var error = '';
    try {
      for (final item in items) {
        if (!mounted || _disposed || _cancelMethodRetest) break;
        final variant = item.warpVariant;
        setState(() => _retestingItem = item);
        final results = await client.testWarp(
          mainConfigUri: _settings.mainConfigUri,
          speedTimeoutMs: _settings.speedTimeoutMs,
          only: WarpRoute(variant, _warpTests.results[variant]?.endpoint ?? ''),
        );
        if (!mounted || _disposed) return;
        _warpTests = _warpTests.update(results, const {});
        if (results[variant]?.skipped ?? false) {
          error = 'Disconnect from WARP to re-test ${item.label}';
        }
        _persistState();
      }
    } catch (e) {
      if (!e.toString().contains('context canceled')) error = e.toString();
    } finally {
      if (mounted && !_disposed) {
        setState(() {
          _retestingItem = null;
          _warpTests = _warpTests.stop(error);
        });
        _persistState();
      }
    }
  }

  Future<void> _retestPsiphon({bool inScanAll = false}) async {
    if (_psiphonTest.working == null) return;
    await _testPsiphon(inScanAll: inScanAll);
  }

  Future<void> _retestVpnGate({bool inScanAll = false}) async {
    final client = _linuxTunClient ?? _client;
    final items = _vpnGateTests.working;
    if (client == null ||
        items.isEmpty ||
        !_canTestRoute(inScanAll: inScanAll)) {
      return;
    }
    _cancelMethodRetest = false;
    var error = '';
    try {
      for (final item in items) {
        if (!mounted || _disposed || _cancelMethodRetest) break;
        final relay = item.relays.first;
        setState(() => _retestingItem = item);
        final found = await client.testVpnGate(
          mainConfigUri: _settings.mainConfigUri,
          speedTimeoutMs: _settings.speedTimeoutMs,
          only: relay,
        );
        if (!mounted || _disposed) return;
        _vpnGateTests = _vpnGateTests.replace(
          relay.id,
          found.working.firstOrNull ?? VpnGateTests.failedRoute(relay),
          _settings.maxVpnGateResults,
        );
        _persistState();
      }
    } catch (e) {
      if (!e.toString().contains('context canceled')) error = e.toString();
    } finally {
      if (mounted && !_disposed) {
        setState(() {
          _retestingItem = null;
          _vpnGateTests = _vpnGateTests.stop(error);
        });
        _persistState();
      }
    }
  }

  Future<void> _retestTor({bool inScanAll = false}) async {
    if (_torResult == null || _torResult!.speedBytesPerSec <= 0) return;
    await _scanTor(inScanAll: inScanAll);
  }

  /// Tests one WARP variant or VPN Gate server again, over the address it had.
  Future<void> _retestHelper(ProxyChainItem item) async {
    final client = _linuxTunClient ?? _client;
    if (client == null || !_canTestRoute(inScanAll: false)) return;
    setState(() => _retestingItem = item);
    var error = '';
    try {
      if (item.isWarp) {
        final variant = item.warpVariant;
        final results = await client.testWarp(
          mainConfigUri: _settings.mainConfigUri,
          speedTimeoutMs: _settings.speedTimeoutMs,
          only: WarpRoute(variant, _warpTests.results[variant]?.endpoint ?? ''),
        );
        _warpTests = _warpTests.update(results, const {});
        if (results[variant]?.skipped ?? false) {
          error = 'Disconnect from WARP to re-test ${item.label}';
        }
      } else {
        final relay = item.relays.first;
        final found = await client.testVpnGate(
          mainConfigUri: _settings.mainConfigUri,
          speedTimeoutMs: _settings.speedTimeoutMs,
          only: relay,
        );
        _vpnGateTests = _vpnGateTests.replace(
          relay.id,
          found.working.firstOrNull ?? VpnGateTests.failedRoute(relay),
          _settings.maxVpnGateResults,
        );
      }
    } catch (e) {
      if (!e.toString().contains('context canceled')) error = e.toString();
    } finally {
      if (mounted && !_disposed) {
        setState(() {
          _retestingItem = null;
          if (item.isWarp) _warpTests = _warpTests.stop(error);
          if (item.isVpnGate) _vpnGateTests = _vpnGateTests.stop(error);
        });
        _persistState();
      }
    }
  }

  Future<void> _cancelTorScan() async {
    try {
      await (_linuxTunClient ?? _client)?.stopTorScan();
    } catch (e) {
      if (mounted) setState(() => _connectError = e.toString());
    }
  }

  Future<void> _selectChain(ProxyChainItem item) async {
    if (item.hasHelper) {
      final mode = _modeOfHelper(item);
      final relay = item.relays.firstOrNull;
      // The Connect page shows the progress and Cancel.
      setState(() => _currentTab = 1);
      if (_routeMode == mode && _connectStage != null) {
        if (item.isPsiphon ||
            item.isWarp && item.warpVariant == _warpVariant ||
            item.isVpnGate && relay?.id == _vpnGateRelay?.id) {
          return;
        }
        setState(() {
          if (item.isWarp) _warpVariant = item.warpVariant;
          if (item.isVpnGate) _vpnGateRelay = relay;
        });
        _persistState();
        await _connectBridge(
          item.isVpnGate ? _vpnGateTests.route(relay) : item,
          _selectedMode,
        );
        return;
      }
      await _onRouteModeChanged(
        mode,
        warpVariant: item.warpVariant,
        vpnGateRelay: relay,
      );
      return;
    }
    if (item.isTor) {
      setState(() => _currentTab = 1);
      final active = _activeTor;
      if (active == null || active.torMethod == item.torMethod) {
        await _onRouteModeChanged(RouteMode.tor);
      } else if (item.torMethod.isNotEmpty) {
        await _connectBridge(
          item,
          _selectedMode,
          rollbackChain: active,
          rollbackMode: _selectedMode,
        );
      }
      return;
    }
    final prevTarget = _effectiveTarget;
    setState(() {
      _selectedChain = item;
      if (_routeMode != RouteMode.bridge) {
        _routeMode = RouteMode.bridge;
        _autoPreferredKind = '';
      }
      _clearConnectErrorLocked();
    });
    _persistState();

    if (_sessionLive && !_headedFor(item)) {
      await _connectBridge(
        item,
        _selectedMode,
        direct: false,
        rollbackChain: prevTarget?.item,
        rollbackMode: _selectedMode,
      );
    }
  }

  Future<void> _selectCdn(ProxyChainItem item) async {
    final prevTarget = _effectiveTarget;
    setState(() {
      _selectedCdn = item;
      if (_routeMode != RouteMode.cdn) {
        _routeMode = RouteMode.cdn;
        _autoPreferredKind = '';
      }
      _clearConnectErrorLocked();
    });
    _persistState();

    if (_sessionLive && !_headedFor(item)) {
      await _connectBridge(
        item,
        _selectedMode,
        direct: true,
        rollbackChain: prevTarget?.item,
        rollbackMode: _selectedMode,
      );
    }
  }

  Future<void> _selectFragment(ProxyChainItem item) async {
    final prevTarget = _effectiveTarget;
    setState(() {
      _selectedFragment = item;
      if (_routeMode != RouteMode.fragment) {
        _routeMode = RouteMode.fragment;
        _autoPreferredKind = '';
      }
      _clearConnectErrorLocked();
    });
    _persistState();

    if (_sessionLive && !_headedFor(item)) {
      await _connectBridge(
        item,
        _selectedMode,
        direct: true,
        rollbackChain: prevTarget?.item,
        rollbackMode: _selectedMode,
      );
    }
  }

  Future<void> _onRouteModeChanged(
    RouteMode mode, {
    String warpVariant = '',
    VpnGateRelay? vpnGateRelay,
  }) async {
    final prevTarget = _effectiveTarget;
    setState(() {
      _routeMode = mode;
      if (mode == RouteMode.warp) _warpVariant = warpVariant;
      if (mode == RouteMode.vpnGate) _vpnGateRelay = vpnGateRelay;
      _autoPreferredKind = '';
      _clearConnectErrorLocked();
    });
    _persistState();

    // The fastest route on paper may be dead too, so Auto tests first.
    if (_autoNeedsRoute && !_connectInFlight) {
      _searchTries = 0;
      return _findRoute(now: true);
    }
    final nextTarget = mode == RouteMode.auto
        ? _fastestOverallTarget()
        : mode == RouteMode.vpnGate
        // Not the server in use, which the effective target would be.
        ? (
            isCdn: false,
            isFragment: false,
            item: _vpnGateTests.route(vpnGateRelay),
          )
        : _effectiveTarget;
    if (_sessionLive && nextTarget != null) {
      final bool nextDirect = nextTarget.isCdn || nextTarget.isFragment;
      if (!_headedFor(nextTarget.item)) {
        await _connectBridge(
          nextTarget.item,
          _selectedMode,
          direct: nextDirect,
          rollbackChain: prevTarget?.item,
          rollbackMode: _selectedMode,
        );
      }
    }
  }

  Future<void> _onModeChanged(TunnelMode mode) async {
    final prevMode = _selectedMode;
    setState(() {
      _selectedMode = mode;
      _clearConnectErrorLocked();
    });
    _routingUiTick.value++;
    _persistState();
    _syncTrayState();
    await _liftBlockOutsideVpn();
    if (!mounted || _disposed) return;

    final target = _effectiveTarget;
    if (_sessionLive && prevMode != mode && target != null) {
      await _connectBridge(
        target.item,
        mode,
        direct: target.isCdn || target.isFragment,
        rollbackChain: target.item,
        rollbackMode: prevMode,
      );
      if (mounted &&
          !_disposed &&
          mode != TunnelMode.systemProxy &&
          (!_status.connected || _status.mode != TunnelMode.systemProxy) &&
          _client != null) {
        try {
          await _client!.reconcileSystemProxy(
            expectSystemProxy: false,
            proxyPort: _settings.proxyPort,
          );
        } catch (_) {}
      }
    } else if (mode != TunnelMode.systemProxy && _client != null) {
      try {
        await _client!.reconcileSystemProxy(
          expectSystemProxy: false,
          proxyPort: _settings.proxyPort,
        );
      } catch (_) {}
    }
  }

  Future<void> _applySettings(
    SourceSettingsResult result, {
    bool immediate = false,
  }) async {
    final prevSettings = _settings;
    setState(() {
      _settings = _settings.copyWith(
        mainConfigUri: result.mainConfigUri,
        bootstrapProxy: result.bootstrapProxy,
        dnsServer: result.dnsServer,
        maxWorkingChains: result.maxWorkingChains,
        maxTorScans: result.maxTorScans,
        maxVpnGateResults: result.maxVpnGateResults,
        pingWorkers: result.pingWorkers,
        tcpConcurrency: result.tcpConcurrency,
        chainConcurrency: result.chainConcurrency,
        speedWorkers: result.speedWorkers,
        pingTimeoutMs: result.pingTimeoutMs,
        speedTimeoutMs: result.speedTimeoutMs,
        proxyPort: result.proxyPort,
        allowLan: result.allowLan,
        sendLogs: result.sendLogs,
        runAtStartup: result.runAtStartup,
        closeBehavior: result.closeBehavior,
      );
      if (result.maxVpnGateResults < prevSettings.maxVpnGateResults) {
        _vpnGateTests = _vpnGateTests.limit(result.maxVpnGateResults);
      }
      if (prevSettings.proxyPort != _settings.proxyPort &&
          extractPortConflict(_connectError) != null) {
        _clearConnectErrorLocked();
      }
    });
    _persistState();
    _syncTrayState();

    if (prevSettings.runAtStartup != _settings.runAtStartup) {
      unawaited(_syncStartupSetting(_settings.runAtStartup));
    }

    final mainConfigChanged =
        prevSettings.mainConfigUri != _settings.mainConfigUri;
    final connectionSettingChanged =
        prevSettings.proxyPort != _settings.proxyPort ||
        prevSettings.allowLan != _settings.allowLan ||
        prevSettings.dnsServer != _settings.dnsServer ||
        mainConfigChanged;

    _pendingParseMainConfig = _pendingParseMainConfig || mainConfigChanged;
    _pendingReconnectOnSettings =
        _pendingReconnectOnSettings ||
        ((_status.connected || _connectInFlight) && connectionSettingChanged);

    if (!_pendingParseMainConfig && !_pendingReconnectOnSettings) {
      return;
    }

    _settingsEffectTimer?.cancel();
    if (immediate) {
      await _flushSettingsEffects();
    } else {
      _settingsEffectTimer = Timer(
        const Duration(milliseconds: 450),
        () => unawaited(_flushSettingsEffects()),
      );
    }
  }

  Future<void> _logout() async {
    if (_shuttingDown || _disposed) return;
    final confirmed = await showDialog<bool>(
      context: context,
      barrierColor: Colors.black.withValues(alpha: 0.45),
      builder: (context) {
        final p = ChoriTheme.paletteOf(context);
        final textTheme = Theme.of(context).textTheme;
        return Dialog(
          backgroundColor: Colors.transparent,
          surfaceTintColor: Colors.transparent,
          shadowColor: Colors.transparent,
          elevation: 0,
          insetPadding: const EdgeInsets.symmetric(
            horizontal: 24,
            vertical: 24,
          ),
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 360),
            child: Glass(
              radius: 22,
              padding: const EdgeInsets.all(20),
              child: Material(
                type: MaterialType.transparency,
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Text(
                      'Log out?',
                      style: textTheme.titleMedium?.copyWith(
                        fontWeight: FontWeight.w600,
                        color: p.ink,
                      ),
                    ),
                    const SizedBox(height: 8),
                    Text(
                      'Your account will be removed from this device.',
                      style: textTheme.bodyMedium?.copyWith(
                        color: glassSecondaryInk(context),
                      ),
                    ),
                    const SizedBox(height: 20),
                    Row(
                      children: [
                        Expanded(
                          child: OutlinedButton(
                            style: glassButtonStyle(context).copyWith(
                              foregroundColor: WidgetStatePropertyAll(p.ink),
                            ),
                            onPressed: () => Navigator.pop(context, false),
                            child: const Text('Cancel'),
                          ),
                        ),
                        const SizedBox(width: 10),
                        Expanded(
                          child: ElevatedButton(
                            style: ElevatedButton.styleFrom(
                              backgroundColor: p.danger,
                              foregroundColor: p.onAccent,
                              elevation: 0,
                              shadowColor: Colors.transparent,
                              shape: RoundedRectangleBorder(
                                borderRadius: BorderRadius.circular(14),
                              ),
                            ),
                            onPressed: () => Navigator.pop(context, true),
                            child: const Text('Log out'),
                          ),
                        ),
                      ],
                    ),
                  ],
                ),
              ),
            ),
          ),
        );
      },
    );
    if (confirmed != true || !mounted || _shuttingDown || _disposed) return;

    _connectEpoch++;
    _autoConnectAfterFullScan = false;
    _pendingConnectChain = null;
    _pendingConnectMode = null;
    _pendingConnectDirect = false;
    _settingsEffectTimer?.cancel();
    _persistDebounceTimer?.cancel();
    _uiCoalesceTimer?.cancel();

    setState(() {
      _shuttingDown = true;
      _shutdownStatus = 'Logging out...';
      _wasConnected = false;
    });
    await Future<void>.delayed(const Duration(milliseconds: 50));

    try {
      await _saveStateNow().timeout(const Duration(seconds: 2));
    } catch (_) {}

    await _shutdownCore();
    _status = const EngineStatus();
    _busyConnecting = false;
    _dropRunningTests();
    // The code screen can be hidden to the tray too, so the icon stays.
    _syncTrayState(closing: true);
    await _launcher.forgetAndroidVpn();

    try {
      await (widget.activationService ?? ActivationService()).clear();
    } catch (_) {}
    ActiveConfigs.current = null;
    ActiveConfigs.disabled = false;

    _disposed = true;
    await _stopLinuxTunnel();
    _client?.dispose();
    await _launcher.stop();

    if (!mounted) return;
    if (!ActivationGate.logout(context)) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('Logged out. Reopen chori to log in.')),
      );
    }
  }

  Future<void> _resetSettingsToDefaults() async {
    _settingsEffectTimer?.cancel();
    final prevSettings = _settings;
    final prevMode = _selectedMode;
    final bool resetMode = _isMobile && prevMode != TunnelMode.tun;
    setState(() {
      // These belong to the Routing page, which has a reset of its own.
      _settings = AppSettingsData(
        routing: _settings.routing,
        geoDataConfig: _settings.geoDataConfig,
      );
      if (resetMode) {
        _selectedMode = TunnelMode.tun;
      }
      _clearConnectErrorLocked();
    });
    if (resetMode) {
      _routingUiTick.value++;
    }
    _persistState();
    _syncTrayState();

    if (prevSettings.runAtStartup != _settings.runAtStartup) {
      unawaited(_syncStartupSetting(_settings.runAtStartup));
    }

    if (mounted) {
      ScaffoldMessenger.of(context)
        ..clearSnackBars()
        ..showSnackBar(
          const SnackBar(
            content: Text('Settings reset to defaults'),
            duration: Duration(seconds: 2),
          ),
        );
    }

    final mainConfigChanged =
        prevSettings.mainConfigUri != _settings.mainConfigUri;
    final connectionSettingChanged =
        prevSettings.proxyPort != _settings.proxyPort ||
        prevSettings.allowLan != _settings.allowLan ||
        prevSettings.dnsServer != _settings.dnsServer ||
        resetMode ||
        mainConfigChanged;

    _pendingParseMainConfig = _pendingParseMainConfig || mainConfigChanged;
    _pendingReconnectOnSettings =
        _pendingReconnectOnSettings ||
        ((_status.connected || _connectInFlight) && connectionSettingChanged);

    if (resetMode && !_status.connected && _client != null) {
      unawaited(
        _client!
            .reconcileSystemProxy(
              expectSystemProxy: false,
              proxyPort: _settings.proxyPort,
            )
            .catchError((_) {}),
      );
    }

    await _flushSettingsEffects();
  }

  Future<List<RunningProcess>> _fetchProcesses() async {
    if (Platform.isAndroid) {
      final apps = await const MethodChannel('dev.choriconnect/bridge')
          .invokeListMethod<List<dynamic>>('listApps');
      return [
        for (final app in apps ?? const <List<dynamic>>[])
          RunningProcess(
            name: app[0] as String,
            label: app[1] as String,
            group: app[2] as String,
          ),
      ];
    }
    if (_client == null) return const [];
    return _client!.listRunningProcesses();
  }

  void _updateSelectedApps(List<String> apps) {
    _selectedApps = apps;
    unawaited(_applyRoutingConfig(_settings.routing));
  }

  Future<void> _applyRoutingConfig(RoutingConfig next) async {
    setState(() {
      _settings = _settings.copyWith(routing: next);
    });
    _routingUiTick.value++;
    _persistState();
    final bool shouldReapply =
        _status.connected ||
        _busyConnecting ||
        _status.connecting ||
        _status.killSwitchLocked;
    if (shouldReapply && mounted && !_disposed) {
      final target = _effectiveTarget;
      if (target != null) {
        await _connectBridge(
          target.item,
          _selectedMode,
          direct: target.isCdn || target.isFragment,
        );
      }
    }
  }

  Future<void> _applyGeoDataConfig(GeoDataConfig next) async {
    setState(() {
      _settings = _settings.copyWith(geoDataConfig: next);
    });
    _routingUiTick.value++;
    _persistState();
    if (_client != null) {
      try {
        final st = await _client!.setGeoDataConfig(next);
        if (mounted && !_disposed) {
          setState(() {
            _geoStatus = st;
            _geoStatusNotifier.value = st;
          });
        }
      } catch (_) {}
    }
  }

  Future<void> _updateGeoDataNow() async {
    if (_client == null) return;
    final st = await _client!.updateGeoData();
    if (!mounted || _disposed) return;
    setState(() {
      _geoStatus = st;
      _geoStatusNotifier.value = st;
    });
    if (_status.connected) {
      final target = _effectiveTarget;
      if (target != null) {
        await _connectBridge(
          target.item,
          _selectedMode,
          direct: target.isCdn || target.isFragment,
        );
      }
    }
  }

  void _openRoutingPage() {
    if (!mounted) return;
    setState(() {
      _currentTab = 2;
      _showingRouting = true;
    });
  }

  void _closeRoutingPage() {
    if (!mounted) return;
    setState(() => _showingRouting = false);
    if (!TvMode.active) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _routingRowFocus.requestFocus();
    });
  }

  void _openLogsPage() {
    if (!mounted) return;
    setState(() => _liveLog = LiveLog(_cores));
  }

  void _closeLogsPage() {
    if (!mounted) return;
    setState(() => _liveLog = null);
    if (!TvMode.active) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _logsRowFocus.requestFocus();
    });
  }

  Future<void> _syncStartupSetting(bool enabled) async {
    try {
      await StartupService.instance.setEnabled(enabled);
    } catch (e) {
      if (!mounted || _disposed) return;
      setState(() {
        _settings = _settings.copyWith(runAtStartup: !enabled);
      });
      _persistState();
      ScaffoldMessenger.of(context)
        ..clearSnackBars()
        ..showSnackBar(
          SnackBar(
            content: Text('Failed to update Run at Startup: $e'),
            duration: const Duration(seconds: 3),
          ),
        );
    }
  }

  Future<void> _flushSettingsEffects() async {
    final shouldParse = _pendingParseMainConfig;
    final shouldReconnect = _pendingReconnectOnSettings;
    _pendingParseMainConfig = false;
    _pendingReconnectOnSettings = false;

    if (shouldParse) {
      try {
        final mainInfo = await _client?.parseMainConfig(
          _settings.mainConfigUri,
        );
        if (mainInfo != null && mounted && !_disposed) {
          unawaited(_findExitCountry(mainInfo.address));
          setState(() {
            if (_connectError.startsWith('Main config error:')) {
              _connectError = '';
            }
            _progress = _progress.withRemark(mainInfo.remark);
            _progressNotifier.value = _progress;
          });
        }
      } catch (e) {
        if (mounted && !_disposed) {
          setState(() => _connectError = 'Main config error: $e');
        }
      }
    }

    if (shouldReconnect &&
        mounted &&
        !_disposed &&
        (_status.connected || _connectInFlight)) {
      final target = _effectiveTarget;
      if (target != null) {
        await _connectBridge(
          target.item,
          _selectedMode,
          direct: target.isCdn || target.isFragment,
        );
      }
    }
  }

  static const double _maxAppStageHeight = 860.0;

  @override
  Widget build(BuildContext context) {
    final bool ready = !_initializing && !_shuttingDown && _initError.isEmpty;
    final bool inRouting = _showingRouting && _currentTab == 2;
    final bool inLogs = _liveLog != null && _currentTab == 2;

    return PopScope(
      canPop: !inRouting && !inLogs && (!TvMode.active || _currentTab == 1),
      onPopInvokedWithResult: (didPop, _) {
        if (didPop || !mounted) return;
        if (inRouting) {
          _closeRoutingPage();
        } else if (inLogs) {
          _closeLogsPage();
        } else {
          _changeTab(1);
        }
      },
      child: _buildStage(ready),
    );
  }

  void _changeTab(int idx) {
    if (idx == 2 && _currentTab != 2) {
      unawaited(_refreshAccountUsage());
    }
    final leavingSettings = _currentTab == 2 && idx != 2;
    setState(() {
      if (idx == 2 && _currentTab == 2) {
        _showingRouting = false;
        _liveLog = null;
      }
      _currentTab = idx;
    });
    if (leavingSettings && (_settingsEffectTimer?.isActive ?? false)) {
      _settingsEffectTimer?.cancel();
      unawaited(_flushSettingsEffects());
    }
  }

  Widget _buildStage(bool ready) {
    return LayoutBuilder(
      builder: (context, constraints) {
        final mq = MediaQuery.of(context);
        final double availH = constraints.maxHeight.isFinite
            ? constraints.maxHeight
            : mq.size.height;
        final double usableH = math.max(
          1.0,
          availH - mq.padding.top - mq.padding.bottom,
        );
        final bool capHeight = usableH > _maxAppStageHeight;

        final scaffold = Scaffold(
          backgroundColor: Colors.transparent,
          extendBody: true,
          body: SafeArea(
            bottom: false,
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                if (ready)
                  RepaintBoundary(
                    child: UpdateBar(
                      state: _updates.state,
                      onUpdate: _installUpdate,
                    ),
                  ),
                Expanded(child: _buildBody(context)),
              ],
            ),
          ),
          bottomNavigationBar: ready
              ? RepaintBoundary(
                  child: ChoriGlassBottomNav(
                    currentIndex: _currentTab,
                    isConnected: _status.connected,
                    isConnecting: _busyConnecting || _status.connecting,
                    isBlocked:
                        !_status.connected &&
                        _status.killSwitchLocked &&
                        !_busyConnecting &&
                        !_status.connecting,
                    isScanning:
                        _progress.running ||
                        _cdnProgress.running ||
                        _fragmentProgress.running ||
                        _directSpeed.running ||
                        _savedProgress.running ||
                        _isFullScan ||
                        _isRetestingAll,
                    onChanged: _changeTab,
                  ),
                )
              : null,
        );

        return Stack(
          children: [
            Positioned.fill(child: StatusLight(status: _lightStatus)),
            if (capHeight)
              Positioned.fill(
                child: SafeArea(
                  left: false,
                  right: false,
                  child: Center(
                    child: SizedBox(
                      height: _maxAppStageHeight,
                      child: MediaQuery.removePadding(
                        context: context,
                        removeTop: true,
                        removeBottom: true,
                        child: scaffold,
                      ),
                    ),
                  ),
                ),
              )
            else
              scaffold,
          ],
        );
      },
    );
  }

  /// The route failed and chori is not testing others now.
  bool get _routeStuck =>
      !_busyConnecting &&
      _status.connected &&
      _status.trouble.isRouteFault &&
      (_search == null || _search!.nextAt != null);

  /// One status for the window's light, from the same facts the Connect
  /// title uses.
  LightStatus get _lightStatus {
    if (_disconnecting) return LightStatus.off;
    if (_status.connected && !_busyConnecting) {
      return _status.trouble == RouteTrouble.none
          ? LightStatus.on
          : LightStatus.finding;
    }
    if (!_status.connected && _status.killSwitchLocked && !_busyConnecting) {
      return LightStatus.blocked;
    }
    if (_busyConnecting ||
        (!_status.connected &&
            (_progress.running ||
                _cdnProgress.running ||
                _fragmentProgress.running ||
                _isFullScan))) {
      return LightStatus.finding;
    }
    return LightStatus.off;
  }

  Widget _buildBody(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);

    if (_shuttingDown) {
      return Center(
        key: const ValueKey('shutting_down_view'),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            const ChoriLogo(size: 56),
            const SizedBox(height: 18),
            CircularProgressIndicator(color: p.accent),
            const SizedBox(height: 14),
            Text(
              _shutdownStatus,
              style: Theme.of(context).textTheme.bodyMedium
                  ?.copyWith(color: p.ink),
            ),
          ],
        ),
      );
    }

    if (_initializing) {
      return Center(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            const ChoriLogo(size: 56),
            const SizedBox(height: 18),
            CircularProgressIndicator(color: p.accent),
            const SizedBox(height: 14),
            Text(
              'Starting chori',
              style: Theme.of(context).textTheme.bodyMedium
                  ?.copyWith(color: p.ink),
            ),
          ],
        ),
      );
    }

    if (_initError.isNotEmpty) {
      return Center(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 380),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                Icon(Icons.error_outline, size: 34, color: p.danger),
                const SizedBox(height: 10),
                Text(
                  'Failed to start Go Xray core',
                  style: Theme.of(context).textTheme.titleMedium
                      ?.copyWith(fontWeight: FontWeight.w700),
                ),
                const SizedBox(height: 6),
                Text(
                  _initError,
                  textAlign: TextAlign.center,
                  style: Theme.of(context).textTheme.bodySmall
                      ?.copyWith(color: p.mutedInk),
                ),
                const SizedBox(height: 16),
                ElevatedButton(
                  style: ElevatedButton.styleFrom(
                    backgroundColor: p.accent,
                    foregroundColor: p.onAccent,
                  ),
                  onPressed: _boot,
                  child: const Text('Retry Startup'),
                ),
              ],
            ),
          ),
        ),
      );
    }

    final effective = _effectiveTarget;

    return IndexedStack(
      index: _currentTab,
      sizing: StackFit.expand,
      children: [
        // 0: Scan (Left)
        RepaintBoundary(
          child: ChainListPanel(
            chains: _cachedSortedChains,
            savedChains: _cachedSortedSavedChains,
            cdnItems: _cachedSortedCdns,
            savedCdnItems: _cachedSortedSavedCdns,
            fragmentItems: _cachedSortedFrags,
            savedFragmentItems: _cachedSortedSavedFrags,
            progress: _progress,
            progressListenable: _progressNotifier,
            cdnProgress: _cdnProgress,
            cdnProgressListenable: _cdnProgressNotifier,
            fragmentProgress: _fragmentProgress,
            fragmentProgressListenable: _fragmentProgressNotifier,
            savedProgress: _savedProgress,
            savedProgressListenable: _savedProgressNotifier,
            directSpeed: _directSpeed,
            allScannedAt: _allScannedAt,
            fragmentScannedAt: _fragmentScannedAt,
            cdnScannedAt: _cdnScannedAt,
            bridgeScannedAt: _bridgeScannedAt,
            selectedChain: _selectedChain,
            selectedCdn: _selectedCdn,
            selectedFragment: _selectedFragment,
            activeChainId: _status.connected ? _status.activeChainId : '',
            activeIsCdn: _status.connected && _activeStatusIsCdn,
            activeIsFragment: _status.connected && _activeStatusIsFragment,
            isFullScanning: _isFullScan,
            isRetestingAll: _isRetestingAll,
            isVisible: _windowVisible && _currentTab == 0,
            requestedFilter: _routesFilterMode,
            requestedFilterTrigger: _routesFilterTrigger,
            sortMode: _sortMode,
            onSortChanged: (m) {
              setState(() {
                _sortMode = m;
                _invalidateBridgeCaches();
              });
              _persistState();
            },
            selectedRouteMode: _routeMode,
            onSelectChain: _selectChain,
            onSelectCdn: _selectCdn,
            onSelectFragment: _selectFragment,
            onToggleSaveChain: _toggleSaveChain,
            onToggleSaveCdn: _toggleSaveCdn,
            onToggleSaveFragment: _toggleSaveFragment,
            retestingItem: _retestingItem,
            onRetestItem: _retestItem,
            onRemoveItem: _removeItem,
            onShareItem: _client == null
                ? null
                : (item) => unawaited(
                    showRouteShareDialog(
                      context,
                      item: item,
                      client: _client!,
                      mainConfigUri: _settings.mainConfigUri,
                      dnsServer: _settings.dnsServer,
                    ),
                  ),
            onStartScan: _startScan,
            onStartCdnScan: _startCdnScan,
            onStartFragmentScan: _startFragmentScan,
            onStartFullScan: () => _startFullScan(autoConnect: false),
            onScanTor: _connectInFlight || _torScanPending
                ? null
                : () => unawaited(_scanTor()),
            onTestWarp: _connectInFlight
                ? null
                : () => unawaited(_testWarp()),
            onTestPsiphon: _connectInFlight
                ? null
                : () => unawaited(_testPsiphon()),
            onTestVpnGate: _connectInFlight
                ? null
                : () => unawaited(_testVpnGate()),
            onStopRouteTest: !_routeTestRunning
                ? null
                : _scanningAll
                ? _stopScan
                : _cancelStart,
            warpTests: _warpTests,
            psiphonTest: _psiphonTest,
            vpnGateTests: _vpnGateTests,
            vpnGateRelay: _status.connected ? _status.vpnGateRelay : null,
            selectedVpnGateRelay: _vpnGateRelay,
            warpRoute: _status.connected ? _status.warpRoute : null,
            psiphonRoute: _status.connected ? _status.psiphonRoute : null,
            selectedWarpVariant: _warpVariant,
            torResult: _torResult,
            loadTorCircuits: (_linuxTunClient ?? _client)?.torCircuits,
            torDestination: MainConfigPreset.fromUri(_settings.mainConfigUri).label,
            activeTor: _activeTor,
            torError: _torScanError.isEmpty && _routeMode == RouteMode.tor
                ? _connectError
                : _torScanError,
            torProgress: _torProgress,
            onStopTor: !_torScanPending
                ? null
                : _scanningAll
                ? _stopScan
                : _cancelTorScan,
            onRetestCdn: _retestCdn,
            onRetestFragment: _retestFragment,
            onRetestBridges: _retestBridges,
            onRetestWarp: _connectInFlight
                ? null
                : () => unawaited(_retestWarp()),
            onRetestPsiphon: _connectInFlight
                ? null
                : () => unawaited(_retestPsiphon()),
            onRetestVpnGate: _connectInFlight
                ? null
                : () => unawaited(_retestVpnGate()),
            onRetestTor: _connectInFlight || _torScanPending
                ? null
                : () => unawaited(_retestTor()),
            onRetestSaved: _startSavedRetest,
            onRetestAll: _retestAll,
            onClearCdn: _clearCdn,
            onClearFragment: _clearFragment,
            onClearBridges: _clearBridges,
            onClearWarp: _clearWarp,
            onClearPsiphon: _clearPsiphon,
            onClearVpnGate: _clearVpnGate,
            onClearTor: _clearTor,
            onClearAll: _clearAll,
            onTestDirectSpeed: _startDirectSpeedTest,
            onStopScan: _stopScan,
            onStopCdnScan: _stopCdnScan,
            onStopFragmentScan: _stopFragmentScan,
            onStopSavedRetest: _stopSavedRetest,
            onStopDirectSpeed: _stopDirectSpeedTest,
          ),
        ),
        // 1: Connect (Center / Main Page)
        RepaintBoundary(
          child: SafeArea(
            top: false,
            left: false,
            right: false,
            child: ConnectionDeck(
              status: _status,
              statusListenable: _statusNotifier,
              progress: _progress,
              progressListenable: _progressNotifier,
              cdnProgress: _cdnProgress,
              cdnProgressListenable: _cdnProgressNotifier,
              fragmentProgress: _fragmentProgress,
              fragmentProgressListenable: _fragmentProgressNotifier,
              selectedChain:
                  effective != null && !effective.isCdn && !effective.isFragment
                  ? effective.item
                  : _selectedChain,
              selectedCdn: effective != null && effective.isCdn
                  ? effective.item
                  : _selectedCdn,
              selectedFragment: effective != null && effective.isFragment
                  ? effective.item
                  : _selectedFragment,
              selectedMode: _selectedMode,
              appSelector: _selectedMode == TunnelMode.selectedApps
                  ? SelectedAppsBox(
                      apps: _selectedApps,
                      onChanged: _updateSelectedApps,
                      onFetchProcesses: _fetchProcesses,
                    )
                  : null,
              selectedRouteMode: _routeMode,
              effectiveIsCdn: effective?.isCdn ?? (_routeMode == RouteMode.cdn),
              effectiveIsFragment:
                  effective?.isFragment ?? (_routeMode == RouteMode.fragment),
              isFullScanning: _isFullScan,
              chains: _cachedSortedChains,
              savedChains: _cachedSortedSavedChains,
              cdnItems: _cachedSortedCdns,
              savedCdnItems: _cachedSortedSavedCdns,
              fragmentItems: _cachedSortedFrags,
              savedFragmentItems: _cachedSortedSavedFrags,
              cdnScannedAt: _cdnScannedAt,
              fragmentScannedAt: _fragmentScannedAt,
              bridgeScannedAt: _bridgeScannedAt,
              warpTests: _warpTests,
              selectedWarpVariant: _warpVariant.isEmpty
                  ? _status.warpRoute?.variant ?? ''
                  : _warpVariant,
              vpnGateTests: _vpnGateTests,
              selectedVpnGateRelay: _status.vpnGateRelay ?? _vpnGateRelay,
              mainConfigUri: _settings.mainConfigUri,
              homeCountry: _homeCountry,
              customExit: _customExit,
              proxyPort: _settings.proxyPort,
              allowLan: _settings.allowLan,
              busyConnecting: _busyConnecting,
              disconnecting: _disconnecting,
              connectError: _connectError,
              busyFreeingPort: _busyFreeingPort,
              portConflictDetail: _portConflictDetail,
              portConflictNeedsAdmin: _portConflictNeedsAdmin,
              onModeChanged: _onModeChanged,
              onRouteModeChanged: _onRouteModeChanged,
              onToggleConnect: _toggleConnect,
              onStopBlocking: _disconnect,
              search: _search,
              onFindRoute: () => unawaited(
                _routeMode == RouteMode.auto
                    ? _findRoute(now: true)
                    : _onRouteModeChanged(RouteMode.auto),
              ),
              torProgress: _torScanPending ? _torProgress : null,
              // The end of Scan all must not hide a live connection.
              onStopTor: !_torScanPending || _scanningAll && _status.connected
                ? null
                : _scanningAll
                ? _stopScan
                : _cancelTorScan,
              connectStage: _connectStage,
              onCancelStart: _cancelStart,
              onFindAndKillPort: Platform.isAndroid
                  ? null
                  : _findAndKillPortProcess,
              onKillPortAsAdmin: Platform.isWindows
                  ? _killPortProcessAsAdmin
                  : null,
              onSelectChain: _selectChain,
              onSelectCdn: _selectCdn,
              onSelectFragment: _selectFragment,
              onGoToScan: () => setState(() => _currentTab = 0),
              onOpenRoutesForMode: (mode) => setState(() {
                _currentTab = 0;
                _routesFilterMode = mode;
                _routesFilterTrigger++;
              }),
              onGoToSettings: () => setState(() {
                _currentTab = 2;
                _showingRouting = false;
                _liveLog = null;
              }),
              onOpenProxyPortSettings: _goToProxyPortSettings,
              showModePicker: !_isMobile,
            ),
          ),
        ),
        // 2: Settings (Right) & its subpages
        RepaintBoundary(
          child: _liveLog != null
              ? LogsPage(
                  load: _liveLog!.next,
                  onBack: _closeLogsPage,
                  isVisible: _windowVisible && _currentTab == 2,
                )
              : _showingRouting
              ? ListenableBuilder(
                  listenable: Listenable.merge([
                    _geoStatusNotifier,
                    _routingUiTick,
                  ]),
                  builder: (context, _) => RoutingPage(
                    routing: _settings.routing,
                    geoDataConfig: _settings.geoDataConfig,
                    geoStatus: _geoStatusNotifier.value,
                    currentMode: _selectedMode,
                    visible: _currentTab == 2,
                    onBack: _closeRoutingPage,
                    onRoutingChanged: (next) =>
                        unawaited(_applyRoutingConfig(next)),
                    onGeoConfigChanged: (next) =>
                        unawaited(_applyGeoDataConfig(next)),
                    onUpdateGeoNow: _updateGeoDataNow,
                    onFetchProcesses: _fetchProcesses,
                    selectedApps: _selectedApps,
                    onSelectedAppsChanged: _updateSelectedApps,
                    onSwitchToVpnMode: () async {
                      await _onModeChanged(TunnelMode.tun);
                    },
                    onValidateRouting: (cfg) async {
                      if (_client == null) return;
                      await _client!.validateRouting(
                        routing: cfg.forMode(_selectedMode, _selectedApps),
                        mode: _selectedMode.transport,
                      );
                    },
                  ),
                )
              : SafeArea(
                  top: false,
                  left: false,
                  right: false,
                  child: SettingsPage(
                    settings: _settings,
                    focusProxyPortTrigger: _focusProxyPortTrigger,
                    geoStatus: _geoStatus,
                    currentMode: _selectedMode,
                    onModeChanged: _onModeChanged,
                    modeEnabled: !_busyConnecting,
                    showTunnelMode: _isMobile,
                    onOpenRouting: _openRoutingPage,
                    routingFocus: _routingRowFocus,
                    onOpenLogs: _openLogsPage,
                    logsFocus: _logsRowFocus,
                    vpnBlock: Platform.isAndroid && TvMode.hasVpnSettings
                        ? VpnBlockSetting(
                            vpnRunning: _status.connected,
                            isOn: _launcher.isAndroidVpnBlockOn,
                            onOpenVpnSettings: _launcher.openAndroidVpnSettings,
                          )
                        : null,
                    updates: UpdateSection(
                      state: _updates.state,
                      currentVersion: _updates.version,
                      onCheck: () => unawaited(_updates.check(manual: true)),
                      onInstall: _installUpdate,
                    ),
                    isVisible: _windowVisible && _currentTab == 2,
                    loadLanIp: Platform.isAndroid
                        ? androidLanIp
                        : _client?.lanIp,
                    onShareLan: _client == null
                        ? null
                        : (ip) => unawaited(
                            showLanShareDialog(
                              context,
                              client: _client!,
                              ip: ip,
                              port: _settings.proxyPort,
                              connected: _status.connected,
                            ),
                          ),
                    onSave: _applySettings,
                    onResetDefaults: _resetSettingsToDefaults,
                    onChangeCode:
                        (widget.clientOverride == null ||
                            widget.activationService != null)
                        ? _logout
                        : null,
                  ),
                ),
        ),
      ],
    );
  }
}
