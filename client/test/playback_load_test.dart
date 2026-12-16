import 'package:amax_vms/state/timeline.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  // A day well in the past, so all of it can have been recorded.
  final now = DateTime(2025, 12, 20, 12);
  DateTime at(int d, int h) => DateTime(2025, 12, d, h);
  final day15 = TimelineView(at(15, 0), at(16, 0));

  group('once the timeline settles', () {
    test('the first load waits on, and a moved timeline loads after it', () {
      // The page opens on an alarm: nothing is loaded yet, and the first
      // load, which will play the alarm, is under way. The user zooms.
      final zoomed = TimelineView(at(15, 13), at(15, 14));
      expect(
        settledLoad(null, zoomed, waiting: true, now: now),
        SettledLoad.later,
        reason: 'a load now would drop the alarm moment',
      );
      // The first load is done, and it holds the zoomed view.
      expect(
        settledLoad(day15, zoomed, waiting: false, now: now),
        SettledLoad.none,
      );
    });

    test('a view past the days loaded loads once nothing waits', () {
      final dayAfter = TimelineView(at(16, 9), at(16, 10));
      expect(
        settledLoad(day15, dayAfter, waiting: true, now: now),
        SettledLoad.later,
      );
      expect(
        settledLoad(day15, dayAfter, waiting: false, now: now),
        SettledLoad.now,
      );
    });

    test('a view inside the days loaded needs nothing', () {
      expect(
        settledLoad(
          day15,
          TimelineView(at(15, 2), at(15, 3)),
          waiting: false,
          now: now,
        ),
        SettledLoad.none,
      );
    });
  });
}
