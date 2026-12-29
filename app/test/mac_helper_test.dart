import 'package:chori_connect/services/mac_helper.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('A cancelled password prompt says what to do next', () {
    expect(MacHelper.installError(0, ''), isNull);
    expect(
      MacHelper.installError(1, '0:131: execution error: User canceled. (-128)\n'),
      startsWith('VPN mode needs your Mac password once.'),
    );
    expect(
      MacHelper.installError(1, '0:131: execution error: no free group ID (1)\n'),
      'Couldn\'t install the VPN helper: no free group ID',
    );
  });
}
