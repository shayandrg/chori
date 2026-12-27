import 'dart:async';
import 'dart:io' show Platform;
import 'dart:math' as math;

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';

import '../models/models.dart';
import '../theme/app_theme.dart';
import 'country_flag.dart';
import 'glass.dart';
import 'glass_split_button.dart';
import 'tor_circuit_dialog.dart';

enum ChainSortMode { fastest, orderFound }

enum ScanMethodSection { cdn, fragment, bridges, saved }

class ChainListPanel extends StatefulWidget {
  const ChainListPanel({
    super.key,
    required this.chains,
    this.savedChains = const [],
    this.cdnItems = const [],
    this.savedCdnItems = const [],
    this.fragmentItems = const [],
    this.savedFragmentItems = const [],
    required this.progress,
    this.progressListenable,
    this.cdnProgress = const ScanProgress(),
    this.cdnProgressListenable,
    this.fragmentProgress = const ScanProgress(),
    this.fragmentProgressListenable,
    this.savedProgress = const ScanProgress(),
    this.savedProgressListenable,
    this.directSpeed = const DirectSpeedStatus(),
    this.allScannedAt = 0,
    this.fragmentScannedAt = 0,
    this.cdnScannedAt = 0,
    this.bridgeScannedAt = 0,
    required this.selectedChain,
    this.selectedCdn,
    this.selectedFragment,
    required this.activeChainId,
    this.activeIsCdn = false,
    this.activeIsFragment = false,
    this.selectedRouteMode,
    this.isFullScanning = false,
    this.isRetestingAll = false,
    this.isVisible = true,
    this.requestedFilter,
    this.requestedFilterTrigger = 0,
    this.searchQuery = '',
    required this.sortMode,
    this.onSearchChanged,
    required this.onSortChanged,
    required this.onSelectChain,
    this.onSelectCdn,
    this.onSelectFragment,
    this.onToggleSaveChain,
    this.onToggleSaveCdn,
    this.onToggleSaveFragment,
    this.onShareItem,
    this.retestingItem,
    this.onRetestItem,
    this.onRemoveItem,
    required this.onStartScan,
    this.onStartCdnScan,
    this.onStartFragmentScan,
    this.onStartFullScan,
    this.onScanTor,
    this.onStopTor,
    this.onTestWarp,
    this.onTestPsiphon,
    this.onTestVpnGate,
    this.onStopRouteTest,
    this.warpTests = const WarpTests(),
    this.psiphonTest = const PsiphonTest(),
    this.vpnGateTests = const VpnGateTests(),
    this.vpnGateRelay,
    this.selectedVpnGateRelay,
    this.warpRoute,
    this.psiphonRoute,
    this.selectedWarpVariant = '',
    this.torProgress,
    this.torResult,
    this.activeTor,
    this.loadTorCircuits,
    this.torDestination = 'Poland 4',
    this.torError = '',
    this.onRetestCdn,
    this.onRetestFragment,
    this.onRetestBridges,
    this.onRetestWarp,
    this.onRetestPsiphon,
    this.onRetestVpnGate,
    this.onRetestTor,
    this.onRetestSaved,
    this.onRetestAll,
    this.onClearCdn,
    this.onClearFragment,
    this.onClearBridges,
    this.onClearWarp,
    this.onClearPsiphon,
    this.onClearVpnGate,
    this.onClearTor,
    this.onClearSaved,
    this.onClearAll,
    this.onTestDirectSpeed,
    required this.onOpenImport,
    this.onStopScan,
    this.onStopCdnScan,
    this.onStopFragmentScan,
    this.onStopSavedRetest,
    this.onStopDirectSpeed,
  });

  final List<ProxyChainItem> chains;
  final List<ProxyChainItem> savedChains;
  final List<ProxyChainItem> cdnItems;
  final List<ProxyChainItem> savedCdnItems;
  final List<ProxyChainItem> fragmentItems;
  final List<ProxyChainItem> savedFragmentItems;
  final ScanProgress progress;
  final ValueListenable<ScanProgress>? progressListenable;
  final ScanProgress cdnProgress;
  final ValueListenable<ScanProgress>? cdnProgressListenable;
  final ScanProgress fragmentProgress;
  final ValueListenable<ScanProgress>? fragmentProgressListenable;
  final ScanProgress savedProgress;
  final ValueListenable<ScanProgress>? savedProgressListenable;
  final DirectSpeedStatus directSpeed;
  final int allScannedAt;
  final int fragmentScannedAt;
  final int cdnScannedAt;
  final int bridgeScannedAt;
  final ProxyChainItem? selectedChain;
  final ProxyChainItem? selectedCdn;
  final ProxyChainItem? selectedFragment;
  final String activeChainId;
  final bool activeIsCdn;

  /// When set, only the selection that Connect would use is highlighted
  /// (none on Auto). When null, each kind's selection is highlighted.
  final RouteMode? selectedRouteMode;
  final bool activeIsFragment;
  final bool isFullScanning;
  final bool isRetestingAll;
  final bool isVisible;
  final RouteMode? requestedFilter;
  final int requestedFilterTrigger;
  final String searchQuery;
  final ChainSortMode sortMode;
  final ValueChanged<String>? onSearchChanged;
  final ValueChanged<ChainSortMode> onSortChanged;
  final ValueChanged<ProxyChainItem> onSelectChain;
  final ValueChanged<ProxyChainItem>? onSelectCdn;
  final ValueChanged<ProxyChainItem>? onSelectFragment;
  final ValueChanged<ProxyChainItem>? onToggleSaveChain;
  final ValueChanged<ProxyChainItem>? onToggleSaveCdn;
  final ValueChanged<ProxyChainItem>? onToggleSaveFragment;
  final ValueChanged<ProxyChainItem>? onShareItem;

  /// The one route that is tested again from its own menu.
  final ProxyChainItem? retestingItem;
  final ValueChanged<ProxyChainItem>? onRetestItem;
  final ValueChanged<ProxyChainItem>? onRemoveItem;
  final VoidCallback onStartScan;
  final VoidCallback? onStartCdnScan;
  final VoidCallback? onStartFragmentScan;
  final VoidCallback? onStartFullScan;
  final VoidCallback? onScanTor;
  final VoidCallback? onStopTor;
  final VoidCallback? onTestWarp;

  final VoidCallback? onTestPsiphon;
  final VoidCallback? onTestVpnGate;

  /// Set while a WARP, Psiphon or VPN Gate test runs.
  final VoidCallback? onStopRouteTest;
  final WarpTests warpTests;
  final PsiphonTest psiphonTest;
  final VpnGateTests vpnGateTests;

  /// The VPN Gate server in use, while connected through one.
  final VpnGateRelay? vpnGateRelay;

  /// The VPN Gate server Connect uses. Null uses the fastest.
  final VpnGateRelay? selectedVpnGateRelay;

  /// How the connected WARP runs. Null on any other route.
  final WarpRoute? warpRoute;

  /// The Psiphon server in use, while connected through one.
  final PsiphonRoute? psiphonRoute;

  /// The WARP variant Connect uses. Empty lets the core pick.
  final String selectedWarpVariant;
  final TorScanProgress? torProgress;
  final ProxyChainItem? torResult;

  /// The Tor in use, with the circuit it runs over now.
  final ProxyChainItem? activeTor;
  final Future<List<TorCircuit>> Function()? loadTorCircuits;
  final String torDestination;
  final String torError;
  final VoidCallback? onRetestCdn;
  final VoidCallback? onRetestFragment;
  final VoidCallback? onRetestBridges;
  final VoidCallback? onRetestWarp;
  final VoidCallback? onRetestPsiphon;
  final VoidCallback? onRetestVpnGate;
  final VoidCallback? onRetestTor;
  final VoidCallback? onRetestSaved;
  final VoidCallback? onRetestAll;
  final VoidCallback? onClearCdn;
  final VoidCallback? onClearFragment;
  final VoidCallback? onClearBridges;
  final VoidCallback? onClearWarp;
  final VoidCallback? onClearPsiphon;
  final VoidCallback? onClearVpnGate;
  final VoidCallback? onClearTor;
  final VoidCallback? onClearSaved;
  final VoidCallback? onClearAll;
  final VoidCallback? onTestDirectSpeed;
  final VoidCallback onOpenImport;
  final VoidCallback? onStopScan;
  final VoidCallback? onStopCdnScan;
  final VoidCallback? onStopFragmentScan;
  final VoidCallback? onStopSavedRetest;
  final VoidCallback? onStopDirectSpeed;

  @override
  State<ChainListPanel> createState() => _ChainListPanelState();
}

class _ChainListPanelState extends State<ChainListPanel> {
  _RouteFilter _filter = _RouteFilter.all;

  /// Measured height of the glass header; rows start below it.
  double _headerHeight = 192;
  Timer? _relativeTimeTimer;
  final ValueNotifier<int> _relativeTimeTick = ValueNotifier<int>(0);

  bool _hasMemoized = false;
  String _memoQuery = '';
  List<ProxyChainItem> _memoCdns = const [];
  List<ProxyChainItem> _memoSavedCdns = const [];
  List<ProxyChainItem> _memoFrags = const [];
  List<ProxyChainItem> _memoSavedFrags = const [];
  List<ProxyChainItem> _memoBridges = const [];
  List<ProxyChainItem> _memoSavedBridges = const [];

  List<ProxyChainItem> _cdnList = const [];
  List<ProxyChainItem> _fragList = const [];
  List<ProxyChainItem> _bridgeList = const [];
  List<ProxyChainItem> _savedList = const [];
  Set<String> _savedCdnIds = const {};
  Set<String> _savedFragIds = const {};
  Set<String> _savedBridgeIds = const {};

  bool get _hasAnyScanTimestamp =>
      widget.torResult != null ||
      widget.warpTests.testedAt > 0 ||
      widget.psiphonTest.testedAt > 0 ||
      widget.vpnGateTests.testedAt > 0 ||
      widget.directSpeed.testedAt > 0 ||
      widget.allScannedAt > 0 ||
      widget.fragmentScannedAt > 0 ||
      widget.cdnScannedAt > 0 ||
      widget.bridgeScannedAt > 0 ||
      widget.chains.any((c) => c.testedAt > 0) ||
      widget.cdnItems.any((c) => c.testedAt > 0) ||
      widget.fragmentItems.any((c) => c.testedAt > 0);

  @override
  void initState() {
    super.initState();
    if (widget.requestedFilter case final RouteMode requested) {
      _filter = _filterFromMode(requested);
    }
    _relativeTimeTimer = Timer.periodic(const Duration(seconds: 30), (_) {
      if (mounted && widget.isVisible && _hasAnyScanTimestamp) {
        _relativeTimeTick.value++;
      }
    });
  }

  @override
  void didUpdateWidget(covariant ChainListPanel oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.requestedFilterTrigger != oldWidget.requestedFilterTrigger &&
        widget.requestedFilter != null) {
      _filter = _filterFromMode(widget.requestedFilter!);
    }
    if (!oldWidget.isVisible && widget.isVisible && _hasAnyScanTimestamp) {
      _relativeTimeTick.value++;
    }
  }

  _RouteFilter _filterFromMode(RouteMode mode) => switch (mode) {
    RouteMode.auto => _RouteFilter.all,
    RouteMode.warp => _RouteFilter.warp,
    RouteMode.psiphon => _RouteFilter.psiphon,
    RouteMode.vpnGate => _RouteFilter.vpnGate,
    RouteMode.tor => kTorSupported ? _RouteFilter.tor : _RouteFilter.all,
    RouteMode.fragment => _RouteFilter.fragment,
    RouteMode.cdn => _RouteFilter.cdn,
    RouteMode.bridge => _RouteFilter.bridge,
  };

  @override
  void dispose() {
    _relativeTimeTimer?.cancel();
    _relativeTimeTick.dispose();
    super.dispose();
  }

  /// When the routes of a page were last scanned. Zero when they never were.
  int _scannedAt(_RouteFilter filter) {
    final (int at, Iterable<ProxyChainItem> items) = switch (filter) {
      _RouteFilter.all => (
        [
          widget.allScannedAt,
          for (final f in const [
            _RouteFilter.warp,
            _RouteFilter.psiphon,
            _RouteFilter.vpnGate,
            _RouteFilter.tor,
          ])
            _scannedAt(f),
        ].reduce(math.max),
        [...widget.cdnItems, ...widget.fragmentItems, ...widget.chains],
      ),
      _RouteFilter.fragment => (widget.fragmentScannedAt, widget.fragmentItems),
      _RouteFilter.cdn => (widget.cdnScannedAt, widget.cdnItems),
      _RouteFilter.bridge => (widget.bridgeScannedAt, widget.chains),
      _RouteFilter.warp => (widget.warpTests.testedAt, const []),
      _RouteFilter.psiphon => (widget.psiphonTest.testedAt, const []),
      _RouteFilter.vpnGate => (widget.vpnGateTests.testedAt, const []),
      _RouteFilter.tor => (widget.torResult?.testedAt ?? 0, const []),
    };
    return at > 0
        ? at
        : items.fold(0, (last, item) => math.max(last, item.testedAt));
  }

  /// Why the last scan of a page could not run. Psiphon is left out: its only
  /// row already says that it failed.
  String _scanError(_RouteFilter filter) => switch (filter) {
    _RouteFilter.warp when !widget.warpTests.running => widget.warpTests.error,
    _RouteFilter.vpnGate => widget.vpnGateTests.error,
    _RouteFilter.tor => widget.torError,
    _ => '',
  };

  VoidCallback? _scanOf(_RouteFilter filter) => switch (filter) {
    _RouteFilter.all => widget.onStartFullScan ?? widget.onStartScan,
    _RouteFilter.fragment => widget.onStartFragmentScan,
    _RouteFilter.cdn => widget.onStartCdnScan,
    _RouteFilter.bridge => widget.onStartScan,
    _RouteFilter.warp => widget.onTestWarp,
    _RouteFilter.psiphon => widget.onTestPsiphon,
    _RouteFilter.vpnGate => widget.onTestVpnGate,
    _RouteFilter.tor => widget.onScanTor,
  };

  VoidCallback? _retestOf(_RouteFilter filter) => switch (filter) {
    _RouteFilter.all => widget.onRetestAll,
    _RouteFilter.fragment => widget.onRetestFragment,
    _RouteFilter.cdn => widget.onRetestCdn,
    _RouteFilter.bridge => widget.onRetestBridges,
    _RouteFilter.warp => widget.onRetestWarp,
    _RouteFilter.psiphon => widget.onRetestPsiphon,
    _RouteFilter.vpnGate => widget.onRetestVpnGate,
    _RouteFilter.tor => widget.onRetestTor,
  };

  VoidCallback? _clearOf(_RouteFilter filter) => switch (filter) {
    _RouteFilter.all => widget.onClearAll,
    _RouteFilter.fragment => widget.onClearFragment,
    _RouteFilter.cdn => widget.onClearCdn,
    _RouteFilter.bridge => widget.onClearBridges,
    _RouteFilter.warp => widget.onClearWarp,
    _RouteFilter.psiphon => widget.onClearPsiphon,
    _RouteFilter.vpnGate => widget.onClearVpnGate,
    _RouteFilter.tor => widget.onClearTor,
  };

  bool _hasFoundFor(_RouteFilter filter) => switch (filter) {
    _RouteFilter.all =>
      widget.fragmentItems.isNotEmpty ||
          widget.cdnItems.isNotEmpty ||
          widget.chains.isNotEmpty ||
          widget.warpTests.working.isNotEmpty ||
          widget.psiphonTest.working != null ||
          widget.vpnGateTests.working.isNotEmpty ||
          (widget.torResult != null && widget.torResult!.speedBytesPerSec > 0) ||
          _savedList.isNotEmpty,
    _RouteFilter.fragment => widget.fragmentItems.isNotEmpty,
    _RouteFilter.cdn => widget.cdnItems.isNotEmpty,
    _RouteFilter.bridge => widget.chains.isNotEmpty,
    _RouteFilter.warp => widget.warpTests.working.isNotEmpty,
    _RouteFilter.psiphon => widget.psiphonTest.working != null,
    _RouteFilter.vpnGate => widget.vpnGateTests.working.isNotEmpty,
    _RouteFilter.tor =>
      widget.torResult != null && widget.torResult!.speedBytesPerSec > 0,
  };

  bool _hasClearFor(_RouteFilter filter, Set<_RouteFilter> scanned) =>
      switch (filter) {
        _RouteFilter.all =>
          scanned.isNotEmpty ||
              _hasFoundFor(_RouteFilter.all) ||
              widget.directSpeed.speedBytesPerSec > 0,
        _RouteFilter.fragment =>
          widget.fragmentItems.isNotEmpty || widget.fragmentScannedAt > 0,
        _RouteFilter.cdn =>
          widget.cdnItems.isNotEmpty || widget.cdnScannedAt > 0,
        _RouteFilter.bridge =>
          widget.chains.isNotEmpty || widget.bridgeScannedAt > 0,
        _RouteFilter.warp =>
          widget.warpTests.results.isNotEmpty ||
              widget.warpTests.error.isNotEmpty ||
              widget.warpTests.testedAt > 0,
        _RouteFilter.psiphon =>
          widget.psiphonTest.speedBytesPerSec > 0 ||
              widget.psiphonTest.error.isNotEmpty ||
              widget.psiphonTest.testedAt > 0,
        _RouteFilter.vpnGate =>
          widget.vpnGateTests.working.isNotEmpty ||
              widget.vpnGateTests.failed.isNotEmpty ||
              widget.vpnGateTests.error.isNotEmpty ||
              widget.vpnGateTests.testedAt > 0,
        _RouteFilter.tor =>
          widget.torResult != null || widget.torError.isNotEmpty,
      };

  static void _noop() {}

  bool _matchesQuery(ProxyChainItem c, String q) {
    if (q.isEmpty) return true;
    return '${c.label} ${c.hop.protocol} ${c.server.country} ${c.server.text}'
        .toLowerCase()
        .contains(q);
  }

  List<ProxyChainItem> _dedupe(List<ProxyChainItem> raw, String q) {
    final Set<String> seen = {};
    final List<ProxyChainItem> out = [];
    for (final c in raw) {
      if (seen.add(c.hop.id) && _matchesQuery(c, q)) {
        out.add(c);
      }
    }
    return out;
  }

  List<ProxyChainItem> _prepareSaved(String q) {
    final Map<String, ProxyChainItem> latestById = {};
    for (final c in widget.cdnItems) {
      latestById[c.hop.id] = c;
    }
    for (final f in widget.fragmentItems) {
      latestById[f.hop.id] = f;
    }
    for (final b in widget.chains) {
      latestById[b.hop.id] = b;
    }

    final Set<String> seen = {};
    final List<ProxyChainItem> out = [];
    for (final s in [
      ...widget.savedCdnItems,
      ...widget.savedFragmentItems,
      ...widget.savedChains,
    ]) {
      if (seen.add(s.hop.id)) {
        final item = latestById[s.hop.id] ?? s;
        if (_matchesQuery(item, q)) {
          out.add(item);
        }
      }
    }
    out.sort(compareBridgesFastest);
    return out;
  }

  bool _isSavedItem(
    ProxyChainItem item,
    Set<String> savedCdnIds,
    Set<String> savedFragIds,
    Set<String> savedBridgeIds,
  ) {
    if (item.isCdn) return savedCdnIds.contains(item.hop.id);
    if (item.isFragment) return savedFragIds.contains(item.hop.id);
    return savedBridgeIds.contains(item.hop.id);
  }

  bool _isSelectedItem(ProxyChainItem item) {
    final mode = widget.selectedRouteMode;
    if (item.isTor) return mode == RouteMode.tor;
    if (item.isPsiphon) return mode == RouteMode.psiphon;
    if (item.isVpnGate) {
      return mode == RouteMode.vpnGate &&
          item.variant == (widget.selectedVpnGateRelay?.id ?? '');
    }
    if (item.isWarp) {
      return mode == RouteMode.warp &&
          item.warpVariant == widget.selectedWarpVariant;
    }
    if (mode != null) {
      final RouteMode kind = item.isCdn
          ? RouteMode.cdn
          : (item.isFragment ? RouteMode.fragment : RouteMode.bridge);
      if (mode != kind) return false;
    }
    if (item.isCdn) return widget.selectedCdn?.hop.id == item.hop.id;
    if (item.isFragment) {
      return widget.selectedFragment?.hop.id == item.hop.id;
    }
    return widget.selectedChain?.hop.id == item.hop.id;
  }

  bool _isActiveItem(ProxyChainItem item) {
    if (widget.activeChainId.isEmpty || widget.activeChainId != item.hop.id) {
      return false;
    }
    if (item.isTor) return widget.activeTor?.torMethod == item.torMethod;
    if (item.isWarp) {
      return item.warpVariant.isEmpty ||
          item.warpVariant == widget.warpRoute?.variant;
    }
    if (item.isVpnGate) {
      return item.relays.isEmpty || item.variant == widget.vpnGateRelay?.id;
    }
    if (item.isCdn) return widget.activeIsCdn;
    if (item.isFragment) return widget.activeIsFragment;
    return !widget.activeIsCdn && !widget.activeIsFragment;
  }

  void _selectAnyItem(ProxyChainItem item) {
    if (item.isCdn) {
      widget.onSelectCdn?.call(item);
    } else if (item.isFragment) {
      widget.onSelectFragment?.call(item);
    } else {
      widget.onSelectChain(item);
    }
  }

  void _toggleSaveAnyItem(ProxyChainItem item) {
    if (item.isCdn) {
      widget.onToggleSaveCdn?.call(item);
    } else if (item.isFragment) {
      widget.onToggleSaveFragment?.call(item);
    } else {
      widget.onToggleSaveChain?.call(item);
    }
  }

  void _refreshMemoizedLists(String q) {
    if (_hasMemoized && !widget.isVisible) {
      return;
    }
    final bool firstBuild = !_hasMemoized;
    final bool queryChanged = firstBuild || q != _memoQuery;
    final bool cdnsChanged =
        firstBuild || !listEquals(_memoCdns, widget.cdnItems);
    final bool savedCdnsChanged =
        firstBuild || !listEquals(_memoSavedCdns, widget.savedCdnItems);
    final bool fragsChanged =
        firstBuild || !listEquals(_memoFrags, widget.fragmentItems);
    final bool savedFragsChanged =
        firstBuild || !listEquals(_memoSavedFrags, widget.savedFragmentItems);
    final bool bridgesChanged =
        firstBuild || !listEquals(_memoBridges, widget.chains);
    final bool savedBridgesChanged =
        firstBuild || !listEquals(_memoSavedBridges, widget.savedChains);

    if (!queryChanged &&
        !cdnsChanged &&
        !savedCdnsChanged &&
        !fragsChanged &&
        !savedFragsChanged &&
        !bridgesChanged &&
        !savedBridgesChanged) {
      return;
    }

    if (queryChanged || cdnsChanged) {
      _cdnList = _dedupe(widget.cdnItems, q);
    }
    if (queryChanged || fragsChanged) {
      _fragList = _dedupe(widget.fragmentItems, q);
    }
    if (queryChanged || bridgesChanged) {
      _bridgeList = _dedupe(widget.chains, q);
    }
    if (queryChanged ||
        cdnsChanged ||
        fragsChanged ||
        bridgesChanged ||
        savedCdnsChanged ||
        savedFragsChanged ||
        savedBridgesChanged) {
      _savedList = _prepareSaved(q);
    }
    if (savedCdnsChanged) {
      _savedCdnIds = widget.savedCdnItems.map((e) => e.hop.id).toSet();
    }
    if (savedFragsChanged) {
      _savedFragIds = widget.savedFragmentItems.map((e) => e.hop.id).toSet();
    }
    if (savedBridgesChanged) {
      _savedBridgeIds = widget.savedChains.map((e) => e.hop.id).toSet();
    }

    _hasMemoized = true;
    _memoQuery = q;
    if (cdnsChanged) _memoCdns = List<ProxyChainItem>.of(widget.cdnItems);
    if (savedCdnsChanged) {
      _memoSavedCdns = List<ProxyChainItem>.of(widget.savedCdnItems);
    }
    if (fragsChanged)
      _memoFrags = List<ProxyChainItem>.of(widget.fragmentItems);
    if (savedFragsChanged) {
      _memoSavedFrags = List<ProxyChainItem>.of(widget.savedFragmentItems);
    }
    if (bridgesChanged) _memoBridges = List<ProxyChainItem>.of(widget.chains);
    if (savedBridgesChanged) {
      _memoSavedBridges = List<ProxyChainItem>.of(widget.savedChains);
    }
  }

  @override
  Widget build(BuildContext context) {
    final q = widget.searchQuery.trim().toLowerCase();
    _refreshMemoizedLists(q);
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;

    final tor = widget.torResult;
    // The routes that start a tunnel of their own.
    final managed = {
      _RouteFilter.warp: widget.warpTests.working,
      _RouteFilter.psiphon: [?widget.psiphonTest.working],
      _RouteFilter.vpnGate: widget.vpnGateTests.working,
      _RouteFilter.tor: [if (tor != null && tor.speedBytesPerSec > 0) tor],
    };
    final found = {
      _RouteFilter.fragment: _fragList,
      _RouteFilter.cdn: _cdnList,
      _RouteFilter.bridge: _bridgeList,
    };
    final working = {
      for (final MapEntry(:key, :value) in found.entries)
        key: [
          for (final item in value)
            if (!item.failed) item,
        ],
      for (final MapEntry(:key, :value) in managed.entries)
        key: [
          for (final item in value)
            if (_matchesQuery(item, q)) item,
        ],
    };
    final int workingCount = working.values.fold(0, (n, l) => n + l.length);
    final counts = {
      _RouteFilter.all: workingCount,
      for (final MapEntry(:key, :value) in working.entries) key: value.length,
    };
    final Set<_RouteFilter> scanned = {
      for (final f in _RouteFilter.values)
        if (_scannedAt(f) > 0 || _scanError(f).isNotEmpty) f,
    };
    final bool anyRunning =
        _anyRunning ||
        widget.onStopTor != null ||
        widget.onStopRouteTest != null;

    final bool showingAll = _filter == _RouteFilter.all;
    bool isSaved(ProxyChainItem c) =>
        _isSavedItem(c, _savedCdnIds, _savedFragIds, _savedBridgeIds);
    final saved = [
      for (final item in _savedList)
        if (showingAll || _filter == _filterOf(item)) item,
    ];
    final routes = [
      for (final item in showingAll
          ? working.values.expand((l) => l)
          : working[_filter]!)
        if (!isSaved(item)) item,
    ];
    final bool byOrderFound = widget.sortMode == ChainSortMode.orderFound;
    mergeSort<ProxyChainItem>(
      routes,
      compare: !byOrderFound
          ? compareBridgesFastest
          : _filter == _RouteFilter.fragment ||
                _filter == _RouteFilter.cdn ||
                _filter == _RouteFilter.bridge
          ? (a, b) => a.index.compareTo(b.index)
          : (a, b) => a.testedAt.compareTo(b.testedAt),
    );

    // The scans do not always find the route in use.
    final inUse = _managedInUse;
    final bool inUseMissing =
        inUse != null &&
        (showingAll || _filter == _activeFilter) &&
        !managed[_activeFilter]!.any(_isActiveItem) &&
        _matchesQuery(inUse, q);

    final List<Widget> sectionEntries = [];
    void addSection(RouteSectionLabel label, List<ProxyChainItem> items) {
      if (items.isEmpty) return;
      sectionEntries.add(label);
      for (final item in items) {
        sectionEntries.add(_row(item, saved: isSaved(item)));
      }
    }

    addSection(const RouteSectionLabel('Current route'), [
      if (inUseMissing) inUse,
    ]);
    addSection(const RouteSectionLabel('Saved'), saved);
    if (routes.isNotEmpty) {
      if (inUseMissing || saved.isNotEmpty) {
        sectionEntries.add(const RouteSectionLabel('Scanned'));
      }
      for (final item in routes) {
        sectionEntries.add(_row(item, saved: isSaved(item)));
      }
    }
    // An empty All page keeps its scan button instead of these rows alone.
    final bool hasRoutes = sectionEntries.isNotEmpty;
    final idle = [
      for (final (item, failed) in _idleRoutes(managed, scanned))
        if (!_isActiveItem(item) &&
            (!showingAll || hasRoutes || _isSelectedItem(item)) &&
            _matchesQuery(item, q))
          (item, failed),
    ];
    addSection(const RouteSectionLabel('Not working'), [
      for (final MapEntry(:key, :value) in found.entries)
        if (showingAll || _filter == key)
          for (final item in value)
            if (item.failed && !isSaved(item)) item,
      if (showingAll || _filter == _RouteFilter.vpnGate)
        for (final item in widget.vpnGateTests.failed)
          if (!_isActiveItem(item) && _matchesQuery(item, q)) item,
      for (final (item, failed) in idle)
        if (failed) item,
    ]);
    addSection(const RouteSectionLabel('Not scanned yet'), [
      for (final (item, failed) in idle)
        if (!failed) item,
    ]);
    final String error = _scanError(_filter);
    if (sectionEntries.isNotEmpty && error.isNotEmpty) {
      sectionEntries.add(_ScanNote(error));
    }

    final _RouteFilter? scanOwner = _activeScanOwner;
    final bool headerOwnsStop = scanOwner == _RouteFilter.all;
    final bool methodOwnsStop = scanOwner != null && scanOwner == _filter;

    final int currentScannedAt = _scannedAt(_filter);
    final List<Widget> entries = [
      if (sectionEntries.isNotEmpty && (!showingAll || currentScannedAt > 0))
        _RoutesActionBar(
          filter: _filter,
          running: anyRunning,
          isOwner: methodOwnsStop,
          hasFound: _hasFoundFor(_filter),
          hasClear: _hasClearFor(_filter, scanned),
          scannedAtListenable: _relativeTimeTick,
          scannedAtBuilder: () =>
              formatScannedRelativeLabel(_scannedAt(_filter)),
          onScan: _scanOf(_filter),
          onStop: _stopOf(_filter),
          onRetest: _retestOf(_filter),
          onClear: _clearOf(_filter),
        ),
      ...sectionEntries,
    ];

    final double scanBtnHeight = Platform.isAndroid ? 40 : 32;
    final double scanBtnArrow = Platform.isAndroid ? 34 : 28;
    final EdgeInsets scanBtnPadding = EdgeInsets.symmetric(
      horizontal: Platform.isAndroid ? 12 : 10,
    );
    // Header floats as glass; the rows start below it and scroll under it.
    final double headerSpace = 8 + _headerHeight + 8;

    return LayoutBuilder(
      builder: (context, constraints) {
        final double maxW = constraints.maxWidth.isFinite
            ? constraints.maxWidth
            : 420.0;
        final double hPad = choriContentSideInset(maxW);
        final double headerSideInset = hPad;

        return Stack(
          children: [
            Positioned.fill(
              child: sectionEntries.isEmpty
                  ? Padding(
                      padding: EdgeInsets.fromLTRB(
                        hPad,
                        headerSpace,
                        hPad,
                        24 + MediaQuery.paddingOf(context).bottom,
                      ),
                      child: _EmptyRoutes(
                        filter: _filter,
                        running: anyRunning,
                        isOwner: scanOwner == _filter,
                        scanned: scanned.contains(_filter),
                        error: error,
                        onScan: _scanOf(_filter),
                        onStop: _stopOf(_filter),
                      ),
                    )
                  : ListView.builder(
                      // The last row still clears the floating tab bar.
                      padding: EdgeInsets.fromLTRB(
                        hPad,
                        headerSpace,
                        hPad,
                        24 + MediaQuery.paddingOf(context).bottom,
                      ),
                      itemCount: entries.length,
                      itemBuilder: (context, i) => entries[i],
                    ),
            ),
            Positioned(
              left: headerSideInset,
              right: headerSideInset,
              top: 8,
              child: Glass(
                key: const ValueKey('routes_header'),
                radius: 22,
                child: MeasureSize(
                  onChange: (size) {
                    if (mounted && size.height != _headerHeight) {
                      setState(() => _headerHeight = size.height);
                    }
                  },
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      Padding(
                        padding: const EdgeInsets.fromLTRB(16, 14, 12, 10),
                        child: Row(
                          children: [
                            Expanded(
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                mainAxisSize: MainAxisSize.min,
                                children: [
                                  Text(
                                    'Routes',
                                    style: textTheme.headlineSmall?.copyWith(
                                      fontSize: 24,
                                      fontWeight: FontWeight.w500,
                                      color: p.ink,
                                    ),
                                  ),
                                  if (widget.directSpeed.speedBytesPerSec >
                                      0) ...[
                                    const SizedBox(height: 2),
                                    Text(
                                      'Direct ${formatBandwidth(widget.directSpeed.speedBytesPerSec)}',
                                      maxLines: 1,
                                      overflow: TextOverflow.ellipsis,
                                      style: choriMono(textTheme.bodySmall)
                                          .copyWith(
                                            color: glassSecondaryInk(context),
                                          ),
                                    ),
                                  ],
                                ],
                              ),
                            ),
                            if (headerOwnsStop)
                              GlassButton(
                                key: const ValueKey('full_scan_stop_button'),
                                label: 'Stop',
                                minHeight: scanBtnHeight,
                                padding: EdgeInsets.symmetric(
                                  horizontal: Platform.isAndroid ? 16 : 14,
                                ),
                                onPressed: _stopOf(_RouteFilter.all),
                              )
                            else
                              GlassSplitButton(
                                buttonKey: const ValueKey('full_scan_button'),
                                menuKey: const ValueKey('routes_more_menu'),
                                icon: Icons.refresh_rounded,
                                label: _RouteFilter.all.scanLabel,
                                onPressed: anyRunning
                                    ? null
                                    : (widget.onStartFullScan ??
                                          widget.onStartScan),
                                menuEnabled: !anyRunning,
                                minHeight: scanBtnHeight,
                                arrowWidth: scanBtnArrow,
                                padding: scanBtnPadding,
                                menuTooltip: 'All route options',
                                menuMinWidth: 220,
                                alignMenuEnd: true,
                                menuItems: [
                                  GlassMenuOption<VoidCallback>(
                                    value: widget.onRetestAll ?? _noop,
                                    icon: Icons.refresh_rounded,
                                    label: 'Re-test all',
                                    enabled:
                                        !anyRunning &&
                                        _hasFoundFor(_RouteFilter.all) &&
                                        widget.onRetestAll != null,
                                  ),
                                  if (_savedList.isNotEmpty &&
                                      widget.onRetestSaved != null)
                                    GlassMenuOption<VoidCallback>(
                                      value: widget.onRetestSaved!,
                                      icon: Icons.bookmark_border_rounded,
                                      label: 'Re-test saved',
                                      enabled: !anyRunning,
                                    ),
                                  GlassMenuOption<VoidCallback>(
                                    value: widget.onTestDirectSpeed ?? _noop,
                                    icon: Icons.speed_rounded,
                                    label: 'Re-test internet speed',
                                    enabled:
                                        !anyRunning &&
                                        widget.onTestDirectSpeed != null,
                                  ),
                                  const GlassMenuGap<VoidCallback>(),
                                  GlassMenuOption<VoidCallback>(
                                    value: widget.onClearAll ?? _noop,
                                    icon: Icons.delete_outline_rounded,
                                    label: 'Clear all',
                                    enabled:
                                        !anyRunning &&
                                        _hasClearFor(
                                          _RouteFilter.all,
                                          scanned,
                                        ) &&
                                        widget.onClearAll != null,
                                    danger: true,
                                  ),
                                ],
                              ),
                          ],
                        ),
                      ),
                      if (anyRunning)
                        Padding(
                          padding: const EdgeInsets.fromLTRB(16, 0, 16, 10),
                          child: _ScanStatusLine(widget: widget),
                        ),
                      Padding(
                        padding: const EdgeInsets.fromLTRB(12, 0, 12, 12),
                        child: _MethodGrid(
                          value: _filter,
                          active: _activeFilter,
                          scanning: {
                            if (widget.fragmentProgress.running)
                              _RouteFilter.fragment,
                            if (widget.cdnProgress.running) _RouteFilter.cdn,
                            if (widget.progress.running) _RouteFilter.bridge,
                            if (widget.warpTests.running) _RouteFilter.warp,
                            if (widget.psiphonTest.running) _RouteFilter.psiphon,
                            if (widget.vpnGateTests.running)
                              _RouteFilter.vpnGate,
                            if (widget.onStopTor != null) _RouteFilter.tor,
                          },
                          scanned: scanned,
                          counts: counts,
                          onChanged: (f) => setState(() => _filter = f),
                        ),
                      ),
                    ],
                  ),
                ),
              ),
            ),
          ],
        );
      },
    );
  }

  _RouteFilter? get _activeFilter {
    if (widget.activeChainId.isEmpty) return null;
    if (widget.activeChainId == ProxyChainItem.warp.hop.id) {
      return _RouteFilter.warp;
    }
    if (widget.activeChainId == ProxyChainItem.psiphon.hop.id) {
      return _RouteFilter.psiphon;
    }
    if (widget.activeChainId == ProxyChainItem.vpnGate.hop.id) {
      return _RouteFilter.vpnGate;
    }
    if (widget.activeTor != null) return _RouteFilter.tor;
    if (widget.activeIsCdn) return _RouteFilter.cdn;
    if (widget.activeIsFragment) return _RouteFilter.fragment;
    return _RouteFilter.bridge;
  }

  static _RouteFilter _filterOf(ProxyChainItem item) => item.isFragment
      ? _RouteFilter.fragment
      : item.isCdn
      ? _RouteFilter.cdn
      : _RouteFilter.bridge;

  /// The route in use, when it is one with a tunnel of its own.
  ProxyChainItem? get _managedInUse => switch (_activeFilter) {
    _RouteFilter.warp => ProxyChainItem.warpRoute(
      widget.warpRoute?.variant ?? '',
    ),
    _RouteFilter.psiphon => ProxyChainItem.psiphon,
    _RouteFilter.vpnGate => ProxyChainItem.vpnGateRoute([
      ?widget.vpnGateRelay,
    ]),
    _RouteFilter.tor => widget.activeTor,
    _ => null,
  };

  /// The known routes that have no working result, and whether they failed.
  /// VPN Gate and Tor have none on their own pages: a scan has to find them.
  List<(ProxyChainItem, bool)> _idleRoutes(
    Map<_RouteFilter, List<ProxyChainItem>> managed,
    Set<_RouteFilter> scanned,
  ) {
    if (_filter == _RouteFilter.warp) {
      final results = widget.warpTests.results;
      return [
        for (final variant in warpVariantNames.keys)
          if ((results[variant]?.speedBytesPerSec ?? 0) == 0)
            (
              ProxyChainItem.warpRoute(variant),
              !(results[variant]?.skipped ?? true),
            ),
      ];
    }
    return [
      for (final (filter, item) in const [
        (_RouteFilter.warp, ProxyChainItem.warp),
        (_RouteFilter.psiphon, ProxyChainItem.psiphon),
        (_RouteFilter.vpnGate, ProxyChainItem.vpnGate),
        (_RouteFilter.tor, ProxyChainItem.tor),
      ])
        if (managed[filter]!.isEmpty &&
            (filter != _RouteFilter.tor || kTorSupported) &&
            (_filter == _RouteFilter.all ||
                _filter == filter && filter == _RouteFilter.psiphon))
          (item, scanned.contains(filter)),
    ];
  }

  bool _isScanning(ProxyChainItem item) {
    if (widget.retestingItem case final one?) {
      return item.hop.id == one.hop.id && item.variant == one.variant;
    }
    return item.isWarp
        ? widget.warpTests.testing.contains(item.warpVariant)
        : item.isPsiphon && widget.psiphonTest.running;
  }

  /// The live server of the route in use, or the one its scan reached.
  RouteServer _serverOf(ProxyChainItem item) {
    if (_isActiveItem(item)) {
      if (item.isWarp) return widget.warpRoute?.server ?? item.server;
      if (item.isPsiphon) return widget.psiphonRoute?.server ?? item.server;
      if (item.isTor) {
        return (widget.activeTor?.torCircuit == null ? item : widget.activeTor!)
            .server;
      }
    }
    return item.server;
  }

  /// What can be done with a route besides connecting to it. Psiphon and Tor
  /// have one route each, which their scan covers. WARP always lists all its
  /// variants.
  List<GlassMenuItem<VoidCallback>> _actionsOf(
    ProxyChainItem item, {
    required bool saved,
  }) {
    final bool managed = item.isTor || item.hasHelper;
    final bool tested = item.isWarp
        ? !(widget.warpTests.results[item.warpVariant]?.skipped ?? true)
        : item.relays.isNotEmpty;
    if (managed && !tested) return const [];
    // The core cannot test these while it connects.
    final bool connecting = item.hasHelper && widget.onTestWarp == null;
    final bool busy =
        _anyRunning ||
        widget.onStopTor != null ||
        widget.onStopRouteTest != null;
    return [
      if (widget.onRetestItem case final retest?)
        GlassMenuOption(
          value: () => retest(item),
          icon: Icons.refresh_rounded,
          label: 'Re-test',
          enabled: !busy && !connecting,
        ),
      if (!managed) ...[
        GlassMenuOption(
          value: () => _toggleSaveAnyItem(item),
          icon: saved
              ? Icons.bookmark_remove_outlined
              : Icons.bookmark_add_outlined,
          label: saved ? 'Unsave' : 'Save',
          danger: saved,
        ),
        if (widget.onShareItem case final share?)
          GlassMenuOption(
            value: () => share(item),
            icon: Icons.qr_code_2_rounded,
            label: 'Share',
          ),
      ],
      if (widget.onRemoveItem case final remove? when !item.isWarp) ...[
        const GlassMenuGap(),
        GlassMenuOption(
          value: () => remove(item),
          icon: Icons.delete_outline_rounded,
          label: 'Remove',
          enabled: !busy,
          danger: true,
        ),
      ],
    ];
  }

  Widget _row(ProxyChainItem item, {required bool saved}) {
    final bool active = _isActiveItem(item);
    return _RouteRow(
      key: ValueKey(
        [
          'route_row',
          item.hop.id,
          if (item.variant.isNotEmpty) item.variant,
        ].join('_'),
      ),
      item: item,
      server: _serverOf(item),
      scanning: _isScanning(item),
      active: active,
      selected: _isSelectedItem(item),
      actions: _actionsOf(item, saved: saved),
      onTap: () => _selectAnyItem(item),
      onCircuit: item.isTor && (active || item.speedBytesPerSec > 0)
          ? () => showDialog<void>(
              context: context,
              builder: (_) => TorCircuitDialog(
                snapshot:
                    (active ? widget.activeTor?.torCircuit : null) ??
                    item.torCircuit,
                destination: widget.torDestination,
                load: active ? widget.loadTorCircuits : null,
              ),
            )
          : null,
    );
  }

  _RouteFilter? get _activeScanOwner {
    if (widget.isFullScanning ||
        widget.isRetestingAll ||
        widget.directSpeed.running ||
        (widget.savedProgress.running && widget.retestingItem == null)) {
      return _RouteFilter.all;
    }
    if (widget.retestingItem case final item?) {
      if (item.isWarp) return _RouteFilter.warp;
      if (item.isVpnGate) return _RouteFilter.vpnGate;
      if (item.isPsiphon) return _RouteFilter.psiphon;
      if (item.isTor) return _RouteFilter.tor;
      return _RouteFilter.all;
    }
    final running = [
      if (widget.onStopTor != null) _RouteFilter.tor,
      if (widget.warpTests.running) _RouteFilter.warp,
      if (widget.psiphonTest.running) _RouteFilter.psiphon,
      if (widget.vpnGateTests.running) _RouteFilter.vpnGate,
      if (widget.fragmentProgress.running) _RouteFilter.fragment,
      if (widget.cdnProgress.running) _RouteFilter.cdn,
      if (widget.progress.running) _RouteFilter.bridge,
    ];
    if (running.isEmpty) return null;
    if (running.length > 1) return _RouteFilter.all;
    return running.first;
  }

  VoidCallback? _stopOf(_RouteFilter filter) => switch (filter) {
    _RouteFilter.all => widget.onStopTor ?? widget.onStopRouteTest ?? _stopAll,
    _RouteFilter.fragment => widget.onStopFragmentScan ?? _stopAll,
    _RouteFilter.cdn => widget.onStopCdnScan ?? _stopAll,
    _RouteFilter.bridge => widget.onStopScan ?? _stopAll,
    _RouteFilter.warp ||
    _RouteFilter.psiphon ||
    _RouteFilter.vpnGate => widget.onStopRouteTest ?? _stopAll,
    _RouteFilter.tor => widget.onStopTor ?? _stopAll,
  };

  bool get _anyRunning =>
      widget.progress.running ||
      widget.cdnProgress.running ||
      widget.fragmentProgress.running ||
      widget.savedProgress.running ||
      widget.directSpeed.running ||
      widget.isFullScanning ||
      widget.isRetestingAll;

  void _stopAll() {
    widget.onStopDirectSpeed?.call();
    widget.onStopCdnScan?.call();
    widget.onStopFragmentScan?.call();
    widget.onStopSavedRetest?.call();
    widget.onStopScan?.call();
  }
}

enum _RouteFilter {
  all('All', RouteMode.auto),
  fragment('Fragment', RouteMode.fragment),
  cdn('CDN', RouteMode.cdn),
  bridge('Bridge', RouteMode.bridge),
  warp('WARP', RouteMode.warp),
  psiphon('Psiphon', RouteMode.psiphon),
  vpnGate('VPN Gate', RouteMode.vpnGate),
  tor('Tor', RouteMode.tor);

  const _RouteFilter(this.label, this.mode);

  final String label;
  final RouteMode mode;

  String get scanLabel => switch (this) {
    all => 'Scan all',
    bridge => 'Scan Bridges',
    _ => 'Scan $label',
  };
}

String _groupDigits(int n) {
  final s = n.abs().toString();
  final b = StringBuffer();
  for (int i = 0; i < s.length; i++) {
    if (i > 0 && (s.length - i) % 3 == 0) b.write(',');
    b.write(s[i]);
  }
  return n < 0 ? '-$b' : b.toString();
}

/// Every connection method at once: its name and how many routes it has.
class _MethodGrid extends StatelessWidget {
  const _MethodGrid({
    required this.value,
    required this.active,
    required this.scanning,
    required this.scanned,
    required this.counts,
    required this.onChanged,
  });

  final _RouteFilter value;
  final _RouteFilter? active;
  final Set<_RouteFilter> scanning;
  final Set<_RouteFilter> scanned;
  final Map<_RouteFilter, int> counts;
  final ValueChanged<_RouteFilter> onChanged;

  static const double _gap = 4;

  /// Fingers need more room than a mouse.
  static final double _tileHeight = Platform.isAndroid ? 44 : 32;

  /// Read out by screen readers. The tile itself stays on one line.
  String _status(_RouteFilter f) {
    if (f == active) return 'In use';
    if (scanning.contains(f)) return 'Scanning';
    final int count = counts[f] ?? 0;
    if (count > 0) return count == 1 ? '1 route' : '$count routes';
    return scanned.contains(f) ? 'Not working' : 'Not scanned';
  }

  @override
  Widget build(BuildContext context) {
    final values = [
      for (final f in _RouteFilter.values)
        if (f != _RouteFilter.tor || kTorSupported) f,
    ];
    return LayoutBuilder(
      builder: (context, constraints) {
        final int columns = constraints.maxWidth / values.length >= 96
            ? values.length
            : (values.length + 1) ~/ 2;
        return GlassChannel(
          radius: 14,
          padding: const EdgeInsets.all(_gap),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              for (int start = 0; start < values.length; start += columns) ...[
                if (start > 0) const SizedBox(height: _gap),
                IntrinsicHeight(
                  child: Row(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      for (int i = start; i < start + columns; i++) ...[
                        if (i > start) const SizedBox(width: _gap),
                        Expanded(
                          child: i < values.length
                              ? _tile(context, values[i])
                              : const SizedBox.shrink(),
                        ),
                      ],
                    ],
                  ),
                ),
              ],
            ],
          ),
        );
      },
    );
  }

  Widget _tile(BuildContext context, _RouteFilter f) {
    final p = ChoriTheme.paletteOf(context);
    final ink2 = glassSecondaryInk(context);
    final small = Theme.of(context).textTheme.bodySmall;
    final bool selected = f == value;
    final int count = counts[f] ?? 0;
    final radius = BorderRadius.circular(10);
    return Semantics(
      key: ValueKey('route_filter_${f.name}'),
      button: true,
      selected: selected,
      label: '${f.label}, ${_status(f)}',
      excludeSemantics: true,
      child: Material(
        type: MaterialType.transparency,
        child: Stack(
          fit: StackFit.passthrough,
          children: [
            if (selected) const Positioned.fill(child: GlassLens(radius: 10)),
            InkWell(
              onTap: () => onChanged(f),
              borderRadius: radius,
              mouseCursor: SystemMouseCursors.click,
              hoverColor: p.ink.withValues(alpha: 0.05),
              focusColor: p.ink.withValues(alpha: 0.14),
              child: Container(
                constraints: BoxConstraints(minHeight: _tileHeight),
                padding: const EdgeInsets.symmetric(horizontal: 2, vertical: 4),
                alignment: Alignment.center,
                child: FittedBox(
                  fit: BoxFit.scaleDown,
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      if (f == active) ...[
                        Container(
                          width: 6,
                          height: 6,
                          decoration: BoxDecoration(
                            shape: BoxShape.circle,
                            // Plain success is only 4:1 on the light tray.
                            color: Color.lerp(p.success, p.ink, 0.2),
                          ),
                        ),
                        const SizedBox(width: 4),
                      ],
                      if (count > 0) ...[
                        Text(
                          '$count',
                          style: small?.copyWith(fontSize: 12, color: ink2),
                        ),
                        const SizedBox(width: 4),
                      ],
                      Text(
                        f.label,
                        style: small?.copyWith(
                          fontSize: 12,
                          color: p.ink,
                          fontWeight: selected
                              ? FontWeight.w600
                              : FontWeight.w500,
                        ),
                      ),
                    ],
                  ),
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _ScanStatusLine extends StatelessWidget {
  const _ScanStatusLine({required this.widget});

  final ChainListPanel widget;

  @override
  Widget build(BuildContext context) {
    final w = widget;
    final String what;
    final ScanProgress fallback;
    final ValueListenable<ScanProgress>? listenable;
    if (w.retestingItem case final one?) {
      what = 'Re-testing ${one.label}';
      fallback = const ScanProgress();
      listenable = null;
    } else if (w.onStopTor != null) {
      what = w.torProgress?.label ?? 'Scanning Tor';
      fallback = const ScanProgress();
      listenable = null;
    } else if (w.psiphonTest.stage case final String stage) {
      what = stage.isEmpty ? 'Scanning Psiphon' : stage;
      fallback = const ScanProgress();
      listenable = null;
    } else if (w.vpnGateTests.running) {
      final tests = w.vpnGateTests;
      what = tests.stage.isEmpty ? 'Scanning VPN Gate' : tests.stage;
      fallback = ScanProgress(
        running: true,
        totalUnique: tests.total,
        pingChecked: tests.checked,
      );
      listenable = null;
    } else if (w.onStopRouteTest != null) {
      final names = [
        for (final MapEntry(:key, :value) in warpVariantNames.entries)
          if (w.warpTests.testing.contains(key)) value,
      ];
      what = names.isEmpty ? 'Scanning WARP' : 'Scanning ${names.join(', ')}';
      fallback = const ScanProgress();
      listenable = null;
    } else if (w.directSpeed.running) {
      what = 'Testing your internet speed';
      fallback = const ScanProgress();
      listenable = null;
    } else if (w.cdnProgress.running) {
      what = 'Scanning CDN';
      fallback = w.cdnProgress;
      listenable = w.cdnProgressListenable;
    } else if (w.fragmentProgress.running) {
      what = 'Scanning Fragment';
      fallback = w.fragmentProgress;
      listenable = w.fragmentProgressListenable;
    } else if (w.savedProgress.running) {
      what = 'Re-testing saved';
      fallback = w.savedProgress;
      listenable = w.savedProgressListenable;
    } else if (w.progress.running) {
      what = 'Scanning bridges';
      fallback = w.progress;
      listenable = w.progressListenable;
    } else {
      what = w.isRetestingAll ? 'Re-testing' : 'Scanning';
      fallback = const ScanProgress();
      listenable = null;
    }

    final bool isBridgeScan =
        !w.directSpeed.running &&
        !w.cdnProgress.running &&
        !w.fragmentProgress.running &&
        !w.savedProgress.running &&
        w.progress.running;

    String statusLabel(ScanProgress sp) {
      if (!isBridgeScan || !sp.pastTcpPrefilter) return what;
      if (sp.phase == 'real_ping' && sp.tcpAlive > 0) {
        return 'Testing bridges';
      }
      if (sp.phase == 'chain_test' && sp.pingHealthy > 0) {
        return 'Testing chains';
      }
      if (sp.phase == 'speed_test' && sp.chainHealthy > 0) {
        return 'Speedtesting bridges';
      }
      return what;
    }

    Widget line(ScanProgress sp) {
      final p = ChoriTheme.paletteOf(context);
      final int done = sp.testedCount;
      final int total = sp.testedTotal;
      final double? fraction = total > 0
          ? (done / total).clamp(0.0, 1.0)
          : null;
      final String count = total > 0
          ? ' · ${_groupDigits(done)} of ${_groupDigits(total)}'
          : '';
      return Column(
        key: const ValueKey('routes_scan_status'),
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            '${statusLabel(sp)}$count',
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: choriMono(Theme.of(context).textTheme.bodySmall)
                .copyWith(color: p.mutedInk),
          ),
          const SizedBox(height: 6),
          ClipRRect(
            borderRadius: BorderRadius.circular(2),
            child: LinearProgressIndicator(value: fraction, minHeight: 3),
          ),
        ],
      );
    }

    if (listenable == null) return line(fallback);
    return ValueListenableBuilder<ScanProgress>(
      valueListenable: listenable,
      builder: (context, sp, _) => line(sp),
    );
  }
}

/// A route on any page: its name, then the server it goes through, and its speed.
class _RouteRow extends StatelessWidget {
  const _RouteRow({
    super.key,
    required this.item,
    required this.server,
    required this.scanning,
    required this.active,
    required this.selected,
    required this.actions,
    required this.onTap,
    this.onCircuit,
  });

  final ProxyChainItem item;
  final RouteServer server;
  final bool scanning;
  final bool active;
  final bool selected;

  /// The menu of the row, which has none without them.
  final List<GlassMenuItem<VoidCallback>> actions;
  final VoidCallback onTap;
  final VoidCallback? onCircuit;

  Widget? _action(BuildContext context) {
    final color = ChoriTheme.paletteOf(context).subtleInk;
    if (onCircuit != null) {
      return IconButton(
        key: const ValueKey('tor_circuit_button'),
        tooltip: 'Show Tor circuit',
        onPressed: onCircuit,
        padding: EdgeInsets.zero,
        iconSize: 18,
        color: color,
        icon: const Icon(Icons.account_tree_outlined),
      );
    }
    if (actions.isEmpty) return null;
    return _DotsMenu(
      key: ValueKey(
        [
          'route_menu',
          item.hop.id,
          if (item.variant.isNotEmpty) item.variant,
        ].join('_'),
      ),
      tooltip: 'Options for ${item.label}',
      color: color,
      minWidth: 160,
      items: actions,
    );
  }

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;
    final mono = choriMono(textTheme.bodySmall).copyWith(fontSize: 13);
    final String speed = scanning
        ? 'Scanning'
        : item.speedBytesPerSec > 0
        ? formatBandwidth(item.speedBytesPerSec)
        : '—';
    final String detail = server.text;

    return Semantics(
      selected: selected,
      child: Material(
        color: selected ? p.recessed : Colors.transparent,
        borderRadius: BorderRadius.circular(10),
        child: InkWell(
          borderRadius: BorderRadius.circular(10),
          mouseCursor: SystemMouseCursors.click,
          onTap: onTap,
          child: Container(
            constraints: const BoxConstraints(minHeight: 56),
            padding: const EdgeInsets.fromLTRB(12, 5, 4, 5),
            decoration: BoxDecoration(
              border: selected
                  ? null
                  : Border(bottom: BorderSide(color: p.border)),
            ),
            child: Row(
              children: [
                Container(
                  width: 8,
                  height: 8,
                  decoration: BoxDecoration(
                    color: active ? p.success : Colors.transparent,
                    shape: BoxShape.circle,
                  ),
                ),
                const SizedBox(width: 12),
                Expanded(
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text.rich(
                        TextSpan(
                          children: [
                            TextSpan(text: item.label),
                            if (active)
                              TextSpan(
                                text: '  In use',
                                style: textTheme.bodySmall?.copyWith(
                                  color: p.success,
                                  fontWeight: FontWeight.w400,
                                ),
                              ),
                          ],
                        ),
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: textTheme.bodyMedium?.copyWith(
                          color: p.ink,
                          fontWeight: FontWeight.w500,
                        ),
                      ),
                      if (detail.isNotEmpty) ...[
                        const SizedBox(height: 2),
                        FlagText(
                          detail,
                          country: server.country,
                          cloudflare: server.cloudflare,
                          path: server.path,
                          style: textTheme.bodySmall?.copyWith(
                            fontSize: 12,
                            color: p.mutedInk,
                          ),
                        ),
                      ],
                    ],
                  ),
                ),
                const SizedBox(width: 8),
                // One right edge for the speeds, whatever a row can do.
                ConstrainedBox(
                  constraints: const BoxConstraints(minWidth: 72),
                  child: Text(
                    speed,
                    textAlign: TextAlign.right,
                    style: mono.copyWith(color: p.ink),
                  ),
                ),
                SizedBox(width: 40, height: 44, child: _action(context)),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// Why the last scan stopped, under the routes that are already there.
class _ScanNote extends StatelessWidget {
  const _ScanNote(this.text);

  final String text;

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.fromLTRB(8, 12, 8, 4),
    child: Semantics(
      liveRegion: true,
      child: Text(
        text,
        key: const ValueKey('route_scan_note'),
        style: Theme.of(context).textTheme.bodySmall?.copyWith(
          fontSize: 13,
          color: ChoriTheme.paletteOf(context).mutedInk,
        ),
      ),
    ),
  );
}

/// A page without any routes: why, and the button that scans for them.
class _EmptyRoutes extends StatelessWidget {
  const _EmptyRoutes({
    required this.filter,
    required this.running,
    required this.isOwner,
    required this.scanned,
    required this.error,
    required this.onScan,
    required this.onStop,
  });

  final _RouteFilter filter;
  final bool running;
  final bool isOwner;
  final bool scanned;
  final String error;
  final VoidCallback? onScan;
  final VoidCallback? onStop;

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final String what = filter == _RouteFilter.all
        ? 'routes'
        : '${filter.label} routes';
    return Center(
      child: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Text(
              running
                  ? 'Looking for $what'
                  : error.isNotEmpty
                  ? error
                  : scanned
                  ? 'No $what worked on this network'
                  : 'No $what yet',
              textAlign: TextAlign.center,
              style: Theme.of(context).textTheme.titleMedium
                  ?.copyWith(color: p.ink),
            ),
            if (isOwner && filter != _RouteFilter.all) ...[
              const SizedBox(height: 16),
              GlassButton(
                key: ValueKey('empty_stop_${filter.name}'),
                label: 'Stop',
                minHeight: Platform.isAndroid ? 40 : 32,
                padding: EdgeInsets.symmetric(
                  horizontal: Platform.isAndroid ? 16 : 14,
                ),
                onPressed: onStop,
              ),
            ] else if (!running && onScan != null) ...[
              const SizedBox(height: 16),
              GlassButton(
                key: ValueKey('empty_scan_${filter.name}'),
                icon: Icons.refresh_rounded,
                label: filter.scanLabel,
                padding: const EdgeInsets.symmetric(horizontal: 20),
                onPressed: onScan,
              ),
            ],
          ],
        ),
      ),
    );
  }
}

/// Row under the Routes header: shows the selected method's split scan button
/// on the left (omitted on All, which already has Scan all in the header) and
/// the relative scanned timestamp on the right.
class _RoutesActionBar extends StatelessWidget {
  const _RoutesActionBar({
    required this.filter,
    required this.running,
    required this.isOwner,
    required this.hasFound,
    required this.hasClear,
    required this.scannedAtListenable,
    required this.scannedAtBuilder,
    this.onScan,
    this.onStop,
    this.onRetest,
    this.onClear,
  });

  final _RouteFilter filter;
  final bool running;
  final bool isOwner;
  final bool hasFound;
  final bool hasClear;
  final ValueListenable<int> scannedAtListenable;
  final String? Function() scannedAtBuilder;
  final VoidCallback? onScan;
  final VoidCallback? onStop;
  final VoidCallback? onRetest;
  final VoidCallback? onClear;

  static void _noop() {}

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final style = Theme.of(context).textTheme.bodySmall
        ?.copyWith(fontSize: 13, color: p.subtleInk);

    final trailing = ValueListenableBuilder<int>(
      valueListenable: scannedAtListenable,
      builder: (context, _, _) {
        final text = scannedAtBuilder();
        if (text == null || text.isEmpty) return const SizedBox.shrink();
        return Text(
          text,
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
          style: style,
        );
      },
    );

    if (filter == _RouteFilter.all) {
      return Padding(
        padding: const EdgeInsets.fromLTRB(8, 12, 8, 4),
        child: Align(alignment: Alignment.centerRight, child: trailing),
      );
    }

    final double btnHeight = Platform.isAndroid ? 40 : 32;
    return Padding(
      padding: const EdgeInsets.fromLTRB(0, 10, 8, 6),
      child: Row(
        children: [
          if (isOwner)
            GlassButton(
              key: ValueKey('method_scan_stop_${filter.name}'),
              label: 'Stop',
              minHeight: btnHeight,
              padding: EdgeInsets.symmetric(
                horizontal: Platform.isAndroid ? 16 : 14,
              ),
              onPressed: onStop,
            )
          else
            GlassSplitButton(
              buttonKey: ValueKey('method_scan_button_${filter.name}'),
              menuKey: ValueKey('method_scan_menu_${filter.name}'),
              icon: Icons.refresh_rounded,
              label: filter.scanLabel,
              minHeight: btnHeight,
              arrowWidth: Platform.isAndroid ? 34 : 28,
              padding: EdgeInsets.symmetric(
                horizontal: Platform.isAndroid ? 12 : 10,
              ),
              menuTooltip: 'Options for ${filter.label}',
              menuMinWidth: 160,
              onPressed: running ? null : onScan,
              menuEnabled: !running,
              menuItems: [
                GlassMenuOption<VoidCallback>(
                  value: onRetest ?? _noop,
                  icon: Icons.refresh_rounded,
                  label: 'Re-test',
                  enabled: !running && hasFound && onRetest != null,
                ),
                const GlassMenuGap<VoidCallback>(),
                GlassMenuOption<VoidCallback>(
                  value: onClear ?? _noop,
                  icon: Icons.delete_outline_rounded,
                  label: 'Clear',
                  enabled: !running && hasClear && onClear != null,
                  danger: true,
                ),
              ],
            ),
          const SizedBox(width: 12),
          Expanded(
            child: Align(alignment: Alignment.centerRight, child: trailing),
          ),
        ],
      ),
    );
  }
}

/// A button with three dots that opens a menu of actions.
class _DotsMenu extends StatelessWidget {
  const _DotsMenu({
    super.key,
    required this.tooltip,
    required this.color,
    required this.minWidth,
    required this.items,
  });

  final String tooltip;
  final Color color;
  final double minWidth;
  final List<GlassMenuItem<VoidCallback>> items;

  @override
  Widget build(BuildContext context) {
    final double width = MediaQuery.sizeOf(context).width;
    return PopupMenuButton<VoidCallback>(
      tooltip: tooltip,
      padding: EdgeInsets.zero,
      icon: Icon(Icons.more_horiz_rounded, color: color),
      constraints: BoxConstraints(
        minWidth: math.min(minWidth, width - 32),
        maxWidth: math.min(280.0, width - 24),
      ),
      color: Colors.transparent,
      surfaceTintColor: Colors.transparent,
      shadowColor: Colors.transparent,
      elevation: 0,
      menuPadding: EdgeInsets.zero,
      shape: kGlassMenuShape,
      onSelected: (action) => action(),
      itemBuilder: (_) => [GlassMenu<VoidCallback>(items: items)],
    );
  }
}
