import 'dart:math' as math;

import '../api/activity.dart';
import '../api/fleet.dart' show siteStride;
import '../api/models.dart';
import 'clock_zone.dart';

export 'clock_zone.dart' show ClockZone;

/// Where playback should start when the user picks [t]: [t] itself if it
/// was recorded, otherwise the start of the next recording, or null when
/// nothing was recorded after it.
DateTime? playableFrom(List<RecordingSpan> spans, DateTime t) {
  for (final s in spans) {
    if (s.contains(t)) return t;
    if (s.start.isAfter(t)) return s.start;
  }
  return null;
}

/// How long to play from [t] in one request: to the end of its span,
/// at most [max]. The player asks for the next piece when one ends.
Duration clipLength(
  List<RecordingSpan> spans,
  DateTime t, {
  Duration max = const Duration(minutes: 30),
}) {
  for (final s in spans) {
    if (s.contains(t)) {
      final left = s.end.difference(t);
      return left < max ? left : max;
    }
  }
  return Duration.zero;
}

/// The day [day] falls in on [zone]'s clock (this device's unless given),
/// as start and end instants. A UTC time, such as a recorded span's
/// start, counts in the day it falls in there, not in its UTC date.
(DateTime, DateTime) dayBounds(
  DateTime day, {
  ClockZone zone = ClockZone.local,
}) {
  final l = zone.wall(day);
  return (zone.at(l.year, l.month, l.day), zone.at(l.year, l.month, l.day + 1));
}

/// Position of [t] across the day starting at [dayStart], from 0 to 1.
double dayFraction(DateTime dayStart, DateTime dayEnd, DateTime t) {
  final total = dayEnd.difference(dayStart).inMilliseconds;
  final f = t.difference(dayStart).inMilliseconds / total;
  return f.clamp(0.0, 1.0);
}

String _two(int n) => n.toString().padLeft(2, '0');

/// [t] as HH:MM:SS on [zone]'s clock (this device's unless given).
String clock(DateTime t, {ClockZone zone = ClockZone.local}) {
  final l = zone.wall(t);
  return '${_two(l.hour)}:${_two(l.minute)}:${_two(l.second)}';
}

/// [t] as HH:MM:SS.mmm, as the playback clock shows it: "15:11:52.052".
String clockMs(DateTime t, {ClockZone zone = ClockZone.local}) {
  final l = zone.wall(t);
  return '${clock(t, zone: zone)}.${l.millisecond.toString().padLeft(3, '0')}';
}

const _weekdays = [
  'Monday',
  'Tuesday',
  'Wednesday',
  'Thursday',
  'Friday',
  'Saturday',
  'Sunday',
];

const _monthNames = [
  'January',
  'February',
  'March',
  'April',
  'May',
  'June',
  'July',
  'August',
  'September',
  'October',
  'November',
  'December',
];

/// [t]'s date in full, as the playback clock shows it: "Thursday
/// 10 December 2026".
String longDate(DateTime t, {ClockZone zone = ClockZone.local}) =>
    _longWall(zone.wall(t));

/// A clock's reading [l] as a date in full.
String _longWall(DateTime l) =>
    '${_weekdays[l.weekday - 1]} ${l.day} ${_monthNames[l.month - 1]} '
    '${l.year}';

/// [t]'s day as a ruler labels it: "Thu 10".
String shortDay(DateTime t, {ClockZone zone = ClockZone.local}) {
  final l = zone.wall(t);
  return '${_weekdays[l.weekday - 1].substring(0, 3)} ${l.day}';
}

/// The date over the ruler for [view]: "Thursday 10 December 2026", or
/// "Thursday 10 to Friday 11 December 2026" when it spans days.
String dateHeader(TimelineView view, {ClockZone zone = ClockZone.local}) {
  final a = zone.wall(view.from);
  final b = zone.wall(view.to.subtract(const Duration(milliseconds: 1)));
  if (a.year == b.year && a.month == b.month && a.day == b.day) {
    return longDate(view.from, zone: zone);
  }
  String day(DateTime l) => '${_weekdays[l.weekday - 1]} ${l.day}';
  final last = _longWall(b);
  if (a.year != b.year) return '${_longWall(a)} to $last';
  if (a.month != b.month) {
    return '${day(a)} ${_monthNames[a.month - 1]} to $last';
  }
  return '${day(a)} to $last';
}

/// What the timeline shows: any stretch from [shortest] to [longest].
/// Panning and zooming make new views; the page loads what a view shows.
class TimelineView {
  const TimelineView(this.from, this.to);

  /// [span] long, with [centre] in its middle.
  factory TimelineView.around(DateTime centre, Duration span) {
    final s = _clampSpan(span);
    final from = centre.subtract(s ~/ 2);
    return TimelineView(from, from.add(s));
  }

  /// The whole of [day]'s day on [zone]'s clock.
  factory TimelineView.day(DateTime day, {ClockZone zone = ClockZone.local}) {
    final (from, to) = dayBounds(day, zone: zone);
    return TimelineView(from, to);
  }

  /// The closest the timeline zooms in, and the furthest out.
  static const shortest = Duration(seconds: 10);
  static const longest = Duration(days: 31);

  final DateTime from, to;

  Duration get span => to.difference(from);
  DateTime get centre => from.add(span ~/ 2);

  /// Where [t] is across the view: 0 at [from], 1 at [to], and beyond
  /// those outside it.
  double fraction(DateTime t) =>
      t.difference(from).inMicroseconds / span.inMicroseconds;

  /// The time at [f] across the view.
  DateTime timeAt(double f) =>
      from.add(Duration(microseconds: (span.inMicroseconds * f).round()));

  bool contains(DateTime t) => !t.isBefore(from) && t.isBefore(to);

  /// [factor] times as long (more than 1 zooms out), keeping [around]
  /// (the centre unless given) where it is across the view.
  TimelineView zoomed(double factor, {DateTime? around}) {
    final at = around ?? centre;
    final f = fraction(at);
    final s = _clampSpan(
      Duration(microseconds: (span.inMicroseconds * factor).round()),
    );
    final from = at.subtract(
      Duration(microseconds: (s.inMicroseconds * f).round()),
    );
    return TimelineView(from, from.add(s));
  }

  /// [span] long, keeping [around] (the centre unless given) where it is
  /// across the view.
  TimelineView withSpan(Duration span, {DateTime? around}) =>
      zoomed(span.inMicroseconds / this.span.inMicroseconds, around: around);

  /// Moved later by [by] (earlier when negative).
  TimelineView panned(Duration by) => TimelineView(from.add(by), to.add(by));

  /// The same view, moved so it shows some of the past before [now]
  /// rather than only time still to come, and, when [earliest] is given,
  /// some time after it.
  TimelineView limited({required DateTime now, DateTime? earliest}) {
    final margin = span ~/ 10;
    var v = this;
    final latest = now.subtract(margin);
    if (v.from.isAfter(latest)) v = v.panned(latest.difference(v.from));
    if (earliest != null) {
      final first = earliest.add(margin);
      if (v.to.isBefore(first)) v = v.panned(first.difference(v.to));
    }
    return v;
  }

  /// The same view kept inside [from] to [to], as a camera's strip keeps
  /// to its day.
  TimelineView within(DateTime from, DateTime to) {
    final room = to.difference(from);
    if (span >= room) return TimelineView(from, to);
    if (this.from.isBefore(from)) return TimelineView(from, from.add(span));
    if (this.to.isAfter(to)) return TimelineView(to.subtract(span), to);
    return this;
  }

  /// The view that keeps [t] in sight as it plays: this one while [t] is
  /// in it, else the next page of the same length, with [t] a tenth of
  /// the way in, or centred on [t] after a jump further away.
  TimelineView following(DateTime t) {
    if (contains(t)) return this;
    final page = TimelineView(
      t.subtract(span ~/ 10),
      t.subtract(span ~/ 10).add(span),
    );
    // Just past the end, as it plays on: the next page.
    if (!t.isBefore(to) && t.difference(to) < span ~/ 2) return page;
    return TimelineView.around(t, span);
  }

  @override
  bool operator ==(Object other) =>
      other is TimelineView && other.from == from && other.to == to;

  @override
  int get hashCode => Object.hash(from, to);

  @override
  String toString() => 'TimelineView($from, $to)';
}

Duration _clampSpan(Duration s) => s < TimelineView.shortest
    ? TimelineView.shortest
    : s > TimelineView.longest
    ? TimelineView.longest
    : s;

/// The steps the ruler's labels can go in, shortest first.
const tickSteps = [
  Duration(seconds: 1),
  Duration(seconds: 5),
  Duration(seconds: 10),
  Duration(seconds: 30),
  Duration(minutes: 1),
  Duration(minutes: 5),
  Duration(minutes: 10),
  Duration(minutes: 30),
  Duration(hours: 1),
  Duration(hours: 3),
  Duration(hours: 6),
  Duration(hours: 12),
  Duration(days: 1),
  Duration(days: 7),
];

/// The shortest step whose labels sit at least [gap] pixels apart on a
/// ruler [width] pixels wide showing [span].
Duration tickStep(Duration span, double width, {double gap = 64}) {
  if (width <= 0) return tickSteps.last;
  final perPixel = span.inMicroseconds / width;
  for (final s in tickSteps) {
    if (s.inMicroseconds / perPixel >= gap) return s;
  }
  return tickSteps.last;
}

/// A mark on the ruler: [label] is empty for the small marks between the
/// labelled ones.
class TimelineTick {
  const TimelineTick(this.at, this.label);

  final DateTime at;
  final String label;

  bool get major => label.isNotEmpty;

  @override
  bool operator ==(Object other) =>
      other is TimelineTick && other.at == at && other.label == label;

  @override
  int get hashCode => Object.hash(at, label);

  @override
  String toString() => 'TimelineTick($at, $label)';
}

/// How [t] is labelled on a ruler marked every [step]: ":SS" between the
/// minutes ("HH:MM" on them) below a minute, "HH:MM" up to a day, and the
/// day ("Thu 10") at midnight and for longer steps.
String tickLabel(
  DateTime t,
  Duration step, {
  ClockZone zone = ClockZone.local,
}) {
  final l = zone.wall(t);
  final midnight = l.hour == 0 && l.minute == 0 && l.second == 0;
  if (step >= const Duration(days: 1) || midnight && step.inSeconds >= 60) {
    return shortDay(t, zone: zone);
  }
  if (step < const Duration(minutes: 1) && l.second != 0) {
    return ':${_two(l.second)}';
  }
  return '${_two(l.hour)}:${_two(l.minute)}';
}

/// The times in [view] that fall on whole multiples of [step] on [zone]'s
/// clock: whole seconds, minutes and hours from midnight, midnights, and
/// Mondays for weeks.
List<DateTime> tickTimes(
  TimelineView view,
  Duration step, {
  ClockZone zone = ClockZone.local,
}) {
  final out = <DateTime>[];
  void add(DateTime t) {
    if (view.contains(t) && (out.isEmpty || t.isAfter(out.last))) out.add(t);
  }

  final first = zone.wall(view.from);
  if (step >= const Duration(days: 1)) {
    var d = first.day;
    if (step.inDays == 7) d -= (first.weekday - DateTime.monday);
    for (var i = 0; ; i += step.inDays) {
      final t = zone.at(first.year, first.month, d + i);
      if (!t.isBefore(view.to)) break;
      add(t);
    }
  } else if (step >= const Duration(hours: 1)) {
    // Each day's hours on the clock, so a change of clocks keeps them on
    // the hour.
    for (var i = 0; ; i++) {
      final day = zone.at(first.year, first.month, first.day + i);
      if (!day.isBefore(view.to)) break;
      for (var h = 0; h < 24; h += step.inHours) {
        add(zone.at(first.year, first.month, first.day + i, h));
      }
    }
  } else {
    final ms = step.inMilliseconds;
    final into =
        ((first.hour * 60 + first.minute) * 60 + first.second) * 1000 +
        first.millisecond;
    final next = (into + ms - 1) ~/ ms * ms;
    for (
      var t = view.from.add(Duration(milliseconds: next - into));
      t.isBefore(view.to);
      t = t.add(step)
    ) {
      add(t);
    }
  }
  return out;
}

/// The ruler's marks for [view] on a ruler [width] pixels wide: labelled
/// ones at least [gap] pixels apart, and small ones between them at least
/// [minorGap] apart.
List<TimelineTick> timelineTicks(
  TimelineView view,
  double width, {
  double gap = 64,
  double minorGap = 8,
  ClockZone zone = ClockZone.local,
}) {
  final step = tickStep(view.span, width, gap: gap);
  final i = tickSteps.indexOf(step);
  // Small marks one step down, where they don't crowd.
  final perPixel = view.span.inMicroseconds / math.max(1.0, width);
  final below = i > 0 ? tickSteps[i - 1] : null;
  final minor = below != null && below.inMicroseconds / perPixel >= minorGap
      ? below
      : null;
  final major = tickTimes(view, step, zone: zone);
  final labelled = {for (final t in major) t.microsecondsSinceEpoch};
  return [
    for (final t in minor == null ? major : tickTimes(view, minor, zone: zone))
      TimelineTick(
        t,
        labelled.contains(t.microsecondsSinceEpoch)
            ? tickLabel(t, step, zone: zone)
            : '',
      ),
  ];
}

/// How far Page Up and Page Down move the playhead on [view] before the
/// timeline has been laid out: a step of the ruler, as a timeline about
/// 800 pixels wide marks it. Once laid out, the page uses the step drawn
/// (see `DayTimeline.onStep`).
Duration pageStep(TimelineView view) => tickStep(view.span, 800, gap: 100);

/// What to load for [view]: whole days on [zone]'s clock, from the start
/// of its first day to the end of its last, up to today (nothing was
/// recorded after [now]). Panning within those days then needs no load.
TimelineView loadRange(
  TimelineView view, {
  ClockZone zone = ClockZone.local,
  DateTime? now,
}) {
  final at = now ?? DateTime.now();
  final (from, _) = dayBounds(view.from, zone: zone);
  var last = view.to.subtract(const Duration(microseconds: 1));
  if (last.isAfter(at)) last = at;
  if (last.isBefore(from)) last = from;
  final (_, to) = dayBounds(last, zone: zone);
  return TimelineView(from, to);
}

/// Whether [loaded] holds all of [view] that can have been recorded by
/// [now], so showing it needs no load.
bool rangeCovers(TimelineView? loaded, TimelineView view, {DateTime? now}) {
  if (loaded == null) return false;
  final at = now ?? DateTime.now();
  var end = view.to.isAfter(at) ? at : view.to;
  if (end.isBefore(view.from)) end = view.from;
  return !view.from.isBefore(loaded.from) && !end.isAfter(loaded.to);
}

/// What the playback page does once the timeline stops moving (see
/// [settledLoad]).
enum SettledLoad {
  /// Nothing: the days loaded hold what it shows.
  none,

  /// Ask again shortly: a load that will play is under way.
  later,

  /// Load the days it shows, while what plays goes on.
  now,
}

/// What to do once the timeline settles on [view], with [loaded] in hand.
/// While [waiting] for a load that will play, such as the first, Open in
/// tile's or a day picked, a load for [view] would take its place and
/// what it was to play would be lost; so the page waits for it to finish.
SettledLoad settledLoad(
  TimelineView? loaded,
  TimelineView view, {
  required bool waiting,
  DateTime? now,
}) {
  if (waiting) return SettledLoad.later;
  if (rangeCovers(loaded, view, now: now)) return SettledLoad.none;
  return SettledLoad.now;
}

/// The zoom buttons' spans.
const zoomSpans = [
  (label: '24 h', span: Duration(hours: 24), words: '24 hours'),
  (label: '6 h', span: Duration(hours: 6), words: '6 hours'),
  (label: '1 h', span: Duration(hours: 1), words: '1 hour'),
  (label: '10 min', span: Duration(minutes: 10), words: '10 minutes'),
  (label: '1 min', span: Duration(minutes: 1), words: '1 minute'),
];

// ---- Playback speed and recordings ----

/// The speeds playback offers, slowest first.
const playbackSpeeds = [0.25, 0.5, 1.0, 2.0, 4.0, 8.0, 16.0];

/// A speed as the menu shows it: "¼×", "½×", "1×" to "16×".
String speedLabel(double speed) => switch (speed) {
  0.25 => '¼×',
  0.5 => '½×',
  _ => '${speed % 1 == 0 ? speed.toInt() : speed}×',
};

/// A speed in words, for screen readers: "quarter speed", "half speed",
/// "normal speed" or "2 times".
String speedWords(double speed) => switch (speed) {
  0.25 => 'quarter speed',
  0.5 => 'half speed',
  1.0 => 'normal speed',
  _ => '${speed % 1 == 0 ? speed.toInt() : speed} times',
};

/// The speed [steps] places faster (slower when negative) than [speed],
/// kept to [playbackSpeeds].
double stepSpeed(double speed, int steps) {
  var i = playbackSpeeds.indexOf(speed);
  if (i < 0) i = playbackSpeeds.indexOf(1.0);
  return playbackSpeeds[(i + steps).clamp(0, playbackSpeeds.length - 1)];
}

/// Where "Next recording" goes from [t]: the start of the first recording
/// after the one playing, passing over the gap between them. Null when
/// there is none in [spans].
DateTime? nextRecording(Iterable<RecordingSpan> spans, DateTime t) {
  final after = t.add(nextSlack).microsecondsSinceEpoch;
  for (final (a, _) in _recordedIntervals(spans)) {
    if (a > after) return DateTime.fromMicrosecondsSinceEpoch(a);
  }
  return null;
}

/// Where "Previous recording" goes from [t]: the start of the recording
/// playing, or of the one before when [t] is just after that start
/// (within [previousSlack]), so pressing again goes on back.
DateTime? previousRecording(Iterable<RecordingSpan> spans, DateTime t) {
  final before = t.subtract(previousSlack).microsecondsSinceEpoch;
  DateTime? found;
  for (final (a, _) in _recordedIntervals(spans)) {
    if (a >= before) break;
    found = DateTime.fromMicrosecondsSinceEpoch(a);
  }
  return found;
}

/// A lettered pin on the timeline, such as a thumbnail search's result.
class TimelinePin {
  const TimelinePin(this.at, this.letter, {this.note = ''});

  final DateTime at;

  /// One or two letters, such as "A".
  final String letter;

  /// What it marks, for the bubble and screen readers.
  final String note;
}

// ---- Activity on the timeline ----

/// Periods of one kind less than this apart are joined, as the server
/// joins them.
const activityGap = Duration(seconds: 2);

/// How long a moment, such as a line being crossed, counts on the
/// timeline, so it can be drawn and pointed at.
const momentLength = Duration(seconds: 1);

/// What the timeline draws for activity, lowest first: where kinds
/// overlap, a later band covers an earlier one. People beat vehicles,
/// vehicles beat other analytics, and those beat plain motion.
enum ActivityBand { motion, analytics, vehicle, person }

/// The band a kind of activity is drawn in.
ActivityBand bandOf(String kind) => switch (kind) {
  'motion' => ActivityBand.motion,
  'person' => ActivityBand.person,
  'vehicle' => ActivityBand.vehicle,
  _ => ActivityBand.analytics,
};

/// [spans] with each kind's periods joined where they overlap or are
/// less than [gap] apart, by start. A period still going runs to [now].
List<ActivitySpan> mergeActivity(
  Iterable<ActivitySpan> spans,
  DateTime now, {
  Duration gap = activityGap,
}) {
  final byKind = <String, List<ActivitySpan>>{};
  for (final s in spans) {
    (byKind[s.kind] ??= []).add(s);
  }
  final out = <ActivitySpan>[];
  for (final list in byKind.values) {
    list.sort((a, b) => a.start.compareTo(b.start));
    ActivitySpan? cur;
    for (final s in list) {
      final end = s.endAt(now);
      if (cur != null && !s.start.isAfter(cur.end.add(gap))) {
        cur = ActivitySpan(
          kind: cur.kind,
          start: cur.start,
          end: end.isAfter(cur.end) ? end : cur.end,
          kept: cur.kept && s.kept,
          open: end.isAfter(cur.end) ? s.open : cur.open,
        );
        continue;
      }
      if (cur != null) out.add(cur);
      cur = s.copyWith(end: end);
    }
    if (cur != null) out.add(cur);
  }
  out.sort(_byStart);
  return out;
}

int _byStart(ActivitySpan a, ActivitySpan b) {
  final c = a.start.compareTo(b.start);
  return c != 0 ? c : bandOf(a.kind).index - bandOf(b.kind).index;
}

/// [spans] cut to the window from [from] to [to]; those outside it are
/// left out. A moment exactly at [from] is kept.
List<ActivitySpan> clipActivity(
  Iterable<ActivitySpan> spans,
  DateTime from,
  DateTime to,
) => [
  for (final s in spans)
    if (s.start.isBefore(to) &&
        (s.end.isAfter(from) || !s.start.isBefore(from)))
      s.copyWith(
        start: s.start.isBefore(from) ? from : s.start,
        end: s.end.isAfter(to) ? to : s.end,
        // One going on past the window doesn't grow in it.
        open: s.open && !s.end.isAfter(to),
      ),
];

/// A stretch of the timeline's activity: the band that shows there, and
/// whether video was recorded under it. Recorded stretches are filled;
/// the others are drawn as an outline.
class TimelinePiece {
  const TimelinePiece(
    this.band,
    this.start,
    this.end, {
    required this.recorded,
  });

  final ActivityBand band;
  final DateTime start, end;
  final bool recorded;

  bool contains(DateTime t) => !t.isBefore(start) && t.isBefore(end);

  @override
  bool operator ==(Object other) =>
      other is TimelinePiece &&
      other.band == band &&
      other.start == start &&
      other.end == end &&
      other.recorded == recorded;

  @override
  int get hashCode => Object.hash(band, start, end, recorded);

  @override
  String toString() =>
      'TimelinePiece(${band.name}, $start, $end, recorded: $recorded)';
}

/// The recorded stretches of [spans], joined where they touch or are
/// less than a second apart, in microseconds since the epoch.
List<(int, int)> _recordedIntervals(Iterable<RecordingSpan> spans) {
  final list = [
    for (final s in spans)
      (s.start.microsecondsSinceEpoch, s.end.microsecondsSinceEpoch),
  ]..sort((a, b) => a.$1.compareTo(b.$1));
  final out = <(int, int)>[];
  for (final (a, b) in list) {
    if (out.isNotEmpty && a <= out.last.$2 + Duration.microsecondsPerSecond) {
      if (b > out.last.$2) out.last = (out.last.$1, b);
    } else {
      out.add((a, b));
    }
  }
  return out;
}

/// The stretches [spans] (already merged, with their ends) cover, each
/// with the band that wins there, and split where video was recorded
/// ([recorded]) and where it was not. A moment counts as [momentLength].
List<TimelinePiece> layerActivity(
  Iterable<ActivitySpan> spans,
  Iterable<RecordingSpan> recorded,
) {
  // A sweep across the starts and ends, counting each band's periods.
  final points = <(int, int, int)>[];
  for (final s in spans) {
    final a = s.start.microsecondsSinceEpoch;
    var b = s.end.microsecondsSinceEpoch;
    if (b - a < momentLength.inMicroseconds) {
      b = a + momentLength.inMicroseconds;
    }
    final band = bandOf(s.kind).index;
    points
      ..add((a, band, 1))
      ..add((b, band, -1));
  }
  points.sort((x, y) => x.$1.compareTo(y.$1));
  final count = List.filled(ActivityBand.values.length, 0);
  final stretches = <(int, int, int)>[];
  int? last;
  for (var i = 0; i < points.length;) {
    final t = points[i].$1;
    if (last != null && t > last) {
      var top = -1;
      for (var b = count.length - 1; b >= 0; b--) {
        if (count[b] > 0) {
          top = b;
          break;
        }
      }
      if (top >= 0) {
        if (stretches.isNotEmpty &&
            stretches.last.$1 == top &&
            stretches.last.$3 == last) {
          stretches.last = (top, stretches.last.$2, t);
        } else {
          stretches.add((top, last, t));
        }
      }
    }
    for (; i < points.length && points[i].$1 == t; i++) {
      count[points[i].$2] += points[i].$3;
    }
    last = t;
  }
  // Each stretch split where the recording starts and stops.
  final rec = _recordedIntervals(recorded);
  DateTime at(int us) => DateTime.fromMicrosecondsSinceEpoch(us);
  final out = <TimelinePiece>[];
  var j = 0;
  for (final (band, a, b) in stretches) {
    while (j < rec.length && rec[j].$2 <= a) {
      j++;
    }
    var t = a;
    var k = j;
    while (t < b) {
      final ActivityBand kind = ActivityBand.values[band];
      if (k < rec.length && rec[k].$1 <= t) {
        final e = b < rec[k].$2 ? b : rec[k].$2;
        out.add(TimelinePiece(kind, at(t), at(e), recorded: true));
        t = e;
        if (rec[k].$2 <= t) k++;
      } else {
        final e = k < rec.length && rec[k].$1 < b ? rec[k].$1 : b;
        out.add(TimelinePiece(kind, at(t), at(e), recorded: false));
        t = e;
      }
    }
  }
  return out;
}

/// Where "Previous event" and "Next event" go: the starts and ends of
/// activity (all kinds together) and the starts of alarms, in order.
List<DateTime> eventEdges(
  Iterable<ActivitySpan> spans,
  Iterable<ActivityAlarm> alarms,
) {
  final sorted = [...spans]..sort((a, b) => a.start.compareTo(b.start));
  final edges = <DateTime>{};
  DateTime? start, end;
  for (final s in sorted) {
    if (start != null && !s.start.isAfter(end!)) {
      if (s.end.isAfter(end)) end = s.end;
      continue;
    }
    if (start != null) edges.addAll([start, end!]);
    start = s.start;
    end = s.end;
  }
  if (start != null) edges.addAll([start, end!]);
  edges.addAll(alarms.map((a) => a.start));
  return edges.toList()..sort();
}

/// An edge this close after the playhead counts as where it is.
const nextSlack = Duration(milliseconds: 500);

/// An edge this close before the playhead counts as where it is, so
/// pressing Previous again while it plays goes on back.
const previousSlack = Duration(milliseconds: 1500);

/// The first edge after [t]; one within [slack] of it is passed over,
/// as the player is already there.
DateTime? nextEdge(
  List<DateTime> edges,
  DateTime t, {
  Duration slack = nextSlack,
}) {
  final after = t.add(slack);
  for (final e in edges) {
    if (e.isAfter(after)) return e;
  }
  return null;
}

/// The last edge before [t]; one within [slack] of it is passed over, so
/// pressing again while it plays goes on back.
DateTime? previousEdge(
  List<DateTime> edges,
  DateTime t, {
  Duration slack = previousSlack,
}) {
  final before = t.subtract(slack);
  for (final e in edges.reversed) {
    if (e.isBefore(before)) return e;
  }
  return null;
}

/// [s], which the server sent as still going, closed if [heard] (what the
/// app heard of the camera since) says it ended: an alarm of its kind
/// that was going when the server answered (at [ActivitySpan.end]) and
/// has ended. It then ends where that alarm did. With nothing heard of
/// it, it goes on: the app holds only the newest alarms, so a long
/// period may have started before them.
ActivitySpan _settle(ActivitySpan s, Iterable<ActivitySpan> heard) {
  final answered = s.end;
  DateTime? end;
  for (final l in heard) {
    if (l.kind != s.kind || l.open) continue;
    if (l.start.isAfter(answered.add(activityGap)) ||
        l.end.isBefore(answered.subtract(activityGap))) {
      continue;
    }
    if (end == null || l.end.isAfter(end)) end = l.end;
  }
  if (end == null) return s;
  return s.copyWith(end: end.isAfter(s.end) ? end : s.end, open: false);
}

/// Whether [a] and [b] are the same alarm, one from the server's answer
/// and the other as the app heard it. The server's own number tells:
/// the app's adds the server's place in a fleet ([siteStride]), and the
/// starts differ, as the server keeps them to the millisecond and events
/// carry them to the microsecond. Without numbers, the kind and a start
/// less than a second apart stand in.
bool _sameAlarm(ActivityAlarm a, ActivityAlarm b) {
  if (a.id != 0 && b.id != 0) return a.id % siteStride == b.id % siteStride;
  return a.kind == b.kind &&
      a.start.difference(b.start).abs() < const Duration(seconds: 1);
}

/// Everything a camera's timeline draws for a window from [from] to
/// [to]: the recorded video, the activity over it by band, and the
/// alarm markers.
class TimelineModel {
  TimelineModel._({
    required this.from,
    required this.to,
    required this.now,
    required this.info,
    required this.recordings,
    required this.activity,
    required this.pieces,
    required this.alarms,
    required this.edges,
  });

  /// Builds the model from the [recordings] the media server lists and
  /// the [activity] the server sent. [live] are the camera's alarms as
  /// the app hears of them, so activity that starts, goes on or stops
  /// after the server answered shows too: a period the server sent as
  /// still going grows to [now] until [live] has it ended (see
  /// [_settle]). The model's [info] is [activity] with those periods
  /// ended, so they stay ended once [live] lets them go.
  factory TimelineModel.build({
    required DateTime from,
    required DateTime to,
    required List<RecordingSpan> recordings,
    CameraActivity activity = const CameraActivity(),
    Iterable<Alarm>? live,
    DateTime? now,
  }) {
    final at = now ?? DateTime.now();
    final liveActivity = live == null ? null : CameraActivity.fromAlarms(live);
    var info = activity;
    if (liveActivity != null && activity.activity.any((s) => s.open)) {
      var changed = false;
      final settled = [
        for (final s in activity.activity)
          if (s.open) _settle(s, liveActivity.activity) else s,
      ];
      for (var i = 0; i < settled.length; i++) {
        if (!identical(settled[i], activity.activity[i])) changed = true;
      }
      if (changed) info = activity.withActivity(settled);
    }
    final spans = [...info.activity, ...?liveActivity?.activity];
    final merged = clipActivity(mergeActivity(spans, at), from, to);
    // The same alarm can come from the server and from live events: it
    // is marked once (see [_sameAlarm]).
    bool inWindow(ActivityAlarm a) =>
        !a.start.isBefore(from) && a.start.isBefore(to);
    final server = activity.alarms.where(inWindow).toList();
    final numbers = {
      for (final a in server)
        if (a.id != 0) a.id % siteStride,
    };
    final unnumbered = [
      for (final a in server)
        if (a.id == 0) a,
    ];
    bool known(ActivityAlarm a) =>
        a.id != 0 && numbers.contains(a.id % siteStride) ||
        (a.id == 0 ? server : unnumbered).any((b) => _sameAlarm(a, b));
    final alarms = [
      ...server,
      for (final a in liveActivity?.alarms ?? const <ActivityAlarm>[])
        if (inWindow(a) && !known(a)) a,
    ]..sort((a, b) => a.start.compareTo(b.start));
    final recorded = [
      for (final r in recordings)
        if (r.end.isAfter(from) && r.start.isBefore(to)) r,
    ]..sort((a, b) => a.start.compareTo(b.start));
    return TimelineModel._(
      from: from,
      to: to,
      now: at,
      info: info,
      recordings: recorded,
      activity: merged,
      pieces: layerActivity(merged, recorded),
      alarms: alarms,
      edges: eventEdges(merged, alarms),
    );
  }

  final DateTime from, to;

  /// When it was built: periods still going end then.
  final DateTime now;

  /// What the server said about the camera (or what stood in for it),
  /// with the periods it sent as still going ended where the app heard
  /// them end.
  final CameraActivity info;

  /// The recorded video in the window, by start.
  final List<RecordingSpan> recordings;

  /// Activity periods, each kind's joined, cut to the window, by start.
  final List<ActivitySpan> activity;

  /// The activity as drawn: one band per stretch, with or without
  /// recording under it.
  final List<TimelinePiece> pieces;

  /// Alarms that need acknowledging, starting in the window, oldest first.
  final List<ActivityAlarm> alarms;

  /// See [eventEdges].
  final List<DateTime> edges;

  /// Whether some activity is still going, so the model should be built
  /// again as time passes.
  bool get going => activity.any((s) => s.open);

  /// How many periods of activity of [band] there are.
  int count(ActivityBand band) =>
      activity.where((s) => bandOf(s.kind) == band).length;

  /// How long video was recorded in the window.
  Duration get recordedLength {
    var us = 0;
    for (final (a, b) in _recordedIntervals(recordings)) {
      final lo = a < from.microsecondsSinceEpoch
          ? from.microsecondsSinceEpoch
          : a;
      final hi = b > to.microsecondsSinceEpoch ? to.microsecondsSinceEpoch : b;
      if (hi > lo) us += hi - lo;
    }
    return Duration(microseconds: us);
  }

  /// Whether video was recorded at [t].
  bool recordedAt(DateTime t) => recordings.any((r) => r.contains(t));

  /// Where Next event goes from [t]: the first edge after it that has
  /// video from there on. Playing an edge where nothing was recorded
  /// starts at the next recording (see [playableFrom]).
  DateTime? nextEvent(DateTime t) {
    final after = t.add(nextSlack);
    for (final e in edges) {
      if (e.isAfter(after) && playableFrom(recordings, e) != null) return e;
    }
    return null;
  }

  /// Where Previous event goes from [t]: the last edge before it that
  /// plays from before it. An edge where nothing was recorded plays from
  /// the next recording, which may be where the player already is, so it
  /// is passed over and pressing again goes on back.
  DateTime? previousEvent(DateTime t) {
    final before = t.subtract(previousSlack);
    for (final e in edges.reversed) {
      if (!e.isBefore(before)) continue;
      final from = playableFrom(recordings, e);
      if (from != null && from.isBefore(before)) return e;
    }
    return null;
  }

  /// The stretch of activity drawn at [t], or within [slack] of it, so a
  /// short one can be pointed at.
  TimelinePiece? pieceAt(DateTime t, {Duration slack = Duration.zero}) {
    TimelinePiece? best;
    var bestGap = slack.inMicroseconds + 1;
    for (final p in pieces) {
      final gap = p.contains(t)
          ? 0
          : t.isBefore(p.start)
          ? p.start.difference(t).inMicroseconds
          : t.difference(p.end).inMicroseconds;
      if (gap < bestGap ||
          gap == bestGap && best != null && p.band.index > best.band.index) {
        best = p;
        bestGap = gap;
      }
    }
    return best;
  }

  /// The period of [band] around [t] (within [slack]), the longest when
  /// several kinds of other analytics meet there.
  ActivitySpan? spanAt(
    DateTime t,
    ActivityBand band, {
    Duration slack = Duration.zero,
  }) {
    ActivitySpan? best;
    for (final s in activity) {
      if (bandOf(s.kind) != band) continue;
      final end = s.end.difference(s.start) < momentLength
          ? s.start.add(momentLength)
          : s.end;
      if (t.isBefore(s.start.subtract(slack)) || t.isAfter(end.add(slack))) {
        continue;
      }
      if (best == null ||
          s.end.difference(s.start) > best.end.difference(best.start)) {
        best = s;
      }
    }
    return best;
  }

  /// The alarm marked nearest [t], within [slack].
  ActivityAlarm? alarmNear(DateTime t, Duration slack) {
    ActivityAlarm? best;
    Duration? bestGap;
    for (final a in alarms) {
      final gap = a.start.difference(t).abs();
      if (gap > slack) continue;
      if (bestGap == null || gap < bestGap) {
        best = a;
        bestGap = gap;
      }
    }
    return best;
  }

  /// The recorded stretch with no activity around [t]: from the end of
  /// the activity or the start of the recording before it, to the start
  /// of the next activity or the end of the recording. Null when [t] is
  /// not recorded.
  (DateTime, DateTime)? quietAround(DateTime t) {
    final rec = _recordedIntervals(recordings);
    final us = t.microsecondsSinceEpoch;
    for (final (a, b) in rec) {
      if (us < a || us >= b) continue;
      var lo = a < from.microsecondsSinceEpoch
          ? from.microsecondsSinceEpoch
          : a;
      var hi = b > to.microsecondsSinceEpoch ? to.microsecondsSinceEpoch : b;
      for (final p in pieces) {
        final ps = p.start.microsecondsSinceEpoch;
        final pe = p.end.microsecondsSinceEpoch;
        if (pe <= us && pe > lo) lo = pe;
        if (ps > us && ps < hi) hi = ps;
      }
      return (
        DateTime.fromMicrosecondsSinceEpoch(lo),
        DateTime.fromMicrosecondsSinceEpoch(hi),
      );
    }
    return null;
  }

  /// The stretch with no recording around [t], up to [now] on today's
  /// timeline; null when [t] is recorded or still to come.
  (DateTime, DateTime)? gapAround(DateTime t) {
    if (t.isAfter(now) || t.isBefore(from) || !t.isBefore(to)) return null;
    if (recordedAt(t)) return null;
    var lo = from;
    var hi = now.isBefore(to) ? now : to;
    for (final r in recordings) {
      if (!r.end.isAfter(t) && r.end.isAfter(lo)) lo = r.end;
      if (r.start.isAfter(t) && r.start.isBefore(hi)) hi = r.start;
    }
    return (lo.toLocal(), hi.toLocal());
  }
}

/// Builds a [TimelineModel] again only when what it is made from changes,
/// or, while activity is still going, once [every] has passed, so the
/// current period grows. A period the server sent as still going stays
/// ended once the live alarms said so, even after the board lets that
/// alarm go (it keeps only so many).
class TimelineCache {
  TimelineCache({this.every = const Duration(seconds: 5)});

  final Duration every;
  TimelineModel? _model;
  List<RecordingSpan>? _recordings;
  CameraActivity? _activity;

  /// [_activity] with the periods heard ending ended: the last model's
  /// [TimelineModel.info].
  CameraActivity? _settled;
  int? _live;
  DateTime? _from, _to;

  /// What of [live] the model uses, so a new list holding the same
  /// alarms doesn't build it again.
  static int? _liveKey(List<Alarm>? live) => live == null
      ? null
      : Object.hashAll([
          for (final a in live) Object.hash(a.id, a.kind, a.started, a.ended),
        ]);

  TimelineModel model({
    required DateTime from,
    required DateTime to,
    required List<RecordingSpan> recordings,
    required CameraActivity activity,
    List<Alarm>? live,
    DateTime? now,
  }) {
    final at = now ?? DateTime.now();
    final m = _model;
    final key = _liveKey(live);
    if (m != null &&
        identical(recordings, _recordings) &&
        identical(activity, _activity) &&
        key == _live &&
        from == _from &&
        to == _to &&
        !(m.going && at.difference(m.now) >= every)) {
      return m;
    }
    final settled = identical(activity, _activity) ? _settled : null;
    _recordings = recordings;
    _activity = activity;
    _live = key;
    _from = from;
    _to = to;
    final built = TimelineModel.build(
      from: from,
      to: to,
      recordings: recordings,
      activity: settled ?? activity,
      live: live,
      now: at,
    );
    _settled = built.info;
    return _model = built;
  }
}
