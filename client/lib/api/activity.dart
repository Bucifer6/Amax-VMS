import 'models.dart';

/// A period of motion or of one kind of detection on a camera, as its
/// recordings timeline shows it.
class ActivitySpan {
  const ActivitySpan({
    required this.kind,
    required this.start,
    required this.end,
    this.kept = true,
    this.open = false,
  });

  /// One of [activityKinds]: motion, person, vehicle, object,
  /// line_crossing, loitering or crowd.
  final String kind;
  final DateTime start, end;

  /// False for plain motion on a camera that keeps only the video around
  /// detections: its video is deleted.
  final bool kept;

  /// Still going when it was read: it runs on to now.
  final bool open;

  /// [end], or now while it is still going.
  DateTime endAt(DateTime now) => open && now.isAfter(end) ? now : end;

  factory ActivitySpan.fromJson(Map<String, dynamic> j) => ActivitySpan(
    kind: j['kind'] as String? ?? '',
    start: DateTime.parse(j['start'] as String).toLocal(),
    end: DateTime.parse(j['end'] as String).toLocal(),
    kept: j['kept'] as bool? ?? true,
    open: j['open'] as bool? ?? false,
  );

  ActivitySpan copyWith({DateTime? start, DateTime? end, bool? open}) =>
      ActivitySpan(
        kind: kind,
        start: start ?? this.start,
        end: end ?? this.end,
        kept: kept,
        open: open ?? this.open,
      );

  @override
  String toString() => 'ActivitySpan($kind, $start, $end)';
}

/// An alarm that needs acknowledging, marked under a camera's timeline.
class ActivityAlarm {
  const ActivityAlarm({
    required this.id,
    required this.kind,
    required this.start,
    this.end,
    this.priority = 0,
  });

  final int id;
  final String kind;
  final DateTime start;

  /// Null while it is going on.
  final DateTime? end;
  final int priority;

  factory ActivityAlarm.fromJson(Map<String, dynamic> j) => ActivityAlarm(
    id: (j['id'] as num?)?.toInt() ?? 0,
    kind: j['kind'] as String? ?? '',
    start: DateTime.parse(j['start'] as String).toLocal(),
    end: j['end'] is String
        ? DateTime.parse(j['end'] as String).toLocal()
        : null,
    priority: (j['priority'] as num?)?.toInt() ?? 0,
  );

  factory ActivityAlarm.of(Alarm a) => ActivityAlarm(
    id: a.id,
    kind: a.kind,
    start: a.started,
    end: a.ended,
    priority: a.priority,
  );

  ActivityAlarm withId(int id) => ActivityAlarm(
    id: id,
    kind: kind,
    start: start,
    end: end,
    priority: priority,
  );
}

/// Where a camera's motion comes from, for the timeline's key.
enum MotionSource {
  /// The server's own motion detection.
  server,

  /// The camera's own motion events.
  camera,

  /// Neither: the timeline can't show motion.
  none,

  /// The server didn't say (an older one).
  unknown,
}

/// What a camera's recordings timeline shows for a window: motion and
/// detections as periods, alarms as markers, and how the camera records.
/// From GET /api/v1/cameras/{id}/activity; servers up to 0.19.1 don't
/// have it, and [CameraActivity.fromAlarms] stands in.
class CameraActivity {
  const CameraActivity({
    this.activity = const [],
    this.alarms = const [],
    this.recordMode = '',
    this.preEventSeconds = 10,
    this.postEventSeconds = 30,
    this.motionSource = MotionSource.unknown,
    this.historyFrom,
    this.historyDays = 0,
    this.truncated = false,
    this.fromAlarms = false,
    this.failed = false,
  });

  /// Periods of activity, by start; a kind's periods don't overlap.
  final List<ActivitySpan> activity;

  /// Alarms that need acknowledging, newest first.
  final List<ActivityAlarm> alarms;

  /// "" records all the time, "motion" keeps the minutes around motion
  /// and detections, "detections" only around detections and alarms.
  final String recordMode;
  final int preEventSeconds, postEventSeconds;
  final MotionSource motionSource;

  /// How far back activity is kept: older video shows as recorded only.
  /// Null when none is deleted, or the server didn't say.
  final DateTime? historyFrom;
  final int historyDays;

  /// More than the server sends in one go happened in the window.
  final bool truncated;

  /// Built from an older server's alarm list, which may not hold all of
  /// a busy day's activity.
  final bool fromAlarms;

  /// The server's answer couldn't be read this time (the connection
  /// dropped, or the server failed), so what it holds isn't shown. Unlike
  /// [fromAlarms], trying again may help.
  final bool failed;

  /// Whether the camera keeps only the video around events, so recorded
  /// time is the video before and after them.
  bool get onEvents => recordMode == 'motion' || recordMode == 'detections';

  factory CameraActivity.fromJson(Map<String, dynamic> j) => CameraActivity(
    activity: [
      for (final s in j['activity'] as List? ?? const [])
        ActivitySpan.fromJson(s as Map<String, dynamic>),
    ],
    alarms: [
      for (final a in j['alarms'] as List? ?? const [])
        ActivityAlarm.fromJson(a as Map<String, dynamic>),
    ],
    recordMode: j['record_mode'] as String? ?? '',
    preEventSeconds: (j['pre_event_seconds'] as num?)?.toInt() ?? 10,
    postEventSeconds: (j['post_event_seconds'] as num?)?.toInt() ?? 30,
    motionSource: switch (j['motion_source']) {
      'server' => MotionSource.server,
      'camera' => MotionSource.camera,
      'none' => MotionSource.none,
      _ => MotionSource.unknown,
    },
    historyFrom: j['history_from'] is String
        ? DateTime.parse(j['history_from'] as String).toLocal()
        : null,
    historyDays: (j['history_days'] as num?)?.toInt() ?? 0,
    truncated: j['truncated'] as bool? ?? false,
  );

  /// The timeline as an older server's alarm [list] gives it: activity
  /// kinds as periods (one still going runs on to now), the others as
  /// alarms. [recordMode] is the camera's, when the app knows it.
  factory CameraActivity.fromAlarms(
    Iterable<Alarm> list, {
    String recordMode = '',
  }) {
    final activity = <ActivitySpan>[];
    final alarms = <ActivityAlarm>[];
    for (final a in list) {
      if (isActivityKind(a.kind)) {
        activity.add(
          ActivitySpan(
            kind: a.kind,
            start: a.started,
            end: a.ended ?? a.started,
            open: a.ended == null,
          ),
        );
      } else {
        alarms.add(ActivityAlarm.of(a));
      }
    }
    activity.sort((a, b) => a.start.compareTo(b.start));
    alarms.sort((a, b) => b.start.compareTo(a.start));
    return CameraActivity(
      activity: activity,
      alarms: alarms,
      recordMode: recordMode,
      fromAlarms: true,
    );
  }

  /// The same with alarm ids moved by [id], for a server of a fleet.
  CameraActivity withAlarmIds(int Function(int) id) =>
      _with(alarms: [for (final a in alarms) a.withId(id(a.id))]);

  /// The same with [spans] as its activity.
  CameraActivity withActivity(List<ActivitySpan> spans) =>
      _with(activity: spans);

  CameraActivity _with({
    List<ActivitySpan>? activity,
    List<ActivityAlarm>? alarms,
  }) => CameraActivity(
    activity: activity ?? this.activity,
    alarms: alarms ?? this.alarms,
    recordMode: recordMode,
    preEventSeconds: preEventSeconds,
    postEventSeconds: postEventSeconds,
    motionSource: motionSource,
    historyFrom: historyFrom,
    historyDays: historyDays,
    truncated: truncated,
    fromAlarms: fromAlarms,
    failed: failed,
  );
}

/// A camera's timeline activity. Servers up to 0.19.1 don't have it:
/// they answer with NotOnServer (see olderServer).
abstract interface class ActivitySource {
  Future<CameraActivity> activity(int cameraId, DateTime from, DateTime to);
}
