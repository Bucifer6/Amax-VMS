import 'dart:async';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/alarms.dart';
import 'package:amax_vms/screens/event_dock.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/priority.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'alarm_lifecycle_test.dart'
    show LifecycleSource, standardOutcomes, waitingAlarm;
import 'board_test.dart' show PagedSource, alarmEv;
import 'shell_test.dart' show app, setSize, videoActions;

const op = User(id: 3, username: 'op', role: 'operator');

/// A queue of every priority: a fire, two tamper alarms (one waiting long
/// and escalated twice), a door held open, and motion that needs nothing.
List<Alarm> mixedQueue() => [
  waitingAlarm(1, kind: 'tamper', priority: 3, minutesAgo: 2),
  waitingAlarm(2, kind: 'fire', priority: 4, minutesAgo: 1),
  waitingAlarm(
    3,
    kind: 'input',
    priority: 3,
    minutesAgo: 10,
  ).copyWith(escalations: 2),
  waitingAlarm(4, kind: 'door_held', priority: 2, minutesAgo: 0),
  waitingAlarm(5, kind: 'motion', priority: 1),
];

Future<(LifecycleSource, Board)> pumpQueue(
  WidgetTester tester, {
  List<Alarm>? alarms,
  User user = op,
  AlarmSettings? settings,
}) async {
  setSize(tester, const Size(1500, 1000));
  final src = LifecycleSource()..alarmList = alarms ?? mixedQueue();
  if (settings != null) src.settings = settings;
  final board = Board(src);
  await board.refresh();
  await tester.pumpWidget(
    app(board, Views.starter([1]), user, actions: videoActions()),
  );
  await tester.pumpAndSettle();
  await tester.tap(find.text('Alarms').last);
  await tester.pumpAndSettle();
  return (src, board);
}

Finder card(String title) => find.widgetWithText(AlarmCard, title);

Finder inCard(String title, Finder f) =>
    find.descendant(of: card(title), matching: f);

void main() {
  testWidgets('the queue goes by priority, with headings, counts and waits', (
    tester,
  ) async {
    final (_, board) = await pumpQueue(tester);
    expect(find.text('To acknowledge (4)'), findsOneWidget);
    // Critical, then high (newest first), then normal.
    final order = [
      'Fire on Front',
      'Tampering on Front',
      'Input on Front',
      'Door held open on Front',
    ];
    final ys = [for (final t in order) tester.getTopLeft(card(t)).dy];
    expect(ys, orderedEquals([...ys]..sort()));
    expect(card('Motion on Front'), findsNothing);
    expect(find.text('CRITICAL'), findsOneWidget);
    expect(find.text('HIGH'), findsOneWidget);
    expect(find.text('2 waiting'), findsOneWidget);
    expect(find.text('LOW'), findsNothing, reason: 'no heading when empty');
    expect(
      tester.getTopLeft(find.text('HIGH')).dy,
      lessThan(tester.getTopLeft(card('Tampering on Front')).dy),
    );

    // The strip over the queue counts each priority and the longest wait.
    expect(find.bySemanticsLabel('Critical: 1 waiting'), findsOneWidget);
    expect(find.bySemanticsLabel('High: 2 waiting'), findsOneWidget);
    expect(find.bySemanticsLabel('Low: 0 waiting'), findsOneWidget);
    expect(find.text('Oldest waiting 10 min'), findsOneWidget);

    // Each card says how urgent it is and how long it has waited.
    expect(inCard('Fire on Front', find.text('Critical')), findsOneWidget);
    expect(
      inCard('Fire on Front', find.byIcon(Icons.crisis_alert)),
      findsOneWidget,
    );
    expect(
      inCard('Input on Front', find.text('Waiting 10 min')),
      findsOneWidget,
    );
    expect(
      inCard('Door held open on Front', find.text('Waiting under 1 min')),
      findsOneWidget,
    );
    expect(
      inCard('Input on Front', find.text('Escalated 2 times')),
      findsOneWidget,
    );
    expect(
      inCard('Fire on Front', find.textContaining('Escalated')),
      findsNothing,
    );

    // The most urgent is open beside the queue.
    expect(find.text('Resolve'), findsOneWidget);
    board.dispose();
  });

  testWidgets(
    'older alarms follow on from the newest, not the oldest waiting',
    (tester) async {
      setSize(tester, const Size(1500, 1000));
      final now = DateTime.now();
      DateTime ago(int minutes) => now.subtract(Duration(minutes: minutes));
      // Pages of two: the board holds the newest two and a tamper alarm
      // still waiting from long ago, with four handled ones in between.
      final src = PagedSource(pageSize: 2)
        ..alarmList = [
          Alarm(
            id: 99,
            cameraId: 1,
            kind: 'tamper',
            started: now.subtract(const Duration(days: 100)),
          ),
          for (var i = 1; i <= 6; i++)
            Alarm(
              id: i,
              cameraId: 1,
              kind: 'tamper',
              started: ago(i),
              ended: now,
              acked: now,
            ),
        ];
      final board = Board(src);
      await board.refresh();
      await tester.pumpWidget(
        app(board, Views.starter([1]), op, actions: videoActions()),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('Alarms').last);
      await tester.pumpAndSettle();
      await tester.tap(find.text('History'));
      await tester.pumpAndSettle();
      expect(find.byType(AlarmCard), findsNWidgets(3));

      Future<void> older() async {
        await tester.scrollUntilVisible(
          find.text('Load older alarms'),
          300,
          scrollable: find
              .ancestor(
                of: find.byType(AlarmCard).first,
                matching: find.byType(Scrollable),
              )
              .first,
        );
        await tester.ensureVisible(find.text('Load older alarms'));
        await tester.pumpAndSettle();
        await tester.tap(find.text('Load older alarms'));
        await tester.pumpAndSettle();
      }

      await older();
      expect(src.asked.last, ago(2), reason: 'not the waiting alarm\'s start');
      expect(find.byType(AlarmCard), findsNWidgets(5));
      await older();
      expect(src.asked.last, ago(4));
      expect(find.byType(AlarmCard), findsNWidgets(7));
      await older();
      await older();
      expect(find.text('Load older alarms'), findsNothing);
      expect(find.byType(AlarmCard), findsNWidgets(7), reason: 'each once');

      // A reload that brings a newer alarm moves where the board's run
      // starts, so the older ones go rather than leave a gap.
      src.alarmList.add(
        Alarm(
          id: 7,
          cameraId: 1,
          kind: 'tamper',
          started: now,
          ended: now,
          acked: now,
        ),
      );
      await board.refresh();
      await tester.pumpAndSettle();
      expect(find.byType(AlarmCard), findsNWidgets(3));
      await older();
      expect(src.asked.last, ago(1));
      board.dispose();
    },
  );

  testWidgets('older alarms asked for under another filter are dropped', (
    tester,
  ) async {
    setSize(tester, const Size(1500, 1000));
    final now = DateTime.now();
    Alarm handled(int id, int priority) => Alarm(
      id: id,
      cameraId: 1,
      kind: 'tamper',
      started: now.subtract(Duration(minutes: id)),
      ended: now,
      acked: now,
      priority: priority,
    );
    // Pages of two: the board holds alarms 1 and 2; older ones are
    // critical (4 and 6) and low (3 and 5) in turn.
    final src = _HeldPages(pageSize: 2)
      ..alarmList = [
        handled(1, 4),
        handled(2, 4),
        handled(3, 1),
        handled(4, 4),
        handled(5, 1),
        handled(6, 4),
      ];
    final board = Board(src);
    await board.refresh();
    await tester.pumpWidget(
      app(board, Views.starter([1]), op, actions: videoActions()),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Alarms').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('History'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Any priority'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Critical only').last);
    await tester.pumpAndSettle();

    Future<void> older() async {
      await tester.ensureVisible(find.text('Load older alarms'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Load older alarms'));
      await tester.pump();
    }

    // Older critical alarms are asked for, and while the server answers
    // the filter goes back to every priority.
    src.hold = Completer<void>();
    await older();
    await tester.tap(find.text('Critical only'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Any priority').last);
    await tester.pumpAndSettle();
    src.hold!.complete();
    await tester.pumpAndSettle();
    // The critical-only page is not shown with every priority: it would
    // leave out alarms 3 and 5 between them.
    expect(card('Tampering on Front'), findsNWidgets(2));
    expect(find.text('Load older alarms'), findsOneWidget);
    src.hold = null;
    await older();
    await tester.pumpAndSettle();
    expect(src.askedPast.last, AlarmCursor.after(handled(2, 4)));
    expect(src.priorities.last, 0);
    expect(card('Tampering on Front'), findsNWidgets(4));
    board.dispose();
  });

  testWidgets('alarms that start together across a page each show once', (
    tester,
  ) async {
    setSize(tester, const Size(1500, 1000));
    final now = DateTime.now();
    final together = now.subtract(const Duration(minutes: 2));
    Alarm handled(int id, DateTime started) => Alarm(
      id: id,
      cameraId: 1,
      kind: 'tamper',
      started: started,
      ended: now,
      acked: now,
    );
    // Pages of two: alarms 2 and 3 start in the same millisecond, and the
    // first page ends between them (3 comes first, by id).
    final src = PagedSource(pageSize: 2)
      ..alarmList = [
        handled(1, now.subtract(const Duration(minutes: 1))),
        handled(2, together),
        handled(3, together),
        handled(4, now.subtract(const Duration(minutes: 3))),
      ];
    final board = Board(src);
    await board.refresh();
    await tester.pumpWidget(
      app(board, Views.starter([1]), op, actions: videoActions()),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Alarms').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('History'));
    await tester.pumpAndSettle();
    expect(find.byType(AlarmCard), findsNWidgets(2));

    Future<void> older() async {
      await tester.ensureVisible(find.text('Load older alarms'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Load older alarms'));
      await tester.pumpAndSettle();
    }

    await older();
    // Past alarm 3: its start, and its id for the ones that start with it.
    expect(src.askedPast.last, AlarmCursor(together, id: 3));
    expect(find.byType(AlarmCard), findsNWidgets(4));
    await older();
    expect(src.askedPast.last!.id, 4);
    expect(find.text('Load older alarms'), findsNothing);
    expect(find.byType(AlarmCard), findsNWidgets(4), reason: 'each once');
    board.dispose();
  });

  testWidgets('filters narrow the queue and say what they hide', (
    tester,
  ) async {
    final (_, board) = await pumpQueue(tester);
    await tester.tap(find.text('Any priority'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('High and above').last);
    await tester.pumpAndSettle();
    expect(card('Door held open on Front'), findsNothing);
    expect(find.text('1 alarm waiting hidden by the filters'), findsOneWidget);
    // The strip still counts everything waiting.
    expect(find.bySemanticsLabel('Normal: 1 waiting'), findsOneWidget);

    await tester.tap(find.text('High and above'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Critical only').last);
    await tester.pumpAndSettle();
    expect(card('Tampering on Front'), findsNothing);
    await tester.tap(find.text('Clear filters'));
    await tester.pumpAndSettle();
    expect(card('Door held open on Front'), findsOneWidget);
    expect(find.text('Any priority'), findsOneWidget);

    // History filters by state too.
    await tester.tap(find.text('History'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Any state'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Acknowledged').last);
    await tester.pumpAndSettle();
    expect(find.text('Nothing matches the filters'), findsNothing);
    expect(find.byType(AlarmCard), findsNothing);
    expect(find.text('Load older alarms'), findsOneWidget);
    await tester.tap(find.text('Acknowledged'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Waiting').last);
    await tester.pumpAndSettle();
    expect(card('Motion on Front'), findsOneWidget);
    expect(card('Fire on Front'), findsOneWidget);
    board.dispose();
  });

  testWidgets('ticked alarms are acknowledged together with one note', (
    tester,
  ) async {
    final (src, board) = await pumpQueue(tester);
    expect(find.text('Select all'), findsOneWidget);
    await tester.tap(inCard('Tampering on Front', find.byType(Checkbox)));
    await tester.tap(inCard('Input on Front', find.byType(Checkbox)));
    await tester.pumpAndSettle();
    expect(find.text('2 selected'), findsOneWidget);
    await tester.tap(find.text('Acknowledge selected'));
    await tester.pumpAndSettle();
    expect(find.text('Acknowledge 2 alarms?'), findsOneWidget);
    await tester.enterText(
      find.descendant(
        of: find.byType(AlertDialog),
        matching: find.byType(TextField),
      ),
      'Storm',
    );
    await tester.tap(find.widgetWithText(FilledButton, 'Acknowledge').last);
    await tester.pumpAndSettle();
    expect(src.calls, contains('ack 1,3: Storm'));
    expect(find.text('Acknowledged 2 alarms.'), findsOneWidget);
    expect(find.text('To acknowledge (2)'), findsOneWidget);
    expect(find.text('Select all'), findsOneWidget);

    // Select all ticks the rest; those someone else acknowledged meanwhile
    // are left alone and said so.
    await tester.tap(find.bySemanticsLabel('Select every waiting alarm'));
    await tester.pumpAndSettle();
    expect(find.text('2 selected'), findsOneWidget);
    src.alarmList[1] = src.alarmList[1].copyWith(acked: DateTime.now());
    await tester.tap(find.text('Acknowledge selected'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilledButton, 'Acknowledge').last);
    await tester.pumpAndSettle();
    expect(
      find.text(
        'Acknowledged 1 alarm. 1 alarm left alone: already acknowledged, '
        'gone, or not yours to see.',
      ),
      findsOneWidget,
    );
    board.dispose();
  });

  testWidgets('Acknowledge all clears the whole queue without ticking', (
    tester,
  ) async {
    final (src, board) = await pumpQueue(tester);
    expect(find.text('To acknowledge (4)'), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('acknowledge-all')));
    await tester.pumpAndSettle();
    expect(find.text('Acknowledge 4 alarms?'), findsOneWidget);
    await tester.tap(find.widgetWithText(FilledButton, 'Acknowledge').last);
    await tester.pumpAndSettle();
    expect(src.calls.where((c) => c.startsWith('ack ')), hasLength(1));
    expect(find.text('Acknowledged 4 alarms.'), findsOneWidget);
    expect(find.byKey(const ValueKey('acknowledge-all')), findsNothing);
    board.dispose();
  });

  testWidgets('a reminder with many waiting offers Acknowledge all', (
    tester,
  ) async {
    final (src, board) = await pumpQueue(tester);
    await tester.tap(find.text('Live').first);
    await tester.pumpAndSettle();
    final tamper = board.unacknowledged.firstWhere((a) => a.kind == 'tamper');
    board.apply(
      alarmEv(
        'alarm.escalated',
        tamper.cameraId,
        tamper.id,
        'tamper',
        extra: {'priority': 3, 'escalations': 1, 'waiting_seconds': 2400},
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Acknowledge all 4'));
    await tester.pumpAndSettle();
    // On the Alarms page, asking once for the whole queue.
    expect(find.text('Acknowledge 4 alarms?'), findsOneWidget);
    await tester.tap(find.widgetWithText(FilledButton, 'Acknowledge').last);
    await tester.pumpAndSettle();
    expect(find.text('Acknowledged 4 alarms.'), findsOneWidget);
    expect(src.calls.where((c) => c.startsWith('ack ')), hasLength(1));
    board.dispose();
  });

  testWidgets('resolving asks for an outcome when the settings say so', (
    tester,
  ) async {
    final (src, board) = await pumpQueue(
      tester,
      settings: const AlarmSettings(
        dispositions: standardOutcomes,
        requireDisposition: true,
      ),
    );
    src.settingsError = const ApiException(500, 'The server is busy.');
    await tester.tap(find.text('Resolve'));
    await tester.pumpAndSettle();
    expect(
      find.text('Could not load the outcomes: The server is busy.'),
      findsOneWidget,
    );
    await tester.tap(find.text('Try again'));
    await tester.pumpAndSettle();
    expect(find.text('Choose an outcome to resolve it.'), findsOneWidget);
    FilledButton resolve() => tester.widget<FilledButton>(
      find.descendant(
        of: find.byType(AlertDialog),
        matching: find.widgetWithText(FilledButton, 'Resolve'),
      ),
    );
    expect(resolve().onPressed, isNull);
    await tester.tap(find.text('False alarm: weather, animals or light'));
    await tester.pumpAndSettle();
    expect(find.text('Choose an outcome to resolve it.'), findsNothing);
    expect(resolve().onPressed, isNotNull);
    await tester.enterText(
      find.descendant(
        of: find.byType(AlertDialog),
        matching: find.byType(TextField),
      ),
      'Fox on the fence',
    );
    await tester.tap(
      find.descendant(
        of: find.byType(AlertDialog),
        matching: find.widgetWithText(FilledButton, 'Resolve'),
      ),
    );
    await tester.pumpAndSettle();
    expect(
      src.calls,
      contains('resolve 2: false_environment: Fox on the fence'),
    );
    expect(find.text('Resolved: Fire on Front'), findsOneWidget);
    expect(card('Fire on Front'), findsNothing, reason: 'it left the queue');
    expect(
      find.text('Resolved by op: False alarm: weather, animals or light'),
      findsOneWidget,
      reason: 'the panel stays on it',
    );
    board.dispose();
  });

  testWidgets('without the setting, an alarm resolves with no outcome', (
    tester,
  ) async {
    final (src, board) = await pumpQueue(tester);
    await tester.tap(find.text('Resolve'));
    await tester.pumpAndSettle();
    expect(find.text('What was the outcome? (optional)'), findsOneWidget);
    await tester.tap(
      find.descendant(
        of: find.byType(AlertDialog),
        matching: find.widgetWithText(FilledButton, 'Resolve'),
      ),
    );
    await tester.pumpAndSettle();
    expect(src.calls, contains('resolve 2: : '));
    board.dispose();
  });

  testWidgets('a snoozed alarm leaves the waiting queue until it is back', (
    tester,
  ) async {
    final (src, board) = await pumpQueue(tester);
    await tester.tap(find.text('Snooze'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('15 minutes'));
    await tester.pumpAndSettle();
    expect(src.calls, contains('snooze 2: 15: '));
    expect(
      find.text('Snoozed for 15 min. It comes back by itself.'),
      findsOneWidget,
    );
    expect(find.text('To acknowledge (3)'), findsOneWidget);
    expect(find.text('CRITICAL'), findsNothing);
    expect(card('Fire on Front'), findsNothing, reason: 'folded away');
    expect(find.bySemanticsLabel('Critical: 0 waiting'), findsOneWidget);
    expect(find.text('Snoozed (1)'), findsOneWidget);
    // The message covers the foot of the queue until it goes.
    ScaffoldMessenger.of(tester.element(find.text('Snoozed (1)')))
        .hideCurrentSnackBar();
    await tester.pumpAndSettle();
    await tester.tap(find.text('Snoozed (1)'));
    await tester.pumpAndSettle();
    expect(
      inCard('Fire on Front', find.textContaining('Snoozed until')),
      findsOneWidget,
    );
    expect(
      inCard('Fire on Front', find.byType(Checkbox)),
      findsNothing,
      reason: 'snoozed alarms are not ticked',
    );

    // It is still open beside the queue, to bring back early.
    await tester.tap(find.text('Bring it back'));
    await tester.pumpAndSettle();
    expect(src.calls, contains('snooze 2: 0: '));
    expect(find.text('Back in the queue.'), findsOneWidget);
    expect(find.text('To acknowledge (4)'), findsOneWidget);
    expect(find.text('Snoozed (1)'), findsNothing);

    // Another time: up to 8 hours.
    await tester.tap(find.text('Snooze'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Other time...'));
    await tester.pumpAndSettle();
    final minutes = find.widgetWithText(TextField, 'Minutes');
    await tester.enterText(minutes, '500');
    await tester.tap(find.widgetWithText(FilledButton, 'Snooze'));
    await tester.pumpAndSettle();
    expect(find.text('Snooze for 1 to 480 minutes.'), findsOneWidget);
    await tester.enterText(minutes, '45');
    await tester.enterText(
      find.widgetWithText(TextField, 'Note (optional)'),
      'Engineer on site',
    );
    await tester.tap(find.widgetWithText(FilledButton, 'Snooze'));
    await tester.pumpAndSettle();
    expect(src.calls, contains('snooze 2: 45: Engineer on site'));
    board.dispose();
  });

  testWidgets('forwarding picks someone who can take it', (tester) async {
    final (src, board) = await pumpQueue(tester);
    src.targetsError = const ApiException(0, 'Cannot reach the server.');
    await tester.tap(find.text('Forward'));
    await tester.pumpAndSettle();
    expect(
      find.text('Could not load who can take it: Cannot reach the server.'),
      findsOneWidget,
    );
    await tester.tap(find.text('Try again'));
    await tester.pumpAndSettle();
    expect(find.text('alex'), findsOneWidget);
    expect(find.text('Admin'), findsOneWidget);
    FilledButton forward() => tester.widget<FilledButton>(
      find.widgetWithText(FilledButton, 'Forward'),
    );
    expect(forward().onPressed, isNull, reason: 'nobody picked yet');
    await tester.tap(find.text('alex'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(TextField, 'Note (optional)'),
      'Gate camera',
    );
    await tester.tap(find.widgetWithText(FilledButton, 'Forward'));
    await tester.pumpAndSettle();
    expect(
      src.calls,
      containsAll(['targets 2', 'forward 2: alex: Gate camera']),
    );
    expect(find.text('Forwarded to alex.'), findsOneWidget);
    expect(
      inCard('Fire on Front', find.text('Forwarded to alex')),
      findsOneWidget,
    );

    // With nobody else to take it, the dialog says why.
    src.targets = const [];
    await tester.tap(find.text('Forward'));
    await tester.pumpAndSettle();
    expect(
      find.textContaining('Nobody else can take this alarm'),
      findsOneWidget,
    );
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    board.dispose();
  });

  testWidgets('viewers and older servers get no handling buttons', (
    tester,
  ) async {
    final (_, board) = await pumpQueue(
      tester,
      user: const User(id: 4, username: 'guard', role: 'viewer'),
    );
    expect(find.text('Resolve'), findsNothing);
    expect(find.text('Snooze'), findsNothing);
    expect(find.text('Forward'), findsNothing);
    expect(find.text('Acknowledge'), findsNothing);
    expect(find.byType(Checkbox), findsNothing);
    expect(find.text('Select all'), findsNothing);
    board.dispose();
  });

  testWidgets('an older server\'s alarm can still be acknowledged', (
    tester,
  ) async {
    final (_, board) = await pumpQueue(
      tester,
      alarms: [
        Alarm(
          id: 9,
          cameraId: 1,
          kind: 'tamper',
          started: DateTime.now().subtract(const Duration(minutes: 3)),
        ),
      ],
    );
    expect(find.text('Acknowledge'), findsOneWidget);
    expect(find.text('Resolve'), findsNothing);
    expect(find.text('Snooze'), findsNothing);
    expect(find.text('Forward'), findsNothing);
    expect(inCard('Tampering on Front', find.text('High')), findsOneWidget);
    board.dispose();
  });

  testWidgets('the timeline shows every step with who did it', (tester) async {
    DateTime at(int m) => DateTime.now().subtract(Duration(minutes: 20 - m));
    AlarmNote step(int m, String action, String by, [String detail = '']) =>
        AlarmNote(
          id: m,
          at: at(m),
          by: by,
          text: action == 'note' ? 'Checked the gate' : '',
          action: action,
          detail: detail,
        );
    final (_, board) = await pumpQueue(
      tester,
      alarms: [
        waitingAlarm(7, minutesAgo: 20).copyWith(
          history: [
            step(1, 'claimed', 'sam'),
            step(2, 'forwarded', 'sam', 'alex'),
            step(3, 'note', 'alex'),
            step(4, 'snoozed', 'alex', '15'),
            step(5, 'snoozed', 'alex', '0'),
            step(6, 'escalated', '', '1'),
            step(7, 'escalated', '', '2'),
            step(8, 'released', 'alex'),
            step(9, 'acknowledged', 'rule: Night'),
            step(10, 'resolved', 'op', 'genuine'),
          ],
        ),
      ],
    );
    for (final line in [
      'Alarm started',
      'sam took it',
      'sam forwarded it to alex',
      'Checked the gate',
      'alex snoozed it for 15 min',
      'alex brought it back',
      'Escalated: nobody has acknowledged it',
      'Escalated again: nobody has acknowledged it (2 times so far)',
      'alex let it go',
      'Acknowledged by rule: Night',
      'Resolved by op: Genuine: police or keyholder called',
    ]) {
      // Each line reads "what happened  13:05".
      expect(
        find.textContaining(line, findRichText: true),
        findsOneWidget,
        reason: line,
      );
    }
    board.dispose();
  });

  testWidgets('an alarm forwarded to you says so, with a way to open it', (
    tester,
  ) async {
    setSize(tester, const Size(1500, 1000));
    final src = LifecycleSource()..alarmList = [waitingAlarm(6)];
    final board = Board(src);
    await board.refresh();
    await tester.pumpWidget(
      app(
        board,
        Views.starter([1]),
        const User(id: 5, username: 'alex', role: 'operator'),
        actions: videoActions(),
      ),
    );
    await tester.pumpAndSettle();
    board.apply(
      alarmEv(
        'alarm.forwarded',
        1,
        6,
        'tamper',
        extra: {'by': 'sam', 'to': 'jo', 'note': ''},
      ),
    );
    await tester.pumpAndSettle();
    expect(find.textContaining('forwarded an alarm'), findsNothing);
    board.apply(
      alarmEv(
        'alarm.forwarded',
        1,
        6,
        'tamper',
        extra: {'by': 'sam', 'to': 'Alex', 'note': ''},
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('sam forwarded an alarm to you'), findsOneWidget);
    await tester.tap(find.text('Open'));
    await tester.pumpAndSettle();
    expect(find.byType(AlarmResponsePanel), findsOneWidget);
    expect(find.text('Forwarded to you'), findsOneWidget);
    board.dispose();
  });

  testWidgets('the event monitor puts waiting alarms most urgent first', (
    tester,
  ) async {
    final src = LifecycleSource()..alarmList = mixedQueue();
    final board = Board(src);
    await board.refresh();
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: Scaffold(
          body: SizedBox(
            width: 320,
            child: EventDock(
              board: board,
              actions: const VmsActions(),
              openAlarms: () {},
              close: () {},
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Waiting'));
    await tester.pumpAndSettle();
    final ys = [
      for (final t in ['Fire', 'Tampering', 'Input', 'Door held open'])
        tester.getTopLeft(find.text(t)).dy,
    ];
    expect(ys, orderedEquals([...ys]..sort()));
    expect(find.text('Critical'), findsOneWidget);
    expect(find.text('High'), findsNWidgets(2));
    board.dispose();
  });

  group('priority badges', () {
    testWidgets('each level has its own word and icon', (tester) async {
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: const Row(
            children: [
              PriorityBadge(1),
              PriorityBadge(2),
              PriorityBadge(3),
              PriorityBadge(4),
            ],
          ),
        ),
      );
      for (final (p, word, icon) in [
        (4, 'Critical', Icons.crisis_alert),
        (3, 'High', Icons.priority_high),
        (2, 'Normal', Icons.info_outline),
        (1, 'Low', Icons.low_priority),
      ]) {
        expect(find.text(word), findsOneWidget);
        expect(find.byIcon(icon), findsOneWidget);
        expect(find.bySemanticsLabel('$word priority'), findsOneWidget);
        expect(priorityLabel(p), word);
      }
    });

    for (final brightness in Brightness.values) {
      testWidgets('read at WCAG AA in the ${brightness.name} theme', (
        tester,
      ) async {
        late BuildContext ctx;
        await tester.pumpWidget(
          MaterialApp(
            theme: buildTheme(brightness),
            home: Builder(
              builder: (c) {
                ctx = c;
                return const SizedBox();
              },
            ),
          ),
        );
        final theme = Theme.of(ctx);
        for (final p in [1, 2, 3, 4]) {
          final c = priorityBadgeColors(ctx, p);
          expect(
            contrastRatio(c.text, c.fill),
            greaterThanOrEqualTo(4.5),
            reason: '${priorityLabel(p)} words on its badge',
          );
          if (!priorityFilled(p)) {
            for (final bg in [
              theme.colorScheme.surface,
              theme.colorScheme.surfaceContainerLow,
            ]) {
              expect(
                contrastRatio(c.border, bg),
                greaterThanOrEqualTo(3),
                reason: '${priorityLabel(p)} outline on the page',
              );
            }
          }
        }
        expect(
          PriorityColors.read(ctx).critical,
          StateColors.read(ctx).alarm,
          reason: 'critical is the alarm red',
        );
      });
    }
  });
}

/// Pages of older alarms that can be held back until [hold] completes,
/// noting the priority each was asked for.
class _HeldPages extends PagedSource {
  _HeldPages({super.pageSize});

  Completer<void>? hold;
  final priorities = <int>[];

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
    final page = await super.alarms(
      cameraId: cameraId,
      after: after,
      before: before,
      olderThan: olderThan,
      unacked: unacked,
      limit: limit,
      byPriority: byPriority,
      minPriority: minPriority,
      state: state,
    );
    if (olderThan != null) {
      priorities.add(minPriority);
      await hold?.future;
    }
    return page;
  }
}
