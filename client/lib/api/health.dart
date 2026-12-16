/// System health: what has stopped working or is at risk on a server, and
/// how its cameras, recording, storage, integrations, access systems and
/// the server itself are doing. Servers from 0.19 work it out, for
/// operators and admins, over the cameras the user sees.
library;

import 'models.dart' show AIStatus;

int _int(Object? v) => v is num ? v.toInt() : 0;

int? _intOrNull(Object? v) => v is num ? v.toInt() : null;

String _text(Object? v) => v is String ? v : '';

bool _bool(Object? v, [bool or = false]) => v is bool ? v : or;

DateTime? _time(Object? v) =>
    v is String ? DateTime.tryParse(v)?.toLocal() : null;

Map<String, dynamic>? _mapOrNull(Object? v) =>
    v is Map ? v.cast<String, dynamic>() : null;

List<Map<String, dynamic>> _maps(Object? v) => [
  if (v is List)
    for (final e in v)
      if (e is Map) e.cast<String, dynamic>(),
];

/// How a server is doing, from best to worst.
enum HealthLevel {
  ok,
  warning,
  critical;

  /// Reads `ok`, `warning` or `critical`; anything else reads as [ok].
  static HealthLevel parse(Object? v) => switch (v) {
    'critical' => critical,
    'warning' => warning,
    _ => ok,
  };

  HealthLevel worst(HealthLevel other) => other.index > index ? other : this;
}

/// The areas problems are in, in the order the server lists them.
const healthAreas = [
  'server',
  'cameras',
  'recording',
  'storage',
  'integrations',
  'access',
  'time',
  'certificate',
  'backup',
];

/// Something that has stopped working (critical: video or evidence is
/// being lost now) or is at risk (warning).
class HealthProblem {
  const HealthProblem({
    required this.key,
    required this.severity,
    required this.area,
    required this.title,
    this.detail = '',
    this.cameraId = 0,
    this.integrationId = 0,
    this.accessSystemId = 0,
    this.since,
    this.actions = const [],
  });

  /// Stable while the problem lasts, such as `camera.offline:3`. Titles
  /// can change while it lasts; match on this.
  final String key;

  /// `critical` or `warning`.
  final String severity;

  /// `server`, `cameras`, `recording`, `storage`, `integrations`,
  /// `access`, `time`, `certificate` or `backup`.
  final String area;
  final String title, detail;

  /// The camera, integration or access system it is about; 0 for none.
  final int cameraId, integrationId, accessSystemId;

  /// When it began; null when not known.
  final DateTime? since;

  /// What this user can do about it from System health, such as
  /// [acceptClockAction]; empty for nothing, and from servers without
  /// actions.
  final List<String> actions;

  /// Anything but `critical` counts as a warning, so a new severity from
  /// a newer server still shows.
  bool get critical => severity == 'critical';

  HealthLevel get level =>
      critical ? HealthLevel.critical : HealthLevel.warning;

  factory HealthProblem.fromJson(Map<String, dynamic> j) => HealthProblem(
    key: _text(j['key']),
    severity: _text(j['severity']),
    area: _text(j['area']),
    title: _text(j['title']),
    detail: _text(j['detail']),
    cameraId: _int(j['camera_id']),
    integrationId: _int(j['integration_id']),
    accessSystemId: _int(j['access_system_id']),
    since: _time(j['since']),
    actions: [
      if (j['actions'] case final List list)
        for (final a in list)
          if (a is String) a,
    ],
  );
}

/// The action on the problem of the server's clock jumping ahead: an
/// admin says the new time is right, so deleting old recordings starts
/// again (see [HealthSource.acceptClock]).
const acceptClockAction = 'accept_clock';

/// Orders problems as people should read them: critical first, then by
/// area (the server's own problems first, as they stop everything else),
/// then by title and key.
int compareProblems(HealthProblem a, HealthProblem b) {
  final s = b.level.index.compareTo(a.level.index);
  if (s != 0) return s;
  int area(HealthProblem p) {
    final i = healthAreas.indexOf(p.area);
    return i < 0 ? healthAreas.length : i;
  }

  final r = area(a).compareTo(area(b));
  if (r != 0) return r;
  final t = a.title.toLowerCase().compareTo(b.title.toLowerCase());
  return t != 0 ? t : a.key.compareTo(b.key);
}

/// The cameras the user sees, by how their main stream is doing.
class HealthCameras {
  const HealthCameras({
    this.total = 0,
    this.online = 0,
    this.offline = 0,
    this.recording = 0,
    this.notRecording = 0,
    this.recordingOff = 0,
  });

  final int total, online, offline;

  /// Being recorded now.
  final int recording;

  /// Should record now but isn't (offline cameras that should record
  /// count here too).
  final int notRecording;

  /// Not meant to record now: switched off or outside their schedule.
  final int recordingOff;

  factory HealthCameras.fromJson(Map<String, dynamic> j) => HealthCameras(
    total: _int(j['total']),
    online: _int(j['online']),
    offline: _int(j['offline']),
    recording: _int(j['recording']),
    notRecording: _int(j['not_recording']),
    recordingOff: _int(j['recording_off']),
  );
}

/// The recordings disk.
class HealthStorage {
  const HealthStorage({
    this.available = false,
    this.total = 0,
    this.free = 0,
    this.minFree = 0,
    this.recordingsBytes = 0,
    this.perDay = 0,
    this.daysHeld,
    this.retentionTargetDays = 0,
    this.retentionMet = true,
    this.error = '',
    this.disks,
    this.notRecording = 0,
  });

  /// Each recording disk, from servers from 0.22 (null before); the
  /// figures above are then all the disks that take recordings, together.
  final List<HealthDisk>? disks;

  /// Cameras that should record but no disk can take.
  final int notRecording;

  /// False when nothing records (no media server) or the disk can't be
  /// read; the numbers are then 0.
  final bool available;
  final int total, free;

  /// Free space the server keeps by deleting the oldest recordings early.
  final int minFree;
  final int recordingsBytes;

  /// Recording per day, all cameras, at today's rate.
  final int perDay;

  /// Days the disk holds at that rate; null until there is a rate.
  final int? daysHeld;

  /// The longest retention any camera is set to.
  final int retentionTargetDays;

  /// Whether the disk holds every camera's retention at today's rate.
  final bool retentionMet;
  final String error;

  factory HealthStorage.fromJson(Map<String, dynamic> j) => HealthStorage(
    available: _bool(j['available']),
    total: _int(j['total']),
    free: _int(j['free']),
    minFree: _int(j['min_free']),
    recordingsBytes: _int(j['recordings_bytes']),
    perDay: _int(j['per_day']),
    daysHeld: _intOrNull(j['days_held_estimate']),
    retentionTargetDays: _int(j['retention_target_days']),
    retentionMet: _bool(j['retention_met'], true),
    error: _text(j['error']),
    disks: j['disks'] is List
        ? [for (final d in _maps(j['disks'])) HealthDisk.fromJson(d)]
        : null,
    notRecording: _int(j['not_recording']),
  );
}

/// One recording disk in System health.
class HealthDisk {
  const HealthDisk({
    required this.id,
    required this.label,
    this.path = '',
    this.state = '',
    this.reason = '',
    this.stateSince,
    this.total,
    this.free,
    this.reserve = 0,
    this.recordingsBytes = 0,
  });

  final int id;
  final String label;

  /// Its folder; given to admins only.
  final String path;

  /// `ok`, `full`, `draining`, `offline`, `no_access` or `error`, and why.
  final String state, reason;
  final DateTime? stateSince;

  /// Null while it is not connected.
  final int? total, free;
  final int reserve, recordingsBytes;

  factory HealthDisk.fromJson(Map<String, dynamic> j) => HealthDisk(
    id: _int(j['id']),
    label: _text(j['label']),
    path: _text(j['path']),
    state: _text(j['state']),
    reason: _text(j['reason']),
    stateSince: _time(j['state_since']),
    total: _intOrNull(j['total']),
    free: _intOrNull(j['free']),
    reserve: _int(j['reserve']),
    recordingsBytes: _int(j['recordings_bytes']),
  );
}

/// A panel, MQTT broker or other system that sends points.
class HealthIntegration {
  const HealthIntegration({
    required this.id,
    required this.name,
    this.kind = '',
    this.pointKind = '',
    this.state = '',
    this.lastMessageAt,
    this.silentMinutes = 0,
    this.error = '',
  });

  final int id;
  final String name;

  /// `serial`, `mqtt` or `http`.
  final String kind;

  /// The kind its new points get, such as `smoke`; may be empty.
  final String pointKind;

  /// `connected`, `disconnected`, `silent` (nothing came for longer than
  /// [silentMinutes]) or `off`.
  final String state;
  final DateTime? lastMessageAt;

  /// How often it must send something; 0 for no check.
  final int silentMinutes;
  final String error;

  factory HealthIntegration.fromJson(Map<String, dynamic> j) =>
      HealthIntegration(
        id: _int(j['id']),
        name: _text(j['name']),
        kind: _text(j['kind']),
        pointKind: _text(j['point_kind']),
        state: _text(j['state']),
        lastMessageAt: _time(j['last_message_at']),
        silentMinutes: _int(j['silent_minutes']),
        error: _text(j['error']),
      );
}

/// An access control system.
class HealthAccessSystem {
  const HealthAccessSystem({
    required this.id,
    required this.name,
    this.kind = '',
    this.state = '',
    this.lastEventAt,
    this.lastContactAt,
    this.silentMinutes = 0,
    this.error = '',
  });

  final int id;
  final String name;

  /// `push` (sends events with its token), `2n`, `net2` or `acm`.
  final String kind;

  /// `connected`, `disconnected`, `silent` (a push system that sent
  /// nothing for longer than [silentMinutes]) or `off`.
  final String state;

  /// How often a push system must send something; 0 for no check.
  final int silentMinutes;

  /// Its newest door event.
  final DateTime? lastEventAt;

  /// The last time it sent anything or answered the server.
  final DateTime? lastContactAt;
  final String error;

  factory HealthAccessSystem.fromJson(Map<String, dynamic> j) =>
      HealthAccessSystem(
        id: _int(j['id']),
        name: _text(j['name']),
        kind: _text(j['kind']),
        state: _text(j['state']),
        lastEventAt: _time(j['last_event_at']),
        lastContactAt: _time(j['last_contact_at']),
        silentMinutes: _int(j['silent_minutes']),
        error: _text(j['error']),
      );
}

/// MediaMTX, which brings in and records the cameras' video.
class HealthMediaServer {
  const HealthMediaServer({
    this.installed = true,
    this.running = false,
    this.checkedAt,
    this.downSince,
    this.restarts = 0,
    this.error = '',
  });

  /// False when it isn't beside the server: nothing records.
  final bool installed;

  /// It answers the server's checks.
  final bool running;

  /// When it last answered.
  final DateTime? checkedAt;

  /// When it stopped answering; null while running.
  final DateTime? downSince;

  /// Times it stopped in the last 10 minutes.
  final int restarts;
  final String error;

  factory HealthMediaServer.fromJson(Map<String, dynamic> j) =>
      HealthMediaServer(
        installed: _bool(j['installed'], true),
        running: _bool(j['running']),
        checkedAt: _time(j['checked_at']),
        downSince: _time(j['down_since']),
        restarts: _int(j['restarts']),
        error: _text(j['error']),
      );
}

/// A server's health, as one user sees it: their cameras' problems and
/// counts, and the server's own.
class HealthOverview {
  const HealthOverview({
    this.serverStatus = HealthLevel.ok,
    this.checkedAt,
    this.problems = const [],
    this.cameras,
    this.storage,
    this.integrations = const [],
    this.accessSystems = const [],
    this.mediaServer,
    this.certificateExpiresAt,
    this.lastBackupAt,
    this.ai,
    this.version = '',
    this.startedAt,
  });

  /// What the server said overall.
  final HealthLevel serverStatus;

  /// When the server worked this out.
  final DateTime? checkedAt;

  /// Most serious first (see [compareProblems]).
  final List<HealthProblem> problems;

  /// Null when the server left a part out.
  final HealthCameras? cameras;
  final HealthStorage? storage;
  final List<HealthIntegration> integrations;
  final List<HealthAccessSystem> accessSystems;
  final HealthMediaServer? mediaServer;

  /// When the server's certificate ends; null when not known.
  final DateTime? certificateExpiresAt;

  /// The newest settings backup; null for none.
  final DateTime? lastBackupAt;
  final AIStatus? ai;
  final String version;
  final DateTime? startedAt;

  int get criticalCount => problems.where((p) => p.critical).length;
  int get warningCount => problems.length - criticalCount;

  /// The worst of what the server said and the problems listed.
  HealthLevel get level =>
      problems.fold(serverStatus, (level, p) => level.worst(p.level));

  factory HealthOverview.fromJson(Map<String, dynamic> j) {
    final cameras = _mapOrNull(j['cameras']);
    final storage = _mapOrNull(j['storage']);
    final media = _mapOrNull(j['media_server']);
    final ai = _mapOrNull(j['ai']);
    final server = _mapOrNull(j['server']) ?? const {};
    return HealthOverview(
      serverStatus: HealthLevel.parse(j['status']),
      checkedAt: _time(j['checked_at']),
      problems: [
        for (final p in _maps(j['problems'])) HealthProblem.fromJson(p),
      ]..sort(compareProblems),
      cameras: cameras == null ? null : HealthCameras.fromJson(cameras),
      storage: storage == null ? null : HealthStorage.fromJson(storage),
      integrations: [
        for (final i in _maps(j['integrations'])) HealthIntegration.fromJson(i),
      ],
      accessSystems: [
        for (final a in _maps(j['access_systems']))
          HealthAccessSystem.fromJson(a),
      ],
      mediaServer: media == null ? null : HealthMediaServer.fromJson(media),
      certificateExpiresAt: _time(_mapOrNull(j['certificate'])?['expires_at']),
      lastBackupAt: _time(j['last_backup_at']),
      ai: ai == null
          ? null
          : AIStatus(
              runtime: _text(ai['runtime']),
              device: ai['device'] is String ? ai['device'] as String : 'cpu',
              accelerated: _bool(ai['accelerated']),
              engine: _text(ai['engine']),
              note: _text(ai['note']),
            ),
      version: _text(server['version']),
      startedAt: _time(server['started_at']),
    );
  }
}

/// The top bar's word for [o]: "All working", "1 warning", "2 warnings"
/// or "1 critical" (critical problems outrank warnings).
String healthBadgeText(HealthOverview o) {
  final critical = o.criticalCount, warnings = o.warningCount;
  if (critical > 0) return '$critical critical';
  if (warnings > 0) return warnings == 1 ? '1 warning' : '$warnings warnings';
  return switch (o.level) {
    HealthLevel.ok => 'All working',
    HealthLevel.warning => 'Warning',
    HealthLevel.critical => 'Critical',
  };
}

/// [o]'s problems counted: "1 critical problem and 2 warnings"; empty
/// when it lists none.
String healthProblemCount(HealthOverview o) {
  final critical = o.criticalCount, warnings = o.warningCount;
  return [
    if (critical > 0)
      critical == 1 ? '1 critical problem' : '$critical critical problems',
    if (warnings > 0) warnings == 1 ? '1 warning' : '$warnings warnings',
  ].join(' and ');
}

/// [o] in a sentence: "Everything is working.", "1 critical problem and
/// 2 warnings."
String healthSentence(HealthOverview o) {
  final count = healthProblemCount(o);
  if (count.isNotEmpty) return '$count.';
  return o.level == HealthLevel.ok
      ? 'Everything is working.'
      : 'The server reports a problem.';
}
