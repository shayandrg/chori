import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../theme/app_theme.dart';

/// Makes everything under it usable with a TV remote.
///
/// Draws one ring around whatever has focus, keeps it clear of the navigation
/// bar, and lets the arrows leave a text field.
class TvRemote extends StatefulWidget {
  const TvRemote({super.key, required this.child});

  final Widget child;

  @override
  State<TvRemote> createState() => _TvRemoteState();
}

class _TvRemoteState extends State<TvRemote> {
  final ValueNotifier<RRect?> _ring = ValueNotifier<RRect?>(null);
  final FocusManager _focus = FocusManager.instance;
  late final FocusHighlightStrategy _oldStrategy;
  FocusNode? _current;
  bool _typing = false;

  /// A TV keyboard floats over the app without reporting its height.
  static const double _keyboardShare = 0.46;

  @override
  void initState() {
    super.initState();
    _oldStrategy = _focus.highlightStrategy;
    _focus.highlightStrategy = FocusHighlightStrategy.alwaysTraditional;
    _focus.addListener(_onFocusChanged);
    _followRing();
  }

  @override
  void dispose() {
    _focus.removeListener(_onFocusChanged);
    _focus.highlightStrategy = _oldStrategy;
    _ring.dispose();
    super.dispose();
  }

  static EditableTextState? _textFieldOf(FocusNode? node) =>
      node?.context?.findAncestorStateOfType<EditableTextState>();

  void _onFocusChanged() {
    final node = _focus.primaryFocus;
    if (node == _current) return;
    _current = node;
    _setTyping(false);
    if (_textFieldOf(node) != null) {
      // Moving past a field must not open the keyboard. OK opens it.
      unawaited(
        SystemChannels.textInput.invokeMethod<void>('TextInput.hide'),
      );
    }
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || _focus.primaryFocus != node) return;
      if (node is FocusScopeNode) {
        // Runs after any autofocus from the same frame.
        scheduleMicrotask(() => _focusSomething(node));
      } else {
        _scrollToMiddle(node);
      }
    });
    WidgetsBinding.instance.ensureVisualUpdate();
  }

  /// Keeps the place of the keyboard free, so the field shows above it.
  void _setTyping(bool typing) {
    if (_typing == typing) return;
    setState(() => _typing = typing);
    if (!typing) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted && _typing) _scrollToMiddle(_focus.primaryFocus);
    });
  }

  /// The focused control went away or a new page opened. Without this the next
  /// key press would only bring the ring back.
  void _focusSomething(FocusScopeNode scope) {
    if (!mounted || _focus.primaryFocus != scope) return;
    if (scope.context == null || scope.focusedChild != null) return;
    scope.nextFocus();
    _preferRow(scope);
  }

  void _scrollToMiddle(FocusNode? node) {
    final context = node?.context;
    if (context == null || Scrollable.maybeOf(context) == null) return;
    unawaited(
      Scrollable.ensureVisible(
        context,
        alignment: 0.5,
        duration: MediaQuery.disableAnimationsOf(this.context)
            ? Duration.zero
            : const Duration(milliseconds: 180),
        curve: Curves.easeOutCubic,
      ),
    );
  }

  /// The focused control moves with scrolling and page animations, so its
  /// place is read after every frame. This never asks for a frame by itself.
  void _followRing() {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      _ring.value = _ringOf(_focus.primaryFocus);
      _followRing();
    });
  }

  RRect? _ringOf(FocusNode? node) {
    final context = node?.context;
    if (node == null || context == null || node is FocusScopeNode) return null;
    // Text fields show focus with their own border, which leaves room for the
    // label that sits on it.
    if (_textFieldOf(node) != null) return null;
    final box = context.findRenderObject();
    if (box is! RenderBox || !box.attached || !box.hasSize) return null;
    final rect = MatrixUtils.transformRect(
      box.getTransformTo(null),
      Offset.zero & box.size,
    );
    if (rect.isEmpty || !rect.isFinite) return null;
    return _shapeOf(context, rect, Directionality.maybeOf(context));
  }

  static RRect _shapeOf(
    BuildContext context,
    Rect rect,
    TextDirection? direction,
  ) {
    final ink = context.findAncestorWidgetOfExactType<InkWell>();
    final shape = ink?.customBorder;
    final double half = rect.shortestSide / 2;
    if (shape is CircleBorder || shape is StadiumBorder) {
      return RRect.fromRectAndRadius(rect, Radius.circular(half));
    }
    final radius = shape is RoundedRectangleBorder
        ? shape.borderRadius
        : ink?.borderRadius;
    if (radius != null) {
      return radius.resolve(direction ?? TextDirection.ltr).toRRect(rect);
    }
    return RRect.fromRectAndRadius(rect, Radius.circular(math.min(12, half)));
  }

  KeyEventResult _onKey(FocusNode _, KeyEvent event) {
    if (event is KeyUpEvent) return KeyEventResult.ignored;
    final node = _focus.primaryFocus;
    if (node == null || node is FocusScopeNode) return KeyEventResult.ignored;

    final key = event.logicalKey;
    final field = _textFieldOf(node);
    if (field != null) {
      if (key == LogicalKeyboardKey.select ||
          key == LogicalKeyboardKey.gameButtonA) {
        if (event is KeyDownEvent) {
          field.requestKeyboard();
          _setTyping(true);
        }
        return KeyEventResult.handled;
      }
      final caret = field.textEditingValue.selection.extentOffset;
      final length = field.textEditingValue.text.length;
      final bool caretCanMove =
          (key == LogicalKeyboardKey.arrowLeft && caret > 0) ||
          (key == LogicalKeyboardKey.arrowRight &&
              caret >= 0 &&
              caret < length);
      if (caretCanMove) return KeyEventResult.ignored;
    }

    final direction = switch (key) {
      LogicalKeyboardKey.arrowUp => TraversalDirection.up,
      LogicalKeyboardKey.arrowDown => TraversalDirection.down,
      LogicalKeyboardKey.arrowLeft => TraversalDirection.left,
      LogicalKeyboardKey.arrowRight => TraversalDirection.right,
      _ => null,
    };
    if (direction == null) return KeyEventResult.ignored;
    // An open keyboard keeps the arrows for itself.
    _setTyping(false);
    _move(node, direction);
    return KeyEventResult.handled;
  }

  static bool _isStop(FocusNode node) =>
      node is! FocusScopeNode && node.canRequestFocus && !node.skipTraversal;

  static FocusNode? _rowAround(FocusNode node) =>
      node.ancestors.where(_isStop).firstOrNull;

  /// The lists a control sits in, innermost first.
  static List<ScrollableState> _listsAround(FocusNode node) {
    final lists = <ScrollableState>[];
    var list = node.context?.findAncestorStateOfType<ScrollableState>();
    while (list != null) {
      lists.add(list);
      list = list.context.findAncestorStateOfType<ScrollableState>();
    }
    return lists;
  }

  static List<FocusNode> _controlsIn(FocusNode row) =>
      row.descendants.where(_isStop).toList()
        ..sort((a, b) => a.rect.left.compareTo(b.rect.left));

  /// Flutter only looks past the edge of the focused control, so it never finds
  /// a switch inside a row that can be pressed itself. Right enters such a row,
  /// left leaves it, and up and down go from row to row.
  void _move(FocusNode from, TraversalDirection direction) {
    final row = _rowAround(from);
    switch (direction) {
      case TraversalDirection.right:
        final inside = _controlsIn(from);
        if (inside.isNotEmpty) return inside.first.requestFocus();
        final after = row == null
            ? null
            : _controlsIn(row)
                  .where((n) => n.rect.left >= from.rect.right)
                  .firstOrNull;
        if (after != null) return after.requestFocus();
      case TraversalDirection.left:
        if (row != null) {
          final before = _controlsIn(
            row,
          ).where((n) => n.rect.right <= from.rect.left);
          return (before.lastOrNull ?? row).requestFocus();
        }
      case TraversalDirection.up || TraversalDirection.down:
        return _nextLine(from, row, direction)?.requestFocus();
    }
    from.focusInDirection(direction);
  }

  /// The closest control on the nearest line above or below.
  ///
  /// Flutter prefers whatever is straight below, so from a button on the left
  /// it skips a page of switches on the right.
  static FocusNode? _nextLine(
    FocusNode from,
    FocusNode? row,
    TraversalDirection direction,
  ) {
    final scope = from.nearestScope;
    if (scope == null) return null;
    final start = (row ?? from).rect;
    final bool down = direction == TraversalDirection.down;
    double gap(FocusNode n) =>
        down ? n.rect.top - start.bottom : start.top - n.rect.bottom;
    double aside(FocusNode n) => math.max(
      0,
      math.max(n.rect.left - from.rect.right, from.rect.left - n.rect.right),
    );

    var ahead = scope.traversalDescendants
        .where(
          (n) =>
              _isStop(n) &&
              n.nearestScope == scope &&
              _rowAround(n) == null &&
              n != from &&
              n != row &&
              !n.rect.isEmpty &&
              (down
                  ? n.rect.center.dy > start.bottom
                  : n.rect.center.dy < start.top),
        )
        .toList();

    // A list is left only at its end. Buttons under it can be closer than its
    // next control, which may still be scrolled out of sight.
    for (final list in _listsAround(from)) {
      final inside = ahead.where((n) => _listsAround(n).contains(list));
      if (inside.isNotEmpty) {
        ahead = inside.toList();
        break;
      }
      // Rows further on are built as it scrolls.
      if (list.position.isScrollingNotifier.value) return null;
    }
    if (ahead.isEmpty) return null;
    final nearest = ahead.reduce((a, b) => gap(b) < gap(a) ? b : a).rect;
    final line = ahead.where(
      (n) =>
          n.rect.center.dy >= nearest.top && n.rect.center.dy <= nearest.bottom,
    );
    return line.reduce((a, b) {
      final byGap = aside(a).compareTo(aside(b));
      if (byGap != 0) return byGap < 0 ? a : b;
      final x = from.rect.center.dx;
      return (b.rect.center.dx - x).abs() < (a.rect.center.dx - x).abs()
          ? b
          : a;
    });
  }

  /// Moves focus from a control to the row it sits in.
  static void _preferRow(FocusScopeNode scope) {
    final landed = scope.focusedChild;
    final row = landed == null ? null : _rowAround(landed);
    row?.requestFocus();
  }

  @override
  Widget build(BuildContext context) {
    final media = MediaQuery.of(context);
    final double keyboard = _typing ? media.size.height * _keyboardShare : 0;
    return Stack(
      fit: StackFit.passthrough,
      children: [
        Focus(
          canRequestFocus: false,
          skipTraversal: true,
          onKeyEvent: _onKey,
          child: MediaQuery(
            data: media.copyWith(
              viewInsets: media.viewInsets.copyWith(
                bottom: math.max(media.viewInsets.bottom, keyboard),
              ),
            ),
            child: widget.child,
          ),
        ),
        Positioned.fill(
          child: IgnorePointer(
            child: RepaintBoundary(
              child: CustomPaint(
                key: const ValueKey('tv_focus_ring'),
                painter: _RingPainter(_ring),
              ),
            ),
          ),
        ),
      ],
    );
  }
}

class _RingPainter extends CustomPainter {
  _RingPainter(this.ring) : super(repaint: ring);

  final ValueNotifier<RRect?> ring;

  @override
  void paint(Canvas canvas, Size size) {
    final target = ring.value;
    if (target == null) return;
    // A row as wide as the screen would push the ring off it.
    final outer = target.inflate(3).outerRect.intersect(
      (Offset.zero & size).deflate(2),
    );
    if (outer.isEmpty) return;
    final shape = RRect.fromRectAndCorners(
      outer,
      topLeft: target.tlRadius + const Radius.circular(3),
      topRight: target.trRadius + const Radius.circular(3),
      bottomLeft: target.blRadius + const Radius.circular(3),
      bottomRight: target.brRadius + const Radius.circular(3),
    );
    final stroke = Paint()
      ..style = PaintingStyle.stroke
      ..isAntiAlias = true;
    // The dark edge keeps the ring visible around the near-white buttons.
    canvas.drawRRect(
      shape,
      stroke
        ..strokeWidth = 6
        ..color = const Color(0xCC0B0D14),
    );
    canvas.drawRRect(
      shape,
      stroke
        ..strokeWidth = 3
        ..color = kTvFocusColor,
    );
  }

  @override
  bool shouldRepaint(_RingPainter old) => old.ring != ring;
}
