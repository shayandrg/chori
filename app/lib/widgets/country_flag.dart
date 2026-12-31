import 'package:flutter/material.dart';

import '../models/country_names.dart';
import 'route_icons.dart';

/// One line of text after the flag of [country], a two-letter code, or after
/// the flags of every country on a [path]. Without a known country it is just
/// the text.
class FlagText extends StatelessWidget {
  const FlagText(
    this.text, {
    super.key,
    this.country = '',
    this.path = const [],
    this.cloudflare = false,
    this.style,
  });

  final String text;
  final String country;
  final List<String> path;

  /// Puts Cloudflare's logo before the flag.
  final bool cloudflare;
  final TextStyle? style;

  @override
  Widget build(BuildContext context) {
    final stops = path.length > 1 ? path : [if (isCountry(country)) country];
    final size =
        style?.fontSize ?? DefaultTextStyle.of(context).style.fontSize ?? 14;
    return Text.rich(
      TextSpan(
        children: [
          if (cloudflare) ...[
            WidgetSpan(
              alignment: PlaceholderAlignment.middle,
              child: CloudflareLogo(width: size * 1.5),
            ),
            TextSpan(text: stops.isEmpty ? '  ' : ' '),
          ],
          for (final (i, stop) in stops.indexed) ...[
            if (i > 0) const TextSpan(text: ' › ', semanticsLabel: ' to '),
            if (isCountry(stop))
              WidgetSpan(
                alignment: PlaceholderAlignment.middle,
                child: CountryFlag(stop, size: size),
              )
            else
              const TextSpan(text: '?', semanticsLabel: 'unknown country'),
          ],
          if (stops.isNotEmpty) const TextSpan(text: '  '),
          TextSpan(text: text),
        ],
      ),
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      style: style,
    );
  }
}

/// The flag of [country] alone, with its name on hover. Nothing without a known
/// country.
class CountryFlag extends StatelessWidget {
  const CountryFlag(this.country, {super.key, this.size = 18});

  final String country;
  final double size;

  /// A picture is 88 pixels wide, and the flag's own square 72.
  static const _shadowRoom = 88 / 72;

  @override
  Widget build(BuildContext context) {
    if (!isCountry(country)) return const SizedBox.shrink();
    final name = countryName(country);
    return Tooltip(
      message: name,
      waitDuration: const Duration(milliseconds: 250),
      excludeFromSemantics: true,
      child: SizedBox.square(
        dimension: size,
        // The picture has a soft shadow around the flag, which may stick out.
        child: OverflowBox(
          maxWidth: size * _shadowRoom,
          maxHeight: size * _shadowRoom,
          child: Image.asset(
            'assets/flags/${country.toLowerCase()}.png',
            width: size * _shadowRoom,
            height: size * _shadowRoom,
            semanticLabel: name,
            filterQuality: FilterQuality.medium,
            gaplessPlayback: true,
          ),
        ),
      ),
    );
  }
}
