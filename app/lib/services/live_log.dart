import 'core_client.dart';

/// Reads the log line by line. On Linux the VPN runs in a second core, which
/// has a log of its own.
class LiveLog {
  LiveLog(this.clients);

  final Iterable<CoreClient> Function() clients;
  final _places = <CoreClient, ({int next, int run})>{};
  String _newest = '';

  /// The lines since the last call. Throws if no core answers.
  Future<List<String>> next() async {
    final fresh = <String>[];
    var answers = 0;
    Object? failure;
    for (final client in clients()) {
      try {
        final place = _places[client];
        var page = await client.logLines(place?.next ?? 0);
        Iterable<String> lines = page.lines;
        if (place != null && place.run != page.run) {
          // A restarted core starts with lines that were already shown.
          page = await client.logLines(0);
          lines = page.lines.where((line) => line.compareTo(_newest) > 0);
        }
        answers++;
        _places[client] = (next: page.next, run: page.run);
        fresh.addAll(lines);
      } catch (e) {
        failure = e;
      }
    }
    if (answers == 0) throw failure ?? StateError('chori is starting');
    if (answers > 1) fresh.sort();
    if (fresh.isNotEmpty) _newest = fresh.last;
    return fresh;
  }
}
