import 'package:flutter/foundation.dart' show ValueListenable;
import 'package:material_ui/material_ui.dart';

/// The app's messages, as [ScaffoldMessenger] shows them, with room for
/// quiet notices that never hold up another message: a quiet notice
/// ([showQuiet]), such as one of a new server on the network, shows only
/// while no other message shows or waits, and any message that comes
/// while it shows takes its place at once. An alarm message, a
/// forwarded alarm or anything else the app says never waits behind it,
/// also while a screen reader keeps it up until closed.
class AppMessenger extends ScaffoldMessenger {
  const AppMessenger({super.key, this.onIdle, required super.child});

  /// Called each time the last message shown or waiting has gone.
  final VoidCallback? onIdle;

  @override
  AppMessengerState createState() => AppMessengerState();
}

class AppMessengerState extends ScaffoldMessengerState {
  /// The messages shown or waiting, in their order: the first shows.
  final _open = <ScaffoldFeatureController<SnackBar, SnackBarClosedReason>>[];

  /// The quiet notice that shows, if one does; it is always the first.
  ScaffoldFeatureController<SnackBar, SnackBarClosedReason>? _quiet;

  /// Whether the quiet notice is on its way out.
  bool _quietGoing = false;

  final _idle = ValueNotifier<bool>(true);

  /// Whether no message shows or waits; a quiet notice waiting for its
  /// turn can show once this turns true.
  ValueListenable<bool> get idle => _idle;

  /// Shows [snackBar] as a quiet notice if no other message shows or
  /// waits; null, showing nothing, if one does.
  ScaffoldFeatureController<SnackBar, SnackBarClosedReason>? showQuiet(
    SnackBar snackBar,
  ) {
    if (_open.isNotEmpty) return null;
    final shown = _track(super.showSnackBar(snackBar));
    _quiet = shown;
    _quietGoing = false;
    return shown;
  }

  @override
  ScaffoldFeatureController<SnackBar, SnackBarClosedReason> showSnackBar(
    SnackBar snackBar, {
    AnimationStyle? snackBarAnimationStyle,
  }) {
    // The quiet notice makes way at once.
    if (_quiet != null && !_quietGoing) hideCurrentSnackBar();
    return _track(
      super.showSnackBar(
        _timed(snackBar),
        snackBarAnimationStyle: snackBarAnimationStyle,
      ),
    );
  }

  /// A message with a button, such as Undo, would stay up until closed
  /// (the framework's default for one with an action). Here it goes
  /// after its time like any other, and every message has its close
  /// button from the theme. With a screen reader's navigation on, it
  /// still stays until closed, so there is time to reach the button.
  SnackBar _timed(SnackBar s) {
    if (!s.persist || s.action == null) return s;
    if (MediaQuery.maybeAccessibleNavigationOf(context) ?? false) return s;
    return SnackBar(
      key: s.key,
      content: s.content,
      backgroundColor: s.backgroundColor,
      elevation: s.elevation,
      margin: s.margin,
      padding: s.padding,
      width: s.width,
      shape: s.shape,
      hitTestBehavior: s.hitTestBehavior,
      behavior: s.behavior,
      action: s.action,
      actionOverflowThreshold: s.actionOverflowThreshold,
      showCloseIcon: s.showCloseIcon,
      closeIconColor: s.closeIconColor,
      duration: s.duration,
      persist: false,
      animation: s.animation,
      onVisible: s.onVisible,
      dismissDirection: s.dismissDirection,
      clipBehavior: s.clipBehavior,
    );
  }

  @override
  void hideCurrentSnackBar({
    SnackBarClosedReason reason = SnackBarClosedReason.hide,
  }) {
    if (_quiet != null) _quietGoing = true;
    super.hideCurrentSnackBar(reason: reason);
  }

  @override
  void removeCurrentSnackBar({
    SnackBarClosedReason reason = SnackBarClosedReason.remove,
  }) {
    if (_quiet != null) _quietGoing = true;
    super.removeCurrentSnackBar(reason: reason);
  }

  @override
  void clearSnackBars() {
    // Those waiting are dropped without closing: only the first is left.
    if (_open.length > 1) _open.removeRange(1, _open.length);
    super.clearSnackBars();
  }

  ScaffoldFeatureController<SnackBar, SnackBarClosedReason> _track(
    ScaffoldFeatureController<SnackBar, SnackBarClosedReason> shown,
  ) {
    _open.add(shown);
    _idle.value = false;
    shown.closed.whenComplete(() {
      _open.remove(shown);
      if (identical(_quiet, shown)) {
        _quiet = null;
        _quietGoing = false;
      }
      if (_open.isEmpty && mounted) {
        _idle.value = true;
        (widget as AppMessenger).onIdle?.call();
      }
    });
    return shown;
  }

  @override
  void dispose() {
    _idle.dispose();
    super.dispose();
  }
}
