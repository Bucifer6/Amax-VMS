import 'dart:async';

import 'package:flutter/widgets.dart';

/// Runs [tick] every [every], but only while it can be seen: the app's
/// window shows (resumed, or shown without the focus) and the page that
/// asks shows ([onScreen]). It stops in the background, minimised or
/// paused, and while another full-screen page covers it, and ticks once
/// at once when it can be seen again, then every [every] from there.
///
/// A window that shows but has lost the focus still counts as seen: a
/// control room keeps it on a wall while working in another window, and
/// it must stay up to date there.
///
/// The page passes on whether it shows by calling [onScreen] from
/// `didChangeDependencies` with `TickerMode.valuesOf(context).enabled`,
/// as `StreamWhenSeen` does. It does not tick on start: the caller loads
/// first itself.
class PollWhileSeen with WidgetsBindingObserver {
  PollWhileSeen(this.every, this.tick) {
    final binding = WidgetsBinding.instance;
    binding.addObserver(this);
    _shown = windowShows(binding.lifecycleState);
    _sync();
  }

  final Duration every;
  final void Function() tick;

  bool _shown = true;
  bool _onScreen = true;
  bool _stopped = false;
  bool _disposed = false;
  Timer? _timer;

  /// The check on coming back into view: after the frame, as it may come
  /// back while the page builds.
  Timer? _soon;

  /// Whether it is polling now.
  bool get polling => _timer != null;

  /// Whether the app's window shows in [s]: resumed, or shown without the
  /// focus. Hidden, paused or detached (minimised, or in the background
  /// on a phone) it does not. Unknown counts as shown.
  static bool windowShows(AppLifecycleState? s) =>
      s == null ||
      s == AppLifecycleState.resumed ||
      s == AppLifecycleState.inactive;

  /// Says whether the page that polls shows.
  void onScreen(bool shows) {
    if (shows == _onScreen) return;
    _onScreen = shows;
    _sync();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    final shown = windowShows(state);
    if (shown == _shown) return;
    _shown = shown;
    _sync();
  }

  void _sync() {
    if (_disposed) return;
    if (_shown && _onScreen) {
      if (_timer != null) return;
      if (_stopped) {
        _stopped = false;
        _soon = Timer(Duration.zero, tick);
      }
      _timer = Timer.periodic(every, (_) => tick());
    } else {
      _timer?.cancel();
      _timer = null;
      _soon?.cancel();
      _soon = null;
      _stopped = true;
    }
  }

  void dispose() {
    _disposed = true;
    _timer?.cancel();
    _timer = null;
    _soon?.cancel();
    WidgetsBinding.instance.removeObserver(this);
  }
}
