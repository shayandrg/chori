import 'package:chori_connect/services/qr_encoder.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('encodes short URI and long payload with valid finder patterns', () {
    const uri =
        'vless://11111111-1111-4111-8111-111111111111@104.16.132.229:443?encryption=none&security=tls&sni=cdn.example.com&type=ws&path=%2Fws#Cloudflare%201';
    final qr = QrMatrix.encode(uri);
    expect(qr.size, equals(17 + qr.version * 4));

    // Verify all three 7x7 finder corners match ISO/IEC 18004.
    void checkFinder(int top, int left) {
      for (int dr = 0; dr < 7; dr++) {
        for (int dc = 0; dc < 7; dc++) {
          final want =
              dr == 0 ||
              dr == 6 ||
              dc == 0 ||
              dc == 6 ||
              (dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4);
          expect(
            qr.isDark(top + dr, left + dc),
            equals(want),
            reason: 'finder mismatch at ($top+$dr, $left+$dc)',
          );
        }
      }
    }

    checkFinder(0, 0);
    checkFinder(0, qr.size - 7);
    checkFinder(qr.size - 7, 0);

    // Dark module always at (size - 8, 8).
    expect(qr.isDark(qr.size - 8, 8), isTrue);

    // Both redundant 15-bit format info copies must be bit-for-bit identical and valid BCH.
    int readFormatCopy1() {
      int bits = 0;
      for (int i = 0; i <= 5; i++) {
        if (qr.isDark(i, 8)) bits |= 1 << i;
      }
      if (qr.isDark(7, 8)) bits |= 1 << 6;
      if (qr.isDark(8, 8)) bits |= 1 << 7;
      if (qr.isDark(8, 7)) bits |= 1 << 8;
      for (int i = 9; i < 15; i++) {
        if (qr.isDark(8, 14 - i)) bits |= 1 << i;
      }
      return bits;
    }

    int readFormatCopy2() {
      int bits = 0;
      for (int i = 0; i < 8; i++) {
        if (qr.isDark(8, qr.size - 1 - i)) bits |= 1 << i;
      }
      for (int i = 8; i < 15; i++) {
        if (qr.isDark(qr.size - 15 + i, 8)) bits |= 1 << i;
      }
      return bits;
    }

    final f1 = readFormatCopy1();
    final f2 = readFormatCopy2();
    expect(f1, equals(f2), reason: 'format info copies differ');
    // Unmask and verify BCH(15,5) remainder is 0 (generator 0x537).
    int unmasked = f1 ^ 0x5412;
    for (int i = 14; i >= 10; i--) {
      if (((unmasked >> i) & 1) == 1) unmasked ^= 0x537 << (i - 10);
    }
    expect(unmasked, equals(0), reason: 'invalid format info BCH');

    // Large payload falls back to EC level L up to version 40.
    final large = QrMatrix.encode('a' * 2600);
    expect(large.version, greaterThanOrEqualTo(37));
    expect(large.version, lessThanOrEqualTo(40));

    // Exceeding version 40 throws ArgumentError.
    expect(() => QrMatrix.encode('a' * 3000), throwsArgumentError);
  });

  test('verifies ISO/IEC 18004 free module counts across versions 1..40', () {
    final mTotals = QrMatrix.debugTableCodewordTotals('M');
    final lTotals = QrMatrix.debugTableCodewordTotals('L');
    for (int v = 1; v <= 40; v++) {
      final size = 17 + v * 4;
      final isFunc = List.generate(size, (_) => List<bool>.filled(size, false));
      void mark(int r, int c) {
        if (r >= 0 && r < size && c >= 0 && c < size) isFunc[r][c] = true;
      }

      for (final corner in [
        [0, 0],
        [0, size - 7],
        [size - 7, 0],
      ]) {
        for (int dr = -1; dr <= 7; dr++) {
          for (int dc = -1; dc <= 7; dc++) {
            mark(corner[0] + dr, corner[1] + dc);
          }
        }
      }
      for (int i = 8; i < size - 8; i++) {
        mark(6, i);
        mark(i, 6);
      }
      final coords = _align[v - 1];
      for (final cy in coords) {
        for (final cx in coords) {
          final inTopLeft = cy <= 8 && cx <= 8;
          final inTopRight = cy <= 8 && cx >= size - 8;
          final inBottomLeft = cy >= size - 8 && cx <= 8;
          if (inTopLeft || inTopRight || inBottomLeft) continue;
          for (int dr = -2; dr <= 2; dr++) {
            for (int dc = -2; dc <= 2; dc++) {
              mark(cy + dr, cx + dc);
            }
          }
        }
      }
      for (int i = 0; i <= 8; i++) {
        if (i != 6) {
          mark(8, i);
          mark(i, 8);
        }
      }
      for (int i = 0; i < 8; i++) {
        mark(8, size - 1 - i);
        mark(size - 1 - i, 8);
      }
      mark(size - 8, 8);
      if (v >= 7) {
        for (int i = 0; i < 18; i++) {
          final a = size - 11 + (i % 3);
          final b = i ~/ 3;
          mark(b, a);
          mark(a, b);
        }
      }
      int freeBits = 0;
      for (int r = 0; r < size; r++) {
        for (int c = 0; c < size; c++) {
          if (!isFunc[r][c]) freeBits++;
        }
      }
      final wantCw = freeBits ~/ 8;
      expect(mTotals[v - 1], equals(wantCw), reason: 'tableM mismatch at v$v');
      expect(lTotals[v - 1], equals(wantCw), reason: 'tableL mismatch at v$v');
    }
  });
}

const List<List<int>> _align = [
  [],
  [6, 18],
  [6, 22],
  [6, 26],
  [6, 30],
  [6, 34],
  [6, 22, 38],
  [6, 24, 42],
  [6, 26, 46],
  [6, 28, 50],
  [6, 30, 54],
  [6, 32, 58],
  [6, 34, 62],
  [6, 26, 46, 66],
  [6, 26, 48, 70],
  [6, 26, 50, 74],
  [6, 30, 54, 78],
  [6, 30, 56, 82],
  [6, 30, 58, 86],
  [6, 34, 62, 90],
  [6, 28, 50, 72, 94],
  [6, 26, 50, 74, 98],
  [6, 30, 54, 78, 102],
  [6, 28, 54, 80, 106],
  [6, 32, 58, 84, 110],
  [6, 30, 58, 86, 114],
  [6, 34, 62, 90, 118],
  [6, 26, 50, 74, 98, 122],
  [6, 30, 54, 78, 102, 126],
  [6, 26, 52, 78, 104, 130],
  [6, 30, 56, 82, 108, 134],
  [6, 34, 60, 86, 112, 138],
  [6, 30, 58, 86, 114, 142],
  [6, 34, 62, 90, 118, 146],
  [6, 30, 54, 78, 102, 126, 150],
  [6, 24, 50, 76, 102, 128, 154],
  [6, 28, 54, 80, 106, 132, 158],
  [6, 32, 58, 84, 110, 136, 162],
  [6, 26, 54, 82, 110, 138, 166],
  [6, 30, 58, 86, 114, 142, 170],
];
