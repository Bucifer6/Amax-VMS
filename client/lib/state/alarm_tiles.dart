import 'board.dart';
import 'views.dart';

/// Brings new alarms up on live tiles and takes them off once someone
/// acknowledges them, wherever that happens.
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

  void _onBoard() {
    if (board.tileAlarmVersion != _seen) {
      _seen = board.tileAlarmVersion;
      final a = board.tileAlarm;
      if (a != null && a.needsAck) {
        views.routeAlarm(alarmId: a.id, cameraId: a.cameraId, at: a.started);
      }
    }
    // The board knows every alarm still waiting, so once it has loaded,
    // a tile alarm it doesn't know or that is acknowledged comes off.
    if (!board.alarmsLoaded || board.loading) return;
    views.keepAlarms((t) {
      final a = board.alarmById(t.alarmId);
      return a != null && a.needsAck && board.tile(t.cameraId) != null;
    });
  }

  void dispose() => board.removeListener(_onBoard);
}
