import 'dart:convert';
import 'dart:typed_data';

/// Minimal ISO/IEC 18004 QR code encoder (byte mode, EC levels L & M, versions 1–40).
/// Zero external dependencies so builds work identically offline across desktop and mobile.
class QrMatrix {
  const QrMatrix({
    required this.version,
    required this.size,
    required this.modules,
  });

  final int version;
  final int size;
  final List<List<bool>> modules;

  bool isDark(int row, int col) => modules[row][col];

  /// Encodes [text] as UTF-8 bytes into the smallest fitting QR version.
  /// Prefers error correction level M when capacity allows, falling back to L.
  /// Throws [ArgumentError] if the payload exceeds QR Version 40 capacity (2,953 bytes).
  static QrMatrix encode(String text) {
    final data = utf8.encode(text);
    final chosen = _pickVersion(data.length);
    if (chosen == null) {
      throw ArgumentError(
        'QR payload too large (${data.length} bytes; max 2953 bytes)',
      );
    }
    return _build(data, chosen.version, chosen.ecLevel);
  }

  /// Exposes total codewords (data + EC) for table validation tests.
  static List<int> debugTableCodewordTotals(String level) {
    final table = level == 'L' ? _tableL : _tableM;
    return [
      for (final row in table) row[0] + (row[2] + row[4]) * row[1],
    ];
  }
}

enum _EcLevel { l, m }

class _QrSpec {
  const _QrSpec(this.version, this.ecLevel);
  final int version;
  final _EcLevel ecLevel;
}

// Each entry: [totalDataCodewords, ecCodewordsPerBlock, group1Blocks, group1DataCw, group2Blocks, group2DataCw]
// Source: ISO/IEC 18004 Table 9 (Error Correction Level M & L).
const List<List<int>> _tableM = [
  // v1..v10
  [16, 10, 1, 16, 0, 0],
  [28, 16, 1, 28, 0, 0],
  [44, 26, 1, 44, 0, 0],
  [64, 18, 2, 32, 0, 0],
  [86, 24, 2, 43, 0, 0],
  [108, 16, 4, 27, 0, 0],
  [124, 18, 4, 31, 0, 0],
  [154, 22, 2, 38, 2, 39],
  [182, 22, 3, 36, 2, 37],
  [216, 26, 4, 43, 1, 44],
  // v11..v20
  [254, 30, 1, 50, 4, 51],
  [290, 22, 6, 36, 2, 37],
  [334, 22, 8, 37, 1, 38],
  [365, 24, 4, 40, 5, 41],
  [415, 24, 5, 41, 5, 42],
  [453, 28, 7, 45, 3, 46],
  [507, 28, 10, 46, 1, 47],
  [563, 26, 9, 43, 4, 44],
  [627, 26, 3, 44, 11, 45],
  [669, 26, 3, 41, 13, 42],
  // v21..v30
  [714, 26, 17, 42, 0, 0],
  [782, 28, 17, 46, 0, 0],
  [860, 28, 4, 47, 14, 48],
  [914, 28, 6, 45, 14, 46],
  [1000, 28, 8, 47, 13, 48],
  [1062, 28, 19, 46, 4, 47],
  [1128, 28, 22, 45, 3, 46],
  [1193, 28, 3, 45, 23, 46],
  [1267, 28, 21, 45, 7, 46],
  [1373, 28, 19, 47, 10, 48],
  // v31..v40
  [1455, 28, 2, 46, 29, 47],
  [1541, 28, 10, 46, 23, 47],
  [1631, 28, 14, 46, 21, 47],
  [1725, 28, 14, 46, 23, 47],
  [1812, 28, 12, 47, 26, 48],
  [1914, 28, 6, 47, 34, 48],
  [1992, 28, 29, 46, 14, 47],
  [2102, 28, 13, 46, 32, 47],
  [2216, 28, 40, 47, 7, 48],
  [2334, 28, 18, 47, 31, 48],
];

const List<List<int>> _tableL = [
  // v1..v10
  [19, 7, 1, 19, 0, 0],
  [34, 10, 1, 34, 0, 0],
  [55, 15, 1, 55, 0, 0],
  [80, 20, 1, 80, 0, 0],
  [108, 26, 1, 108, 0, 0],
  [136, 18, 2, 68, 0, 0],
  [156, 20, 2, 78, 0, 0],
  [194, 24, 2, 97, 0, 0],
  [232, 30, 2, 116, 0, 0],
  [274, 18, 2, 68, 2, 69],
  // v11..v20
  [324, 20, 4, 81, 0, 0],
  [370, 24, 2, 92, 2, 93],
  [428, 26, 4, 107, 0, 0],
  [461, 30, 3, 115, 1, 116],
  [523, 22, 5, 87, 1, 88],
  [589, 24, 5, 98, 1, 99],
  [647, 28, 1, 107, 5, 108],
  [721, 30, 5, 120, 1, 121],
  [795, 28, 3, 113, 4, 114],
  [861, 28, 3, 107, 5, 108],
  // v21..v30
  [932, 28, 4, 116, 4, 117],
  [1006, 28, 2, 111, 7, 112],
  [1094, 30, 4, 121, 5, 122],
  [1174, 30, 6, 117, 4, 118],
  [1276, 26, 8, 106, 4, 107],
  [1370, 28, 10, 114, 2, 115],
  [1468, 30, 8, 122, 4, 123],
  [1531, 30, 3, 117, 10, 118],
  [1631, 30, 7, 116, 7, 117],
  [1735, 30, 5, 115, 10, 116],
  // v31..v40
  [1843, 30, 13, 115, 3, 116],
  [1955, 30, 17, 115, 0, 0],
  [2071, 30, 17, 115, 1, 116],
  [2191, 30, 13, 115, 6, 116],
  [2306, 30, 12, 121, 7, 122],
  [2434, 30, 6, 121, 14, 122],
  [2566, 30, 17, 122, 4, 123],
  [2702, 30, 4, 122, 18, 123],
  [2812, 30, 20, 117, 4, 118],
  [2956, 30, 19, 118, 6, 119],
];

// Alignment pattern center coordinates for versions 1..40 (ISO/IEC 18004 Annex E).
const List<List<int>> _alignmentCoords = [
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

_QrSpec? _pickVersion(int byteLen) {
  for (int v = 1; v <= 40; v++) {
    final lenBits = v <= 9 ? 8 : 16;
    final capBits = _tableM[v - 1][0] * 8;
    if (4 + lenBits + byteLen * 8 <= capBits) {
      return _QrSpec(v, _EcLevel.m);
    }
  }
  for (int v = 1; v <= 40; v++) {
    final lenBits = v <= 9 ? 8 : 16;
    final capBits = _tableL[v - 1][0] * 8;
    if (4 + lenBits + byteLen * 8 <= capBits) {
      return _QrSpec(v, _EcLevel.l);
    }
  }
  return null;
}

QrMatrix _build(List<int> data, int version, _EcLevel ecLevel) {
  final spec = (ecLevel == _EcLevel.m ? _tableM : _tableL)[version - 1];
  final totalDataCw = spec[0];
  final ecCwPerBlock = spec[1];
  final g1Blocks = spec[2];
  final g1DataCw = spec[3];
  final g2Blocks = spec[4];
  final g2DataCw = spec[5];

  final dataCodewords = _encodeDataCodewords(data, version, totalDataCw);
  final interleaved = _interleaveWithEc(
    dataCodewords,
    ecCwPerBlock,
    g1Blocks,
    g1DataCw,
    g2Blocks,
    g2DataCw,
  );

  final size = 17 + version * 4;
  final base = List.generate(size, (_) => List<bool>.filled(size, false));
  final isFunc = List.generate(size, (_) => List<bool>.filled(size, false));

  void setFunc(int r, int c, bool dark) {
    base[r][c] = dark;
    isFunc[r][c] = true;
  }

  // Finder patterns + separators
  void placeFinder(int top, int left) {
    for (int dr = -1; dr <= 7; dr++) {
      for (int dc = -1; dc <= 7; dc++) {
        final r = top + dr;
        final c = left + dc;
        if (r < 0 || r >= size || c < 0 || c >= size) continue;
        final inOuter = dr >= 0 && dr <= 6 && dc >= 0 && dc <= 6;
        if (!inOuter) {
          setFunc(r, c, false);
        } else {
          final dark =
              dr == 0 ||
              dr == 6 ||
              dc == 0 ||
              dc == 6 ||
              (dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4);
          setFunc(r, c, dark);
        }
      }
    }
  }

  placeFinder(0, 0);
  placeFinder(0, size - 7);
  placeFinder(size - 7, 0);

  // Timing patterns
  for (int i = 8; i < size - 8; i++) {
    setFunc(6, i, i.isEven);
    setFunc(i, 6, i.isEven);
  }

  // Alignment patterns (skip only the 3 finder corners; patterns on timing lines are required).
  final coords = _alignmentCoords[version - 1];
  for (final cy in coords) {
    for (final cx in coords) {
      final inTopLeft = cy <= 8 && cx <= 8;
      final inTopRight = cy <= 8 && cx >= size - 8;
      final inBottomLeft = cy >= size - 8 && cx <= 8;
      if (inTopLeft || inTopRight || inBottomLeft) continue;
      for (int dr = -2; dr <= 2; dr++) {
        for (int dc = -2; dc <= 2; dc++) {
          final dark =
              dr == -2 || dr == 2 || dc == -2 || dc == 2 || (dr == 0 && dc == 0);
          setFunc(cy + dr, cx + dc, dark);
        }
      }
    }
  }

  // Reserve format info modules
  for (int i = 0; i <= 8; i++) {
    if (i != 6) {
      isFunc[8][i] = true;
      isFunc[i][8] = true;
    }
  }
  for (int i = 0; i < 8; i++) {
    isFunc[8][size - 1 - i] = true;
    isFunc[size - 1 - i][8] = true;
  }
  // Dark module
  setFunc(size - 8, 8, true);

  // Version info (versions 7+)
  if (version >= 7) {
    final vBits = _versionInfoBits(version);
    for (int i = 0; i < 18; i++) {
      final bit = ((vBits >> i) & 1) == 1;
      final a = size - 11 + (i % 3);
      final b = i ~/ 3;
      setFunc(b, a, bit);
      setFunc(a, b, bit);
    }
  }

  // Place interleaved data + EC bits
  int bitIdx = 0;
  final totalBits = interleaved.length * 8;
  bool upward = true;
  for (int right = size - 1; right >= 1; right -= 2) {
    if (right == 6) right = 5;
    for (int step = 0; step < size; step++) {
      final r = upward ? (size - 1 - step) : step;
      for (int dx = 0; dx < 2; dx++) {
        final c = right - dx;
        if (isFunc[r][c]) continue;
        bool dark = false;
        if (bitIdx < totalBits) {
          final byte = interleaved[bitIdx >> 3];
          dark = ((byte >> (7 - (bitIdx & 7))) & 1) == 1;
        }
        base[r][c] = dark;
        bitIdx++;
      }
    }
    upward = !upward;
  }

  // Evaluate all 8 mask patterns and keep lowest penalty score.
  List<List<bool>>? best;
  int bestPenalty = 1 << 30;
  for (int mask = 0; mask < 8; mask++) {
    final cand = List.generate(size, (r) => List<bool>.from(base[r]));
    for (int r = 0; r < size; r++) {
      for (int c = 0; c < size; c++) {
        if (!isFunc[r][c] && _maskBit(mask, r, c)) {
          cand[r][c] = !cand[r][c];
        }
      }
    }
    _drawFormatInfo(cand, ecLevel, mask);
    final penalty = _penaltyScore(cand);
    if (penalty < bestPenalty) {
      bestPenalty = penalty;
      best = cand;
    }
  }

  return QrMatrix(version: version, size: size, modules: best!);
}

Uint8List _encodeDataCodewords(List<int> data, int version, int totalDataCw) {
  final bits = <int>[];
  void writeBits(int value, int count) {
    for (int i = count - 1; i >= 0; i--) {
      bits.add((value >> i) & 1);
    }
  }

  // Mode indicator: byte mode (0100)
  writeBits(0x4, 4);
  // Character count indicator
  writeBits(data.length, version <= 9 ? 8 : 16);
  // Payload bytes
  for (final b in data) {
    writeBits(b, 8);
  }
  // Terminator (up to 4 zero bits)
  final maxBits = totalDataCw * 8;
  final rem = maxBits - bits.length;
  for (int i = 0; i < (rem < 4 ? rem : 4); i++) {
    bits.add(0);
  }
  // Pad to byte boundary
  while (bits.length % 8 != 0) {
    bits.add(0);
  }

  final out = Uint8List(totalDataCw);
  int cwCount = bits.length ~/ 8;
  for (int i = 0; i < cwCount; i++) {
    int val = 0;
    for (int b = 0; b < 8; b++) {
      val = (val << 1) | bits[i * 8 + b];
    }
    out[i] = val;
  }
  // Pad codewords 0xEC, 0x11
  for (int i = cwCount; i < totalDataCw; i++) {
    out[i] = ((i - cwCount).isEven) ? 0xEC : 0x11;
  }
  return out;
}

Uint8List _interleaveWithEc(
  Uint8List dataCw,
  int ecCwPerBlock,
  int g1Blocks,
  int g1DataCw,
  int g2Blocks,
  int g2DataCw,
) {
  final gen = _rsGeneratorPoly(ecCwPerBlock);
  final dataBlocks = <Uint8List>[];
  final ecBlocks = <Uint8List>[];

  int offset = 0;
  for (int i = 0; i < g1Blocks; i++) {
    final blk = Uint8List.sublistView(dataCw, offset, offset + g1DataCw);
    offset += g1DataCw;
    dataBlocks.add(blk);
    ecBlocks.add(_rsComputeRemainder(blk, gen));
  }
  for (int i = 0; i < g2Blocks; i++) {
    final blk = Uint8List.sublistView(dataCw, offset, offset + g2DataCw);
    offset += g2DataCw;
    dataBlocks.add(blk);
    ecBlocks.add(_rsComputeRemainder(blk, gen));
  }

  final totalBlocks = g1Blocks + g2Blocks;
  final maxDataLen = g2Blocks > 0 ? g2DataCw : g1DataCw;
  final out = Uint8List(dataCw.length + totalBlocks * ecCwPerBlock);
  int pos = 0;
  for (int i = 0; i < maxDataLen; i++) {
    for (final blk in dataBlocks) {
      if (i < blk.length) out[pos++] = blk[i];
    }
  }
  for (int i = 0; i < ecCwPerBlock; i++) {
    for (final ec in ecBlocks) {
      out[pos++] = ec[i];
    }
  }
  return out;
}

// GF(256) with primitive polynomial x^8 + x^4 + x^3 + x^2 + 1 (0x11D).
int _gfMul(int a, int b) {
  int res = 0;
  for (int i = 0; i < 8; i++) {
    if ((b & 1) != 0) res ^= a;
    final hi = a & 0x80;
    a = (a << 1) & 0xFF;
    if (hi != 0) a ^= 0x1D;
    b >>= 1;
  }
  return res;
}

Uint8List _rsGeneratorPoly(int degree) {
  var poly = Uint8List(degree);
  poly[degree - 1] = 1;
  int root = 1;
  for (int i = 0; i < degree; i++) {
    for (int j = 0; j < degree; j++) {
      poly[j] = _gfMul(poly[j], root);
      if (j + 1 < degree) poly[j] ^= poly[j + 1];
    }
    root = _gfMul(root, 2);
  }
  return poly;
}

Uint8List _rsComputeRemainder(Uint8List data, Uint8List gen) {
  final rem = Uint8List(gen.length);
  for (final byte in data) {
    final factor = byte ^ rem[0];
    for (int i = 0; i < rem.length - 1; i++) {
      rem[i] = rem[i + 1];
    }
    rem[rem.length - 1] = 0;
    for (int i = 0; i < gen.length; i++) {
      rem[i] ^= _gfMul(gen[i], factor);
    }
  }
  return rem;
}

int _formatInfoBits(_EcLevel ecLevel, int mask) {
  // Format indicator bits: L = 01 (1), M = 00 (0)
  final ecBits = ecLevel == _EcLevel.m ? 0 : 1;
  final data = (ecBits << 3) | mask;
  int rem = data;
  for (int i = 0; i < 10; i++) {
    rem = (rem << 1) ^ (((rem >> 9) & 1) * 0x537);
  }
  return ((data << 10) | rem) ^ 0x5412;
}

void _drawFormatInfo(List<List<bool>> m, _EcLevel ecLevel, int mask) {
  final size = m.length;
  final bits = _formatInfoBits(ecLevel, mask);

  // First copy (top-left finder), in (row, col) coordinates per ISO/IEC 18004 Fig. 25.
  // Bit 14 (MSB) sits at (8, 0); bit 0 (LSB) sits at (0, 8).
  for (int i = 0; i <= 5; i++) {
    m[i][8] = ((bits >> i) & 1) == 1;
  }
  m[7][8] = ((bits >> 6) & 1) == 1;
  m[8][8] = ((bits >> 7) & 1) == 1;
  m[8][7] = ((bits >> 8) & 1) == 1;
  for (int i = 9; i < 15; i++) {
    m[8][14 - i] = ((bits >> i) & 1) == 1;
  }

  // Second copy: row 8 bits 0..7 from right edge leftward; col 8 bits 8..14 upward from bottom edge.
  for (int i = 0; i < 8; i++) {
    m[8][size - 1 - i] = ((bits >> i) & 1) == 1;
  }
  for (int i = 8; i < 15; i++) {
    m[size - 15 + i][8] = ((bits >> i) & 1) == 1;
  }
}

int _versionInfoBits(int version) {
  int rem = version;
  for (int i = 0; i < 12; i++) {
    rem = (rem << 1) ^ (((rem >> 11) & 1) * 0x1F25);
  }
  return (version << 12) | rem;
}

bool _maskBit(int mask, int r, int c) {
  return switch (mask) {
    0 => (r + c) % 2 == 0,
    1 => r % 2 == 0,
    2 => c % 3 == 0,
    3 => (r + c) % 3 == 0,
    4 => ((r ~/ 2) + (c ~/ 3)) % 2 == 0,
    5 => ((r * c) % 2) + ((r * c) % 3) == 0,
    6 => (((r * c) % 2) + ((r * c) % 3)) % 2 == 0,
    7 => (((r + c) % 2) + ((r * c) % 3)) % 2 == 0,
    _ => false,
  };
}

int _penaltyScore(List<List<bool>> m) {
  final n = m.length;
  int score = 0;

  // Rule 1: adjacent runs of 5+ same color
  for (int r = 0; r < n; r++) {
    int run = 1;
    for (int c = 1; c < n; c++) {
      if (m[r][c] == m[r][c - 1]) {
        run++;
        if (run == 5) {
          score += 3;
        } else if (run > 5) {
          score += 1;
        }
      } else {
        run = 1;
      }
    }
  }
  for (int c = 0; c < n; c++) {
    int run = 1;
    for (int r = 1; r < n; r++) {
      if (m[r][c] == m[r - 1][c]) {
        run++;
        if (run == 5) {
          score += 3;
        } else if (run > 5) {
          score += 1;
        }
      } else {
        run = 1;
      }
    }
  }

  // Rule 2: 2x2 blocks
  for (int r = 0; r < n - 1; r++) {
    for (int c = 0; c < n - 1; c++) {
      final v = m[r][c];
      if (v == m[r][c + 1] && v == m[r + 1][c] && v == m[r + 1][c + 1]) {
        score += 3;
      }
    }
  }

  // Rule 3: finder-like 1:1:3:1:1 patterns
  bool matchAt(int r, int c, int dr, int dc) {
    bool get(int i) => m[r + dr * i][c + dc * i];
    bool isPattern(List<bool> pat) {
      for (int i = 0; i < 11; i++) {
        if (get(i) != pat[i]) return false;
      }
      return true;
    }

    const p1 = [
      true, false, true, true, true, false, true, false, false, false, false,
    ];
    const p2 = [
      false, false, false, false, true, false, true, true, true, false, true,
    ];
    return isPattern(p1) || isPattern(p2);
  }

  for (int r = 0; r < n; r++) {
    for (int c = 0; c <= n - 11; c++) {
      if (matchAt(r, c, 0, 1)) score += 40;
    }
  }
  for (int c = 0; c < n; c++) {
    for (int r = 0; r <= n - 11; r++) {
      if (matchAt(r, c, 1, 0)) score += 40;
    }
  }

  // Rule 4: dark/light balance
  int dark = 0;
  for (int r = 0; r < n; r++) {
    for (int c = 0; c < n; c++) {
      if (m[r][c]) dark++;
    }
  }
  final total = n * n;
  final k = ((dark * 20 - total * 10).abs()) ~/ total;
  score += k * 10;

  return score;
}
