import 'package:flutter/material.dart';

import '../models/models.dart';
import '../theme/app_theme.dart';

/// The relays of one Tor circuit: the one in use, or the last one that was.
class TorCircuitDialog extends StatefulWidget {
  const TorCircuitDialog({
    super.key,
    required this.snapshot,
    required this.destination,
    this.load,
  });

  final TorCircuit? snapshot;
  final String destination;

  /// Asks for the circuits of a running Tor, the one in use first.
  final Future<List<TorCircuit>> Function()? load;

  @override
  State<TorCircuitDialog> createState() => _TorCircuitDialogState();
}

class _TorCircuitDialogState extends State<TorCircuitDialog> {
  late TorCircuit? path = widget.snapshot;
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
      // The core may be switching routes. Keep the last known circuit.
    }
    if (!mounted) return;
    setState(() {
      live = current.isNotEmpty;
      path = current.firstOrNull ?? widget.snapshot;
      loading = false;
    });
  }

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final text = Theme.of(context).textTheme;
    final relays = path?.relays;
    final source = loading
        ? 'Checking circuit...'
        : live
        ? 'In use'
        : 'Last used';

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
              if (relays != null) ...[
                Align(
                  alignment: AlignmentDirectional.centerStart,
                  child: Text(
                    source,
                    style: text.bodySmall?.copyWith(
                      color: live && !loading ? p.success : p.subtleInk,
                    ),
                  ),
                ),
                const SizedBox(height: 8),
                node('You', icon: Icons.computer_rounded),
                for (final (i, relay) in relays.indexed)
                  node(
                    i == 0
                        ? 'Guard'
                        : i == relays.length - 1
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
