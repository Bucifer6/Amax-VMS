import 'dart:math' as math;

import 'package:flutter/foundation.dart';
import 'package:flutter/scheduler.dart';

import '../api/models.dart';
import 'app_prefs.dart';
import 'data_saver.dart';

/// About how many megabits a second a live stream takes. Servers don't
/// say, so it is worked out from the picture size: about 2 Mbit/s per
/// million pixels for H.264 (full HD about 4 Mbit/s) and half that for
/// H.265. A stream of unknown size counts as 4 Mbit/s for a camera's best
/// stream and 0.5 Mbit/s for its small one.
double streamMbit(StreamPath s) {
  final pixels = s.width * s.height;
  if (pixels <= 0) return s.role == 'lo' ? 0.5 : 4.0;
  final e = s.encoding.toUpperCase().replaceAll('.', '');
  final h265 = e == 'H265' || e == 'HEVC';
  return math.max(0.25, pixels / 1e6 * 2 * (h265 ? 0.5 : 1));
}

/// Shares out the live video the app may play at once (App settings >
/// Video > "Most live video at once") among the live tiles on screen.
///
/// Each tile [claim]s what its best stream and its small stream take.
/// Every tile counts its small stream; tiles then get their best stream in
/// turn while the total stays under the limit: a single or enlarged tile
/// first, then the others in the order they came on screen, so a tile
/// that came later never takes the best stream from one already playing
/// it. A tile [allows] tells no plays its small stream and shows why.
class LiveBudget extends ChangeNotifier {
  LiveBudget({AppPrefs? prefs, ValueListenable<bool>? saver})
    : _prefs = prefs ?? appPrefs,
      _saver = saver ?? dataSaver {
    _prefs.addListener(_settingsChanged);
    _saver.addListener(_settingsChanged);
  }

  final AppPrefs _prefs;
  final ValueListenable<bool> _saver;
  final _claims = <Object, ({double best, double small, bool first})>{};
  Set<Object>? _granted;
  LiveCap? _grantedFor;
  bool _telling = false;
  bool _disposed = false;

  /// Notes what [owner]'s best and small streams take, in Mbit/s. [first]
  /// for a tile that gets its best stream before others: the only tile, or
  /// an enlarged one. Safe to call while building: others hear after the
  /// frame.
  void claim(
    Object owner, {
    required double best,
    required double small,
    bool first = false,
  }) {
    final c = (best: best, small: math.min(small, best), first: first);
    if (_claims[owner] == c) return;
    // A tile that changes what it asks for keeps its turn.
    _claims[owner] = c;
    _changed();
  }

  /// [owner] plays no live video any more.
  void drop(Object owner) {
    if (_claims.remove(owner) != null) _changed();
  }

  /// Whether [owner] may play its best stream. Always true with no limit,
  /// and with Save data on, which plays small streams everywhere anyway.
  bool allows(Object owner) {
    final cap = _prefs.liveCap;
    if (_saver.value || cap == LiveCap.automatic) return true;
    if (cap == LiveCap.small) return false;
    if (_granted == null || _grantedFor != cap) {
      _grantedFor = cap;
      _granted = _share(cap.mbit);
    }
    return _granted!.contains(owner);
  }

  /// The tiles that get their best stream under [limit] Mbit/s.
  Set<Object> _share(double limit) {
    var total = 0.0;
    for (final c in _claims.values) {
      total += c.small;
    }
    final granted = <Object>{};
    final order = [
      for (final e in _claims.entries)
        if (e.value.first) e,
      for (final e in _claims.entries)
        if (!e.value.first) e,
    ];
    for (final e in order) {
      final more = e.value.best - e.value.small;
      if (total + more <= limit) {
        total += more;
        granted.add(e.key);
      }
    }
    return granted;
  }

  void _settingsChanged() {
    _granted = null;
    notifyListeners();
  }

  /// Tells the tiles after this frame, as claims come while they build.
  void _changed() {
    _granted = null;
    if (_telling) return;
    _telling = true;
    final binding = SchedulerBinding.instance;
    binding.addPostFrameCallback((_) {
      _telling = false;
      if (!_disposed) notifyListeners();
    });
    binding.ensureVisualUpdate();
  }

  @override
  void dispose() {
    _disposed = true;
    _prefs.removeListener(_settingsChanged);
    _saver.removeListener(_settingsChanged);
    super.dispose();
  }
}

/// The app's one share of live video.
final liveBudget = LiveBudget();
