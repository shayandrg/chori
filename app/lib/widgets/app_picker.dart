import 'dart:io';
import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../models/models.dart';
import '../theme/app_theme.dart';

class ProcessPickerDialog extends StatefulWidget {
  const ProcessPickerDialog({super.key, required this.onFetchProcesses});

  final Future<List<RunningProcess>> Function() onFetchProcesses;

  @override
  State<ProcessPickerDialog> createState() => _ProcessPickerDialogState();
}

class _ProcessPickerDialogState extends State<ProcessPickerDialog> {
  final TextEditingController _searchCtrl = TextEditingController();
  final Set<String> _selected = {};

  void _addTyped() {
    final name = _searchCtrl.text.trim();
    if (name.isEmpty) return;
    Navigator.of(context).pop({..._selected, name}.toList());
  }

  List<RunningProcess> _all = const [];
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

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final size = MediaQuery.sizeOf(context);
    final q = _searchCtrl.text.trim().toLowerCase();
    final filtered = q.isEmpty
        ? _all
        : _all
              .where(
                (item) =>
                    item.name.toLowerCase().contains(q) ||
                    item.label.toLowerCase().contains(q) ||
                    item.exePath.toLowerCase().contains(q),
              )
              .toList();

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
          maxWidth: 480,
          maxHeight: math.min(560.0, size.height * 0.86),
        ),
        child: Padding(
          padding: const EdgeInsets.all(16),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                children: [
                  Expanded(
                    child: Text(
                      Platform.isAndroid
                          ? 'Select apps'
                          : 'Select Running App(s)',
                      style: Theme.of(context).textTheme.titleMedium
                          ?.copyWith(fontWeight: FontWeight.w600),
                    ),
                  ),
                  IconButton(
                    tooltip: 'Refresh',
                    onPressed: _load,
                    icon: const Icon(Icons.refresh_rounded, size: 18),
                  ),
                ],
              ),
              const SizedBox(height: 8),
              TextField(
                controller: _searchCtrl,
                decoration: InputDecoration(
                  prefixIcon: const Icon(Icons.search_rounded, size: 18),
                  hintText: Platform.isAndroid
                      ? 'Search or enter a package name'
                      : 'Search or enter an executable name',
                  suffixIcon: q.isEmpty
                      ? null
                      : IconButton(
                          tooltip: 'Add typed name',
                          icon: const Icon(Icons.add),
                          onPressed: _addTyped,
                        ),
                ),
                onSubmitted: (_) => _addTyped(),
                onChanged: (_) => setState(() {}),
              ),
              const SizedBox(height: 10),
              Expanded(
                child: _loading
                    ? const Center(child: CircularProgressIndicator())
                    : _error.isNotEmpty
                    ? Center(
                        child: Text(_error, style: TextStyle(color: p.danger)),
                      )
                    : ListView.builder(
                        itemCount: filtered.length,
                        itemBuilder: (ctx, i) {
                          final proc = filtered[i];
                          final checked = _selected.contains(proc.name);
                          return CheckboxListTile(
                            secondary: _AppIcon(proc.name, path: proc.exePath),
                            dense: true,
                            value: checked,
                            title: Text(
                              proc.label.isEmpty ? proc.name : proc.label,
                              style: choriMono(
                                Theme.of(ctx).textTheme.bodyMedium,
                              ),
                            ),
                            subtitle:
                                proc.exePath.isNotEmpty || proc.label.isNotEmpty
                                ? Text(
                                    proc.label.isEmpty
                                        ? proc.exePath
                                        : proc.name,
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    style: Theme.of(ctx).textTheme.bodySmall
                                        ?.copyWith(color: p.subtleInk),
                                  )
                                : null,
                            onChanged: (v) {
                              setState(() {
                                if (v == true) {
                                  _selected.add(proc.name);
                                } else {
                                  _selected.remove(proc.name);
                                }
                              });
                            },
                          );
                        },
                      ),
              ),
              const SizedBox(height: 12),
              Row(
                mainAxisAlignment: MainAxisAlignment.end,
                children: [
                  TextButton(
                    onPressed: () => Navigator.of(context).pop(),
                    child: const Text('Cancel'),
                  ),
                  const SizedBox(width: 8),
                  ElevatedButton(
                    onPressed: _selected.isEmpty
                        ? (q.isEmpty ? null : _addTyped)
                        : () => Navigator.of(context).pop(_selected.toList()),
                    child: Text(
                      _selected.isEmpty
                          ? (q.isEmpty ? 'Add Selected' : 'Add name')
                          : 'Add (${_selected.length})',
                    ),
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

class SelectedAppsBox extends StatelessWidget {
  const SelectedAppsBox({
    super.key,
    required this.apps,
    required this.onChanged,
    required this.onFetchProcesses,
    this.inTable = false,
  });

  final List<String> apps;
  final ValueChanged<List<String>>? onChanged;
  final Future<List<RunningProcess>> Function() onFetchProcesses;
  final bool inTable;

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
        builder: (ctx) => AlertDialog(
          title: const Text('Remove app?'),
          content: Text('Remove $name from Selected apps?'),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx),
              child: const Text('Cancel'),
            ),
            TextButton(
              onPressed: () => Navigator.pop(ctx, true),
              child: const Text('Remove'),
            ),
          ],
        ),
      );
      if (!context.mounted || confirmed != true) return;
    }
    onChanged?.call([...apps]..remove(name));
  }

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    return Material(
      color: p.ink.withValues(alpha: .045),
      borderRadius: BorderRadius.circular(14),
      child: InkWell(
        borderRadius: BorderRadius.circular(14),
        onTap: () => _add(context),
        child: Padding(
          padding: const EdgeInsets.all(10),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                inTable ? 'Selected apps · Proxy' : 'Apps using the VPN',
                style: Theme.of(context).textTheme.labelLarge,
              ),
              const SizedBox(height: 6),
              ConstrainedBox(
                constraints: BoxConstraints(maxHeight: inTable ? 208 : 100),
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
                          onAdd: () => _add(context),
                          onRemove: () => _remove(context, name),
                        ),
                      IconButton.outlined(
                        tooltip: 'Add apps',
                        constraints: const BoxConstraints.tightFor(
                          width: 46,
                          height: 46,
                        ),
                        style: IconButton.styleFrom(
                          shape: RoundedRectangleBorder(
                            borderRadius: BorderRadius.circular(12),
                          ),
                        ),
                        onPressed: () => _add(context),
                        icon: const Icon(Icons.add_rounded),
                      ),
                    ],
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

class _AppTile extends StatefulWidget {
  const _AppTile({
    super.key,
    required this.name,
    required this.onAdd,
    required this.onRemove,
  });
  final String name;
  final VoidCallback onAdd;
  final VoidCallback onRemove;

  @override
  State<_AppTile> createState() => _AppTileState();
}

class _AppTileState extends State<_AppTile> {
  bool hover = false;

  @override
  Widget build(BuildContext context) {
    final mobile = Platform.isAndroid || Platform.isIOS;
    return Tooltip(
      message: widget.name,
      child: Material(
        color: ChoriTheme.paletteOf(context).surface,
        borderRadius: BorderRadius.circular(12),
        child: InkWell(
          onHover: (v) => setState(() => hover = v),
          onTap: mobile ? widget.onRemove : widget.onAdd,
          borderRadius: BorderRadius.circular(12),
          child: SizedBox.square(
            dimension: 46,
            child: Stack(
              alignment: Alignment.center,
              children: [
                _AppIcon(widget.name),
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
      ),
    );
  }
}

class _AppIcon extends StatefulWidget {
  const _AppIcon(this.name, {this.path = ''});
  final String name;
  final String path;

  @override
  State<_AppIcon> createState() => _AppIconState();
}

class _AppIconState extends State<_AppIcon> {
  static final _cache = <String, Uint8List>{};
  late Future<Uint8List?> _icon = _load();

  @override
  void didUpdateWidget(_AppIcon oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.name != oldWidget.name || widget.path != oldWidget.path) {
      _icon = _load();
    }
  }

  Future<Uint8List?> _load() async {
    final name = widget.name;
    // The core returns slash-separated paths. Windows shell APIs need backslashes.
    final key = Platform.isWindows
        ? (widget.path.isEmpty ? name : widget.path).replaceAll('/', '\\')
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
