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
}
