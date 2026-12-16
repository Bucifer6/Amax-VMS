import '../api/activity.dart';
import '../api/fleet.dart' show siteStride;
import '../api/models.dart';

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

/// The local day [day] falls in, as start and end instants. A UTC time,
/// such as a recorded span's start, counts in the local day it falls in,
/// not in its UTC date.
(DateTime, DateTime) dayBounds(DateTime day) {
  final l = day.toLocal();
  final start = DateTime(l.year, l.month, l.day);
  return (start, DateTime(l.year, l.month, l.day + 1));
}

/// Position of [t] across the day starting at [dayStart], from 0 to 1.
double dayFraction(DateTime dayStart, DateTime dayEnd, DateTime t) {
  final total = dayEnd.difference(dayStart).inMilliseconds;
  final f = t.difference(dayStart).inMilliseconds / total;
  return f.clamp(0.0, 1.0);
}

/// [t] in local time as HH:MM:SS.
String clock(DateTime t) {
  final l = t.toLocal();
  String two(int n) => n.toString().padLeft(2, '0');
  return '${two(l.hour)}:${two(l.minute)}:${two(l.second)}';
}

/// How much of the day the timeline shows at once.
enum TimelineZoom {
  day('24 h', Duration(hours: 24), Duration(hours: 3)),
  quarter('6 h', Duration(hours: 6), Duration(hours: 1)),
  hour('1 h', Duration(hours: 1), Duration(minutes: 10));

  const TimelineZoom(this.label, this.span, this.labelEvery);

  final String label;
  final Duration span;

  /// How far apart the time labels are.
  final Duration labelEvery;
}

/// The part of [day] the timeline shows: [span] long, centred on [focus]
/// when given, and kept inside the day.
(DateTime, DateTime) timelineWindow(
  DateTime day,
  Duration span,
  DateTime? focus,
) {
  final (start, end) = dayBounds(day);
  if (span >= end.difference(start)) return (start, end);
  final centre = focus == null || focus.isBefore(start) || !focus.isBefore(end)
      ? start.add(end.difference(start) ~/ 2)
      : focus;
  var from = centre.subtract(span ~/ 2);
  if (from.isBefore(start)) from = start;
  if (from.add(span).isAfter(end)) from = end.subtract(span);
  return (from, from.add(span));
}

/// The times to label between [from] and [to], every [step] from midnight.
List<DateTime> timelineLabels(DateTime from, DateTime to, Duration step) {
  final (midnight, _) = dayBounds(from);
  final into = from.difference(midnight).inMinutes;
  final stepMin = step.inMinutes;
  var m = (into + stepMin - 1) ~/ stepMin * stepMin;
  final out = <DateTime>[];
  for (; ; m += stepMin) {
    final t = DateTime(midnight.year, midnight.month, midnight.day, 0, m);
    if (t.isAfter(to)) break;
    out.add(t);
  }
  return out;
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
