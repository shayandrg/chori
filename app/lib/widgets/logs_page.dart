import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../theme/app_theme.dart';
import 'glass.dart';

/// The log of chori, as it happens.
class LogsPage extends StatefulWidget {
  const LogsPage({
    super.key,
    required this.load,
    required this.onBack,
    this.isVisible = true,
  });

  /// Returns the lines since the last call.
  final Future<List<String>> Function() load;
  final VoidCallback onBack;
  final bool isVisible;

  @override
  State<LogsPage> createState() => _LogsPageState();
}

class _LogsPageState extends State<LogsPage> {
  static const _maxLines = 5000;
  static final _problem = RegExp(r'\b(FAILED|ERROR|Error|DROP)\b');

  final _scroll = ScrollController();
  final _lines = <String>[];
  Timer? _timer;
  bool _loading = false;
  bool _loaded = false;
  bool _failed = false;
  bool _follow = true;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
    _timer = Timer.periodic(const Duration(seconds: 1), (_) => _load());
  }

  @override
  void dispose() {
    _timer?.cancel();
    _scroll.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    if (_loading || !widget.isVisible) return;
    _loading = true;
    try {
      final fresh = await widget.load();
      if (!mounted || (_loaded && !_failed && fresh.isEmpty)) return;
      setState(() {
        _loaded = true;
        _failed = false;
        _lines.addAll(fresh);
        // Cutting the start while someone reads would move their text.
        if (_follow && _lines.length > _maxLines) {
          _lines.removeRange(0, _lines.length - _maxLines);
        }
      });
      if (_follow) _toNewest();
    } catch (_) {
      if (mounted && !_failed) setState(() => _failed = true);
    } finally {
      _loading = false;
    }
  }

  void _toNewest() {
    if (_scroll.hasClients) _scroll.jumpTo(0);
  }

  void _resume() {
    setState(() => _follow = true);
    _toNewest();
  }

  bool _onScroll(ScrollNotification note) {
    final atNewest = note.metrics.pixels <= 24;
    if (atNewest != _follow) setState(() => _follow = atNewest);
    return false;
  }

  /// Lets a keyboard or TV remote scroll. At either end the arrow moves on.
  KeyEventResult _onKey(FocusNode node, KeyEvent event) {
    if (event is KeyUpEvent || !_scroll.hasClients) {
      return KeyEventResult.ignored;
    }
    final step = switch (event.logicalKey) {
      LogicalKeyboardKey.arrowUp => 80.0,
      LogicalKeyboardKey.arrowDown => -80.0,
      LogicalKeyboardKey.pageUp => 400.0,
      LogicalKeyboardKey.pageDown => -400.0,
      _ => 0.0,
    };
    final at = _scroll.position;
    final to = (at.pixels + step).clamp(0.0, at.maxScrollExtent);
    if (step == 0 || to == at.pixels) return KeyEventResult.ignored;
    at.jumpTo(to);
    return KeyEventResult.handled;
  }

  Future<void> _copy() async {
    await Clipboard.setData(ClipboardData(text: _lines.join('\n')));
    if (!mounted) return;
    ScaffoldMessenger.of(
      context,
    ).showSnackBar(const SnackBar(content: Text('Logs copied')));
  }

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;
    return SafeArea(
      top: false,
      child: LayoutBuilder(
        builder: (context, constraints) {
          final inset = choriContentSideInset(constraints.maxWidth);
          return Padding(
            padding: EdgeInsets.fromLTRB(inset, 8, inset, 12),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Glass(
                  radius: 22,
                  child: Padding(
                    padding: const EdgeInsets.fromLTRB(8, 12, 8, 12),
                    child: Row(
                      children: [
                        IconButton(
                          key: const ValueKey('logs_back_button'),
                          tooltip: 'Back to Settings',
                          onPressed: widget.onBack,
                          icon: const Icon(Icons.arrow_back_rounded),
                        ),
                        const SizedBox(width: 4),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text(
                                'Logs',
                                style: textTheme.headlineSmall?.copyWith(
                                  fontSize: 24,
                                  fontWeight: FontWeight.w500,
                                  color: p.ink,
                                ),
                              ),
                              const SizedBox(height: 4),
                              Text(
                                _failed
                                    ? 'Not available, trying again'
                                    : _follow
                                    ? 'Live'
                                    : 'Paused while you scroll',
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: textTheme.bodySmall?.copyWith(
                                  color: glassSecondaryInk(context),
                                ),
                              ),
                            ],
                          ),
                        ),
                        if (!_follow)
                          TextButton(
                            key: const ValueKey('logs_newest_button'),
                            onPressed: _resume,
                            child: const Text('Newest'),
                          ),
                        IconButton(
                          key: const ValueKey('logs_copy_button'),
                          tooltip: 'Copy all',
                          onPressed: _lines.isEmpty ? null : _copy,
                          icon: const Icon(Icons.copy_rounded, size: 20),
                        ),
                      ],
                    ),
                  ),
                ),
                const SizedBox(height: 12),
                Expanded(
                  child: Glass(
                    radius: 20,
                    shadow: false,
                    child: _lines.isEmpty
                        ? Center(
                            child: Text(
                              _failed
                                  ? 'Logs show here once chori has started'
                                  : _loaded
                                  ? 'Nothing logged yet'
                                  : 'Loading logs',
                              style: textTheme.bodyMedium?.copyWith(
                                color: p.mutedInk,
                              ),
                            ),
                          )
                        : _list(p, textTheme),
                  ),
                ),
              ],
            ),
          );
        },
      ),
    );
  }

  Widget _list(ChoriPalette p, TextTheme textTheme) {
    final style = choriMono(
      textTheme.bodySmall,
    ).copyWith(fontSize: 12, height: 1.5);
    return Focus(
      onKeyEvent: _onKey,
      child: NotificationListener<ScrollNotification>(
        onNotification: _onScroll,
        child: SelectionArea(
          child: ListView.builder(
            key: const ValueKey('logs_list'),
            controller: _scroll,
            reverse: true,
            padding: const EdgeInsets.all(16),
            itemCount: _lines.length,
            itemBuilder: (context, i) {
              final line = _lines[_lines.length - 1 - i];
              return Text(
                // The date is in what gets copied and sent.
                line.length > 11 ? line.substring(11) : line,
                style: style.copyWith(
                  color: _problem.hasMatch(line) ? p.danger : p.mutedInk,
                ),
              );
            },
          ),
        ),
      ),
    );
  }
}
