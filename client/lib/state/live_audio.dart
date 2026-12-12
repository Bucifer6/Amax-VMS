import 'dart:async';

import 'package:material_ui/material_ui.dart';

/// Which camera's sound the app plays, and how loud. One camera at a time,
/// as a control room would: turning on another camera's sound turns the
/// first one off. All sound is off when the app starts.
class LiveAudio extends ChangeNotifier {
  LiveAudio._();

  /// The app's one sound switch.
  static final instance = LiveAudio._();

  int? _camera;
  double _volume = 0.8;
  final Map<int, List<Object>> _players = {};

  /// The camera whose sound plays; null when all are quiet.
  int? get camera => _camera;

  /// From 0 (silent) to 1 (full).
  double get volume => _volume;

  bool listening(int cameraId) => _camera == cameraId;

  /// Turns a camera's sound on, or off if it was on.
  void toggle(int cameraId) {
    _camera = _camera == cameraId ? null : cameraId;
    notifyListeners();
  }

  void stop() {
    if (_camera == null) return;
    _camera = null;
    notifyListeners();
  }

  set volume(double v) {
    _volume = v.clamp(0.0, 1.0);
    notifyListeners();
  }

  /// A player of [cameraId]'s video says it is there. Where a camera
  /// plays in several places (two tiles, or a tile and its full page),
  /// only the newest plays its sound, so it isn't heard twice.
  void join(int cameraId, Object player) {
    (_players[cameraId] ??= []).add(player);
    _later();
  }

  void leave(int cameraId, Object player) {
    final list = _players[cameraId];
    if (list == null || !list.remove(player)) return;
    if (list.isEmpty) _players.remove(cameraId);
    _later();
  }

  // Players come and go while the screen is being built, when listeners
  // can't rebuild yet; they hear of it just after.
  bool _pending = false;
  void _later() {
    if (_pending) return;
    _pending = true;
    scheduleMicrotask(() {
      _pending = false;
      notifyListeners();
    });
  }

  /// Whether [player] should play its sound now.
  bool plays(int cameraId, Object player) =>
      _camera == cameraId && identical(_players[cameraId]?.lastOrNull, player);

  /// The camera id in a media server path such as "cam12_lo".
  static int? cameraOfPath(String path) =>
      int.tryParse(RegExp(r'^cam(\d+)_').firstMatch(path)?.group(1) ?? '');
}
