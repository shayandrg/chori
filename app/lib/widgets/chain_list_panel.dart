import 'dart:async';
import 'dart:io' show Platform;
import 'dart:math' as math;

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';

import '../models/models.dart';
import '../theme/app_theme.dart';
import 'glass.dart';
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
    required this.onStartScan,
    this.onStartCdnScan,
    this.onStartFragmentScan,
    this.onStartFullScan,
    this.onScanTor,
    this.onStopTor,
    this.onTestWarp,
    this.onTestPsiphon,
    this.onStopRouteTest,
    this.warpTests = const WarpTests(),
    this.psiphonTest = const PsiphonTest(),
    this.warpRoute,
    this.psiphonRoute,
    this.selectedWarpVariant = '',
    this.torProgress,
    this.torResult,
    this.activeTorMethod = '',
    this.loadTorCircuits,
    this.torDestination = 'Poland 4',
    this.onClearTor,
    this.torError = '',
    this.onRetestCdn,
    this.onRetestFragment,
    this.onRetestBridges,
    this.onRetestSaved,
    this.onRetestAll,
    this.onClearCdn,
    this.onClearFragment,
    this.onClearBridges,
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
  final VoidCallback onStartScan;
  final VoidCallback? onStartCdnScan;
  final VoidCallback? onStartFragmentScan;
  final VoidCallback? onStartFullScan;
  final VoidCallback? onScanTor;
  final VoidCallback? onStopTor;
  final VoidCallback? onTestWarp;

  final VoidCallback? onTestPsiphon;

  /// Set while a WARP or Psiphon test runs.
  final VoidCallback? onStopRouteTest;
  final WarpTests warpTests;
  final PsiphonTest psiphonTest;

  /// How the connected WARP runs. Null on any other route.
  final WarpRoute? warpRoute;

  /// The Psiphon server in use, while connected through one.
  final PsiphonRoute? psiphonRoute;

  /// The WARP variant Connect uses. Empty lets the core pick.
  final String selectedWarpVariant;
  final TorScanProgress? torProgress;
  final ProxyChainItem? torResult;
  final String activeTorMethod;
  final Future<List<TorCircuit>> Function()? loadTorCircuits;
  final String torDestination;
  final VoidCallback? onClearTor;
  final String torError;
  final VoidCallback? onRetestCdn;
  final VoidCallback? onRetestFragment;
  final VoidCallback? onRetestBridges;
  final VoidCallback? onRetestSaved;
  final VoidCallback? onRetestAll;
  final VoidCallback? onClearCdn;
  final VoidCallback? onClearFragment;
  final VoidCallback? onClearBridges;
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
  ChainSortMode? _memoSortMode;
  List<ProxyChainItem> _memoCdns = const [];
  List<ProxyChainItem> _memoSavedCdns = const [];
  List<ProxyChainItem> _memoFrags = const [];
  List<ProxyChainItem> _memoSavedFrags = const [];
  List<ProxyChainItem> _memoBridges = const [];
  List<ProxyChainItem> _memoSavedBridges = const [];

  List<ProxyChainItem> _cdnList = const [];
  List<ProxyChainItem> _fragList = const [];
  List<ProxyChainItem> _bridgeFastest = const [];
  List<ProxyChainItem> _bridgeSorted = const [];
  List<ProxyChainItem> _savedList = const [];
  Set<String> _savedCdnIds = const {};
  Set<String> _savedFragIds = const {};
  Set<String> _savedBridgeIds = const {};

  bool get _hasAnyScanTimestamp =>
      widget.torResult != null ||
      widget.warpTests.testedAt > 0 ||
      widget.psiphonTest.testedAt > 0 ||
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
    RouteMode.tor => Platform.isWindows ? _RouteFilter.tor : _RouteFilter.all,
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

  String? _scannedLabelFor(_RouteFilter filter) {
    return switch (filter) {
      _RouteFilter.warp => formatScannedRelativeLabel(
        widget.warpTests.testedAt,
      )?.replaceFirst('Scanned', 'Tested'),
      _RouteFilter.psiphon => formatScannedRelativeLabel(
        widget.psiphonTest.testedAt,
      )?.replaceFirst('Scanned', 'Tested'),
      _RouteFilter.tor => formatScannedRelativeLabel(widget.torResult?.testedAt ?? 0),
      _RouteFilter.fragment => formatScannedRelativeLabel(
        widget.fragmentScannedAt,
        widget.fragmentItems,
      ),
      _RouteFilter.cdn => formatScannedRelativeLabel(
        widget.cdnScannedAt,
        widget.cdnItems,
      ),
      _RouteFilter.bridge => formatScannedRelativeLabel(
        widget.bridgeScannedAt,
        widget.chains,
      ),
      _RouteFilter.all => formatScannedRelativeLabel(math.max(widget.allScannedAt, widget.torResult?.testedAt ?? 0), [
        ...widget.cdnItems,
        ...widget.fragmentItems,
        ...widget.chains,
      ]),
    };
  }

  bool _matchesQuery(ProxyChainItem c, String q) {
    if (q.isEmpty) return true;
    return c.label.toLowerCase().contains(q) ||
        c.hop.address.toLowerCase().contains(q) ||
        c.hop.protocol.toLowerCase().contains(q) ||
        c.hop.transportLabel.toLowerCase().contains(q);
  }

  List<ProxyChainItem> _dedupeAndSort(
    List<ProxyChainItem> raw,
    String q, {
    required bool useSortMode,
  }) {
    final Set<String> seen = {};
    final List<ProxyChainItem> out = [];
    for (final c in raw) {
      if (seen.add(c.hop.id) && _matchesQuery(c, q)) {
        out.add(c);
      }
    }
    if (!useSortMode || widget.sortMode == ChainSortMode.fastest) {
      out.sort(compareBridgesFastest);
    } else {
      out.sort((a, b) => a.index.compareTo(b.index));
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
    if (item.isTor) return widget.activeTorMethod == item.torMethod;
    if (item.isWarp) {
      return item.warpVariant.isEmpty ||
          item.warpVariant == widget.warpRoute?.variant;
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
    final bool sortChanged = firstBuild || widget.sortMode != _memoSortMode;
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
        !sortChanged &&
        !cdnsChanged &&
        !savedCdnsChanged &&
        !fragsChanged &&
        !savedFragsChanged &&
        !bridgesChanged &&
        !savedBridgesChanged) {
      return;
    }

    if (queryChanged || cdnsChanged) {
      _cdnList = _dedupeAndSort(widget.cdnItems, q, useSortMode: false);
    }
    if (queryChanged || fragsChanged) {
      _fragList = _dedupeAndSort(widget.fragmentItems, q, useSortMode: false);
    }
    if (queryChanged || bridgesChanged) {
      _bridgeFastest = _dedupeAndSort(widget.chains, q, useSortMode: false);
    }
    if (queryChanged || bridgesChanged || sortChanged) {
      _bridgeSorted = _dedupeAndSort(widget.chains, q, useSortMode: true);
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
    _memoSortMode = widget.sortMode;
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

    final bridges = widget.sortMode == ChainSortMode.fastest
        ? _bridgeFastest
        : _bridgeSorted;
    final tor = widget.torResult;
    final torItems = <ProxyChainItem>[
      if (tor != null && tor.speedBytesPerSec > 0 && _matchesQuery(tor, q)) tor,
    ];
    final warpWorking = widget.warpTests.working;
    final warpItems = [
      for (final item in warpWorking)
        if (_matchesQuery(item, q)) item,
    ];
    final psiphonWorking = widget.psiphonTest.working;
    final psiphonItems = [
      if (psiphonWorking != null && _matchesQuery(psiphonWorking, q))
        psiphonWorking,
    ];
    final List<ProxyChainItem> scanned = switch (_filter) {
      _RouteFilter.all => [
        ..._cdnList,
        ..._fragList,
        ..._bridgeFastest,
        ...warpItems,
        ...psiphonItems,
        ...torItems,
      ]..sort(compareBridgesFastest),
      _RouteFilter.fragment => _fragList,
      _RouteFilter.cdn => _cdnList,
      _RouteFilter.bridge => bridges,
      _RouteFilter.warp || _RouteFilter.psiphon => const [],
      _RouteFilter.tor => torItems,
    };
    bool inFilter(ProxyChainItem c) => switch (_filter) {
      _RouteFilter.all => true,
      _RouteFilter.warp || _RouteFilter.psiphon || _RouteFilter.tor => false,
      _RouteFilter.fragment => c.isFragment,
      _RouteFilter.cdn => c.isCdn,
      _RouteFilter.bridge => !c.isCdn && !c.isFragment,
    };
    bool isSaved(ProxyChainItem c) =>
        _isSavedItem(c, _savedCdnIds, _savedFragIds, _savedBridgeIds);

    final pinned = _savedList.where(inFilter).toList();
    final rest = scanned.where((c) => !isSaved(c)).toList();
    final int workingCount =
        _cdnList.length +
        _fragList.length +
        _bridgeFastest.length +
        warpItems.length +
        psiphonItems.length +
        torItems.length;
    final bool anyRunning = 
        _anyRunning ||
        widget.onStopTor != null ||
        widget.onStopRouteTest != null;

    final showingTor = _filter == _RouteFilter.tor;
    final showingWarp = _filter == _RouteFilter.warp;
    final showingPsiphon = _filter == _RouteFilter.psiphon;
    final List<Widget> entries = [];
    void addSection(RouteSectionLabel label, List<ProxyChainItem> items) {
      if (items.isEmpty) return;
      entries.add(label);
      for (final item in items) {
        entries.add(
          _RouteRow(
            key: ValueKey('route_row_${item.hop.id}'),
            item: item,
            active: _isActiveItem(item),
            selected: _isSelectedItem(item),
            saved: isSaved(item),
            onTap: () => _selectAnyItem(item),
            onCircuit: item.isTor
                ? () => showDialog<void>(
                    context: context,
                    builder: (_) => TorCircuitDialog(
                      snapshot: item.torCircuits,
                      destination: widget.torDestination,
                      load: _isActiveItem(item) ? widget.loadTorCircuits : null,
                    ),
                  )
                : null,
            onTogglePin: () => _toggleSaveAnyItem(item),
            onShare: !item.isTor && !item.hasHelper && widget.onShareItem != null
                ? () => widget.onShareItem!(item)
                : null,
          ),
        );
      }
    }

    final int? throttledBest =
        _filter == _RouteFilter.fragment && !widget.fragmentProgress.running
        ? throttledFragmentBestSpeed(
            _fragList,
            widget.directSpeed.speedBytesPerSec,
          )
        : null;
    if (throttledBest != null) {
      entries.add(
        _FragmentThrottleNotice(
          key: const ValueKey('fragment_throttle_notice'),
          bestBytesPerSec: throttledBest,
          directBytesPerSec: widget.directSpeed.speedBytesPerSec,
        ),
      );
    }

    addSection(const RouteSectionLabel('Pinned'), pinned);
    final bool byOrderFound =
        _filter == _RouteFilter.bridge &&
        widget.sortMode == ChainSortMode.orderFound;
    addSection(
      RouteSectionLabel(
        byOrderFound ? 'In order found' : 'Fastest',
        toggleKey: const ValueKey('bridge_sort_toggle'),
        onTap: _filter == _RouteFilter.bridge
            ? () => widget.onSortChanged(
                byOrderFound ? ChainSortMode.fastest : ChainSortMode.orderFound,
              )
            : null,
        trailingListenable: _relativeTimeTick,
        trailingBuilder: () => _scannedLabelFor(_filter),
      ),
      rest,
    );
    // WARP or Psiphon in use has a row even when it was never tested. An empty
    // All list keeps its scan button instead of these rows alone.
    final bool hasRoutes = entries.isNotEmpty;
    bool rowMissing(ProxyChainItem item, Iterable<ProxyChainItem> working) =>
        _matchesQuery(item, q) &&
        (_isActiveItem(item)
            ? !working.any(_isActiveItem)
            : working.isEmpty && (hasRoutes || _isSelectedItem(item)));
    if (_filter == _RouteFilter.all) {
      addSection(const RouteSectionLabel('Not tested yet'), [
        if (rowMissing(ProxyChainItem.warp, warpWorking)) ProxyChainItem.warp,
        if (rowMissing(ProxyChainItem.psiphon, [?psiphonWorking]))
          ProxyChainItem.psiphon,
      ]);
    }
    if (showingWarp) entries.addAll(_warpEntries(q));
    if (showingPsiphon && _matchesQuery(ProxyChainItem.psiphon, q)) {
      entries.addAll(_psiphonEntries());
    }

    final ButtonStyle buttonStyle = glassButtonStyle(context);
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
              child: entries.isEmpty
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
                        error: showingTor ? widget.torError : '',
                        onScan: switch (_filter) {
                          _RouteFilter.all =>
                            widget.onStartFullScan ?? widget.onStartScan,
                          _RouteFilter.fragment => widget.onStartFragmentScan,
                          _RouteFilter.cdn => widget.onStartCdnScan,
                          _RouteFilter.bridge => widget.onStartScan,
                          _RouteFilter.warp || _RouteFilter.psiphon => null,
                          _RouteFilter.tor => widget.onScanTor,
                        },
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
                        padding: const EdgeInsets.fromLTRB(16, 14, 6, 10),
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
                            if (anyRunning)
                              OutlinedButton(
                                key: const ValueKey('full_scan_stop_button'),
                                style: buttonStyle,
                                onPressed:
                                    widget.onStopTor ??
                                    widget.onStopRouteTest ??
                                    _stopAll,
                                child: const Text('Stop'),
                              )
                            else
                              OutlinedButton.icon(
                                key: const ValueKey('full_scan_button'),
                                style: buttonStyle,
                                onPressed:
                                    widget.onStartFullScan ?? widget.onStartScan,
                                icon: const Icon(
                                  Icons.refresh_rounded,
                                  size: 16,
                                ),
                                label: const Text('Scan all'),
                              ),
                            const SizedBox(width: 4),
                            _MoreMenu(
                              onScanTor: widget.onScanTor,
                              onTestWarp: widget.onTestWarp,
                              onTestPsiphon: widget.onTestPsiphon,
                              running: anyRunning,
                              hasItems: scanned.isNotEmpty || pinned.isNotEmpty,
                              hasClearItems:
                                  (_filter == _RouteFilter.all ||
                                      _filter == _RouteFilter.bridge ||
                                      showingWarp ||
                                      showingPsiphon)
                                  ? (workingCount > 0 ||
                                        widget.warpTests.testedAt > 0 ||
                                        widget.psiphonTest.testedAt > 0 ||
                                        _savedList.isNotEmpty ||
                                        widget.directSpeed.speedBytesPerSec > 0)
                                  : (scanned.isNotEmpty || pinned.isNotEmpty),
                              hasPinned: _savedList.isNotEmpty,
                              retestLabel: switch (_filter) {
                                _RouteFilter.all => 'Re-test all',
                                _RouteFilter.fragment => 'Re-test Fragment',
                                _RouteFilter.cdn => 'Re-test CDN',
                                _RouteFilter.bridge ||
                                _RouteFilter.warp ||
                                _RouteFilter.psiphon ||
                                _RouteFilter.tor => null,
                              },
                              clearLabel: switch (_filter) {
                                _RouteFilter.all => 'Clear all',
                                _RouteFilter.fragment => 'Clear Fragment',
                                _RouteFilter.cdn => 'Clear CDN',
                                _RouteFilter.bridge => 'Clear all',
                                _RouteFilter.warp ||
                                _RouteFilter.psiphon => 'Clear all',
                                _RouteFilter.tor => 'Clear Tor',
                              },
                              onScanCdn: widget.onStartCdnScan,
                              onScanFragment: widget.onStartFragmentScan,
                              onScanBridges: widget.onStartScan,
                              onRetest: switch (_filter) {
                                _RouteFilter.all => widget.onRetestAll,
                                _RouteFilter.fragment =>
                                  widget.onRetestFragment,
                                _RouteFilter.cdn => widget.onRetestCdn,
                                _RouteFilter.bridge ||
                                _RouteFilter.warp ||
                                _RouteFilter.psiphon ||
                                _RouteFilter.tor => null,
                              },
                              onRetestPinned: widget.onRetestSaved,
                              onTestDirectSpeed: widget.onTestDirectSpeed,
                              onClear: switch (_filter) {
                                _RouteFilter.all => widget.onClearAll,
                                _RouteFilter.fragment => widget.onClearFragment,
                                _RouteFilter.cdn => widget.onClearCdn,
                                _RouteFilter.bridge => widget.onClearAll,
                                _RouteFilter.warp ||
                                _RouteFilter.psiphon => widget.onClearAll,
                                _RouteFilter.tor => widget.onClearTor,
                              },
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
                          testing: {
                            if (widget.warpTests.running) _RouteFilter.warp,
                            if (widget.psiphonTest.running) _RouteFilter.psiphon,
                          },
                          tested: {
                            if (widget.warpTests.testedAt > 0) _RouteFilter.warp,
                            if (widget.psiphonTest.testedAt > 0)
                              _RouteFilter.psiphon,
                          },
                          counts: {
                            _RouteFilter.all: workingCount,
                            _RouteFilter.fragment: _fragList.length,
                            _RouteFilter.cdn: _cdnList.length,
                            _RouteFilter.bridge: _bridgeFastest.length,
                            _RouteFilter.warp: warpItems.length,
                            _RouteFilter.psiphon: psiphonItems.length,
                            _RouteFilter.tor: torItems.length,
                          },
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
    if (widget.activeTorMethod.isNotEmpty) return _RouteFilter.tor;
    if (widget.activeIsCdn) return _RouteFilter.cdn;
    if (widget.activeIsFragment) return _RouteFilter.fragment;
    return _RouteFilter.bridge;
  }

  /// A row for every way to run WARP, with the gateway it reached. Working
  /// ones come first, fastest on top.
  List<Widget> _warpEntries(String q) {
    final tests = widget.warpTests;
    final rows = <({ProxyChainItem item, String detail, bool testing})>[];
    for (final MapEntry(key: variant, value: name) in warpVariantNames.entries) {
      final result = tests.results[variant];
      final bool active = widget.warpRoute?.variant == variant;
      final String endpoint = active && widget.warpRoute!.endpoint.isNotEmpty
          ? widget.warpRoute!.endpoint
          : result?.endpoint ?? '';
      final bool untested =
          result == null || (result.skipped && widget.warpRoute == null);
      final String detail = active
          ? endpoint
          : untested
          ? 'Not tested'
          : result.skipped
          ? result.error
          : endpoint;
      final item = ProxyChainItem.warpRoute(
        variant,
        label: name,
        speedBytesPerSec: result?.speedBytesPerSec ?? 0,
        testedAt: result?.testedAt ?? 0,
      );
      if (q.isEmpty ||
          '$name $detail warp'.toLowerCase().contains(q)) {
        rows.add((
          item: item,
          detail: detail,
          testing: tests.testing.contains(variant),
        ));
      }
    }
    // Rows stay put while results come in.
    if (!tests.running) {
      mergeSort(
        rows,
        compare: (a, b) =>
            b.item.speedBytesPerSec.compareTo(a.item.speedBytesPerSec),
      );
    }
    final p = ChoriTheme.paletteOf(context);
    return [
      if (rows.isNotEmpty)
        RouteSectionLabel(
          'Ways to connect',
          trailingListenable: _relativeTimeTick,
          trailingBuilder: () => _scannedLabelFor(_RouteFilter.warp),
        ),
      for (final row in rows)
        _RouteRow(
          key: ValueKey('route_row_warp_${row.item.warpVariant}'),
          item: row.item,
          detail: row.testing ? 'Looking for a gateway' : row.detail,
          testing: row.testing,
          active: _isActiveItem(row.item),
          selected: _isSelectedItem(row.item),
          saved: false,
          onTap: () => _selectAnyItem(row.item),
          onTogglePin: () {},
        ),
      if (tests.error.isNotEmpty && !tests.running)
        Padding(
          padding: const EdgeInsets.fromLTRB(8, 12, 8, 4),
          child: Semantics(
            liveRegion: true,
            child: Text(
              tests.error,
              key: const ValueKey('warp_test_error'),
              style: Theme.of(context).textTheme.bodySmall
                  ?.copyWith(fontSize: 13, color: p.mutedInk),
            ),
          ),
        ),
    ];
  }

  /// Psiphon picks its server itself, so it is one row.
  List<Widget> _psiphonEntries() {
    final test = widget.psiphonTest;
    final item = test.working ?? ProxyChainItem.psiphon;
    final bool active = _isActiveItem(item);
    final server = active ? widget.psiphonRoute : null;
    return [
      RouteSectionLabel(
        'Psiphon network',
        trailingListenable: _relativeTimeTick,
        trailingBuilder: () => _scannedLabelFor(_RouteFilter.psiphon),
      ),
      _RouteRow(
        key: ValueKey('route_row_${item.hop.id}'),
        item: item,
        detail: switch (test) {
          PsiphonTest(stage: final String stage) =>
            stage.isEmpty ? 'Starting Psiphon' : stage,
          _ when server != null && server.ip.isNotEmpty =>
            server.transport.startsWith('FRONTED')
                ? '${server.ip} through a CDN'
                : server.ip,
          PsiphonTest(error: final e) when e.isNotEmpty => '',
          PsiphonTest(speedBytesPerSec: 0) => 'Not tested',
          PsiphonTest(protocol: final p) when p.startsWith('FRONTED') =>
            'Reached through a CDN',
          _ => 'Reached directly',
        },
        testing: test.running,
        active: active,
        selected: _isSelectedItem(item),
        saved: false,
        onTap: () => _selectAnyItem(item),
        onTogglePin: () {},
      ),
    ];
  }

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

enum _RouteFilter { all, fragment, cdn, bridge, warp, psiphon, tor }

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
    required this.testing,
    required this.tested,
    required this.counts,
    required this.onChanged,
  });

  final _RouteFilter value;
  final _RouteFilter? active;
  final Set<_RouteFilter> testing;

  /// WARP and Psiphon, once a test has finished.
  final Set<_RouteFilter> tested;
  final Map<_RouteFilter, int> counts;
  final ValueChanged<_RouteFilter> onChanged;

  static const double _gap = 4;

  /// Fingers need more room than a mouse.
  static final double _tileHeight = Platform.isAndroid ? 44 : 32;

  static String _label(_RouteFilter f) => switch (f) {
    _RouteFilter.all => 'All',
    _RouteFilter.fragment => 'Fragment',
    _RouteFilter.cdn => 'CDN',
    _RouteFilter.bridge => 'Bridge',
    _RouteFilter.warp => 'WARP',
    _RouteFilter.psiphon => 'Psiphon',
    _RouteFilter.tor => 'Tor',
  };

  /// Read out by screen readers. The tile itself stays on one line.
  String _status(_RouteFilter f) {
    if (f == active) return 'In use';
    if (testing.contains(f)) return 'Testing';
    final int count = counts[f] ?? 0;
    if (count > 0) return count == 1 ? '1 route' : '$count routes';
    if (f != _RouteFilter.warp && f != _RouteFilter.psiphon) {
      return 'Not scanned';
    }
    return tested.contains(f) ? 'Not working' : 'Not tested';
  }

  @override
  Widget build(BuildContext context) {
    final values = [
      for (final f in _RouteFilter.values)
        if (f != _RouteFilter.tor || Platform.isWindows) f,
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
      label: '${_label(f)}, ${_status(f)}',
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
                        _label(f),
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
    if (w.onStopTor != null) {
      what = w.torProgress?.label ?? 'Preparing Tor scan';
      fallback = const ScanProgress();
      listenable = null;
    } else if (w.psiphonTest.stage case final String stage) {
      what = stage.isEmpty ? 'Starting Psiphon' : stage;
      fallback = const ScanProgress();
      listenable = null;
    } else if (w.onStopRouteTest != null) {
      final names = [
        for (final MapEntry(:key, :value) in warpVariantNames.entries)
          if (w.warpTests.testing.contains(key)) value,
      ];
      what = names.isEmpty ? 'Starting WARP' : 'Testing ${names.join(', ')}';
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
      what = 'Re-testing pinned';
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

class _RouteRow extends StatelessWidget {
  const _RouteRow({
    super.key,
    required this.item,
    required this.active,
    required this.selected,
    required this.saved,
    required this.onTap,
    required this.onTogglePin,
    this.onShare,
    this.onCircuit,
    this.detail = '',
    this.testing = false,
  });

  /// A second line under the name.
  final String detail;
  final bool testing;

  final ProxyChainItem item;
  final bool active;
  final bool selected;
  final bool saved;
  final VoidCallback onTap;
  final VoidCallback onTogglePin;
  final VoidCallback? onShare;
  final VoidCallback? onCircuit;

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;
    final mono = choriMono(textTheme.bodySmall).copyWith(fontSize: 13);
    final String speed = testing
        ? 'Testing'
        : item.speedBytesPerSec > 0
        ? formatBandwidth(item.speedBytesPerSec)
        : '—';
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
            constraints: const BoxConstraints(minHeight: 52),
            padding: const EdgeInsets.only(left: 12, right: 2),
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
                  child: Padding(
                    padding: EdgeInsets.symmetric(
                      vertical: detail.isEmpty ? 0 : 8,
                    ),
                    child: Column(
                      mainAxisSize: MainAxisSize.min,
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text.rich(
                          TextSpan(
                            text: item.label,
                            children: [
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
                          Text(
                            detail,
                            style: textTheme.bodySmall?.copyWith(
                              fontSize: 12,
                              color: p.mutedInk,
                            ),
                          ),
                        ],
                      ],
                    ),
                  ),
                ),
                const SizedBox(width: 8),
                Text(speed, style: mono.copyWith(color: p.ink)),
                const SizedBox(width: 4),
                if (onShare != null)
                  IconButton(
                    key: ValueKey('share_${item.hop.id}'),
                    tooltip: 'Share QR',
                    onPressed: onShare,
                    iconSize: 18,
                    color: p.subtleInk,
                    visualDensity: VisualDensity.compact,
                    icon: const Icon(Icons.qr_code_2_rounded),
                  ),
                if (item.isTor)
                  IconButton(
                    key: const ValueKey('tor_circuit_button'),
                    tooltip: 'Show Tor circuit',
                    onPressed: onCircuit,
                    iconSize: 18,
                    visualDensity: VisualDensity.compact,
                    color: p.subtleInk,
                    icon: const Icon(Icons.account_tree_outlined),
                  )
                else if (!item.hasHelper)
                  IconButton(
                  key: ValueKey('pin_${item.hop.id}'),
                  tooltip: saved ? 'Unpin' : 'Pin',
                  onPressed: onTogglePin,
                  iconSize: 18,
                  visualDensity: VisualDensity.compact,
                  color: saved ? p.ink : p.subtleInk,
                  icon: Icon(
                    saved
                        ? Icons.bookmark_rounded
                        : Icons.bookmark_border_rounded,
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

class _EmptyRoutes extends StatelessWidget {
  final String error;
  const _EmptyRoutes({
    this.error = '',
    required this.filter,
    required this.running,
    required this.onScan,
  });

  final _RouteFilter filter;
  final bool running;
  final VoidCallback? onScan;

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final String what = switch (filter) {
      _RouteFilter.all => 'routes',
      _RouteFilter.warp => 'WARP route',
      _RouteFilter.psiphon => 'Psiphon route',
      _RouteFilter.tor => 'Tor routes',
      _RouteFilter.fragment => 'Fragment routes',
      _RouteFilter.cdn => 'CDN routes',
      _RouteFilter.bridge => 'bridges',
    };
    final String scanLabel = switch (filter) {
      _RouteFilter.all ||
      _RouteFilter.warp ||
      _RouteFilter.psiphon => 'Scan',
      _RouteFilter.tor => 'Scan Tor',
      _RouteFilter.fragment => 'Scan Fragment',
      _RouteFilter.cdn => 'Scan CDN',
      _RouteFilter.bridge => 'Scan Bridges',
    };
    return Center(
      child: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Text(
              running ? 'Looking for $what' : error.isNotEmpty ? error : 'No $what yet',
              textAlign: TextAlign.center,
              style: Theme.of(context).textTheme.titleMedium
                  ?.copyWith(color: p.ink),
            ),
            if (!running && onScan != null) ...[
              const SizedBox(height: 16),
              OutlinedButton(
                key: ValueKey('empty_scan_${filter.name}'),
                onPressed: onScan,
                child: Text(scanLabel),
              ),
            ],
          ],
        ),
      ),
    );
  }
}

class _MoreMenu extends StatelessWidget {
  final VoidCallback? onScanTor;
  final VoidCallback? onTestWarp;
  final VoidCallback? onTestPsiphon;
  const _MoreMenu({
    this.onScanTor,
    this.onTestWarp,
    this.onTestPsiphon,
    required this.running,
    required this.hasItems,
    required this.hasClearItems,
    required this.hasPinned,
    required this.retestLabel,
    required this.clearLabel,
    this.onScanCdn,
    this.onScanFragment,
    this.onScanBridges,
    this.onRetest,
    this.onRetestPinned,
    this.onTestDirectSpeed,
    this.onClear,
  });

  final bool running;
  final bool hasItems;
  final bool hasClearItems;
  final bool hasPinned;
  final String? retestLabel;
  final String clearLabel;
  final VoidCallback? onScanCdn;
  final VoidCallback? onScanFragment;
  final VoidCallback? onScanBridges;
  final VoidCallback? onRetest;
  final VoidCallback? onRetestPinned;
  final VoidCallback? onTestDirectSpeed;
  final VoidCallback? onClear;

  @override
  Widget build(BuildContext context) {
    GlassMenuOption<VoidCallback> item(
      IconData icon,
      String label,
      VoidCallback? cb, {
      bool enabled = true,
    }) {
      return GlassMenuOption<VoidCallback>(
        value: cb ?? _noop,
        icon: icon,
        label: label,
        enabled: enabled && cb != null,
      );
    }

    return PopupMenuButton<VoidCallback>(
      key: const ValueKey('routes_more_menu'),
      tooltip: 'More',
      icon: Icon(Icons.more_horiz_rounded, color: glassSecondaryInk(context)),
      constraints: BoxConstraints(
        minWidth: math.min(220.0, MediaQuery.sizeOf(context).width - 32),
        maxWidth: math.min(280.0, MediaQuery.sizeOf(context).width - 24),
      ),
      color: Colors.transparent,
      surfaceTintColor: Colors.transparent,
      shadowColor: Colors.transparent,
      elevation: 0,
      menuPadding: EdgeInsets.zero,
      shape: kGlassMenuShape,
      onSelected: (cb) => cb(),
      itemBuilder: (context) => [
        GlassMenu<VoidCallback>(
          items: [
            item(
              Icons.cloud_outlined,
              'Scan CDN',
              onScanCdn,
              enabled: !running,
            ),
            item(
              Icons.call_split_rounded,
              'Scan Fragment',
              onScanFragment,
              enabled: !running,
            ),
            item(
              Icons.link_rounded,
              'Scan Bridges',
              onScanBridges,
              enabled: !running,
            ),
            if (Platform.isWindows && onScanTor != null)
              item(Icons.hub_outlined, 'Scan Tor', onScanTor, enabled: !running),
            item(
              Icons.private_connectivity_rounded,
              'Scan WARP',
              onTestWarp,
              enabled: !running,
            ),
            item(
              Icons.alt_route_rounded,
              'Scan Psiphon',
              onTestPsiphon,
              enabled: !running,
            ),
            const GlassMenuGap<VoidCallback>(),
            if (retestLabel != null && onRetest != null)
              item(
                Icons.refresh_rounded,
                retestLabel!,
                onRetest,
                enabled: !running && hasItems,
              ),
            if (hasPinned && onRetestPinned != null)
              item(
                Icons.bookmark_border_rounded,
                'Re-test pinned',
                onRetestPinned,
                enabled: !running,
              ),
            item(
              Icons.speed_rounded,
              'Test internet speed',
              onTestDirectSpeed,
              enabled: !running,
            ),
            const GlassMenuGap<VoidCallback>(),
            item(
              Icons.delete_outline_rounded,
              clearLabel,
              onClear,
              enabled: !running && hasClearItems,
            ),
          ],
        ),
      ],
    );
  }

  static void _noop() {}
}

class _FragmentThrottleNotice extends StatelessWidget {
  const _FragmentThrottleNotice({
    super.key,
    required this.bestBytesPerSec,
    required this.directBytesPerSec,
  });

  final int bestBytesPerSec;
  final int directBytesPerSec;

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    return Padding(
      padding: const EdgeInsets.fromLTRB(8, 12, 8, 4),
      child: Text(
        'Your internet provider is throttling Fragment routes: the best one '
        'reaches ${formatBandwidth(bestBytesPerSec)} while your line does '
        '${formatBandwidth(directBytesPerSec)}. No Fragment setting gets '
        'around this on this network. Use a Bridge route instead.',
        style: Theme.of(context).textTheme.bodySmall
            ?.copyWith(fontSize: 13, color: p.mutedInk),
      ),
    );
  }
}
