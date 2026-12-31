import 'dart:math' as math;
import 'dart:ui' as ui;

import 'package:flutter/material.dart';
import 'package:flutter/physics.dart';

import '../theme/app_theme.dart';
import 'glass.dart';
import 'liquid_lens.dart';

/// What the segmented control sits on.
enum GlassSegmentedSurface {
  /// A floating glass bar of its own, such as the bottom tab bar.
  glass,

  /// The flat glass fill used for controls that sit inside a [Glass] card.
  fill,
}

/// Pick-one control for the whole app: the bottom tab bar, the Routes filter
/// and every option switch.
///
/// The selected segment sits on a brighter pill. Pressing lifts the pill into
/// a clear lens on the pressed segment; while held it follows the pointer, and
/// releasing sets it down on the nearest segment and selects it.
///
/// Each child is one segment and handles its own tap and semantics, which
/// keeps keyboard and screen reader activation working. [GlassSegmentItem] is
/// the standard segment.
class GlassSegmented extends StatelessWidget {
  const GlassSegmented({
    super.key,
    required this.selected,
    required this.onChanged,
    required this.children,
    this.surface = GlassSegmentedSurface.fill,
    this.radius = 12,
    this.padding = 3,
    this.gap = 0,
    this.height = 36,
    this.segmentWidth,
  });

  final int selected;
  final ValueChanged<int> onChanged;
  final List<Widget> children;
  final GlassSegmentedSurface surface;
  final double radius;
  final double padding;
  final double gap;

  /// Minimum height of the whole control, padding included.
  final double height;

  /// Fixed width per segment, for places without a width to fill, such as
  /// the end of a row.
  final double? segmentWidth;

  @override
  Widget build(BuildContext context) {
    final int count = children.length;
    final double pillRadius = math.max(4, radius - padding);
    final control = _MovingLens(
      index: selected,
      count: count,
      gap: gap,
      inset: padding,
      still: MediaQuery.disableAnimationsOf(context),
      onChanged: onChanged,
      builder: (context, motion) {
        final track = ConstrainedBox(
          constraints: BoxConstraints(
            minHeight: math.max(0, height - padding * 2),
          ),
          child: LayoutBuilder(
            builder: (context, constraints) {
              final double segW =
                  (constraints.maxWidth - gap * (count - 1)) / count;
              return Stack(
                // Keep the minimum height for the segments, so each one is a
                // full-height tap target.
                fit: StackFit.passthrough,
                children: [
                  AnimatedBuilder(
                    animation: motion,
                    builder: (context, child) => Positioned(
                      left: motion.position * (segW + gap),
                      top: 0,
                      bottom: 0,
                      width: segW,
                      child: Opacity(opacity: 1 - motion.lift, child: child),
                    ),
                    child: GlassLens(radius: pillRadius),
                  ),
                  IntrinsicHeight(
                    child: Row(
                      // Stretch so each segment is clickable across its whole
                      // slot, not just its label.
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        for (int i = 0; i < count; i++) ...[
                          if (i > 0) SizedBox(width: gap),
                          Expanded(child: children[i]),
                        ],
                      ],
                    ),
                  ),
                ],
              );
            },
          ),
        );
        return switch (surface) {
          GlassSegmentedSurface.glass => Glass(
            radius: radius,
            padding: EdgeInsets.all(padding),
            child: track,
          ),
          GlassSegmentedSurface.fill => GlassChannel(
            radius: radius,
            padding: EdgeInsets.all(padding),
            child: track,
          ),
        };
      },
    );
    final double? segW = segmentWidth;
    if (segW == null) return control;
    return SizedBox(
      width: segW * count + gap * (count - 1) + padding * 2,
      child: control,
    );
  }
}

/// The standard segment: a label with an optional icon, colored for the
/// selected state. The moving pill is the only press feedback.
class GlassSegmentItem extends StatelessWidget {
  const GlassSegmentItem({
    super.key,
    required this.label,
    required this.selected,
    required this.onTap,
    this.icon,
    this.leading,
    this.semanticLabel,
  });

  final String label;
  final bool selected;
  final VoidCallback onTap;
  final IconData? icon;

  /// Shown before the label in the secondary color, such as a count.
  final String? leading;
  final String? semanticLabel;

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final ink2 = glassSecondaryInk(context);
    final Color color = selected ? p.ink : ink2;
    final style = Theme.of(context).textTheme.bodySmall?.copyWith(
      fontSize: 13,
      color: color,
      fontWeight: selected ? FontWeight.w600 : FontWeight.w400,
    );
    return GlassSegmentTap(
      selected: selected,
      onTap: onTap,
      semanticLabel: semanticLabel ?? label,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 5),
        child: Center(
          child: FittedBox(
            fit: BoxFit.scaleDown,
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                if (icon case final IconData i) ...[
                  Icon(i, size: 16, color: color),
                  const SizedBox(width: 6),
                ],
                if (leading case final String lead) ...[
                  Text(lead, style: style?.copyWith(color: ink2)),
                  const SizedBox(width: 4),
                ],
                Text(label, maxLines: 1, softWrap: false, style: style),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// Tap target, cursor and semantics for one segment of [GlassSegmented].
class GlassSegmentTap extends StatelessWidget {
  const GlassSegmentTap({
    super.key,
    required this.selected,
    required this.onTap,
    required this.semanticLabel,
    required this.child,
  });

  final bool selected;
  final VoidCallback onTap;
  final String semanticLabel;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    return Semantics(
      button: true,
      selected: selected,
      label: semanticLabel,
      container: true,
      child: Material(
        type: MaterialType.transparency,
        child: InkWell(
          onTap: onTap,
          mouseCursor: SystemMouseCursors.click,
          overlayColor: const WidgetStatePropertyAll(Colors.transparent),
          splashFactory: NoSplash.splashFactory,
          child: ExcludeSemantics(child: child),
        ),
      ),
    );
  }
}

/// Where the selection is, in segments, and how far it has lifted.
class _LensMotion extends ChangeNotifier {
  _LensMotion(TickerProvider vsync, int index)
    : _position = AnimationController.unbounded(
        vsync: vsync,
        value: index.toDouble(),
      ),
      _lift = AnimationController(
        vsync: vsync,
        duration: const Duration(milliseconds: 110),
        reverseDuration: const Duration(milliseconds: 170),
      ) {
    _position.addListener(_onMove);
    _lift.addListener(notifyListeners);
  }

  // Stop well before the spring's last sub-pixel wobble, which takes seconds.
  static const _tolerance = Tolerance(distance: 0.004, velocity: 0.05);

  static const _spring = SpringDescription(
    mass: 1,
    stiffness: 420,
    damping: 38,
  );

  final AnimationController _position;
  final AnimationController _lift;
  bool held = false;
  double? _target;

  double get position => _position.value;
  double get velocity => _position.isAnimating ? _position.velocity : 0;
  double get lift => Curves.easeOutCubic.transform(_lift.value);

  void raise() => _lift.forward();

  void jumpTo(double position) => _position.value = position;

  void _onMove() {
    // Set the lens down as it arrives, not when the spring fully rests.
    final target = _target;
    if (target != null && !held && (position - target).abs() < 0.2) {
      _target = null;
      _lift.reverse();
    }
    notifyListeners();
  }

  void _springTo(double target) {
    _position.animateWith(
      SpringSimulation(
        _spring,
        _position.value,
        target,
        velocity,
        snapToEnd: true,
        tolerance: _tolerance,
      ),
    );
  }

  /// Slides under a held pointer and stays lifted until [settleAt].
  void glideTo(double position) {
    _target = null;
    _springTo(position);
  }

  void settleAt(int index, {required bool lifted}) {
    if (lifted) _lift.forward();
    _target = index.toDouble();
    _springTo(index.toDouble());
    _onMove();
  }

  @override
  void dispose() {
    _position.dispose();
    _lift.dispose();
    super.dispose();
  }
}

class _MovingLens extends StatefulWidget {
  const _MovingLens({
    required this.index,
    required this.count,
    required this.gap,
    required this.inset,
    required this.still,
    required this.onChanged,
    required this.builder,
  });

  final int index;
  final int count;
  final double gap;
  final double inset;
  final bool still;
  final ValueChanged<int> onChanged;
  final Widget Function(BuildContext context, _LensMotion motion) builder;

  @override
  State<_MovingLens> createState() => _MovingLensState();
}

class _MovingLensState extends State<_MovingLens>
    with TickerProviderStateMixin {
  late final _LensMotion _motion = _LensMotion(this, widget.index);
  bool _dragging = false;
  double _pointerPosition = 0;
  bool _settledSinceRelease = false;

  bool get _canLift =>
      !widget.still &&
      !glassIsSolid(context) &&
      LiquidGlassProgram.instance.value != null;

  @override
  void didUpdateWidget(_MovingLens oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.index == widget.index) return;
    _settledSinceRelease = true;
    if (widget.still) {
      _motion.jumpTo(widget.index.toDouble());
    } else {
      _motion.settleAt(widget.index, lifted: _canLift);
    }
  }

  @override
  void dispose() {
    _motion.dispose();
    super.dispose();
  }

  int _nearest(double position) => position.round().clamp(0, widget.count - 1);

  double _positionAt(double x, double segW, double step) =>
      ((x - widget.inset - segW / 2) / step).clamp(0.0, widget.count - 1.0);

  void _press(double x, double segW, double step) {
    _motion.held = true;
    _dragging = false;
    if (_canLift) _motion.raise();
    _motion.glideTo(_nearest(_positionAt(x, segW, step)).toDouble());
  }

  void _endDrag() {
    if (!_dragging) return;
    _dragging = false;
    _motion.held = false;
    // The lens trails a fast drag, so land where the pointer is, not the lens.
    final int target = _nearest(_pointerPosition);
    _motion.settleAt(target, lifted: false);
    if (target != widget.index) widget.onChanged(target);
  }

  // A plain tap is selected by the segment's own InkWell, which also serves
  // the keyboard. If that tap never lands, set the lens back down here.
  void _release(double x, double segW, double step) {
    if (_dragging || !_motion.held) return;
    _motion.held = false;
    final int target = _nearest(_positionAt(x, segW, step));
    if (target == widget.index) {
      _motion.settleAt(target, lifted: false);
      return;
    }
    _settledSinceRelease = false;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || _settledSinceRelease || _motion.held) return;
      _motion.settleAt(widget.index, lifted: false);
    });
  }

  void _cancel() {
    _dragging = false;
    if (!_motion.held) return;
    _motion.held = false;
    _motion.settleAt(widget.index, lifted: false);
  }

  @override
  Widget build(BuildContext context) {
    return LayoutBuilder(
      builder: (context, constraints) {
        final double inner = constraints.maxWidth - widget.inset * 2;
        final double segW =
            (inner - widget.gap * (widget.count - 1)) / widget.count;
        final double step = segW + widget.gap;
        return Listener(
          behavior: HitTestBehavior.translucent,
          onPointerDown: widget.still
              ? null
              : (e) => _press(e.localPosition.dx, segW, step),
          onPointerUp: widget.still
              ? null
              : (e) => _release(e.localPosition.dx, segW, step),
          onPointerCancel: widget.still ? null : (_) => _cancel(),
          child: GestureDetector(
            behavior: HitTestBehavior.translucent,
            excludeFromSemantics: true,
            onHorizontalDragStart: widget.still
                ? null
                : (_) => _dragging = true,
            onHorizontalDragUpdate: widget.still
                ? null
                : (d) {
                    _pointerPosition = _positionAt(
                      d.localPosition.dx,
                      segW,
                      step,
                    );
                    _motion.glideTo(_pointerPosition);
                  },
            onHorizontalDragEnd: (_) => _endDrag(),
            onHorizontalDragCancel: _endDrag,
            child: Stack(
              clipBehavior: Clip.none,
              children: [
                widget.builder(context, _motion),
                // Sized by the control above, so the lens knows its height
                // even where the parent leaves it open.
                Positioned.fill(
                  child: ValueListenableBuilder<ui.FragmentProgram?>(
                    valueListenable: LiquidGlassProgram.instance,
                    builder: (context, program, _) => program == null
                        ? const SizedBox.shrink()
                        : LayoutBuilder(
                            builder: (context, box) => AnimatedBuilder(
                              animation: _motion,
                              builder: (context, _) =>
                                  _lens(program, box.biggest, segW, step),
                            ),
                          ),
                  ),
                ),
              ],
            ),
          ),
        );
      },
    );
  }

  Widget _lens(ui.FragmentProgram program, Size bar, double segW, double step) {
    final double lift = _motion.lift;
    if (lift < 0.01) return const SizedBox.shrink();
    final double rest = bar.height - widget.inset * 2;
    final double grow = math.min(10, rest * 0.35);
    // Glass in motion stretches along its path and thins across it.
    final double stretch = (_motion.velocity.abs() * 0.012).clamp(0.0, 0.06);
    final double w = (segW + grow * 0.6 * lift) * (1 + stretch);
    final double h = (rest + grow * lift) * (1 - stretch * 0.6);
    final double cx = widget.inset + segW / 2 + _motion.position * step;
    return Stack(
      clipBehavior: Clip.none,
      children: [
        Positioned(
          left: cx - w / 2,
          top: (bar.height - h) / 2,
          width: w,
          height: h,
          child: IgnorePointer(
            child: LiquidLens(
              program: program,
              optics: LensOptics(
                radius: h / 2,
                bevel: math.min(18, h / 2),
                // A short lens bends and splits color less, or the label
                // under it shows up again as a ghost along the edge.
                bend: math.min(22, h * 0.3) * lift,
                zoom: 1 + 0.10 * lift,
                dispersion: h < 44 ? 0 : 0.8 * lift,
                light: lift,
                tint: Color.fromRGBO(255, 255, 255, 0.04 * lift),
              ),
            ),
          ),
        ),
      ],
    );
  }
}
