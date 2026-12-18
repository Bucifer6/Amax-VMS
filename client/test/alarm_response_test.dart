import 'dart:async';
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/views.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource, alarmEv;
import 'shell_test.dart' show app, setSize, videoActions;

class _Response extends FakeSource implements AlarmResponseSource {
  final claims = <(int, bool)>[];
  final notes = <String>[];
  String? ackNote;

  /// Holds back older alarms until completed.
  Completer<void>? olderGate;

  /// Thrown when older alarms are asked for.
  Object? olderError;

  @override
  Future<List<Alarm>> alarms({
    int? cameraId,
    DateTime? after,
    DateTime? before,
    AlarmCursor? olderThan,
    bool unacked = false,
    int limit = 200,
    bool byPriority = false,
    int minPriority = 0,
    String state = '',
    String claimed = '',
  }) async {
    if (before != null || olderThan != null) {
      await olderGate?.future;
      if (olderError != null) throw olderError!;
    }
    return super.alarms(
      cameraId: cameraId,
      after: after,
      before: before,
      olderThan: olderThan,
      unacked: unacked,
      limit: limit,
    );
  }

  Alarm _with(int id) {
    final a = alarmList.firstWhere((a) => a.id == id);
    return a.copyWith(
      notes: [
        for (final (i, t) in notes.indexed)
          AlarmNote(id: i + 1, at: DateTime.now(), by: 'op', text: t),
      ],
    );
  }

  @override
  Future<Alarm> alarm(int id) async => _with(id);

  @override
  Future<Alarm> claimAlarm(int id, {bool release = false}) async {
    claims.add((id, release));
    final i = alarmList.indexWhere((a) => a.id == id);
    alarmList[i] = alarmList[i].copyWith(
      claimed: () => release ? null : DateTime.now(),
      claimedBy: release ? '' : 'op',
    );
    return _with(id);
  }

  @override
  Future<AlarmNote> addAlarmNote(int id, String text) async {
    notes.add(text);
    return AlarmNote(
      id: notes.length,
      at: DateTime.now(),
      by: 'op',
      text: text,
    );
  }

  @override
  Future<Alarm> acknowledgeWithNote(int id, String note) async {
    ackNote = note;
    return acknowledge(id);
  }
}

/// Holds each read of an alarm's detail, once [hold] is set, until its
/// gate is opened; the detail is as it was when asked for.
class _HeldDetail extends _Response {
  bool hold = false;
  final gates = <Completer<void>>[];

  @override
  Future<Alarm> alarm(int id) async {
    final a = await super.alarm(id);
    if (hold) {
      final gate = Completer<void>();
      gates.add(gate);
      await gate.future;
    }
    return a;
  }
}

void main() {
  testWidgets('an operator takes an alarm, follows the plan and notes it', (
    tester,
  ) async {
    setSize(tester, const Size(1400, 900));
    final src = _Response()
      ..alarmList = [
        Alarm(
          id: 7,
          cameraId: 1,
          kind: 'tamper',
          started: DateTime.now().subtract(const Duration(minutes: 2)),
          ruleId: 2,
          plan: const ['Look at the camera', 'Call the keyholder'],
        ),
      ];
    final board = Board(src);
    await board.refresh();
    await tester.pumpWidget(
      app(
        board,
        Views.starter([1]),
        const User(id: 3, username: 'op', role: 'operator'),
        actions: videoActions(),
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Alarms').last);
    await tester.pumpAndSettle();

    expect(find.text('RESPONSE PLAN'), findsOneWidget);
    expect(find.textContaining('Call the keyholder'), findsOneWidget);
    expect(find.text('0 of 2 done'), findsOneWidget);
    await tester.tap(find.textContaining('Look at the camera'));
    await tester.pumpAndSettle();
    expect(find.text('1 of 2 done'), findsOneWidget);

    await tester.tap(find.text("I'm on it"));
    await tester.pumpAndSettle();
    expect(src.claims, [(7, false)]);

    await tester.enterText(
      find.widgetWithText(TextField, 'What did you see or do?'),
      'Fence knocked, no one there',
    );
    await tester.tap(find.byTooltip('Add note'));
    await tester.pumpAndSettle();
    expect(src.notes, ['Fence knocked, no one there']);
    expect(find.text('Fence knocked, no one there'), findsOneWidget);

    await tester.tap(find.text('Acknowledge'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.descendant(
        of: find.byType(AlertDialog),
        matching: find.byType(TextField),
      ),
      'Keyholder told',
    );
    await tester.tap(find.text('Acknowledge').last);
    await tester.pumpAndSettle();
    expect(src.ackNote, 'Keyholder told');
    expect(src.acked, [7]);
    board.dispose();
  });

  Future<_Response> pumpAlarms(WidgetTester tester, Board board) async {
    setSize(tester, const Size(1400, 900));
    await board.refresh();
    await tester.pumpWidget(
      app(
        board,
        Views.starter([1]),
        const User(id: 3, username: 'op', role: 'operator'),
        actions: videoActions(),
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Alarms').last);
    await tester.pumpAndSettle();
    return board.source as _Response;
  }

  List<Alarm> oneAlarm() => [
    Alarm(
      id: 7,
      cameraId: 1,
      kind: 'tamper',
      started: DateTime.now().subtract(const Duration(minutes: 2)),
    ),
  ];

  testWidgets('a detail read that comes back late doesn\'t undo a newer one', (
    tester,
  ) async {
    final board = Board(_HeldDetail()..alarmList = oneAlarm());
    final src = await pumpAlarms(tester, board) as _HeldDetail;
    src.hold = true;
    // Two steps in quick succession: each reads the history again.
    src.notes.add('Fence knocked');
    board.apply(alarmEv('alarm.note', 1, 7, 'tamper'));
    await tester.pump();
    src.notes.add('Police called');
    board.apply(alarmEv('alarm.note', 1, 7, 'tamper'));
    await tester.pump();
    expect(src.gates, hasLength(2));
    // The later read answers first, then the earlier one.
    src.gates[1].complete();
    await tester.pumpAndSettle();
    expect(find.text('Police called'), findsOneWidget);
    src.gates[0].complete();
    await tester.pumpAndSettle();
    expect(find.text('Police called'), findsOneWidget);
    expect(find.text('Fence knocked'), findsOneWidget);
    board.dispose();
  });

  testWidgets('an open alarm reads its history again after missed events', (
    tester,
  ) async {
    final board = Board(_Response()..alarmList = oneAlarm());
    final src = await pumpAlarms(tester, board);
    expect(find.text('Fence knocked'), findsNothing);
    // A note came while the app fell behind, so its event never did.
    src.notes.add('Fence knocked');
    board.apply(
      VmsEvent(
        id: 'r',
        type: 'events.resync',
        at: DateTime.now(),
        data: const {'missed': 40},
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Fence knocked'), findsOneWidget);
    board.dispose();
  });

  testWidgets('an escalation sounds again unless the alarm is open', (
    tester,
  ) async {
    final board = Board(_Response()..alarmList = oneAlarm());
    await pumpAlarms(tester, board);
    // The alarm is open in the panel: the operator is on it already.
    expect(board.isOpen(7), isTrue);
    VmsEvent escalated(int n) => alarmEv(
      'alarm.escalated',
      1,
      7,
      'tamper',
      extra: {'priority': 3, 'escalations': n, 'waiting_seconds': 360 * n},
    );
    board.apply(escalated(1));
    await tester.pumpAndSettle();
    expect(find.textContaining('not acknowledged after'), findsNothing);

    // Back on Live, the next one is announced.
    await tester.tap(find.text('Live').first);
    await tester.pumpAndSettle();
    expect(board.isOpen(7), isFalse);
    board.apply(escalated(2));
    await tester.pump();
    expect(
      find.text('Tampering · Front · not acknowledged after 12 min'),
      findsOneWidget,
    );
    board.dispose();
  });

  testWidgets('escalations are not announced with reminders off', (
    tester,
  ) async {
    final board = Board(_Response()..alarmList = oneAlarm());
    await pumpAlarms(tester, board);
    await tester.tap(find.text('Live').first);
    await tester.pumpAndSettle();
    board.remindWaiting = false;
    final seen = board.alertVersion;
    board.apply(
      alarmEv(
        'alarm.escalated',
        1,
        7,
        'tamper',
        extra: {'priority': 3, 'escalations': 1, 'waiting_seconds': 2400},
      ),
    );
    await tester.pump();
    expect(board.alertVersion, seen);
    expect(find.textContaining('not acknowledged after'), findsNothing);
    // Still counted, and still waiting.
    expect(board.alarm(7)?.escalations, 1);
    expect(board.alarm(7)?.waiting, isTrue);
    board.dispose();
  });

  testWidgets('leaving while older alarms load does not break the app', (
    tester,
  ) async {
    final board = Board(_Response()..alarmList = oneAlarm());
    final src = await pumpAlarms(tester, board);
    src.olderGate = Completer<void>();
    await tester.tap(find.text('History'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Load older alarms'));
    await tester.pump();
    expect(find.text('Loading...'), findsOneWidget);
    await tester.tap(find.text('Live').first);
    await tester.pumpAndSettle();
    src.olderGate!.complete();
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
    board.dispose();
  });

  testWidgets('older alarms that fail to load say why in plain words', (
    tester,
  ) async {
    final board = Board(_Response()..alarmList = oneAlarm());
    final src = await pumpAlarms(tester, board);
    src.olderError = const SocketException('Connection refused');
    await tester.tap(find.text('History'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Load older alarms'));
    await tester.pumpAndSettle();
    expect(
      find.text(
        'Could not load older alarms: Cannot reach the server. '
        'Check the address and the network.',
      ),
      findsOneWidget,
    );
    board.dispose();
  });

  testWidgets('an alarm that goes while acknowledging it is left alone', (
    tester,
  ) async {
    final board = Board(_Response()..alarmList = oneAlarm());
    final src = await pumpAlarms(tester, board);
    await tester.tap(find.text('Acknowledge'));
    await tester.pumpAndSettle();
    // The alarm is pruned on the server while the dialog is open.
    src.alarmList = [];
    await board.refresh();
    await tester.pumpAndSettle();
    expect(find.text('All clear'), findsOneWidget);
    await tester.tap(find.text('Acknowledge').last);
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
    expect(src.acked, isEmpty);
    board.dispose();
  });
}
