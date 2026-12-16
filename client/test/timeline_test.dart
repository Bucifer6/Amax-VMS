import 'package:amax_vms/api/activity.dart';
import 'package:amax_vms/api/fleet.dart' show siteStride;
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/state/timeline.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  final t0 = DateTime.utc(2026, 12, 10, 9);
  final spans = [
    RecordingSpan(t0, const Duration(hours: 1)), // 09:00-10:00
    RecordingSpan(
      t0.add(const Duration(hours: 2)),
      const Duration(minutes: 10),
    ), // 11:00-11:10
  ];

  test('playableFrom keeps recorded times and skips gaps forward', () {
    final inside = t0.add(const Duration(minutes: 30));
    expect(playableFrom(spans, inside), inside);
    expect(
      playableFrom(spans, t0.add(const Duration(minutes: 90))),
      spans[1].start,
    );
    expect(playableFrom(spans, t0.subtract(const Duration(hours: 1))), t0);
    expect(playableFrom(spans, t0.add(const Duration(hours: 3))), isNull);
  });

  test('clipLength runs to the end of the span, at most 30 minutes', () {
    expect(clipLength(spans, t0), const Duration(minutes: 30));
    expect(
      clipLength(spans, t0.add(const Duration(minutes: 50))),
      const Duration(minutes: 10),
    );
    expect(
      clipLength(spans, t0.add(const Duration(minutes: 90))),
      Duration.zero,
    );
  });

  test('dayFraction and clock', () {
    final (start, end) = dayBounds(DateTime(2026, 12, 10, 15, 30));
    expect(start, DateTime(2026, 12, 10));
    expect(end, DateTime(2026, 12, 11));
    expect(dayFraction(start, end, DateTime(2026, 12, 10, 12)), 0.5);
    expect(dayFraction(start, end, DateTime(2026, 12, 9)), 0.0);
    expect(clock(DateTime(2026, 12, 10, 7, 5, 9)), '07:05:09');
  });

  test('RecordingSpan parses the media server list format', () {
    final s = RecordingSpan.fromJson({
      'start': '2026-12-10T09:00:00.5Z',
      'duration': 600.25,
      'url': 'x',
    });
    expect(s.start, DateTime.utc(2026, 12, 10, 9, 0, 0, 500));
    expect(s.duration, const Duration(seconds: 600, milliseconds: 250));
  });

  group('zoom from a month to a second', () {
    final day = DateTime(2026, 12, 10);

    test('a view zooms around a time and keeps it in place', () {
      final v = TimelineView.day(day);
      expect(v.span, const Duration(hours: 24));
      // The wheel zooms in around the time under the pointer.
      final at = DateTime(2026, 12, 10, 6);
      final z = v.zoomed(0.5, around: at);
      expect(z.span, const Duration(hours: 12));
      expect(z.fraction(at), closeTo(v.fraction(at), 1e-9));
      expect(z.from, DateTime(2026, 12, 10, 3));
      // No closer than 10 seconds, no further than 31 days.
      expect(v.zoomed(1e-9).span, TimelineView.shortest);
      expect(v.zoomed(1e9).span, TimelineView.longest);
      // The buttons keep the playhead where it is.
      final h = v.withSpan(const Duration(hours: 1), around: at);
      expect(h.span, const Duration(hours: 1));
      expect(h.fraction(at), closeTo(0.25, 1e-9));
      expect(
        TimelineView.around(at, const Duration(minutes: 1)),
        TimelineView(
          DateTime(2026, 12, 10, 5, 59, 30),
          DateTime(2026, 12, 10, 6, 0, 30),
        ),
      );
    });

    test('panning stays near recorded time and follows the playhead', () {
      final now = DateTime(2026, 12, 10, 12);
      final v = TimelineView.around(now, const Duration(hours: 1));
      // Not all of it in the future.
      final later = v.panned(const Duration(hours: 5)).limited(now: now);
      expect(later.from.isBefore(now), isTrue);
      expect(later.span, v.span);
      // Not all of it before the oldest recording kept.
      final oldest = DateTime(2026, 12, 1);
      final earlier = v
          .panned(const Duration(days: -20))
          .limited(now: now, earliest: oldest);
      expect(earlier.to.isAfter(oldest), isTrue);
      // Kept in a strip's day.
      final (from, to) = dayBounds(day);
      expect(
        TimelineView.around(
          DateTime(2026, 12, 10, 23, 50),
          v.span,
        ).within(from, to),
        TimelineView(DateTime(2026, 12, 10, 23), to),
      );
      // Playing past the end turns the page; a jump centres.
      final page = v.following(v.to.add(const Duration(seconds: 1)));
      expect(page.span, v.span);
      expect(page.fraction(v.to.add(const Duration(seconds: 1))), 0.1);
      final far = DateTime(2026, 12, 9, 3);
      expect(v.following(far).centre, far);
      expect(v.following(now), v);
    });

    test('ticks adapt to the zoom, and labels change form', () {
      Duration step(Duration span) => tickStep(span, 1000);
      expect(step(const Duration(seconds: 10)), const Duration(seconds: 1));
      expect(step(const Duration(minutes: 1)), const Duration(seconds: 5));
      expect(step(const Duration(minutes: 10)), const Duration(minutes: 1));
      expect(step(const Duration(hours: 1)), const Duration(minutes: 5));
      expect(step(const Duration(hours: 6)), const Duration(minutes: 30));
      expect(step(const Duration(hours: 24)), const Duration(hours: 3));
      expect(step(const Duration(days: 7)), const Duration(hours: 12));
      expect(step(const Duration(days: 31)), const Duration(days: 7));
      // Every label at least 64 pixels apart.
      for (final s in tickSteps) {
        final picked = step(s * 10);
        expect(
          picked.inMicroseconds / (s * 10).inMicroseconds * 1000,
          greaterThanOrEqualTo(64),
        );
      }
      final t = DateTime(2026, 12, 10, 15, 11, 50);
      expect(tickLabel(t, const Duration(seconds: 5)), ':50');
      expect(
        tickLabel(DateTime(2026, 12, 10, 15, 12), const Duration(seconds: 5)),
        '15:12',
      );
      expect(tickLabel(t, const Duration(minutes: 5)), '15:11');
      expect(tickLabel(day, const Duration(hours: 3)), 'Thu 10');
      expect(tickLabel(day, const Duration(days: 7)), 'Thu 10');
    });

    test('ticks fall on round times, with small marks between', () {
      final v = TimelineView(
        DateTime(2026, 12, 10, 8, 35),
        DateTime(2026, 12, 10, 9, 35),
      );
      final ticks = timelineTicks(v, 600);
      final labelled = [
        for (final t in ticks)
          if (t.major) t,
      ];
      // 10 minutes apart at 600 pixels; 5 minutes between.
      expect(
        labelled.first,
        TimelineTick(DateTime(2026, 12, 10, 8, 40), '08:40'),
      );
      expect(labelled.last.label, '09:30');
      expect(labelled, hasLength(6));
      expect(ticks, hasLength(12));
      expect(ticks.every((t) => t.at.minute % 5 == 0), isTrue);
      // A week at a time starts on Mondays.
      final month = TimelineView(DateTime(2026, 12, 1), DateTime(2027, 1, 1));
      final weeks = tickTimes(month, const Duration(days: 7));
      expect(weeks.first, DateTime(2026, 12, 7));
      expect(weeks.every((t) => t.weekday == DateTime.monday), isTrue);
    });

    test('the clock reads milliseconds and the date in full', () {
      final t = DateTime(2026, 12, 10, 15, 11, 52, 52);
      expect(clockMs(t), '15:11:52.052');
      expect(longDate(t), 'Thursday 10 December 2026');
      expect(
        dateHeader(TimelineView.around(t, const Duration(hours: 1))),
        'Thursday 10 December 2026',
      );
      // Past midnight, the header names both days.
      expect(
        dateHeader(
          TimelineView.around(DateTime(2026, 12, 11), const Duration(hours: 2)),
        ),
        'Thursday 10 to Friday 11 December 2026',
      );
      expect(
        dateHeader(
          TimelineView(DateTime(2026, 11, 30, 12), DateTime(2026, 12, 2)),
        ),
        'Monday 30 November to Tuesday 1 December 2026',
      );
      expect(pageStep(TimelineView.day(day)), const Duration(hours: 3));
    });

    test('the server\'s time zone reads its clock', () {
      final london = ClockZone.parse(
        'GMT0BST,M3.5.0/1,M10.5.0',
        name: 'Europe/London',
      )!;
      // Summer time from 01:00 GMT on 29 March 2026 to 01:00 GMT on
      // 25 October.
      expect(london.offsetAt(DateTime.utc(2026, 3, 29, 0, 59)), Duration.zero);
      expect(
        london.offsetAt(DateTime.utc(2026, 3, 29, 1)),
        const Duration(hours: 1),
      );
      expect(london.abbreviation(DateTime.utc(2026, 7, 1)), 'BST');
      expect(
        london.offsetAt(DateTime.utc(2026, 10, 25, 0, 59)),
        const Duration(hours: 1),
      );
      expect(london.offsetAt(DateTime.utc(2026, 10, 25, 1)), Duration.zero);
      final summer = DateTime.utc(2026, 7, 1, 14, 11, 52, 52);
      expect(clockMs(summer, zone: london), '15:11:52.052');
      expect(london.at(2026, 7, 1, 15, 11, 52, 52), summer);
      // The day the clocks go back is 25 hours long.
      final (a, b) = dayBounds(DateTime.utc(2026, 10, 25, 12), zone: london);
      expect(a, DateTime.utc(2026, 10, 24, 23));
      expect(b.difference(a), const Duration(hours: 25));
      // Hours stay on the hour across the change.
      final hours = tickTimes(
        TimelineView(a, b),
        const Duration(hours: 1),
        zone: london,
      );
      expect(hours, hasLength(24));
      expect(hours.map((t) => london.wall(t).minute).toSet(), {0});
      // South of the equator, summer runs over the new year.
      final sydney = ClockZone.parse('AEST-10AEDT,M10.1.0,M4.1.0/3')!;
      expect(
        sydney.offsetAt(DateTime.utc(2026, 1, 15)),
        const Duration(hours: 11),
      );
      expect(
        sydney.offsetAt(DateTime.utc(2026, 7, 15)),
        const Duration(hours: 10),
      );
      final kolkata = ClockZone.parse('<+0530>-5:30')!;
      expect(clock(DateTime.utc(2026, 1, 1), zone: kolkata), '05:30:00');
      expect(kolkata.abbreviation(DateTime.utc(2026)), '+0530');
      for (final bad in ['', 'GM', 'GMT', 'GMT0BST,M13.1.0,M10.5.0']) {
        expect(ClockZone.parse(bad), isNull, reason: bad);
      }
      expect(ClockZone.local.isLocal, isTrue);
      expect(
        london.differsHere(summer),
        summer.toLocal().timeZoneOffset != const Duration(hours: 1),
      );
    });
  });

  group('playback controls', () {
    test('speeds go from a quarter to 16 times', () {
      expect(playbackSpeeds.map(speedLabel), [
        '¼×',
        '½×',
        '1×',
        '2×',
        '4×',
        '8×',
        '16×',
      ]);
      expect(speedWords(0.25), 'quarter speed');
      expect(speedWords(1), 'normal speed');
      expect(speedWords(8), '8 times');
      expect(stepSpeed(1, 1), 2);
      expect(stepSpeed(1, -2), 0.25);
      expect(stepSpeed(16, 1), 16);
      expect(stepSpeed(0.25, -1), 0.25);
    });

    test('previous and next recording jump over gaps', () {
      // 09:00-10:00 and 11:00-11:10 UTC.
      final mid = t0.add(const Duration(minutes: 30));
      expect(nextRecording(spans, mid), spans[1].start.toLocal());
      expect(nextRecording(spans, spans[1].start), isNull);
      // In a gap, the next is the one after it.
      expect(
        nextRecording(spans, t0.add(const Duration(minutes: 90))),
        spans[1].start.toLocal(),
      );
      // Previous goes to the start of the one playing first, then on back.
      final into = spans[1].start.add(const Duration(minutes: 2));
      expect(previousRecording(spans, into), spans[1].start.toLocal());
      expect(previousRecording(spans, spans[1].start), t0.toLocal());
      expect(previousRecording(spans, mid), t0.toLocal());
      expect(previousRecording(spans, t0), isNull);
      // Pieces less than a second apart count as one recording.
      final pieces = [
        RecordingSpan(t0, const Duration(minutes: 10)),
        RecordingSpan(
          t0.add(const Duration(minutes: 10, milliseconds: 200)),
          const Duration(minutes: 10),
        ),
      ];
      expect(nextRecording(pieces, t0), isNull);
    });
  });

  test('a UTC time counts in the local day it falls in', () {
    // A recorded span's start comes as UTC. East of Greenwich, late
    // evening UTC is already the next local day; west of it, the small
    // hours UTC are still the day before. (Run with TZ=Pacific/Auckland
    // or TZ=America/Los_Angeles to see the difference.)
    for (final t in [
      DateTime.utc(2026, 12, 12, 22),
      DateTime.utc(2026, 12, 13, 2),
    ]) {
      final l = t.toLocal();
      final (start, end) = dayBounds(t);
      expect(start, DateTime(l.year, l.month, l.day));
      expect(end, DateTime(l.year, l.month, l.day + 1));
      expect(dayFraction(start, end, t), inInclusiveRange(0.0, 1.0));
      expect(t.isBefore(start), isFalse);
      expect(t.isBefore(end), isTrue);
      final v = TimelineView.around(t, const Duration(hours: 1));
      expect(v.contains(t), isTrue);
      final ticks = tickTimes(v, const Duration(minutes: 10));
      expect(ticks.every((x) => x.toLocal().minute % 10 == 0), isTrue);
    }
  });

  group('activity on the timeline', () {
    // 15 December, local time.
    DateTime at(int h, [int m = 0, int s = 0]) =>
        DateTime(2026, 12, 15, h, m, s);
    ActivitySpan span(
      String kind,
      DateTime start,
      DateTime end, {
      bool open = false,
      bool kept = true,
    }) => ActivitySpan(
      kind: kind,
      start: start,
      end: end,
      open: open,
      kept: kept,
    );
    RecordingSpan rec(DateTime start, DateTime end) =>
        RecordingSpan(start.toUtc(), end.difference(start));

    test('periods of a kind join across short gaps, kinds stay apart', () {
      final merged = mergeActivity([
        span('motion', at(10), at(10, 0, 30)),
        // 1 s later: the same period.
        span('motion', at(10, 0, 31), at(10, 1)),
        // 3 s later: a new one.
        span('motion', at(10, 1, 3), at(10, 2)),
        // Overlapping people are one period.
        span('person', at(10, 0, 10), at(10, 0, 40)),
        span('person', at(10, 0, 20), at(10, 0, 50)),
        // Still going: runs to now.
        span('vehicle', at(10, 5), at(10, 5), open: true),
      ], at(10, 9));
      expect(
        [for (final s in merged) '${s.kind} ${clock(s.start)}-${clock(s.end)}'],
        [
          'motion 10:00:00-10:01:00',
          'person 10:00:10-10:00:50',
          'motion 10:01:03-10:02:00',
          'vehicle 10:05:00-10:09:00',
        ],
      );
      expect(merged.last.open, isTrue);
    });

    test('a period across midnight shows on both days', () {
      final night = [
        span('motion', at(23, 50), at(23, 50).add(const Duration(minutes: 20))),
      ];
      final (from1, to1) = dayBounds(at(12));
      final (from2, to2) = dayBounds(at(12).add(const Duration(days: 1)));
      final first = clipActivity(night, from1, to1).single;
      expect(first.start, at(23, 50));
      expect(first.end, to1);
      final second = clipActivity(night, from2, to2).single;
      expect(second.start, from2);
      expect(second.end, from2.add(const Duration(minutes: 10)));
      // A period still going past the window doesn't grow in it.
      final going = [
        span(
          'motion',
          at(23, 50),
          at(23, 50).add(const Duration(minutes: 20)),
          open: true,
        ),
      ];
      expect(clipActivity(going, from1, to1).single.open, isFalse);
      expect(clipActivity(going, from2, to2).single.open, isTrue);
      // A moment at the window's start stays; one at its end doesn't.
      expect(
        clipActivity([span('line_crossing', from2, from2)], from2, to2),
        hasLength(1),
      );
      expect(
        clipActivity([span('line_crossing', to1, to1)], from1, to1),
        isEmpty,
      );
    });

    test('people beat vehicles, vehicles other analytics, those motion', () {
      final pieces = layerActivity(
        [
          span('motion', at(10), at(10, 10)),
          span('line_crossing', at(10, 1), at(10, 1)),
          span('vehicle', at(10, 2), at(10, 4)),
          span('person', at(10, 3), at(10, 5)),
        ],
        [rec(at(9), at(10, 4))],
      );
      expect(
        [
          for (final p in pieces)
            '${p.band.name} ${clock(p.start)}-${clock(p.end)}'
                '${p.recorded ? '' : ' outline'}',
        ],
        [
          'motion 10:00:00-10:01:00',
          'analytics 10:01:00-10:01:01',
          'motion 10:01:01-10:02:00',
          'vehicle 10:02:00-10:03:00',
          'person 10:03:00-10:04:00',
          // No video after 10:04: drawn as an outline.
          'person 10:04:00-10:05:00 outline',
          'motion 10:05:00-10:10:00 outline',
        ],
      );
    });

    test('the model counts, measures and finds things for the bar', () {
      final (from, to) = dayBounds(at(12));
      final m = TimelineModel.build(
        from: from,
        to: to,
        now: at(16),
        recordings: [
          rec(at(9), at(11)),
          rec(at(11), at(12)),
          rec(at(14), at(14, 12)),
        ],
        activity: CameraActivity(
          activity: [
            span('motion', at(9, 30), at(9, 31)),
            span('motion', at(14, 1), at(14, 1, 30)),
            span('person', at(14, 2, 10), at(14, 2, 45)),
            span('vehicle', at(14, 5), at(14, 6)),
          ],
          alarms: [
            ActivityAlarm(id: 9, kind: 'tamper', start: at(15)),
            ActivityAlarm(id: 8, kind: 'input', start: at(9, 45)),
            // Before the day: not marked.
            ActivityAlarm(
              id: 7,
              kind: 'input',
              start: from.subtract(const Duration(minutes: 1)),
            ),
          ],
        ),
      );
      expect(m.count(ActivityBand.motion), 2);
      expect(m.count(ActivityBand.person), 1);
      expect(m.count(ActivityBand.vehicle), 1);
      expect(m.count(ActivityBand.analytics), 0);
      expect([for (final a in m.alarms) a.id], [8, 9]);
      // 9:00 to 12:00 joined, and 12 minutes.
      expect(m.recordedLength, const Duration(hours: 3, minutes: 12));
      expect(m.recordedAt(at(10)), isTrue);
      expect(m.recordedAt(at(13)), isFalse);
      expect(m.going, isFalse);
      // The quiet recorded stretch around 14:01:40 runs from the end of the
      // motion to the start of the person.
      expect(m.quietAround(at(14, 1, 40)), (at(14, 1, 30), at(14, 2, 10)));
      expect(m.quietAround(at(13)), isNull);
      expect(m.gapAround(at(13)), (at(12), at(14)));
      // Later today: nothing to say yet.
      expect(m.gapAround(at(17)), isNull);
      expect(m.pieceAt(at(14, 2, 20))?.band, ActivityBand.person);
      expect(m.spanAt(at(14, 2, 20), ActivityBand.person)?.end, at(14, 2, 45));
      expect(m.alarmNear(at(15, 0, 20), const Duration(seconds: 30))?.id, 9);
      expect(m.alarmNear(at(15, 2), const Duration(seconds: 30)), isNull);
    });

    test('previous and next event go to the edges of activity and alarms', () {
      final (from, to) = dayBounds(at(12));
      final m = TimelineModel.build(
        from: from,
        to: to,
        now: at(20),
        recordings: [rec(at(9), at(12))],
        activity: CameraActivity(
          activity: [
            span('motion', at(10), at(10, 5)),
            // Overlapping kinds make one stretch with one start and end.
            span('person', at(10, 2), at(10, 7)),
            span('motion', at(11), at(11, 1)),
          ],
          alarms: [ActivityAlarm(id: 1, kind: 'tamper', start: at(10, 30))],
        ),
      );
      expect(m.edges, [at(10), at(10, 7), at(10, 30), at(11), at(11, 1)]);
      expect(m.nextEvent(at(9)), at(10));
      // From an edge, the next one: being there already doesn't count.
      expect(m.nextEvent(at(10)), at(10, 7));
      expect(m.nextEvent(at(11, 1)), isNull);
      expect(m.previousEvent(at(10, 8)), at(10, 7));
      // Pressed again just after jumping back, it goes on back.
      expect(m.previousEvent(at(10, 7, 1)), at(10));
      expect(m.previousEvent(at(10)), isNull);
    });

    test('previous event passes over edges that play from where it is', () {
      // A camera that keeps video only around detections: the motion at
      // noon was swept, so it plays from the next recording, the
      // person's, which starts 10 s before them.
      final (from, to) = dayBounds(at(12));
      final m = TimelineModel.build(
        from: from,
        to: to,
        now: at(20),
        recordings: [
          rec(at(10), at(10, 5)),
          rec(at(13, 59, 50), at(14, 4, 50)),
        ],
        activity: CameraActivity(
          recordMode: 'detections',
          activity: [
            span('motion', at(10, 1), at(10, 2)),
            span('motion', at(12), at(12, 1), kept: false),
            span('person', at(14), at(14, 0, 40)),
            // After the last recording: nothing to play from there.
            span('motion', at(16), at(16, 1), kept: false),
          ],
        ),
      );
      // Each press plays from the edge it goes to, as playback does.
      List<DateTime> press(DateTime start, bool forward) {
        final out = <DateTime>[];
        var position = start;
        for (var i = 0; i < 8; i++) {
          final e = forward ? m.nextEvent(position) : m.previousEvent(position);
          if (e == null) break;
          position = playableFrom(m.recordings, e)!.toLocal();
          out.add(position);
        }
        return out;
      }

      expect(press(at(14, 0, 20), false), [
        at(14),
        // The swept motion: the start of the person's recording.
        at(13, 59, 50),
        // Not there again: on back to the motion before it.
        at(10, 2),
        at(10, 1),
      ]);
      expect(press(at(10, 1), true), [
        at(10, 2),
        at(13, 59, 50),
        at(14),
        at(14, 0, 40),
        // The motion after the last recording isn't gone to.
      ]);
    });

    test('live alarms carry on what the server sent', () {
      final (from, to) = dayBounds(at(12));
      // The server answered at 14:00 with motion and a person going on.
      final server = CameraActivity(
        activity: [
          span('motion', at(13, 58), at(14), open: true),
          span('person', at(13, 59), at(14), open: true),
        ],
      );
      final live = [
        // Motion still going, as the board heard.
        Alarm(id: 5, cameraId: 1, kind: 'motion', started: at(13, 58)),
        // The person ended at 14:01.
        Alarm(
          id: 6,
          cameraId: 1,
          kind: 'person',
          started: at(13, 59),
          ended: at(14, 1),
        ),
        // A tamper alarm the server didn't have yet.
        Alarm(id: 7, cameraId: 1, kind: 'tamper', started: at(14, 3)),
      ];
      final m = TimelineModel.build(
        from: from,
        to: to,
        now: at(14, 5),
        recordings: const [],
        activity: server,
        live: live,
      );
      final motion = m.activity.firstWhere((s) => s.kind == 'motion');
      expect(motion.end, at(14, 5));
      expect(motion.open, isTrue);
      final person = m.activity.firstWhere((s) => s.kind == 'person');
      expect(person.end, at(14, 1));
      expect(person.open, isFalse);
      expect(m.going, isTrue);
      expect([for (final a in m.alarms) a.kind], ['tamper']);
      // Without live alarms, what the server sent as going runs to now.
      final alone = TimelineModel.build(
        from: from,
        to: to,
        now: at(14, 5),
        recordings: const [],
        activity: server,
      );
      expect([for (final s in alone.activity) s.end], [at(14, 5), at(14, 5)]);
      // The same alarm from the server and from the board is marked once,
      // whatever ids each gives it.
      final both = TimelineModel.build(
        from: from,
        to: to,
        now: at(14, 5),
        recordings: const [],
        activity: CameraActivity(
          alarms: [
            ActivityAlarm(
              id: 3 * siteStride + 7,
              kind: 'tamper',
              start: at(14, 3),
            ),
          ],
        ),
        live: live,
      );
      expect(both.alarms, hasLength(1));
    });

    test('an alarm from the server and from the board is marked once', () {
      final (from, to) = dayBounds(at(12));
      TimelineModel build(List<ActivityAlarm> server, List<Alarm> live) =>
          TimelineModel.build(
            from: from,
            to: to,
            now: at(20),
            recordings: const [],
            activity: CameraActivity(alarms: server),
            live: live,
          );
      // The server keeps the start to the millisecond; the board has it
      // from the event, to the microsecond.
      final kept = at(9).add(const Duration(milliseconds: 123));
      final heard = at(9).add(const Duration(microseconds: 123456));
      final once = build(
        [ActivityAlarm(id: 7, kind: 'intrusion', start: kept)],
        [Alarm(id: 7, cameraId: 1, kind: 'intrusion', started: heard)],
      );
      expect(once.alarms, hasLength(1));
      // In a fleet the board's ids carry the server's place in it, and
      // the server's own answer doesn't.
      final fleet = build(
        [ActivityAlarm(id: 7, kind: 'intrusion', start: kept)],
        [
          Alarm(
            id: 2 * siteStride + 7,
            cameraId: 2 * siteStride + 1,
            kind: 'intrusion',
            started: heard,
          ),
        ],
      );
      expect(fleet.alarms, hasLength(1));
      // Two alarms of a kind starting together are two.
      final two = build(
        [
          ActivityAlarm(id: 7, kind: 'input', start: kept),
          ActivityAlarm(id: 8, kind: 'input', start: kept),
        ],
        [Alarm(id: 8, cameraId: 1, kind: 'input', started: heard)],
      );
      expect([for (final a in two.alarms) a.id], unorderedEquals([7, 8]));
    });

    test(
      'a period the server sent as going grows until it is heard ending',
      () {
        final (from, to) = dayBounds(at(12));
        // The server answered at 14:00 with motion going on since 13:58.
        final server = CameraActivity(
          activity: [span('motion', at(13, 58), at(14), open: true)],
        );
        TimelineModel build(List<Alarm> live) => TimelineModel.build(
          from: from,
          to: to,
          now: at(14, 5),
          recordings: const [],
          activity: server,
          live: live,
        );
        // The board holds only the newest alarms, so it may not have this
        // one: it still grows.
        final unknown = build(const []);
        expect(unknown.activity.single.end, at(14, 5));
        expect(unknown.going, isTrue);
        // Nor does an earlier period of its kind stop it.
        final earlier = build([
          Alarm(
            id: 1,
            cameraId: 1,
            kind: 'motion',
            started: at(12),
            ended: at(12, 1),
          ),
        ]);
        expect(earlier.activity.last.start, at(13, 58));
        expect(earlier.activity.last.end, at(14, 5));
        // Heard ending at 14:02: it stops there.
        final ended = build([
          Alarm(
            id: 2,
            cameraId: 1,
            kind: 'motion',
            started: at(13, 59),
            ended: at(14, 2),
          ),
        ]);
        expect(ended.activity.single.start, at(13, 58));
        expect(ended.activity.single.end, at(14, 2));
        expect(ended.going, isFalse);
      },
    );

    test('a period heard ending stays ended when the board drops it', () {
      final (from, to) = dayBounds(at(12));
      final cache = TimelineCache();
      final server = CameraActivity(
        activity: [span('motion', at(13, 58), at(14), open: true)],
      );
      final first = cache.model(
        from: from,
        to: to,
        recordings: const [],
        activity: server,
        live: [
          Alarm(
            id: 2,
            cameraId: 1,
            kind: 'motion',
            started: at(13, 59),
            ended: at(14, 2),
          ),
        ],
        now: at(14, 5),
      );
      expect(first.activity.single.end, at(14, 2));
      // The board keeps at most 1000 alarms, and lets old motion go.
      final later = cache.model(
        from: from,
        to: to,
        recordings: const [],
        activity: server,
        live: const [],
        now: at(15),
      );
      expect(later.activity.single.end, at(14, 2));
      expect(later.going, isFalse);
    });

    test("an older server's alarm list stands in for the activity", () {
      final a = CameraActivity.fromAlarms([
        Alarm(
          id: 1,
          cameraId: 1,
          kind: 'motion',
          started: at(9),
          ended: at(9, 1),
        ),
        Alarm(id: 2, cameraId: 1, kind: 'person', started: at(9, 2)),
        Alarm(id: 3, cameraId: 1, kind: 'tamper', started: at(9, 3)),
        Alarm(id: 4, cameraId: 1, kind: 'input', started: at(9, 4)),
      ], recordMode: 'motion');
      expect(a.fromAlarms, isTrue);
      expect(a.onEvents, isTrue);
      expect([for (final s in a.activity) s.kind], ['motion', 'person']);
      expect(a.activity[1].open, isTrue);
      // Newest first, as the server sends them.
      expect([for (final x in a.alarms) x.id], [4, 3]);
    });

    test('the activity answer is read whole', () {
      final a = CameraActivity.fromJson({
        'activity': [
          {
            'kind': 'motion',
            'start': '2026-12-15T09:00:00Z',
            'end': '2026-12-15T09:01:00Z',
            'kept': false,
          },
          {
            'kind': 'person',
            'start': '2026-12-15T09:00:30Z',
            'end': '2026-12-15T09:02:00Z',
            'kept': true,
            'open': true,
          },
        ],
        'alarms': [
          {
            'id': 4,
            'kind': 'tamper',
            'start': '2026-12-15T09:05:00Z',
            'end': null,
            'priority': 3,
          },
        ],
        'record_mode': 'detections',
        'pre_event_seconds': 5,
        'post_event_seconds': 20,
        'motion_source': 'camera',
        'history_from': '2026-12-01T00:00:00Z',
        'history_days': 14,
        'truncated': true,
      });
      expect(a.activity.first.kept, isFalse);
      expect(a.activity.first.start, DateTime.utc(2026, 12, 15, 9).toLocal());
      expect(a.activity.last.open, isTrue);
      expect(a.alarms.single.end, isNull);
      expect(a.alarms.single.priority, 3);
      expect(a.recordMode, 'detections');
      expect(a.onEvents, isTrue);
      expect(a.preEventSeconds, 5);
      expect(a.postEventSeconds, 20);
      expect(a.motionSource, MotionSource.camera);
      expect(a.historyFrom, DateTime.utc(2026, 12, 1).toLocal());
      expect(a.historyDays, 14);
      expect(a.truncated, isTrue);
      expect(a.fromAlarms, isFalse);
      // A fleet moves alarm ids into the app's.
      expect(a.withAlarmIds((id) => id + 3000).alarms.single.id, 3004);
      // Fields an older answer leaves out.
      final bare = CameraActivity.fromJson(const {});
      expect(bare.motionSource, MotionSource.unknown);
      expect(bare.historyFrom, isNull);
      expect(bare.activity, isEmpty);
    });

    test('a busy day of more than 1000 periods is drawn quickly', () {
      final (from, to) = dayBounds(at(12));
      final spans = [
        for (var i = 0; i < 1500; i++)
          span(
            'motion',
            from.add(Duration(seconds: i * 50)),
            from.add(Duration(seconds: i * 50 + 20)),
          ),
      ];
      final watch = Stopwatch()..start();
      final m = TimelineModel.build(
        from: from,
        to: to,
        now: to,
        recordings: [rec(from, to)],
        activity: CameraActivity(activity: spans),
      );
      expect(m.count(ActivityBand.motion), 1500);
      expect(m.pieces, hasLength(1500));
      expect(watch.elapsed, lessThan(const Duration(seconds: 1)));
    });

    test('the cache builds again only when something changed', () {
      final (from, to) = dayBounds(at(12));
      final cache = TimelineCache();
      const none = <RecordingSpan>[];
      final info = CameraActivity(
        activity: [span('motion', at(10), at(10, 1), open: true)],
      );
      final first = cache.model(
        from: from,
        to: to,
        recordings: none,
        activity: info,
        live: [Alarm(id: 1, cameraId: 1, kind: 'motion', started: at(10))],
        now: at(10, 2),
      );
      // A new list with the same alarms, a second later: the same model.
      expect(
        cache.model(
          from: from,
          to: to,
          recordings: none,
          activity: info,
          live: [Alarm(id: 1, cameraId: 1, kind: 'motion', started: at(10))],
          now: at(10, 2, 1),
        ),
        same(first),
      );
      // Activity going on: built again after 5 seconds, longer.
      final later = cache.model(
        from: from,
        to: to,
        recordings: none,
        activity: info,
        live: [Alarm(id: 1, cameraId: 1, kind: 'motion', started: at(10))],
        now: at(10, 2, 6),
      );
      expect(later, isNot(same(first)));
      expect(later.activity.single.end, at(10, 2, 6));
      // The alarm ended: built again.
      final ended = cache.model(
        from: from,
        to: to,
        recordings: none,
        activity: info,
        live: [
          Alarm(
            id: 1,
            cameraId: 1,
            kind: 'motion',
            started: at(10),
            ended: at(10, 2, 3),
          ),
        ],
        now: at(10, 2, 7),
      );
      expect(ended.activity.single.end, at(10, 2, 3));
      expect(ended.going, isFalse);
    });
  });
}
