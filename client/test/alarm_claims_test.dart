import 'package:amax_vms/api/event_prefs.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/alarms.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/views.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'alarm_lifecycle_test.dart' show LifecycleSource, waitingAlarm;
import 'alarm_queue_test.dart' show card, op;
import 'shell_test.dart' show app, openPage, setSize, videoActions;

/// A server that keeps what each history page asked for, and, like a
/// server from this version, answers claimed=me with the user's own
/// alarms; with [old], it ignores claimed as older servers do.
class _ClaimSource extends LifecycleSource {
  _ClaimSource({this.old = false});

  final bool old;
  final claims = <String>[];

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
    if (olderThan != null) claims.add(claimed);
    final list = await super.alarms(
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
    final kept = [
      for (final a in list)
        if (old ||
            claimed.isEmpty ||
            AlarmClaim.of(a, op.username).wire == claimed)
          a,
    ];
    // History comes a page of two at a time.
    return unacked ? kept : kept.take(2).toList();
  }
}

final _now = DateTime.now();

Alarm _mine(Alarm a) => a.copyWith(claimed: () => _now, claimedBy: 'op');

/// The queue: a fire op took, tampering forwarded to "OP" (the same
/// user, in capitals), an input alex has, and a door held open nobody
/// has. Motion never waits.
List<Alarm> _queue() => [
  _mine(waitingAlarm(1, kind: 'fire', priority: 4, minutesAgo: 1)),
  waitingAlarm(
    2,
    kind: 'tamper',
    minutesAgo: 2,
  ).copyWith(claimed: () => _now, claimedBy: 'OP', forwardedTo: 'OP'),
  waitingAlarm(
    3,
    kind: 'input',
    minutesAgo: 3,
  ).copyWith(claimed: () => _now, claimedBy: 'alex'),
  waitingAlarm(4, kind: 'door_held', priority: 2, minutesAgo: 4),
  waitingAlarm(5, kind: 'motion', priority: 1),
];

Future<Board> _pump(
  WidgetTester tester,
  LifecycleSource src, {
  EventPrefs? prefs,
}) async {
  // Tall enough that every card in the queue is built.
  setSize(tester, const Size(1500, 1600));
  final board = Board(src);
  addTearDown(board.dispose);
  if (prefs != null) board.prefs = prefs;
  await board.refresh();
  await tester.pumpWidget(
    app(board, Views.starter([1]), op, actions: videoActions()),
  );
  await tester.pumpAndSettle();
  await openPage(tester, 'Alarms');
  await tester.pumpAndSettle();
  return board;
}

Finder _chip(String label) => find.widgetWithText(ChoiceChip, label);

List<String> _shown(WidgetTester tester) => [
  for (final title in const [
    'Fire on Front',
    'Tampering on Front',
    'Input on Front',
    'Door held open on Front',
  ])
    if (card(title).evaluate().isNotEmpty) title,
];

void main() {
  testWidgets('the queue\'s chips say who has each alarm, with counts', (
    tester,
  ) async {
    final semantics = tester.ensureSemantics();
    await _pump(tester, LifecycleSource()..alarmList = _queue());
    expect(_chip('All (4)'), findsOneWidget);
    expect(_chip('Mine (2)'), findsOneWidget);
    expect(_chip('Others have (1)'), findsOneWidget);
    expect(_chip('Nobody has (1)'), findsOneWidget);
    // Screen readers hear the word and the number of alarms.
    expect(find.bySemanticsLabel(RegExp(r'^Mine, 2 alarms')), findsOneWidget);
    expect(_shown(tester), hasLength(4));

    // Mine: what op took, and what was forwarded to them.
    await tester.tap(_chip('Mine (2)'));
    await tester.pumpAndSettle();
    expect(_shown(tester), ['Fire on Front', 'Tampering on Front']);
    // The counts stay, so the chips hide nothing unsaid.
    expect(_chip('All (4)'), findsOneWidget);
    expect(find.textContaining('hidden by the filters'), findsNothing);

    await tester.tap(_chip('Others have (1)'));
    await tester.pumpAndSettle();
    expect(_shown(tester), ['Input on Front']);

    await tester.tap(_chip('Nobody has (1)'));
    await tester.pumpAndSettle();
    expect(_shown(tester), ['Door held open on Front']);

    // The chips count only what the other filters leave.
    await tester.tap(_chip('All (4)'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Any priority'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('High and above').last);
    await tester.pumpAndSettle();
    expect(_chip('All (3)'), findsOneWidget);
    expect(_chip('Nobody has (0)'), findsOneWidget);
    expect(find.text('1 alarm waiting hidden by the filters'), findsOneWidget);
    semantics.dispose();
  });

  testWidgets('each chip says when it has nothing, with a way back', (
    tester,
  ) async {
    final board = await _pump(
      tester,
      LifecycleSource()
        ..alarmList = [
          waitingAlarm(1, kind: 'fire', priority: 4),
          _mine(waitingAlarm(2, kind: 'tamper')),
        ],
    );
    await tester.tap(_chip('Others have (0)'));
    await tester.pumpAndSettle();
    expect(find.text('Nobody else has an alarm'), findsOneWidget);
    await tester.tap(find.text('Show all'));
    await tester.pumpAndSettle();
    expect(_shown(tester), ['Fire on Front', 'Tampering on Front']);

    // Taking the fire makes both op's; nobody else's are left.
    await tester.tap(_chip('Nobody has (1)'));
    await tester.pumpAndSettle();
    expect(_shown(tester), ['Fire on Front']);
    await board.claim(board.alarm(1)!);
    await tester.pumpAndSettle();
    expect(find.text('Every alarm is in hand'), findsOneWidget);
    expect(_chip('Mine (2)'), findsOneWidget);

    // Letting both go leaves none of op's.
    await board.claim(board.alarm(1)!, release: true);
    await board.claim(board.alarm(2)!, release: true);
    await tester.pumpAndSettle();
    await tester.tap(_chip('Mine (0)'));
    await tester.pumpAndSettle();
    expect(find.text('None of yours'), findsOneWidget);
    expect(
      find.text(
        'Alarms you take with “I\'m on it”, or that are forwarded to you, '
        'appear here.',
      ),
      findsOneWidget,
    );
  });

  testWidgets('Nobody has never claims alarms are in hand when none wait', (
    tester,
  ) async {
    await _pump(tester, LifecycleSource());
    await tester.tap(_chip('Nobody has (0)'));
    await tester.pumpAndSettle();
    expect(find.text('Every alarm is in hand'), findsNothing);
    expect(find.text('Nothing to acknowledge'), findsOneWidget);
  });

  testWidgets('Nobody has says the filters hide the alarms that wait', (
    tester,
  ) async {
    await _pump(
      tester,
      LifecycleSource()
        ..alarmList = [waitingAlarm(1, kind: 'door_held', priority: 2)],
    );
    // Hide the door alarm by priority, then pick Nobody has.
    await tester.tap(find.byTooltip('Lowest priority shown'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Critical only').last);
    await tester.pumpAndSettle();
    await tester.tap(_chip('Nobody has (0)'));
    await tester.pumpAndSettle();
    expect(find.text('Every alarm is in hand'), findsNothing);
    expect(find.text('Nothing matches the filters'), findsOneWidget);
  });

  testWidgets('Only events I chose names what the button does', (tester) async {
    await _pump(
      tester,
      LifecycleSource()..alarmList = _queue(),
      prefs: const EventPrefs(kinds: {'input': EventLevel.log}),
    );
    expect(find.text('1 more hidden by the events you chose'), findsOneWidget);
    expect(_shown(tester), hasLength(3));
    await tester.tap(find.text('Show all'));
    await tester.pumpAndSettle();
    expect(_shown(tester), hasLength(4));
    expect(find.text('Only mine'), findsNothing);
    await tester.tap(find.text('Only events I chose'));
    await tester.pumpAndSettle();
    expect(_shown(tester), hasLength(3));
  });

  for (final old in [false, true]) {
    testWidgets(
      'History\'s Mine lists your own alarms and asks the server for them'
      '${old ? ' (an older server sends all)' : ''}',
      (tester) async {
        // The board holds the newest two; older ones are on the server.
        Alarm handled(int id, String kind, String by) => Alarm(
          id: id,
          cameraId: 1,
          kind: kind,
          started: _now.subtract(Duration(minutes: id)),
          ended: _now,
          acked: _now,
          ackedBy: by,
          claimed: by.isEmpty ? null : _now,
          claimedBy: by,
        );
        final src = _ClaimSource(old: old)
          ..alarmList = [
            handled(1, 'fire', 'op'),
            handled(2, 'tamper', 'alex'),
            handled(3, 'input', ''),
            handled(4, 'door_held', 'Op'),
          ];
        await _pump(tester, src);
        await tester.tap(find.text('History'));
        await tester.pumpAndSettle();
        // The queue's chips are not in the history; Mine is.
        expect(find.byType(ChoiceChip), findsNothing);
        expect(_shown(tester), ['Fire on Front', 'Tampering on Front']);
        await tester.tap(find.widgetWithText(FilterChip, 'Mine'));
        await tester.pumpAndSettle();
        expect(_shown(tester), ['Fire on Front']);
        await tester.tap(find.text('Load older alarms'));
        await tester.pumpAndSettle();
        expect(src.claims.last, 'me');
        // Door held open was op's ("Op"); the input was nobody's.
        expect(_shown(tester), ['Fire on Front', 'Door held open on Front']);

        // Turning Mine off lists everyone's again, from the newest.
        await tester.tap(find.widgetWithText(FilterChip, 'Mine'));
        await tester.pumpAndSettle();
        expect(_shown(tester), ['Fire on Front', 'Tampering on Front']);
        await tester.tap(find.text('Load older alarms'));
        await tester.pumpAndSettle();
        expect(src.claims.last, '');
        expect(find.byType(AlarmCard), findsNWidgets(4));
      },
    );
  }

  testWidgets('History\'s Mine says when you have had none', (tester) async {
    final src = _ClaimSource()
      ..alarmList = [
        Alarm(
          id: 1,
          cameraId: 1,
          kind: 'fire',
          started: _now,
          acked: _now,
          claimedBy: 'alex',
          claimed: _now,
        ),
      ];
    await _pump(tester, src);
    await tester.tap(find.text('History'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilterChip, 'Mine'));
    await tester.pumpAndSettle();
    expect(find.byType(AlarmCard), findsNothing);
    await tester.tap(find.text('Load older alarms'));
    await tester.pumpAndSettle();
    expect(find.text('None of yours'), findsOneWidget);
    await tester.tap(find.text('Show all'));
    await tester.pumpAndSettle();
    expect(find.byType(AlarmCard), findsOneWidget);
  });

  test('who has an alarm, whatever the case of the name', () {
    final a = waitingAlarm(1);
    expect(AlarmClaim.of(a, 'op'), AlarmClaim.nobody);
    expect(AlarmClaim.of(a.copyWith(claimedBy: 'OP'), 'op'), AlarmClaim.mine);
    expect(
      AlarmClaim.of(a.copyWith(claimedBy: 'alex'), 'op'),
      AlarmClaim.others,
    );
    expect(
      [for (final c in AlarmClaim.values) c.wire],
      ['me', 'others', 'none'],
    );
  });
}
