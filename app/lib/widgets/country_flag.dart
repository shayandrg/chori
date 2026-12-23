import 'package:flutter/material.dart';

import '../models/models.dart';

/// One line of text after the flag of [country], a two-letter code, or after
/// the flags of every country on a [path]. Without a known country it is just
/// the text.
class FlagText extends StatelessWidget {
  const FlagText(
    this.text, {
    super.key,
    this.country = '',
    this.path = const [],
    this.style,
  });

  final String text;
  final String country;
  final List<String> path;
  final TextStyle? style;

  @override
  Widget build(BuildContext context) {
    final stops = path.length > 1
        ? path
        : [if (countryFlag(country).isNotEmpty) country];
    return Text.rich(
      TextSpan(
        children: [
          for (final (i, stop) in stops.indexed) ...[
            if (i > 0) const TextSpan(text: ' › ', semanticsLabel: ' to '),
            if (countryFlag(stop) case final flag when flag.isNotEmpty)
              TextSpan(
                text: flag,
                semanticsLabel: stop,
                style: const TextStyle(fontFamily: 'TorCountryFlags'),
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

/// The flag of [country] alone. Nothing without a known country.
class CountryFlag extends StatelessWidget {
  const CountryFlag(this.country, {super.key, this.size = 18});

  final String country;
  final double size;

  @override
  Widget build(BuildContext context) {
    final flag = countryFlag(country);
    if (flag.isEmpty) return const SizedBox.shrink();
    return Text(
      flag,
      semanticsLabel: country,
      textScaler: TextScaler.noScaling,
      style: TextStyle(
        fontFamily: 'TorCountryFlags',
        fontSize: size,
        height: 1,
        // Keeps the white part of a flag apart from a white box.
        shadows: const [Shadow(color: Color(0x66000000), blurRadius: 1.5)],
      ),
    );
  }
}
