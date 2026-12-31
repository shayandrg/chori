import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../models/models.dart';
import '../services/core_client.dart';
import '../services/qr_encoder.dart';
import '../theme/app_theme.dart';

/// Opens a dialog showing a scannable QR code and copy actions for [item].
Future<void> showRouteShareDialog(
  BuildContext context, {
  required ProxyChainItem item,
  required CoreClient client,
  required String mainConfigUri,
  required String dnsServer,
}) {
  final endpoint = item.hop.endpointLabel;
  return showDialog<void>(
    context: context,
    builder: (_) => ShareDialog(
      title: item.label,
      subtitle: item.isCdn
          ? '${item.hop.protocol.toUpperCase()} · $endpoint'
          : item.isFragment
          ? 'Fragment · $endpoint'
          : 'Bridge chain · $endpoint',
      load: () => client.exportRoute(
        item: item,
        mainConfigUri: mainConfigUri,
        direct: item.isCdn || item.isFragment,
        dnsServer: dnsServer,
      ),
    ),
  );
}

/// Shares the proxy that chori opens at [ip] with devices on the same network.
Future<void> showLanShareDialog(
  BuildContext context, {
  required CoreClient client,
  required String ip,
  required int port,
  required bool connected,
}) {
  return showDialog<void>(
    context: context,
    builder: (_) => ShareDialog(
      title: 'Share with LAN devices',
      subtitle: '$ip:$port',
      hint: connected
          ? null
          : 'Connect chori first, then scan with any v2ray client',
      warning:
          'If this IP changes, the config stops working. Set a static IP for '
          'this device in your router.',
      load: () => client.exportRoute(
        item: ProxyChainItem(
          index: 0,
          label: 'LAN',
          hop: ConfigNode(
            id: 'lan',
            protocol: 'socks',
            remark: 'LAN',
            address: ip,
            port: port,
            rawUri: '',
          ),
          hopDelayMs: 0,
          chainDelayMs: 0,
          testedAt: 0,
        ),
        mainConfigUri: '',
        direct: true,
      ),
    ),
  );
}

class ShareDialog extends StatefulWidget {
  const ShareDialog({
    super.key,
    required this.title,
    required this.subtitle,
    required this.load,
    this.hint,
    this.warning,
  });

  final String title;
  final String subtitle;
  final Future<ExportResult> Function() load;

  /// Replaces the line under the QR code.
  final String? hint;

  /// What can break the config later.
  final String? warning;

  @override
  State<ShareDialog> createState() => _ShareDialogState();
}

class _ShareDialogState extends State<ShareDialog> {
  ExportResult? _result;
  QrMatrix? _qr;
  String? _error;
  String _copiedKind = '';
  Timer? _copiedTimer;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  @override
  void dispose() {
    _copiedTimer?.cancel();
    super.dispose();
  }

  Future<void> _load() async {
    try {
      final res = await widget.load();
      if (!mounted) return;
      final String qrPayload =
          res.shareUri.isNotEmpty ? res.shareUri : res.xrayJson;
      QrMatrix? matrix;
      try {
        matrix = QrMatrix.encode(qrPayload);
      } catch (_) {
        matrix = null;
      }
      setState(() {
        _result = res;
        _qr = matrix;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() => _error = e.toString());
    }
  }

  Future<void> _copy(String text, String kind) async {
    await Clipboard.setData(ClipboardData(text: text));
    _copiedTimer?.cancel();
    if (!mounted) return;
    setState(() => _copiedKind = kind);
    _copiedTimer = Timer(const Duration(seconds: 2), () {
      if (mounted) setState(() => _copiedKind = '');
    });
  }

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;
    final res = _result;
    final bool hasUri = res != null && res.shareUri.isNotEmpty;
    final bool isDense = _qr != null && _qr!.size > 77;

    final String hint = widget.hint != null
        ? widget.hint!
        : hasUri
        ? 'Scan with any v2ray client'
        : _qr != null
            ? '2-hop Xray JSON · use Copy JSON for V2Box'
            : 'Config too large for QR — copy JSON to import';

    return Dialog(
      backgroundColor: p.surface,
      insetPadding: const EdgeInsets.symmetric(horizontal: 20, vertical: 24),
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(18),
        side: BorderSide(color: p.border),
      ),
      child: ConstrainedBox(
        constraints: BoxConstraints(maxWidth: isDense ? 360 : 340),
        child: Padding(
          padding: const EdgeInsets.fromLTRB(20, 16, 12, 20),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                children: [
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          widget.title,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: textTheme.titleMedium?.copyWith(
                            color: p.ink,
                            fontWeight: FontWeight.w600,
                          ),
                        ),
                        const SizedBox(height: 2),
                        Text(
                          widget.subtitle,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: choriMono(textTheme.bodySmall)
                              .copyWith(color: p.mutedInk),
                        ),
                      ],
                    ),
                  ),
                  IconButton(
                    tooltip: 'Close',
                    onPressed: () => Navigator.of(context).pop(),
                    iconSize: 20,
                    color: p.subtleInk,
                    icon: const Icon(Icons.close_rounded),
                  ),
                ],
              ),
              const SizedBox(height: 16),
              Flexible(
                child: SingleChildScrollView(
                  padding: const EdgeInsets.only(right: 8),
                  child: _buildBody(context, res, hint),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _buildBody(BuildContext context, ExportResult? res, String hint) {
    final p = ChoriTheme.paletteOf(context);
    final textTheme = Theme.of(context).textTheme;

    if (_error != null) {
      return Padding(
        padding: const EdgeInsets.symmetric(vertical: 28),
        child: Text(
          _error!,
          textAlign: TextAlign.center,
          style: textTheme.bodyMedium?.copyWith(color: p.danger),
        ),
      );
    }

    if (res == null) {
      return const SizedBox(
        height: 240,
        child: Center(child: CircularProgressIndicator(strokeWidth: 2.5)),
      );
    }

    final bool hasUri = res.shareUri.isNotEmpty;
    final double qrBoxSize = (_qr != null && _qr!.size > 77) ? 300 : 240;

    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (_qr != null) ...[
          Center(
            child: Container(
              width: qrBoxSize,
              height: qrBoxSize,
              padding: const EdgeInsets.all(10),
              decoration: BoxDecoration(
                color: Colors.white,
                borderRadius: BorderRadius.circular(14),
                border: Border.all(color: p.border),
              ),
              child: CustomPaint(
                key: const ValueKey('share_qr_canvas'),
                painter: QrMatrixPainter(_qr!),
              ),
            ),
          ),
          const SizedBox(height: 12),
        ],
        Text(
          hint,
          textAlign: TextAlign.center,
          style: textTheme.bodySmall?.copyWith(color: p.mutedInk),
        ),
        if (res.note.isNotEmpty) ...[
          const SizedBox(height: 8),
          Text(
            res.note,
            textAlign: TextAlign.center,
            style: textTheme.bodySmall?.copyWith(color: p.warning),
          ),
        ],
        if (widget.warning case final warning?) ...[
          const SizedBox(height: 12),
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Icon(Icons.warning_amber_rounded, size: 16, color: p.warning),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  warning,
                  style: textTheme.bodySmall?.copyWith(color: p.warning),
                ),
              ),
            ],
          ),
        ],
        const SizedBox(height: 16),
        Row(
          children: [
            Expanded(
              child: FilledButton.icon(
                key: const ValueKey('share_primary_copy'),
                onPressed: () => hasUri
                    ? _copy(res.shareUri, 'uri')
                    : _copy(res.xrayJson, 'json'),
                icon: Icon(
                  (_copiedKind == 'uri' && hasUri) ||
                          (_copiedKind == 'json' && !hasUri)
                      ? Icons.check_rounded
                      : Icons.copy_rounded,
                  size: 16,
                ),
                label: Text(
                  hasUri
                      ? (_copiedKind == 'uri' ? 'Copied' : 'Copy link')
                      : (_copiedKind == 'json' ? 'Copied' : 'Copy JSON'),
                ),
              ),
            ),
            if (hasUri) ...[
              const SizedBox(width: 8),
              OutlinedButton.icon(
                key: const ValueKey('share_secondary_copy'),
                onPressed: () => _copy(res.xrayJson, 'json'),
                icon: Icon(
                  _copiedKind == 'json'
                      ? Icons.check_rounded
                      : Icons.data_object_rounded,
                  size: 16,
                ),
                label: Text(_copiedKind == 'json' ? 'Copied' : 'JSON'),
              ),
            ],
          ],
        ),
      ],
    );
  }
}

class QrMatrixPainter extends CustomPainter {
  const QrMatrixPainter(this.matrix, {this.quietZone = 3});

  final QrMatrix matrix;
  final int quietZone;

  @override
  void paint(Canvas canvas, Size size) {
    final totalModules = matrix.size + quietZone * 2;
    final moduleSize = size.shortestSide / totalModules;
    final dx = (size.width - totalModules * moduleSize) / 2;
    final dy = (size.height - totalModules * moduleSize) / 2;

    final bgPaint = Paint()..color = Colors.white;
    canvas.drawRect(Offset.zero & size, bgPaint);

    final fgPaint = Paint()
      ..color = Colors.black
      ..isAntiAlias = false;

    final double overlap = moduleSize * 0.04;
    for (int r = 0; r < matrix.size; r++) {
      for (int c = 0; c < matrix.size; c++) {
        if (!matrix.isDark(r, c)) continue;
        final left = dx + (c + quietZone) * moduleSize;
        final top = dy + (r + quietZone) * moduleSize;
        canvas.drawRect(
          Rect.fromLTWH(left, top, moduleSize + overlap, moduleSize + overlap),
          fgPaint,
        );
      }
    }
  }

  @override
  bool shouldRepaint(covariant QrMatrixPainter oldDelegate) =>
      oldDelegate.matrix != matrix || oldDelegate.quietZone != quietZone;
}
