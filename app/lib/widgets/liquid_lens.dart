import 'dart:ui' as ui;

import 'package:flutter/foundation.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter/widgets.dart';

/// Loads the glass shader once for the whole app.
///
/// Stays null where the renderer cannot run shaders on a backdrop (Skia, and
/// widget tests); callers then keep the plain blurred glass.
class LiquidGlassProgram {
  LiquidGlassProgram._();

  static final ValueNotifier<ui.FragmentProgram?> _program = ValueNotifier(
    null,
  );
  static bool _requested = false;

  static ValueListenable<ui.FragmentProgram?> get instance {
    if (!_requested && ui.ImageFilter.isShaderFilterSupported) {
      _requested = true;
      _load();
    }
    return _program;
  }

  static Future<void> _load() async {
    try {
      _program.value = await ui.FragmentProgram.fromAsset(
        'shaders/liquid_glass.frag',
      );
    } catch (e) {
      debugPrint('Liquid glass shader unavailable: $e');
    }
  }
}

/// How a piece of glass bends and tints what is behind it. Lengths are in
/// logical pixels.
@immutable
class LensOptics {
  const LensOptics({
    required this.radius,
    this.bevel = 16,
    this.bend = 24,
    this.zoom = 1,
    this.dispersion = 0,
    this.light = 1,
    this.tint = const Color(0x00000000),
  });

  final double radius;
  final double bevel;
  final double bend;
  final double zoom;
  final double dispersion;
  final double light;
  final Color tint;

  @override
  bool operator ==(Object other) =>
      other is LensOptics &&
      other.radius == radius &&
      other.bevel == bevel &&
      other.bend == bend &&
      other.zoom == zoom &&
      other.dispersion == dispersion &&
      other.light == light &&
      other.tint == tint;

  @override
  int get hashCode =>
      Object.hash(radius, bevel, bend, zoom, dispersion, light, tint);
}

/// Refracts whatever is already painted behind its own bounds. Draws nothing
/// else, so stack it under the content that sits on the glass.
class LiquidLens extends LeafRenderObjectWidget {
  const LiquidLens({
    super.key,
    required this.program,
    required this.optics,
    this.backdrop,
    this.fadeColor = const Color(0x00000000),
  });

  final ui.FragmentProgram program;
  final LensOptics optics;

  /// Applied to the backdrop before the lens reads it, such as a blur.
  final ui.ImageFilter? backdrop;

  /// Plain fill shown instead of the glass while an ancestor fades.
  final Color fadeColor;

  @override
  RenderObject createRenderObject(BuildContext context) =>
      _RenderLiquidLens(program, optics, backdrop, fadeColor);

  @override
  void updateRenderObject(
    BuildContext context,
    _RenderLiquidLens renderObject,
  ) {
    renderObject
      ..program = program
      ..optics = optics
      ..backdrop = backdrop
      ..fadeColor = fadeColor;
  }
}

class _RenderLiquidLens extends RenderBox {
  _RenderLiquidLens(this._program, this._optics, this._backdrop, this._fade);

  ui.ImageFilter? _backdrop;
  set backdrop(ui.ImageFilter? value) {
    if (value == _backdrop) return;
    _backdrop = value;
    markNeedsPaint();
  }

  Color _fade;
  set fadeColor(Color value) {
    if (value == _fade) return;
    _fade = value;
    markNeedsPaint();
  }

  ui.FragmentProgram _program;
  set program(ui.FragmentProgram value) {
    if (identical(value, _program)) return;
    _program = value;
    _shader?.dispose();
    _shader = null;
    markNeedsPaint();
  }

  LensOptics _optics;
  set optics(LensOptics value) {
    if (value == _optics) return;
    _optics = value;
    markNeedsPaint();
  }

  ui.FragmentShader? _shader;

  @override
  bool get sizedByParent => true;

  @override
  Size computeDryLayout(BoxConstraints constraints) => constraints.biggest;

  @override
  bool get alwaysNeedsCompositing => true;

  @override
  void paint(PaintingContext context, Offset offset) {
    if (size.isEmpty) return;
    final lens = (layer as _LensLayer?) ?? _LensLayer();
    lens
      ..shader = _shader ??= _program.fragmentShader()
      ..optics = _optics
      ..backdrop = _backdrop
      ..fadeColor = _fade
      ..bounds = offset & size;
    layer = lens;
    final radius = Radius.circular(_optics.radius);
    context.pushClipRRect(
      true,
      offset,
      Offset.zero & size,
      RRect.fromRectAndRadius(Offset.zero & size, radius),
      (context, offset) => context.addLayer(lens),
    );
  }

  @override
  void dispose() {
    _shader?.dispose();
    super.dispose();
  }
}

/// The shader needs its position on screen in physical pixels. That changes
/// when an ancestor scrolls or animates without repainting the glass, so it is
/// read from the layer tree every frame.
class _LensLayer extends ContainerLayer {
  late ui.FragmentShader shader;
  late LensOptics optics;
  late Rect bounds;
  ui.ImageFilter? backdrop;
  Color fadeColor = const Color(0x00000000);
  final LayerHandle<_EngineHolder> _blur = LayerHandle();

  @override
  bool get alwaysNeedsAddToScene => true;

  @override
  void dispose() {
    _blur.layer = null;
    super.dispose();
  }

  // A fading or masked ancestor renders offscreen, where backdrop reads come
  // back misplaced or blank and flash. Until it is opaque, paint plainly.
  bool _drawnOffscreen() {
    for (ContainerLayer? l = parent; l != null; l = l.parent) {
      if (l is OpacityLayer && (l.alpha ?? 255) < 255 ||
          l is ShaderMaskLayer ||
          l is ColorFilterLayer ||
          l is ImageFilterLayer) {
        return true;
      }
    }
    return false;
  }

  void _addFadePanel(ui.SceneBuilder builder) {
    if (fadeColor.a == 0) return;
    final recorder = ui.PictureRecorder();
    Canvas(recorder).drawRRect(
      RRect.fromRectAndRadius(bounds, Radius.circular(optics.radius)),
      Paint()..color = fadeColor,
    );
    final picture = recorder.endRecording();
    builder.addPicture(Offset.zero, picture);
    picture.dispose();
  }

  Matrix4 _transformToScreen() {
    final ancestors = <ContainerLayer>[];
    for (ContainerLayer? l = parent; l != null; l = l.parent) {
      ancestors.add(l);
    }
    final transform = Matrix4.identity();
    for (int i = ancestors.length - 1; i >= 0; i--) {
      ancestors[i].applyTransform(i == 0 ? this : ancestors[i - 1], transform);
    }
    return transform;
  }

  @override
  void addToScene(ui.SceneBuilder builder) {
    if (_drawnOffscreen()) {
      _addFadePanel(builder);
      addChildrenToScene(builder);
      return;
    }
    final filter = backdrop;
    if (filter != null) {
      // A sibling, so the lens below reads the filtered result.
      final holder = _blur.layer ??= _EngineHolder();
      holder.engine = builder.pushBackdropFilter(
        filter,
        oldLayer: holder.engine,
      );
      builder.pop();
    }
    final transform = _transformToScreen();
    final rect = MatrixUtils.transformRect(transform, bounds);
    final double scale = bounds.width == 0 ? 1 : rect.width / bounds.width;
    final values = <double>[
      rect.left,
      rect.top,
      rect.width,
      rect.height,
      optics.radius * scale,
      optics.bevel * scale,
      optics.bend * scale,
      optics.zoom,
      optics.dispersion * scale,
      optics.light,
      optics.tint.r,
      optics.tint.g,
      optics.tint.b,
      optics.tint.a,
    ];
    for (int i = 0; i < values.length; i++) {
      // Slots 0 and 1 are the backdrop size, which the engine fills in.
      shader.setFloat(i + 2, values[i]);
    }
    engineLayer = builder.pushBackdropFilter(
      ui.ImageFilter.shader(shader),
      oldLayer: engineLayer as ui.BackdropFilterEngineLayer?,
    );
    addChildrenToScene(builder);
    builder.pop();
  }
}

/// Keeps the blur's engine layer alive between frames, so it is reused.
class _EngineHolder extends Layer {
  ui.BackdropFilterEngineLayer? get engine =>
      engineLayer as ui.BackdropFilterEngineLayer?;
  set engine(ui.BackdropFilterEngineLayer value) => engineLayer = value;

  @override
  void addToScene(ui.SceneBuilder builder) {}
}
