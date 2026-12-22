import 'package:chori_connect/models/models.dart';
import 'package:flutter_test/flutter_test.dart';

ProxyChainItem _frag(String id, int bps) => ProxyChainItem(
  index: 100,
  label: id,
  hop: ConfigNode(
    id: id,
    protocol: 'vless',
    remark: id,
    address: '104.16.6.70',
    port: 2087,
    rawUri: 'vless://x@104.16.6.70:2087',
  ),
  hopDelayMs: 700,
  chainDelayMs: 700,
  speedBytesPerSec: bps,
  testedAt: 1,
);

void main() {
  const direct = 7447858; // 7.1 MB/s line

  test('flags MCI-style results: every fragment at tens of KB/s', () {
    final items = [
      _frag('frag-tls-record-48', 51846),
      _frag('frag-tls-sni-split', 23795),
    ];
    expect(throttledFragmentBestSpeed(items, direct), 51846);
  });

  test('leaves Mobinnet-style results alone', () {
    final items = [_frag('frag-tcp-1-3-20-40-5-10', 3162015)];
    expect(throttledFragmentBestSpeed(items, direct), isNull);
  });

  test('does not blame the ISP on a slow line or without data', () {
    final items = [_frag('frag-tls-sni-split', 40000)];
    expect(throttledFragmentBestSpeed(items, 500 * 1024), isNull);
    expect(throttledFragmentBestSpeed(items, 0), isNull);
    expect(throttledFragmentBestSpeed(const [], direct), isNull);
  });

  test('one fast mode is enough to clear the warning', () {
    final items = [
      _frag('frag-tls-sni-split', 20000),
      _frag('frag-tcp-1-3-20-40-5-10', 900 * 1024),
    ];
    expect(throttledFragmentBestSpeed(items, direct), isNull);
  });
}
