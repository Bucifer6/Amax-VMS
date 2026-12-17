import 'dart:async';

import 'package:material_ui/material_ui.dart';

/// Whether a live view should stream: while the app is in front and the
/// view's page can be seen. It stops being wanted only after [grace], so
/// a quick switch away and back keeps playing, and is wanted again at
/// once. [onChange] hears each change.
///
/// The view passes on whether its page shows by calling [onScreen] from
/// `didChangeDependencies` with `TickerMode.valuesOf(context).enabled`:
/// pages under another full-screen page, and pages kept off stage, have
/// their tickers turned off. The first call only sets where it starts.
class StreamWhenSeen with WidgetsBindingObserver {
  StreamWhenSeen(this.onChange, {this.grace = const Duration(seconds: 2)}) {
    final binding = WidgetsBinding.instance;
    binding.addObserver(this);
    final life = binding.lifecycleState;
    _foreground = life == null || life == AppLifecycleState.resumed;
    _wanted = _foreground;
  }

  final void Function(bool wanted) onChange;
  final Duration grace;

  bool _foreground = true;
  bool _onScreen = true;
  bool _placed = false;
  late bool _wanted;
  Timer? _leaving;

  /// Whether the view should stream now. Stays true for [grace] after it
  /// was covered or the app went to the background.
  bool get wanted => _wanted;

  /// Says whether the view's page shows.
  void onScreen(bool shows) {
    _onScreen = shows;
    if (!_placed) {
      _placed = true;
      _wanted = _foreground && _onScreen;
      return;
    }
    _update();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    _foreground = state == AppLifecycleState.resumed;
    _update();
  }

  void _update() {
    final now = _foreground && _onScreen;
    if (now) {
      _leaving?.cancel();
      _leaving = null;
      if (!_wanted) {
        _wanted = true;
        onChange(true);
      }
    } else if (_wanted && _leaving == null) {
      _leaving = Timer(grace, () {
        _leaving = null;
        _wanted = false;
        onChange(false);
      });
    }
  }

  void dispose() {
    _leaving?.cancel();
    WidgetsBinding.instance.removeObserver(this);
  }
}

/// Recorded video that pauses while its page can't be seen, and plays on
/// when the page shows again if it was playing then. A page the shell
/// keeps hidden, such as a System health tab with a recording opened in
/// it, stays in place with its tickers off. A recording's player is not
/// a ticker: left alone it would go on playing, sound and all, behind
/// the page in front.
///
/// The player passes on whether its page shows by calling [onScreen]
/// from `didChangeDependencies` with `TickerMode.valuesOf(context)
/// .enabled`, and asks [shown] before it starts a recording.
class PauseWhenHidden {
  PauseWhenHidden({required this.pause, required this.play});

  /// Pauses the player, and plays it again.
  final void Function() pause, play;

  bool _shown = true;
  bool _playOnShow = false;

  /// Whether the page shows now. A recording opened while it doesn't
  /// should wait: see [held].
  bool get shown => _shown;

  /// Says whether the page shows, and whether the player plays now.
  void onScreen(bool shows, {required bool playing}) {
    if (shows == _shown) return;
    _shown = shows;
    if (!shows) {
      _playOnShow = playing;
      if (playing) pause();
    } else if (_playOnShow) {
      _playOnShow = false;
      play();
    }
  }

  /// Says a recording was opened, paused, while the page was hidden: it
  /// plays when the page shows.
  void held() {
    if (!_shown) _playOnShow = true;
  }
}
