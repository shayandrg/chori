import 'dart:async';
import 'dart:io';

import 'package:flutter/foundation.dart' show listEquals;
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../models/models.dart';
import '../theme/app_theme.dart';

import 'glass.dart';
import 'glass_segmented.dart';

class _AppDialog extends StatelessWidget {
  const _AppDialog({required this.child});
  final Widget child;

  @override
  Widget build(BuildContext context) => Dialog(
    backgroundColor: Colors.transparent,
    elevation: 0,
    insetPadding: const EdgeInsets.symmetric(horizontal: 14, vertical: 16),
    child: ConstrainedBox(
      constraints: const BoxConstraints(maxWidth: 480, maxHeight: 600),
      child: Glass(
        padding: const EdgeInsets.all(16),
        child: GlassInputTheme(child: child),
      ),
    ),
  );
}

class ProcessPickerDialog extends StatefulWidget {
  const ProcessPickerDialog({super.key, required this.onFetchProcesses});

  final Future<List<RunningProcess>> Function() onFetchProcesses;

  @override
  State<ProcessPickerDialog> createState() => _ProcessPickerDialogState();
}

class _ProcessPickerDialogState extends State<ProcessPickerDialog> {
  final TextEditingController _searchCtrl = TextEditingController();
  final Set<String> _selected = {};

  final _custom = TextEditingController();
  bool _grid = true;
  bool _showSystem = false;

  Set<String> get _result => {
    ..._selected,
    if (_custom.text.trim().isNotEmpty) _custom.text.trim(),
  };

  void _submit() {
    if (_result.isNotEmpty) Navigator.of(context).pop(_result.toList());
  }

  void _toggle(String name) => setState(() {
    if (!_selected.add(name)) _selected.remove(name);
  });

  /// In the order of the core: open apps, the last used, the rest, and
  /// then what the checkbox shows.
  List<RunningProcess> _all = const [];

  /// Programs that come along with another app in the list.
  Set<String> _helpers = const {};

  static bool _ofSystem(RunningProcess app) =>
      app.group == 'system' || app.group == 'background';
  bool _loading = true;
  String _error = '';

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void dispose() {
    _searchCtrl.dispose();
    _custom.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _error = '';
    });
    try {
      final list = await widget.onFetchProcesses();
      if (!mounted) return;
      setState(() {
        _all = list;
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = '$e';
        _loading = false;
      });
    }
  }

  static const _groups = {
    'open': 'Open',
    'recent': 'Recently used',
    '': 'Other apps',
    'system': 'System apps',
    'background': 'Background programs',
  };

  static bool _named(RunningProcess app, String q) =>
      app.name.toLowerCase().contains(q) || app.label.toLowerCase().contains(q);

  /// A helper is listed under its app, and on its own only when the search
  /// names it.
  bool _shows(RunningProcess app, String q) {
    if (_helpers.contains(app.name)) return q.isNotEmpty && _named(app, q);
    return _named(app, q) ||
        app.exePath.toLowerCase().contains(q) ||
        app.helpers.any((helper) => _named(helper, q));
  }

  Widget _tiles(List<RunningProcess> apps) => SliverGrid.builder(
    gridDelegate: SliverGridDelegateWithMaxCrossAxisExtent(
      maxCrossAxisExtent: 92,
      mainAxisExtent: _AppSquare.namedHeight(context),
      mainAxisSpacing: 8,
      crossAxisSpacing: 8,
    ),
    itemCount: apps.length,
    itemBuilder: (_, i) {
      final app = apps[i];
      return _AppSquare(
        key: ValueKey(app.name),
        label: app.label.isEmpty ? app.name : '${app.label}\n${app.name}',
        name: app.label.isEmpty
            ? app.name.replaceFirst(RegExp(r'\.exe$', caseSensitive: false), '')
            : app.label,
        selected: _selected.contains(app.name),
        onTap: () => _toggle(app.name),
        badge: _HelperBadge.of(app),
        child: _AppIcon.of(app, size: 40),
      );
    },
  );

  Widget _rows(List<RunningProcess> apps) => SliverList.builder(
    itemCount: apps.length,
    itemBuilder: (context, i) {
      final app = apps[i];
      final detail = app.label.isEmpty ? app.exePath : app.name;
      return CheckboxListTile(
        key: ValueKey(app.name),
        contentPadding: const EdgeInsets.symmetric(horizontal: 4),
        secondary: _AppIcon.of(app),
        dense: true,
        value: _selected.contains(app.name),
        title: Row(
          children: [
            Flexible(
              child: Text(
                app.shownName,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
              ),
            ),
            if (_HelperBadge.of(app) case final Widget badge) ...[
              const SizedBox(width: 4),
              badge,
            ],
          ],
        ),
        subtitle: detail.isEmpty
            ? null
            : Text(
                detail,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: Theme.of(context).textTheme.bodySmall
                    ?.copyWith(color: ChoriTheme.paletteOf(context).subtleInk),
              ),
        onChanged: (_) => _toggle(app.name),
      );
    },
  );

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);

    final q = _searchCtrl.text.trim().toLowerCase();
    // A selected app stays in sight.
    final apps = [
      for (final app in _all)
        if (_showSystem || !_ofSystem(app) || _selected.contains(app.name)) app,
    ];
    _helpers = _helperNames(apps);
    final found = apps.where((app) => _shows(app, q));
    // Every Store app has "Microsoft" or "WindowsApps" in its folder.
    final filtered = [
      ...found.where((app) => _named(app, q)),
      ...found.where((app) => !_named(app, q)),
    ];

    // Search results have their own order, and a phone may not know any groups.
    final sections = q.isNotEmpty || filtered.every((app) => app.group.isEmpty)
        ? [('', filtered)]
        : [
            for (final MapEntry(key: group, value: title) in _groups.entries)
              (title, [...filtered.where((app) => app.group == group)]),
          ];

    final count = _result.length;
    return _AppDialog(
      child: LayoutBuilder(
        builder: (context, bounds) {
          final height = bounds.maxHeight.clamp(338.0, 600.0);
          return SingleChildScrollView(
            child: SizedBox(
              height: height,
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Row(
                    children: [
                      Expanded(
                        child: Text(
                          'Select apps',
                          style: Theme.of(context).textTheme.titleLarge,
                        ),
                      ),
                      IconButton(
                        tooltip: 'Refresh',
                        onPressed: _loading ? null : _load,
                        icon: const Icon(Icons.refresh_rounded, size: 20),
                      ),
                      GlassSegmented(
                        selected: _grid ? 0 : 1,
                        segmentWidth: 38,
                        onChanged: (i) => setState(() => _grid = i == 0),
                        children: [
                          for (final grid in [true, false])
                            GlassSegmentTap(
                              selected: _grid == grid,
                              semanticLabel: grid ? 'Grid view' : 'List view',
                              onTap: () => setState(() => _grid = grid),
                              child: Tooltip(
                                message: grid ? 'Grid view' : 'List view',
                                child: Icon(
                                  grid
                                      ? Icons.grid_view_rounded
                                      : Icons.view_list_rounded,
                                  size: 18,
                                ),
                              ),
                            ),
                        ],
                      ),
                    ],
                  ),
                  const SizedBox(height: 12),
                  TextField(
                    controller: _searchCtrl,
                    decoration: const InputDecoration(
                      prefixIcon: Icon(Icons.search_rounded, size: 19),
                      hintText: 'Search apps',
                    ),
                    onChanged: (_) => setState(() {}),
                  ),
                  if (_all.any(_ofSystem))
                    Padding(
                      padding: const EdgeInsets.symmetric(vertical: 4),
                      child: CheckboxListTile(
                        key: const ValueKey('show_system_apps'),
                        value: _showSystem,
                        onChanged: (value) =>
                            setState(() => _showSystem = value!),
                        title: const Text('Show system apps'),
                        controlAffinity: ListTileControlAffinity.leading,
                        contentPadding: EdgeInsets.zero,
                        horizontalTitleGap: 4,
                        minTileHeight: 32,
                        dense: true,
                        visualDensity: VisualDensity.compact,
                        shape: RoundedRectangleBorder(
                          borderRadius: BorderRadius.circular(8),
                        ),
                      ),
                    )
                  else
                    const SizedBox(height: 12),
                  Expanded(
                    child: _loading
                        ? const Center(child: CircularProgressIndicator())
                        : _error.isNotEmpty
                        ? Center(
                            child: Text(
                              _error,
                              maxLines: 2,
                              overflow: TextOverflow.ellipsis,
                              style: TextStyle(color: p.danger),
                            ),
                          )
                        : filtered.isEmpty
                        ? Center(
                            child: Text(
                              _all.any((app) => _shows(app, q))
                                  ? 'Only hidden apps match'
                                  : 'No apps found',
                            ),
                          )
                        : CustomScrollView(
                            key: ValueKey(_grid),
                            primary: false,
                            slivers: [
                              for (final (title, apps) in sections)
                                if (apps.isNotEmpty) ...[
                                  if (title.isNotEmpty)
                                    SliverToBoxAdapter(
                                      child: _GroupHeading(
                                        title,
                                        first: identical(
                                          apps,
                                          sections.firstWhere((s) => s.$2.isNotEmpty).$2,
                                        ),
                                      ),
                                    ),
                                  _grid ? _tiles(apps) : _rows(apps),
                                ],
                            ],
                          ),
                  ),
                  Divider(height: 24, color: glassFillEdge(context)),
                  TextField(
                    key: const ValueKey('custom_app_name'),
                    controller: _custom,
                    decoration: InputDecoration(
                      prefixIcon: const Icon(Icons.edit_outlined, size: 18),
                      labelText: Platform.isAndroid
                          ? 'Custom package name'
                          : 'Custom app name',
                      hintText: Platform.isAndroid
                          ? 'com.android.chrome'
                          : Platform.isWindows
                          ? 'chrome.exe'
                          : Platform.isMacOS
                          ? 'Safari'
                          : 'firefox',
                    ),
                    onChanged: (_) => setState(() {}),
                    onSubmitted: (_) => _submit(),
                  ),
                  const SizedBox(height: 14),
                  Row(
                    children: [
                      Expanded(
                        child: OutlinedButton(
                          style: glassButtonStyle(context),
                          onPressed: () => Navigator.pop(context),
                          child: const Text('Cancel'),
                        ),
                      ),
                      const SizedBox(width: 10),
                      Expanded(
                        child: ElevatedButton(
                          onPressed: count == 0 ? null : _submit,
                          child: Text(count == 0 ? 'Add' : 'Add ($count)'),
                        ),
                      ),
                    ],
                  ),
                ],
              ),
            ),
          );
        },
      ),
    );
  }
}

class _AppSurface extends StatelessWidget {
  const _AppSurface({required this.child, this.radius = 16});
  final Widget child;
  final double radius;

  @override
  Widget build(BuildContext context) => Material(
    color: glassFillColor(context),
    shape: glassFillShape(context, radius: radius),
    clipBehavior: Clip.antiAlias,
    child: child,
  );
}

class _GroupHeading extends StatelessWidget {
  const _GroupHeading(this.title, {required this.first});
  final String title;
  final bool first;

  @override
  Widget build(BuildContext context) => Semantics(
    header: true,
    child: Padding(
      padding: EdgeInsets.fromLTRB(4, first ? 0 : 20, 4, 8),
      child: Text(
        title,
        style: Theme.of(context).textTheme.labelSmall?.copyWith(
          color: glassSecondaryInk(context),
          fontWeight: FontWeight.w600,
        ),
      ),
    ),
  );
}

class _AppSquare extends StatefulWidget {
  const _AppSquare({
    super.key,
    required this.label,
    required this.child,
    required this.onTap,
    this.name,
    this.selected,
    this.badge,
  });
  final String label;

  /// Shown under an icon of 40. A long one ends in "…" and slides on hover.
  final String? name;
  final Widget child;
  final VoidCallback? onTap;
  final Widget? badge;

  final bool? selected;

  static const _nameSize = 11.0;
  static const _nameLine = 1.25;

  /// The same for every name, so that all squares line up.
  static double namedHeight(BuildContext context) =>
      64 +
      (MediaQuery.textScalerOf(context).scale(_nameSize) * _nameLine)
          .ceilToDouble();

  @override
  State<_AppSquare> createState() => _AppSquareState();
}

class _AppSquareState extends State<_AppSquare> {
  bool _hover = false;
  bool _focus = false;

  Widget _named(BuildContext context, String name) => Padding(
    padding: const EdgeInsets.fromLTRB(6, 10, 6, 8),
    child: Column(
      children: [
        widget.child,
        const SizedBox(height: 6),
        Expanded(
          child: _SlidingName(
            name,
            sliding: _hover || _focus,
            style: Theme.of(context).textTheme.labelSmall!.copyWith(
              color: ChoriTheme.paletteOf(context).ink,
              fontSize: _AppSquare._nameSize,
              height: _AppSquare._nameLine,
              letterSpacing: 0,
            ),
          ),
        ),
      ],
    ),
  );

  @override
  Widget build(BuildContext context) {
    final _AppSquare(:label, :child, :onTap, :name, :selected, :badge) = widget;
    return Tooltip(
      message: label,
      // Below the square, where it does not cover the name.
      verticalOffset: name == null
          ? null
          : _AppSquare.namedHeight(context) / 2 + 4,
      waitDuration: name == null ? null : const Duration(seconds: 1),
      child: Semantics(
        selected: selected,
        button: onTap != null,
        child: _AppSurface(
          radius: 12,
          child: InkWell(
            borderRadius: BorderRadius.circular(12),
            onTap: onTap,
            onHover: (value) => setState(() => _hover = value),
            onFocusChange: (value) => setState(() => _focus = value),
            mouseCursor: onTap == null
                ? SystemMouseCursors.basic
                : SystemMouseCursors.click,
            child: Stack(
              fit: StackFit.expand,
              alignment: Alignment.center,
              children: [
                if (selected == true)
                  const Positioned.fill(child: GlassLens(radius: 12)),
                if (name case final String name)
                  _named(context, name)
                else
                  Center(child: child),
                if (selected == true)
                  Positioned(
                    top: 2,
                    right: 2,
                    child: Icon(
                      Icons.check_circle_rounded,
                      size: 16,
                      color: ChoriTheme.paletteOf(context).accent,
                    ),
                  ),
                if (badge case final Widget corner)
                  Positioned(
                    top: name == null ? null : 29,
                    bottom: name == null ? 0 : null,
                    right: 0,
                    child: corner,
                  ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// One line of text. While [sliding], a line that does not fit moves to the
/// left and comes back in from the right.
class _SlidingName extends StatelessWidget {
  const _SlidingName(this.name, {required this.sliding, required this.style});
  final String name;
  final bool sliding;
  final TextStyle style;

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, bounds) {
      if (sliding && !MediaQuery.disableAnimationsOf(context)) {
        final line = TextPainter(
          text: TextSpan(text: name, style: style),
          textDirection: Directionality.of(context),
          textScaler: MediaQuery.textScalerOf(context),
          maxLines: 1,
        )..layout();
        final width = line.width;
        line.dispose();
        if (width > bounds.maxWidth) {
          return _Marquee(
            key: ValueKey((name, width)),
            width: width,
            child: Text(name, maxLines: 1, softWrap: false, style: style),
          );
        }
      }
      return Text(
        name,
        maxLines: 1,
        softWrap: false,
        overflow: TextOverflow.ellipsis,
        textAlign: TextAlign.center,
        style: style,
      );
    },
  );
}

class _Marquee extends StatefulWidget {
  const _Marquee({super.key, required this.width, required this.child});
  final double width;
  final Widget child;

  @override
  State<_Marquee> createState() => _MarqueeState();
}

class _MarqueeState extends State<_Marquee>
    with SingleTickerProviderStateMixin {
  static const _gap = 28.0;
  static const _rest = 500; // ms at the start of every round
  static const _speed = 40; // pixels per second

  late final double _way = widget.width + _gap;
  late final int _travel = (_way / _speed * 1000).round();
  late final AnimationController _round = AnimationController(
    vsync: this,
    duration: Duration(milliseconds: _rest + _travel),
  )..repeat();
  late final Animation<double> _shift = _round.drive(
    Tween(
      begin: 0.0,
      end: -_way,
    ).chain(CurveTween(curve: Interval(_rest / (_rest + _travel), 1))),
  );

  @override
  void dispose() {
    _round.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => ClipRect(
    child: OverflowBox(
      alignment: AlignmentDirectional.topStart,
      minWidth: 0,
      maxWidth: double.infinity,
      child: AnimatedBuilder(
        animation: _shift,
        builder: (_, child) =>
            Transform.translate(offset: Offset(_shift.value, 0), child: child),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            widget.child,
            const SizedBox(width: _gap),
            ExcludeSemantics(child: widget.child),
          ],
        ),
      ),
    ),
  );
}

/// Names a selection the way the core compares it.
String _appKey(String name) {
  final key = name.toLowerCase();
  return key.endsWith('.exe') ? key.substring(0, key.length - 4) : key;
}

/// Installed apps, and two programs that start each other, stay in the list.
Set<String> _helperNames(List<RunningProcess> apps) {
  final byName = {for (final app in apps) app.name: app};
  return {
    for (final app in apps)
      for (final helper in app.helpers)
        if (helper.label.isEmpty &&
            !(byName[helper.name]?.helpers.any((h) => h.name == app.name) ??
                false))
          helper.name,
  };
}

/// Counts the programs that come along with an app, and lists them on a tap.
class _HelperBadge extends StatefulWidget {
  const _HelperBadge(this.app);
  final RunningProcess app;

  static Widget? of(RunningProcess? app) =>
      app == null || app.helpers.isEmpty ? null : _HelperBadge(app);

  @override
  State<_HelperBadge> createState() => _HelperBadgeState();
}

class _HelperBadgeState extends State<_HelperBadge> {
  bool _hover = false;
  bool _focus = false;

  static String _folder(String path) {
    final end = path.lastIndexOf('/');
    return end < 0 ? '' : path.substring(0, end);
  }

  /// Where the helper is, seen from the app.
  String _place(RunningProcess helper) {
    final home = _folder(widget.app.exePath);
    final folder = _folder(helper.exePath);
    if (folder == home) return 'Same folder';
    final bundle = home.indexOf('.app/Contents');
    if (bundle >= 0 && folder.startsWith(home.substring(0, bundle + 5))) {
      return 'Inside the app';
    }
    final place = folder.startsWith('$home/')
        ? folder.substring(home.length + 1)
        : folder;
    return Platform.isWindows ? place.replaceAll('/', '\\') : place;
  }

  void _open() {
    final app = widget.app;
    final box = context.findRenderObject()! as RenderBox;
    final overlay =
        Navigator.of(context).overlay!.context.findRenderObject()! as RenderBox;
    final corner = box.localToGlobal(
      box.size.bottomLeft(const Offset(0, 4)),
      ancestor: overlay,
    );
    showMenu<void>(
      context: context,
      position: RelativeRect.fromSize(
        corner & Size(box.size.width, 0),
        overlay.size,
      ),
      constraints: const BoxConstraints(minWidth: 220, maxWidth: 280),
      color: Colors.transparent,
      surfaceTintColor: Colors.transparent,
      shadowColor: Colors.transparent,
      elevation: 0,
      menuPadding: EdgeInsets.zero,
      shape: kGlassMenuShape,
      items: [
        GlassMenu<void>(
          items: [
            GlassMenuHeading('Included with ${app.shownName}'),
            for (final helper in app.helpers)
              GlassMenuNote(
                label: helper.name,
                subtitle: _place(helper),
                leading: _AppIcon.of(helper),
              ),
          ],
        ),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final helpers = widget.app.helpers;
    final message = helpers.length == 1
        ? 'Also includes ${helpers.single.name}'
        : 'Also includes ${helpers.length} programs';
    return Tooltip(
      message: message,
      excludeFromSemantics: true,
      child: Semantics(
        button: true,
        label: message,
        excludeSemantics: true,
        onTap: _open,
        child: InkWell(
          customBorder: const StadiumBorder(),
          overlayColor: const WidgetStatePropertyAll(Colors.transparent),
          onHover: (value) => setState(() => _hover = value),
          onFocusChange: (value) => setState(() => _focus = value),
          onTap: _open,
          child: Padding(
            padding: const EdgeInsets.all(2),
            child: Container(
              constraints: const BoxConstraints(minWidth: 20),
              height: 20,
              padding: const EdgeInsets.symmetric(horizontal: 2),
              decoration: ShapeDecoration(
                color: _hover ? p.accent : p.recessed,
                shape: StadiumBorder(
                  side: BorderSide(
                    color: _focus ? p.ink : p.subtleInk,
                    width: _focus ? 2 : 1,
                  ),
                ),
              ),
              child: Center(
                widthFactor: 1,
                child: Text(
                  '+${helpers.length}',
                  textScaler: TextScaler.noScaling,
                  style: Theme.of(context).textTheme.labelSmall?.copyWith(
                    color: _hover ? p.onAccent : p.ink,
                    fontSize: 11,
                    height: 1,
                    letterSpacing: 0,
                    fontWeight: FontWeight.w600,
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

class SelectedAppsBox extends StatefulWidget {
  const SelectedAppsBox({
    super.key,
    required this.apps,
    required this.onChanged,
    required this.onFetchProcesses,
    this.header,
  });

  final List<String> apps;
  final ValueChanged<List<String>>? onChanged;
  final Future<List<RunningProcess>> Function() onFetchProcesses;
  final Widget? header;

  @override
  State<SelectedAppsBox> createState() => _SelectedAppsBoxState();
}

class _SelectedAppsBoxState extends State<SelectedAppsBox>
    with WidgetsBindingObserver {
  /// The last look at each app, which stays when the app closes.
  final _seen = <String, RunningProcess>{};
  Timer? _retry;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _look();
  }

  @override
  void didUpdateWidget(SelectedAppsBox oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (!listEquals(widget.apps, oldWidget.apps)) _look();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) _look();
  }

  @override
  void dispose() {
    _retry?.cancel();
    WidgetsBinding.instance.removeObserver(this);
    super.dispose();
  }

  Future<void> _look() async {
    _retry?.cancel();
    // An Android package already covers all of its processes.
    if (Platform.isAndroid || Platform.isIOS || widget.apps.isEmpty) return;
    var found = const <RunningProcess>[];
    try {
      found = await widget.onFetchProcesses();
    } catch (_) {
      // Only the badges and the icons of closed apps depend on this.
    }
    if (!mounted) return;
    if (found.isEmpty) {
      // The core may still be starting.
      _retry?.cancel();
      _retry = Timer(const Duration(seconds: 3), _look);
      return;
    }
    setState(() {
      for (final app in found) {
        final before = _seen[_appKey(app.name)];
        // Some helpers are only found while the app runs.
        if (app.count == 0 &&
            app.helpers.length < (before?.helpers.length ?? 0)) {
          continue;
        }
        _seen[_appKey(app.name)] = app;
      }
    });
  }

  Future<void> _add(BuildContext context) async {
    final added = await showDialog<List<String>>(
      context: context,
      builder: (_) =>
          ProcessPickerDialog(onFetchProcesses: widget.onFetchProcesses),
    );
    if (!context.mounted || added == null) return;
    final next = {...widget.apps, ...added};
    if (next.length != widget.apps.length) {
      widget.onChanged?.call(next.toList());
    }
  }

  Future<void> _remove(BuildContext context, String name) async {
    if (Platform.isAndroid || Platform.isIOS) {
      final confirmed = await showDialog<bool>(
        context: context,
        builder: (ctx) => _AppDialog(
          child: SingleChildScrollView(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('Remove app?', style: Theme.of(ctx).textTheme.titleLarge),
                const SizedBox(height: 12),
                Text('Remove $name from Selected apps?'),
                const SizedBox(height: 16),
                Row(
                  mainAxisAlignment: MainAxisAlignment.end,
                  children: [
                    OutlinedButton(
                      style: glassButtonStyle(ctx),
                      onPressed: () => Navigator.pop(ctx),
                      child: const Text('Cancel'),
                    ),
                    const SizedBox(width: 8),
                    ElevatedButton(
                      onPressed: () => Navigator.pop(ctx, true),
                      child: const Text('Remove'),
                    ),
                  ],
                ),
              ],
            ),
          ),
        ),
      );
      if (!context.mounted || confirmed != true) return;
    }
    widget.onChanged?.call([...widget.apps]..remove(name));
  }

  @override
  Widget build(BuildContext context) {
    final header = widget.header;
    final content = Padding(
      padding: header == null ? const EdgeInsets.all(10) : EdgeInsets.zero,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          header ??
              Text(
                'Apps using the VPN',
                style: Theme.of(context).textTheme.labelLarge,
              ),
          Padding(
            padding: header == null
                ? const EdgeInsets.only(top: 8)
                : const EdgeInsets.fromLTRB(44, 0, 16, 12),
            child: ConstrainedBox(
              constraints: BoxConstraints(
                maxHeight: header != null ? 208 : 100,
              ),
              child: SingleChildScrollView(
                primary: false,
                child: Wrap(
                  spacing: 6,
                  runSpacing: 6,
                  children: [
                    for (final name in widget.apps)
                      _AppTile(
                        key: ValueKey(name),
                        name: name,
                        app: _seen[_appKey(name)],
                        onRemove: () => _remove(context, name),
                      ),
                    SizedBox.square(
                      dimension: 46,
                      child: _AppSquare(
                        label: 'Add apps',
                        onTap: () => _add(context),
                        child: const Icon(Icons.add_rounded),
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),
        ],
      ),
    );
    return header == null
        ? _AppSurface(child: content)
        : Material(type: MaterialType.transparency, child: content);
  }
}

class _AppTile extends StatefulWidget {
  const _AppTile({
    super.key,
    required this.name,
    required this.onRemove,
    this.app,
  });
  final String name;
  final VoidCallback onRemove;
  final RunningProcess? app;

  @override
  State<_AppTile> createState() => _AppTileState();
}

class _AppTileState extends State<_AppTile> {
  bool hover = false;
  bool focused = false;

  @override
  Widget build(BuildContext context) {
    final shown = hover || focused;
    final mobile = Platform.isAndroid || Platform.isIOS;
    return SizedBox.square(
      dimension: 46,
      child: MouseRegion(
        onEnter: (_) => setState(() => hover = true),
        onExit: (_) => setState(() => hover = false),
        child: _AppSquare(
          label: widget.name,
          onTap: mobile ? widget.onRemove : null,
          badge: _HelperBadge.of(widget.app),
          child: Stack(
            fit: StackFit.expand,
            children: [
              Center(child: _AppIcon.of(widget.app, name: widget.name)),
              if (!mobile)
                Positioned(
                  top: 0,
                  right: 0,
                  // Always there, so that Tab reaches it.
                  child: IgnorePointer(
                    ignoring: !shown,
                    child: Opacity(
                      opacity: shown ? 1 : 0,
                      child: Focus(
                        canRequestFocus: false,
                        skipTraversal: true,
                        includeSemantics: false,
                        onFocusChange: (v) => setState(() => focused = v),
                        child: IconButton.filled(
                          tooltip: 'Remove ${widget.name}',
                          constraints: const BoxConstraints.tightFor(
                            width: 23,
                            height: 23,
                          ),
                          padding: EdgeInsets.zero,
                          iconSize: 16,
                          onPressed: widget.onRemove,
                          icon: const Icon(Icons.close),
                        ),
                      ),
                    ),
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }
}

class _AppIcon extends StatefulWidget {
  const _AppIcon(this.name, this.place, this.size);

  /// Without a look at the app, Windows can still find a running one by [name].
  factory _AppIcon.of(RunningProcess? app, {String? name, double size = 28}) {
    final file = name ?? app!.name;
    if (Platform.isAndroid || app == null) return _AppIcon(file, file, size);
    if (app.icon.isNotEmpty) return _AppIcon(file, app.icon, size);
    if (app.exePath.isEmpty) return _AppIcon(file, file, size);
    if (!Platform.isWindows) return _AppIcon(file, app.exePath, size);
    // The core returns slash-separated paths. Windows shell APIs need backslashes.
    return _AppIcon(file, app.exePath.replaceAll('/', '\\'), size);
  }

  final String name;
  final String place;
  final double size;

  /// By place, and by name for when only that is known.
  static final _cache = <String, Uint8List>{};

  static Future<Uint8List?> _load(String name, String place) async {
    final channel = MethodChannel(
      Platform.isAndroid
          ? 'dev.choriconnect/bridge'
          : 'dev.choriconnect/desktop_tray',
    );
    try {
      final bytes = await channel.invokeMethod<Uint8List>('appIcon', place);
      if (bytes == null || bytes.isEmpty) return null;
      if (_cache.length >= 2048) _cache.clear();
      return _cache[place] = _cache[name] = bytes;
    } on PlatformException {
      return null;
    } on MissingPluginException {
      return null;
    }
  }

  @override
  State<_AppIcon> createState() => _AppIconState();
}

class _AppIconState extends State<_AppIcon> {
  Uint8List? _bytes;

  @override
  void initState() {
    super.initState();
    _find();
  }

  @override
  void didUpdateWidget(_AppIcon oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.name != oldWidget.name || widget.place != oldWidget.place) {
      _find();
    }
  }

  Future<void> _find() async {
    final _AppIcon(:name, :place) = widget;
    _bytes = _AppIcon._cache[place] ?? _AppIcon._cache[name];
    if (_bytes != null) return;
    final bytes = await _AppIcon._load(name, place);
    if (!mounted || bytes == null || widget.name != name) return;
    setState(() => _bytes = bytes);
  }

  @override
  Widget build(BuildContext context) {
    final name = widget.name;
    final bytes = _bytes;
    return SizedBox.square(
      dimension: widget.size,
      child: bytes != null
          ? Image.memory(bytes)
          : Center(
              child: Text(
                name.isEmpty ? '?' : name.characters.first.toUpperCase(),
                style: Theme.of(context).textTheme.titleMedium,
              ),
            ),
    );
  }
}
