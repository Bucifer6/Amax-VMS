import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';

/// The analytics' latest outlines for each camera, asked of the server
/// about twice a second while any video on screen wants them, and not at
/// all otherwise.
class LiveBoxes extends ChangeNotifier {
  LiveBoxes(this.source, {this.every = const Duration(milliseconds: 500)});

  final LiveBoxSource source;
  final Duration every;

  static final _bySource = Expando<LiveBoxes>();

  /// The one poller for a server connection.
  static LiveBoxes of(LiveBoxSource source) =>
      _bySource[source] ??= LiveBoxes(source);

  Map<int, List<LiveBox>> _boxes = const {};
  int _watchers = 0;
  Timer? _timer;
  bool _busy = false;
  bool _unsupported = false;

  /// A camera's outlines now; empty when nothing is in view.
  List<LiveBox> boxesFor(int cameraId) => _boxes[cameraId] ?? const [];

  /// Starts asking; call [unwatch] when done.
  void watch() {
    if (_watchers++ == 0 && !_unsupported) {
      _timer = Timer.periodic(every, (_) => _poll());
      _poll();
    }
  }

  void unwatch() {
    if (--_watchers > 0) return;
    _watchers = 0;
    _timer?.cancel();
    _timer = null;
    if (_boxes.isNotEmpty) {
      _boxes = const {};
      notifyListeners();
    }
  }

  Future<void> _poll() async {
    if (_busy) return;
    _busy = true;
    try {
      final got = await source.liveBoxes();
      if (_watchers == 0) return;
      if (got.isEmpty && _boxes.isEmpty) return;
      _boxes = got;
      notifyListeners();
    } on ApiException catch (e) {
      // An older server has no outlines: stop asking.
      if (e.statusCode == 404) {
        _unsupported = true;
        _timer?.cancel();
        _timer = null;
      }
    } catch (_) {
      // A dropped connection: try again next time.
    } finally {
      _busy = false;
    }
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }
}
