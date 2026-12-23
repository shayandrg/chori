import 'dart:io';

/// The address other devices on the same Wi-Fi or hotspot reach this phone at.
/// Empty without a network. Android does not let the core look this up.
Future<String> androidLanIp() async => pickLanIp({
  for (final card in await NetworkInterface.list(
    type: InternetAddressType.IPv4,
  ))
    if (card.addresses.isNotEmpty) card.name: card.addresses.first.address,
});

/// Picks from interface names and their addresses. Mobile data and VPN
/// interfaces are left out, because no other device reaches those.
String pickLanIp(Map<String, String> cards) {
  for (final kind in ['wlan', 'swlan', 'ap', 'eth', 'rndis', 'usb', 'ncm']) {
    for (final MapEntry(key: name, value: ip) in cards.entries) {
      if (name.startsWith(kind)) return ip;
    }
  }
  return '';
}
