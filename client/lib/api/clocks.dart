/// Camera clocks: how the server keeps cameras on its own time, and how
/// far each camera's clock was out when last checked.
library;

/// How the server keeps cameras' clocks.
class TimeSyncSettings {
  const TimeSyncSettings({
    this.mode = 'auto',
    this.intervalMinutes = 60,
    this.maxDriftSeconds = 2,
    this.setTimeZone = true,
  });

  /// auto (cameras take time from the server's NTP service where they
  /// can, else the server sets it), direct (always set by the server) or
  /// off (only measured).
  final String mode;
  final int intervalMinutes;
  final int maxDriftSeconds;

  /// Cameras get the server's time zone too.
  final bool setTimeZone;

  factory TimeSyncSettings.fromJson(Map<String, dynamic> j) => TimeSyncSettings(
    mode: j['mode'] as String? ?? 'auto',
    intervalMinutes: j['interval_minutes'] as int? ?? 60,
    maxDriftSeconds: j['max_drift_seconds'] as int? ?? 2,
    setTimeZone: j['set_time_zone'] as bool? ?? true,
  );

  Map<String, dynamic> toJson() => {
    'mode': mode,
    'interval_minutes': intervalMinutes,
    'max_drift_seconds': maxDriftSeconds,
    'set_time_zone': setTimeZone,
  };

  TimeSyncSettings copyWith({
    String? mode,
    int? intervalMinutes,
    int? maxDriftSeconds,
    bool? setTimeZone,
  }) => TimeSyncSettings(
    mode: mode ?? this.mode,
    intervalMinutes: intervalMinutes ?? this.intervalMinutes,
    maxDriftSeconds: maxDriftSeconds ?? this.maxDriftSeconds,
    setTimeZone: setTimeZone ?? this.setTimeZone,
  );
}

/// One camera's clock as the server last saw it.
class CameraClock {
  const CameraClock({
    required this.cameraId,
    required this.name,
    this.sync = true,
    this.offsetMs,
    this.checkedAt,
    this.setAt,
    this.method = '',
    this.error = '',
  });

  final int cameraId;
  final String name;

  /// False when the server leaves this camera's clock alone.
  final bool sync;

  /// Camera minus server, in milliseconds; null when not read.
  final int? offsetMs;
  final DateTime? checkedAt, setAt;

  /// ntp, direct, or '' when the server does not keep it.
  final String method;
  final String error;

  static DateTime? _time(Object? v) {
    if (v is! String) return null;
    final t = DateTime.tryParse(v);
    if (t == null || t.year < 2000) return null;
    return t.toLocal();
  }

  factory CameraClock.fromJson(Map<String, dynamic> j) => CameraClock(
    cameraId: j['camera_id'] as int,
    name: j['name'] as String? ?? '',
    sync: j['sync'] as bool? ?? true,
    offsetMs: j['offset_ms'] as int?,
    checkedAt: _time(j['checked_at']),
    setAt: _time(j['set_at']),
    method: j['method'] as String? ?? '',
    error: j['error'] as String? ?? '',
  );
}

/// Whether cameras can take their time from the server computer.
class NtpStatus {
  const NtpStatus({
    this.serving = false,
    this.by = '',
    this.port = 0,
    this.error = '',
  });

  final bool serving;

  /// amaxvms (the server's own service), system (another service on the
  /// computer) or ''.
  final String by;
  final int port;
  final String error;

  factory NtpStatus.fromJson(Map<String, dynamic> j) => NtpStatus(
    serving: j['serving'] as bool? ?? false,
    by: j['by'] as String? ?? '',
    port: j['port'] as int? ?? 0,
    error: j['error'] as String? ?? '',
  );
}

/// The camera clocks page: settings, the server's own clock and every
/// camera.
class ClockOverview {
  const ClockOverview({
    required this.settings,
    required this.serverTime,
    required this.zone,
    required this.ntp,
    required this.cameras,
  });

  final TimeSyncSettings settings;
  final DateTime serverTime;

  /// The server's time zone name, such as Europe/London.
  final String zone;
  final NtpStatus ntp;
  final List<CameraClock> cameras;

  factory ClockOverview.fromJson(Map<String, dynamic> j) {
    final server = j['server'] as Map<String, dynamic>? ?? const {};
    return ClockOverview(
      settings: TimeSyncSettings.fromJson(
        j['settings'] as Map<String, dynamic>? ?? const {},
      ),
      serverTime:
          DateTime.tryParse(server['time'] as String? ?? '')?.toLocal() ??
          DateTime.now(),
      zone: server['zone'] as String? ?? '',
      ntp: NtpStatus.fromJson(
        server['ntp'] as Map<String, dynamic>? ?? const {},
      ),
      cameras: [
        for (final c in j['cameras'] as List? ?? const [])
          CameraClock.fromJson(c as Map<String, dynamic>),
      ],
    );
  }
}

/// Camera clocks (admins).
abstract interface class ClockSource {
  Future<ClockOverview> clocks();
  Future<ClockOverview> setTimeSync(TimeSyncSettings settings);

  /// Checks and corrects every camera now.
  Future<ClockOverview> syncClocks();

  /// Turns keeping one camera's clock on or off.
  Future<CameraClock> setCameraClockSync(int cameraId, bool sync);

  /// Checks and corrects one camera now.
  Future<CameraClock> syncCameraClock(int cameraId);
}
