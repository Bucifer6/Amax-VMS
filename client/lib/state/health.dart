import 'package:flutter/foundation.dart';

import '../api/client.dart'
    show ApiException, HealthSource, errorText, olderServer;
import '../api/health.dart';
import 'board.dart';

/// The home server's health, shared by the top bar's indicator and the
/// System health page so they always agree. It loads at start and again
/// whenever the server says a problem started or cleared, or the media
/// server stopped or came back, and after live events come back from a
/// break. The overview is the truth; events only say when to ask again.
/// Without a [board], as on the Site servers list before the app opens,
/// it checks only when asked.
class HealthWatch extends ChangeNotifier {
  HealthWatch(this.source, this.board) {
    final b = board;
    if (b == null) return;
    _seen = b.healthVersion;
    b.addListener(_onBoard);
  }

  final HealthSource source;
  final Board? board;

  /// The latest overview; kept when checking again fails, so the page
  /// still shows what was last known.
  HealthOverview? overview;

  /// Why the last check failed; null when it worked.
  String? error;

  /// The server is older than 0.19 and has no health overview.
  bool missing = false;

  /// The last check got no answer at all: the server could not be
  /// reached, or did not answer in time. False when it answered with an
  /// error.
  bool unreachable = false;

  /// True while a check runs.
  bool loading = false;

  int _seen = 0;
  bool _disposed = false;
  Future<void>? _running;
  Future<void>? _again;

  void _onBoard() {
    final b = board!;
    if (b.healthVersion == _seen) return;
    _seen = b.healthVersion;
    refresh();
  }

  /// Checks the server's health. One check runs at a time: asking while
  /// one runs runs one more after it, which the callers share, so a burst
  /// of events costs two checks at most.
  Future<void> refresh() {
    final running = _running;
    if (running != null) {
      return _again ??= running.then((_) {
        _again = null;
        return refresh();
      });
    }
    final f = _load().whenComplete(() => _running = null);
    return _running = f;
  }

  Future<void> _load() async {
    if (_disposed) return;
    loading = true;
    notifyListeners();
    try {
      final got = await source.healthOverview();
      if (_disposed) return;
      overview = got;
      error = null;
      missing = false;
      unreachable = false;
    } catch (e) {
      if (_disposed) return;
      missing = olderServer(e);
      unreachable = e is! ApiException && e is! FormatException;
      error = errorText(e);
    }
    loading = false;
    notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    board?.removeListener(_onBoard);
    super.dispose();
  }
}
