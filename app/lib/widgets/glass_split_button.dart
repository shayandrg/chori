import 'dart:math' as math;

import 'package:flutter/material.dart';

import '../theme/app_theme.dart';
import 'glass.dart';

/// A liquid glass split button built on [GlassButtonShell] with a primary
/// action on the left and a separated arrow on the right that opens a
/// [GlassMenu] of secondary actions.
class GlassSplitButton extends StatefulWidget {
  const GlassSplitButton({
    super.key,
    this.buttonKey,
    this.menuKey,
    required this.label,
    this.icon,
    required this.onPressed,
    required this.menuItems,
    this.menuEnabled = true,
    this.surface = GlassButtonSurface.lens,
    this.shadow = false,
    this.menuTooltip = 'More options',
    this.radius = 10,
    this.minHeight = 44,
    this.padding = const EdgeInsets.symmetric(horizontal: 14),
    this.arrowWidth = 36,
    this.menuMinWidth = 200,
    this.menuMaxWidth = 280,
    this.alignMenuEnd = false,
  });

  final Key? buttonKey;
  final Key? menuKey;
  final String label;
  final IconData? icon;
  final VoidCallback? onPressed;
  final List<GlassMenuItem<VoidCallback>> menuItems;
  final bool menuEnabled;
  final GlassButtonSurface surface;
  final bool shadow;
  final String menuTooltip;

  /// Corner radius; defaults to `10` to match route rows and method tiles.
  final double radius;
  final double minHeight;
  final EdgeInsetsGeometry padding;
  final double arrowWidth;
  final double menuMinWidth;
  final double menuMaxWidth;
  final bool alignMenuEnd;

  @override
  State<GlassSplitButton> createState() => _GlassSplitButtonState();
}

class _GlassSplitButtonState extends State<GlassSplitButton> {
  final GlobalKey _rootKey = GlobalKey();

  Future<void> _openMenu() async {
    if (!widget.menuEnabled || widget.menuItems.isEmpty) return;
    final box = _rootKey.currentContext?.findRenderObject() as RenderBox?;
    final overlay =
        Overlay.maybeOf(context)?.context.findRenderObject() as RenderBox?;
    if (box == null || overlay == null) return;

    final rect = box.localToGlobal(Offset.zero, ancestor: overlay) & box.size;
    final double overlayW = overlay.size.width;
    final double anchorX = widget.alignMenuEnd ? rect.right : rect.left;
    final double top = rect.bottom + 6;
    final position = RelativeRect.fromLTRB(
      anchorX,
      top,
      overlayW - anchorX,
      0,
    );

    final action = await showMenu<VoidCallback>(
      context: context,
      position: position,
      constraints: BoxConstraints(
        minWidth: math.min(widget.menuMinWidth, overlayW - 32),
        maxWidth: math.min(widget.menuMaxWidth, overlayW - 24),
      ),
      color: Colors.transparent,
      surfaceTintColor: Colors.transparent,
      shadowColor: Colors.transparent,
      elevation: 0,
      menuPadding: EdgeInsets.zero,
      shape: kGlassMenuShape,
      items: [GlassMenu<VoidCallback>(items: widget.menuItems)],
    );
    action?.call();
  }

  @override
  Widget build(BuildContext context) {
    final p = ChoriTheme.paletteOf(context);
    final bool solid = glassIsSolid(context);
    final bool dark = Theme.of(context).brightness == Brightness.dark;
    final bool primaryEnabled = widget.onPressed != null;
    final bool menuEnabled = widget.menuEnabled && widget.menuItems.isNotEmpty;
    final bool compact = widget.minHeight <= 34;
    final double iconSize = compact ? 15 : 16;
    final double arrowSize = compact ? 16 : 18;
    final double gap = compact ? 5 : 6;
    final Color ink = p.ink;
    final Color fg = primaryEnabled ? ink : ink.withValues(alpha: 0.42);
    final Color arrowFg = menuEnabled ? ink : ink.withValues(alpha: 0.42);
    final Color separator = solid
        ? p.border
        : (dark ? const Color(0x26FFFFFF) : const Color(0x1F000000));
    final TextStyle? labelStyle = Theme.of(context).textTheme.labelLarge
        ?.copyWith(
          color: fg,
          fontSize: compact ? 13 : null,
          fontWeight: FontWeight.w500,
        );
    final overlayColor = glassOverlay(context);
    final double sepInset = (widget.minHeight * 0.22).roundToDouble();

    return GlassButtonShell(
      key: _rootKey,
      surface: widget.surface,
      radius: widget.radius,
      minHeight: widget.minHeight,
      shadow: widget.shadow,
      child: IntrinsicHeight(
        child: Row(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Flexible(
              child: Semantics(
                button: true,
                enabled: primaryEnabled,
                child: InkWell(
                  key: widget.buttonKey,
                  mouseCursor: primaryEnabled
                      ? SystemMouseCursors.click
                      : SystemMouseCursors.basic,
                  overlayColor: overlayColor,
                  onTap: widget.onPressed,
                  child: Padding(
                    padding: widget.padding,
                    child: Row(
                      mainAxisSize: MainAxisSize.min,
                      mainAxisAlignment: MainAxisAlignment.center,
                      children: [
                        if (widget.icon case final IconData leadingIcon) ...[
                          Icon(leadingIcon, size: iconSize, color: fg),
                          SizedBox(width: gap),
                        ],
                        Flexible(
                          child: Text(
                            widget.label,
                            maxLines: 1,
                            softWrap: false,
                            overflow: TextOverflow.ellipsis,
                            style: labelStyle,
                          ),
                        ),
                      ],
                    ),
                  ),
                ),
              ),
            ),
            Padding(
              padding: EdgeInsets.symmetric(vertical: sepInset),
              child: Container(width: 1, color: separator),
            ),
            Tooltip(
              message: widget.menuTooltip,
              child: Semantics(
                button: true,
                enabled: menuEnabled,
                label: widget.menuTooltip,
                excludeSemantics: true,
                child: InkWell(
                  key: widget.menuKey,
                  mouseCursor: menuEnabled
                      ? SystemMouseCursors.click
                      : SystemMouseCursors.basic,
                  overlayColor: overlayColor,
                  onTap: menuEnabled ? _openMenu : null,
                  child: SizedBox(
                    width: widget.arrowWidth,
                    child: Icon(
                      Icons.keyboard_arrow_down_rounded,
                      size: arrowSize,
                      color: arrowFg,
                    ),
                  ),
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}
