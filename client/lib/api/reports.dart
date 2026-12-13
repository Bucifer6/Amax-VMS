/// Alarm reports: how many alarms came in, how they ended and how fast
/// people answered them over a range of days. Servers from 0.19 make
/// them, for operators and admins, counting only the cameras the user
/// sees.
library;

/// What a report covers: a range of time, and one camera, a group of
/// cameras or every camera the user sees.
class ReportQuery {
  const ReportQuery({this.after, this.before, this.cameraId, this.group = ''});

  /// The start of the range (alarms that started then or later), and its
  /// end (alarms that started before it). The server takes the 7 days up
  /// to now when neither is given.
  final DateTime? after, before;

  /// One camera; null for every camera the user sees.
  final int? cameraId;

  /// A camera group such as "Head office/Car park", which takes in its
  /// subgroups too; empty for every group.
  final String group;

  /// The longest range a report covers.
  static const maxRange = Duration(days: 366);

  /// What is wrong with the range, in words, or null when the server will
  /// take it.
  String? get problem {
    final a = after, b = before;
    if (a != null && b != null) {
      if (!a.isBefore(b)) {
        return 'The start of the range must be before its end.';
      }
      if (b.difference(a) > maxRange) {
        return 'A report covers at most 366 days.';
      }
    }
    return null;
  }

  Map<String, String> toQuery() => {
    if (after != null) 'after': after!.toUtc().toIso8601String(),
    if (before != null) 'before': before!.toUtc().toIso8601String(),
    if (cameraId != null && cameraId! > 0) 'camera': '${cameraId!}',
    if (group.trim().isNotEmpty) 'group': group.trim(),
  };
}

int _int(Object? v) => v is num ? v.toInt() : 0;

double? _seconds(Object? v) => v is num ? v.toDouble() : null;

String _text(Object? v) => v is String ? v : '';

DateTime? _time(Object? v) =>
    v is String ? DateTime.tryParse(v)?.toLocal() : null;

Map<String, dynamic> _map(Object? v) =>
    v is Map ? v.cast<String, dynamic>() : const {};

List<Map<String, dynamic>> _maps(Object? v) => [
  if (v is List)
    for (final e in v)
      if (e is Map) e.cast<String, dynamic>(),
];

/// Counts by priority, 1 (low) to 4 (critical); a priority the server
/// left out counts 0.
Map<int, int> _byPriority(Object? v) {
  final m = _map(v);
  return {for (var p = 1; p <= 4; p++) p: _int(m['$p'])};
}

/// What happened to the alarms that started in the range.
class ReportTotals {
  const ReportTotals({
    this.alarms = 0,
    this.acknowledged = 0,
    this.resolved = 0,
    this.escalated = 0,
    this.waiting = 0,
    this.falseAlarms = 0,
  });

  final int alarms, acknowledged, resolved, escalated;

  /// Still waiting now: nobody has acknowledged them and they aren't
  /// snoozed.
  final int waiting;

  /// Resolved with an outcome that says it was a false alarm.
  final int falseAlarms;

  factory ReportTotals.fromJson(Map<String, dynamic> j) => ReportTotals(
    alarms: _int(j['alarms']),
    acknowledged: _int(j['acknowledged']),
    resolved: _int(j['resolved']),
    escalated: _int(j['escalated']),
    waiting: _int(j['waiting']),
    falseAlarms: _int(j['false_alarms']),
  );
}

/// How many alarms of one kind ("motion", "fire").
class KindCount {
  const KindCount(this.kind, this.count);
  final String kind;
  final int count;
}

/// How many resolved alarms had one outcome. An empty [code] is resolved
/// with no outcome given.
class DispositionCount {
  const DispositionCount({
    required this.code,
    required this.label,
    required this.count,
  });

  final String code, label;
  final int count;

  /// Whether the outcome says it was a false alarm.
  bool get isFalse => code.startsWith('false_');
}

/// One calendar day in the server's time zone.
class DayCount {
  const DayCount({
    required this.day,
    required this.count,
    this.byPriority = const {1: 0, 2: 0, 3: 0, 4: 0},
  });

  /// The day as the server wrote it: "2026-12-01".
  final String day;
  final int count;
  final Map<int, int> byPriority;

  /// The day as a date, or null when the server wrote something else.
  DateTime? get date {
    final m = RegExp(r'^(\d{4})-(\d{2})-(\d{2})$').firstMatch(day);
    if (m == null) return null;
    return DateTime(
      int.parse(m.group(1)!),
      int.parse(m.group(2)!),
      int.parse(m.group(3)!),
    );
  }
}

/// A camera with many alarms. [name] is empty when the camera was
/// removed.
class CameraCount {
  const CameraCount({
    required this.cameraId,
    this.name = '',
    this.count = 0,
    this.falseAlarms = 0,
  });

  final int cameraId;
  final String name;
  final int count, falseAlarms;
}

/// The middle and the 90th percentile of a set of response times, in
/// seconds; both null when there was nothing to measure.
class ResponseStats {
  const ResponseStats({this.median, this.p90, this.count = 0});

  final double? median, p90;
  final int count;

  factory ResponseStats.fromJson(Map<String, dynamic> j) {
    final count = _int(j['count']);
    return ResponseStats(
      median: count == 0 ? null : _seconds(j['median_seconds']),
      p90: count == 0 ? null : _seconds(j['p90_seconds']),
      count: count,
    );
  }
}

/// Response times overall and for each priority, 1 to 4.
class ResponseTimes {
  const ResponseTimes({
    this.all = const ResponseStats(),
    this.byPriority = const {},
  });

  final ResponseStats all;
  final Map<int, ResponseStats> byPriority;

  /// The times for one priority; none measured when the server left it
  /// out.
  ResponseStats of(int priority) =>
      byPriority[priority] ?? const ResponseStats();

  factory ResponseTimes.fromJson(Map<String, dynamic> j) {
    final by = _map(j['by_priority']);
    return ResponseTimes(
      all: ResponseStats.fromJson(j),
      byPriority: {
        for (var p = 1; p <= 4; p++) p: ResponseStats.fromJson(_map(by['$p'])),
      },
    );
  }
}

/// What one person did with the alarms in the range.
class OperatorLoad {
  const OperatorLoad({
    required this.username,
    this.acknowledged = 0,
    this.resolved = 0,
    this.medianAck,
  });

  final String username;
  final int acknowledged, resolved;

  /// The middle of their times to acknowledge, in seconds; null when they
  /// only resolved alarms.
  final double? medianAck;
}

/// How fast alarms came in, the measure EEMUA 191 and ISA-18.2 use.
class AlarmRate {
  const AlarmRate({this.average = 0, this.peak = 0, this.peakAt});

  /// Alarms in an average 10 minutes of the range.
  final double average;

  /// The most alarms that started within any 10 minutes, and when that
  /// busiest 10 minutes began.
  final int peak;
  final DateTime? peakAt;

  factory AlarmRate.fromJson(Map<String, dynamic> j) => AlarmRate(
    average: j['average_per_10_minutes'] is num
        ? (j['average_per_10_minutes'] as num).toDouble()
        : 0,
    peak: _int(j['peak_per_10_minutes']),
    peakAt: _time(j['peak_at']),
  );
}

/// An alarm report from the server.
class AlarmReport {
  const AlarmReport({
    required this.after,
    required this.before,
    required this.generatedAt,
    this.timeZone = '',
    this.cameraId,
    this.group = '',
    this.totals = const ReportTotals(),
    this.byPriority = const {1: 0, 2: 0, 3: 0, 4: 0},
    this.byKind = const [],
    this.byDisposition = const [],
    this.falseAlarmRate,
    this.byDay = const [],
    this.byHour = const [],
    this.topCameras = const [],
    this.timeToAck = const ResponseTimes(),
    this.timeToResolve = const ResponseTimes(),
    this.operators = const [],
    this.alarmRate = const AlarmRate(),
    this.truncated = false,
  });

  /// The range the report covers, as the server took it.
  final DateTime after, before;
  final DateTime generatedAt;

  /// The server's time zone, such as "GMT": days and hours count in it.
  final String timeZone;

  /// The camera or group it was asked for.
  final int? cameraId;
  final String group;

  final ReportTotals totals;
  final Map<int, int> byPriority;

  /// Most first.
  final List<KindCount> byKind;

  /// Outcomes of the resolved alarms, most first.
  final List<DispositionCount> byDisposition;

  /// False alarms over resolved alarms, 0 to 1; null when none were
  /// resolved.
  final double? falseAlarmRate;

  /// Every day the range touches, oldest first.
  final List<DayCount> byDay;

  /// Alarms by the hour of day they started, 0 to 23: always 24.
  final List<int> byHour;

  /// Up to 10 cameras, most alarms first.
  final List<CameraCount> topCameras;
  final ResponseTimes timeToAck, timeToResolve;
  final List<OperatorLoad> operators;
  final AlarmRate alarmRate;

  /// The range held more alarms than the server counts (200,000): the
  /// report covers the newest of them.
  final bool truncated;

  /// Whether the range runs up to now, so new alarms land in it.
  bool get runsToNow => !before.isBefore(generatedAt);

  factory AlarmReport.fromJson(Map<String, dynamic> j) {
    final generated = _time(j['generated_at']) ?? DateTime.now();
    final before = _time(j['before']) ?? generated;
    final hours = [
      if (j['by_hour'] is List)
        for (final h in (j['by_hour'] as List).take(24)) _int(h),
    ];
    final camera = _int(j['camera_id']);
    return AlarmReport(
      after: _time(j['after']) ?? before.subtract(const Duration(days: 7)),
      before: before,
      generatedAt: generated,
      timeZone: _text(j['time_zone']),
      cameraId: camera > 0 ? camera : null,
      group: _text(j['group']),
      totals: ReportTotals.fromJson(_map(j['totals'])),
      byPriority: _byPriority(j['by_priority']),
      byKind: [
        for (final k in _maps(j['by_kind']))
          KindCount(_text(k['kind']), _int(k['count'])),
      ],
      byDisposition: [
        for (final d in _maps(j['by_disposition']))
          DispositionCount(
            code: _text(d['code']),
            label: _text(d['label']),
            count: _int(d['count']),
          ),
      ],
      falseAlarmRate: j['false_alarm_rate'] is num
          ? (j['false_alarm_rate'] as num).toDouble().clamp(0, 1).toDouble()
          : null,
      byDay: [
        for (final d in _maps(j['by_day']))
          DayCount(
            day: _text(d['day']),
            count: _int(d['count']),
            byPriority: _byPriority(d['by_priority']),
          ),
      ],
      byHour: [...hours, for (var i = hours.length; i < 24; i++) 0],
      topCameras: [
        for (final c in _maps(j['top_cameras']))
          CameraCount(
            cameraId: _int(c['camera_id']),
            name: _text(c['name']),
            count: _int(c['count']),
            falseAlarms: _int(c['false_alarms']),
          ),
      ],
      timeToAck: ResponseTimes.fromJson(_map(j['time_to_ack'])),
      timeToResolve: ResponseTimes.fromJson(_map(j['time_to_resolve'])),
      operators: [
        for (final o in _maps(j['operators']))
          OperatorLoad(
            username: _text(o['username']),
            acknowledged: _int(o['acknowledged']),
            resolved: _int(o['resolved']),
            medianAck: _seconds(o['median_ack_seconds']),
          ),
      ],
      alarmRate: AlarmRate.fromJson(_map(j['alarm_rate'])),
      truncated: j['truncated'] == true,
    );
  }
}

/// A response time in words: "45 s", "7 min 18 s", "2 h 5 min", "3 days
/// 4 h"; a dash when there was nothing to measure.
String formatSeconds(double? seconds) {
  if (seconds == null) return '–';
  if (seconds < 10) {
    final s = (seconds * 10).round() / 10;
    return s == s.roundToDouble() ? '${s.round()} s' : '$s s';
  }
  final total = seconds.round();
  if (total < 60) return '$total s';
  final m = total ~/ 60, s = total % 60;
  if (m < 60) return s == 0 ? '$m min' : '$m min $s s';
  final h = m ~/ 60, mm = m % 60;
  if (h < 24) return mm == 0 ? '$h h' : '$h h $mm min';
  final d = h ~/ 24, hh = h % 24;
  final days = d == 1 ? '1 day' : '$d days';
  return hh == 0 ? days : '$days $hh h';
}

/// A share as a percentage: "33%", "4.5%"; a dash when there is none.
String formatShare(double? share) {
  if (share == null) return '–';
  final pct = share * 100;
  if (pct >= 10) return '${pct.round()}%';
  final r = (pct * 10).round() / 10;
  return r == r.roundToDouble() ? '${r.round()}%' : '$r%';
}
