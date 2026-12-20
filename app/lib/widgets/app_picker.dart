import 'dart:io';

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

  List<RunningProcess> _all = const [];
  List<RunningProcess> _gridApps = const [];
  final _icons = <RunningProcess, Future<Uint8List?>>{};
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
      // Resolve in small batches so native lookups don't flood the UI thread.
      _icons.clear();
      final withIcons = <RunningProcess>[];
      final withoutIcons = <RunningProcess>[];
      for (var start = 0; start < list.length; start += 12) {
        final batch = list.skip(start).take(12);
        for (final app in batch) {
          _icons[app] = _AppIcon.load(app.name, app.exePath);
        }
        for (final app in batch) {
          final bytes = await _icons[app]!;
          (bytes == null ? withoutIcons : withIcons).add(app);
        }
        if (!mounted) return;
      }
      setState(() {
        _gridApps = [...withIcons, ...withoutIcons];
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

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);

    final q = _searchCtrl.text.trim().toLowerCase();
    final apps = _grid ? _gridApps : _all;
    final filtered = q.isEmpty
        ? apps
        : apps
              .where(
                (item) =>
                    item.name.toLowerCase().contains(q) ||
                    item.label.toLowerCase().contains(q) ||
                    item.exePath.toLowerCase().contains(q),
              )
              .toList();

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
                        ? const Center(child: Text('No apps found'))
                        : _grid
                        ? GridView.builder(
                            primary: false,
                            gridDelegate:
                                const SliverGridDelegateWithMaxCrossAxisExtent(
                                  maxCrossAxisExtent: 64,
                                  mainAxisSpacing: 8,
                                  crossAxisSpacing: 8,
                                ),
                            itemCount: filtered.length,
                            itemBuilder: (_, i) {
                              final app = filtered[i];
                              return _AppSquare(
                                label: app.label.isEmpty ? app.name : app.label,
                                selected: _selected.contains(app.name),
                                onTap: () => _toggle(app.name),
                                child: _AppIcon(app.name, icon: _icons[app]),
                              );
                            },
                          )
                        : ListView.builder(
                            primary: false,
                            itemCount: filtered.length,
                            itemBuilder: (_, i) {
                              final app = filtered[i];
                              final detail = app.label.isEmpty
                                  ? app.exePath
                                  : app.name;
                              return CheckboxListTile(
                                contentPadding: const EdgeInsets.symmetric(
                                  horizontal: 4,
                                ),
                                secondary: _AppIcon(
                                  app.name,
                                  icon: _icons[app],
                                ),
                                dense: true,
                                value: _selected.contains(app.name),
                                title: Text(
                                  app.label.isEmpty ? app.name : app.label,
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                ),
                                subtitle: detail.isEmpty
                                    ? null
                                    : Text(
                                        detail,
                                        maxLines: 1,
                                        overflow: TextOverflow.ellipsis,
                                        style: Theme.of(context)
                                            .textTheme
                                            .bodySmall
                                            ?.copyWith(color: p.subtleInk),
                                      ),
                                onChanged: (_) => _toggle(app.name),
                              );
                            },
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

class _AppSquare extends StatelessWidget {
  const _AppSquare({
    required this.label,
    required this.child,
    required this.onTap,
    this.selected,
  });
  final String label;
  final Widget child;
  final VoidCallback? onTap;

  final bool? selected;

  @override
  Widget build(BuildContext context) => Tooltip(
    message: label,
    child: Semantics(
      selected: selected,
      button: onTap != null,
      child: _AppSurface(
        radius: 12,
        child: InkWell(
          borderRadius: BorderRadius.circular(12),
          onTap: onTap,
          mouseCursor: onTap == null
              ? SystemMouseCursors.basic
              : SystemMouseCursors.click,
          child: Stack(
            fit: StackFit.expand,
            alignment: Alignment.center,
            children: [
              if (selected == true)
                const Positioned.fill(child: GlassLens(radius: 12)),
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
            ],
          ),
        ),
      ),
    ),
  );
}

class SelectedAppsBox extends StatelessWidget {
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

  Future<void> _add(BuildContext context) async {
    final added = await showDialog<List<String>>(
      context: context,
      builder: (_) => ProcessPickerDialog(onFetchProcesses: onFetchProcesses),
    );
    if (!context.mounted || added == null) return;
    final next = {...apps, ...added};
    if (next.length != apps.length) onChanged?.call(next.toList());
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
    onChanged?.call([...apps]..remove(name));
  }

  @override
  Widget build(BuildContext context) {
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
                    for (final name in apps)
                      _AppTile(
                        key: ValueKey(name),
                        name: name,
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
  const _AppTile({super.key, required this.name, required this.onRemove});
  final String name;
  final VoidCallback onRemove;

  @override
  State<_AppTile> createState() => _AppTileState();
}

class _AppTileState extends State<_AppTile> {
  bool hover = false;

  @override
  Widget build(BuildContext context) {
    final mobile = Platform.isAndroid || Platform.isIOS;
    return SizedBox.square(
      dimension: 46,
      child: MouseRegion(
        onEnter: (_) => setState(() => hover = true),
        onExit: (_) => setState(() => hover = false),
        child: _AppSquare(
          label: widget.name,
          onTap: mobile ? widget.onRemove : null,
          child: Stack(
            fit: StackFit.expand,
            children: [
              Center(child: _AppIcon(widget.name)),
              if (hover && !mobile)
                Positioned(
                  top: 0,
                  right: 0,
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
            ],
          ),
        ),
      ),
    );
  }
}

class _AppIcon extends StatefulWidget {
  const _AppIcon(this.name, {this.icon});
  final String name;
  final Future<Uint8List?>? icon;
  static final _cache = <String, Uint8List>{};

  static Future<Uint8List?> load(String name, String path) async {
    // The core returns slash-separated paths. Windows shell APIs need backslashes.
    final key = Platform.isWindows
        ? (path.isEmpty ? name : path).replaceAll('/', '\\')
        : name;
    final cached = _cache[key];
    if (cached != null) return cached;
    final channel = MethodChannel(
      Platform.isAndroid
          ? 'dev.choriconnect/bridge'
          : 'dev.choriconnect/desktop_tray',
    );
    try {
      final bytes = await channel.invokeMethod<Uint8List>('appIcon', key);
      if (bytes == null || bytes.isEmpty) return null;
      // The picker knows the path, while saved rules only store the name.
      if (_cache.length >= 512) _cache.clear();
      _cache[key] = _cache[name] = bytes;
      return bytes;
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
  late Future<Uint8List?> _icon = widget.icon ?? _AppIcon.load(widget.name, '');

  @override
  void didUpdateWidget(_AppIcon oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.name != oldWidget.name || widget.icon != oldWidget.icon) {
      _icon = widget.icon ?? _AppIcon.load(widget.name, '');
    }
  }

  @override
  Widget build(BuildContext context) {
    final name = widget.name;
    return SizedBox.square(
      dimension: 28,
      child: FutureBuilder<Uint8List?>(
        future: _icon,
        builder: (_, snapshot) => snapshot.hasData
            ? Image.memory(snapshot.data!)
            : Center(
                child: Text(
                  name.isEmpty ? '?' : name.characters.first.toUpperCase(),
                  style: Theme.of(context).textTheme.titleMedium,
                ),
              ),
      ),
    );
  }
}
