import 'package:flutter/material.dart';

import '../models/models.dart';

/// One line of text after the flag of [country], a two-letter code. Without a
/// known country it is just the text.
class FlagText extends StatelessWidget {
  const FlagText(this.text, {super.key, this.country = '', this.style});

  final String text;
  final String country;
  final TextStyle? style;

  @override
  Widget build(BuildContext context) {
    final flag = countryFlag(country);
    return Text.rich(
      TextSpan(
        children: [
          if (flag.isNotEmpty) ...[
            TextSpan(
              text: flag,
              semanticsLabel: country,
              style: const TextStyle(fontFamily: 'TorCountryFlags'),
            ),
            const TextSpan(text: '  '),
          ],
          TextSpan(text: text),
        ],
      ),
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      style: style,
    );
  }
}
