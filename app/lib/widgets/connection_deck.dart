import 'dart:async';
import 'dart:io';
import 'dart:math' as math;
import 'dart:ui' as ui;

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';

import '../models/models.dart';
import '../services/tv_mode.dart';
import '../theme/app_theme.dart';
import 'country_flag.dart';
import 'glass.dart';
import 'route_icons.dart';
import 'slow_ticker.dart';

class ConnectionDeck extends StatelessWidget {
  const ConnectionDeck({
    super.key,
    required this.status,
    this.statusListenable,
    required this.progress,
    this.progressListenable,
    this.cdnProgress = const ScanProgress(),
    this.cdnProgressListenable,
    this.fragmentProgress = const ScanProgress(),
    this.fragmentProgressListenable,
    required this.selectedChain,
    this.selectedCdn,
    this.selectedFragment,
    required this.selectedMode,
    this.selectedRouteMode = RouteMode.auto,
    this.effectiveIsCdn = false,
    this.effectiveIsFragment = false,
    this.isFullScanning = false,
    this.chains = const [],
    this.savedChains = const [],
    this.cdnItems = const [],
    this.savedCdnItems = const [],
    this.fragmentItems = const [],
    this.savedFragmentItems = const [],
    this.cdnScannedAt = 0,
    this.fragmentScannedAt = 0,
    this.bridgeScannedAt = 0,
    this.warpTests = const WarpTests(),
    this.selectedWarpVariant = '',
    this.vpnGateTests = const VpnGateTests(),
    this.selectedVpnGateRelay,
    this.mainConfigUri = kDefaultMainConfigUri,
    this.homeCountry = '',
    this.customExit = const Place(),
    this.proxyPort = 2020,
    this.allowLan = true,
    required this.busyConnecting,
    this.disconnecting = false,
    required this.connectError,
    this.busyFreeingPort = false,
    this.portConflictDetail = '',
    this.portConflictNeedsAdmin = false,
    required this.onModeChanged,
    this.onRouteModeChanged,
    required this.onToggleConnect,
    this.onStopBlocking,
    this.search,
    this.onFindRoute,
    this.torProgress,
    this.onStopTor,
    this.connectStage,
    this.onCancelStart,
    this.onFindAndKillPort,
    this.onKillPortAsAdmin,
    this.onSelectChain,
    this.onSelectCdn,
    this.onSelectFragment,
    this.onGoToScan,
    this.onOpenRoutesForMode,
    this.onGoToSettings,
    this.onOpenProxyPortSettings,
    this.showModePicker,
    this.appSelector,
  });

  final EngineStatus status;
  final ValueListenable<EngineStatus>? statusListenable;
  final ScanProgress progress;
  final ValueListenable<ScanProgress>? progressListenable;
  final ScanProgress cdnProgress;
  final ValueListenable<ScanProgress>? cdnProgressListenable;
  final ScanProgress fragmentProgress;
  final ValueListenable<ScanProgress>? fragmentProgressListenable;
  final ProxyChainItem? selectedChain;
  final ProxyChainItem? selectedCdn;
  final ProxyChainItem? selectedFragment;
  final TunnelMode selectedMode;
  final RouteMode selectedRouteMode;
  final bool effectiveIsCdn;
  final bool effectiveIsFragment;
  final bool isFullScanning;
  final List<ProxyChainItem> chains;
  final List<ProxyChainItem> savedChains;
  final List<ProxyChainItem> cdnItems;
  final List<ProxyChainItem> savedCdnItems;
  final List<ProxyChainItem> fragmentItems;
  final List<ProxyChainItem> savedFragmentItems;
  final int cdnScannedAt;
  final int fragmentScannedAt;
  final int bridgeScannedAt;
  final WarpTests warpTests;
  final String selectedWarpVariant;
  final VpnGateTests vpnGateTests;
  final VpnGateRelay? selectedVpnGateRelay;
  final String mainConfigUri;

  /// Two letters: where this device is online without a route.
  final String homeCountry;

  /// Where the server of a custom config is.
  final Place customExit;
  final int proxyPort;
  final bool allowLan;
  final bool busyConnecting;
  final bool disconnecting;
  final String connectError;
  final bool busyFreeingPort;
  final String portConflictDetail;
  final bool portConflictNeedsAdmin;
  final ValueChanged<TunnelMode> onModeChanged;
  final ValueChanged<RouteMode>? onRouteModeChanged;
  final VoidCallback onToggleConnect;

  /// Ends a dropped VPN session, which gives other apps their network back.
  final VoidCallback? onStopBlocking;

  /// Set while Auto replaces a route that failed.
  final RouteSearch? search;
  final VoidCallback? onFindRoute;
  final TorScanProgress? torProgress;
  final VoidCallback? onStopTor;

  /// What the start of a route with its own tunnel is doing, or null when none
  /// is running.
  final String? connectStage;
  final VoidCallback? onCancelStart;
  final ValueChanged<int>? onFindAndKillPort;
  final ValueChanged<int>? onKillPortAsAdmin;
  final ValueChanged<ProxyChainItem>? onSelectChain;
  final ValueChanged<ProxyChainItem>? onSelectCdn;
  final ValueChanged<ProxyChainItem>? onSelectFragment;
  final VoidCallback? onGoToScan;
  final ValueChanged<RouteMode>? onOpenRoutesForMode;
  final VoidCallback? onGoToSettings;
  final VoidCallback? onOpenProxyPortSettings;
  final bool? showModePicker;
  final Widget? appSelector;

  String _configPresetLabel() {
    return switch (MainConfigPreset.fromUri(mainConfigUri)) {
      MainConfigPreset.cloudflare => MainConfigPreset.cloudflare.label,
      MainConfigPreset.fastly => MainConfigPreset.fastly.label,
      MainConfigPreset.custom => () {
        final remark = progress.mainConfigRemark.trim();
        if (remark.isNotEmpty &&
            remark != MainConfigPreset.cloudflare.label &&
            remark != MainConfigPreset.fastly.label) {
          return remark;
        }
        final frag = Uri.tryParse(mainConfigUri.trim())?.fragment.trim() ?? '';
        if (frag.isEmpty) return 'Custom Config';
        try {
          return Uri.decodeComponent(frag);
        } catch (_) {
          return 'Custom Config';
        }
      }(),
    };
  }

  List<ProxyChainItem> _mergeSavedAndScanned(
    List<ProxyChainItem> scannedList,
    List<ProxyChainItem> savedList,
    ProxyChainItem? extraSelected,
  ) {
    final Map<String, ProxyChainItem> scannedById = {};
    for (final c in scannedList) {
      scannedById[c.hop.id] = c;
    }

    final Set<String> savedIds = {};
    final List<ProxyChainItem> savedItems = [];
    for (final s in savedList) {
      if (savedIds.add(s.hop.id)) {
        savedItems.add(scannedById[s.hop.id] ?? s);
      }
    }

    final Set<String> seenOtherIds = {};
    final List<ProxyChainItem> otherItems = [];
    for (final c in scannedList) {
      if (!savedIds.contains(c.hop.id) && seenOtherIds.add(c.hop.id)) {
        otherItems.add(c);
      }
    }

    return [
      ...savedItems,
      if (extraSelected != null &&
          !savedIds.contains(extraSelected.hop.id) &&
          !seenOtherIds.contains(extraSelected.hop.id))
        extraSelected,
      ...otherItems,
    ];
  }

  ScanProgress? _runningProgressFromValues() {
    final cdn = cdnProgressListenable?.value ?? cdnProgress;
    if (cdn.running) return cdn;
    final frag = fragmentProgressListenable?.value ?? fragmentProgress;
    if (frag.running) return frag;
    final bridge = progressListenable?.value ?? progress;
    if (bridge.running) return bridge;
    return null;
  }

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;
    final bool isConnected = status.connected;
    final bool startingHelper =
        busyConnecting && !disconnecting && connectStage != null;
    // A switch to another route blocks for a moment, which needs no warning.
    final bool switching =
        disconnecting ||
        busyConnecting && status.error.startsWith('Reconnecting the VPN');
    final bool killSwitchLocked =
        !isConnected && status.killSwitchLocked && !switching;
    final bool allBlocked = killSwitchLocked && status.mode == TunnelMode.tun;
    final bool selectedBlocked = allBlocked && status.selectedAppsOnly;
    final bool isScanningAny =
        !isConnected &&
        (progress.running ||
            cdnProgress.running ||
            fragmentProgress.running ||
            isFullScanning);

    final effectiveChains = _mergeSavedAndScanned(
      chains,
      savedChains,
      selectedChain?.isTor == true || selectedChain?.hasHelper == true
          ? null
          : selectedChain,
    );
    final effectiveCdns = _mergeSavedAndScanned(
      cdnItems,
      savedCdnItems,
      selectedCdn,
    );
    final effectiveFragments = _mergeSavedAndScanned(
      fragmentItems,
      savedFragmentItems,
      selectedFragment,
    );

    final Set<String> savedBridgeIds = savedChains.map((e) => e.hop.id).toSet();
    final Set<String> savedCdnIds = savedCdnItems.map((e) => e.hop.id).toSet();
    final Set<String> savedFragmentIds = savedFragmentItems
        .map((e) => e.hop.id)
        .toSet();

    final ProxyChainItem? activeTarget = effectiveIsCdn
        ? (selectedCdn ??
              (effectiveCdns.isNotEmpty ? effectiveCdns.first : null))
        : (effectiveIsFragment
              ? (selectedFragment ??
                    (effectiveFragments.isNotEmpty
                        ? effectiveFragments.first
                        : null))
              : (selectedChain ??
                    (effectiveChains.isNotEmpty
                        ? effectiveChains.first
                        : null)));

    final String? selectedRouteId = activeTarget == null
        ? null
        : _idOf(activeTarget);
    final int readyCount =
        effectiveChains.length +
        effectiveCdns.length +
        effectiveFragments.length;

    final trouble = isConnected && !disconnecting
        ? status.trouble
        : RouteTrouble.none;
    final bool searching =
        trouble.isRouteFault && search != null && search!.nextAt == null;

    final bool showTorScan = onStopTor != null && !(isFullScanning && isConnected);

    final String statusTitle;
    if (showTorScan) {
      statusTitle = 'Scanning Tor';
    } else if (disconnecting) {
      statusTitle = 'Disconnecting';
    } else if (busyConnecting) {
      statusTitle = isConnected ? 'Reconnecting' : 'Connecting';
    } else if (trouble == RouteTrouble.offline) {
      statusTitle = 'No internet';
    } else if (isScanningAny || searching) {
      statusTitle = 'Finding a route';
    } else if (trouble.isRouteFault) {
      statusTitle = 'Route not working';
    } else if (killSwitchLocked) {
      statusTitle = 'Traffic blocked';
    } else if (isConnected &&
        Platform.isAndroid &&
        status.mode == TunnelMode.tun) {
      statusTitle = 'VPN active';
    } else {
      statusTitle = isConnected ? 'Connected' : 'Not connected';
    }

    final TextStyle subStyle = choriMono(textTheme.bodySmall)
        .copyWith(color: p.subtleInk, fontSize: 13);

    final Widget subline;
    if (showTorScan) {
      final progress = torProgress;
      final direct = progress?.direct ?? 0;
      subline = FittedBox(
        fit: BoxFit.scaleDown,
        child: Text(
          [
            progress?.label ?? 'Preparing speed test',
            if (direct > 0) 'Direct ${formatBandwidth(direct)}',
          ].join('   '),
          style: subStyle,
        ),
      );
    } else if (startingHelper) {
      subline = Semantics(
        liveRegion: true,
        child: FittedBox(
          fit: BoxFit.scaleDown,
          child: Text(
            connectStage!.isEmpty
                ? 'Starting ${selectedRouteMode == RouteMode.auto ? 'the new route' : selectedRouteMode.label}'
                : connectStage!,
            style: subStyle,
          ),
        ),
      );
    } else if (isConnected && !busyConnecting) {
      subline = _ConnectedClock(
        connectedAtMs: status.connectedAtMs,
        style: trouble == RouteTrouble.none
            ? subStyle.copyWith(color: p.success)
            : subStyle,
      );
    } else if (isScanningAny) {
      Widget buildScanCount() {
        final running = _runningProgressFromValues();
        final int total = running?.testedTotal ?? 0;
        return Text(
          running == null || total <= 0
              ? 'Fetching configs'
              : '${_groupDigits(running.testedCount)} of ${_groupDigits(total)} tested',
          key: const ValueKey('connect_scan_count'),
          style: subStyle.copyWith(color: p.mutedInk),
        );
      }

      final listenables = <Listenable>[
        if (cdnProgressListenable != null) cdnProgressListenable!,
        if (fragmentProgressListenable != null) fragmentProgressListenable!,
        if (progressListenable != null) progressListenable!,
      ];
      subline = listenables.isEmpty
          ? buildScanCount()
          : ListenableBuilder(
              listenable: Listenable.merge(listenables),
              builder: (context, _) => buildScanCount(),
            );
    } else if (killSwitchLocked) {
      subline = Text('Reconnect to restore traffic', style: subStyle);
    } else if (busyConnecting) {
      subline = Text(
        selectedRouteMode == RouteMode.tor && !disconnecting ? 'Starting Tor and checking the exit...' : ' ',
        style: subStyle,
      );
    } else {
      subline = Text(
        selectedRouteMode.isManaged
            ? 'Ready to start ${selectedRouteMode.label}'
            : readyCount == 0
            ? 'No routes yet'
            : (readyCount == 1 ? '1 route ready' : '$readyCount routes ready'),
        style: subStyle,
      );
    }

    final String exitLabel = (effectiveIsCdn && activeTarget != null)
        ? activeTarget.cdnProviderLabel
        : (effectiveIsFragment
              ? MainConfigPreset.cloudflare.label
              : _configPresetLabel());

    // Fragment and CDN routes always end at the built-in server.
    final exitPreset = effectiveIsCdn || effectiveIsFragment
        ? MainConfigPreset.cloudflare
        : MainConfigPreset.fromUri(mainConfigUri);
    final exitPlace = exitPreset == MainConfigPreset.custom
        ? customExit
        : Place(country: exitPreset.country);
    // The core only knows the gateway of WARP and Psiphon once they run.
    final RouteServer? routeServer = switch (activeTarget) {
      null => null,
      ProxyChainItem(isWarp: true) =>
        (isConnected ? status.warpRoute?.server : null) ??
            warpTests.server(selectedWarpVariant),
      ProxyChainItem(isPsiphon: true) =>
        isConnected ? status.psiphonRoute?.server : null,
      _ => activeTarget.server,
    };

    final bool showError =
        connectError.isNotEmpty &&
        !switching &&
        (!killSwitchLocked ||
            (!connectError.contains('Kill Switch') &&
                !connectError.contains('direct leaks')));
    final int? conflictPort = showError
        ? extractPortConflict(connectError)
        : null;

    final List<({bool isCdn, ProxyChainItem item})> autoCandidates = [
      for (final c in effectiveCdns) (isCdn: true, item: c),
      for (final f in effectiveFragments) (isCdn: false, item: f),
      for (final b in effectiveChains) (isCdn: false, item: b),
    ];
    String? autoPickedLabel;
    if (selectedRouteMode == RouteMode.auto && activeTarget != null) {
      autoPickedLabel = effectiveIsCdn
          ? activeTarget.hop.address
          : activeTarget.label;
    } else if (autoCandidates.isNotEmpty) {
      autoCandidates.sort((a, b) => compareBridgesFastest(a.item, b.item));
      final best = autoCandidates.first;
      autoPickedLabel = best.isCdn ? best.item.hop.address : best.item.label;
    }

    final bool showMode =
        showModePicker ?? !(Platform.isAndroid || Platform.isIOS);
    final routePicker = _RouteModePicker(
      pickerKey: const ValueKey('route_mode_dropdown'),
      value: selectedRouteMode,
      autoPickedLabel: autoPickedLabel,
      enabled: !busyConnecting,
      effectiveCdns: effectiveCdns,
      effectiveFragments: effectiveFragments,
      effectiveChains: effectiveChains,
      savedCdnIds: savedCdnIds,
      savedFragmentIds: savedFragmentIds,
      savedBridgeIds: savedBridgeIds,
      selectedCdnId: selectedCdn?.hop.id ?? selectedRouteId,
      selectedFragmentId: selectedFragment?.hop.id ?? selectedRouteId,
      selectedChainId: selectedChain?.hop.id ?? selectedRouteId,
      cdnScannedAt: cdnScannedAt,
      fragmentScannedAt: fragmentScannedAt,
      bridgeScannedAt: bridgeScannedAt,
      warpTests: warpTests,
      selectedWarpVariant: selectedWarpVariant,
      vpnGateTests: vpnGateTests,
      selectedVpnGateRelay: selectedVpnGateRelay,
      onSelected: onRouteModeChanged,
      onSelectCdn: onSelectCdn,
      onSelectFragment: onSelectFragment,
      onSelectChain: onSelectChain,
      onOpenRoutesForMode: onOpenRoutesForMode,
    );

    return LayoutBuilder(
      builder: (context, constraints) {
        final double maxH = constraints.maxHeight.isFinite
            ? constraints.maxHeight
            : 720.0;
        final double maxW = constraints.maxWidth.isFinite
            ? constraints.maxWidth
            : 420.0;

        final bool isTabletLayout = maxW >= 600 && maxH >= 600;
        final bool isTightH = maxH < 520;
        final bool isCompactH = maxH < 640;

        final double horizontalPadding = choriContentSideInset(maxW);
        final double verticalPadding = maxH < 440
            ? 10.0
            : (isCompactH ? 16.0 : (isTabletLayout ? 32.0 : 24.0));

        final double innerW = math.max(1.0, maxW - horizontalPadding * 2);
        final double innerH = math.max(1.0, maxH - verticalPadding * 2);
        final double layoutW = math.min(
          math.max(innerW, 310.0),
          kChoriContentMaxWidth,
        );
        final double layoutMinH = layoutW > innerW
            ? innerH * (layoutW / innerW)
            : innerH;

        final bool isLargeTablet = maxW >= 720 && maxH >= 900;
        final double titleFontSize = isTightH
            ? 24.0
            : (isLargeTablet ? 34.0 : (isTabletLayout ? 32.0 : 28.0));
        final double schemaGap = isTightH
            ? 16.0
            : (isCompactH
                  ? 24.0
                  : (isLargeTablet ? 44.0 : (isTabletLayout ? 40.0 : 36.0)));
        final double metricGap = isTightH ? 14.0 : (isCompactH ? 20.0 : 28.0);
        final double noticeGap = isTightH ? 10.0 : (isCompactH ? 14.0 : 20.0);
        final double dockTopGap = isTightH ? 12.0 : (isCompactH ? 16.0 : 24.0);
        final double schemaBoxSize = isLargeTablet
            ? 64.0
            : (isTabletLayout ? 58.0 : 52.0);
        final double schemaIconSize = isLargeTablet
            ? 32.0
            : (isTabletLayout ? 30.0 : 28.0);

        return SizedBox.expand(
          child: Padding(
            padding: EdgeInsets.symmetric(
              horizontal: horizontalPadding,
              vertical: verticalPadding,
            ),
            child: Center(
              child: FittedBox(
                fit: BoxFit.scaleDown,
                child: ConstrainedBox(
                  constraints: BoxConstraints(
                    minWidth: layoutW,
                    maxWidth: layoutW,
                    minHeight: layoutMinH,
                  ),
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    mainAxisAlignment: MainAxisAlignment.spaceBetween,
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      const SizedBox.shrink(),
                      Column(
                        mainAxisSize: MainAxisSize.min,
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [
                          Text(
                            statusTitle,
                            key: const ValueKey('connect_status_title'),
                            textAlign: TextAlign.center,
                            style: textTheme.headlineSmall?.copyWith(
                              fontSize: titleFontSize,
                              fontWeight: FontWeight.w500,
                              letterSpacing: -0.2,
                              color: p.ink,
                            ),
                          ),
                          const SizedBox(height: 8),
                          Center(child: subline),
                          SizedBox(height: schemaGap),
                          _SchemaRoutePath(
                            flowing:
                                isConnected && trouble == RouteTrouble.none,
                            busyConnecting: busyConnecting,
                            selectedRouteMode: selectedRouteMode,
                            effectiveIsCdn: effectiveIsCdn,
                            effectiveIsFragment: effectiveIsFragment,
                            activeTarget: activeTarget,
                            effectiveChains: effectiveChains,
                            effectiveCdns: effectiveCdns,
                            effectiveFragments: effectiveFragments,
                            vpnGateServers: vpnGateTests.servers(
                              selectedVpnGateRelay,
                            ),
                            savedBridgeIds: savedBridgeIds,
                            savedCdnIds: savedCdnIds,
                            savedFragmentIds: savedFragmentIds,
                            selectedRouteId: selectedRouteId,
                            configLabel: exitLabel,
                            homeCountry: homeCountry,
                            route: Place(
                              country: routeServer?.country ?? '',
                              cloudflare: routeServer?.cloudflare ?? false,
                            ),
                            exit: exitPlace,
                            boxSize: schemaBoxSize,
                            iconSize: schemaIconSize,
                            onSelectChain: onSelectChain,
                            onSelectCdn: onSelectCdn,
                            onSelectFragment: onSelectFragment,
                            onGoToScan:
                                selectedRouteMode == RouteMode.vpnGate &&
                                    onOpenRoutesForMode != null
                                ? () => onOpenRoutesForMode!(RouteMode.vpnGate)
                                : onGoToScan,
                          ),
                          if (isScanningAny || searching) ...[
                            SizedBox(height: metricGap),
                            Center(
                              child: SizedBox(
                                width: 200,
                                child: ClipRRect(
                                  borderRadius: BorderRadius.circular(2),
                                  child: const SlowProgress(
                                    child: LinearProgressIndicator(
                                      key: ValueKey('connect_scan_progress'),
                                      minHeight: 3,
                                    ),
                                  ),
                                ),
                              ),
                            ),
                          ],
                          if (isConnected) ...[
                            SizedBox(height: metricGap),
                            RepaintBoundary(
                              child: statusListenable != null
                                  ? ValueListenableBuilder<EngineStatus>(
                                      valueListenable: statusListenable!,
                                      builder: (context, liveStatus, _) {
                                        return _BandwidthRow(
                                          downloadBytesPerSec:
                                              liveStatus.downlinkBytesPerSec,
                                          uploadBytesPerSec:
                                              liveStatus.uplinkBytesPerSec,
                                        );
                                      },
                                    )
                                  : _BandwidthRow(
                                      downloadBytesPerSec:
                                          status.downlinkBytesPerSec,
                                      uploadBytesPerSec:
                                          status.uplinkBytesPerSec,
                                    ),
                            ),
                          ],
                          if (trouble != RouteTrouble.none) ...[
                            SizedBox(height: noticeGap),
                            _TroubleNotice(
                              trouble: trouble,
                              search: search,
                              auto: selectedRouteMode == RouteMode.auto,
                              onFindRoute: busyConnecting ? null : onFindRoute,
                            ),
                          ],
                          if (killSwitchLocked) ...[
                            SizedBox(height: noticeGap),
                            _Notice(
                              key: const ValueKey('kill_switch_locked_banner'),
                              color: p.danger,
                              title: selectedBlocked
                                  ? 'Selected apps blocked'
                                  : allBlocked
                                  ? 'All traffic blocked'
                                  : 'Proxy traffic blocked',
                              message:
                                  '${selectedBlocked ? 'The VPN dropped. Your selected apps stay offline until it is back, so nothing they send goes direct. Other apps still work.' : allBlocked ? 'The VPN dropped. Apps stay offline until it is back, so nothing goes direct.' : 'The tunnel dropped, so traffic through chori is blocked instead of going direct.'}'
                                  '${blockedReason(status.error)}',
                              action: allBlocked && onStopBlocking != null
                                  ? Padding(
                                      padding: const EdgeInsets.only(top: 8),
                                      child: OutlinedButton(
                                        key: const ValueKey(
                                          'stop_blocking_button',
                                        ),
                                        onPressed: busyConnecting
                                            ? null
                                            : onStopBlocking,
                                        style: glassButtonStyle(
                                          context,
                                          radius: 10,
                                        ),
                                        child: const Text('Stop blocking'),
                                      ),
                                    )
                                  : null,
                            ),
                          ],
                          if (showError) ...[
                            SizedBox(height: noticeGap),
                            if (conflictPort != null &&
                                onFindAndKillPort != null)
                              _Notice(
                                key: const ValueKey('connect_error_notice'),
                                color: p.danger,
                                title: connectError,
                                message: portConflictDetail.isNotEmpty
                                    ? portConflictDetail
                                    : null,
                                action: Padding(
                                  padding: const EdgeInsets.only(top: 8),
                                  child: Wrap(
                                    spacing: 8,
                                    runSpacing: 6,
                                    crossAxisAlignment:
                                        WrapCrossAlignment.center,
                                    children: [
                                      if (portConflictNeedsAdmin &&
                                          onKillPortAsAdmin != null)
                                        OutlinedButton.icon(
                                          key: const ValueKey(
                                            'kill_port_admin_button',
                                          ),
                                          onPressed:
                                              (busyConnecting ||
                                                  busyFreeingPort)
                                              ? null
                                              : () => onKillPortAsAdmin!(
                                                  conflictPort,
                                                ),
                                          style: glassButtonStyle(
                                            context,
                                            radius: 10,
                                            minHeight: 34,
                                            padding: const EdgeInsets.symmetric(
                                              horizontal: 12,
                                              vertical: 6,
                                            ),
                                          ),
                                          icon: busyFreeingPort
                                              ? const SizedBox(
                                                  width: 14,
                                                  height: 14,
                                                  child:
                                                      CircularProgressIndicator(
                                                        strokeWidth: 1.8,
                                                      ),
                                                )
                                              : const Icon(
                                                  Icons
                                                      .admin_panel_settings_outlined,
                                                  size: 16,
                                                ),
                                          label: Text(
                                            busyFreeingPort
                                                ? 'Stopping & connecting...'
                                                : 'Stop as admin & connect',
                                          ),
                                        )
                                      else
                                        OutlinedButton.icon(
                                          key: const ValueKey(
                                            'find_kill_port_button',
                                          ),
                                          onPressed:
                                              (busyConnecting ||
                                                  busyFreeingPort)
                                              ? null
                                              : () => onFindAndKillPort!(
                                                  conflictPort,
                                                ),
                                          style: glassButtonStyle(
                                            context,
                                            radius: 10,
                                            minHeight: 34,
                                            padding: const EdgeInsets.symmetric(
                                              horizontal: 12,
                                              vertical: 6,
                                            ),
                                          ),
                                          icon: busyFreeingPort
                                              ? const SizedBox(
                                                  width: 14,
                                                  height: 14,
                                                  child:
                                                      CircularProgressIndicator(
                                                        strokeWidth: 1.8,
                                                      ),
                                                )
                                              : const Icon(
                                                  Icons
                                                      .cleaning_services_outlined,
                                                  size: 16,
                                                ),
                                          label: Text(
                                            busyFreeingPort
                                                ? 'Finding & stopping...'
                                                : 'Find & kill process',
                                          ),
                                        ),
                                      if (onGoToSettings != null &&
                                          !busyFreeingPort &&
                                          !busyConnecting)
                                        TextButton(
                                          key: const ValueKey(
                                            'port_error_settings_button',
                                          ),
                                          onPressed: onOpenProxyPortSettings ?? onGoToSettings,
                                          style: TextButton.styleFrom(
                                            minimumSize: const Size(0, 34),
                                            padding: const EdgeInsets.symmetric(
                                              horizontal: 10,
                                              vertical: 6,
                                            ),
                                          ),
                                          child: const Text('Change port'),
                                        ),
                                    ],
                                  ),
                                ),
                              )
                            else
                              _Notice(
                                key: const ValueKey('connect_error_notice'),
                                color: p.danger,
                                title: connectError,
                              ),
                          ],
                        ],
                      ),
                      Padding(
                        padding: EdgeInsets.only(top: dockTopGap),
                        child: Glass(
                          key: const ValueKey('connect_dock'),
                          radius: 24,
                          padding: const EdgeInsets.all(8),
                          child: Column(
                            mainAxisSize: MainAxisSize.min,
                            crossAxisAlignment: CrossAxisAlignment.stretch,
                            children: [
                              if (showMode)
                                Row(
                                  children: [
                                    Expanded(flex: 10, child: routePicker),
                                    const SizedBox(width: 8),
                                    Expanded(
                                      flex: 13,
                                      child: _ModePicker<TunnelMode>(
                                        pickerKey: const ValueKey(
                                          'tunnel_mode_dropdown',
                                        ),
                                        caption: 'Mode',
                                        value: selectedMode,
                                        values: TunnelMode.availableFor(),
                                        labelOf: (m) => m.label,
                                        subtitleOf: (m) => m.subtitle,
                                        iconOf: (m) => switch (m) {
                                          TunnelMode.localProxy =>
                                            Icons.apps_rounded,
                                          TunnelMode.systemProxy =>
                                            Icons.settings_ethernet_rounded,
                                          TunnelMode.selectedApps => Icons.apps_rounded,
                                          TunnelMode.tun =>
                                            Icons.vpn_lock_rounded,
                                        },
                                        enabled: !busyConnecting,
                                        onSelected: onModeChanged,
                                        footerLabel: 'Proxy Port',
                                        footerHint: '$proxyPort',
                                        footerIcon: Icons.tune_rounded,
                                        onFooterSelected:
                                            onOpenProxyPortSettings ??
                                            onGoToSettings,
                                      ),
                                    ),
                                  ],
                                )
                              else
                                routePicker,
                              const SizedBox(height: 8),
                              if (appSelector != null) ...[
                                appSelector!,
                                const SizedBox(height: 8),
                              ],
                              _MainActionButton(
                                disconnecting: disconnecting,
                                busy: busyConnecting &&
                                    !showTorScan &&
                                    !startingHelper,
                                connected: isConnected &&
                                    !showTorScan &&
                                    !startingHelper,
                                scanning: isScanningAny ||
                                    showTorScan ||
                                    startingHelper,
                                cancelSemantics: startingHelper
                                    ? 'Cancel ${selectedRouteMode.label}'
                                    : 'Stop Full Scan',
                                scanAndConnect: activeTarget == null ||
                                    (activeTarget.isTor &&
                                        activeTarget.torMethod.isEmpty),
                                onPressed: showTorScan
                                    ? onStopTor
                                    : (startingHelper
                                        ? onCancelStart
                                        : busyConnecting
                                        ? null
                                        : onToggleConnect),
                              ),
                            ],
                          ),
                        ),
                      ),
                    ],
                  ),
                ),
              ),
            ),
          ),
        );
      },
    );
  }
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

/// Elapsed time for the live tunnel, including time away from the screen.
class _ConnectedClock extends StatefulWidget {
  const _ConnectedClock({required this.connectedAtMs, required this.style});

  final int connectedAtMs;
  final TextStyle style;

  @override
  State<_ConnectedClock> createState() => _ConnectedClockState();
}

class _ConnectedClockState extends State<_ConnectedClock> {
  final int _fallbackStartMs = DateTime.now().millisecondsSinceEpoch;
  Timer? _timer;

  @override
  void initState() {
    super.initState();
    _timer = Timer.periodic(const Duration(seconds: 1), (_) {
      if (mounted) setState(() {});
    });
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final start = widget.connectedAtMs > 0
        ? widget.connectedAtMs
        : _fallbackStartMs;
    final d = Duration(
      milliseconds: math.max(0, DateTime.now().millisecondsSinceEpoch - start),
    );
    String two(int v) => v.toString().padLeft(2, '0');
    final text =
        '${two(d.inHours)}:${two(d.inMinutes.remainder(60))}:${two(d.inSeconds.remainder(60))}';
    return Text(
      text,
      key: const ValueKey('connected_clock'),
      semanticsLabel: 'Connected for $text',
      style: widget.style,
    );
  }
}

class _MainActionButton extends StatelessWidget {
  const _MainActionButton({
    required this.busy,
    this.disconnecting = false,
    required this.connected,
    required this.scanning,
    this.scanAndConnect = false,
    this.cancelSemantics = 'Stop Full Scan',
    required this.onPressed,
  });

  final bool busy;
  final bool disconnecting;
  final bool connected;
  final bool scanning;
  final bool scanAndConnect;
  final String cancelSemantics;
  final VoidCallback? onPressed;

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final bool primary = !connected && !scanning && !busy;
    final String label = disconnecting
        ? 'Disconnecting'
        : busy
        ? (connected ? 'Reconnecting' : 'Connecting')
        : (connected
              ? 'Disconnect'
              : (scanning
                    ? 'Cancel'
                    : (scanAndConnect ? 'Scan and Connect' : 'Connect')));
    final String semantics = disconnecting
        ? 'Disconnecting'
        : connected
        ? 'Turn Off Tunnel'
        : (scanning
              ? cancelSemantics
              : (scanAndConnect ? 'Scan and Connect' : 'Turn On Tunnel'));

    final Color bg = primary ? p.accent : glassFillColor(context);
    final Color fg = primary ? p.onAccent : p.ink;

    return SizedBox(
      height: 52,
      child: ElevatedButton(
        key: const ValueKey('power_connect_button'),
        style: ElevatedButton.styleFrom(
          backgroundColor: bg,
          foregroundColor: fg,
          disabledBackgroundColor: bg,
          disabledForegroundColor: fg.withValues(alpha: 0.7),
          elevation: 0,
          shadowColor: Colors.transparent,
          shape: primary
              ? RoundedRectangleBorder(
                  borderRadius: BorderRadius.circular(16),
                )
              : glassFillShape(context),
          textStyle: Theme.of(context).textTheme.titleMedium
              ?.copyWith(fontWeight: FontWeight.w600),
        ),
        autofocus: TvMode.active,
        // A disabled button loses focus, which would throw a remote user
        // to another control each time they connect.
        onPressed: onPressed ?? (TvMode.active ? () {} : null),
        child: Row(
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            if (busy) ...[
              SizedBox(
                width: 16,
                height: 16,
                child: SlowProgress(
                  child: CircularProgressIndicator(strokeWidth: 2, color: fg),
                ),
              ),
              const SizedBox(width: 10),
            ],
            Flexible(
              child: FittedBox(
                fit: BoxFit.scaleDown,
                child: Text(
                  label,
                  semanticsLabel: semantics,
                  maxLines: 1,
                  softWrap: false,
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _RouteModePicker extends StatelessWidget {
  const _RouteModePicker({
    required this.pickerKey,
    required this.value,
    this.autoPickedLabel,
    required this.enabled,
    required this.effectiveCdns,
    required this.effectiveFragments,
    required this.effectiveChains,
    required this.savedCdnIds,
    required this.savedFragmentIds,
    required this.savedBridgeIds,
    required this.selectedCdnId,
    required this.selectedFragmentId,
    required this.selectedChainId,
    this.cdnScannedAt = 0,
    this.fragmentScannedAt = 0,
    this.bridgeScannedAt = 0,
    this.warpTests = const WarpTests(),
    this.selectedWarpVariant = '',
    this.vpnGateTests = const VpnGateTests(),
    this.selectedVpnGateRelay,
    required this.onSelected,
    required this.onSelectCdn,
    required this.onSelectFragment,
    required this.onSelectChain,
    this.onOpenRoutesForMode,
  });

  final Key pickerKey;
  final RouteMode value;
  final String? autoPickedLabel;
  final bool enabled;
  final List<ProxyChainItem> effectiveCdns;
  final List<ProxyChainItem> effectiveFragments;
  final List<ProxyChainItem> effectiveChains;
  final Set<String> savedCdnIds;
  final Set<String> savedFragmentIds;
  final Set<String> savedBridgeIds;
  final String? selectedCdnId;
  final String? selectedFragmentId;
  final String? selectedChainId;
  final int cdnScannedAt;
  final int fragmentScannedAt;
  final int bridgeScannedAt;
  final WarpTests warpTests;
  final String selectedWarpVariant;
  final VpnGateTests vpnGateTests;
  final VpnGateRelay? selectedVpnGateRelay;
  final ValueChanged<RouteMode>? onSelected;
  final ValueChanged<ProxyChainItem>? onSelectCdn;
  final ValueChanged<ProxyChainItem>? onSelectFragment;
  final ValueChanged<ProxyChainItem>? onSelectChain;
  final ValueChanged<RouteMode>? onOpenRoutesForMode;

  void _openMenu(BuildContext context) {
    final box = context.findRenderObject() as RenderBox?;
    if (box == null || !box.hasSize) return;
    final navigator = Navigator.of(context);
    final overlayBox =
        navigator.overlay?.context.findRenderObject() as RenderBox?;
    final topLeft = box.localToGlobal(Offset.zero, ancestor: overlayBox);
    final buttonRect = topLeft & box.size;

    navigator.push(
      _RouteMenuPopupRoute(
        buttonRect: buttonRect,
        selectedRouteMode: value,
        autoPickedLabel: autoPickedLabel,
        effectiveCdns: effectiveCdns,
        effectiveFragments: effectiveFragments,
        effectiveChains: effectiveChains,
        savedCdnIds: savedCdnIds,
        savedFragmentIds: savedFragmentIds,
        savedBridgeIds: savedBridgeIds,
        selectedCdnId: selectedCdnId,
        selectedFragmentId: selectedFragmentId,
        selectedChainId: selectedChainId,
        cdnScannedAt: cdnScannedAt,
        fragmentScannedAt: fragmentScannedAt,
        bridgeScannedAt: bridgeScannedAt,
        warpTests: warpTests,
        selectedWarpVariant: selectedWarpVariant,
      vpnGateTests: vpnGateTests,
      selectedVpnGateRelay: selectedVpnGateRelay,
        onSelectMode: onSelected,
        onSelectCdn: onSelectCdn,
        onSelectFragment: onSelectFragment,
        onSelectChain: onSelectChain,
        onOpenRoutesForMode: onOpenRoutesForMode,
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;
    final ink2 = glassSecondaryInk(context);
    return Material(
      color: glassFillColor(context),
      shape: glassFillShape(context),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        key: pickerKey,
        borderRadius: BorderRadius.circular(16),
        mouseCursor: enabled
            ? SystemMouseCursors.click
            : SystemMouseCursors.basic,
        overlayColor: glassOverlay(context),
        onTap: enabled ? () => _openMenu(context) : null,
        child: SizedBox(
          height: 44,
          child: Padding(
            padding: const EdgeInsets.only(left: 12, right: 10),
            child: Row(
              children: [
                Text(
                  'Route',
                  style: textTheme.bodyMedium?.copyWith(color: ink2),
                ),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    value.label,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: textTheme.bodyMedium?.copyWith(color: p.ink),
                  ),
                ),
                Icon(Icons.keyboard_arrow_down_rounded, size: 18, color: ink2),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

class _RouteMenuPopupRoute extends PopupRoute<void> {
  _RouteMenuPopupRoute({
    required this.buttonRect,
    required this.selectedRouteMode,
    this.autoPickedLabel,
    required this.effectiveCdns,
    required this.effectiveFragments,
    required this.effectiveChains,
    required this.savedCdnIds,
    required this.savedFragmentIds,
    required this.savedBridgeIds,
    required this.selectedCdnId,
    required this.selectedFragmentId,
    required this.selectedChainId,
    this.cdnScannedAt = 0,
    this.fragmentScannedAt = 0,
    this.bridgeScannedAt = 0,
    this.warpTests = const WarpTests(),
    this.selectedWarpVariant = '',
    this.vpnGateTests = const VpnGateTests(),
    this.selectedVpnGateRelay,
    required this.onSelectMode,
    required this.onSelectCdn,
    required this.onSelectFragment,
    required this.onSelectChain,
    this.onOpenRoutesForMode,
  });

  final Rect buttonRect;
  final RouteMode selectedRouteMode;
  final String? autoPickedLabel;
  final List<ProxyChainItem> effectiveCdns;
  final List<ProxyChainItem> effectiveFragments;
  final List<ProxyChainItem> effectiveChains;
  final Set<String> savedCdnIds;
  final Set<String> savedFragmentIds;
  final Set<String> savedBridgeIds;
  final String? selectedCdnId;
  final String? selectedFragmentId;
  final String? selectedChainId;
  final int cdnScannedAt;
  final int fragmentScannedAt;
  final int bridgeScannedAt;
  final WarpTests warpTests;
  final String selectedWarpVariant;
  final VpnGateTests vpnGateTests;
  final VpnGateRelay? selectedVpnGateRelay;
  final ValueChanged<RouteMode>? onSelectMode;
  final ValueChanged<ProxyChainItem>? onSelectCdn;
  final ValueChanged<ProxyChainItem>? onSelectFragment;
  final ValueChanged<ProxyChainItem>? onSelectChain;
  final ValueChanged<RouteMode>? onOpenRoutesForMode;

  @override
  Color? get barrierColor => Colors.transparent;

  @override
  bool get barrierDismissible => true;

  @override
  String? get barrierLabel => 'Dismiss';

  @override
  Duration get transitionDuration => const Duration(milliseconds: 150);

  @override
  Widget buildPage(
    BuildContext context,
    Animation<double> animation,
    Animation<double> secondaryAnimation,
  ) {
    return FadeTransition(
      opacity: CurvedAnimation(parent: animation, curve: Curves.easeOut),
      child: _RouteMenuOverlay(
        buttonRect: buttonRect,
        selectedRouteMode: selectedRouteMode,
        autoPickedLabel: autoPickedLabel,
        effectiveCdns: effectiveCdns,
        effectiveFragments: effectiveFragments,
        effectiveChains: effectiveChains,
        savedCdnIds: savedCdnIds,
        savedFragmentIds: savedFragmentIds,
        savedBridgeIds: savedBridgeIds,
        selectedCdnId: selectedCdnId,
        selectedFragmentId: selectedFragmentId,
        selectedChainId: selectedChainId,
        cdnScannedAt: cdnScannedAt,
        fragmentScannedAt: fragmentScannedAt,
        bridgeScannedAt: bridgeScannedAt,
        warpTests: warpTests,
        selectedWarpVariant: selectedWarpVariant,
      vpnGateTests: vpnGateTests,
      selectedVpnGateRelay: selectedVpnGateRelay,
        onSelectMode: onSelectMode,
        onSelectCdn: onSelectCdn,
        onSelectFragment: onSelectFragment,
        onSelectChain: onSelectChain,
        onOpenRoutesForMode: onOpenRoutesForMode,
      ),
    );
  }
}

class _RouteMenuOverlay extends StatefulWidget {
  const _RouteMenuOverlay({
    required this.buttonRect,
    required this.selectedRouteMode,
    this.autoPickedLabel,
    required this.effectiveCdns,
    required this.effectiveFragments,
    required this.effectiveChains,
    required this.savedCdnIds,
    required this.savedFragmentIds,
    required this.savedBridgeIds,
    required this.selectedCdnId,
    required this.selectedFragmentId,
    required this.selectedChainId,
    this.cdnScannedAt = 0,
    this.fragmentScannedAt = 0,
    this.bridgeScannedAt = 0,
    this.warpTests = const WarpTests(),
    this.selectedWarpVariant = '',
    this.vpnGateTests = const VpnGateTests(),
    this.selectedVpnGateRelay,
    required this.onSelectMode,
    required this.onSelectCdn,
    required this.onSelectFragment,
    required this.onSelectChain,
    this.onOpenRoutesForMode,
  });

  final Rect buttonRect;
  final RouteMode selectedRouteMode;
  final String? autoPickedLabel;
  final List<ProxyChainItem> effectiveCdns;
  final List<ProxyChainItem> effectiveFragments;
  final List<ProxyChainItem> effectiveChains;
  final Set<String> savedCdnIds;
  final Set<String> savedFragmentIds;
  final Set<String> savedBridgeIds;
  final String? selectedCdnId;
  final String? selectedFragmentId;
  final String? selectedChainId;
  final int cdnScannedAt;
  final int fragmentScannedAt;
  final int bridgeScannedAt;
  final WarpTests warpTests;
  final String selectedWarpVariant;
  final VpnGateTests vpnGateTests;
  final VpnGateRelay? selectedVpnGateRelay;
  final ValueChanged<RouteMode>? onSelectMode;
  final ValueChanged<ProxyChainItem>? onSelectCdn;
  final ValueChanged<ProxyChainItem>? onSelectFragment;
  final ValueChanged<ProxyChainItem>? onSelectChain;
  final ValueChanged<RouteMode>? onOpenRoutesForMode;

  @override
  State<_RouteMenuOverlay> createState() => _RouteMenuOverlayState();
}

class _RouteMenuOverlayState extends State<_RouteMenuOverlay>
    with SingleTickerProviderStateMixin {
  static const Duration _slideDuration = Duration(milliseconds: 220);

  late RouteMode _selectedRouteMode;
  RouteMode? _submenuMode;
  late final AnimationController _slideController;
  late final Animation<double> _slideAnimation;
  final ScrollController _submenuScrollController = ScrollController();

  @override
  void initState() {
    super.initState();
    _selectedRouteMode = widget.selectedRouteMode;
    _slideController = AnimationController(
      vsync: this,
      duration: _slideDuration,
    );
    _slideAnimation = CurvedAnimation(
      parent: _slideController,
      curve: Curves.easeInOutCubic,
    );
  }

  @override
  void dispose() {
    _slideController.dispose();
    _submenuScrollController.dispose();
    super.dispose();
  }

  int _countFor(RouteMode mode) => switch (mode) {
    RouteMode.warp => widget.warpTests.working.length,
    RouteMode.vpnGate => widget.vpnGateTests.working.length,
    RouteMode.psiphon || RouteMode.tor => 0,
    RouteMode.auto =>
      widget.effectiveCdns.length +
          widget.effectiveFragments.length +
          widget.effectiveChains.length,
    RouteMode.cdn => widget.effectiveCdns.length,
    RouteMode.fragment => widget.effectiveFragments.length,
    RouteMode.bridge => widget.effectiveChains.length,
  };

  List<ProxyChainItem> _itemsFor(RouteMode mode) => switch (mode) {
    RouteMode.auto || RouteMode.psiphon || RouteMode.tor => const [],
    RouteMode.warp => widget.warpTests.working
      ..sort((a, b) => b.speedBytesPerSec.compareTo(a.speedBytesPerSec)),
    RouteMode.vpnGate => widget.vpnGateTests.working,
    RouteMode.cdn => widget.effectiveCdns,
    RouteMode.fragment => widget.effectiveFragments,
    RouteMode.bridge => widget.effectiveChains,
  };

  Set<String> _savedIdsFor(RouteMode mode) => switch (mode) {
    RouteMode.auto ||
    RouteMode.warp ||
    RouteMode.psiphon ||
    RouteMode.vpnGate ||
    RouteMode.tor => const {},
    RouteMode.cdn => widget.savedCdnIds,
    RouteMode.fragment => widget.savedFragmentIds,
    RouteMode.bridge => widget.savedBridgeIds,
  };

  int _scannedAtFor(RouteMode mode) => switch (mode) {
    RouteMode.auto || RouteMode.psiphon || RouteMode.tor => 0,
    RouteMode.warp => widget.warpTests.testedAt,
    RouteMode.vpnGate => widget.vpnGateTests.testedAt,
    RouteMode.cdn => widget.cdnScannedAt,
    RouteMode.fragment => widget.fragmentScannedAt,
    RouteMode.bridge => widget.bridgeScannedAt,
  };

  String? _selectedIdFor(RouteMode mode) {
    if (_selectedRouteMode != mode) return null;
    if (mode == RouteMode.warp) {
      return _idOf(ProxyChainItem.warpRoute(widget.selectedWarpVariant));
    }
    if (mode == RouteMode.vpnGate) {
      return _idOf(ProxyChainItem.vpnGateRoute([?widget.selectedVpnGateRelay]));
    }
    final items = _itemsFor(mode);
    final explicit = switch (mode) {
      RouteMode.auto ||
    RouteMode.warp ||
    RouteMode.psiphon ||
    RouteMode.vpnGate ||
    RouteMode.tor => null,
      RouteMode.cdn => widget.selectedCdnId,
      RouteMode.fragment => widget.selectedFragmentId,
      RouteMode.bridge => widget.selectedChainId,
    };
    if (explicit != null && items.any((c) => c.hop.id == explicit)) {
      return explicit;
    }
    return items.isNotEmpty ? items.first.hop.id : null;
  }

  static bool _hasSubmenu(RouteMode mode) =>
      mode == RouteMode.warp ||
      mode == RouteMode.vpnGate ||
      (mode != RouteMode.auto && !mode.isManaged);

  void _onModeRowTap(RouteMode mode) {
    if (!_hasSubmenu(mode)) {
      Navigator.of(context).pop();
      widget.onSelectMode?.call(mode);
      return;
    }
    setState(() {
      _submenuMode = mode;
    });
    if (_submenuScrollController.hasClients) {
      _submenuScrollController.jumpTo(0);
    }
    _slideController.forward(from: _slideController.value);
  }

  void _goBackToModes() {
    _slideController.reverse();
  }

  void _openRoutesFor(RouteMode mode) {
    Navigator.of(context).pop();
    widget.onOpenRoutesForMode?.call(mode);
  }

  String _pluralHeaderLabel(RouteMode mode) => switch (mode) {
    RouteMode.warp ||
    RouteMode.psiphon ||
    RouteMode.tor ||
    RouteMode.auto => mode.label,
    RouteMode.vpnGate => 'VPN Gate servers',
    RouteMode.cdn => 'CDNs',
    RouteMode.fragment => 'Fragments',
    RouteMode.bridge => 'Bridges',
  };

  void _selectSubmenuItem(RouteMode mode, ProxyChainItem item) {
    Navigator.of(context).pop();
    switch (mode) {
      case RouteMode.cdn:
        widget.onSelectCdn?.call(item);
      case RouteMode.fragment:
        widget.onSelectFragment?.call(item);
      case RouteMode.bridge || RouteMode.warp || RouteMode.vpnGate:
        widget.onSelectChain?.call(item);
      case RouteMode.auto:
      case RouteMode.psiphon:
      case RouteMode.tor:
        break;
    }
  }

  @override
  Widget build(BuildContext context) {
    final media = MediaQuery.of(context);
    final pad = media.padding;

    return LayoutBuilder(
      builder: (context, constraints) {
        final double screenW = constraints.maxWidth.isFinite
            ? constraints.maxWidth
            : media.size.width;
        final double screenH = constraints.maxHeight.isFinite
            ? constraints.maxHeight
            : media.size.height;

        // buttonRect sits inside connect_dock (8px padding); 16px above buttonRect.top
        // leaves an 8px gap between the popup and connect_dock matching dock spacing.
        final double rawBottom = screenH - widget.buttonRect.top + 16.0;
        final double minBottom = 12.0 + pad.bottom;
        final double maxBottom = math.max(
          minBottom,
          screenH - 12.0 - pad.top - 120.0,
        );
        final double bottom = rawBottom.clamp(minBottom, maxBottom);
        final double availH = math.max(
          120.0,
          screenH - bottom - 12.0 - pad.top,
        );

        final double left = widget.buttonRect.left.clamp(
          12.0,
          math.max(12.0, screenW - 220.0),
        );
        final double maxWidth = math.max(
          180.0,
          math.min(360.0, screenW - 12.0 - left),
        );
        final double minWidth = math.min(widget.buttonRect.width, maxWidth);
        final double maxPage2H = math.min(280.0, availH);

        return Stack(
          children: [
            Positioned(
              left: left,
              bottom: bottom,
              child: Material(
                type: MaterialType.transparency,
                child: Glass(
                  key: const ValueKey('route_mode_menu'),
                  radius: 20,
                  padding: const EdgeInsets.all(6),
                  child: AnimatedBuilder(
                    animation: _slideController,
                    builder: (context, _) {
                      final double progress = _slideAnimation.value;
                      final bool showPage1 =
                          progress < 1.0 ||
                          _slideController.status == AnimationStatus.reverse;
                      final bool showPage2 =
                          _submenuMode != null &&
                          (progress > 0.0 ||
                              _slideController.status ==
                                  AnimationStatus.forward);

                      return _SlidingRoutePages(
                        progress: progress,
                        hasPage1: showPage1,
                        hasPage2: showPage2,
                        page1: showPage1
                            ? _buildModesPage(
                                context,
                                key: const ValueKey('route_page_modes'),
                                minWidth: minWidth,
                                maxWidth: maxWidth,
                                maxHeight: availH,
                              )
                            : const SizedBox.shrink(),
                        page2: showPage2
                            ? _buildSubmenuPage(
                                context,
                                _submenuMode!,
                                key: ValueKey(
                                  'route_page_${_submenuMode!.name}',
                                ),
                                minWidth: minWidth,
                                maxWidth: maxWidth,
                                maxHeight: maxPage2H,
                              )
                            : const SizedBox.shrink(),
                      );
                    },
                  ),
                ),
              ),
            ),
          ],
        );
      },
    );
  }

  Widget _buildModesPage(
    BuildContext context, {
    required Key key,
    required double minWidth,
    required double maxWidth,
    required double maxHeight,
  }) {
    return ConstrainedBox(
      key: key,
      constraints: BoxConstraints(
        minWidth: minWidth,
        maxWidth: maxWidth,
        maxHeight: maxHeight,
      ),
      child: IntrinsicWidth(
        child: SingleChildScrollView(
          primary: false,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              for (final mode in RouteMode.values)
                if (mode != RouteMode.tor || kTorSupported) ...[
                  if (mode != RouteMode.auto) const SizedBox(height: 2),
                  _buildModeRow(context, mode),
                ],
            ],
          ),
        ),
      ),
    );
  }

  Widget _buildModeRow(BuildContext context, RouteMode mode) {
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;
    final ink2 = glassSecondaryInk(context);
    final bool selected = mode == _selectedRouteMode;
    final int count = _countFor(mode);
    final bool showAutoSubtitle =
        mode == RouteMode.auto &&
        widget.autoPickedLabel != null &&
        widget.autoPickedLabel!.isNotEmpty;

    return GlassMenuRow(
      key: ValueKey('route_mode_option_${mode.name}'),
      label: mode.label,
      subtitle: showAutoSubtitle ? widget.autoPickedLabel : null,
      subtitleMono: showAutoSubtitle,
      icon: mode.icon,
      selected: selected,
      showCheck: false,
      labelWeight: mode == RouteMode.auto ? FontWeight.w700 : null,
      labelTrailing: mode == RouteMode.auto
          ? Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                Text(
                  'Recommended',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: textTheme.bodySmall?.copyWith(
                    color: p.success,
                    fontWeight: FontWeight.w500,
                  ),
                ),
                const SizedBox(width: 4),
                const VerifiedCheckFillIcon(size: 14, color: Color(0xFF0095F6)),
              ],
            )
          : null,
      trailing: !_hasSubmenu(mode)
          ? null
          : Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                const SizedBox(width: 8),
                Text(
                  '$count',
                  style: choriMono(textTheme.bodySmall).copyWith(color: ink2),
                ),
                const SizedBox(width: 6),
                Icon(
                  Icons.chevron_right_rounded,
                  size: 18,
                  color: count > 0 ? ink2 : ink2.withValues(alpha: 0.4),
                ),
              ],
            ),
      onTap: () => _onModeRowTap(mode),
    );
  }

  Widget _buildSubmenuPage(
    BuildContext context,
    RouteMode mode, {
    required Key key,
    required double minWidth,
    required double maxWidth,
    required double maxHeight,
  }) {
    final p = ChoriTheme.paletteOf(context);
    final edge = glassFillEdge(context);
    final bool isCdn = mode == RouteMode.cdn;
    final items = _itemsFor(mode);
    final savedIds = _savedIdsFor(mode);
    final selectedId = _selectedIdFor(mode);

    final saved = items.where((c) => savedIds.contains(c.hop.id)).toList();
    final other = items.where((c) => !savedIds.contains(c.hop.id)).toList();
    final String scannedTitle =
        formatScannedRelativeLabel(_scannedAtFor(mode), other) ?? 'Scanned';

    final List<Widget> rows = [
      if (mode == RouteMode.vpnGate)
        GlassMenuRow(
          key: const ValueKey('route_submenu_item_managed-vpngate'),
          label: 'Fastest server',
          icon: mode.icon,
          selected: selectedId == _idOf(ProxyChainItem.vpnGate),
          showCheck: false,
          onTap: () => _selectSubmenuItem(mode, ProxyChainItem.vpnGate),
        ),
    ];
    Widget buildItemRow(ProxyChainItem item, {required bool isSaved}) {
      final bool isSelected = _idOf(item) == selectedId;
      final String titleText = isCdn
          ? item.hop.address
          : item.label;
      final String speed = item.speedBytesPerSec > 0
          ? formatBandwidth(item.speedBytesPerSec)
          : '—';
      final String speedText = item.isVpnGate ? _relaySummary(item) : speed;

      return GlassMenuRow(
        key: ValueKey('route_submenu_item_${_idOf(item)}'),
        label: titleText,
        subtitle: speedText,
        subtitleMono: true,
        icon: mode.icon,
        country: item.server.country,
        cloudflare: item.server.cloudflare,
        mono: true,
        selected: isSelected,
        showCheck: false,
        trailing: isSaved
            ? Icon(
                Icons.bookmark_rounded,
                size: 16,
                color: isSelected ? p.ink : p.accent,
              )
            : null,
        onTap: () => _selectSubmenuItem(mode, item),
      );
    }

    if (saved.isNotEmpty) {
      rows.add(
        const RouteSectionLabel(
          'Saved',
          padding: EdgeInsets.fromLTRB(12, 4, 12, 6),
        ),
      );
      for (int i = 0; i < saved.length; i++) {
        if (i > 0) rows.add(const SizedBox(height: 2));
        rows.add(buildItemRow(saved[i], isSaved: true));
      }
    }
    if (other.isNotEmpty) {
      rows.add(
        RouteSectionLabel(
          scannedTitle,
          padding: EdgeInsets.fromLTRB(12, saved.isNotEmpty ? 12 : 4, 12, 6),
        ),
      );
      for (int i = 0; i < other.length; i++) {
        if (i > 0) rows.add(const SizedBox(height: 2));
        rows.add(buildItemRow(other[i], isSaved: false));
      }
    }
    if (rows.isEmpty) {
      rows.add(
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 16),
          child: Text(
            mode == RouteMode.warp
                ? 'No WARP options yet'
                : 'No ${_pluralHeaderLabel(mode).toLowerCase()} yet',
            style: Theme.of(context).textTheme.bodySmall
                ?.copyWith(color: glassSecondaryInk(context)),
          ),
        ),
      );
    }

    return ConstrainedBox(
      key: key,
      constraints: BoxConstraints(
        minWidth: minWidth,
        maxWidth: maxWidth,
        maxHeight: maxHeight,
      ),
      child: IntrinsicWidth(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            _buildSubmenuHeader(context, mode),
            Padding(
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 4),
              child: Divider(height: 1, thickness: 1, color: edge),
            ),
            Flexible(
              child: Scrollbar(
                controller: _submenuScrollController,
                thumbVisibility: true,
                thickness: 4,
                radius: const Radius.circular(4),
                child: ScrollConfiguration(
                  behavior: ScrollConfiguration.of(context)
                      .copyWith(scrollbars: false),
                  child: SingleChildScrollView(
                    controller: _submenuScrollController,
                    primary: false,
                    padding: const EdgeInsets.only(right: 8, bottom: 2),
                    child: Column(
                      mainAxisSize: MainAxisSize.min,
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: rows,
                    ),
                  ),
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildSubmenuHeader(BuildContext context, RouteMode mode) {
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;
    final ink2 = glassSecondaryInk(context);
    return SizedBox(
      height: 44,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 6),
        child: Row(
          children: [
            DecoratedBox(
              decoration: glassFillDecoration(context, radius: 999),
              child: Material(
                type: MaterialType.transparency,
                shape: const CircleBorder(),
                clipBehavior: Clip.antiAlias,
                child: Tooltip(
                  message: 'Back',
                  child: InkWell(
                    key: const ValueKey('route_submenu_back_button'),
                    customBorder: const CircleBorder(),
                    mouseCursor: SystemMouseCursors.click,
                    overlayColor: glassOverlay(context),
                    onTap: _goBackToModes,
                    child: SizedBox(
                      width: 34,
                      height: 34,
                      child: Center(
                        child: Icon(
                          Icons.arrow_back_rounded,
                          size: 18,
                          color: p.ink,
                        ),
                      ),
                    ),
                  ),
                ),
              ),
            ),
            const SizedBox(width: 10),
            Expanded(
              child: Text(
                _pluralHeaderLabel(mode),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: textTheme.bodyMedium?.copyWith(
                  color: p.ink,
                  fontWeight: FontWeight.w600,
                ),
              ),
            ),
            const SizedBox(width: 8),
            Material(
              type: MaterialType.transparency,
              shape: const CircleBorder(),
              clipBehavior: Clip.antiAlias,
              child: Tooltip(
                message: 'Open in Routes',
                child: InkWell(
                  key: const ValueKey('route_submenu_open_routes_button'),
                  customBorder: const CircleBorder(),
                  mouseCursor: SystemMouseCursors.click,
                  overlayColor: glassOverlay(context),
                  onTap: () => _openRoutesFor(mode),
                  child: SizedBox(
                    width: 34,
                    height: 34,
                    child: Center(
                      child: Icon(
                        Icons.open_in_new_rounded,
                        size: 17,
                        color: ink2,
                      ),
                    ),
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

/// Lays out [page1] and [page2] side-by-side so they push each other
/// edge-to-edge while keeping [page2] at least as wide as [page1] and
/// interpolating the container size in lockstep.
class _SlidingRoutePages extends MultiChildRenderObjectWidget {
  _SlidingRoutePages({
    required this.progress,
    required this.hasPage1,
    required this.hasPage2,
    required Widget page1,
    required Widget page2,
  }) : super(children: [page1, page2]);

  final double progress;
  final bool hasPage1;
  final bool hasPage2;

  @override
  RenderObject createRenderObject(BuildContext context) =>
      _RenderSlidingRoutePages(
        progress: progress,
        hasPage1: hasPage1,
        hasPage2: hasPage2,
      );

  @override
  void updateRenderObject(
    BuildContext context,
    _RenderSlidingRoutePages renderObject,
  ) {
    renderObject
      ..progress = progress
      ..hasPage1 = hasPage1
      ..hasPage2 = hasPage2;
  }
}

class _SlidingPageParentData extends ContainerBoxParentData<RenderBox> {}

class _RenderSlidingRoutePages extends RenderBox
    with
        ContainerRenderObjectMixin<RenderBox, _SlidingPageParentData>,
        RenderBoxContainerDefaultsMixin<RenderBox, _SlidingPageParentData> {
  _RenderSlidingRoutePages({
    required double progress,
    required bool hasPage1,
    required bool hasPage2,
  }) : _progress = progress,
       _hasPage1 = hasPage1,
       _hasPage2 = hasPage2;

  double _progress;
  bool _hasPage1;
  bool _hasPage2;
  double? _lastPage1Width;

  double get progress => _progress;
  set progress(double value) {
    if (_progress == value) return;
    _progress = value;
    markNeedsLayout();
  }

  bool get hasPage1 => _hasPage1;
  set hasPage1(bool value) {
    if (_hasPage1 == value) return;
    _hasPage1 = value;
    markNeedsLayout();
  }

  bool get hasPage2 => _hasPage2;
  set hasPage2(bool value) {
    if (_hasPage2 == value) return;
    _hasPage2 = value;
    markNeedsLayout();
  }

  @override
  void setupParentData(RenderBox child) {
    if (child.parentData is! _SlidingPageParentData) {
      child.parentData = _SlidingPageParentData();
    }
  }

  BoxConstraints _page2Constraints(BoxConstraints constraints, double page1W) {
    final double minW = constraints.constrainWidth(
      math.max(constraints.minWidth, page1W),
    );
    return constraints.copyWith(minWidth: minW);
  }

  @override
  Size computeDryLayout(BoxConstraints constraints) {
    final RenderBox? p1 = firstChild;
    final RenderBox? p2 = p1 == null ? null : childAfter(p1);
    final Size s1 = _hasPage1 && p1 != null
        ? p1.getDryLayout(constraints)
        : Size.zero;
    final double refPage1W = _hasPage1 ? s1.width : (_lastPage1Width ?? 0.0);
    final Size s2 = _hasPage2 && p2 != null
        ? p2.getDryLayout(_page2Constraints(constraints, refPage1W))
        : Size.zero;

    if (_hasPage1 && _hasPage2) {
      final double w = ui.lerpDouble(s1.width, s2.width, _progress)!;
      final double h = ui.lerpDouble(s1.height, s2.height, _progress)!;
      return constraints.constrain(Size(w, h));
    }
    if (_hasPage2) return constraints.constrain(s2);
    if (_hasPage1) return constraints.constrain(s1);
    return constraints.smallest;
  }

  @override
  void performLayout() {
    final RenderBox? p1 = firstChild;
    final RenderBox? p2 = p1 == null ? null : childAfter(p1);
    if (p1 == null || p2 == null) {
      size = constraints.smallest;
      return;
    }

    p1.layout(constraints, parentUsesSize: true);
    final Size s1 = _hasPage1 ? p1.size : Size.zero;
    if (_hasPage1) {
      _lastPage1Width = s1.width;
    }
    final double refPage1W = _hasPage1 ? s1.width : (_lastPage1Width ?? 0.0);

    p2.layout(
      _hasPage2 ? _page2Constraints(constraints, refPage1W) : constraints,
      parentUsesSize: true,
    );
    final Size s2 = _hasPage2 ? p2.size : Size.zero;

    final double w;
    final double h;
    if (_hasPage1 && _hasPage2) {
      w = ui.lerpDouble(s1.width, s2.width, _progress)!;
      h = ui.lerpDouble(s1.height, s2.height, _progress)!;
    } else if (_hasPage2) {
      w = s2.width;
      h = s2.height;
    } else {
      w = s1.width;
      h = s1.height;
    }
    size = constraints.constrain(Size(w, h));

    (p1.parentData! as _SlidingPageParentData).offset = Offset(
      -_progress * refPage1W,
      0,
    );
    (p2.parentData! as _SlidingPageParentData).offset = Offset(
      (1.0 - _progress) * refPage1W,
      0,
    );
  }

  @override
  bool hitTestChildren(BoxHitTestResult result, {required Offset position}) {
    final RenderBox? p1 = firstChild;
    final RenderBox? p2 = p1 == null ? null : childAfter(p1);
    if (_hasPage1 && _progress == 0.0 && p1 != null) {
      final pd = p1.parentData! as _SlidingPageParentData;
      return result.addWithPaintOffset(
        offset: pd.offset,
        position: position,
        hitTest: (result, transformed) =>
            p1.hitTest(result, position: transformed),
      );
    }
    if (_hasPage2 && _progress == 1.0 && p2 != null) {
      final pd = p2.parentData! as _SlidingPageParentData;
      return result.addWithPaintOffset(
        offset: pd.offset,
        position: position,
        hitTest: (result, transformed) =>
            p2.hitTest(result, position: transformed),
      );
    }
    return false;
  }

  @override
  void paint(PaintingContext context, Offset offset) {
    final RenderBox? p1 = firstChild;
    final RenderBox? p2 = p1 == null ? null : childAfter(p1);
    context.pushClipRRect(
      needsCompositing,
      offset,
      Offset.zero & size,
      RRect.fromRectAndRadius(Offset.zero & size, const Radius.circular(14)),
      (context, offset) {
        if (_hasPage1 && p1 != null && _progress < 1.0) {
          final pd1 = p1.parentData! as _SlidingPageParentData;
          context.paintChild(p1, offset + pd1.offset);
        }
        if (_hasPage2 && p2 != null && _progress > 0.0) {
          final pd2 = p2.parentData! as _SlidingPageParentData;
          context.paintChild(p2, offset + pd2.offset);
        }
      },
    );
  }
}

/// The WARP variants share one hop, and so do the VPN Gate servers.
String _idOf(ProxyChainItem item) => item.isWarp || item.isVpnGate
    ? '${item.hop.id}-${item.variant}'
    : item.hop.id;

/// The address, protocol and speed of a VPN Gate server.
String _relaySummary(ProxyChainItem item) => [
  item.server.text,
  if (item.speedBytesPerSec > 0) formatBandwidth(item.speedBytesPerSec),
].join(' · ');

List<GlassMenuItem<String>> _buildRouteMenuOptions({
  required List<ProxyChainItem> items,
  required Set<String> savedIds,
  required RouteMode mode,
  required String? selectedRouteId,
  required Color accentColor,
}) {
  GlassMenuOption<String> buildOption(
    ProxyChainItem c, {
    required bool isSaved,
  }) {
    final bool isCdn = mode == RouteMode.cdn;
    final String primaryTitle = isCdn ? c.hop.address : c.label;
    final String titleText = c.failed
        ? primaryTitle
        : c.speedBytesPerSec > 0
        ? '$primaryTitle (${formatBandwidth(c.speedBytesPerSec)} · ${c.chainDelayMs} ms)'
        : '$primaryTitle (${c.chainDelayMs} ms)';
    final String subtitleText = isCdn ? c.label : c.server.text;
    return GlassMenuOption<String>(
      value: c.hop.id,
      label: titleText,
      subtitle: subtitleText.isEmpty ? null : subtitleText,
      selected: c.hop.id == selectedRouteId,
      mono: true,
      country: c.server.country,
      cloudflare: c.server.cloudflare,
      icon: mode.icon,
      trailing: isSaved
          ? Icon(Icons.bookmark_rounded, size: 16, color: accentColor)
          : null,
    );
  }

  final saved = items.where((c) => savedIds.contains(c.hop.id)).toList();
  final other = items.where((c) => !savedIds.contains(c.hop.id)).toList();
  return [
    ...saved.map((c) => buildOption(c, isSaved: true)),
    if (saved.isNotEmpty && other.isNotEmpty) const GlassMenuGap<String>(),
    ...other.map((c) => buildOption(c, isSaved: false)),
  ];
}

class _ModePickerFooterValue {
  const _ModePickerFooterValue();
}

class _ModePicker<T extends Object> extends StatelessWidget {
  const _ModePicker({
    required this.pickerKey,
    required this.caption,
    required this.value,
    required this.values,
    required this.labelOf,
    required this.enabled,
    required this.onSelected,
    this.subtitleOf,
    this.hintOf,
    this.iconOf,
    this.footerLabel,
    this.footerHint,
    this.footerIcon,
    this.onFooterSelected,
  });

  final Key pickerKey;
  final String caption;
  final T value;
  final List<T> values;
  final String Function(T) labelOf;
  final String? Function(T)? subtitleOf;
  final bool enabled;
  final ValueChanged<T>? onSelected;

  /// Optional quiet note shown after an option in the open menu.
  final String? Function(T)? hintOf;
  final IconData? Function(T)? iconOf;
  final String? footerLabel;
  final String? footerHint;
  final IconData? footerIcon;
  final VoidCallback? onFooterSelected;

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;
    final ink2 = glassSecondaryInk(context);
    final bool hasFooter = footerLabel != null;
    final menuItems = <GlassMenuItem<Object>>[
      for (final v in values) ...[
        if (v == TunnelMode.localProxy)
          const GlassMenuHeading<Object>('Proxy', divider: true),
        if (v == TunnelMode.tun)
          const GlassMenuHeading<Object>('VPN', divider: true),
        GlassMenuOption<Object>(
          value: v,
          label: labelOf(v),
          subtitle: subtitleOf?.call(v),
          hint: hintOf?.call(v),
          icon: iconOf?.call(v),
          selected: v == value,
        ),
      ],
      if (hasFooter) ...[
        const GlassMenuGap<Object>(),
        GlassMenuOption<Object>(
          value: const _ModePickerFooterValue(),
          label: footerLabel!,
          hint: footerHint,
          icon: footerIcon,
          enabled: onFooterSelected != null,
        ),
      ],
    ];
    final menu = GlassMenu<Object>(items: menuItems);
    return Material(
      color: glassFillColor(context),
      shape: glassFillShape(context),
      clipBehavior: Clip.antiAlias,
      child: PopupMenuButton<Object>(
        key: pickerKey,
        enabled: enabled,
        tooltip: '',
        initialValue: value,
        position: PopupMenuPosition.over,
        // Open upward so the menu rises above the dock instead of covering
        // it and the tab bar: its full height plus an 8px gap.
        offset: Offset(0, -(menu.heightIn(context) + 8)),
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
        onSelected: (selected) {
          if (selected is _ModePickerFooterValue) {
            onFooterSelected?.call();
          } else if (selected is T) {
            onSelected?.call(selected);
          }
        },
        itemBuilder: (context) => [menu],
        child: MouseRegion(
          cursor: enabled ? SystemMouseCursors.click : SystemMouseCursors.basic,
          child: SizedBox(
            height: 44,
            child: Padding(
              padding: const EdgeInsets.only(left: 12, right: 10),
              child: Row(
                children: [
                  Text(
                    caption,
                    style: textTheme.bodyMedium?.copyWith(color: ink2),
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      labelOf(value),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: textTheme.bodyMedium?.copyWith(color: p.ink),
                    ),
                  ),
                  Icon(
                    Icons.keyboard_arrow_down_rounded,
                    size: 18,
                    color: ink2,
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// The bracketed cause from the core's blocked message, on its own line.
/// Shortened because the deck does not scroll.
@visibleForTesting
String blockedReason(String error) {
  final cause = RegExp(
    r'\((.+)\) — (?:(?:app proxy|all) traffic|your selected apps)',
  ).firstMatch(error)?.group(1);
  if (cause == null) return '';
  return '\nReason: ${cause.length > 90 ? '${cause.substring(0, 89)}…' : cause}';
}

/// Says why nothing loads and what chori does about it.
class _TroubleNotice extends StatelessWidget {
  const _TroubleNotice({
    required this.trouble,
    required this.search,
    required this.auto,
    required this.onFindRoute,
  });

  final RouteTrouble trouble;
  final RouteSearch? search;
  final bool auto;
  final VoidCallback? onFindRoute;

  @override
  Widget build(BuildContext context) {
    final method = search?.method;
    final nextAt = search?.nextAt;
    final (title, message, button) = switch (trouble) {
      RouteTrouble.offline => (
        'Your internet is down',
        'time.ir and digikala.com do not open either, so the route is not the '
            'problem. chori keeps it and waits for your internet.',
        null,
      ),
      _ => (
        trouble == RouteTrouble.weak
            ? 'Almost no data gets through this route'
            : 'No data gets through this route',
        !auto
            ? 'Your internet works. chori does not change a route you picked. '
                  'Auto looks for one that works.'
            : nextAt != null
            ? 'Your internet works, but chori found no other route that does. '
                  'It tries again at ${_clockTime(nextAt)}.'
            : 'Your internet works, so chori is looking for a new route. '
                  '${method == null ? 'Your scan is still running.' : 'Testing ${method.label} now.'}',
        !auto
            ? 'Switch to Auto'
            : nextAt != null
            ? 'Try now'
            : null,
      ),
    };
    return Semantics(
      liveRegion: true,
      child: _Notice(
        key: const ValueKey('route_trouble_notice'),
        color: ChoriTheme.paletteOf(context).warning,
        title: title,
        message: message,
        action: button == null || onFindRoute == null
            ? null
            : Padding(
                padding: const EdgeInsets.only(top: 8),
                child: OutlinedButton(
                  key: const ValueKey('find_route_button'),
                  onPressed: onFindRoute,
                  style: glassButtonStyle(context, radius: 10),
                  child: Text(button),
                ),
              ),
      ),
    );
  }

  static String _clockTime(DateTime time) =>
      '${time.hour.toString().padLeft(2, '0')}:'
      '${time.minute.toString().padLeft(2, '0')}';
}

class _Notice extends StatelessWidget {
  const _Notice({
    super.key,
    required this.color,
    required this.title,
    this.message,
    this.action,
  });

  final Color color;
  final String title;
  final String? message;
  final Widget? action;

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;
    return Container(
      padding: const EdgeInsets.fromLTRB(14, 12, 12, 12),
      decoration: BoxDecoration(
        color: p.surface,
        borderRadius: BorderRadius.circular(12),
        border: Border.all(color: p.border),
      ),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Padding(
            padding: const EdgeInsets.only(top: 6),
            child: Container(
              width: 8,
              height: 8,
              decoration: BoxDecoration(color: color, shape: BoxShape.circle),
            ),
          ),
          const SizedBox(width: 10),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                _LongText(
                  title,
                  maxLines: 4,
                  style: textTheme.bodyMedium?.copyWith(
                    color: p.ink,
                    fontWeight: FontWeight.w500,
                  ),
                ),
                if (message != null) ...[
                  const SizedBox(height: 2),
                  _LongText(
                    message!,
                    maxLines: 8,
                    style: textTheme.bodySmall?.copyWith(color: p.mutedInk),
                  ),
                ],
                if (action != null)
                  Align(alignment: Alignment.centerLeft, child: action),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

/// Text cut at [maxLines], with a button for the rest when there is more.
class _LongText extends StatefulWidget {
  const _LongText(this.text, {required this.maxLines, required this.style});

  final String text;
  final int maxLines;
  final TextStyle? style;

  @override
  State<_LongText> createState() => _LongTextState();
}

class _LongTextState extends State<_LongText> {
  bool _open = false;

  @override
  void didUpdateWidget(_LongText old) {
    super.didUpdateWidget(old);
    if (old.text != widget.text) _open = false;
  }

  bool _isCut(BuildContext context, double width) {
    final painter = TextPainter(
      text: TextSpan(
        text: widget.text,
        style: DefaultTextStyle.of(context).style.merge(widget.style),
      ),
      textDirection: Directionality.of(context),
      textScaler: MediaQuery.textScalerOf(context),
      maxLines: widget.maxLines,
    )..layout(maxWidth: width);
    final cut = painter.didExceedMaxLines;
    painter.dispose();
    return cut;
  }

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, constraints) {
      final cut = _isCut(context, constraints.maxWidth);
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(
            widget.text,
            maxLines: cut && !_open ? widget.maxLines : null,
            overflow: cut && !_open ? TextOverflow.ellipsis : null,
            style: widget.style,
          ),
          if (cut)
            TextButton(
              onPressed: () => setState(() => _open = !_open),
              style: TextButton.styleFrom(
                minimumSize: const Size(0, 34),
                padding: const EdgeInsets.symmetric(horizontal: 10),
              ),
              child: Text(_open ? 'Show less' : 'Show full text'),
            ),
        ],
      );
    },
  );
}

class _SchemaRoutePath extends StatelessWidget {
  const _SchemaRoutePath({
    required this.flowing,
    required this.busyConnecting,
    required this.selectedRouteMode,
    required this.effectiveIsCdn,
    this.effectiveIsFragment = false,
    required this.activeTarget,
    required this.effectiveChains,
    required this.effectiveCdns,
    this.effectiveFragments = const [],
    this.vpnGateServers = const [],
    required this.savedBridgeIds,
    required this.savedCdnIds,
    this.savedFragmentIds = const {},
    required this.selectedRouteId,
    required this.configLabel,
    this.homeCountry = '',
    this.route = const Place(),
    this.exit = const Place(),
    this.boxSize = 52.0,
    this.iconSize = 28.0,
    required this.onSelectChain,
    required this.onSelectCdn,
    this.onSelectFragment,
    required this.onGoToScan,
  });

  final bool flowing;
  final bool busyConnecting;
  final RouteMode selectedRouteMode;
  final bool effectiveIsCdn;
  final bool effectiveIsFragment;
  final ProxyChainItem? activeTarget;
  final List<ProxyChainItem> effectiveChains;
  final List<ProxyChainItem> effectiveCdns;
  final List<ProxyChainItem> effectiveFragments;
  final List<ProxyChainItem> vpnGateServers;
  final Set<String> savedBridgeIds;
  final Set<String> savedCdnIds;
  final Set<String> savedFragmentIds;
  final String? selectedRouteId;
  final String configLabel;
  final String homeCountry;
  final Place route;
  final Place exit;
  final double boxSize;
  final double iconSize;
  final ValueChanged<ProxyChainItem>? onSelectChain;
  final ValueChanged<ProxyChainItem>? onSelectCdn;
  final ValueChanged<ProxyChainItem>? onSelectFragment;
  final VoidCallback? onGoToScan;

  List<ProxyChainItem> get _dropdownItems => switch (selectedRouteMode) {
    RouteMode.cdn => effectiveCdns,
    RouteMode.fragment => effectiveFragments,
    RouteMode.warp => const [ProxyChainItem.warp],
    RouteMode.psiphon => const [ProxyChainItem.psiphon],
    RouteMode.vpnGate => vpnGateServers,
    RouteMode.tor => const [ProxyChainItem.tor],
    RouteMode.bridge => effectiveChains,
    RouteMode.auto => [
      ...effectiveCdns,
      ...effectiveFragments,
      ...effectiveChains,
    ],
  };

  /// The route in use, with a menu of the others. Without any it leads to the
  /// scan.
  Widget _nodePicker(
    BuildContext context, {
    required bool hasItems,
    required String label,
    String country = '',
  }) {
    final p = ChoriTheme.paletteOf(context);
    if (!hasItems) {
      return InkWell(
        borderRadius: BorderRadius.circular(14),
        mouseCursor: onGoToScan != null
            ? SystemMouseCursors.click
            : SystemMouseCursors.basic,
        onTap: onGoToScan,
        child: Padding(
          padding: const EdgeInsets.symmetric(
            horizontal: 6,
            vertical: 3,
          ),
          child: Row(
            mainAxisAlignment: MainAxisAlignment.center,
            mainAxisSize: MainAxisSize.min,
            children: [
              Flexible(
                child: Text(
                  label,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: Theme.of(context).textTheme.labelMedium
                      ?.copyWith(
                        color: p.mutedInk,
                        fontWeight: FontWeight.w600,
                      ),
                ),
              ),
              const SizedBox(width: 2),
              Icon(
                Icons.arrow_drop_down,
                size: 18,
                color: p.mutedInk,
              ),
            ],
          ),
        ),
      );
    }
    return Material(
      color: Colors.transparent,
      borderRadius: BorderRadius.circular(14),
      clipBehavior: Clip.antiAlias,
      child: PopupMenuButton<String>(
        key: const ValueKey('bridge_route_dropdown'),
        enabled: !busyConnecting,
        tooltip: '',
        borderRadius: BorderRadius.circular(14),
        initialValue: selectedRouteId,
        constraints: BoxConstraints(
          minWidth: math.min(
            240.0,
            MediaQuery.sizeOf(context).width - 32,
          ),
          maxWidth: math.min(
            340.0,
            MediaQuery.sizeOf(context).width - 24,
          ),
        ),
        color: Colors.transparent,
        surfaceTintColor: Colors.transparent,
        shadowColor: Colors.transparent,
        elevation: 0,
        menuPadding: EdgeInsets.zero,
        shape: kGlassMenuShape,
        itemBuilder: (context) {
          final List<GlassMenuItem<String>> entries =
              switch (selectedRouteMode) {
                RouteMode.vpnGate => [
                  for (final server in vpnGateServers)
                    GlassMenuOption<String>(
                      value: _idOf(server),
                      label: server.label,
                      subtitle: _relaySummary(server),
                      selected: _idOf(server) == selectedRouteId,
                      mono: true,
                      icon: selectedRouteMode.icon,
                      country: server.server.country,
                    ),
                ],
                RouteMode.cdn when effectiveCdns.isNotEmpty =>
                  _buildRouteMenuOptions(
                    items: effectiveCdns,
                    savedIds: savedCdnIds,
                    mode: selectedRouteMode,
                    selectedRouteId: selectedRouteId,
                    accentColor: p.accent,
                  ),
                RouteMode.fragment
                    when effectiveFragments.isNotEmpty =>
                  _buildRouteMenuOptions(
                    items: effectiveFragments,
                    savedIds: savedFragmentIds,
                    mode: selectedRouteMode,
                    selectedRouteId: selectedRouteId,
                    accentColor: p.accent,
                  ),
                RouteMode.bridge
                    when effectiveChains.isNotEmpty =>
                  _buildRouteMenuOptions(
                    items: effectiveChains,
                    savedIds: savedBridgeIds,
                    mode: selectedRouteMode,
                    selectedRouteId: selectedRouteId,
                    accentColor: p.accent,
                  ),
                _ => const [],
              };
          return [
            GlassMenu<String>(
              items: entries,
              onPicked: (id) {
                if (selectedRouteMode == RouteMode.vpnGate) {
                  onSelectChain?.call(
                    vpnGateServers.firstWhere((s) => _idOf(s) == id),
                  );
                  return;
                }
                final cdnIdx = effectiveCdns.indexWhere(
                  (c) => c.hop.id == id,
                );
                if (cdnIdx >= 0 &&
                    selectedRouteMode == RouteMode.cdn) {
                  onSelectCdn?.call(effectiveCdns[cdnIdx]);
                  return;
                }
                final fragIdx = effectiveFragments.indexWhere(
                  (c) => c.hop.id == id,
                );
                if (fragIdx >= 0 &&
                    selectedRouteMode == RouteMode.fragment) {
                  onSelectFragment?.call(
                    effectiveFragments[fragIdx],
                  );
                  return;
                }
                final bridgeIdx = effectiveChains.indexWhere(
                  (c) => c.hop.id == id,
                );
                if (bridgeIdx >= 0) {
                  onSelectChain?.call(effectiveChains[bridgeIdx]);
                }
              },
            ),
          ];
        },
        child: MouseRegion(
          cursor: !busyConnecting
              ? SystemMouseCursors.click
              : SystemMouseCursors.basic,
          child: Padding(
            padding: const EdgeInsets.symmetric(
              horizontal: 6,
              vertical: 3,
            ),
            child: Row(
              mainAxisAlignment: MainAxisAlignment.center,
              mainAxisSize: MainAxisSize.min,
              children: [
                Flexible(
                  child: FlagText(
                    label,
                    country: country,
                    style: Theme.of(context)
                        .textTheme
                        .labelMedium
                        ?.copyWith(
                          color: p.ink,
                          fontWeight: FontWeight.w700,
                        ),
                  ),
                ),
                const SizedBox(width: 2),
                Icon(
                  Icons.arrow_drop_down,
                  size: 18,
                  color: p.ink,
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final bool isMobileDevice = Platform.isAndroid || Platform.isIOS;
    final bool isTabletDevice =
        isMobileDevice && MediaQuery.sizeOf(context).shortestSide >= 600;

    final Color lineColor = flowing ? p.success : p.border;
    final Color nodeIconColor = p.ink;
    final items = _dropdownItems;
    final bool hasItems = items.isNotEmpty && activeTarget != null;
    final bool isVpnGate = selectedRouteMode == RouteMode.vpnGate;
    // VPN Gate connects without a scan too.
    final Color routeIconColor = hasItems || isVpnGate
        ? nodeIconColor
        : p.mutedInk;
    // Auto shows the method of the route it picked, or Bridge before that.
    final RouteMode method = selectedRouteMode.isManaged
        ? selectedRouteMode
        : activeTarget == null && selectedRouteMode != RouteMode.auto
        ? selectedRouteMode
        : effectiveIsCdn
        ? RouteMode.cdn
        : effectiveIsFragment
        ? RouteMode.fragment
        : RouteMode.bridge;
    final String emptyLabel = switch (selectedRouteMode) {
      RouteMode.cdn => 'No CDN',
      RouteMode.fragment => 'No Fragment',
      RouteMode.warp => 'WARP',
      RouteMode.psiphon => 'Psiphon',
      RouteMode.vpnGate => 'Any server',
      RouteMode.tor => 'Tor',
      RouteMode.bridge => 'No Bridge',
      RouteMode.auto => 'No Bridge',
    };
    final String activeLabel = activeTarget == null
        ? emptyLabel
        : (effectiveIsCdn ? activeTarget!.hop.address : activeTarget!.label);

    final String nodeLabel = hasItems ? activeLabel : emptyLabel;

    final path = Stack(
      children: [
        Positioned(
          top: 0,
          left: 0,
          right: 0,
          height: boxSize,
          child: RepaintBoundary(
            child: CustomPaint(
              painter: _SchemaPathsPainter(
                color: lineColor,
                dashed: !flowing,
                boxHalfWidth: boxSize / 2,
              ),
            ),
          ),
        ),
        Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            // 1. User device (mobile, tablet, or monitor)
            Expanded(
              child: Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  _SchemaIconBox(
                    size: boxSize,
                    iconSize: iconSize,
                    iconColor: nodeIconColor,
                    place: Place(country: homeCountry),
                    child: isMobileDevice
                        ? Icon(
                            TvMode.active
                                ? Icons.tv_rounded
                                : isTabletDevice
                                ? Icons.tablet_android_rounded
                                : Icons.smartphone_rounded,
                            size: iconSize,
                            color: nodeIconColor,
                          )
                        : _DesktopPcIcon(
                            key: const ValueKey('desktop_pc_icon'),
                            size: iconSize,
                            color: nodeIconColor,
                          ),
                  ),
                  const SizedBox(height: 6),
                  Text(
                    'You',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    textAlign: TextAlign.center,
                    style: Theme.of(context).textTheme.labelMedium
                        ?.copyWith(color: p.ink, fontWeight: FontWeight.w600),
                  ),
                ],
              ),
            ),

            // 2. Network bridge or CDN address (locked with tooltip on Auto; dropdown otherwise)
            Expanded(
              child: () {
                final bool isAutoLocked =
                    selectedRouteMode == RouteMode.auto ||
                    selectedRouteMode.isManaged && !isVpnGate;
                final Widget iconBox = _SchemaIconBox(
                  size: boxSize,
                  iconSize: iconSize,
                  iconColor: routeIconColor,
                  place: route,
                  child: Icon(
                    method.icon,
                    key: const ValueKey('route_method_icon'),
                    size: iconSize,
                    color: routeIconColor,
                  ),
                );

                if (isAutoLocked) {
                  return Tooltip(
                    key: const ValueKey('auto_route_locked_tooltip'),
                    message: selectedRouteMode.isManaged
                        ? '${selectedRouteMode.label} connects to the selected exit server'
                        : 'Switch Route from Auto to pick one yourself',
                    waitDuration: const Duration(milliseconds: 250),
                    child: Column(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        iconBox,
                        const SizedBox(height: 6),
                        Padding(
                          padding: const EdgeInsets.symmetric(
                            horizontal: 6,
                            vertical: 1,
                          ),
                          child: Text(
                            activeLabel,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            textAlign: TextAlign.center,
                            style: Theme.of(context).textTheme.labelMedium
                                ?.copyWith(
                                  color: !hasItems ? p.mutedInk : p.ink,
                                  fontWeight: hasItems
                                      ? FontWeight.w700
                                      : FontWeight.w600,
                                ),
                          ),
                        ),
                      ],
                    ),
                  );
                }

                if (isVpnGate) {
                  return Column(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      iconBox,
                      const SizedBox(height: 6),
                      Text(
                        selectedRouteMode.label,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        textAlign: TextAlign.center,
                        style: Theme.of(context).textTheme.labelMedium
                            ?.copyWith(
                              color: p.ink,
                              fontWeight: FontWeight.w600,
                            ),
                      ),
                    ],
                  );
                }

                return Column(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    InkWell(
                      borderRadius: BorderRadius.circular(12),
                      mouseCursor: (!hasItems && onGoToScan != null)
                          ? SystemMouseCursors.click
                          : MouseCursor.defer,
                      onTap: !hasItems ? onGoToScan : null,
                      child: iconBox,
                    ),
                    const SizedBox(height: 4),
                    _nodePicker(context, hasItems: hasItems, label: nodeLabel),
                  ],
                );
              }(),
            ),

            // 3. Exit server location
            Expanded(
              child: Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  _SchemaIconBox(
                    size: boxSize,
                    iconSize: iconSize,
                    iconColor: nodeIconColor,
                    place: exit,
                    child: _InternetServerIcon(
                      key: const ValueKey('server_internet_icon'),
                      size: iconSize,
                      color: nodeIconColor,
                    ),
                  ),
                  const SizedBox(height: 6),
                  Text(
                    configLabel == MainConfigPreset.cloudflare.label ||
                            configLabel == MainConfigPreset.fastly.label
                        ? 'Poland 4'
                        : configLabel,
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    textAlign: TextAlign.center,
                    style: Theme.of(context).textTheme.labelMedium
                        ?.copyWith(color: p.ink, fontWeight: FontWeight.w600),
                  ),
                ],
              ),
            ),
          ],
        ),
      ],
    );
    if (!isVpnGate) return path;
    // A server name needs more room than one of the three columns has.
    return Column(
      mainAxisSize: MainAxisSize.min,
      children: [
        path,
        const SizedBox(height: 2),
        _nodePicker(
          context,
          hasItems: hasItems,
          label: nodeLabel,
          country: activeTarget?.server.country ?? '',
        ),
      ],
    );
  }
}

class _SchemaIconBox extends StatelessWidget {
  const _SchemaIconBox({
    this.icon,
    this.child,
    required this.iconColor,
    this.place = const Place(),
    this.size = 52.0,
    this.iconSize = 28.0,
  }) : assert(icon != null || child != null);

  final IconData? icon;
  final Widget? child;
  final Color iconColor;

  /// Its flag sits on the bottom right corner, after Cloudflare's logo if the
  /// address is one of theirs.
  final Place place;
  final double size;
  final double iconSize;

  @override
  Widget build(BuildContext context) {
    return SizedBox(
      width: size,
      height: size,
      child: Stack(
        clipBehavior: Clip.none,
        fit: StackFit.expand,
        children: [
          Glass(
            radius: size >= 56 ? 18 : 16,
            shadow: false,
            child: Center(
              child: child ?? Icon(icon, size: iconSize, color: iconColor),
            ),
          ),
          Positioned(
            right: -4,
            bottom: -3,
            child: Row(
              children: [
                if (place.cloudflare) ...[
                  CloudflareLogo(width: size * 0.4),
                  const SizedBox(width: 2),
                ],
                CountryFlag(place.country, size: size * 0.34),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

/// Vector icon matching Iconify `at-icons:desktop`.
class _DesktopPcIcon extends StatelessWidget {
  const _DesktopPcIcon({super.key, required this.size, required this.color});

  final double size;
  final Color color;

  @override
  Widget build(BuildContext context) {
    return SizedBox(
      width: size,
      height: size,
      child: CustomPaint(painter: _DesktopPcPainter(color: color)),
    );
  }
}

class _DesktopPcPainter extends CustomPainter {
  const _DesktopPcPainter({required this.color});

  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    canvas.save();
    canvas.scale(size.width / 16.0, size.height / 16.0);

    final paint = Paint()
      ..color = color
      ..style = PaintingStyle.fill
      ..isAntiAlias = true;

    final path = Path()
      ..fillType = PathFillType.evenOdd
      // Monitor body (1,3 -> 10,11) with 1px radius and screen cutout (2,4 -> 9,10)
      ..addRRect(
        RRect.fromRectAndRadius(
          const Rect.fromLTWH(1, 3, 9, 8),
          const Radius.circular(1),
        ),
      )
      ..addRect(const Rect.fromLTWH(2, 4, 7, 6))
      // Stand neck (5,11 -> 6,12) and rounded base (3,12 -> 8,13)
      ..addRect(const Rect.fromLTWH(5, 11, 1, 1))
      ..addRRect(
        RRect.fromRectAndRadius(
          const Rect.fromLTWH(3, 12, 5, 1),
          const Radius.circular(0.5),
        ),
      )
      // PC tower (11,3 -> 15,13) with top slot cutout (12,4 -> 14,5)
      ..addRRect(
        RRect.fromRectAndRadius(
          const Rect.fromLTWH(11, 3, 4, 10),
          const Radius.circular(1),
        ),
      )
      ..addRRect(
        RRect.fromRectAndRadius(
          const Rect.fromLTWH(12, 4, 2, 1),
          const Radius.circular(0.5),
        ),
      );

    canvas.drawPath(path, paint);
    canvas.restore();
  }

  @override
  bool shouldRepaint(covariant _DesktopPcPainter oldDelegate) {
    return oldDelegate.color != color;
  }
}

/// Vector icon matching Iconify `tdesign:internet`.
class _InternetServerIcon extends StatelessWidget {
  const _InternetServerIcon({
    super.key,
    required this.size,
    required this.color,
  });

  final double size;
  final Color color;

  @override
  Widget build(BuildContext context) {
    return SizedBox(
      width: size,
      height: size,
      child: CustomPaint(painter: _InternetServerPainter(color: color)),
    );
  }
}

class _InternetServerPainter extends CustomPainter {
  const _InternetServerPainter({required this.color});

  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    canvas.save();
    canvas.scale(size.width / 24.0, size.height / 24.0);

    final paint = Paint()
      ..color = color
      ..style = PaintingStyle.stroke
      ..strokeWidth = 2.0
      ..strokeCap = StrokeCap.square
      ..isAntiAlias = true;

    // Outer circle + horizontal equator: M3 12h18 + circle r=10 at (12,12)
    canvas.drawCircle(const Offset(12, 12), 10, paint);
    canvas.drawLine(const Offset(3, 12), const Offset(21, 12), paint);

    // Meridian curves
    final meridian = Path()
      ..moveTo(11.499, 21.988)
      ..arcToPoint(
        const Offset(12.5, 21.988),
        radius: const Radius.circular(10),
        largeArc: false,
        clockwise: false,
      )
      ..relativeCubicTo(4.613, -5.766, 4.613, -14.21, 0, -19.976)
      ..arcToPoint(
        const Offset(11.499, 2.012),
        radius: const Radius.circular(10),
        largeArc: false,
        clockwise: false,
      )
      ..relativeCubicTo(-4.613, 5.766, -4.613, 14.21, 0, 19.976)
      ..close();

    canvas.drawPath(meridian, paint);
    canvas.restore();
  }

  @override
  bool shouldRepaint(covariant _InternetServerPainter oldDelegate) {
    return oldDelegate.color != color;
  }
}

class _SchemaPathsPainter extends CustomPainter {
  const _SchemaPathsPainter({
    required this.color,
    required this.dashed,
    this.boxHalfWidth = 26.0,
  });

  final Color color;
  final bool dashed;
  final double boxHalfWidth;

  @override
  void paint(Canvas canvas, Size size) {
    final double y = size.height / 2;
    final double colW = size.width / 3;
    final paint = Paint()
      ..color = color
      ..strokeWidth = 1.6
      ..strokeCap = StrokeCap.round
      ..style = PaintingStyle.stroke;

    _drawSegment(
      canvas,
      paint,
      startX: colW * 0.5 + boxHalfWidth,
      endX: colW * 1.5 - boxHalfWidth,
      y: y,
    );
    _drawSegment(
      canvas,
      paint,
      startX: colW * 1.5 + boxHalfWidth,
      endX: colW * 2.5 - boxHalfWidth,
      y: y,
    );
  }

  void _drawSegment(
    Canvas canvas,
    Paint paint, {
    required double startX,
    required double endX,
    required double y,
  }) {
    if (endX <= startX + 6) return;
    if (dashed) {
      const double dashLen = 4.5;
      const double gapLen = 3.5;
      double x = startX;
      while (x < endX) {
        final double next = (x + dashLen).clamp(startX, endX);
        canvas.drawLine(Offset(x, y), Offset(next, y), paint);
        x += dashLen + gapLen;
      }
    } else {
      canvas.drawLine(Offset(startX, y), Offset(endX, y), paint);
    }

    final arrow = Path()
      ..moveTo(endX - 5.5, y - 3.5)
      ..lineTo(endX - 0.5, y)
      ..lineTo(endX - 5.5, y + 3.5);
    canvas.drawPath(arrow, paint);
  }

  @override
  bool shouldRepaint(covariant _SchemaPathsPainter oldDelegate) {
    return oldDelegate.color != color ||
        oldDelegate.dashed != dashed ||
        oldDelegate.boxHalfWidth != boxHalfWidth;
  }
}

class _BandwidthRow extends StatelessWidget {
  const _BandwidthRow({
    required this.downloadBytesPerSec,
    required this.uploadBytesPerSec,
  });

  final int downloadBytesPerSec;
  final int uploadBytesPerSec;

  double _measureMaxBandwidthWidth(BuildContext context, TextStyle? textStyle) {
    final textDirection = Directionality.of(context);
    final textScaler = MediaQuery.textScalerOf(context);
    double maxWidth = 0;
    for (final sample in const ['1023.99 MB/s', '1023.99 GB/s']) {
      final painter = TextPainter(
        text: TextSpan(text: sample, style: textStyle),
        textDirection: textDirection,
        textScaler: textScaler,
        maxLines: 1,
      )..layout();
      if (painter.width > maxWidth) {
        maxWidth = painter.width;
      }
    }
    return maxWidth.ceilToDouble() + 2;
  }

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final textStyle = Theme.of(context).textTheme.bodySmall?.copyWith(
      fontWeight: FontWeight.w500,
      color: p.ink,
      fontFeatures: const [FontFeature.tabularFigures()],
    );
    final double valueWidth = _measureMaxBandwidthWidth(context, textStyle);
    final double slotWidth = 14.0 + 5.0 + valueWidth;

    return Center(
      child: FittedBox(
        fit: BoxFit.scaleDown,
        child: Row(
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            _BandwidthItem(
              key: const ValueKey('download_bandwidth_item'),
              direction: AxisDirection.down,
              iconColor: p.success,
              semanticPrefix: 'Download',
              value: formatBandwidth(downloadBytesPerSec),
              textStyle: textStyle,
              slotWidth: slotWidth,
              alignment: Alignment.centerRight,
            ),
            const SizedBox(width: 16),
            _BandwidthItem(
              key: const ValueKey('upload_bandwidth_item'),
              direction: AxisDirection.up,
              iconColor: p.accent,
              semanticPrefix: 'Upload',
              value: formatBandwidth(uploadBytesPerSec),
              textStyle: textStyle,
              slotWidth: slotWidth,
              alignment: Alignment.centerLeft,
            ),
          ],
        ),
      ),
    );
  }
}

class _BandwidthItem extends StatelessWidget {
  const _BandwidthItem({
    super.key,
    required this.direction,
    required this.iconColor,
    required this.semanticPrefix,
    required this.value,
    required this.textStyle,
    required this.slotWidth,
    required this.alignment,
  });

  final AxisDirection direction;
  final Color iconColor;
  final String semanticPrefix;
  final String value;
  final TextStyle? textStyle;
  final double slotWidth;
  final AlignmentGeometry alignment;

  @override
  Widget build(BuildContext context) {
    return Semantics(
      label: '$semanticPrefix $value',
      child: SizedBox(
        width: slotWidth,
        child: Align(
          alignment: alignment,
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              _ThinArrowIcon(direction: direction, size: 14, color: iconColor),
              const SizedBox(width: 5),
              Text(value, maxLines: 1, softWrap: false, style: textStyle),
            ],
          ),
        ),
      ),
    );
  }
}

class _ThinArrowIcon extends StatelessWidget {
  const _ThinArrowIcon({
    required this.direction,
    required this.size,
    required this.color,
  });

  final AxisDirection direction;
  final double size;
  final Color color;

  @override
  Widget build(BuildContext context) {
    return SizedBox(
      width: size,
      height: size,
      child: CustomPaint(
        painter: _ThinArrowPainter(direction: direction, color: color),
      ),
    );
  }
}

class _ThinArrowPainter extends CustomPainter {
  const _ThinArrowPainter({required this.direction, required this.color});

  final AxisDirection direction;
  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    canvas.save();
    canvas.scale(size.width / 14.0, size.height / 14.0);

    final paint = Paint()
      ..color = color
      ..style = PaintingStyle.stroke
      ..strokeWidth = 1.4
      ..strokeCap = StrokeCap.round
      ..strokeJoin = StrokeJoin.round
      ..isAntiAlias = true;

    final path = Path();
    if (direction == AxisDirection.down) {
      path
        ..moveTo(7, 2.5)
        ..lineTo(7, 11.5)
        ..moveTo(3.75, 8.25)
        ..lineTo(7, 11.5)
        ..lineTo(10.25, 8.25);
    } else {
      path
        ..moveTo(7, 11.5)
        ..lineTo(7, 2.5)
        ..moveTo(3.75, 5.75)
        ..lineTo(7, 2.5)
        ..lineTo(10.25, 5.75);
    }
    canvas.drawPath(path, paint);
    canvas.restore();
  }

  @override
  bool shouldRepaint(covariant _ThinArrowPainter oldDelegate) {
    return oldDelegate.direction != direction || oldDelegate.color != color;
  }
}
