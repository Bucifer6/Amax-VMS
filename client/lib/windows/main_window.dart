import 'dart:async';
import 'dart:convert';
import 'dart:math' as math;

import 'package:flutter/widgets.dart';
import 'package:screen_retriever/screen_retriever.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:window_manager/window_manager.dart';

import '../state/app_prefs.dart';
import '../state/desktop_notices.dart' show extraWindowFocused;
import 'monitors.dart' show Monitors, monitorsSupported;

/// Whether the main window fills the screen as the system's full screen
/// (as "Start in full screen" opens it), and the way back. Not the video
/// wall, which is a page in the window.
class WindowFullScreen extends ValueNotifier<bool> {
  WindowFullScreen({Future<void> Function(bool on)? set})
    : _set = set ?? windowManager.setFullScreen,
      super(false);

  final Future<void> Function(bool on) _set;

  Future<void> enter() async {
    await _set(true);
    value = true;
  }

  /// Back to a normal window, with its title bar.
  Future<void> leave() async {
    value = false;
    try {
      await _set(false);
    } catch (_) {
      // The window can't be changed here.
    }
  }
}

/// The main window's full screen. Replaced in tests.
WindowFullScreen mainFullScreen = WindowFullScreen();

/// Where the main window was and how big, as kept on this device for
/// "Remember window size and position" (App settings > General).
@immutable
class MainWindowPlace {
  const MainWindowPlace({required this.bounds, this.maximised = false});

  final Rect bounds;
  final bool maximised;

  static const _key = 'app.main_window';

  Map<String, Object?> toJson() => {
    'x': bounds.left,
    'y': bounds.top,
    'w': bounds.width,
    'h': bounds.height,
    if (maximised) 'maximised': true,
  };

  /// The place in [j]; null when it is missing or makes no sense.
  static MainWindowPlace? fromJson(Object? j) {
    if (j is! Map) return null;
    double? n(String k) => (j[k] as num?)?.toDouble();
    final x = n('x'), y = n('y'), w = n('w'), h = n('h');
    if (x == null || y == null || w == null || h == null) return null;
    if (!x.isFinite || !y.isFinite || w < 200 || h < 150) return null;
    if (!w.isFinite || !h.isFinite) return null;
    return MainWindowPlace(
      bounds: Rect.fromLTWH(x, y, w, h),
      maximised: j['maximised'] == true,
    );
  }

  static Future<MainWindowPlace?> load() async {
    final p = await SharedPreferences.getInstance();
    final s = p.getString(_key);
    if (s == null) return null;
    try {
      return fromJson(jsonDecode(s));
    } on FormatException {
      return null;
    }
  }

  Future<void> save() async {
    final p = await SharedPreferences.getInstance();
    await p.setString(_key, jsonEncode(toJson()));
  }

  @override
  bool operator ==(Object other) =>
      other is MainWindowPlace &&
      other.bounds == bounds &&
      other.maximised == maximised;

  @override
  int get hashCode => Object.hash(bounds, maximised);
}

/// Where to put a window last at [saved] on screens now at [screens]
/// (each screen's area free of task bars): where it was when enough of it
/// (100 by 100 pixels) still shows on a screen, no larger than that
/// screen; otherwise, as when the screen it was on is gone, the same size
/// in the middle of the first screen. With no screens known, [saved].
Rect placeOnScreen(Rect saved, List<Rect> screens) {
  if (screens.isEmpty) return saved;
  Rect fit(Rect r, Rect screen) {
    final w = math.min(r.width, screen.width);
    final h = math.min(r.height, screen.height);
    final x = r.left.clamp(screen.left, screen.right - w).toDouble();
    final y = r.top.clamp(screen.top, screen.bottom - h).toDouble();
    return Rect.fromLTWH(x, y, w, h);
  }

  for (final s in screens) {
    final seen = saved.intersect(s);
    if (seen.width >= 100 && seen.height >= 100) return fit(saved, s);
  }
  final s = screens.first;
  return fit(
    Rect.fromCenter(center: s.center, width: saved.width, height: saved.height),
    s,
  );
}

/// The main window on a desktop: opens where it was and full screen as
/// App settings ask, and keeps where the user puts it. Extra windows keep
/// their own places (see monitors.dart).
class MainWindow with WindowListener {
  MainWindow._();

  static MainWindow? _instance;
  Timer? _saving;

  /// Puts the main window where App settings say, before the first frame.
  /// Does nothing on phones, or where the window can't be moved.
  static Future<void> start() async {
    if (!monitorsSupported || _instance != null) return;
    try {
      await windowManager.ensureInitialized();
      if (appPrefs.rememberWindow) {
        final place = await MainWindowPlace.load();
        if (place != null) {
          final displays = await screenRetriever.getAllDisplays();
          final screens = [
            for (final d in displays)
              (d.visiblePosition ?? Offset.zero) & (d.visibleSize ?? d.size),
          ];
          await windowManager.setBounds(placeOnScreen(place.bounds, screens));
          if (place.maximised) await windowManager.maximize();
        }
      }
      if (appPrefs.startFullScreen) await mainFullScreen.enter();
      final w = _instance = MainWindow._();
      windowManager.addListener(w);
      // Turned on later: keep where the window is now.
      var remembered = appPrefs.rememberWindow;
      appPrefs.addListener(() {
        if (appPrefs.rememberWindow && !remembered) w._save();
        remembered = appPrefs.rememberWindow;
      });
    } catch (_) {
      // Built without window control: the window opens as it always has.
    }
    // Desktop notices wait while the user is in one of the app's own
    // extra windows. Back in this window, none of them has the focus.
    await Monitors.listen();
    // Kept by the binding for the life of the app.
    AppLifecycleListener(onResume: () => extraWindowFocused = false);
  }

  void _save() {
    if (!appPrefs.rememberWindow) return;
    _saving?.cancel();
    _saving = Timer(const Duration(milliseconds: 400), () async {
      try {
        if (await windowManager.isFullScreen()) return;
        final maximised = await windowManager.isMaximized();
        final was = await MainWindowPlace.load();
        // A maximised window keeps the size it goes back to.
        final bounds = maximised && was != null
            ? was.bounds
            : await windowManager.getBounds();
        await MainWindowPlace(bounds: bounds, maximised: maximised).save();
      } catch (_) {
        // The window has gone.
      }
    });
  }

  @override
  void onWindowMoved() => _save();

  @override
  void onWindowResized() => _save();

  @override
  void onWindowMaximize() => _save();

  @override
  void onWindowUnmaximize() => _save();

  // The system's own controls can change full screen too.
  @override
  void onWindowEnterFullScreen() => mainFullScreen.value = true;

  @override
  void onWindowLeaveFullScreen() => mainFullScreen.value = false;
}
