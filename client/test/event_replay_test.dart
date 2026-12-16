import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/event_replay.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/timeline.dart' show clock;
import 'package:amax_vms/ui/event_picture.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter/services.dart' show LogicalKeyboardKey;
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart';
import 'focus_feed_test.dart' show card, pumpFeed;

const s10 = Duration(seconds: 10), s20 = Duration(seconds: 20);

/// What the replay asked of the app: the recordings it listed, what it
/// played, exported and opened.
class Calls {
  final listed = <(String, DateTime, DateTime)>[];
  final played = <(int, String, DateTime, Duration)>[];
  final exported = <(int, DateTime, DateTime)>[];
  final opened = <(int, String, DateTime?)>[];

  VmsActions actions(
    Future<List<RecordingSpan>> Function(DateTime from, DateTime to) spans,
  ) => VmsActions(
    recordedSpans: (stream, from, to) {
      listed.add((stream.path, from, to));
      return spans(from, to);
    },
    clipPlayer: (camera, stream, from, length) {
      played.add((camera.id, stream.path, from, length));
      return Text('Playing ${played.length}');
    },
    exportClip: (context, camera, stream, from, to) async =>
        exported.add((camera.id, from, to)),
    recordings: (context, camera, stream, {at}) =>
        opened.add((camera.id, stream.path, at)),
  );
}

Future<Board> loadedBoard() async {
  final board = Board(FakeSource());
  addTearDown(board.dispose);
  await board.refresh();
  return board;
}

Future<void> openReplay(
  WidgetTester tester, {
  required Board board,
  required VmsActions actions,
  required Alarm alarm,
  DateTime Function() now = DateTime.now,
  Size size = const Size(1000, 800),
  double textScale = 1,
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
        body: Builder(
          builder: (context) => TextButton(
            onPressed: () => showEventReplay(
              context,
              board: board,
              actions: actions,
              alarm: alarm,
              now: now,
            ),
            child: const Text('Open replay'),
          ),
        ),
      ),
    ),
  );
  await tester.tap(find.text('Open replay'));
  await tester.pumpAndSettle();
}

bool enabled(WidgetTester tester, String label) => tester
    .widget<ButtonStyleButton>(
      find
          .ancestor(
            of: find.text(label),
            matching: find.byWidgetPredicate((w) => w is ButtonStyleButton),
          )
          .first,
    )
    .enabled;

void main() {
  final start = DateTime.utc(2026, 12, 15, 14, 2, 10);
  RecordingSpan span(Duration from, Duration to) =>
      RecordingSpan(start.add(from), to - from);
  Duration s(num seconds) => Duration(milliseconds: (seconds * 1000).round());

  group('the replay window', () {
    test('runs from 10 seconds before the start to 20 after', () {
      final (from, to) = replayWindow(
        start,
        start.add(const Duration(hours: 1)),
      );
      expect(from, start.subtract(s10));
      expect(to, start.add(s20));
      expect(to.difference(from), const Duration(seconds: 30));
    });

    test('stops at now for an event that has only just started', () {
      final now = start.add(const Duration(seconds: 4));
      final (from, to) = replayWindow(start, now);
      expect(from, start.subtract(s10));
      expect(to, now);
      // Exactly 20 seconds on, it is whole.
      expect(replayWindow(start, start.add(s20)).$2, start.add(s20));
    });

    test('never ends before it begins, when the clock is behind', () {
      final (from, to) = replayWindow(
        start,
        start.subtract(const Duration(minutes: 1)),
      );
      expect(to, from);
    });
  });

  group('what of it plays', () {
    final from = start.subtract(s10), to = start.add(s20);

    test('all of it, when it was all recorded', () {
      expect(replayClip([span(s(-60), s(60))], from, to), (
        from,
        const Duration(seconds: 30),
      ));
    });

    test('from where recording starts, on a camera recording on events', () {
      expect(replayClip([span(s(-2), s(40))], from, to), (
        start.subtract(const Duration(seconds: 2)),
        const Duration(seconds: 22),
      ));
    });

    test('recordings less than a second apart play as one, in any order', () {
      expect(replayClip([span(s(5.5), s(40)), span(s(-30), s(5))], from, to), (
        from,
        const Duration(seconds: 30),
      ));
    });

    test('a longer gap ends it at the gap', () {
      expect(replayClip([span(s(-30), s(5)), span(s(8), s(40))], from, to), (
        from,
        const Duration(seconds: 15),
      ));
    });

    test('nothing when less than a second of it was recorded', () {
      expect(replayClip(const [], from, to), isNull);
      expect(replayClip([span(s(-100), s(-20))], from, to), isNull);
      expect(replayClip([span(s(25), s(60))], from, to), isNull);
      expect(replayClip([span(s(19.5), s(60))], from, to), isNull);
    });
  });

  group('the replay', () {
    final started = DateTime.now().subtract(const Duration(minutes: 5));
    final alarm = Alarm(
      id: 4,
      cameraId: 1,
      kind: 'person',
      started: started,
      hasPicture: true,
    );
    Future<List<RecordingSpan>> recorded(DateTime from, DateTime to) async => [
      RecordingSpan(
        started.subtract(const Duration(minutes: 1)),
        const Duration(minutes: 10),
      ),
    ];

    testWidgets('plays 30 seconds, with Replay, Open in playback and Export', (
      tester,
    ) async {
      final board = await loadedBoard();
      final calls = Calls();
      await openReplay(
        tester,
        board: board,
        actions: calls.actions(recorded),
        alarm: alarm,
      );
      expect(find.byType(EventReplayDialog), findsOneWidget);
      expect(find.text('Person: Front'), findsOneWidget);
      expect(calls.listed, [
        ('cam1_hi', started.subtract(s10), started.add(s20)),
      ]);
      expect(calls.played, [
        (1, 'cam1_hi', started.subtract(s10), const Duration(seconds: 30)),
      ]);
      expect(find.text('Playing 1'), findsOneWidget);
      expect(
        find.text(
          'Started ${clock(started)}. Plays ${clock(started.subtract(s10))} '
          'to ${clock(started.add(s20))}, from 10 seconds before to 20 '
          'seconds after.',
        ),
        findsOneWidget,
      );
      expect(find.bySemanticsLabel(RegExp('^Replay of Person')), findsWidgets);

      await tester.tap(find.text('Replay'));
      await tester.pumpAndSettle();
      expect(calls.played, hasLength(2));
      expect(find.text('Playing 2'), findsOneWidget);

      await tester.tap(find.text('Export clip'));
      await tester.pumpAndSettle();
      expect(calls.exported, [(1, started.subtract(s10), started.add(s20))]);

      await tester.tap(find.text('Open in playback'));
      await tester.pumpAndSettle();
      expect(find.byType(EventReplayDialog), findsNothing);
      expect(calls.opened, [(1, 'cam1_hi', started)]);
    });

    testWidgets('Close and Esc close it', (tester) async {
      final board = await loadedBoard();
      await openReplay(
        tester,
        board: board,
        actions: Calls().actions(recorded),
        alarm: alarm,
      );
      await tester.tap(find.text('Close'));
      await tester.pumpAndSettle();
      expect(find.byType(EventReplayDialog), findsNothing);
      await tester.tap(find.text('Open replay'));
      await tester.pumpAndSettle();
      expect(find.byType(EventReplayDialog), findsOneWidget);
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();
      expect(find.byType(EventReplayDialog), findsNothing);
    });

    testWidgets('an event that has only just started plays up to now', (
      tester,
    ) async {
      final now = DateTime.now();
      final live = Alarm(
        id: 5,
        cameraId: 1,
        kind: 'tamper',
        started: now.subtract(const Duration(seconds: 4)),
      );
      final board = await loadedBoard();
      final calls = Calls();
      await openReplay(
        tester,
        board: board,
        actions: calls.actions(
          (from, to) async => [
            RecordingSpan(
              now.subtract(const Duration(minutes: 1)),
              const Duration(minutes: 1),
            ),
          ],
        ),
        alarm: live,
        now: () => now,
      );
      expect(calls.played.single.$3, live.started.subtract(s10));
      expect(calls.played.single.$4, const Duration(seconds: 14));
      expect(find.textContaining('from 10 seconds before until now'), findsOne);
    });

    testWidgets('says so plainly when nothing was recorded', (tester) async {
      final board = await loadedBoard();
      final calls = Calls();
      await openReplay(
        tester,
        board: board,
        actions: calls.actions((from, to) async => const []),
        alarm: alarm,
      );
      expect(
        find.text(
          'Nothing was recorded from ${clock(started.subtract(s10))} to '
          '${clock(started.add(s20))}.',
        ),
        findsOneWidget,
      );
      expect(calls.played, isEmpty);
      expect(enabled(tester, 'Export clip'), isFalse);
      expect(enabled(tester, 'Replay'), isTrue);
      expect(enabled(tester, 'Open in playback'), isTrue);
    });

    testWidgets('says why when the recordings can\'t be listed', (
      tester,
    ) async {
      final board = await loadedBoard();
      await openReplay(
        tester,
        board: board,
        actions: Calls().actions(
          (from, to) async =>
              throw const ApiException(0, 'Cannot reach the server.'),
        ),
        alarm: alarm,
      );
      expect(
        find.textContaining('Could not find the recording: '),
        findsOneWidget,
      );
      expect(enabled(tester, 'Export clip'), isFalse);
    });

    testWidgets('viewers see no Export clip; without playback, no Open', (
      tester,
    ) async {
      final board = await loadedBoard();
      await openReplay(
        tester,
        board: board,
        actions: VmsActions(
          recordedSpans: (stream, from, to) => recorded(from, to),
        ),
        alarm: alarm,
      );
      expect(find.text('Export clip'), findsNothing);
      expect(find.text('Open in playback'), findsNothing);
      expect(find.text('Replay'), findsOneWidget);
    });

    testWidgets('fits 200% text on a phone', (tester) async {
      final board = await loadedBoard();
      await openReplay(
        tester,
        board: board,
        actions: Calls().actions(recorded),
        alarm: alarm,
        size: const Size(360, 740),
        textScale: 2,
      );
      expect(tester.takeException(), isNull);
      expect(find.text('Export clip'), findsOneWidget);
    });

    test('only events on a camera with video can be replayed', () async {
      final board = Board(FakeSource());
      addTearDown(board.dispose);
      await board.refresh();
      Alarm on(int camera) =>
          Alarm(id: 1, cameraId: camera, kind: 'input', started: started);
      expect(canReplay(board, on(1)), isTrue);
      expect(canReplay(board, on(0)), isFalse);
      expect(canReplay(board, on(9)), isFalse);
    });
  });

  group('on the Focus page', () {
    testWidgets('selecting a card\'s picture opens its replay', (tester) async {
      final src = FakeSource()
        ..alarmList = [
          Alarm(
            id: 1,
            cameraId: 1,
            kind: 'tamper',
            started: DateTime.now().subtract(const Duration(minutes: 2)),
          ),
        ];
      final board = Board(src);
      addTearDown(board.dispose);
      await board.refresh();
      final calls = Calls();
      int? picked;
      await pumpFeed(
        tester,
        board,
        actions: calls.actions((from, to) async => const []),
        onPick: (id) => picked = id,
      );
      await tester.tap(
        find.descendant(of: card(1), matching: find.byType(EventPicture)),
      );
      await tester.pumpAndSettle();
      expect(find.byType(EventReplayDialog), findsOneWidget);
      expect(picked, isNull);
      expect(find.textContaining('Nothing was recorded'), findsOneWidget);
    });
  });
}
