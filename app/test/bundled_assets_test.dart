import 'dart:io';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:chori_connect/models/country_names.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  test('Every country has a bundled flag', () async {
    final letters = List.generate(26, (i) => String.fromCharCode(65 + i));
    final countries = [
      for (final a in letters)
        for (final b in letters)
          if (isCountry('$a$b')) '$a$b',
    ];
    expect(countries.length, greaterThan(200));
    for (final country in countries) {
      final flag = 'assets/flags/${country.toLowerCase()}.png';
      expect((await rootBundle.load(flag)).lengthInBytes, greaterThan(0));
    }
  });

  test('Nothing on screen comes from the internet', () {
    final remote = RegExp(
      r'Image\.network|NetworkImage|GoogleFonts|NetworkAssetBundle',
    );
    for (final file in Directory('lib').listSync(recursive: true)) {
      if (file is File && file.path.endsWith('.dart')) {
        expect(
          file.readAsStringSync(),
          isNot(contains(remote)),
          reason: file.path,
        );
      }
    }
  });
}
