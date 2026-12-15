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

  test('zoomed windows stay inside the day and centre on the playhead', () {
    final day = DateTime(2026, 12, 10);
    expect(timelineWindow(day, const Duration(hours: 24), null), (
      DateTime(2026, 12, 10),
      DateTime(2026, 12, 11),
    ));
    expect(
      timelineWindow(day, const Duration(hours: 1), DateTime(2026, 12, 10, 9)),
      (DateTime(2026, 12, 10, 8, 30), DateTime(2026, 12, 10, 9, 30)),
    );
    expect(
      timelineWindow(
        day,
        const Duration(hours: 6),
        DateTime(2026, 12, 10, 23, 50),
      ),
      (DateTime(2026, 12, 10, 18), DateTime(2026, 12, 11)),
    );
  });

  test('labels fall on round times', () {
    final labels = timelineLabels(
      DateTime(2026, 12, 10, 8, 35),
      DateTime(2026, 12, 10, 9, 35),
      const Duration(minutes: 10),
    );
    expect(labels.first, DateTime(2026, 12, 10, 8, 40));
    expect(labels.last, DateTime(2026, 12, 10, 9, 30));
    expect(labels, hasLength(6));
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
      final (from, to) = timelineWindow(t, const Duration(hours: 1), t);
      expect(t.isBefore(from) || !t.isBefore(to), isFalse);
      final labels = timelineLabels(from, to, const Duration(minutes: 10));
      expect(labels.every((x) => x.minute % 10 == 0), isTrue);
    }
  });
}
