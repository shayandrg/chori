import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../models/models.dart';
import '../services/core_client.dart';
import '../services/tv_mode.dart';
import '../theme/app_theme.dart';
import 'app_picker.dart';
import 'glass.dart';
import 'glass_segmented.dart';

class RoutingPage extends StatefulWidget {
  const RoutingPage({
    super.key,
    required this.routing,
    required this.geoDataConfig,
    required this.geoStatus,
    required this.currentMode,
    required this.onRoutingChanged,
    required this.onGeoConfigChanged,
    required this.onUpdateGeoNow,
    required this.onFetchProcesses,
    this.selectedApps = const [],
    this.onSelectedAppsChanged,
    this.visible = true,
    this.onBack,
    this.onSwitchToVpnMode,
    this.onValidateRouting,
  });

  final List<String> selectedApps;
  final ValueChanged<List<String>>? onSelectedAppsChanged;
  final RoutingConfig routing;
  final GeoDataConfig geoDataConfig;
  final GeoDataStatus geoStatus;
  final TunnelMode currentMode;

  /// Whether this page is on screen. The system back button is left alone
  /// while it is not.
  final bool visible;
  final VoidCallback? onBack;
  final ValueChanged<RoutingConfig> onRoutingChanged;
  final ValueChanged<GeoDataConfig> onGeoConfigChanged;
  final Future<void> Function() onUpdateGeoNow;
  final Future<List<RunningProcess>> Function() onFetchProcesses;
  final Future<void> Function()? onSwitchToVpnMode;
  final Future<void> Function(RoutingConfig)? onValidateRouting;

  @override
  State<RoutingPage> createState() => _RoutingPageState();
}

class _RoutingPageState extends State<RoutingPage> {
  late RoutingConfig _routing;
  late GeoDataConfig _geoCfg;
  late final TextEditingController _customGeoUrlCtrl;
  late final TextEditingController _directDnsCtrl;
  final FocusNode _directDnsFocus = FocusNode();
  bool _directDnsInvalid = false;
  bool _updatingGeo = false;
  double _headerHeight = 84;
  final FocusNode _backFocus = FocusNode();

  @override
  void initState() {
    super.initState();
    _routing = widget.routing;
    _geoCfg = widget.geoDataConfig;
    _customGeoUrlCtrl = TextEditingController(text: _geoCfg.customUrl);
    _directDnsCtrl = TextEditingController(text: _routing.directDns);
    _directDnsFocus.addListener(() {
      if (!_directDnsFocus.hasFocus) _commitDirectDns();
    });
    if (TvMode.active) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) _backFocus.requestFocus();
      });
    }
  }

  @override
  void didUpdateWidget(covariant RoutingPage oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.routing != widget.routing) {
      _routing = widget.routing;
      if (!_directDnsFocus.hasFocus &&
          _directDnsCtrl.text != _routing.directDns) {
        _directDnsCtrl.text = _routing.directDns;
      }
    }
    if (oldWidget.geoDataConfig != widget.geoDataConfig) {
      _geoCfg = widget.geoDataConfig;
      if (oldWidget.geoDataConfig.customUrl != _geoCfg.customUrl &&
          _customGeoUrlCtrl.text != _geoCfg.customUrl) {
        _customGeoUrlCtrl.text = _geoCfg.customUrl;
      }
    }
  }

  @override
  void dispose() {
    _customGeoUrlCtrl.dispose();
    _directDnsCtrl.dispose();
    _directDnsFocus.dispose();
    _backFocus.dispose();
    super.dispose();
  }

  void _commitRouting(RoutingConfig next) {
    setState(() => _routing = next);
    widget.onRoutingChanged(next);
  }

  // Saved on Enter or when the field loses focus, not per keystroke: every
  // routing change reconnects the tunnel.
  void _commitDirectDns() {
    final v = _directDnsCtrl.text.trim();
    if (!isValidDirectDns(v)) {
      setState(() => _directDnsInvalid = true);
      return;
    }
    if (_directDnsInvalid) setState(() => _directDnsInvalid = false);
    if (v == _routing.directDns) return;
    _commitRouting(_routing.copyWith(directDns: v));
  }

  // Takes the typed URL along, so picking another option cannot lose it.
  void _commitGeo(GeoDataConfig next) {
    final url = _customGeoUrlCtrl.text.trim();
    if (_customGeoUrlCtrl.text != url) _customGeoUrlCtrl.text = url;
    if (next.providerId == _geoCfg.providerId &&
        next.autoUpdateHours == _geoCfg.autoUpdateHours &&
        url == _geoCfg.customUrl) {
      return;
    }
    final saved = next.copyWith(customUrl: url);
    setState(() => _geoCfg = saved);
    widget.onGeoConfigChanged(saved);
  }

  // The page can be disposed right after this, before its fields lose focus.
  void _back() {
    _commitDirectDns();
    _commitGeo(_geoCfg);
    final onBack = widget.onBack;
    if (onBack != null) {
      onBack();
    } else {
      Navigator.of(context).maybePop();
    }
  }

  Future<void> _resetToDefault() async {
    final lost = _routing.rules.where((r) => !r.isLockedBuiltin).length;
    if (lost > 0) {
      final confirmed = await showDialog<bool>(
        context: context,
        builder: (ctx) => AlertDialog(
          backgroundColor: ChoriTheme.paletteOf(ctx).surface,
          title: const Text('Reset routing?'),
          content: Text(
            'This deletes your ${lost == 1 ? 'rule' : '$lost rules'} and puts '
            'the default routing settings back.',
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.of(ctx).pop(false),
              child: const Text('Cancel'),
            ),
            ElevatedButton(
              key: const ValueKey('confirm_reset_routing_button'),
              onPressed: () => Navigator.of(ctx).pop(true),
              child: const Text('Reset'),
            ),
          ],
        ),
      );
      if (confirmed != true || !mounted) return;
    }
    _commitRouting(RoutingConfig.defaultIranDirect());
  }

  /// What the core finds wrong with [rules], or null. Only these rules are
  /// sent, so another broken rule cannot block saving this one.
  Future<String?> _coreProblem(List<RoutingRule> rules) async {
    final validate = widget.onValidateRouting;
    if (validate == null) return null;
    try {
      await validate(
        _routing.copyWith(rules: rules),
      ).timeout(const Duration(seconds: 5));
    } on CoreApiException catch (e) {
      return e.message;
    } catch (_) {
      // No answer from the core. The rule already passed the checks here.
    }
    return null;
  }

  void _toggleRule(int index, bool enabled) {
    final rules = List<RoutingRule>.of(_routing.rules);
    rules[index] = rules[index].copyWith(enabled: enabled);
    _commitRouting(_routing.copyWith(presetId: 'custom', rules: rules));
  }

  void _reorderRule(int oldIndex, int newIndex) {
    if (oldIndex == newIndex ||
        oldIndex < 0 ||
        oldIndex >= _routing.rules.length ||
        newIndex < 0 ||
        newIndex >= _routing.rules.length) {
      return;
    }
    final rules = List<RoutingRule>.of(_routing.rules);
    final item = rules.removeAt(oldIndex);
    rules.insert(newIndex, item);
    _commitRouting(_routing.copyWith(presetId: 'custom', rules: rules));
  }

  void _deleteRule(int index) {
    if (index < 0 ||
        index >= _routing.rules.length ||
        _routing.rules[index].isLockedBuiltin) {
      return;
    }
    final rules = List<RoutingRule>.of(_routing.rules)..removeAt(index);
    _commitRouting(_routing.copyWith(presetId: 'custom', rules: rules));
  }

  Future<void> _openRuleEditor({RoutingRule? existing, int? index}) async {
    if (existing != null && existing.isLockedBuiltin) {
      return;
    }
    final result = await showDialog<_RuleEditorResult>(
      context: context,
      builder: (ctx) => _RuleEditorDialog(
        existing: existing,
        onFetchProcesses: widget.onFetchProcesses,
        onCheck: widget.onValidateRouting == null
            ? null
            : (rule) => _coreProblem([rule]),
      ),
    );
    if (result == null || !mounted) return;
    if (result.deleted) {
      if (index != null && index >= 0 && index < _routing.rules.length) {
        _deleteRule(index);
      }
      return;
    }
    final updated = result.rule;
    if (updated == null) return;

    final rules = List<RoutingRule>.of(_routing.rules);
    if (index != null && index >= 0 && index < rules.length) {
      rules[index] = updated;
    } else {
      // New user rules go to the top so overrides take priority.
      rules.insert(0, updated);
    }
    _commitRouting(_routing.copyWith(presetId: 'custom', rules: rules));
  }

  Future<void> _importV2rayNJson() async {
    final raw = await showDialog<String>(
      context: context,
      builder: (_) => const _ImportRulesDialog(),
    );
    if (raw == null || raw.trim().isEmpty || !mounted) return;
    try {
      final decoded = jsonDecode(raw);
      if (decoded is! List) {
        throw const FormatException('Expected a JSON array of rules');
      }
      final imported = decoded
          .whereType<Map<String, dynamic>>()
          .map(RoutingRule.fromJson)
          .where((r) => r.summary != 'Empty rule')
          .map(
            (r) => r.copyWith(
              id: RoutingRule.newId(),
              ports: normalizeRulePorts(r.ports),
            ),
          )
          .toList();
      if (imported.isEmpty) {
        throw const FormatException('No valid routing rules found');
      }
      for (final r in imported) {
        if (r.problem case final String problem) {
          throw FormatException('Rule "${r.name}": $problem');
        }
      }
      final coreProblem = await _coreProblem(imported);
      if (!mounted) return;
      if (coreProblem != null) throw FormatException(coreProblem);
      final nextRules = [...imported, ..._routing.rules];
      _commitRouting(_routing.copyWith(presetId: 'custom', rules: nextRules));
      if (mounted) {
        ScaffoldMessenger.of(context)
          ..clearSnackBars()
          ..showSnackBar(
            SnackBar(
              content: Text('Imported ${imported.length} rule(s)'),
              duration: const Duration(seconds: 2),
            ),
          );
      }
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
          ..clearSnackBars()
          ..showSnackBar(
            SnackBar(
              content: Text(
                'Failed to import rules: '
                '${e is FormatException ? e.message : e}',
              ),
              duration: const Duration(seconds: 6),
            ),
          );
      }
    }
  }

  Future<void> _exportV2rayNJson() async {
    final jsonStr = const JsonEncoder.withIndent('  ')
        .convert(_routing.rules.map((r) => r.toV2rayNJson()).toList());
    await Clipboard.setData(ClipboardData(text: jsonStr));
    if (!mounted) return;
    ScaffoldMessenger.of(context)
      ..clearSnackBars()
      ..showSnackBar(
        const SnackBar(
          content: Text('Copied routing rules JSON to clipboard'),
          duration: Duration(seconds: 2),
        ),
      );
  }

  Future<void> _handleUpdateGeo() async {
    if (_updatingGeo || widget.geoStatus.updating) return;
    _commitGeo(_geoCfg);
    setState(() => _updatingGeo = true);
    try {
      await widget.onUpdateGeoNow();
      if (mounted) {
        ScaffoldMessenger.of(context)
          ..clearSnackBars()
          ..showSnackBar(
            const SnackBar(
              content: Text('Geo databases updated'),
              duration: Duration(seconds: 2),
            ),
          );
      }
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
          ..clearSnackBars()
          ..showSnackBar(
            SnackBar(
              content: Text('Geo database update failed: $e'),
              duration: const Duration(seconds: 4),
            ),
          );
      }
    } finally {
      if (mounted) {
        setState(() => _updatingGeo = false);
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;
    final selected = widget.currentMode == TunnelMode.selectedApps;
    final bool showVpnBanner =
        _routing.hasEnabledProcessRules && widget.currentMode.transport != TunnelMode.tun;
    final routingAlert = Container(
      key: ValueKey(selected ? 'selected_apps_direct_banner' : 'process_vpn_required_banner'),
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        color: p.warning.withValues(alpha: 0.14),
        borderRadius: BorderRadius.circular(16),
        border: Border.all(
          color: p.warning.withValues(alpha: 0.45),
        ),
      ),
      child: _ResponsiveSettingRow(
        leading: Row(
          children: [
            Icon(Icons.shield_outlined, color: p.warning, size: 20),
            const SizedBox(width: 12),
            Expanded(
              child: Text(
                selected
                    ? 'In Selected apps mode, unmatched traffic always goes Direct. Earlier rules still take priority.'
                    : 'App / Process rules require System VPN or Selected apps. Currently in ${widget.currentMode.label} mode, so process rules are paused.',
                style: textTheme.bodySmall?.copyWith(
                  color: p.ink,
                ),
              ),
            ),
          ],
        ),
        trailing: !selected && widget.onSwitchToVpnMode != null
            ? TextButton(
                onPressed: () async {
                  await widget.onSwitchToVpnMode!();
                },
                child: const Text('Switch to VPN'),
              )
            : null,
      ),
    );
    final bool isGeoBusy = _updatingGeo || widget.geoStatus.updating;

    final List<GeoSourceOption> providers =
        widget.geoStatus.providers.isNotEmpty
        ? widget.geoStatus.providers
        : const [
            GeoSourceOption(
              id: 'chocolate4u',
              name: 'Chocolate4U — Iran Rules (Full)',
              description:
                  'All-in-one Iran bypass & GeoIP/GeoSite lists (recommended)',
            ),
            GeoSourceOption(
              id: 'chocolate4u_lite',
              name: 'Chocolate4U — Iran Rules (Lite)',
              description: 'Compact Iran-only GeoIP & GeoSite (~2 MB total)',
            ),
            GeoSourceOption(
              id: 'fdeghy',
              name: 'FDeghy — Iran Rules (v2rayN)',
              description: 'v2rayN Iran rules source with CDN mirror',
            ),
            GeoSourceOption(
              id: 'loyalsoldier',
              name: 'Loyalsoldier — v2ray-rules-dat',
              description: 'v2rayN default global GeoIP & GeoSite ruleset',
            ),
            GeoSourceOption(
              id: 'runetfreedom',
              name: 'Runetfreedom — Russia Rules',
              description: 'v2rayN Russia regional ruleset',
            ),
            GeoSourceOption(
              id: 'custom',
              name: 'Custom URL',
              description: 'Use a custom {0}.dat URL template',
            ),
          ];

    final ButtonStyle headerButtonStyle = glassButtonStyle(
      context,
      radius: 12,
      minHeight: 36,
      padding: const EdgeInsets.symmetric(horizontal: 14),
    );
    final double headerSpace = 8 + _headerHeight + 8;

    final Widget page = Material(
      type: MaterialType.transparency,
      child: LayoutBuilder(
        builder: (context, constraints) {
          final double maxW = constraints.maxWidth.isFinite
              ? constraints.maxWidth
              : 420.0;
          final double hPad = choriContentSideInset(maxW);
          final double headerSideInset = hPad;

          return Stack(
            children: [
              Positioned.fill(
                child: ListView(
                  key: const ValueKey('routing_page_list'),
                  padding: EdgeInsets.fromLTRB(
                    hPad,
                    headerSpace,
                    hPad,
                    24 + MediaQuery.paddingOf(context).bottom,
                  ),
                  children: [
                    if (showVpnBanner) ...[
                      routingAlert,
                      const SizedBox(height: 16),
                    ],
                    _SectionHeader(
                      title: 'Rules (${_routing.rules.length})',
                      subtitle:
                          'Evaluated top-to-bottom. First matching rule wins.',
                    ),
                    const SizedBox(height: 8),
                    Glass(
                      radius: 20,
                      shadow: false,
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [
                          const _LockedSystemRuleRow(
                            title: 'Local & LAN Networks',
                            subtitle: 'localhost, *.local, 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16',
                            action: RoutingAction.direct,
                            showBottomBorder: true,
                          ),
                          if (_routing.rules.isEmpty)
                            Container(
                              padding: const EdgeInsets.all(20),
                              decoration: BoxDecoration(
                                border: Border(
                                  bottom: BorderSide(
                                    color: glassFillEdge(context),
                                  ),
                                ),
                              ),
                              child: Text(
                                'No rules yet. Tap "Add Rule" to route specific domains, IPs, ports, or apps.',
                                textAlign: TextAlign.center,
                                style: textTheme.bodySmall?.copyWith(
                                  color: p.subtleInk,
                                ),
                              ),
                            )
                          else
                            ReorderableListView.builder(
                              key: const ValueKey('routing_rules_list'),
                              shrinkWrap: true,
                              physics: const NeverScrollableScrollPhysics(),
                              buildDefaultDragHandles: false,
                              proxyDecorator: (child, index, animation) {
                                return Material(
                                  color: p.surface.withValues(alpha: 0.94),
                                  elevation: 8,
                                  borderRadius: BorderRadius.circular(14),
                                  child: child,
                                );
                              },
                              itemCount: _routing.rules.length,
                              onReorderItem: _reorderRule,
                              itemBuilder: (context, i) {
                                final rule = _routing.rules[i];
                                if (rule.isLockedBuiltin) {
                                  return _LockedSystemRuleRow(
                                    key: ValueKey('routing_rule_${rule.id}'),
                                    ruleId: rule.id,
                                    title: rule.name,
                                    subtitle: rule.summary,
                                    action: rule.action,
                                    enabled: rule.enabled,
                                    onToggle: (v) => _toggleRule(i, v),
                                    showBottomBorder: true,
                                  );
                                }
                                return _RuleRow(
                                  key: ValueKey('routing_rule_${rule.id}'),
                                  index: i,
                                  rule: rule,
                                  isVpnActive:
                                      widget.currentMode.transport == TunnelMode.tun,
                                  onToggle: (v) => _toggleRule(i, v),
                                  onMoveUp: () => _reorderRule(i, i - 1),
                                  onTap: () =>
                                      _openRuleEditor(existing: rule, index: i),
                                );
                              },
                            ),
                          if (selected) ...[
                            SelectedAppsBox(
                              apps: widget.selectedApps,
                              onChanged: widget.onSelectedAppsChanged,
                              onFetchProcesses: widget.onFetchProcesses,
                              header: const _LockedSystemRuleRow(
                                title: 'Selected apps',
                                action: RoutingAction.proxy,
                              ),
                            ),
                            Divider(height: 1, thickness: 1, color: glassFillEdge(context)),
                          ],
                          _LockedSystemRuleRow(
                            title: 'Everything Else (Default)',
                            subtitle: 'Catch-all fallback when no rule matches',
                            action: selected ? RoutingAction.direct : _routing.finalAction,
                          ),
                        ],
                      ),
                    ),
                    const SizedBox(height: 22),
                    const _SectionHeader(
                      title: 'Default Behavior',
                      subtitle: 'Fallback outbound and domain IP resolution',
                    ),
                    const SizedBox(height: 8),
                    Glass(
                      radius: 20,
                      shadow: false,
                      padding: const EdgeInsets.all(14),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [
                          _ResponsiveSettingRow(
                            leading: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                Text(
                                  'All other traffic',
                                  style: textTheme.bodyMedium?.copyWith(
                                    color: p.ink,
                                  ),
                                ),
                                Text(
                                  'Action when no rule matches',
                                  style: textTheme.bodySmall?.copyWith(
                                    color: p.subtleInk,
                                  ),
                                ),
                              ],
                            ),
                            trailing: Row(
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                if (selected) ...[
                                  Icon(Icons.lock_outline_rounded, size: 16, color: p.subtleInk),
                                  const SizedBox(width: 8),
                                ],
                                ExcludeFocus(
                                  excluding: selected,
                                  child: IgnorePointer(
                                    ignoring: selected,
                                    child: _ActionSwitch(
                                      actions: const [
                                        RoutingAction.proxy,
                                        RoutingAction.direct,
                                      ],
                                      value: selected ? RoutingAction.direct : _routing.finalAction,
                                      segmentWidth: 76,
                                      onChanged: (action) {
                                        if (selected) return;
                                        _commitRouting(_routing.copyWith(
                                          presetId: 'custom',
                                          finalAction: action,
                                        ));
                                      },
                                    ),
                                  ),
                                ),
                              ],
                            ),
                          ),
                          if (selected) ...[
                            const SizedBox(height: 10),
                            routingAlert,
                          ],
                          const SizedBox(height: 12),
                          Divider(
                            height: 1,
                            thickness: 1,
                            color: glassFillEdge(context),
                          ),
                          const SizedBox(height: 12),
                          _ResponsiveSettingRow(
                            leading: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                Text(
                                  'Domain resolution',
                                  style: textTheme.bodyMedium?.copyWith(
                                    color: p.ink,
                                  ),
                                ),
                                Text(
                                  'IPIfNonMatch lets geoip:ir work in Proxy mode too',
                                  style: textTheme.bodySmall?.copyWith(
                                    color: p.subtleInk,
                                  ),
                                ),
                              ],
                            ),
                            trailing: PopupMenuButton<String>(
                              tooltip: '',
                              initialValue: _routing.domainStrategy,
                              color: Colors.transparent,
                              surfaceTintColor: Colors.transparent,
                              shadowColor: Colors.transparent,
                              elevation: 0,
                              menuPadding: EdgeInsets.zero,
                              shape: kGlassMenuShape,
                              onSelected: (ds) {
                                _commitRouting(
                                  _routing.copyWith(domainStrategy: ds),
                                );
                              },
                              itemBuilder: (ctx) => [
                                GlassMenu<String>(
                                  items: [
                                    for (final opt in [
                                      (
                                        'IPIfNonMatch',
                                        'IPIfNonMatch (Recommended)',
                                      ),
                                      ('IPOnDemand', 'IPOnDemand'),
                                      ('AsIs', 'AsIs (Domain only)'),
                                    ])
                                      GlassMenuOption(
                                        value: opt.$1,
                                        label: opt.$2,
                                        selected:
                                            _routing.domainStrategy == opt.$1,
                                      ),
                                  ],
                                ),
                              ],
                              child: MouseRegion(
                                cursor: SystemMouseCursors.click,
                                child: Container(
                                  padding: const EdgeInsets.symmetric(
                                    horizontal: 12,
                                    vertical: 8,
                                  ),
                                  decoration: glassFillDecoration(
                                    context,
                                    radius: 12,
                                  ),
                                  child: Row(
                                    mainAxisSize: MainAxisSize.min,
                                    children: [
                                      Text(
                                        _routing.domainStrategy,
                                        style: choriMono(textTheme.bodySmall)
                                            .copyWith(color: p.ink),
                                      ),
                                      const SizedBox(width: 4),
                                      Icon(
                                        Icons.keyboard_arrow_down_rounded,
                                        size: 16,
                                        color: p.subtleInk,
                                      ),
                                    ],
                                  ),
                                ),
                              ),
                            ),
                          ),
                          const SizedBox(height: 12),
                          Divider(
                            height: 1,
                            thickness: 1,
                            color: glassFillEdge(context),
                          ),
                          const SizedBox(height: 12),
                          _ResponsiveSettingRow(
                            leading: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                Text(
                                  'DNS for direct rules',
                                  style: textTheme.bodyMedium?.copyWith(
                                    color: p.ink,
                                  ),
                                ),
                                Text(
                                  _directDnsInvalid
                                      ? 'Enter an IP address, or leave empty for system DNS'
                                      : 'Looks up direct sites without the tunnel. Empty uses your system DNS; off uses the tunnel DNS.',
                                  style: textTheme.bodySmall?.copyWith(
                                    color: _directDnsInvalid
                                        ? Theme.of(context).colorScheme.error
                                        : p.subtleInk,
                                  ),
                                ),
                              ],
                            ),
                            trailing: SizedBox(
                              width: 170,
                              child: GlassInputTheme(
                                child: TextField(
                                  key: const ValueKey('direct_dns_field'),
                                  controller: _directDnsCtrl,
                                  focusNode: _directDnsFocus,
                                  style: choriMono(textTheme.bodySmall),
                                  textInputAction: TextInputAction.done,
                                  decoration: const InputDecoration(
                                    labelText: 'DNS for direct rules',
                                    floatingLabelBehavior:
                                        FloatingLabelBehavior.never,
                                    hintText: 'System DNS',
                                    isDense: true,
                                  ),
                                  onSubmitted: (_) => _commitDirectDns(),
                                ),
                              ),
                            ),
                          ),
                        ],
                      ),
                    ),
                    const SizedBox(height: 22),
                    const _SectionHeader(
                      title: 'Geo Databases (geoip.dat & geosite.dat)',
                      subtitle: 'Used for geosite:ir, geoip:ir, and country/category lists',
                    ),
                    const SizedBox(height: 8),
                    Glass(
                      radius: 20,
                      shadow: false,
                      padding: const EdgeInsets.all(14),
                      child: GlassInputTheme(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.stretch,
                          children: [
                            _ResponsiveSettingRow(
                              breakpoint: 430,
                              leading: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Text(
                                    'Database Provider',
                                    style: textTheme.bodyMedium?.copyWith(
                                      color: p.ink,
                                    ),
                                  ),
                                  Text(
                                    providers
                                        .firstWhere(
                                          (o) => o.id == _geoCfg.providerId,
                                          orElse: () => providers.first,
                                        )
                                        .description,
                                    style: textTheme.bodySmall?.copyWith(
                                      color: p.subtleInk,
                                    ),
                                  ),
                                ],
                              ),
                              trailing: PopupMenuButton<String>(
                                key: const ValueKey('geo_provider_dropdown'),
                                tooltip: '',
                                initialValue: _geoCfg.providerId,
                                color: Colors.transparent,
                                surfaceTintColor: Colors.transparent,
                                shadowColor: Colors.transparent,
                                elevation: 0,
                                menuPadding: EdgeInsets.zero,
                                shape: kGlassMenuShape,
                                onSelected: (pid) => _commitGeo(
                                  _geoCfg.copyWith(providerId: pid),
                                ),
                                itemBuilder: (ctx) => [
                                  GlassMenu<String>(
                                    items: [
                                      for (final opt in providers)
                                        GlassMenuOption(
                                          value: opt.id,
                                          label: opt.name,
                                          selected:
                                              _geoCfg.providerId == opt.id,
                                        ),
                                    ],
                                  ),
                                ],
                                child: MouseRegion(
                                  cursor: SystemMouseCursors.click,
                                  child: Container(
                                    padding: const EdgeInsets.symmetric(
                                      horizontal: 12,
                                      vertical: 8,
                                    ),
                                    decoration: glassFillDecoration(
                                      context,
                                      radius: 12,
                                    ),
                                    child: Row(
                                      mainAxisSize: MainAxisSize.min,
                                      children: [
                                        Flexible(
                                          child: ConstrainedBox(
                                            constraints: BoxConstraints(
                                              maxWidth: math.min(
                                                220.0,
                                                MediaQuery.sizeOf(context)
                                                        .width -
                                                    96,
                                              ),
                                            ),
                                            child: Text(
                                              providers
                                                  .firstWhere(
                                                    (o) =>
                                                        o.id ==
                                                        _geoCfg.providerId,
                                                    orElse: () =>
                                                        providers.first,
                                                  )
                                                  .name,
                                              maxLines: 1,
                                              overflow: TextOverflow.ellipsis,
                                              style: textTheme.bodySmall
                                                  ?.copyWith(color: p.ink),
                                            ),
                                          ),
                                        ),
                                        const SizedBox(width: 4),
                                        Icon(
                                          Icons.keyboard_arrow_down_rounded,
                                          size: 16,
                                          color: p.subtleInk,
                                        ),
                                      ],
                                    ),
                                  ),
                                ),
                              ),
                            ),
                            if (_geoCfg.providerId == 'custom') ...[
                              const SizedBox(height: 12),
                              CommitOnBlur(
                                onCommit: () => _commitGeo(_geoCfg),
                                child: TextField(
                                  key: const ValueKey('custom_geo_url_field'),
                                  controller: _customGeoUrlCtrl,
                                  style: choriMono(textTheme.bodySmall),
                                  decoration: const InputDecoration(
                                    hintText: 'https://example.com/releases/latest/download/{0}.dat',
                                  ),
                                ),
                              ),
                            ],
                            const SizedBox(height: 12),
                            Divider(
                              height: 1,
                              thickness: 1,
                              color: glassFillEdge(context),
                            ),
                            const SizedBox(height: 12),
                            Row(
                              children: [
                                Expanded(
                                  child: Text(
                                    'Auto-update interval',
                                    style: textTheme.bodyMedium?.copyWith(
                                      color: p.ink,
                                    ),
                                  ),
                                ),
                                PopupMenuButton<int>(
                                  key: const ValueKey('geo_interval_dropdown'),
                                  tooltip: '',
                                  initialValue: _geoCfg.autoUpdateHours,
                                  color: Colors.transparent,
                                  surfaceTintColor: Colors.transparent,
                                  shadowColor: Colors.transparent,
                                  elevation: 0,
                                  menuPadding: EdgeInsets.zero,
                                  shape: kGlassMenuShape,
                                  onSelected: (hrs) => _commitGeo(
                                    _geoCfg.copyWith(autoUpdateHours: hrs),
                                  ),
                                  itemBuilder: (ctx) => [
                                    GlassMenu<int>(
                                      items: [
                                        for (final opt in [
                                          (0, 'Manual only'),
                                          (12, 'Every 12 hours'),
                                          (24, 'Daily (24h)'),
                                          (168, 'Weekly (7 days)'),
                                        ])
                                          GlassMenuOption(
                                            value: opt.$1,
                                            label: opt.$2,
                                            selected:
                                                _geoCfg.autoUpdateHours ==
                                                opt.$1,
                                          ),
                                      ],
                                    ),
                                  ],
                                  child: MouseRegion(
                                    cursor: SystemMouseCursors.click,
                                    child: Container(
                                      padding: const EdgeInsets.symmetric(
                                        horizontal: 12,
                                        vertical: 8,
                                      ),
                                      decoration: glassFillDecoration(
                                        context,
                                        radius: 12,
                                      ),
                                      child: Row(
                                        mainAxisSize: MainAxisSize.min,
                                        children: [
                                          Text(
                                            _intervalLabel(
                                              _geoCfg.autoUpdateHours,
                                            ),
                                            style: textTheme.bodySmall
                                                ?.copyWith(color: p.ink),
                                          ),
                                          const SizedBox(width: 4),
                                          Icon(
                                            Icons.keyboard_arrow_down_rounded,
                                            size: 16,
                                            color: p.subtleInk,
                                          ),
                                        ],
                                      ),
                                    ),
                                  ),
                                ),
                              ],
                            ),
                            const SizedBox(height: 12),
                            Divider(
                              height: 1,
                              thickness: 1,
                              color: glassFillEdge(context),
                            ),
                            const SizedBox(height: 12),
                            _ResponsiveSettingRow(
                              leading: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Text(
                                    _geoStatusSummary(widget.geoStatus),
                                    style: textTheme.bodySmall?.copyWith(
                                      color: p.mutedInk,
                                    ),
                                  ),
                                  if (widget.geoStatus.lastError.isNotEmpty)
                                    Padding(
                                      padding: const EdgeInsets.only(top: 4),
                                      child: Text(
                                        widget.geoStatus.lastError,
                                        maxLines: 2,
                                        overflow: TextOverflow.ellipsis,
                                        style: textTheme.bodySmall?.copyWith(
                                          color: p.danger,
                                        ),
                                      ),
                                    ),
                                ],
                              ),
                              trailing: OutlinedButton.icon(
                                key: const ValueKey('update_geodata_button'),
                                onPressed: isGeoBusy ? null : _handleUpdateGeo,
                                icon: isGeoBusy
                                    ? SizedBox(
                                        width: 14,
                                        height: 14,
                                        child: CircularProgressIndicator(
                                          strokeWidth: 2,
                                          color: p.ink,
                                        ),
                                      )
                                    : const Icon(Icons.sync_rounded, size: 16),
                                label: Text(
                                  isGeoBusy ? 'Updating...' : 'Update Now',
                                ),
                              ),
                            ),
                          ],
                        ),
                      ),
                    ),
                  ],
                ),
              ),
              Positioned(
                left: headerSideInset,
                right: headerSideInset,
                top: 8,
                child: Glass(
                  key: const ValueKey('routing_header'),
                  radius: 22,
                  child: MeasureSize(
                    onChange: (size) {
                      if (mounted && size.height != _headerHeight) {
                        setState(() => _headerHeight = size.height);
                      }
                    },
                    child: Padding(
                      padding: EdgeInsets.fromLTRB(
                        maxW < 360 ? 4 : 8,
                        12,
                        maxW < 360 ? 4 : 6,
                        12,
                      ),
                      child: Row(
                        children: [
                          IconButton(
                            key: const ValueKey('routing_back_button'),
                            focusNode: _backFocus,
                            tooltip: 'Back to Settings',
                            visualDensity: maxW < 360
                                ? VisualDensity.compact
                                : VisualDensity.standard,
                            onPressed: _back,
                            icon: const Icon(Icons.arrow_back_rounded),
                          ),
                          const SizedBox(width: 2),
                          Expanded(
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                Text(
                                  'Routing',
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: textTheme.headlineSmall?.copyWith(
                                    fontSize: maxW < 360 ? 21 : 24,
                                    fontWeight: FontWeight.w500,
                                    color: p.ink,
                                  ),
                                ),
                                const SizedBox(height: 2),
                                Text(
                                  _routing.rules.length == 1
                                      ? '1 rule · top-to-bottom'
                                      : '${_routing.rules.length} rules · top-to-bottom',
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: choriMono(
                                    textTheme.bodySmall,
                                  ).copyWith(color: glassSecondaryInk(context)),
                                ),
                              ],
                            ),
                          ),
                          const SizedBox(width: 4),
                          OutlinedButton.icon(
                            key: const ValueKey('add_routing_rule_button'),
                            style: headerButtonStyle.copyWith(
                              padding: WidgetStatePropertyAll(
                                EdgeInsets.symmetric(
                                  horizontal: maxW < 360 ? 10 : 14,
                                ),
                              ),
                            ),
                            onPressed: () => _openRuleEditor(),
                            icon: const Icon(Icons.add_rounded, size: 16),
                            label: const Text('Add Rule'),
                          ),
                          SizedBox(width: maxW < 360 ? 0 : 4),
                          PopupMenuButton<String>(
                            tooltip: 'More',
                            padding: maxW < 360
                                ? const EdgeInsets.all(6)
                                : const EdgeInsets.all(8),
                            color: Colors.transparent,
                            surfaceTintColor: Colors.transparent,
                            shadowColor: Colors.transparent,
                            elevation: 0,
                            menuPadding: EdgeInsets.zero,
                            shape: kGlassMenuShape,
                            onSelected: (val) {
                              switch (val) {
                                case 'import':
                                  _importV2rayNJson();
                                case 'export':
                                  _exportV2rayNJson();
                                case 'reset':
                                  _resetToDefault();
                              }
                            },
                            itemBuilder: (ctx) => [
                              const GlassMenu<String>(
                                items: [
                                  GlassMenuOption(
                                    value: 'import',
                                    label: 'Import v2rayN JSON',
                                    icon: Icons.file_download_outlined,
                                  ),
                                  GlassMenuOption(
                                    value: 'export',
                                    label: 'Copy Rules as JSON',
                                    icon: Icons.copy_all_rounded,
                                  ),
                                  GlassMenuGap(),
                                  GlassMenuOption(
                                    value: 'reset',
                                    label: 'Reset to Default',
                                    icon: Icons.restore_rounded,
                                  ),
                                ],
                              ),
                            ],
                            icon: Icon(
                              Icons.more_horiz_rounded,
                              color: glassSecondaryInk(context),
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ),
            ],
          );
        },
      ),
    );
    return PopScope(
      canPop: !widget.visible || widget.onBack == null,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop) _back();
      },
      child: page,
    );
  }
}

/// Owns its text field, which is still drawn while the dialog fades out.
class _ImportRulesDialog extends StatefulWidget {
  const _ImportRulesDialog();

  @override
  State<_ImportRulesDialog> createState() => _ImportRulesDialogState();
}

class _ImportRulesDialogState extends State<_ImportRulesDialog> {
  final _ctrl = TextEditingController();

  @override
  void dispose() {
    _ctrl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final size = MediaQuery.sizeOf(context);
    return AlertDialog(
      backgroundColor: p.surface,
      insetPadding: EdgeInsets.symmetric(
        horizontal: size.width < 520 ? 14 : 24,
        vertical: 20,
      ),
      title: const Text('Import v2rayN Rules JSON'),
      content: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 460),
        child: SizedBox(
          width: double.maxFinite,
          child: TextField(
            controller: _ctrl,
            maxLines: 8,
            style: choriMono(Theme.of(context).textTheme.bodySmall),
            decoration: const InputDecoration(
              hintText:
                  'Paste JSON array of v2rayN / Chori routing rules...',
            ),
          ),
        ),
      ),
      actions: [
        TextButton(
          onPressed: () async {
            final clip = await Clipboard.getData(Clipboard.kTextPlain);
            if (mounted && clip?.text != null) {
              _ctrl.text = clip!.text!;
            }
          },
          child: const Text('Paste'),
        ),
        TextButton(
          onPressed: () => Navigator.of(context).pop(),
          child: const Text('Cancel'),
        ),
        ElevatedButton(
          onPressed: () => Navigator.of(context).pop(_ctrl.text),
          child: const Text('Import'),
        ),
      ],
    );
  }
}

class _ResponsiveSettingRow extends StatelessWidget {
  const _ResponsiveSettingRow({
    required this.leading,
    this.trailing,
    this.breakpoint = 380,
  });

  final Widget leading;
  final Widget? trailing;
  final double breakpoint;

  @override
  Widget build(BuildContext context) {
    final trailing = this.trailing;
    if (trailing == null) return leading;
    return LayoutBuilder(
      builder: (context, constraints) {
        if (constraints.maxWidth < breakpoint) {
          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              leading,
              const SizedBox(height: 10),
              Align(alignment: Alignment.centerLeft, child: trailing),
            ],
          );
        }
        return Row(
          children: [
            Expanded(child: leading),
            const SizedBox(width: 12),
            trailing,
          ],
        );
      },
    );
  }
}

String _intervalLabel(int hours) => switch (hours) {
  0 => 'Manual only',
  12 => 'Every 12 hours',
  24 => 'Daily (24h)',
  168 => 'Weekly (7 days)',
  _ => 'Every ${hours}h',
};

String _geoStatusSummary(GeoDataStatus st) {
  if (!st.hasGeoip || !st.hasGeosite) {
    return 'Geo files not loaded yet';
  }
  final sizes =
      'geoip ${formatBytes(st.geoipSize)} · geosite ${formatBytes(st.geositeSize)}';
  if (st.lastUpdatedAt <= 0 && st.isSeededLite) {
    return 'Built-in Chocolate4U Lite seed ($sizes)';
  }
  final when = st.lastUpdatedAt > 0
      ? formatRelativeTime(st.lastUpdatedAt * 1000)
      : 'Ready';
  return 'Updated $when · $sizes';
}

class _SectionHeader extends StatelessWidget {
  const _SectionHeader({required this.title, required this.subtitle});

  final String title;
  final String subtitle;

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;
    return Padding(
      padding: const EdgeInsets.only(left: 4),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            title,
            style: textTheme.bodyMedium?.copyWith(
              color: p.ink,
              fontWeight: FontWeight.w600,
            ),
          ),
          const SizedBox(height: 2),
          Text(
            subtitle,
            style: textTheme.bodySmall?.copyWith(color: p.subtleInk),
          ),
        ],
      ),
    );
  }
}

class _ActionBadge extends StatelessWidget {
  const _ActionBadge({required this.action});

  final RoutingAction action;

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final color = switch (action) {
      RoutingAction.proxy => p.accent,
      RoutingAction.direct => p.success,
      RoutingAction.block => p.danger,
    };
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
      decoration: BoxDecoration(
        color: color.withValues(alpha: 0.14),
        borderRadius: BorderRadius.circular(8),
        border: Border.all(color: color.withValues(alpha: 0.45)),
      ),
      child: Text(
        action.label.toUpperCase(),
        style: choriMono(
          Theme.of(context).textTheme.labelSmall,
        ).copyWith(color: color, fontWeight: FontWeight.w700, fontSize: 10.5),
      ),
    );
  }
}

class _RuleRow extends StatelessWidget {
  const _RuleRow({
    super.key,
    required this.index,
    required this.rule,
    required this.isVpnActive,
    required this.onToggle,
    required this.onMoveUp,
    required this.onTap,
  });

  final int index;
  final RoutingRule rule;
  final bool isVpnActive;
  final ValueChanged<bool> onToggle;
  final VoidCallback onMoveUp;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;
    final bool dimmed = !rule.enabled;

    return InkWell(
      mouseCursor: SystemMouseCursors.click,
      onTap: onTap,
      child: Container(
        padding: const EdgeInsets.fromLTRB(8, 10, 12, 10),
        decoration: BoxDecoration(
          border: Border(bottom: BorderSide(color: glassFillEdge(context))),
        ),
        child: Row(
          children: [
            // A remote cannot drag.
            if (TvMode.active)
              IconButton(
                key: ValueKey('move_up_rule_${rule.id}'),
                tooltip: 'Move ${rule.name} up',
                onPressed: onMoveUp,
                iconSize: 20,
                color: p.subtleInk,
                icon: const Icon(Icons.arrow_upward_rounded),
              )
            else
              ReorderableDragStartListener(
                index: index,
                child: MouseRegion(
                  cursor: SystemMouseCursors.grab,
                  child: Padding(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 6,
                      vertical: 8,
                    ),
                    child: Icon(
                      Icons.drag_indicator_rounded,
                      key: ValueKey('drag_rule_${rule.id}'),
                      size: 20,
                      color: dimmed
                          ? p.subtleInk.withValues(alpha: 0.5)
                          : p.subtleInk,
                    ),
                  ),
                ),
              ),
            const SizedBox(width: 6),
            Expanded(
              child: Opacity(
                opacity: dimmed ? 0.5 : 1.0,
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Flexible(
                          child: Text(
                            rule.name,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: textTheme.bodyMedium?.copyWith(
                              color: p.ink,
                              fontWeight: FontWeight.w500,
                            ),
                          ),
                        ),
                        const SizedBox(width: 8),
                        _ActionBadge(action: rule.action),
                        if (rule.hasProcessRule) ...[
                          const SizedBox(width: 6),
                          Container(
                            padding: const EdgeInsets.symmetric(
                              horizontal: 6,
                              vertical: 2,
                            ),
                            decoration: BoxDecoration(
                              color: (isVpnActive ? p.mutedInk : p.warning)
                                  .withValues(alpha: 0.14),
                              borderRadius: BorderRadius.circular(6),
                            ),
                            child: Text(
                              'VPN only',
                              style: textTheme.labelSmall?.copyWith(
                                color: isVpnActive ? p.mutedInk : p.warning,
                                fontSize: 10,
                              ),
                            ),
                          ),
                        ],
                      ],
                    ),
                    const SizedBox(height: 4),
                    Text(
                      rule.summary,
                      maxLines: 2,
                      overflow: TextOverflow.ellipsis,
                      style: choriMono(textTheme.bodySmall)
                          .copyWith(color: p.subtleInk, fontSize: 12),
                    ),
                  ],
                ),
              ),
            ),
            const SizedBox(width: 8),
            Semantics(
              label: rule.name,
              container: true,
              child: Switch(
                key: ValueKey('toggle_rule_${rule.id}'),
                value: rule.enabled,
                onChanged: onToggle,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _LockedSystemRuleRow extends StatelessWidget {
  const _LockedSystemRuleRow({
    super.key,
    required this.title,
    this.subtitle = '',
    required this.action,
    this.ruleId,
    this.enabled = true,
    this.onToggle,
    this.showBottomBorder = false,
  });

  final String title;
  final String subtitle;
  final RoutingAction action;
  final String? ruleId;
  final bool enabled;
  final ValueChanged<bool>? onToggle;
  final bool showBottomBorder;

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;
    return Container(
      padding: EdgeInsets.fromLTRB(16, 12, onToggle != null ? 12 : 16, 12),
      decoration: showBottomBorder
          ? BoxDecoration(
              border: Border(bottom: BorderSide(color: glassFillEdge(context))),
            )
          : null,
      child: Row(
        children: [
          Icon(
            Icons.lock_outline_rounded,
            key: ruleId != null ? ValueKey('lock_rule_$ruleId') : null,
            size: 16,
            color: p.subtleInk,
          ),
          const SizedBox(width: 12),
          Expanded(
            child: Opacity(
              opacity: enabled ? 1.0 : 0.5,
              child: Row(
                children: [
                  _ActionBadge(action: action),
                  const SizedBox(width: 10),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          title,
                          style: textTheme.bodyMedium?.copyWith(
                            color: p.mutedInk,
                          ),
                        ),
                        if (subtitle.isNotEmpty) Text(
                          subtitle,
                          style: textTheme.bodySmall?.copyWith(
                            color: p.subtleInk,
                          ),
                        ),
                      ],
                    ),
                  ),
                ],
              ),
            ),
          ),
          if (onToggle != null) ...[
            const SizedBox(width: 8),
            Semantics(
              label: title,
              container: true,
              child: Switch(
                key: ruleId != null ? ValueKey('toggle_rule_$ruleId') : null,
                value: enabled,
                onChanged: onToggle,
              ),
            ),
          ],
        ],
      ),
    );
  }
}

class _EditorSection extends StatelessWidget {
  const _EditorSection({
    super.key,
    required this.icon,
    required this.title,
    required this.subtitle,
    required this.child,
  });

  final IconData icon;
  final String title;
  final String subtitle;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;
    return Container(
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        color: p.recessed.withValues(alpha: 0.55),
        borderRadius: BorderRadius.circular(14),
        border: Border.all(color: p.border),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Icon(icon, size: 18, color: p.mutedInk),
              const SizedBox(width: 8),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      title,
                      style: textTheme.bodyMedium?.copyWith(
                        fontWeight: FontWeight.w600,
                        color: p.ink,
                      ),
                    ),
                    Text(
                      subtitle,
                      style: textTheme.bodySmall?.copyWith(
                        color: p.subtleInk,
                        fontSize: 11.5,
                      ),
                    ),
                  ],
                ),
              ),
            ],
          ),
          const SizedBox(height: 10),
          child,
        ],
      ),
    );
  }
}

class _RuleEditorResult {
  const _RuleEditorResult.saved(this.rule) : deleted = false;
  const _RuleEditorResult.deleted() : rule = null, deleted = true;

  final RoutingRule? rule;
  final bool deleted;
}

class _RuleEditorDialog extends StatefulWidget {
  const _RuleEditorDialog({
    this.existing,
    required this.onFetchProcesses,
    this.onCheck,
  });

  final RoutingRule? existing;
  final Future<List<RunningProcess>> Function() onFetchProcesses;

  /// Answers what is wrong with the rule, or null.
  final Future<String?> Function(RoutingRule rule)? onCheck;

  @override
  State<_RuleEditorDialog> createState() => _RuleEditorDialogState();
}

class _RuleEditorDialogState extends State<_RuleEditorDialog> {
  late final TextEditingController _nameCtrl;
  late final TextEditingController _domainCtrl;
  late final TextEditingController _ipCtrl;
  late final TextEditingController _portCtrl;
  late final TextEditingController _procCtrl;
  late RoutingAction _action;
  late String _network;
  late final List<String> _domains;
  late final List<String> _ips;
  late final List<String> _processes;
  String _error = '';
  bool _checking = false;

  @override
  void initState() {
    super.initState();
    final e = widget.existing;
    _nameCtrl = TextEditingController(text: e?.name ?? '');
    _domainCtrl = TextEditingController();
    _ipCtrl = TextEditingController();
    _portCtrl = TextEditingController(text: e?.ports ?? '');
    _procCtrl = TextEditingController();
    _action = e?.action ?? RoutingAction.direct;
    final rawNet = (e?.network ?? '').trim().toLowerCase();
    _network = (rawNet == 'tcp' || rawNet == 'udp') ? rawNet : '';
    _domains = List<String>.of(e?.domains ?? const []);
    _ips = List<String>.of(e?.ips ?? const []);
    _processes = List<String>.of(e?.processes ?? const []);
  }

  @override
  void dispose() {
    _nameCtrl.dispose();
    _domainCtrl.dispose();
    _ipCtrl.dispose();
    _portCtrl.dispose();
    _procCtrl.dispose();
    super.dispose();
  }

  void _addCommaTokens(TextEditingController ctrl, List<String> target) {
    final parts = ctrl.text
        .split(RegExp(r'[,;\n]+'))
        .map((s) => s.trim())
        .where((s) => s.isNotEmpty);
    setState(() {
      for (final item in parts) {
        if (!target.contains(item)) {
          target.add(item);
        }
      }
      ctrl.clear();
      _error = '';
    });
  }

  Future<void> _pickProcess() async {
    final picked = await showDialog<List<String>>(
      context: context,
      builder: (ctx) =>
          ProcessPickerDialog(onFetchProcesses: widget.onFetchProcesses),
    );
    if (picked == null || picked.isEmpty || !mounted) return;
    setState(() {
      for (final name in picked) {
        if (!_processes.contains(name)) {
          _processes.add(name);
        }
      }
      _error = '';
    });
  }

  Future<void> _save() async {
    if (_domainCtrl.text.trim().isNotEmpty) {
      _addCommaTokens(_domainCtrl, _domains);
    }
    if (_ipCtrl.text.trim().isNotEmpty) {
      _addCommaTokens(_ipCtrl, _ips);
    }
    if (_procCtrl.text.trim().isNotEmpty) {
      _addCommaTokens(_procCtrl, _processes);
    }

    final ports =
        normalizeRulePorts(_portCtrl.text) ?? _portCtrl.text.trim();
    final protocols = widget.existing?.protocols ?? const <String>[];
    if (_domains.isEmpty &&
        _ips.isEmpty &&
        _processes.isEmpty &&
        ports.isEmpty &&
        _network.isEmpty &&
        protocols.isEmpty) {
      setState(() {
        _error = 'Add at least one Domain, IP, Port, Process, or Protocol.';
      });
      return;
    }

    var name = _nameCtrl.text.trim();
    if (name.isEmpty) {
      if (_processes.isNotEmpty) {
        name = '${_action.label}: ${_processes.first}';
      } else if (_domains.isNotEmpty) {
        name = '${_action.label}: ${_domains.first}';
      } else if (_ips.isNotEmpty) {
        name = '${_action.label}: ${_ips.first}';
      } else if (ports.isNotEmpty) {
        name = '${_action.label} port $ports';
      } else if (_network.isNotEmpty) {
        name = '${_action.label} ${_network.toUpperCase()}';
      } else {
        name = '${_action.label} ${protocols.join(', ')}';
      }
    }

    final rule =
        (widget.existing ?? RoutingRule(id: RoutingRule.newId(), name: name))
            .copyWith(
              name: name,
              action: _action,
              domains: _domains,
              ips: _ips,
              processes: _processes,
              ports: ports,
              network: _network,
            );
    var problem = rule.problem;
    final check = widget.onCheck;
    if (problem == null && check != null) {
      setState(() {
        _checking = true;
        _error = '';
      });
      final found = await check(rule);
      // A closed dialog stays mounted while it fades out.
      if (!mounted || ModalRoute.of(context)?.isCurrent != true) return;
      setState(() => _checking = false);
      if (found != null) problem = 'This rule does not work: $found';
    }
    if (problem != null) {
      setState(() => _error = problem!);
      return;
    }
    Navigator.of(context).pop(_RuleEditorResult.saved(rule));
  }

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;
    final size = MediaQuery.sizeOf(context);
    final bool isDesktop =
        Platform.isWindows || Platform.isLinux || Platform.isMacOS;

    return Dialog(
      backgroundColor: p.surface,
      insetPadding: EdgeInsets.symmetric(
        horizontal: size.width < 520 ? 14 : 24,
        vertical: 20,
      ),
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(16),
        side: BorderSide(color: p.border),
      ),
      child: ConstrainedBox(
        constraints: BoxConstraints(
          maxWidth: 580,
          maxHeight: math.min(760.0, size.height * 0.90),
        ),
        child: Padding(
          padding: const EdgeInsets.all(20),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                children: [
                  Expanded(
                    child: Text(
                      widget.existing == null
                          ? 'Add Routing Rule'
                          : 'Edit Rule',
                      style: textTheme.titleLarge?.copyWith(
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                  ),
                  IconButton(
                    tooltip: 'Close',
                    onPressed: () => Navigator.of(context).pop(),
                    icon: const Icon(Icons.close),
                  ),
                ],
              ),
              const SizedBox(height: 12),
              Flexible(
                child: SingleChildScrollView(
                  padding: const EdgeInsets.only(top: 10, bottom: 4),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      TextField(
                        key: const ValueKey('rule_name_field'),
                        controller: _nameCtrl,
                        decoration: const InputDecoration(
                          labelText: 'Rule Name (optional)',
                          hintText: 'e.g. iran, Work VPN, Discord',
                        ),
                      ),
                      const SizedBox(height: 14),
                      Text(
                        'Action',
                        style: textTheme.bodySmall?.copyWith(color: p.mutedInk),
                      ),
                      const SizedBox(height: 6),
                      _ActionSwitch(
                        actions: RoutingAction.values,
                        value: _action,
                        showIcons: size.width >= 380,
                        onChanged: (a) => setState(() => _action = a),
                      ),
                      const SizedBox(height: 16),

                      // 1. Domain
                      _EditorSection(
                        key: const ValueKey('editor_section_domain'),
                        icon: Icons.language_rounded,
                        title: '1. Domain',
                        subtitle: 'Hostnames, *.wildcard, or geosite:ir (separate with commas)',
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.stretch,
                          children: [
                            Row(
                              children: [
                                Expanded(
                                  child: TextField(
                                    key: const ValueKey('rule_domain_field'),
                                    controller: _domainCtrl,
                                    style: choriMono(textTheme.bodySmall),
                                    decoration: const InputDecoration(
                                      hintText: 'example.com, *.ir, geosite:ir',
                                    ),
                                    onSubmitted: (_) =>
                                        _addCommaTokens(_domainCtrl, _domains),
                                  ),
                                ),
                                const SizedBox(width: 8),
                                OutlinedButton(
                                  onPressed: () =>
                                      _addCommaTokens(_domainCtrl, _domains),
                                  child: const Text('Add'),
                                ),
                              ],
                            ),
                            if (_domains.isNotEmpty) ...[
                              const SizedBox(height: 8),
                              Wrap(
                                spacing: 6,
                                runSpacing: 6,
                                children: [
                                  for (final d in _domains)
                                    InputChip(
                                      label: Text(
                                        d,
                                        style: choriMono(textTheme.bodySmall),
                                      ),
                                      deleteIcon: const MouseRegion(
                                        cursor: SystemMouseCursors.click,
                                        child: Icon(Icons.cancel),
                                      ),
                                      onDeleted: () =>
                                          setState(() => _domains.remove(d)),
                                    ),
                                ],
                              ),
                            ],
                          ],
                        ),
                      ),
                      const SizedBox(height: 12),

                      // 2. IP
                      _EditorSection(
                        key: const ValueKey('editor_section_ip'),
                        icon: Icons.hub_outlined,
                        title: '2. IP / CIDR',
                        subtitle:
                            'IPs, CIDR ranges, or geoip:ir / geoip:private',
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.stretch,
                          children: [
                            Row(
                              children: [
                                Expanded(
                                  child: TextField(
                                    key: const ValueKey('rule_ip_field'),
                                    controller: _ipCtrl,
                                    style: choriMono(textTheme.bodySmall),
                                    decoration: const InputDecoration(
                                      hintText:
                                          '1.1.1.1, 10.20.0.0/16, geoip:ir',
                                    ),
                                    onSubmitted: (_) =>
                                        _addCommaTokens(_ipCtrl, _ips),
                                  ),
                                ),
                                const SizedBox(width: 8),
                                OutlinedButton(
                                  onPressed: () =>
                                      _addCommaTokens(_ipCtrl, _ips),
                                  child: const Text('Add'),
                                ),
                              ],
                            ),
                            if (_ips.isNotEmpty) ...[
                              const SizedBox(height: 8),
                              Wrap(
                                spacing: 6,
                                runSpacing: 6,
                                children: [
                                  for (final ip in _ips)
                                    InputChip(
                                      label: Text(
                                        ip,
                                        style: choriMono(textTheme.bodySmall),
                                      ),
                                      deleteIcon: const MouseRegion(
                                        cursor: SystemMouseCursors.click,
                                        child: Icon(Icons.cancel),
                                      ),
                                      onDeleted: () =>
                                          setState(() => _ips.remove(ip)),
                                    ),
                                ],
                              ),
                            ],
                          ],
                        ),
                      ),
                      const SizedBox(height: 12),

                      // 3. Port
                      _EditorSection(
                        key: const ValueKey('editor_section_port'),
                        icon: Icons.pin_outlined,
                        title: '3. Port',
                        subtitle: 'Single port, comma list, or range',
                        child: TextField(
                          key: const ValueKey('rule_port_field'),
                          controller: _portCtrl,
                          style: choriMono(textTheme.bodySmall),
                          decoration: const InputDecoration(
                            hintText: '443, 80,443, or 1000-2000',
                          ),
                        ),
                      ),
                      const SizedBox(height: 12),

                      // 4. Process
                      _EditorSection(
                        key: const ValueKey('editor_section_process'),
                        icon: Icons.apps_rounded,
                        title: '4. Process (VPN modes only)',
                        subtitle: Platform.isAndroid
                            ? 'Match an Android package name'
                            : 'Match app executable or folder path (like Proxifier)',
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.stretch,
                          children: [
                            if (isDesktop || Platform.isAndroid) ...[
                              Align(
                                alignment: Alignment.centerLeft,
                                child: OutlinedButton.icon(
                                  key: const ValueKey('pick_process_button'),
                                  onPressed: _pickProcess,
                                  icon: const Icon(
                                    Icons.search_rounded,
                                    size: 16,
                                  ),
                                  label: const Text('Pick App'),
                                ),
                              ),
                              const SizedBox(height: 10),
                            ],
                            Row(
                              children: [
                                Expanded(
                                  child: TextField(
                                    key: const ValueKey('rule_process_field'),
                                    controller: _procCtrl,
                                    style: choriMono(textTheme.bodySmall),
                                    decoration: InputDecoration(
                                      hintText: Platform.isAndroid
                                          ? 'com.android.chrome'
                                          : 'Discord.exe, chrome.exe, or C:/Games/',
                                    ),
                                    onSubmitted: (_) =>
                                        _addCommaTokens(_procCtrl, _processes),
                                  ),
                                ),
                                const SizedBox(width: 8),
                                OutlinedButton(
                                  onPressed: () =>
                                      _addCommaTokens(_procCtrl, _processes),
                                  child: const Text('Add'),
                                ),
                              ],
                            ),
                            if (_processes.isNotEmpty) ...[
                              const SizedBox(height: 8),
                              Wrap(
                                spacing: 6,
                                runSpacing: 6,
                                children: [
                                  for (final proc in _processes)
                                    InputChip(
                                      label: Text(
                                        proc,
                                        style: choriMono(textTheme.bodySmall),
                                      ),
                                      deleteIcon: const MouseRegion(
                                        cursor: SystemMouseCursors.click,
                                        child: Icon(Icons.cancel),
                                      ),
                                      onDeleted: () => setState(
                                        () => _processes.remove(proc),
                                      ),
                                    ),
                                ],
                              ),
                            ],
                          ],
                        ),
                      ),
                      const SizedBox(height: 12),

                      // 5. Protocol
                      _EditorSection(
                        key: const ValueKey('editor_section_protocol'),
                        icon: Icons.swap_horiz_rounded,
                        title: '5. Protocol',
                        subtitle: 'Transport protocol to match',
                        child: Builder(
                          builder: (context) {
                            const networks = ['', 'tcp', 'udp'];
                            const labels = ['All', 'TCP', 'UDP'];
                            return GlassSegmented(
                              selected: math.max(0, networks.indexOf(_network)),
                              onChanged: (i) =>
                                  setState(() => _network = networks[i]),
                              children: [
                                for (int i = 0; i < networks.length; i++)
                                  GlassSegmentItem(
                                    label: labels[i],
                                    selected: _network == networks[i],
                                    onTap: () =>
                                        setState(() => _network = networks[i]),
                                  ),
                              ],
                            );
                          },
                        ),
                      ),
                    ],
                  ),
                ),
              ),
              if (_error.isNotEmpty) ...[
                const SizedBox(height: 12),
                Semantics(
                  liveRegion: true,
                  child: Text(
                    _error,
                    maxLines: 5,
                    overflow: TextOverflow.ellipsis,
                    style: textTheme.bodySmall?.copyWith(color: p.danger),
                  ),
                ),
              ],
              const SizedBox(height: 16),
              Row(
                children: [
                  if (widget.existing != null &&
                      !widget.existing!.isLockedBuiltin)
                    TextButton.icon(
                      key: const ValueKey('delete_routing_rule_button'),
                      style: TextButton.styleFrom(foregroundColor: p.danger),
                      onPressed: () =>
                          Navigator.of(context)
                              .pop(const _RuleEditorResult.deleted()),
                      icon: const Icon(Icons.delete_outline_rounded, size: 18),
                      label: const Text('Delete'),
                    ),
                  const Spacer(),
                  TextButton(
                    onPressed: () => Navigator.of(context).pop(),
                    child: const Text('Cancel'),
                  ),
                  const SizedBox(width: 8),
                  ElevatedButton(
                    key: const ValueKey('save_routing_rule_button'),
                    onPressed: _checking ? null : _save,
                    child: const Text('Save Rule'),
                  ),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// Proxy / Direct / Block picker shared by the default rule and the rule
/// editor.
class _ActionSwitch extends StatelessWidget {
  const _ActionSwitch({
    required this.actions,
    required this.value,
    required this.onChanged,
    this.showIcons = false,
    this.segmentWidth,
  });

  final List<RoutingAction> actions;
  final RoutingAction value;
  final ValueChanged<RoutingAction> onChanged;
  final bool showIcons;
  final double? segmentWidth;

  static IconData _icon(RoutingAction a) => switch (a) {
    RoutingAction.proxy => Icons.vpn_lock_rounded,
    RoutingAction.direct => Icons.alt_route_rounded,
    RoutingAction.block => Icons.block_rounded,
  };

  @override
  Widget build(BuildContext context) {
    return GlassSegmented(
      selected: math.max(0, actions.indexOf(value)),
      onChanged: (i) => onChanged(actions[i]),
      segmentWidth: segmentWidth,
      children: [
        for (final a in actions)
          GlassSegmentItem(
            label: a.label,
            icon: showIcons ? _icon(a) : null,
            selected: a == value,
            onTap: () => onChanged(a),
          ),
      ],
    );
  }
}
