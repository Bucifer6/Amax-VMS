// What a user does to an alarm comes back as the server's answer. Another
// user's change can reach the board over live events before that answer
// does, and the answer, read before that change, must not undo it.
import 'dart:async';

import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/state/board.dart';
import 'package:flutter_test/flutter_test.dart';

import 'alarm_lifecycle_test.dart' show LifecycleSource;
import 'board_test.dart' show alarmEv;

/// A server whose answers are held until [gate] completes, as when they
/// are still on their way while live events arrive.
class _SlowAnswers extends LifecycleSource {
  Completer<void> gate = Completer<void>();

  Future<Alarm> _late(Future<Alarm> answer) async {
    // The answer is the alarm as the server stored it, before the change
    // the event brings.
    final a = await answer;
    await gate.future;
    return a;
  }

  @override
  Future<Alarm> claimAlarm(int id, {bool release = false}) =>
      _late(super.claimAlarm(id, release: release));

  @override
  Future<Alarm> snoozeAlarm(int id, int minutes, {String note = ''}) =>
      _late(super.snoozeAlarm(id, minutes, note: note));

  @override
  Future<Alarm> resolveAlarm(
    int id, {
    String disposition = '',
    String note = '',
  }) => _late(super.resolveAlarm(id, disposition: disposition, note: note));
}

void main() {
  late _SlowAnswers src;
  late Board board;

  setUp(() async {
    src = _SlowAnswers()
      ..alarmList = [
        Alarm(
          id: 7,
          cameraId: 1,
          kind: 'tamper',
          started: DateTime.now().subtract(const Duration(seconds: 5)),
          priority: 3,
          lifecycle: true,
        ),
      ];
    board = Board(src);
    await board.refresh();
  });
  tearDown(() => board.dispose());

  test('a late answer to taking an alarm keeps an acknowledgement that '
      'came meanwhile', () async {
    expect(board.unacknowledged.map((a) => a.id), [7]);
    // Alice takes it; before her answer lands, Bob's acknowledgement
    // reaches her board.
    final claiming = board.claim(board.alarm(7)!);
    board.apply(
      alarmEv(
        'alarm.acknowledged',
        1,
        7,
        'tamper',
        extra: {'by': 'bob', 'priority': 3},
      ),
    );
    expect(board.unacknowledged, isEmpty);
    src.gate.complete();
    await claiming;
    final a = board.alarm(7)!;
    expect(a.acked, isNotNull, reason: 'Bob acknowledged it');
    expect(a.ackedBy, 'bob');
    expect(board.unacknowledged, isEmpty);
  });

  test('a late answer to a snooze keeps the alarm waiting when someone '
      'brought it back meanwhile', () async {
    final snoozing = board.snooze(board.alarm(7)!, 15);
    // Bob brings it back after Alice's snooze was stored.
    board.apply(
      alarmEv(
        'alarm.snoozed',
        1,
        7,
        'tamper',
        extra: {'by': 'bob', 'minutes': 0, 'priority': 3},
      ),
    );
    src.gate.complete();
    await snoozing;
    expect(board.alarm(7)!.snoozed, isFalse);
    expect(board.unacknowledged.map((a) => a.id), [7]);
  });

  test('a late answer still brings what can\'t be undone', () async {
    final resolving = board.resolve(board.alarm(7)!, disposition: 'false');
    // Bob takes it meanwhile, before Alice's resolve was stored.
    board.apply(
      alarmEv(
        'alarm.claimed',
        1,
        7,
        'tamper',
        extra: {'by': 'bob', 'priority': 3},
      ),
    );
    src.gate.complete();
    await resolving;
    final a = board.alarm(7)!;
    expect(a.resolved, isNotNull);
    expect(a.resolvedBy, 'op');
    expect(a.disposition, 'false');
    expect(a.acked, isNotNull);
    expect(a.claimedBy, 'bob');
    expect(board.unacknowledged, isEmpty);
  });

  test('an answer with nothing new meanwhile is kept as it came', () async {
    final claiming = board.claim(board.alarm(7)!);
    src.gate.complete();
    await claiming;
    expect(board.alarm(7)!.claimedBy, 'op');
    final releasing = board.claim(board.alarm(7)!, release: true);
    src.gate = Completer<void>()..complete();
    await releasing;
    expect(board.alarm(7)!.claimedBy, '');
  });
}
