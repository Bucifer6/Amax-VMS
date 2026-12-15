import 'board.dart';
import 'views.dart';

/// Brings new alarms up on live tiles and takes them off once they no
/// longer wait: someone acknowledges or snoozes them, wherever that
/// happens. A snoozed alarm comes back up when it waits again.
///
/// Only alarms that wait for acknowledgement, on cameras the user can see,
/// that the user's event choices show, come up (see [Board.tileAlarm]).
class AlarmTiles {
  AlarmTiles(this.board, this.views) : _seen = board.tileAlarmVersion {
    board.addListener(_onBoard);
    _onBoard();
  }

  final Board board;
  final Views views;
  int _seen;

  /// Alarms taken off their tiles while snoozed, by id, to bring back up
  /// when the snooze ends or someone brings them back.
  final Map<int, TileAlarm> _asleep = {};

  void _onBoard() {
    if (board.tileAlarmVersion != _seen) {
      _seen = board.tileAlarmVersion;
      final a = board.tileAlarm;
      if (a != null && a.waiting) {
        _asleep.remove(a.id);
        views.routeAlarm(alarmId: a.id, cameraId: a.cameraId, at: a.started);
      }
    }
    // The board knows every alarm still waiting, so once it has loaded,
    // a tile alarm it doesn't know, or that is acknowledged or snoozed,
    // comes off.
    if (!board.alarmsLoaded || board.loading) return;
    for (final t in _asleep.values.toList()) {
      final a = board.alarmById(t.alarmId);
      if (a == null || !a.needsAck || board.tile(t.cameraId) == null) {
        _asleep.remove(t.alarmId);
      } else if (a.waiting) {
        _asleep.remove(t.alarmId);
        views.routeAlarm(alarmId: t.alarmId, cameraId: t.cameraId, at: t.at);
      }
    }
    views.keepAlarms((t) {
      final a = board.alarmById(t.alarmId);
      if (a == null || board.tile(t.cameraId) == null) return false;
      if (a.needsAck && a.snoozed) _asleep[t.alarmId] = t;
      return a.waiting;
    });
  }

  void dispose() => board.removeListener(_onBoard);
}
