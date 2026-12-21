import 'package:flutter/material.dart';

import '../models/models.dart';
import '../theme/app_theme.dart';

class TorCircuitDialog extends StatefulWidget {
  const TorCircuitDialog({
    super.key,
    required this.snapshot,
    required this.destination,
    this.load,
  });

  final List<TorCircuit> snapshot;
  final String destination;
  final Future<List<TorCircuit>> Function()? load;

  @override
  State<TorCircuitDialog> createState() => _TorCircuitDialogState();
}

class _TorCircuitDialogState extends State<TorCircuitDialog> {
  late List<TorCircuit> paths = widget.snapshot;
  int index = 0;
  bool loading = false;
  bool live = false;

  @override
  void initState() {
    super.initState();
    if (widget.load != null) _refresh();
  }

  Future<void> _refresh() async {
    setState(() => loading = true);
    var current = const <TorCircuit>[];
    try {
      current = await widget.load!();
    } catch (_) {
      // The core may be switching routes. Keep the labelled scan snapshot.
    }
    if (!mounted) return;
    setState(() {
      live = current.isNotEmpty;
      paths = live ? current : widget.snapshot;
      index = 0;
      loading = false;
    });
  }

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final text = Theme.of(context).textTheme;
    final path = paths.isEmpty ? null : paths[index];
    final source = loading
        ? 'Checking circuits...'
        : !live
        ? 'At scan time'
        : path!.attached
        ? 'In use'
        : path.linked
        ? 'Linked path'
        : 'Built';

    Widget node(
      String title, {
      TorRelay? relay,
      IconData? icon,
      bool last = false,
    }) {
      final height = relay == null ? 42.0 : 62.0;
      return Row(
        children: [
          SizedBox(
            width: 32,
            height: height,
            child: Column(
              children: [
                Expanded(
                  child: VerticalDivider(
                    width: 1,
                    color: title == 'You' ? Colors.transparent : p.border,
                  ),
                ),
                Icon(
                  icon ?? Icons.circle_outlined,
                  size: icon == null ? 12 : 18,
                  color: p.accent,
                ),
                Expanded(
                  child: VerticalDivider(
                    width: 1,
                    color: last ? Colors.transparent : p.border,
                  ),
                ),
              ],
            ),
          ),
          const SizedBox(width: 10),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  title,
                  style: text.bodyMedium?.copyWith(
                    color: p.ink,
                    fontWeight: FontWeight.w600,
                  ),
                ),
                if (relay != null)
                  SelectableText(
                    relay.ip,
                    style: choriMono(text.bodySmall)
                        .copyWith(color: p.subtleInk),
                  ),
              ],
            ),
          ),
          if (relay != null && relay.country.isNotEmpty) ...[
            Text(
              relay.flag,
              style: const TextStyle(
                fontFamily: 'TorCountryFlags',
                fontSize: 18,
              ),
            ),
            const SizedBox(width: 6),
            Text(
              relay.country,
              style: choriMono(text.bodySmall).copyWith(color: p.subtleInk),
            ),
          ],
        ],
      );
    }

    return Dialog(
      backgroundColor: p.surface,
      insetPadding: const EdgeInsets.symmetric(horizontal: 20, vertical: 24),
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(18),
        side: BorderSide(color: p.border),
      ),
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 340),
        child: SingleChildScrollView(
          padding: const EdgeInsets.fromLTRB(18, 12, 14, 18),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Row(
                children: [
                  Expanded(
                    child: Text(
                      'Tor circuit',
                      style: text.titleMedium?.copyWith(color: p.ink),
                    ),
                  ),
                  if (widget.load != null)
                    IconButton(
                      tooltip: 'Refresh',
                      onPressed: loading ? null : _refresh,
                      icon: const Icon(Icons.refresh_rounded, size: 20),
                    ),
                  IconButton(
                    tooltip: 'Close',
                    onPressed: () => Navigator.pop(context),
                    icon: const Icon(Icons.close_rounded, size: 20),
                  ),
                ],
              ),
              if (path != null) ...[
                Row(
                  children: [
                    Expanded(
                      child: Text(
                        source,
                        style: text.bodySmall?.copyWith(
                          color: live && path.attached
                              ? p.success
                              : p.subtleInk,
                        ),
                      ),
                    ),
                    if (paths.length > 1) ...[
                      IconButton(
                        tooltip: 'Previous path',
                        onPressed: () =>
                            setState(() => index = (index - 1) % paths.length),
                        icon: const Icon(Icons.chevron_left_rounded),
                      ),
                      Text(
                        '${index + 1} / ${paths.length}',
                        style: choriMono(text.bodySmall),
                      ),
                      IconButton(
                        tooltip: 'Next path',
                        onPressed: () =>
                            setState(() => index = (index + 1) % paths.length),
                        icon: const Icon(Icons.chevron_right_rounded),
                      ),
                    ],
                  ],
                ),
                const SizedBox(height: 8),
                node('You', icon: Icons.computer_rounded),
                for (final (i, relay) in path.relays.indexed)
                  node(
                    i == 0
                        ? 'Guard'
                        : i == path.relays.length - 1
                        ? 'Exit relay'
                        : 'Middle relay',
                    relay: relay,
                  ),
                node(widget.destination, icon: Icons.dns_outlined, last: true),
              ] else if (loading)
                const LinearProgressIndicator()
              else
                const Text(
                  'No circuit data for this scan. Rescan Tor to get a new path.',
                ),
            ],
          ),
        ),
      ),
    );
  }
}
