import 'dart:math' as math;
import 'dart:ui' as ui;

import 'package:flutter/material.dart';

import '../models/models.dart';
import 'slow_ticker.dart';

/// Glyphs in `assets/RouteIcons.ttf`.
abstract final class RouteIcons {
  static const tor = IconData(0xE001, fontFamily: 'RouteIcons');
  static const psiphon = IconData(0xE002, fontFamily: 'RouteIcons');
  static const cloudflare = IconData(0xE003, fontFamily: 'RouteIcons');
  static const fragment = IconData(0xE004, fontFamily: 'RouteIcons');
  static const bridge = IconData(0xE005, fontFamily: 'RouteIcons');
}

extension RouteModeIcon on RouteMode {
  /// Every place that shows a method uses this icon.
  IconData get icon => switch (this) {
    RouteMode.auto => Icons.speed_rounded,
    RouteMode.cdn => Icons.cloud_outlined,
    RouteMode.fragment => RouteIcons.fragment,
    RouteMode.bridge => RouteIcons.bridge,
    RouteMode.warp => RouteIcons.cloudflare,
    RouteMode.psiphon => RouteIcons.psiphon,
    RouteMode.vpnGate => Icons.vpn_lock_rounded,
    RouteMode.tor => RouteIcons.tor,
  };
}

/// Cloudflare's logo in its own colors, Iconify `devicon:cloudflare` without the
/// empty space around it. Shows its name on hover, as a flag does.
class CloudflareLogo extends StatelessWidget {
  const CloudflareLogo({super.key, required this.width});

  final double width;

  @override
  Widget build(BuildContext context) => Tooltip(
    message: 'Cloudflare',
    waitDuration: const Duration(milliseconds: 250),
    excludeFromSemantics: true,
    child: Semantics(
      label: 'Cloudflare',
      image: true,
      child: CustomPaint(
        size: Size(width, width * _CloudflarePainter.heightPerWidth),
        painter: const _CloudflarePainter(),
      ),
    ),
  );
}

class _CloudflarePainter extends CustomPainter {
  const _CloudflarePainter();

  static const bounds = Rect.fromLTRB(2, 35.9, 126, 92.1);
  static const heightPerWidth = (92.1 - 35.9) / (126 - 2);

  @override
  void paint(Canvas canvas, Size size) {
    canvas.save();
    canvas.scale(size.width / bounds.width);
    canvas.translate(-bounds.left, -bounds.top);

    final gap = Path()
      ..moveTo(115.679, 69.288)
      ..relativeLineTo(-15.591, -8.94)
      ..relativeLineTo(-2.689, -1.163)
      ..relativeLineTo(-63.781, 0.436)
      ..relativeLineTo(0, 32.381)
      ..relativeLineTo(82.061, 0)
      ..close();
    canvas.drawPath(gap, Paint()..color = const Color(0xFFFFFFFF));

    final cloud = Path()
      ..moveTo(87.295, 89.022)
      ..relativeCubicTo(0.763, -2.617, 0.472, -5.015, -0.8, -6.796)
      ..relativeCubicTo(-1.163, -1.635, -3.125, -2.58, -5.488, -2.689)
      ..relativeLineTo(-44.737, -0.581)
      ..relativeCubicTo(-0.291, 0, -0.545, -0.145, -0.691, -0.363)
      ..relativeCubicTo(-0.146, -0.218, -0.182, -0.509, -0.109, -0.8)
      ..relativeCubicTo(0.145, -0.436, 0.581, -0.763, 1.054, -0.8)
      ..relativeLineTo(45.137, -0.581)
      ..relativeCubicTo(5.342, -0.254, 11.157, -4.579, 13.192, -9.885)
      ..relativeLineTo(2.58, -6.723)
      ..relativeCubicTo(0.109, -0.291, 0.145, -0.581, 0.073, -0.872)
      ..relativeCubicTo(-2.906, -13.158, -14.644, -22.97, -28.672, -22.97)
      ..relativeCubicTo(-12.938, 0, -23.913, 8.359, -27.838, 19.952)
      ..relativeArcToPoint(
        const Offset(-9.267, -2.58),
        radius: const Radius.circular(13.35),
        clockwise: false,
      )
      ..relativeCubicTo(-6.215, 0.618, -11.193, 5.597, -11.811, 11.811)
      ..relativeCubicTo(-0.145, 1.599, -0.036, 3.162, 0.327, 4.615)
      ..cubicTo(10.104, 70.051, 2, 78.337, 2, 88.549)
      ..relativeCubicTo(0, 0.909, 0.073, 1.817, 0.182, 2.726)
      ..relativeArcToPoint(
        const Offset(0.872, 0.763),
        radius: const Radius.circular(0.895),
        clockwise: false,
      )
      ..relativeLineTo(82.57, 0)
      ..relativeCubicTo(0.472, 0, 0.909, -0.327, 1.054, -0.8)
      ..close();
    canvas.drawPath(cloud, Paint()..color = const Color(0xFFF38020));

    final smallCloud = Path()
      ..moveTo(101.542, 60.275)
      ..relativeCubicTo(-0.4, 0, -0.836, 0, -1.236, 0.036)
      ..relativeCubicTo(-0.291, 0, -0.545, 0.218, -0.654, 0.509)
      ..relativeLineTo(-1.744, 6.069)
      ..relativeCubicTo(-0.763, 2.617, -0.472, 5.015, 0.8, 6.796)
      ..relativeCubicTo(1.163, 1.635, 3.125, 2.58, 5.488, 2.689)
      ..relativeLineTo(9.522, 0.581)
      ..relativeCubicTo(0.291, 0, 0.545, 0.145, 0.691, 0.363)
      ..relativeCubicTo(0.146, 0.218, 0.182, 0.545, 0.109, 0.8)
      ..relativeCubicTo(-0.145, 0.436, -0.581, 0.763, -1.054, 0.8)
      ..relativeLineTo(-9.924, 0.582)
      ..relativeCubicTo(-5.379, 0.254, -11.157, 4.579, -13.192, 9.885)
      ..relativeLineTo(-0.727, 1.853)
      ..relativeCubicTo(-0.145, 0.363, 0.109, 0.727, 0.509, 0.727)
      ..relativeLineTo(34.089, 0)
      ..relativeCubicTo(0.4, 0, 0.763, -0.254, 0.872, -0.654)
      ..relativeCubicTo(0.581, -2.108, 0.909, -4.325, 0.909, -6.614)
      ..relativeCubicTo(0, -13.447, -10.975, -24.422, -24.458, -24.422)
      ..close();
    canvas.drawPath(smallCloud, Paint()..color = const Color(0xFFFAAE40));
    canvas.restore();
  }

  @override
  bool shouldRepaint(_CloudflarePainter oldDelegate) => false;
}

/// Vector icon matching Iconify `uix-sharp:auto-route`.
class AutoRouteIcon extends StatelessWidget {
  const AutoRouteIcon({super.key, required this.size, required this.color});

  final double size;
  final Color color;

  @override
  Widget build(BuildContext context) {
    return SizedBox(
      width: size,
      height: size,
      child: CustomPaint(painter: _AutoRoutePainter(color: color)),
    );
  }
}

class _AutoRoutePainter extends CustomPainter {
  const _AutoRoutePainter({required this.color});

  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    canvas.save();
    canvas.scale(size.width / 24.0, size.height / 24.0);
    // Center the asymmetric arrow/circle bounds (x: 1.75..21.56) in the 24x24 box.
    canvas.translate(0.35, 0.0);

    final paint = Paint()
      ..color = color
      ..style = PaintingStyle.stroke
      ..strokeWidth = 1.5
      ..strokeCap = StrokeCap.square
      ..strokeJoin = StrokeJoin.miter
      ..strokeMiterLimit = 3.5
      ..isAntiAlias = true;

    canvas.drawCircle(const Offset(4.5, 12.0), 2.0, paint);

    final path = Path()
      // Main stem and upper branch
      ..moveTo(6.5, 12.0)
      ..lineTo(10.0, 12.0)
      ..cubicTo(12.5, 12.0, 13.5, 6.5, 16.0, 6.5)
      ..lineTo(20.5, 6.5)
      // Lower branch
      ..moveTo(10.0, 12.0)
      ..cubicTo(12.5, 12.0, 13.5, 17.5, 16.0, 17.5)
      ..lineTo(20.5, 17.5)
      // Upper arrowhead
      ..moveTo(18.0, 4.0)
      ..lineTo(20.5, 6.5)
      ..lineTo(18.0, 9.0)
      // Lower arrowhead
      ..moveTo(18.0, 15.0)
      ..lineTo(20.5, 17.5)
      ..lineTo(18.0, 20.0);

    canvas.drawPath(path, paint);
    canvas.restore();
  }

  @override
  bool shouldRepaint(covariant _AutoRoutePainter oldDelegate) {
    return oldDelegate.color != color;
  }
}

/// Animated radar scanning vector icon matching the radar sweep SVG.
class ScanningRadarIcon extends StatefulWidget {
  const ScanningRadarIcon({
    super.key,
    required this.size,
    required this.color,
    this.animate = true,
  });

  final double size;
  final Color color;
  final bool animate;

  @override
  State<ScanningRadarIcon> createState() => _ScanningRadarIconState();
}

class _ScanningRadarIconState extends State<ScanningRadarIcon>
    with SlowTickerProviderStateMixin {
  late final AnimationController _controller = AnimationController(
    vsync: this,
    duration: const Duration(seconds: 2),
  );

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _syncAnimation();
  }

  @override
  void didUpdateWidget(ScanningRadarIcon oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.animate != widget.animate) {
      _syncAnimation();
    }
  }

  void _syncAnimation() {
    final bool still = MediaQuery.disableAnimationsOf(context);
    if (widget.animate && !still) {
      if (!_controller.isAnimating) {
        _controller.repeat();
      }
    } else {
      if (_controller.isAnimating) {
        _controller.stop();
      }
      _controller.value = 0.35;
    }
  }

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return RepaintBoundary(
      child: SizedBox(
        width: widget.size,
        height: widget.size,
        child: CustomPaint(
          painter: _ScanningRadarPainter(
            animation: _controller,
            color: widget.color,
          ),
        ),
      ),
    );
  }
}

class _BlipSpec {
  const _BlipSpec({
    required this.offset,
    required this.appearStart,
    required this.appearEnd,
    required this.fadeStart,
    required this.fadeEnd,
  });

  final Offset offset;
  final double appearStart;
  final double appearEnd;
  final double fadeStart;
  final double fadeEnd;

  double scaleAt(double t) {
    if (t < appearStart || t >= fadeEnd) return 0.0;
    if (t < appearEnd) {
      return ((t - appearStart) / (appearEnd - appearStart)).clamp(0.0, 1.0);
    }
    if (t < fadeStart) return 1.0;
    return (1.0 - (t - fadeStart) / (fadeEnd - fadeStart)).clamp(0.0, 1.0);
  }
}

class _ScanningRadarPainter extends CustomPainter {
  _ScanningRadarPainter({required this.animation, required this.color})
    : super(repaint: animation);

  final Animation<double> animation;
  final Color color;

  static const Offset _center = Offset(256.0, 256.0);
  static const List<double> _ringRadii = [22.0, 62.5, 106.0, 154.0, 204.0];
  static const double _sweepStartAngle = math.pi;
  // Leading edge from (0,0) to (79.44, -234.751) -> atan2 + 2*pi = 5.038 rad.
  static const double _sweepAngle = 1.897;
  static const double _sweepRadius = 248.0;

  static const List<_BlipSpec> _blips = [
    _BlipSpec(
      offset: Offset(-145.0, 49.5),
      appearStart: 0.6333,
      appearEnd: 0.7000,
      fadeStart: 0.9167,
      fadeEnd: 0.9833,
    ),
    _BlipSpec(
      offset: Offset(126.0, 89.5),
      appearStart: 0.2500,
      appearEnd: 0.3333,
      fadeStart: 0.5833,
      fadeEnd: 0.6667,
    ),
    _BlipSpec(
      offset: Offset(138.5, -152.5),
      appearStart: 0.0000,
      appearEnd: 0.0833,
      fadeStart: 0.4167,
      fadeEnd: 0.5000,
    ),
  ];

  @override
  void paint(Canvas canvas, Size size) {
    if (size.width <= 0 || size.height <= 0) return;

    final double scale = size.width / 512.0;
    canvas.save();
    canvas.scale(scale, size.height / 512.0);

    // Keep concentric rings and crosshairs crisp at small nav icon sizes.
    final double gridStroke = math.max(3.0, 0.65 / scale);
    final gridPaint = Paint()
      ..color = color.withValues(alpha: 0.5)
      ..style = PaintingStyle.stroke
      ..strokeWidth = gridStroke
      ..isAntiAlias = true;

    for (final r in _ringRadii) {
      canvas.drawCircle(_center, r, gridPaint);
    }
    canvas.drawLine(
      Offset(_center.dx - 204.0, _center.dy),
      Offset(_center.dx + 204.0, _center.dy),
      gridPaint,
    );
    canvas.drawLine(
      Offset(_center.dx, _center.dy - 204.0),
      Offset(_center.dx, _center.dy + 204.0),
      gridPaint,
    );

    final double t = animation.value;

    // Rotating radar sweep sector + leading arm.
    canvas.save();
    canvas.translate(_center.dx, _center.dy);
    canvas.rotate(t * 2.0 * math.pi);

    final sweepRect = Rect.fromCircle(center: Offset.zero, radius: _sweepRadius);
    final sweepPath = Path()
      ..moveTo(0.0, 0.0)
      ..arcTo(sweepRect, _sweepStartAngle, _sweepAngle, false)
      ..close();

    final sweepPaint = Paint()
      ..shader = ui.Gradient.sweep(
        Offset.zero,
        [
          color.withValues(alpha: 0.0),
          color.withValues(alpha: 0.25),
          color.withValues(alpha: 0.85),
        ],
        const [0.0, 0.45, 1.0],
        TileMode.clamp,
        _sweepStartAngle,
        _sweepStartAngle + _sweepAngle,
      )
      ..style = PaintingStyle.fill
      ..isAntiAlias = true;
    canvas.drawPath(sweepPath, sweepPaint);

    // Leading radar beam.
    final beamEnd = Offset(
      _sweepRadius * math.cos(_sweepStartAngle + _sweepAngle),
      _sweepRadius * math.sin(_sweepStartAngle + _sweepAngle),
    );
    final beamPaint = Paint()
      ..color = color
      ..style = PaintingStyle.stroke
      ..strokeWidth = math.max(5.0, 1.0 / scale)
      ..strokeCap = StrokeCap.round
      ..isAntiAlias = true;
    canvas.drawLine(Offset.zero, beamEnd, beamPaint);
    canvas.restore();

    // Pulsing target blips.
    final blipPaint = Paint()
      ..color = color
      ..style = PaintingStyle.fill
      ..isAntiAlias = true;
    final double blipRadius = math.max(13.0, 1.15 / scale);
    for (final blip in _blips) {
      final s = blip.scaleAt(t);
      if (s <= 0.0) continue;
      canvas.drawCircle(_center + blip.offset, blipRadius * s, blipPaint);
    }

    canvas.restore();
  }

  @override
  bool shouldRepaint(covariant _ScanningRadarPainter oldDelegate) {
    return oldDelegate.color != color || oldDelegate.animation != animation;
  }
}

/// Verified badge checkmark icon matching Iconify `mage:verified-check-fill`.
class VerifiedCheckFillIcon extends StatelessWidget {
  const VerifiedCheckFillIcon({
    super.key,
    this.size = 14,
    this.color = const Color(0xFF0095F6),
  });

  final double size;
  final Color color;

  @override
  Widget build(BuildContext context) {
    return SizedBox(
      width: size,
      height: size,
      child: CustomPaint(
        painter: _VerifiedCheckFillPainter(color: color),
      ),
    );
  }
}

class _VerifiedCheckFillPainter extends CustomPainter {
  const _VerifiedCheckFillPainter({required this.color});

  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    canvas.save();
    canvas.scale(size.width / 24.0, size.height / 24.0);
    final path = Path()
      ..fillType = PathFillType.evenOdd
      ..moveTo(22.020, 11.164)
      ..arcToPoint(const Offset(21.450, 10.494), radius: const Radius.elliptical(1.840, 1.840), rotation: 0.000, largeArc: false, clockwise: false)
      ..lineTo(20.120, 9.494)
      ..arcToPoint(const Offset(19.980, 9.294), radius: const Radius.elliptical(0.350, 0.350), rotation: 0.000, largeArc: false, clockwise: true)
      ..arcToPoint(const Offset(19.980, 9.044), radius: const Radius.elliptical(0.360, 0.360), rotation: 0.000, largeArc: false, clockwise: true)
      ..lineTo(20.530, 7.414)
      ..arcToPoint(const Offset(20.590, 6.514), radius: const Radius.elliptical(2.000, 2.000), rotation: 0.000, largeArc: false, clockwise: false)
      ..arcToPoint(const Offset(20.230, 5.674), radius: const Radius.elliptical(1.800, 1.800), rotation: 0.000, largeArc: false, clockwise: false)
      ..arcToPoint(const Offset(19.530, 5.104), radius: const Radius.elliptical(1.860, 1.860), rotation: 0.000, largeArc: false, clockwise: false)
      ..arcToPoint(const Offset(18.680, 4.934), radius: const Radius.elliptical(1.750, 1.750), rotation: 0.000, largeArc: false, clockwise: false)
      ..lineTo(17.180, 4.934)
      ..arcToPoint(const Offset(16.790, 4.634), radius: const Radius.elliptical(0.410, 0.410), rotation: 0.000, largeArc: false, clockwise: true)
      ..lineTo(16.360, 3.134)
      ..arcToPoint(const Offset(15.900, 2.324), radius: const Radius.elliptical(1.900, 1.900), rotation: 0.000, largeArc: false, clockwise: false)
      ..arcToPoint(const Offset(15.120, 1.834), radius: const Radius.elliptical(2.000, 2.000), rotation: 0.000, largeArc: false, clockwise: false)
      ..arcToPoint(const Offset(14.200, 1.774), radius: const Radius.elliptical(2.000, 2.000), rotation: 0.000, largeArc: false, clockwise: false)
      ..arcToPoint(const Offset(13.370, 2.164), radius: const Radius.elliptical(1.900, 1.900), rotation: 0.000, largeArc: false, clockwise: false)
      ..lineTo(12.230, 3.064)
      ..arcToPoint(const Offset(12.000, 3.154), radius: const Radius.elliptical(0.350, 0.350), rotation: 0.000, largeArc: false, clockwise: true)
      ..arcToPoint(const Offset(11.780, 3.104), radius: const Radius.elliptical(0.360, 0.360), rotation: 0.000, largeArc: false, clockwise: true)
      ..lineTo(10.650, 2.204)
      ..arcToPoint(const Offset(9.850, 1.824), radius: const Radius.elliptical(1.850, 1.850), rotation: 0.000, largeArc: false, clockwise: false)
      ..arcToPoint(const Offset(8.970, 1.824), radius: const Radius.elliptical(1.900, 1.900), rotation: 0.000, largeArc: false, clockwise: false)
      ..arcToPoint(const Offset(8.190, 2.254), radius: const Radius.elliptical(1.900, 1.900), rotation: 0.000, largeArc: false, clockwise: false)
      ..arcToPoint(const Offset(7.680, 3.044), radius: const Radius.elliptical(2.100, 2.100), rotation: 0.000, largeArc: false, clockwise: false)
      ..lineTo(7.250, 4.554)
      ..arcToPoint(const Offset(7.100, 4.774), radius: const Radius.elliptical(0.380, 0.380), rotation: 0.000, largeArc: false, clockwise: true)
      ..arcToPoint(const Offset(6.830, 4.844), radius: const Radius.elliptical(0.400, 0.400), rotation: 0.000, largeArc: false, clockwise: true)
      ..lineTo(5.410, 4.844)
      ..arcToPoint(const Offset(4.520, 5.024), radius: const Radius.elliptical(1.900, 1.900), rotation: 0.000, largeArc: false, clockwise: false)
      ..arcToPoint(const Offset(3.810, 5.594), radius: const Radius.elliptical(1.800, 1.800), rotation: 0.000, largeArc: false, clockwise: false)
      ..arcToPoint(const Offset(3.450, 6.424), radius: const Radius.elliptical(1.900, 1.900), rotation: 0.000, largeArc: false, clockwise: false)
      ..cubicTo(3.400, 6.717, 3.420, 7.019, 3.510, 7.304)
      ..lineTo(4.000, 8.993)
      ..arcToPoint(const Offset(3.860, 9.443), radius: const Radius.elliptical(0.410, 0.410), rotation: 0.000, largeArc: false, clockwise: true)
      ..lineTo(2.530, 10.443)
      ..cubicTo(2.288, 10.623, 2.090, 10.855, 1.950, 11.123)
      ..arcToPoint(const Offset(1.950, 12.833), radius: const Radius.elliptical(1.930, 1.930), rotation: 0.000, largeArc: false, clockwise: false)
      ..arcToPoint(const Offset(2.530, 13.513), radius: const Radius.elliptical(2.000, 2.000), rotation: 0.000, largeArc: false, clockwise: false)
      ..lineTo(3.860, 14.513)
      ..arcToPoint(const Offset(4.000, 14.963), radius: const Radius.elliptical(0.410, 0.410), rotation: 0.000, largeArc: false, clockwise: true)
      ..lineTo(3.450, 16.593)
      ..arcToPoint(const Offset(3.380, 17.503), radius: const Radius.elliptical(2.000, 2.000), rotation: 0.000, largeArc: false, clockwise: false)
      ..cubicTo(3.430, 17.801, 3.554, 18.083, 3.740, 18.323)
      ..cubicTo(3.923, 18.573, 4.168, 18.773, 4.450, 18.903)
      ..cubicTo(4.715, 19.029, 5.007, 19.087, 5.300, 19.073)
      ..lineTo(6.790, 19.073)
      ..arcToPoint(const Offset(7.040, 19.153), radius: const Radius.elliptical(0.380, 0.380), rotation: 0.000, largeArc: false, clockwise: true)
      ..arcToPoint(const Offset(7.180, 19.363), radius: const Radius.elliptical(0.340, 0.340), rotation: 0.000, largeArc: false, clockwise: true)
      ..lineTo(7.610, 20.873)
      ..arcToPoint(const Offset(8.070, 21.673), radius: const Radius.elliptical(2.000, 2.000), rotation: 0.000, largeArc: false, clockwise: false)
      ..arcToPoint(const Offset(10.610, 21.843), radius: const Radius.elliptical(1.890, 1.890), rotation: 0.000, largeArc: false, clockwise: false)
      ..lineTo(11.760, 20.933)
      ..arcToPoint(const Offset(12.250, 20.933), radius: const Radius.elliptical(0.390, 0.390), rotation: 0.000, largeArc: false, clockwise: true)
      ..lineTo(13.380, 21.833)
      ..cubicTo(13.620, 22.035, 13.910, 22.170, 14.220, 22.223)
      ..quadraticBezierTo(14.390, 22.238, 14.560, 22.223)
      ..arcToPoint(const Offset(15.140, 22.133), radius: const Radius.elliptical(1.900, 1.900), rotation: 0.000, largeArc: false, clockwise: false)
      ..arcToPoint(const Offset(16.380, 20.853), radius: const Radius.elliptical(1.870, 1.870), rotation: 0.000, largeArc: false, clockwise: false)
      ..lineTo(16.820, 19.333)
      ..arcToPoint(const Offset(16.960, 19.123), radius: const Radius.elliptical(0.340, 0.340), rotation: 0.000, largeArc: false, clockwise: true)
      ..arcToPoint(const Offset(17.230, 19.043), radius: const Radius.elliptical(0.400, 0.400), rotation: 0.000, largeArc: false, clockwise: true)
      ..lineTo(18.660, 19.043)
      ..arcToPoint(const Offset(19.550, 18.873), radius: const Radius.elliptical(2.000, 2.000), rotation: 0.000, largeArc: false, clockwise: false)
      ..arcToPoint(const Offset(20.610, 17.473), radius: const Radius.elliptical(1.910, 1.910), rotation: 0.000, largeArc: false, clockwise: false)
      ..arcToPoint(const Offset(20.540, 16.553), radius: const Radius.elliptical(1.900, 1.900), rotation: 0.000, largeArc: false, clockwise: false)
      ..lineTo(20.000, 14.933)
      ..arcToPoint(const Offset(20.000, 14.683), radius: const Radius.elliptical(0.360, 0.360), rotation: 0.000, largeArc: false, clockwise: true)
      ..arcToPoint(const Offset(20.140, 14.483), radius: const Radius.elliptical(0.350, 0.350), rotation: 0.000, largeArc: false, clockwise: true)
      ..lineTo(21.470, 13.483)
      ..arcToPoint(const Offset(22.040, 12.803), radius: const Radius.elliptical(1.900, 1.900), rotation: 0.000, largeArc: false, clockwise: false)
      ..arcToPoint(const Offset(22.250, 11.943), radius: const Radius.elliptical(1.800, 1.800), rotation: 0.000, largeArc: false, clockwise: false)
      ..arcToPoint(const Offset(22.020, 11.163), radius: const Radius.elliptical(1.900, 1.900), rotation: 0.000, largeArc: false, clockwise: false)
      ..moveTo(16.580, 10.403)
      ..lineTo(12.160, 14.823)
      ..arcToPoint(const Offset(11.570, 15.223), radius: const Radius.elliptical(2.000, 2.000), rotation: 0.000, largeArc: false, clockwise: true)
      ..cubicTo(11.348, 15.313, 11.110, 15.361, 10.870, 15.363)
      ..arcToPoint(const Offset(10.160, 15.213), radius: const Radius.elliptical(1.700, 1.700), rotation: 0.000, largeArc: false, clockwise: true)
      ..arcToPoint(const Offset(9.560, 14.813), radius: const Radius.elliptical(1.900, 1.900), rotation: 0.000, largeArc: false, clockwise: true)
      ..lineTo(7.380, 12.623)
      ..arcToPoint(const Offset(8.790, 11.213), radius: const Radius.elliptical(1.000, 1.000), rotation: 0.000, largeArc: false, clockwise: true)
      ..lineTo(10.870, 13.293)
      ..lineTo(15.170, 8.983)
      ..arcToPoint(const Offset(16.580, 8.983), radius: const Radius.elliptical(1.000, 1.000), rotation: 0.000, largeArc: false, clockwise: true)
      ..arcToPoint(const Offset(16.580, 10.443), radius: const Radius.elliptical(1.000, 1.000), rotation: 0.000, largeArc: false, clockwise: true)
      ..close();
    final paint = Paint()
      ..color = color
      ..style = PaintingStyle.fill
      ..isAntiAlias = true;
    canvas.drawPath(path, paint);
    canvas.restore();
  }

  @override
  bool shouldRepaint(covariant _VerifiedCheckFillPainter oldDelegate) {
    return oldDelegate.color != color;
  }
}
