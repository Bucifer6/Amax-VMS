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

/// The local day [day] falls in, as start and end instants.
(DateTime, DateTime) dayBounds(DateTime day) {
  final start = DateTime(day.year, day.month, day.day);
  return (start, DateTime(day.year, day.month, day.day + 1));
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
