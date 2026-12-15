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
