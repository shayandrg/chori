import 'dart:async';

import 'package:flutter/material.dart';

import '../services/core_client.dart';
import '../theme/app_theme.dart';
import 'glass.dart';

/// Says that Windows Firewall blocks chori, shows the Windows popup again on
/// request, and closes by itself once chori is allowed.
Future<void> showFirewallDialog(
  BuildContext context, {
  required FirewallState state,
  required Future<FirewallState> Function() load,
  required Future<FirewallState> Function() ask,
  required Future<FirewallState> Function() allowOutgoing,
}) => showDialog<void>(
  context: context,
  barrierColor: Colors.black.withValues(alpha: 0.45),
  builder: (_) => _FirewallDialog(
    state: state,
    load: load,
    ask: ask,
    allowOutgoing: allowOutgoing,
  ),
);

class _FirewallDialog extends StatefulWidget {
  const _FirewallDialog({
    required this.state,
    required this.load,
    required this.ask,
    required this.allowOutgoing,
  });

  final FirewallState state;
  final Future<FirewallState> Function() load;
  final Future<FirewallState> Function() ask;
  final Future<FirewallState> Function() allowOutgoing;

  @override
  State<_FirewallDialog> createState() => _FirewallDialogState();
}

class _FirewallDialogState extends State<_FirewallDialog> {
  late FirewallState _state = widget.state;
  late final Timer _poll;
  bool _busy = false;
  bool _failed = false;

  @override
  void initState() {
    super.initState();
    _poll = Timer.periodic(const Duration(seconds: 1), (_) async {
      if (_busy) return;
      try {
        final state = await widget.load();
        if (!_busy) _update(state);
      } catch (_) {
        // The next tick tries again.
      }
    });
  }

  @override
  void dispose() {
    _poll.cancel();
    super.dispose();
  }

  void _update(FirewallState state) {
    if (!mounted) return;
    if (state.blocked) {
      setState(() => _state = state);
      return;
    }
    _poll.cancel();
    final route = ModalRoute.of(context);
    if (route != null && route.isActive) {
      Navigator.of(context).removeRoute(route);
    }
  }

  Future<void> _fix() async {
    setState(() {
      _busy = true;
      _failed = false;
    });
    try {
      final state = _state.outgoing
          ? await widget.allowOutgoing()
          : await widget.ask();
      _busy = false;
      _update(state);
    } catch (_) {
      _busy = false;
      if (mounted) setState(() => _failed = true);
    }
  }

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;
    final secondary = textTheme.bodyMedium?.copyWith(
      color: glassSecondaryInk(context),
    );
    return Dialog(
      backgroundColor: Colors.transparent,
      surfaceTintColor: Colors.transparent,
      shadowColor: Colors.transparent,
      elevation: 0,
      insetPadding: const EdgeInsets.all(24),
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 360),
        child: Glass(
          radius: 22,
          padding: const EdgeInsets.all(20),
          child: Material(
            type: MaterialType.transparency,
            child: SingleChildScrollView(
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Text(
                    'Windows Firewall blocks chori',
                    style: textTheme.titleMedium?.copyWith(
                      fontWeight: FontWeight.w600,
                      color: p.ink,
                    ),
                  ),
                  const SizedBox(height: 8),
                  Text(
                    _state.outgoing
                        ? 'A firewall rule keeps chori off the internet. The VPN can\'t connect until you allow it.'
                        : 'Other devices can\'t use the connection you share yet. Choose Allow in the Windows popup.',
                    style: secondary,
                  ),
                  if (_failed) ...[
                    const SizedBox(height: 12),
                    Text(
                      'Couldn\'t change the rule. Open Windows Security, go to Firewall & network protection, then "Allow an app through firewall", and tick chori-core.',
                      style: textTheme.bodyMedium?.copyWith(color: p.danger),
                    ),
                  ],
                  const SizedBox(height: 20),
                  Row(
                    children: [
                      Expanded(
                        child: OutlinedButton(
                          style: glassButtonStyle(context).copyWith(
                            foregroundColor: WidgetStatePropertyAll(p.ink),
                          ),
                          onPressed: () => Navigator.pop(context),
                          child: const Text('Not now'),
                        ),
                      ),
                      const SizedBox(width: 10),
                      Expanded(
                        child: ElevatedButton(
                          style: ElevatedButton.styleFrom(
                            backgroundColor: p.accent,
                            foregroundColor: p.onAccent,
                            elevation: 0,
                            shadowColor: Colors.transparent,
                            shape: RoundedRectangleBorder(
                              borderRadius: BorderRadius.circular(14),
                            ),
                          ),
                          onPressed: _busy ? null : _fix,
                          child: Text(
                            _state.outgoing ? 'Allow' : 'Show popup again',
                            textAlign: TextAlign.center,
                          ),
                        ),
                      ),
                    ],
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
