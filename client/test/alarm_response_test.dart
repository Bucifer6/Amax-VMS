import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/views.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;
import 'shell_test.dart' show app, setSize, videoActions;

class _Response extends FakeSource implements AlarmResponseSource {
  final claims = <(int, bool)>[];
  final notes = <String>[];
  String? ackNote;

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
}
