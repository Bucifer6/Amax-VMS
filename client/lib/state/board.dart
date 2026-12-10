import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';

/// A camera with its live state, for one tile.
class CameraTile {
  const CameraTile(this.camera, {this.online, this.recording = false});

  final Camera camera;

  /// Null when the server has no media server, so the state is unknown.
  final bool? online;
  final bool recording;
}

/// Keeps the camera list and each camera's state up to date from the
/// server's status and live events.
class Board extends ChangeNotifier {
  Board(this.source, {this.retryDelay = const Duration(seconds: 5)});

  final VmsSource source;
  final Duration retryDelay;

  List<Camera> _cameras = const [];
  final Map<String, StreamStatus> _status = {};
  bool _mediaAvailable = false;

  /// Where to watch each camera; empty until loaded.
  MediaInfo media = const MediaInfo(available: false);
  bool loading = true;
  String? error;

  /// True while live events are arriving.
  bool live = false;

  /// The latest events, newest first.
  final List<VmsEvent> recent = [];

  StreamSubscription<VmsEvent>? _sub;
  Timer? _retry;
  bool _disposed = false;

  List<CameraTile> get tiles => [
    for (final c in _cameras)
      CameraTile(
        c,
        online: _mediaAvailable ? _online(c.id) : null,
        recording: _status.values.any((s) => s.cameraId == c.id && s.recording),
      ),
  ];

  bool _online(int id) =>
      _status.values.any((s) => s.cameraId == id && s.online);

  /// Loads cameras and status, then follows live events.
  Future<void> start() async {
    await refresh();
    _listen();
  }

  Future<void> refresh() async {
    try {
      final results = await Future.wait([
        source.cameras(),
        source.status(),
        source.mediaInfo(),
      ]);
      _cameras = results[0] as List<Camera>;
      final st = results[1] as ServerStatus;
      media = results[2] as MediaInfo;
      _mediaAvailable = st.available;
      _status
        ..clear()
        ..addEntries(
          st.streams.map((s) => MapEntry('${s.cameraId}:${s.role}', s)),
        );
      error = null;
    } catch (e) {
      error = e.toString();
    }
    loading = false;
    _notify();
  }

  void _listen() {
    if (_disposed) return;
    _sub = source.events().listen(
      (e) {
        if (!live) {
          live = true;
          _notify();
        }
        apply(e);
      },
      onError: (_) => _reconnect(),
      onDone: _reconnect,
      cancelOnError: true,
    );
  }

  void _reconnect() {
    live = false;
    _notify();
    _sub = null;
    if (_disposed) return;
    _retry = Timer(retryDelay, () async {
      // Catch up on anything missed while disconnected.
      await refresh();
      _listen();
    });
  }

  /// Updates state from one event.
  void apply(VmsEvent e) {
    recent.insert(0, e);
    if (recent.length > 50) recent.removeLast();
    final role = e.data['role'] as String? ?? '';
    final key = '${e.cameraId}:$role';
    final was = _status[key];
    StreamStatus update({bool? online, bool? recording}) => StreamStatus(
      cameraId: e.cameraId,
      role: role,
      online: online ?? was?.online ?? false,
      recording: recording ?? was?.recording ?? false,
      viewers: was?.viewers ?? 0,
    );
    switch (e.type) {
      case 'camera.added':
      case 'camera.removed':
        refresh();
        return;
      case 'camera.online':
        _status[key] = update(online: true);
      case 'camera.offline':
        _status[key] = update(online: false);
      case 'recording.started':
        _status[key] = update(recording: true);
      case 'recording.stopped':
        _status[key] = update(recording: false);
    }
    _notify();
  }

  void _notify() {
    if (!_disposed) notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    _retry?.cancel();
    _sub?.cancel();
    super.dispose();
  }
}
