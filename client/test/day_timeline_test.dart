import 'dart:async';
import 'dart:io';

import 'package:amax_vms/api/activity.dart';
import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/playback.dart';
import 'package:amax_vms/screens/recording_strip.dart';
import 'package:amax_vms/state/timeline.dart';
import 'package:amax_vms/ui/keyboard.dart' show pageKey;
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter/gestures.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

// A day well in the past, so nothing on it is still going.
final day = DateTime(2025, 12, 15);
DateTime at(int h, [int m = 0, int s = 0]) => DateTime(2025, 12, 15, h, m, s);
RecordingSpan rec(DateTime a, DateTime b) =>
    RecordingSpan(a.toUtc(), b.difference(a));
ActivitySpan span(
  String kind,
  DateTime start,
  DateTime end, {
  bool kept = true,
  bool open = false,
}) => ActivitySpan(kind: kind, start: start, end: end, kept: kept, open: open);

final recordings = [rec(at(14), at(15, 12))];
final activity = CameraActivity(
  recordMode: 'motion',
  activity: [
    span('motion', at(14, 1), at(14, 1, 30)),
    span('person', at(14, 2, 10), at(14, 2, 45)),
    span('vehicle', at(14, 5), at(14, 6)),
    span('line_crossing', at(14, 20), at(14, 20)),
    span('motion', at(15), at(15, 0, 20)),
    // After the recording: an outline.
    span('motion', at(16), at(16, 1), kept: false),
  ],
  alarms: [ActivityAlarm(id: 1, kind: 'tamper', start: at(12))],
);

TimelineModel model(
  CameraActivity info, {
  List<RecordingSpan>? spans,
  DateTime? now,
}) {
  final (from, to) = dayBounds(day);
  return TimelineModel.build(
    from: from,
    to: to,
    now: now ?? to,
    recordings: spans ?? recordings,
    activity: info,
  );
}

Widget app(Widget child, {double scale = 1}) => MaterialApp(
  theme: buildTheme(Brightness.light),
  home: Builder(
    builder: (context) => MediaQuery(
      data: MediaQuery.of(context)
          .copyWith(textScaler: TextScaler.linear(scale)),
      child: Scaffold(body: child),
    ),
  ),
);

void main() {
  group('timeline words', () {
    test('the summary counts the day for screen readers', () {
      expect(
        timelineSummary(model(activity), day, bookmarks: 2),
        'Recordings timeline, 15 December: 3 motion periods, 1 person, '
        '1 vehicle, 1 other detection, 1 alarm, 1 h 12 min recorded, '
        '2 bookmarks.',
      );
      expect(
        timelineSummary(model(const CameraActivity(), spans: const []), day),
        'Recordings timeline, 15 December: no activity, no alarms, nothing '
        'recorded.',
      );
    });

    test('the bubble says what happened at a moment', () {
      final m = model(activity);
      expect(
        timelineTip(m, at(14, 2, 20)),
        'Person 14:02:10 to 14:02:45 (35 s)',
      );
      // Between motion and a person as near, the person wins.
      expect(
        timelineTip(m, at(14, 1, 50), pixel: const Duration(minutes: 1)),
        'Person 14:02:10 to 14:02:45 (35 s)',
      );
      expect(timelineTip(m, at(14, 20)), 'Line crossing at 14:20:00');
      expect(
        timelineTip(m, at(14, 30)),
        'Recorded before and after events 14:20:01 to 15:00',
      );
      expect(
        timelineTip(m, at(16, 0, 30)),
        'Motion 16:00:00 to 16:01:00 (1 min), not recorded: this camera '
        'keeps video only around detections',
      );
      expect(timelineTip(m, at(13)), 'Not recorded 00:00 to 14:00');
      expect(timelineTip(m, at(20)), 'Not recorded 15:12 to 24:00');
      // The alarm marker, pointed at under the bar.
      expect(
        timelineTip(
          m,
          at(12, 0, 40),
          pixel: const Duration(seconds: 10),
          underBar: true,
        ),
        'Alarm: Tampering at 12:00:00',
      );
      // A camera recording all the time.
      final continuous = model(
        CameraActivity(
          activity: [
            span('motion', at(14), at(14, 1)),
            span('motion', at(14, 2), at(14, 3)),
          ],
        ),
      );
      expect(
        timelineTip(continuous, at(14, 1, 30)),
        'Recorded, no events 14:01 to 14:02',
      );
      // Still going: runs to now.
      final (from, to) = dayBounds(day);
      final going = TimelineModel.build(
        from: from,
        to: to,
        now: at(14, 10),
        recordings: recordings,
        activity: CameraActivity(
          activity: [span('vehicle', at(14, 9), at(14, 9), open: true)],
        ),
      );
      expect(
        timelineTip(going, at(14, 9, 30)),
        'Vehicle 14:09:00 to now (1 min)',
      );
      // Later than now: nothing to say.
      expect(timelineTip(going, at(14, 30)), isNull);
    });

    test('the key notes what the timeline can\'t show', () {
      expect(TimelineKey.notes(model(activity)), isEmpty);
      final notes = TimelineKey.notes(
        model(
          CameraActivity(
            motionSource: MotionSource.none,
            historyFrom: at(9),
            historyDays: 14,
            truncated: true,
            fromAlarms: true,
          ),
        ),
      );
      expect(notes, [
        'This camera reports no motion. To show motion here, turn on Motion '
            'detection on the server in the camera\'s settings, under Motion '
            'and AI.',
        'Activity is kept for 14 days, so older video shows as recorded only.',
        'This day had more activity than the timeline can show, so some is '
            'left out.',
        'This server sends only its alarm list, so some activity may be '
            'missing. Updating the server shows it all.',
      ]);
      // A day inside the history has no history note.
      expect(
        TimelineKey.notes(model(CameraActivity(historyFrom: at(0)))),
        isEmpty,
      );
    });
  });

  group('DayTimeline', () {
    Offset point(WidgetTester tester, DateTime t, {double y = 20}) {
      final box = tester.getRect(find.byType(DayTimeline));
      final (from, to) = dayBounds(day);
      return box.topLeft + Offset(box.width * dayFraction(from, to, t), y);
    }

    testWidgets('reads the day out and shows its key', (tester) async {
      final semantics = tester.ensureSemantics();
      await tester.pumpWidget(
        app(
          Column(
            children: [
              DayTimeline(
                day: day,
                spans: recordings,
                activity: activity,
                onPick: (_) {},
              ),
              TimelineKey(model: model(activity)),
            ],
          ),
        ),
      );
      expect(
        find.bySemanticsLabel(
          'Recordings timeline, 15 December: 3 motion periods, 1 person, '
          '1 vehicle, 1 other detection, 1 alarm, 1 h 12 min recorded.',
        ),
        findsOneWidget,
      );
      for (final word in [
        'Motion',
        'Person',
        'Vehicle',
        'Other analytics',
        'Recorded before and after events',
        'Not recorded',
        'Alarm',
        'An outline marks activity with no video kept',
      ]) {
        expect(find.text(word), findsOneWidget, reason: word);
      }
      expect(find.text('Bookmark'), findsNothing);
      // Every entry has an icon beside its sample and word.
      expect(
        find.descendant(
          of: find.byType(TimelineKey),
          matching: find.byType(Icon),
        ),
        findsNWidgets(8),
      );
      semantics.dispose();
    });

    testWidgets('hovering and long-pressing say what happened then', (
      tester,
    ) async {
      final picked = <DateTime>[];
      await tester.pumpWidget(
        app(
          DayTimeline(
            day: day,
            spans: recordings,
            activity: activity,
            onPick: picked.add,
          ),
        ),
      );
      final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
      await mouse.addPointer(location: Offset.zero);
      addTearDown(mouse.removePointer);
      await mouse.moveTo(point(tester, at(14, 2, 27)));
      await tester.pump();
      expect(find.text('Person 14:02:10 to 14:02:45 (35 s)'), findsOneWidget);
      // The alarm marker under the bar.
      await mouse.moveTo(point(tester, at(12), y: 36));
      await tester.pump();
      expect(find.text('Alarm: Tampering at 12:00:00'), findsOneWidget);
      await mouse.moveTo(const Offset(400, 500));
      await tester.pump();
      expect(find.textContaining('Alarm:'), findsNothing);

      await tester.longPressAt(point(tester, at(14, 30)));
      await tester.pump();
      expect(
        find.text('Recorded before and after events 14:20:01 to 15:00'),
        findsOneWidget,
      );
      expect(picked, isEmpty, reason: 'a long press only shows the bubble');
      await tester.pump(const Duration(seconds: 5));
      expect(find.textContaining('Recorded before'), findsNothing);

      await tester.tapAt(point(tester, at(14, 30)));
      expect(
        picked.single.difference(at(14, 30)).abs(),
        lessThan(const Duration(minutes: 2)),
      );
    });

    testWidgets('shades time on a disk that is not connected', (tester) async {
      await tester.pumpWidget(
        app(
          DayTimeline(
            day: day,
            spans: recordings,
            activity: activity,
            unavailable: [(at(9), at(11))],
            onPick: (_) {},
          ),
        ),
      );
      final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
      await mouse.addPointer(location: Offset.zero);
      addTearDown(mouse.removePointer);
      await mouse.moveTo(point(tester, at(10)));
      await tester.pump();
      expect(find.text('Disk not connected 09:00 to 11:00'), findsOneWidget);
      // Elsewhere with nothing recorded it is a gap, as before.
      await mouse.moveTo(point(tester, at(12)));
      await tester.pump();
      expect(find.textContaining('Disk not connected'), findsNothing);
      expect(find.textContaining('Not recorded'), findsOneWidget);
    });

    testWidgets('offers Try again when the activity couldn\'t be loaded', (
      tester,
    ) async {
      var tries = 0;
      final failed = model(const CameraActivity(failed: true));
      await tester.pumpWidget(
        app(TimelineKey(model: failed, onRetry: () => tries++)),
      );
      expect(
        find.text(
          'Activity couldn\'t be loaded. Motion, detections and alarms may '
          'be missing.',
        ),
        findsOneWidget,
      );
      expect(find.textContaining('Updating the server'), findsNothing);
      await tester.tap(find.text('Try again'));
      expect(tries, 1);
      // Only when it failed.
      await tester.pumpWidget(
        app(TimelineKey(model: model(activity), onRetry: () => tries++)),
      );
      expect(find.text('Try again'), findsNothing);
    });

    test('an alarm heard live and listed by the server counts once', () {
      final (from, to) = dayBounds(day);
      // The server keeps the start to the millisecond; the event that
      // the board heard carries it to the nanosecond.
      final m = TimelineModel.build(
        from: from,
        to: to,
        now: to,
        recordings: recordings,
        activity: CameraActivity(
          alarms: [
            ActivityAlarm(
              id: 7,
              kind: 'intrusion',
              start: at(9).add(const Duration(milliseconds: 123)),
            ),
          ],
        ),
        live: [
          Alarm(
            id: 7,
            cameraId: 1,
            kind: 'intrusion',
            started: at(9).add(const Duration(microseconds: 123456)),
          ),
        ],
      );
      expect(timelineSummary(m, day), contains(', 1 alarm,'));
    });

    testWidgets('fits at twice the text size', (tester) async {
      tester.view.physicalSize = const Size(360, 800);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final m = model(
        CameraActivity(
          activity: activity.activity,
          alarms: activity.alarms,
          motionSource: MotionSource.none,
          fromAlarms: true,
        ),
      );
      await tester.pumpWidget(
        app(
          SingleChildScrollView(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                DayTimeline(
                  day: day,
                  spans: recordings,
                  activity: m.info,
                  bookmarks: [
                    Bookmark(id: 1, cameraId: 1, start: at(14), note: 'Van'),
                  ],
                  onPick: (_) {},
                ),
                EventSteps(
                  model: () => m,
                  position: () => null,
                  onJump: (_) {},
                ),
                TimelineKey(model: m, bookmarks: true),
              ],
            ),
          ),
          scale: 2,
        ),
      );
      expect(tester.takeException(), isNull);
      expect(find.text('Bookmark'), findsOneWidget);
      expect(find.textContaining('reports no motion'), findsOneWidget);
    });
  });

  group('Previous and Next event', () {
    Future<List<DateTime>> pumpSteps(
      WidgetTester tester,
      TimelineModel m, {
      bool withBox = false,
    }) async {
      final jumped = <DateTime>[];
      DateTime? position;
      await tester.pumpWidget(
        app(
          Column(
            children: [
              EventSteps(
                model: () => m,
                position: () => position,
                onJump: (t) {
                  position = t;
                  jumped.add(t);
                },
              ),
              if (withBox) const TextField(),
            ],
          ),
        ),
      );
      return jumped;
    }

    Future<void> altArrow(WidgetTester tester, LogicalKeyboardKey key) async {
      await tester.sendKeyDownEvent(LogicalKeyboardKey.altLeft);
      await tester.sendKeyEvent(key);
      await tester.sendKeyUpEvent(LogicalKeyboardKey.altLeft);
      await tester.pump();
    }

    testWidgets('buttons and Alt+arrows go from edge to edge', (tester) async {
      final jumped = await pumpSteps(tester, model(activity));
      await tester.tap(find.text('Next event'));
      await tester.pump();
      // The tamper alarm at noon comes first.
      expect(jumped, [at(12)]);
      await altArrow(tester, LogicalKeyboardKey.arrowRight);
      expect(jumped.last, at(14, 1));
      await altArrow(tester, LogicalKeyboardKey.arrowRight);
      expect(jumped.last, at(14, 1, 30));
      await altArrow(tester, LogicalKeyboardKey.arrowLeft);
      expect(jumped.last, at(14, 1));
      await tester.tap(find.text('Previous event'));
      await tester.pump();
      expect(jumped.last, at(12));
      // Nothing before noon: it says so.
      await tester.tap(find.text('Previous event'));
      await tester.pump();
      expect(find.text('No earlier events on this day.'), findsOneWidget);
      expect(jumped, hasLength(5));
      expect(
        find.byTooltip('Next event ($pageKey+Right arrow)'),
        findsOneWidget,
      );
    });

    testWidgets('Previous goes back past motion whose video was swept', (
      tester,
    ) async {
      // A camera that keeps video only around detections. Playing from
      // a time with no video starts at the next recording, as the
      // playback page does.
      final spans = [
        rec(at(10), at(10, 5)),
        rec(at(13, 59, 50), at(14, 4, 50)),
      ];
      final m = model(
        CameraActivity(
          recordMode: 'detections',
          activity: [
            span('motion', at(10, 1), at(10, 2)),
            span('motion', at(12), at(12, 1), kept: false),
            span('person', at(14), at(14, 0, 40)),
          ],
        ),
        spans: spans,
      );
      DateTime? position = at(14, 0, 20);
      final played = <DateTime>[];
      await tester.pumpWidget(
        app(
          EventSteps(
            model: () => m,
            position: () => position,
            onJump: (t) {
              position = playableFrom(spans, t)!.toLocal();
              played.add(position!);
            },
          ),
        ),
      );
      for (var i = 0; i < 5; i++) {
        await tester.tap(find.text('Previous event'));
        await tester.pump();
      }
      expect(played, [at(14), at(13, 59, 50), at(10, 2), at(10, 1)]);
      expect(find.text('No earlier events on this day.'), findsOneWidget);
    });

    testWidgets('Previous says when the earlier events have no video', (
      tester,
    ) async {
      final m = model(
        CameraActivity(
          recordMode: 'detections',
          activity: [
            span('motion', at(12), at(12, 1), kept: false),
            span('person', at(14), at(14, 0, 40)),
          ],
        ),
        spans: [rec(at(13, 59, 50), at(14, 4, 50))],
      );
      final played = <DateTime>[];
      await tester.pumpWidget(
        app(
          EventSteps(
            model: () => m,
            // The start of the person's recording.
            position: () => at(13, 59, 50),
            onJump: played.add,
          ),
        ),
      );
      await tester.tap(find.text('Previous event'));
      await tester.pump();
      expect(played, isEmpty);
      expect(
        find.text('No earlier recorded events on this day.'),
        findsOneWidget,
      );
    });

    testWidgets('typing in a box leaves Alt+arrows to it', (tester) async {
      final jumped = await pumpSteps(tester, model(activity), withBox: true);
      await tester.tap(find.byType(TextField));
      await tester.pump();
      await altArrow(tester, LogicalKeyboardKey.arrowRight);
      expect(jumped, isEmpty);
    });

    testWidgets('a day with no events has nothing to go to', (tester) async {
      await pumpSteps(tester, model(const CameraActivity()));
      for (final word in ['Previous event', 'Next event']) {
        final button = tester.widget<ButtonStyleButton>(
          find.ancestor(
            of: find.text(word),
            matching: find.byWidgetPredicate((w) => w is ButtonStyleButton),
          ),
        );
        expect(button.onPressed, isNull, reason: word);
      }
    });
  });

  group('loading the activity', () {
    test('an older server falls back to its alarm list', () async {
      final from = at(0), to = at(0).add(const Duration(days: 1));
      final fallback = await loadTimelineActivity(
        from,
        to,
        activity: (_, _) async => throw const NotOnServer(404, 'not found'),
        alarms: (_, _) async => [
          Alarm(id: 1, cameraId: 1, kind: 'motion', started: at(9)),
          Alarm(id: 2, cameraId: 1, kind: 'tamper', started: at(10)),
        ],
        recordMode: 'detections',
      );
      expect(fallback.fromAlarms, isTrue);
      expect(fallback.failed, isFalse);
      expect(fallback.recordMode, 'detections');
      expect(fallback.activity.single.kind, 'motion');
      expect(fallback.alarms.single.id, 2);
      // So does one that has no such call for that method, and a fleet's
      // server whose link has none.
      for (final e in [
        const ApiException(405, 'method not allowed'),
        const ApiException(501, 'Depot does not offer this yet.'),
      ]) {
        final older = await loadTimelineActivity(
          from,
          to,
          activity: (_, _) async => throw e,
          alarms: (_, _) async => const [],
        );
        expect(older.fromAlarms, isTrue, reason: '${e.statusCode}');
        expect(older.failed, isFalse, reason: '${e.statusCode}');
      }
      // An older server whose alarm list fails too: the recordings still
      // show, and trying again may help.
      final none = await loadTimelineActivity(
        from,
        to,
        activity: (_, _) async => throw const NotOnServer(404, 'not found'),
        alarms: (_, _) async => throw const ApiException(500, 'broken'),
      );
      expect(none.fromAlarms, isTrue);
      expect(none.failed, isTrue);
      expect(none.activity, isEmpty);
      // A new server answers itself.
      final fine = await loadTimelineActivity(
        from,
        to,
        activity: (_, _) async =>
            const CameraActivity(motionSource: MotionSource.server),
        alarms: (_, _) async => fail('not asked'),
      );
      expect(fine.motionSource, MotionSource.server);
      expect(fine.fromAlarms, isFalse);
    });

    test('a server that fails is not taken for an older one', () async {
      final from = at(0), to = at(0).add(const Duration(days: 1));
      for (final e in [
        const ApiException(500, 'broken'),
        // A camera this user may not see.
        const ApiException(404, 'camera not found'),
        TimeoutException('slow'),
        const SocketException('gone'),
      ]) {
        var asked = 0;
        final a = await loadTimelineActivity(
          from,
          to,
          activity: (_, _) async => throw e,
          alarms: (_, _) async {
            asked++;
            return const [];
          },
          recordMode: 'motion',
        );
        expect(a.failed, isTrue, reason: '$e');
        expect(a.fromAlarms, isFalse, reason: '$e');
        expect(a.recordMode, 'motion');
        expect(asked, 0, reason: 'the alarm list stands in for older servers');
        final notes = TimelineKey.notes(model(a));
        expect(notes, [
          'Activity couldn\'t be loaded. Motion, detections and alarms may '
              'be missing.',
        ]);
      }
    });
  });

  group('the live view\'s recorded strip', () {
    StreamPath stream() => const StreamPath(
      cameraId: 1,
      role: 'hi',
      path: 'cam1_hi',
      width: 1920,
      height: 1080,
      encoding: 'H264',
    );

    testWidgets('shows activity and offers the key', (tester) async {
      final semantics = tester.ensureSemantics();
      final asked = <(DateTime, DateTime)>[];
      await tester.pumpWidget(
        app(
          RecordingStrip(
            stream: stream(),
            load: (_, from, _) async => [
              RecordingSpan(
                from.add(const Duration(hours: 1)).toUtc(),
                const Duration(hours: 1),
              ),
            ],
            activity: (from, to) async {
              asked.add((from, to));
              return CameraActivity(
                recordMode: 'motion',
                activity: [
                  span(
                    'person',
                    from.add(const Duration(hours: 1, minutes: 5)),
                    from.add(const Duration(hours: 1, minutes: 6)),
                  ),
                ],
              );
            },
            alarms: const [],
            onSeek: (_) {},
          ),
        ),
      );
      await tester.pump();
      await tester.pump();
      expect(asked, hasLength(1));
      expect(
        find.bySemanticsLabel(
          RegExp(
            r'^Recordings timeline, .*: 1 person, '
            r'no alarms, 1 h recorded\.$',
          ),
        ),
        findsOneWidget,
      );
      await tester.tap(find.byTooltip('What the timeline shows'));
      await tester.pumpAndSettle();
      expect(find.text('Timeline key'), findsOneWidget);
      expect(find.text('Recorded before and after events'), findsOneWidget);
      semantics.dispose();
    });

    testWidgets('fits a narrow window at twice the text size', (tester) async {
      tester.view.physicalSize = const Size(400, 800);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        app(
          Align(
            alignment: Alignment.bottomCenter,
            child: RecordingStrip(
              stream: stream(),
              load: (_, from, _) async => [
                RecordingSpan(from.toUtc(), const Duration(hours: 1)),
              ],
              alarms: const [],
              onSeek: (_) {},
            ),
          ),
          scale: 2,
        ),
      );
      await tester.pump();
      await tester.pump();
      expect(tester.takeException(), isNull);
      expect(find.text('Recorded footage'), findsOneWidget);
    });

    testWidgets('activity that fails to load can be tried again', (
      tester,
    ) async {
      var asked = 0;
      await tester.pumpWidget(
        app(
          RecordingStrip(
            stream: stream(),
            load: (_, from, _) async => [
              RecordingSpan(from.toUtc(), const Duration(hours: 1)),
            ],
            activity: (from, _) async {
              if (++asked == 1) throw const ApiException(500, 'broken');
              return CameraActivity(
                activity: [
                  span(
                    'person',
                    from.add(const Duration(minutes: 5)),
                    from.add(const Duration(minutes: 6)),
                  ),
                ],
              );
            },
            alarms: const [],
            onSeek: (_) {},
          ),
        ),
      );
      await tester.pump();
      await tester.pump();
      await tester.tap(find.byTooltip('What the timeline shows'));
      await tester.pumpAndSettle();
      expect(
        find.textContaining('Activity couldn\'t be loaded'),
        findsOneWidget,
      );
      // Not taken for an older server.
      expect(find.textContaining('Updating the server'), findsNothing);
      await tester.tap(find.text('Try again'));
      await tester.pumpAndSettle();
      expect(asked, 2);
      expect(find.text('Timeline key'), findsNothing);
      await tester.tap(find.byTooltip('What the timeline shows'));
      await tester.pumpAndSettle();
      expect(find.textContaining('Activity couldn\'t be loaded'), findsNothing);
      expect(find.text('Try again'), findsNothing);
    });

    testWidgets('an older server shows the board\'s alarms and says so', (
      tester,
    ) async {
      final semantics = tester.ensureSemantics();
      final now = DateTime.now();
      await tester.pumpWidget(
        app(
          RecordingStrip(
            stream: stream(),
            load: (_, _, _) async => const <RecordingSpan>[],
            activity: (_, _) async => throw const NotOnServer(404, 'gone'),
            alarms: [
              Alarm(
                id: 9,
                cameraId: 1,
                kind: 'tamper',
                started: now.subtract(const Duration(seconds: 5)),
              ),
            ],
            onSeek: (_) {},
          ),
        ),
      );
      await tester.pump();
      await tester.pump();
      expect(
        find.bySemanticsLabel(RegExp(r': no activity, 1 alarm, nothing')),
        findsOneWidget,
      );
      await tester.tap(find.byTooltip('What the timeline shows'));
      await tester.pumpAndSettle();
      expect(
        find.textContaining('This server sends only its alarm list'),
        findsOneWidget,
      );
      semantics.dispose();
    });
  });
}
