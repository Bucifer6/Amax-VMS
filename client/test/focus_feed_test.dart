import 'dart:async';

import 'package:amax_vms/api/event_prefs.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/event_feed.dart';
import 'package:amax_vms/screens/event_prefs.dart';
import 'package:amax_vms/screens/focus.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart';

const admin = User(id: 1, username: 'john', role: 'admin');
const viewer = User(id: 2, username: 'guard', role: 'viewer');

final t0 = DateTime.now().subtract(const Duration(hours: 2));

Alarm alarm(
  int id,
  int minutes, {
  String kind = 'tamper',
  bool acked = false,
  bool auto = false,
  DateTime? snoozedUntil,
}) => Alarm(
  id: id,
  cameraId: 1,
  kind: kind,
  started: t0.add(Duration(minutes: minutes)),
  acked: acked || auto ? t0.add(Duration(minutes: minutes)) : null,
  ackedBy: auto ? 'Automatic' : (acked ? 'op' : ''),
  autoAcknowledged: auto,
  snoozedUntil: snoozedUntil,
);

List<int> ids(List<Alarm> list) => [for (final a in list) a.id];

/// The Focus page's events beside nothing else.
Future<void> pumpFeed(
  WidgetTester tester,
  Board board, {
  User user = admin,
  VmsActions actions = const VmsActions(),
  ValueChanged<int>? onPick,
  double textScale = 1,
  Size size = const Size(420, 1400),
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      builder: (context, child) => MediaQuery(
        data: MediaQuery.of(context)
            .copyWith(textScaler: TextScaler.linear(textScale)),
        child: child!,
      ),
      home: Scaffold(
        body: ListenableBuilder(
          listenable: board,
          builder: (_, _) => EventFeed(
            board: board,
            user: user,
            actions: actions,
            onPick: onPick ?? (_) {},
          ),
        ),
      ),
    ),
  );
  await tester.pump();
}

Finder card(int id) => find.byKey(ValueKey('event-$id'));

void main() {
  group('the Focus feed order', () {
    test('pins alarms waiting, newest first, above everything else', () {
      final feed = focusFeed([
        alarm(1, 0),
        alarm(2, 5, acked: true),
        alarm(3, 3),
        alarm(4, 4, kind: 'person'),
        alarm(5, 1),
      ]);
      expect(ids(feed.pinned), [3, 5, 1]);
      expect(ids(feed.rest), [2, 4]);
    });

    test('an acknowledged alarm goes down among the rest in time order', () {
      final before = [alarm(1, 0), alarm(2, 2), alarm(3, 4, kind: 'person')];
      expect(ids(focusFeed(before).pinned), [2, 1]);
      final after = [
        alarm(1, 0),
        alarm(2, 2, acked: true),
        alarm(3, 4, kind: 'person'),
      ];
      final feed = focusFeed(after);
      expect(ids(feed.pinned), [1]);
      expect(ids(feed.rest), [3, 2]);
    });

    test('a new alarm comes in at the top', () {
      final feed = focusFeed([alarm(1, 0), alarm(2, 9), alarm(3, 5)]);
      expect(feed.pinned.first.id, 2);
    });

    test('alarms acknowledged automatically are never pinned', () {
      final feed = focusFeed([alarm(1, 0), alarm(2, 9, auto: true)]);
      expect(ids(feed.pinned), [1]);
      expect(ids(feed.rest), [2]);
    });

    test('snoozed alarms stay pinned until acknowledged, under those '
        'waiting; the rest are cut at the limit', () {
      final later = DateTime.now().add(const Duration(hours: 1));
      final feed = focusFeed([
        alarm(1, 0, snoozedUntil: later),
        alarm(2, 20, snoozedUntil: later),
        alarm(3, 1),
        for (var i = 4; i < 14; i++) alarm(i, i, kind: 'person'),
      ], limit: 5);
      expect(ids(feed.pinned), [3, 2, 1]);
      expect(ids(feed.rest), [13, 12, 11, 10, 9]);
      // A new alarm still comes in at the very top.
      expect(
        focusFeed([alarm(2, 20, snoozedUntil: later), alarm(5, 30)])
            .pinned
            .first
            .id,
        5,
      );
      // Acknowledged, a snoozed alarm goes down among the rest.
      final acked = focusFeed([
        alarm(1, 0, snoozedUntil: later, acked: true),
        alarm(4, 4, kind: 'person'),
      ]);
      expect(acked.pinned, isEmpty);
      expect(ids(acked.rest), [4, 1]);
    });
  });

  group('live events', () {
    test(
      'an alarm acknowledged as it starts never waits, and keeps its picture',
      () async {
        final src = FakeSource();
        final board = Board(src);
        addTearDown(board.dispose);
        await board.start();
        src.feed.add(
          alarmEv(
            'alarm.started',
            1,
            7,
            'tamper',
            extra: {'auto_acknowledged': true, 'acked_by': 'Automatic'},
          ),
        );
        src.feed.add(
          alarmEv(
            'alarm.acknowledged',
            1,
            7,
            'tamper',
            extra: {'by': 'Automatic', 'automatic': true},
          ),
        );
        src.feed.add(alarmEv('alarm.picture', 1, 7, 'tamper'));
        // A picture of an alarm the board doesn't hold changes nothing.
        src.feed.add(alarmEv('alarm.picture', 1, 99, 'tamper'));
        await Future<void>.delayed(Duration.zero);
        final a = board.alarms.singleWhere((a) => a.id == 7);
        expect(a.autoAcknowledged, isTrue);
        expect(a.ackedBy, 'Automatic');
        expect(a.acked, isNotNull);
        expect(a.hasPicture, isTrue);
        expect(a.waiting, isFalse);
        expect(board.unacknowledged, isEmpty);
        expect(board.alarms.where((a) => a.id == 99), isEmpty);
        expect(focusFeed(board.shownAlarms).pinned, isEmpty);
      },
    );

    test('a new alarm is pinned; acknowledging moves it down', () async {
      final src = FakeSource()..alarmList = [alarm(1, -60, kind: 'person')];
      final board = Board(src);
      addTearDown(board.dispose);
      await board.start();
      src.feed.add(alarmEv('alarm.started', 1, 2, 'tamper'));
      await Future<void>.delayed(Duration.zero);
      var feed = focusFeed(board.shownAlarms);
      expect(ids(feed.pinned), [2]);
      expect(ids(feed.rest), [1]);
      src.alarmList = [
        ...src.alarmList,
        board.alarms.singleWhere((a) => a.id == 2),
      ];
      await board.acknowledge(board.alarms.singleWhere((a) => a.id == 2));
      feed = focusFeed(board.shownAlarms);
      expect(feed.pinned, isEmpty);
      expect(ids(feed.rest), [2, 1]);
    });

    test('a picture that comes before a refresh answer is kept', () async {
      final src = SlowSource();
      final board = Board(src);
      addTearDown(board.dispose);
      await board.start();
      src.alarmList = [alarm(3, 0)];
      src.hold = Completer<void>();
      final refreshing = board.refresh();
      await Future<void>.delayed(Duration.zero);
      src.feed.add(alarmEv('alarm.started', 1, 3, 'tamper'));
      src.feed.add(alarmEv('alarm.picture', 1, 3, 'tamper'));
      await Future<void>.delayed(Duration.zero);
      src.hold!.complete();
      await refreshing;
      expect(board.alarms.singleWhere((a) => a.id == 3).hasPicture, isTrue);
    });
  });

  group('the feed', () {
    testWidgets('pins waiting alarms with Acknowledge; the rest below', (
      tester,
    ) async {
      final now = DateTime.now();
      final src = FakeSource()
        ..alarmList = [
          Alarm(
            id: 1,
            cameraId: 1,
            kind: 'tamper',
            started: now.subtract(const Duration(minutes: 9)),
          ),
          Alarm(
            id: 2,
            cameraId: 1,
            kind: 'person',
            started: now.subtract(const Duration(minutes: 5)),
          ),
          Alarm(
            id: 3,
            cameraId: 2,
            kind: 'input',
            started: now.subtract(const Duration(minutes: 1)),
          ),
          Alarm(
            id: 4,
            cameraId: 2,
            kind: 'tamper',
            started: now.subtract(const Duration(minutes: 3)),
            acked: now,
            ackedBy: 'Automatic',
            autoAcknowledged: true,
          ),
        ];
      final board = Board(src);
      addTearDown(board.dispose);
      await board.refresh();
      await pumpFeed(tester, board);
      double top(int id) => tester.getTopLeft(card(id)).dy;
      // Waiting alarms first, newest first; then the rest, newest first.
      expect(top(3), lessThan(top(1)));
      expect(top(1), lessThan(top(4)));
      expect(top(4), lessThan(top(2)));
      expect(
        find.descendant(of: card(3), matching: find.text('Acknowledge')),
        findsOneWidget,
      );
      expect(
        find.descendant(of: card(4), matching: find.text('Acknowledge')),
        findsNothing,
      );
      expect(
        find.descendant(
          of: card(4),
          matching: find.text('Acknowledged automatically'),
        ),
        findsOneWidget,
      );
      // Time to the second, with the camera.
      final seconds = RegExp(r'^\d\d:\d\d:\d\d');
      expect(
        find.descendant(
          of: card(3),
          matching: find.byWidgetPredicate(
            (w) => w is Text && seconds.hasMatch(w.data ?? ''),
          ),
        ),
        findsOneWidget,
      );
      expect(
        find.descendant(of: card(3), matching: find.text('Yard')),
        findsOneWidget,
      );

      // Acknowledging moves it down among the rest, in time order.
      src.alarmList = [...board.alarms];
      await tester.tap(
        find.descendant(of: card(3), matching: find.text('Acknowledge')),
      );
      await tester.pumpAndSettle();
      expect(src.acked, [3]);
      expect(top(1), lessThan(top(3)));
      expect(top(3), lessThan(top(4)));
    });

    testWidgets('a snoozed alarm stays pinned, with Acknowledge', (
      tester,
    ) async {
      final now = DateTime.now();
      final src = FakeSource()
        ..alarmList = [
          Alarm(
            id: 1,
            cameraId: 1,
            kind: 'tamper',
            started: now.subtract(const Duration(minutes: 9)),
          ),
          Alarm(
            id: 2,
            cameraId: 1,
            kind: 'input',
            started: now.subtract(const Duration(minutes: 1)),
            snoozedUntil: now.add(const Duration(hours: 1)),
            snoozedBy: 'op',
          ),
          Alarm(
            id: 3,
            cameraId: 2,
            kind: 'person',
            started: now.subtract(const Duration(minutes: 5)),
          ),
        ];
      final board = Board(src);
      addTearDown(board.dispose);
      await board.refresh();
      await pumpFeed(tester, board);
      double top(int id) => tester.getTopLeft(card(id)).dy;
      // Waiting, then snoozed, then the rest.
      expect(top(1), lessThan(top(2)));
      expect(top(2), lessThan(top(3)));
      expect(find.text('Waiting for acknowledgement'.toUpperCase()), findsOne);
      expect(
        find.descendant(
          of: card(2),
          matching: find.textContaining('Snoozed until'),
        ),
        findsOneWidget,
      );
      expect(
        find.descendant(of: card(2), matching: find.text('Acknowledge')),
        findsOneWidget,
      );
      // Acknowledged, it goes down among the rest, in time order.
      src.alarmList = [...board.alarms];
      await tester.tap(
        find.descendant(of: card(2), matching: find.text('Acknowledge')),
      );
      await tester.pumpAndSettle();
      expect(src.acked, [2]);
      expect(tester.getTopLeft(find.text('RECENT')).dy, lessThan(top(2)));
      expect(top(2), lessThan(top(3)));
      expect(
        find.descendant(of: card(2), matching: find.text('Acknowledge')),
        findsNothing,
      );
    });

    testWidgets('screen readers hear each card\'s priority', (tester) async {
      final semantics = tester.ensureSemantics();
      final now = DateTime.now();
      final src = FakeSource()
        ..alarmList = [
          Alarm(
            id: 1,
            cameraId: 1,
            kind: 'tamper',
            priority: 4,
            lifecycle: true,
            started: now.subtract(const Duration(minutes: 2)),
          ),
          // An older server sends no priority: the kind's own is shown.
          Alarm(
            id: 2,
            cameraId: 2,
            kind: 'person',
            started: now.subtract(const Duration(minutes: 5)),
          ),
        ];
      final board = Board(src);
      addTearDown(board.dispose);
      await board.refresh();
      await pumpFeed(tester, board);
      // What a screen reader says for each card's details.
      String heard(int id, String kind) => tester
          .getSemantics(
            find.descendant(of: card(id), matching: find.text(kind)).first,
          )
          .label;
      expect(
        heard(1, 'Tampering'),
        matches(RegExp(r'^Tampering, Critical priority, Front, .*Waiting$')),
      );
      expect(heard(2, 'Person'), startsWith('Person, Normal priority, Yard, '));
      semantics.dispose();
    });

    testWidgets('viewers see the waiting alarms without Acknowledge', (
      tester,
    ) async {
      final src = FakeSource()
        ..alarmList = [
          Alarm(id: 1, cameraId: 1, kind: 'tamper', started: DateTime.now()),
        ];
      final board = Board(src);
      addTearDown(board.dispose);
      await board.refresh();
      await pumpFeed(tester, board, user: viewer);
      expect(card(1), findsOneWidget);
      expect(find.text('Acknowledge'), findsNothing);
      expect(find.text('Waiting'), findsOneWidget);
    });

    testWidgets('selecting a card picks its camera', (tester) async {
      final src = FakeSource()
        ..alarmList = [
          Alarm(id: 1, cameraId: 2, kind: 'tamper', started: DateTime.now()),
        ];
      final board = Board(src);
      addTearDown(board.dispose);
      await board.refresh();
      int? picked;
      await pumpFeed(tester, board, onPick: (id) => picked = id);
      await tester.tap(
        find.descendant(of: card(1), matching: find.text('Yard')),
      );
      expect(picked, 2);
    });

    testWidgets(
      'with motion logged only, a note offers to show it in Events I see',
      (tester) async {
        final src = PrefsSource()..saved = builtInEventPrefs;
        final board = Board(src);
        addTearDown(board.dispose);
        await board.refresh();
        expect(board.prefs.levelFor('motion').visible, isFalse);
        await pumpFeed(tester, board, size: const Size(420, 2400));
        expect(
          find.text('Motion is logged only, so it isn\'t listed here.'),
          findsOneWidget,
        );
        await tester.tap(find.text('Show motion'));
        await tester.pumpAndSettle();
        expect(find.byType(MyEventPrefsPage), findsOneWidget);
        expect(
          find.textContaining('Motion is set to Show here: save to keep it.'),
          findsOneWidget,
        );
        await tester.tap(find.text('Save'));
        await tester.pumpAndSettle();
        expect(src.saved!.levelFor('motion'), EventLevel.show);
        expect(board.prefs.levelFor('motion').visible, isTrue);
      },
    );

    testWidgets('no note once motion is shown', (tester) async {
      final src = PrefsSource();
      final board = Board(src);
      addTearDown(board.dispose);
      await board.refresh();
      await pumpFeed(tester, board);
      expect(find.text('Show motion'), findsNothing);
    });

    for (final width in [420.0, 360.0]) {
      testWidgets('fits 200% text at ${width.toInt()} px wide', (tester) async {
        final src = FakeSource()
          ..alarmList = [
            Alarm(
              id: 1,
              cameraId: 1,
              kind: 'door_forced',
              source: 'access',
              started: DateTime.now(),
              claimed: DateTime.now(),
              claimedBy: 'somebody with a long name',
            ),
            Alarm(
              id: 2,
              cameraId: 2,
              kind: 'line_crossing',
              started: DateTime.now(),
            ),
            Alarm(
              id: 3,
              cameraId: 2,
              kind: 'tamper',
              started: DateTime.now(),
              acked: DateTime.now(),
              autoAcknowledged: true,
              ackedBy: 'Automatic',
            ),
          ];
        final board = Board(src);
        addTearDown(board.dispose);
        await board.refresh();
        await pumpFeed(tester, board, textScale: 2, size: Size(width, 3000));
        expect(tester.takeException(), isNull);
        expect(card(1), findsOneWidget);
        expect(card(3), findsOneWidget);
      });
    }
  });

  group('the Focus page', () {
    Future<Board> pumpFocus(WidgetTester tester, {required bool wide}) async {
      tester.view.physicalSize = wide
          ? const Size(1400, 900)
          : const Size(400, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final src = FakeSource()
        ..alarmList = [
          Alarm(id: 1, cameraId: 1, kind: 'tamper', started: DateTime.now()),
        ];
      final board = Board(src);
      addTearDown(board.dispose);
      await board.refresh();
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: Scaffold(
            body: FocusPage(
              board: board,
              user: admin,
              actions: const VmsActions(),
              wide: wide,
            ),
          ),
        ),
      );
      await tester.pump();
      return board;
    }

    testWidgets('keeps the camera cards with the events beside them', (
      tester,
    ) async {
      await pumpFocus(tester, wide: true);
      expect(find.bySemanticsLabel(RegExp('Front, Alarm')), findsOneWidget);
      expect(find.byType(EventFeed), findsOneWidget);
      expect(card(1), findsOneWidget);
    });

    testWidgets('on a narrow screen a switch flips to the events', (
      tester,
    ) async {
      await pumpFocus(tester, wide: false);
      expect(find.byType(EventFeed), findsNothing);
      expect(find.bySemanticsLabel(RegExp('Front, Alarm')), findsOneWidget);
      await tester.tap(find.text('Events (1)'));
      await tester.pump();
      expect(find.byType(EventFeed), findsOneWidget);
      expect(card(1), findsOneWidget);
      await tester.tap(find.text('Cameras'));
      await tester.pump();
      expect(find.byType(EventFeed), findsNothing);
    });
  });
}
