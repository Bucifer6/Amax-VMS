/// Data the server sends, parsed from its JSON.
library;

import 'dart:math' show max;
import 'dart:ui' show Offset, Rect;

import 'disks.dart' show RecordingDisk;
import 'event_prefs.dart' show eventPriority;

class User {
  const User({
    required this.id,
    required this.username,
    required this.role,
    this.twoFactor = false,
  });

  final int id;
  final String username;

  /// viewer, operator or admin.
  final String role;

  /// Signing in needs a code from an authenticator app too.
  final bool twoFactor;

  bool get isAdmin => role == 'admin';

  /// Operators and admins can acknowledge alarms.
  bool get canAcknowledge => role == 'operator' || isAdmin;

  factory User.fromJson(Map<String, dynamic> j) => User(
    id: (j['id'] as num?)?.toInt() ?? 0,
    username: j['username'] as String? ?? '',
    role: j['role'] as String? ?? 'viewer',
    twoFactor: j['two_factor'] as bool? ?? false,
  );

  User copyWith({bool? twoFactor}) => User(
    id: id,
    username: username,
    role: role,
    twoFactor: twoFactor ?? this.twoFactor,
  );
}

class VideoStream {
  const VideoStream({
    required this.name,
    required this.encoding,
    required this.width,
    required this.height,
    required this.frameRate,
  });

  final String name;
  final String encoding;
  final int width;
  final int height;
  final double frameRate;

  String get summary =>
      '$encoding ${width}x$height${frameRate > 0 ? ' @ ${frameRate.toStringAsFixed(0)} fps' : ''}';

  factory VideoStream.fromJson(Map<String, dynamic> j) => VideoStream(
    name: j['name'] as String? ?? '',
    encoding: j['encoding'] as String? ?? '',
    width: (j['width'] as num?)?.toInt() ?? 0,
    height: (j['height'] as num?)?.toInt() ?? 0,
    frameRate: (j['frame_rate'] as num?)?.toDouble() ?? 0,
  );
}

class Camera {
  const Camera({
    required this.id,
    required this.name,
    required this.manufacturer,
    required this.model,
    required this.streams,
    this.group = '',
    this.location = '',
    this.recordingOff = false,
    this.mainStreamOnly = false,
    this.recordMode = '',
    this.preEventSeconds = 0,
    this.postEventSeconds = 0,
    this.retentionDays = 0,
    this.keepAllDays = 0,
    this.recordSchedule,
    this.analytics,
    this.deviceUrl = '',
    this.username = '',
    this.firmware = '',
    this.serial = '',
    this.recordTemplate = '',
    this.privacy,
    this.controlEncryption = '',
    this.videoEncryption = '',
    this.plainVideo = false,
    this.site = '',
    this.turn = 0,
    this.serverTurns = true,
  });

  /// The server the camera is on, by the name the user gave it, when the
  /// app is signed in to several; empty with one server.
  final String site;

  /// How far the apps turn the camera's picture, clockwise: 0, 90, 180 or
  /// 270, for a camera that can't turn it itself. Recordings and exported
  /// clips stay as the camera sends them.
  final int turn;

  /// False when the camera's server can't turn pictures in the apps: one
  /// from 0.19.1 or before, which sends no `turn` with its cameras.
  final bool serverTurns;

  /// [j] as a turn the apps can show: 0, 90, 180 or 270, else 0.
  static int turnOf(Object? j) {
    final t = j is num && j == j.roundToDouble() ? j.toInt() : 0;
    return const {0, 90, 180, 270}.contains(t) ? t : 0;
  }

  /// The same camera under another [id] and [site], as the app shows
  /// cameras from several servers side by side.
  Camera onSite(int id, String site) => Camera(
    id: id,
    site: site,
    name: name,
    manufacturer: manufacturer,
    model: model,
    streams: streams,
    group: group,
    location: location,
    recordingOff: recordingOff,
    mainStreamOnly: mainStreamOnly,
    recordMode: recordMode,
    preEventSeconds: preEventSeconds,
    postEventSeconds: postEventSeconds,
    retentionDays: retentionDays,
    keepAllDays: keepAllDays,
    recordSchedule: recordSchedule,
    analytics: analytics,
    deviceUrl: deviceUrl,
    username: username,
    firmware: firmware,
    serial: serial,
    recordTemplate: recordTemplate,
    privacy: privacy,
    controlEncryption: controlEncryption,
    videoEncryption: videoEncryption,
    plainVideo: plainVideo,
    turn: turn,
    serverTurns: serverTurns,
  );

  /// How the server controls the camera: "https", "http", or "" when the
  /// server is too old to say.
  final String controlEncryption;

  /// How video comes from the camera: "rtsps" (encrypted), "rtsp",
  /// "mixed" (some streams each way) or "".
  final String videoEncryption;

  /// True when an admin chose plain RTSP video for this camera.
  final bool plainVideo;

  /// Areas hidden from operators; null when none.
  final Privacy? privacy;

  /// The recording schedule (template) it records by; empty uses
  /// [recordSchedule].
  final String recordTemplate;

  final int id;
  final String name;
  final String manufacturer;
  final String model;
  final List<VideoStream> streams;

  /// The camera's ONVIF device service address.
  final String deviceUrl;

  /// The account the server signs in to the camera with.
  final String username;
  final String firmware;
  final String serial;

  /// Where the camera sits in the camera list, as "Site/Area"; empty for
  /// none.
  final String group;

  /// Where the camera is, in the installer's words; empty for not given.
  final String location;

  /// True when the camera does not record; live video still works.
  final bool recordingOff;

  /// True when only the main (full resolution) stream is recorded, to
  /// save disk; the low stream is still used for small live tiles.
  final bool mainStreamOnly;

  /// What video it keeps: "" all of it, "motion" the minutes around
  /// motion and detections, "detections" only around detections and
  /// alarms. See [RecordMode].
  final String recordMode;

  /// Video kept before and after each event when recording on motion;
  /// 0 uses the server's default (10 and 30 seconds).
  final int preEventSeconds;
  final int postEventSeconds;

  /// How many days its recordings are kept; 0 uses the server's default.
  final int retentionDays;

  /// When more than 0, all video is kept this many days; after that only
  /// the recording around events and bookmarks.
  final int keepAllDays;

  /// When set, the camera records only in this weekly window.
  final RuleSchedule? recordSchedule;

  /// The server's own analytics for this camera; null when off.
  final Analytics? analytics;

  factory Camera.fromJson(Map<String, dynamic> j) => Camera(
    id: (j['id'] as num).toInt(),
    name: j['name'] as String? ?? '',
    manufacturer: j['manufacturer'] as String? ?? '',
    model: j['model'] as String? ?? '',
    deviceUrl: j['device_url'] as String? ?? '',
    username: j['username'] as String? ?? '',
    firmware: j['firmware'] as String? ?? '',
    serial: j['serial'] as String? ?? '',
    recordTemplate: j['record_template'] as String? ?? '',
    controlEncryption: (j['encryption'] as Map?)?['control'] as String? ?? '',
    videoEncryption: (j['encryption'] as Map?)?['video'] as String? ?? '',
    plainVideo: j['plain_video'] as bool? ?? false,
    turn: turnOf(j['turn']),
    serverTurns: j.containsKey('turn'),
    privacy: j['privacy'] is Map
        ? Privacy.fromJson((j['privacy'] as Map).cast<String, dynamic>())
        : null,
    group: j['group'] as String? ?? '',
    location: j['location'] as String? ?? '',
    recordingOff: j['recording_off'] as bool? ?? false,
    mainStreamOnly: j['record_streams'] == 'hi',
    recordMode: j['record_mode'] as String? ?? '',
    preEventSeconds: (j['pre_event_seconds'] as num?)?.toInt() ?? 0,
    postEventSeconds: (j['post_event_seconds'] as num?)?.toInt() ?? 0,
    retentionDays: (j['retention_days'] as num?)?.toInt() ?? 0,
    keepAllDays: (j['keep_all_days'] as num?)?.toInt() ?? 0,
    recordSchedule: j['record_schedule'] is Map
        ? RuleSchedule.fromJson(
            (j['record_schedule'] as Map).cast<String, dynamic>(),
          )
        : null,
    analytics: j['analytics'] is Map
        ? Analytics.fromJson((j['analytics'] as Map).cast<String, dynamic>())
        : null,
    streams: [
      for (final s in (j['streams'] as List? ?? const []))
        VideoStream.fromJson(s as Map<String, dynamic>),
    ],
  );
}

/// A camera's privacy zones: areas hidden from operators.
class Privacy {
  const Privacy({
    this.zones = const [],
    this.onCamera = false,
    this.error = '',
  });

  final List<Zone> zones;

  /// True when the camera hides them itself, in recordings and exports
  /// too; otherwise the app covers them in live view and playback only.
  final bool onCamera;

  /// Why the camera could not hide them.
  final String error;

  factory Privacy.fromJson(Map<String, dynamic> j) => Privacy(
    zones: [
      for (final z in (j['zones'] as List? ?? const []))
        Zone.fromJson((z as Map).cast<String, dynamic>()),
    ],
    onCamera: j['on_camera'] as bool? ?? false,
    error: j['error'] as String? ?? '',
  );
}

/// An area of the picture: corners from 0,0 (top left) to 1,1.
class Zone {
  const Zone({required this.name, required this.points});

  final String name;
  final List<Offset> points;

  factory Zone.fromJson(Map<String, dynamic> j) => Zone(
    name: j['name'] as String? ?? '',
    points: [
      for (final p in (j['points'] as List? ?? const []))
        Offset(((p as List)[0] as num).toDouble(), (p[1] as num).toDouble()),
    ],
  );

  Map<String, dynamic> toJson() => {
    'name': name,
    'points': [
      for (final p in points) [p.dx, p.dy],
    ],
  };
}

/// The server's own analytics for a camera.
/// What video a camera keeps while it records.
abstract final class RecordMode {
  static const continuous = '';
  static const motion = 'motion';
  static const detections = 'detections';

  /// The default buffers, as the server applies them.
  static const defaultPre = 10;
  static const defaultPost = 30;

  static String label(String mode) => switch (mode) {
    motion => 'On motion',
    detections => 'On detections',
    _ => 'All the time',
  };
}

class Analytics {
  const Analytics({
    this.motion = false,
    this.sensitivity = 5,
    this.zones = const [],
    this.objects = false,
    this.targets = const [],
    this.rules = const [],
    this.motionSeconds = 0,
    this.detectSensitivity = 0,
    this.tuning = false,
    this.threshold = 0,
    this.ignoreZones = const [],
  });

  /// How much of the zones must change at once for motion, 1 (a small
  /// part) to 10 (a large part), apart from how much each spot must
  /// change ([sensitivity]); 0 follows [sensitivity] (see
  /// [effectiveThreshold]).
  final int threshold;

  /// Areas to ignore, even inside a zone: nothing in them is motion, and
  /// a person or vehicle standing in one raises no event.
  final List<Zone> ignoreZones;

  /// The threshold in use: [threshold], or with 0 the one that follows
  /// [sensitivity], 11 minus it.
  int get effectiveThreshold => followedThreshold(threshold, sensitivity);

  /// How long movement must last before it is a motion event, 1 to 10
  /// seconds; 0 is the server's default of 2 pictures in a row (2 s at
  /// its usual pace).
  final int motionSeconds;

  /// How sure detection must be, 1 (only clear people and vehicles) to
  /// 10 (more finds, and more false ones); 0 is the default, as 5.
  final int detectSensitivity;

  /// True when the server sent [motionSeconds] and [detectSensitivity],
  /// so it knows them: servers up to 0.20.0 don't.
  final bool tuning;

  /// What object detection looks for: "person", "vehicle", a kind of
  /// vehicle ("car", "truck", "bus", "motorcycle", "bicycle"), "site"
  /// (what the site's own model finds) or a site class name. Empty means
  /// people, vehicles and site classes.
  final List<String> targets;

  /// Enhanced analytics rules: line crossing, intrusion and so on.
  final List<AnalyticsRule> rules;

  final bool motion;

  /// 1 (only large, clear movement) to 10 (small changes).
  final int sensitivity;

  /// Where to look; empty means the whole picture.
  final List<Zone> zones;

  /// Looks for people and vehicles, when the server can.
  final bool objects;

  bool get on => motion || objects;

  factory Analytics.fromJson(Map<String, dynamic> j) => Analytics(
    motion: j['motion'] as bool? ?? false,
    sensitivity: (j['sensitivity'] as num?)?.toInt() ?? 5,
    motionSeconds: (j['motion_seconds'] as num?)?.toInt() ?? 0,
    detectSensitivity: (j['detect_sensitivity'] as num?)?.toInt() ?? 0,
    tuning: j.containsKey('detect_sensitivity'),
    threshold: (j['threshold'] as num?)?.toInt() ?? 0,
    ignoreZones: [
      for (final z in (j['ignore_zones'] as List? ?? const []))
        Zone.fromJson((z as Map).cast<String, dynamic>()),
    ],
    objects: j['objects'] as bool? ?? false,
    zones: [
      for (final z in (j['zones'] as List? ?? const []))
        Zone.fromJson(z as Map<String, dynamic>),
    ],
    targets: [for (final t in (j['targets'] as List? ?? const [])) '$t'],
    rules: [
      for (final r in (j['rules'] as List? ?? const []))
        AnalyticsRule.fromJson((r as Map).cast<String, dynamic>()),
    ],
  );

  Map<String, dynamic> toJson() => {
    'motion': motion,
    'sensitivity': sensitivity,
    'motion_seconds': motionSeconds,
    'detect_sensitivity': detectSensitivity,
    'threshold': threshold,
    'objects': objects,
    'zones': [for (final z in zones) z.toJson()],
    'ignore_zones': [for (final z in ignoreZones) z.toJson()],
    'targets': targets,
    'rules': [for (final r in rules) r.toJson()],
  };
}

/// The motion threshold in use for [threshold] (0 follows [sensitivity],
/// as 11 minus it) and [sensitivity] (1 to 10; anything else is 5).
int followedThreshold(int threshold, int sensitivity) {
  if (threshold >= 1 && threshold <= 10) return threshold;
  final s = sensitivity >= 1 && sensitivity <= 10 ? sensitivity : 5;
  return 11 - s;
}

/// How much of a camera's watched picture changed in its latest picture,
/// against how much must change for motion: from a motion preview with
/// draft settings.
class MotionLevel {
  const MotionLevel({
    this.level = 0,
    this.need = 0,
    this.active = false,
    this.box = Rect.zero,
    this.running = false,
    this.pictures = 0,
    this.until,
    this.error,
  });

  /// The share of the watched picture that changed, 0 to 1, and the
  /// share that must.
  final double level, need;

  /// Whether the settings would call it motion now.
  final bool active;

  /// Where it changed, as fractions of the picture; empty when nowhere.
  final Rect box;

  /// False once the preview has stopped (after 2 minutes, or stopped).
  final bool running;

  /// How many pictures the preview has looked at.
  final int pictures;

  /// When the preview stops.
  final DateTime? until;

  /// Why the camera's pictures can't be had, while they can't.
  final String? error;

  /// True while the level reaches the need.
  bool get moving => need > 0 && level >= need;

  factory MotionLevel.fromJson(Map<String, dynamic> j) {
    final b = [
      for (final v in (j['box'] as List? ?? const [])) (v as num).toDouble(),
    ];
    final until = j['until'];
    final error = j['error'];
    return MotionLevel(
      level: (j['level'] as num?)?.toDouble() ?? 0,
      need: (j['need'] as num?)?.toDouble() ?? 0,
      active: j['active'] as bool? ?? false,
      box: b.length == 4 ? Rect.fromLTRB(b[0], b[1], b[2], b[3]) : Rect.zero,
      running: j['running'] as bool? ?? false,
      pictures: (j['pictures'] as num?)?.toInt() ?? 0,
      until: until is String ? DateTime.tryParse(until)?.toLocal() : null,
      error: error is String && error.isNotEmpty ? error : null,
    );
  }
}

/// Detection targets the server knows, with how the app names them.
const analyticsTargets = <String, String>{
  'person': 'People',
  'vehicle': 'Any vehicle',
  'car': 'Cars',
  'truck': 'Lorries and vans',
  'bus': 'Buses',
  'motorcycle': 'Motorbikes',
  'bicycle': 'Bicycles',
  'site': 'Site-trained objects',
};

/// Describes detection targets in words: "People and cars".
String targetsText(List<String> targets) {
  if (targets.isEmpty) return 'People and vehicles';
  final names = [for (final t in targets) analyticsTargets[t] ?? t];
  if (names.length == 1) return names.single;
  return '${names.sublist(0, names.length - 1).join(', ')} and '
      '${names.last.toLowerCase()}';
}

/// One enhanced analytics rule on a camera.
class AnalyticsRule {
  const AnalyticsRule({
    required this.type,
    this.name = '',
    this.targets = const [],
    this.line = const [Offset(0.2, 0.6), Offset(0.8, 0.6)],
    this.direction = 'both',
    this.area = const [],
    this.seconds = 0,
    this.count = 0,
    this.colour = '',
    this.off = false,
    this.timeoutSeconds = 0,
    this.sensitivity = 0,
  });

  /// One of [types]' keys; also the kind of the alarms it raises.
  final String type;
  final String name;

  /// What it applies to; empty uses the camera's targets.
  final List<String> targets;

  /// For line crossing: the line, from A to B.
  final List<Offset> line;

  /// For line crossing: "both", "forward" (the way the arrow points) or
  /// "back".
  final String direction;

  /// The area watched; empty means the whole picture.
  final List<Offset> area;

  /// Loitering: seconds before it counts (0: 30). Left object: seconds a
  /// bag stays alone (0: 60). Objects in area: seconds each must be in
  /// the area (0: at once).
  final int seconds;

  /// Crowd: how many at once (0: 5). Objects in area: how many must be
  /// in the area (0: 1).
  final int count;

  /// Only objects of this colour; empty for any.
  final String colour;

  /// True when the rule is switched off: kept, but raises nothing.
  final bool off;

  /// Ends the event this many seconds after it starts (10 to 86,400);
  /// 0 when what it watches for stops. A line crossing ignores it.
  final int timeoutSeconds;

  /// The rule's own detection sensitivity, 1 to 10; 0 uses the camera's.
  final int sensitivity;

  static const types = <String, String>{
    'line_crossing': 'Line crossing',
    'intrusion': 'Objects in area',
    'loitering': 'Loitering',
    'crowd': 'Crowd',
    'left_object': 'Object left behind',
  };

  static const colours = [
    'black',
    'white',
    'grey',
    'red',
    'orange',
    'yellow',
    'green',
    'blue',
    'purple',
    'pink',
    'brown',
  ];

  int get wait => seconds > 0
      ? seconds
      : type == 'loitering'
      ? 30
      : 60;

  int get crowd => count > 0 ? count : 5;

  /// Objects in area: how many must be in the area.
  int get objects => count > 0 ? count : 1;

  String get typeLabel => types[type] ?? type;

  /// The activity as the rule editor names it, with ACC's name for
  /// objects in area.
  String get activity =>
      type == 'intrusion' ? 'Objects in area (area intrusion)' : typeLabel;

  /// Whether the rule raises an event that lasts, so it can end after a
  /// timeout. A line crossing raises a moment.
  bool get lasts => type != 'line_crossing';

  /// What the rule ends on, or starts again after its timeout on, once it
  /// has stopped for a few looks: "fewer than 5 are in the area", "the
  /// area is clear" or "the bag or case is gone".
  String get stopsWhen {
    if (type == 'left_object') return 'the bag or case is gone';
    final need = switch (type) {
      'crowd' => crowd,
      'intrusion' => objects,
      _ => 1,
    };
    if (need <= 1) return 'the area is clear';
    return 'fewer than $need are ${area.length >= 3 ? 'in the area' : 'in view'}';
  }

  /// One line saying what the rule does.
  String describe(List<String> cameraTargets) {
    final who = targetsText(targets.isEmpty ? cameraTargets : targets);
    // After a number, in the middle of the line: "2 or more people".
    final many = who.toLowerCase().replaceAll('any vehicle', 'vehicles');
    final col = colour.isEmpty ? '' : ' ($colour)';
    final where = area.length >= 3 ? 'the area' : 'view';
    return switch (type) {
      'line_crossing' =>
        '$who$col crossing the line'
            '${direction == 'both'
                ? ''
                : direction == 'forward'
                ? ' the way of the arrow'
                : ' against the arrow'}',
      'intrusion' when objects > 1 || seconds > 0 =>
        '$objects or more $many$col in $where'
            '${seconds > 0 ? ' for ${shortSecondsText(seconds)}' : ''}',
      'intrusion' => '$who$col entering $where',
      'loitering' => '$who$col staying in $where over ${wait}s',
      'crowd' => '$crowd or more $many$col in $where at once',
      'left_object' => 'A bag or case left alone in $where over ${wait}s',
      _ => type,
    };
  }

  /// The rule's settings in a short line for the rule list, parts
  /// joined by " · ": "People · Objects in area · 2 s · 1 or more · ends
  /// after 2 min". With [settings] false (a server too old for them), it
  /// leaves out what such a server ignores.
  String detail(List<String> cameraTargets, {bool settings = true}) {
    final parts = <String>[
      (type == 'left_object'
              ? 'Bag or case'
              : targetsText(targets.isEmpty ? cameraTargets : targets)) +
          (colour.isEmpty ? '' : ' in $colour'),
      typeLabel,
      ...switch (type) {
        'line_crossing' => [
          switch (direction) {
            'forward' => 'way of the arrow',
            'back' => 'against the arrow',
            _ => 'either way',
          },
        ],
        'intrusion' when settings => [
          seconds > 0 ? shortSecondsText(seconds) : 'at once',
          '$objects or more',
        ],
        'loitering' || 'left_object' => [shortSecondsText(wait)],
        'crowd' => ['$crowd or more'],
        _ => const <String>[],
      },
      if (settings && sensitivity > 0) 'sensitivity $sensitivity',
      if (settings && lasts && timeoutSeconds > 0)
        'ends after ${shortSecondsText(timeoutSeconds)}',
    ];
    return parts.join(' · ');
  }

  /// What the rule does, in a sentence: "Raises “Gate” when 1 or more
  /// people are in the area for 2 s. Ends after 2 minutes." With
  /// [settings] false (a server too old for them), it leaves out the
  /// number of objects, the time in the area and the timeout.
  String summary(List<String> cameraTargets, {bool settings = true}) {
    if (settings && off) {
      return 'Off. “$name” raises nothing until you switch it on.';
    }
    // "any vehicle" reads as "vehicles", so each sentence can say "are".
    final who = targetsText(targets.isEmpty ? cameraTargets : targets)
        .toLowerCase()
        .replaceAll('any vehicle', 'vehicles');
    final col = colour.isEmpty ? '' : ' in $colour';
    final area = this.area.length >= 3;
    final where = area ? 'in the area' : 'in view';
    final what = switch (type) {
      'line_crossing' =>
        '$who$col cross the line'
            '${direction == 'both'
                ? ''
                : direction == 'forward'
                ? ' the way of the arrow'
                : ' against the arrow'}',
      'intrusion' when settings =>
        '$objects or more $who$col are $where'
            '${seconds > 0 ? ' for ${shortSecondsText(seconds)}' : ''}',
      'intrusion' => '$who$col enter ${area ? 'the area' : 'view'}',
      'loitering' => '$who$col stay $where for ${shortSecondsText(wait)}',
      'crowd' => '$crowd or more $who$col are $where at once',
      'left_object' =>
        'a bag or case is left alone $where for ${shortSecondsText(wait)}',
      _ => type,
    };
    final ends = !settings || !lasts
        ? ''
        : timeoutSeconds > 0
        ? ' Ends after ${secondsText(timeoutSeconds)}.'
        : ' Ends when $stopsWhen.';
    return 'Raises “$name” when $what.$ends';
  }

  AnalyticsRule copyWith({
    String? name,
    List<String>? targets,
    List<Offset>? line,
    String? direction,
    List<Offset>? area,
    int? seconds,
    int? count,
    String? colour,
    bool? off,
    int? timeoutSeconds,
    int? sensitivity,
  }) => AnalyticsRule(
    type: type,
    name: name ?? this.name,
    targets: targets ?? this.targets,
    line: line ?? this.line,
    direction: direction ?? this.direction,
    area: area ?? this.area,
    seconds: seconds ?? this.seconds,
    count: count ?? this.count,
    colour: colour ?? this.colour,
    off: off ?? this.off,
    timeoutSeconds: timeoutSeconds ?? this.timeoutSeconds,
    sensitivity: sensitivity ?? this.sensitivity,
  );

  static List<Offset> _points(Object? v) => [
    for (final p in (v as List? ?? const []))
      Offset(((p as List)[0] as num).toDouble(), (p[1] as num).toDouble()),
  ];

  factory AnalyticsRule.fromJson(Map<String, dynamic> j) {
    final line = _points(j['line']);
    return AnalyticsRule(
      type: j['type'] as String? ?? '',
      name: j['name'] as String? ?? '',
      targets: [for (final t in (j['targets'] as List? ?? const [])) '$t'],
      line: line.length == 2 && line[0] != line[1]
          ? line
          : const [Offset(0.2, 0.6), Offset(0.8, 0.6)],
      direction: (j['direction'] as String?)?.isNotEmpty == true
          ? j['direction'] as String
          : 'both',
      area: _points(j['area']),
      seconds: (j['seconds'] as num?)?.toInt() ?? 0,
      count: (j['count'] as num?)?.toInt() ?? 0,
      colour: j['colour'] as String? ?? '',
      off: j['off'] as bool? ?? false,
      timeoutSeconds: (j['timeout_seconds'] as num?)?.toInt() ?? 0,
      sensitivity: (j['sensitivity'] as num?)?.toInt() ?? 0,
    );
  }

  Map<String, dynamic> toJson() => {
    'type': type,
    'name': name,
    'targets': targets,
    if (type == 'line_crossing') ...{
      'line': [
        for (final p in line) [p.dx, p.dy],
      ],
      'direction': direction,
    } else
      'area': [
        for (final p in area) [p.dx, p.dy],
      ],
    'seconds': seconds,
    'count': count,
    'colour': colour,
    'off': off,
    'timeout_seconds': timeoutSeconds,
    'sensitivity': sensitivity,
  };
}

/// "30 seconds", "2 minutes", "1 hour".
String secondsText(int s) {
  if (s < 60) return s == 1 ? '1 second' : '$s seconds';
  if (s % 3600 == 0) return s == 3600 ? '1 hour' : '${s ~/ 3600} hours';
  if (s % 60 == 0) return s == 60 ? '1 minute' : '${s ~/ 60} minutes';
  return '${s ~/ 60} min ${s % 60} s';
}

/// One kind and source of alarm, with the cameras it came from and how
/// many alarms there were, from `GET /api/v1/alarms/names`: such as the
/// person alarms a camera's own "Day activity" rule raised.
class AlarmName {
  const AlarmName({
    required this.kind,
    this.source = '',
    this.cameraIds = const [],
    this.count = 0,
    this.origin,
  });

  final String kind;

  /// Empty for alarms that name no source.
  final String source;

  /// The cameras the alarms came from; empty for alarms with no camera.
  final List<int> cameraIds;
  final int count;

  /// What raised the alarms, as the server says: "camera", "server",
  /// "rule", "manual", "point", "door" or "other". Null from a server
  /// that doesn't say.
  final String? origin;

  /// Whether the camera itself detected and sent these. The server says
  /// so; without its word, by [cameraKinds] and a source other than
  /// "server", which can't tell a tamper point linked to the camera.
  bool get fromCamera => switch (origin) {
    final o? => o == 'camera',
    null => cameraKinds.contains(kind) && source != 'server',
  };

  /// What the camera itself detects and sends: motion, tamper, inputs
  /// and its own analytics. The server's own analytics (source "server",
  /// or the name of one of its rules) and alarms from rules and doors are
  /// other kinds or sources; a tamper point linked to the camera only
  /// [origin] tells apart.
  static const cameraKinds = {
    'motion',
    'tamper',
    'input',
    'person',
    'vehicle',
    'object',
  };

  factory AlarmName.fromJson(Map<String, dynamic> j) => AlarmName(
    kind: j['kind'] as String? ?? '',
    source: j['source'] as String? ?? '',
    cameraIds: [
      for (final c in (j['camera_ids'] as List? ?? const []))
        (c as num).toInt(),
    ],
    count: (j['count'] as num?)?.toInt() ?? 0,
    origin: j['origin'] as String?,
  );
}

/// "2 s", "1 min", "1 h 30 min".
String shortSecondsText(int s) {
  if (s < 60) return '$s s';
  if (s % 3600 == 0) return '${s ~/ 3600} h';
  if (s < 3600) {
    return s % 60 == 0 ? '${s ~/ 60} min' : '${s ~/ 60} min ${s % 60} s';
  }
  return '${s ~/ 3600} h ${(s % 3600) ~/ 60} min';
}

/// The live state of one camera stream ("hi" is best quality, "lo" smallest).
class StreamStatus {
  const StreamStatus({
    required this.cameraId,
    required this.role,
    required this.online,
    required this.recording,
    required this.viewers,
    this.audio = '',
  });

  final int cameraId;
  final String role;
  final bool online;
  final bool recording;
  final int viewers;

  /// The stream's sound track, such as "G711"; empty without sound.
  final String audio;

  factory StreamStatus.fromJson(Map<String, dynamic> j) => StreamStatus(
    cameraId: (j['camera_id'] as num?)?.toInt() ?? 0,
    role: j['role'] as String? ?? '',
    online: j['online'] as bool? ?? false,
    recording: j['recording'] as bool? ?? false,
    viewers: (j['viewers'] as num?)?.toInt() ?? 0,
    audio: j['audio'] as String? ?? '',
  );
}

/// The server's stream status, or [available] false when it has no media server.
class ServerStatus {
  const ServerStatus({
    required this.available,
    required this.streams,
    this.stopped = const {},
    this.checkedAt,
  });

  /// Whether the server has a media server at all.
  final bool available;
  final List<StreamStatus> streams;

  /// The servers whose media server has stopped answering, by the id
  /// offset of their cameras (0 for a server on its own, and for the home
  /// server of a fleet): their cameras show no live video and don't
  /// record. Empty while every media server runs, and for servers before
  /// 0.19, which don't say.
  final Set<int> stopped;

  /// When the media server last answered; null if it never has since the
  /// server started, and for servers before 0.19.
  final DateTime? checkedAt;

  /// Whether every media server answers.
  bool get running => stopped.isEmpty;

  factory ServerStatus.fromJson(Map<String, dynamic> j) {
    final available = j['available'] as bool? ?? false;
    return ServerStatus(
      available: available,
      streams: [
        for (final s in (j['streams'] as List? ?? const []))
          StreamStatus.fromJson(s as Map<String, dynamic>),
      ],
      // From 0.19; older servers don't say, so it is taken as running.
      stopped: available && j['running'] == false ? const {0} : const {},
      checkedAt: DateTime.tryParse(j['checked_at'] as String? ?? '')?.toLocal(),
    );
  }
}

/// Something that happened on the server, such as a camera going offline.
class VmsEvent {
  const VmsEvent({
    required this.id,
    required this.type,
    required this.at,
    this.cameraId = 0,
    this.data = const {},
  });

  final String id;
  final String type;
  final DateTime at;
  final int cameraId;
  final Map<String, dynamic> data;

  factory VmsEvent.fromJson(Map<String, dynamic> j) => VmsEvent(
    id: j['id'] as String? ?? '',
    type: j['type'] as String? ?? '',
    at: DateTime.tryParse(j['at'] as String? ?? '') ?? DateTime.now(),
    cameraId: (j['camera_id'] as num?)?.toInt() ?? 0,
    data: (j['data'] as Map?)?.cast<String, dynamic>() ?? const {},
  );
}

/// One stream the media server offers, such as "cam1_lo".
class StreamPath {
  const StreamPath({
    required this.cameraId,
    required this.role,
    required this.path,
    required this.width,
    required this.height,
    required this.encoding,
  });

  final int cameraId;

  /// "hi" is the camera's best stream, "lo" its smallest.
  final String role;
  final String path;
  final int width;
  final int height;
  final String encoding;

  /// Whether WebRTC live video can play it on every client: H.264, or an
  /// unknown encoding (assumed H.264).
  bool get playsLive {
    final e = encoding.toUpperCase().replaceAll('.', '');
    return e.isEmpty || e == 'H264' || e == 'AVC';
  }

  factory StreamPath.fromJson(Map<String, dynamic> j) => StreamPath(
    cameraId: (j['camera_id'] as num?)?.toInt() ?? 0,
    role: j['role'] as String? ?? '',
    path: j['path'] as String? ?? '',
    width: (j['width'] as num?)?.toInt() ?? 0,
    height: (j['height'] as num?)?.toInt() ?? 0,
    encoding: j['encoding'] as String? ?? '',
  );
}

/// Where to watch video, from /api/v1/media.
class MediaInfo {
  const MediaInfo({
    required this.available,
    this.webrtcPort = 8889,
    this.playbackPort = 9996,
    this.rtspsPort = 8322,
    this.retentionDays = 0,
    this.streams = const [],
    this.objectDetection = false,
    this.iceServers = const [],
    this.timeZone = '',
    this.posixTz = '',
    this.analyticsIntervalMs = 0,
    bool? recordingsAvailable,
    bool? liveAvailable,
  }) : recordingsAvailable = recordingsAvailable ?? available,
       liveAvailable = liveAvailable ?? available;

  /// Whether the server has its media server (MediaMTX) installed, as
  /// older apps read it.
  final bool available;

  /// Whether recorded video can be played: the server serves it itself
  /// (from 0.21), with or without live video. Servers before then give
  /// [available].
  final bool recordingsAvailable;

  /// Whether live video runs now; [available] from servers before 0.21.
  final bool liveAvailable;

  /// The time between the pictures the server's analytics look at. 0
  /// from servers up to 0.20.0, which can't set how long movement must
  /// last or how sure detection must be.
  final int analyticsIntervalMs;

  /// The server's time zone, such as "Europe/London", and its POSIX TZ
  /// rule ("GMT0BST,M3.5.0/1,M10.5.0"), so recorded times read as the
  /// server's clock did. Empty from servers up to 0.19.1, and then the
  /// app reads them in this device's time.
  final String timeZone, posixTz;

  /// STUN servers, such as stun:relay.example.com:3478, that help live
  /// video go peer to peer from outside the site.
  final List<String> iceServers;

  /// Whether the server can look for people and vehicles itself.
  final bool objectDetection;
  final int webrtcPort;
  final int playbackPort;

  /// The media server's RTSPS port, which the desktop media player uses
  /// for live video where WebRTC can't show it. Zero through a relay,
  /// which does not carry it.
  final int rtspsPort;

  /// How many days of recordings the server keeps.
  final int retentionDays;
  final List<StreamPath> streams;

  /// The stream for a small tile: the camera's smallest, else its only one.
  StreamPath? tileStream(int cameraId) => _pick(cameraId, ['lo', 'hi']);

  /// The camera's best stream, which recordings and exports use.
  StreamPath? fullStream(int cameraId) => _pick(cameraId, ['hi', 'lo']);

  /// The best stream live video can play: "hi", unless it is H.265 or
  /// another codec WebRTC can't decode everywhere, then the server's "web"
  /// H.264 copy, then "lo". With [anyCodec] (the desktop media player,
  /// which decodes H.265 too) it is simply "hi".
  StreamPath? liveFull(int cameraId, {bool anyCodec = false}) {
    final hi = _pick(cameraId, ['hi']);
    if (hi != null && (anyCodec || hi.playsLive)) return hi;
    final alt = _pick(cameraId, ['web', 'lo']);
    if (alt != null && (anyCodec || alt.playsLive)) return alt;
    return hi ?? alt;
  }

  /// Adaptive Stream: the stream for live video [physicalWidth] device
  /// pixels wide. Like other VMSs, grid tiles play the camera's secondary
  /// ("lo") stream and only a large view plays the main one: "lo" up to
  /// twice its own width or 1000 pixels, whichever is more, so a 2x2 or
  /// larger grid on a full HD screen stays on "lo" and 1x1 or full size
  /// switches to [liveFull]. [anyCodec] as for [liveFull].
  StreamPath? liveFor(
    int cameraId,
    double physicalWidth, {
    bool anyCodec = false,
  }) {
    final lo = _pick(cameraId, ['lo']);
    final best = liveFull(cameraId, anyCodec: anyCodec);
    if (lo == null || best == null || best.role == 'lo') return best ?? lo;
    if (!anyCodec && !lo.playsLive) return best;
    final limit = lo.width <= 0 ? 1000.0 : max(lo.width * 2.0, 1000.0);
    if (physicalWidth <= limit) return lo;
    return best;
  }

  /// The same, with the media ports changed, as through a relay.
  MediaInfo withPorts({required int webrtcPort, required int playbackPort}) =>
      MediaInfo(
        available: available,
        webrtcPort: webrtcPort,
        playbackPort: playbackPort,
        rtspsPort: 0,
        retentionDays: retentionDays,
        streams: streams,
        objectDetection: objectDetection,
        iceServers: iceServers,
        timeZone: timeZone,
        posixTz: posixTz,
        analyticsIntervalMs: analyticsIntervalMs,
        recordingsAvailable: recordingsAvailable,
        liveAvailable: liveAvailable,
      );

  StreamPath? _pick(int cameraId, List<String> roles) {
    for (final r in roles) {
      for (final s in streams) {
        if (s.cameraId == cameraId && s.role == r) return s;
      }
    }
    return null;
  }

  factory MediaInfo.fromJson(Map<String, dynamic> j) => MediaInfo(
    available: j['available'] as bool? ?? false,
    recordingsAvailable: j['recordings_available'] as bool?,
    liveAvailable: j['live_available'] as bool?,
    webrtcPort: (j['webrtc_port'] as num?)?.toInt() ?? 8889,
    playbackPort: (j['playback_port'] as num?)?.toInt() ?? 9996,
    rtspsPort: (j['rtsps_port'] as num?)?.toInt() ?? 8322,
    retentionDays: (j['retention_days'] as num?)?.toInt() ?? 0,
    objectDetection: j['object_detection'] as bool? ?? false,
    timeZone: j['time_zone'] is String ? j['time_zone'] as String : '',
    posixTz: j['posix_tz'] is String ? j['posix_tz'] as String : '',
    analyticsIntervalMs: (j['analytics_interval_ms'] as num?)?.toInt() ?? 0,
    iceServers: [
      for (final u in (j['ice_servers'] as List? ?? const [])) u as String,
    ],
    streams: [
      for (final s in (j['streams'] as List? ?? const []))
        StreamPath.fromJson(s as Map<String, dynamic>),
    ],
  );
}

/// A stretch of continuous recording.
class RecordingSpan {
  const RecordingSpan(this.start, this.duration);

  final DateTime start;
  final Duration duration;

  DateTime get end => start.add(duration);

  bool contains(DateTime t) => !t.isBefore(start) && t.isBefore(end);

  factory RecordingSpan.fromJson(Map<String, dynamic> j) => RecordingSpan(
    DateTime.parse(j['start'] as String).toUtc(),
    Duration(
      microseconds:
          ((j['duration'] as num? ?? 0) * Duration.microsecondsPerSecond)
              .round(),
    ),
  );
}

/// An ONVIF device that answered the server's network scan.
class DiscoveredDevice {
  const DiscoveredDevice({
    required this.addresses,
    this.name = '',
    this.hardware = '',
    this.location = '',
    this.added,
    this.cameraId = 0,
  });

  /// ONVIF device service URLs, such as http://192.168.1.20/onvif/device_service.
  final List<String> addresses;
  final String name;
  final String hardware;
  final String location;

  /// Whether the server has the camera added already, by its address;
  /// null from servers up to 0.21, which don't say.
  final bool? added;

  /// The camera it is added as, when [added]; else 0.
  final int cameraId;

  /// The address to add it by: its first service URL.
  String get address => addresses.isEmpty ? '' : addresses.first;

  /// Just the host, for display.
  String get host {
    // A typed address such as 10.0.0.5 has no scheme, so no URL host.
    final h = Uri.tryParse(address)?.host ?? '';
    return h.isEmpty ? address : h;
  }

  String get label {
    final parts = [name, hardware].where((s) => s.isNotEmpty).toSet();
    return parts.isEmpty ? 'ONVIF device' : parts.join(' · ');
  }

  factory DiscoveredDevice.fromJson(Map<String, dynamic> j) => DiscoveredDevice(
    addresses: [
      for (final a in (j['xaddrs'] as List? ?? const [])) a as String,
    ],
    name: j['name'] as String? ?? '',
    hardware: j['hardware'] as String? ?? '',
    location: j['location'] as String? ?? '',
    added: j['added'] as bool?,
    cameraId: (j['camera_id'] as num?)?.toInt() ?? 0,
  );
}

/// A saved pan, tilt and zoom position of a camera.
class PtzPreset {
  const PtzPreset({required this.token, required this.name});

  final String token, name;

  factory PtzPreset.fromJson(Map<String, dynamic> j) => PtzPreset(
    token: j['token'] as String? ?? '',
    name: j['name'] as String? ?? '',
  );
}

/// A clip exported from the server, kept so a copy can be checked later.
class ExportRecord {
  const ExportRecord({
    required this.cameraName,
    required this.start,
    required this.end,
    required this.by,
    required this.at,
    this.stream = 'hi',
    this.bytes = 0,
    this.id = 0,
    this.cameraId = 0,
    this.sha256 = '',
  });

  final String cameraName, stream, by;
  final DateTime start, end, at;
  final int bytes;

  /// The export's id and camera, 0 when the server did not say.
  final int id, cameraId;

  /// The file's SHA-256 as 64 hex digits; empty when not sent.
  final String sha256;

  factory ExportRecord.fromJson(Map<String, dynamic> j) => ExportRecord(
    cameraName: j['camera_name'] as String? ?? '',
    start: DateTime.parse(j['start'] as String),
    end: DateTime.parse(j['end'] as String),
    by: j['by'] as String? ?? '',
    at: DateTime.parse(j['at'] as String),
    stream: j['stream'] as String? ?? 'hi',
    bytes: (j['bytes'] as num?)?.toInt() ?? 0,
    id: (j['id'] as num?)?.toInt() ?? 0,
    cameraId: (j['camera_id'] as num?)?.toInt() ?? 0,
    sha256: j['sha256'] as String? ?? '',
  );
}

/// A camera's digital output, which can switch a gate, a light or a siren.
class Relay {
  const Relay({required this.token, this.mode = '', this.idleState = ''});

  final String token;

  /// Bistable stays as set; Monostable goes back by itself.
  final String mode;

  /// open or closed: the contact when the output is off.
  final String idleState;

  factory Relay.fromJson(Map<String, dynamic> j) => Relay(
    token: j['token'] as String? ?? '',
    mode: j['mode'] as String? ?? '',
    idleState: j['idle_state'] as String? ?? '',
  );
}

/// Whether a camera can pan, tilt or zoom, and its presets.
/// What the server did with a click-to-point request.
class PtzPointResult {
  const PtzPointResult({this.exact = true, this.method = ''});

  /// False when the camera can't be aimed exactly and the server guessed
  /// its field of view: the move lands near the spot.
  final bool exact;
  final String method;

  factory PtzPointResult.fromJson(Map<String, dynamic> j) => PtzPointResult(
    exact: j['exact'] as bool? ?? true,
    method: j['method'] as String? ?? '',
  );
}

class PtzInfo {
  const PtzInfo({required this.supported, this.presets = const []});

  final bool supported;
  final List<PtzPreset> presets;

  factory PtzInfo.fromJson(Map<String, dynamic> j) => PtzInfo(
    supported: j['supported'] as bool? ?? false,
    presets: [
      for (final p in (j['presets'] as List? ?? const []))
        PtzPreset.fromJson((p as Map).cast<String, dynamic>()),
    ],
  );
}

/// A period when a camera reported motion, tampering or an active input.
class Alarm {
  const Alarm({
    required this.id,
    required this.cameraId,
    required this.kind,
    required this.started,
    this.source = '',
    this.ended,
    this.acked,
    this.ackedBy = '',
    this.claimed,
    this.claimedBy = '',
    this.ruleId = 0,
    this.notes = const [],
    this.plan = const [],
    this._priority = 0,
    this.resolved,
    this.resolvedBy = '',
    this.disposition = '',
    this.snoozedUntil,
    this.snoozedBy = '',
    this.escalated,
    this.escalations = 0,
    this.forwardedTo = '',
    this.history = const [],
    this.lifecycle = false,
    this.startedText = '',
    this.hasPicture = false,
    this.autoAcknowledged = false,
  });

  final int id;
  final int cameraId;

  /// Whether the server kept a picture of the camera's view from when it
  /// started (GET /api/v1/alarms/{id}/picture). Older servers keep none.
  final bool hasPicture;

  /// Whether the server acknowledged it as it started, as the alarm
  /// settings ask for its kind; [ackedBy] then says "Automatic".
  final bool autoAcknowledged;

  /// motion, tamper or input.
  final String kind;

  /// Which input or detector, when the camera has several.
  final String source;
  final DateTime started;

  /// [started] exactly as the server wrote it, so asking for the alarms
  /// before this one sends back the very same moment; empty for an alarm
  /// not read from a server.
  final String startedText;

  /// Null while the alarm is still active.
  final DateTime? ended;

  /// When someone acknowledged it, and who; null if nobody has yet.
  final DateTime? acked;
  final String ackedBy;

  /// Who is dealing with it, since when; empty if nobody has said so.
  final DateTime? claimed;
  final String claimedBy;

  /// The rule whose response plan applies, 0 for none.
  final int ruleId;

  /// Operators' notes, oldest first, and the response plan's steps. Only
  /// a single alarm read from the server carries them.
  final List<AlarmNote> notes;
  final List<String> plan;

  /// The priority the server gave it, 0 when it gave none.
  final int _priority;

  /// How urgent it is, 1 (low) to 4 (critical). The server sets it when
  /// the alarm starts; servers before 0.19 send none, so the kind's usual
  /// priority stands in.
  int get priority =>
      _priority > 0 ? (_priority > 4 ? 4 : _priority) : eventPriority(kind);

  /// When someone resolved it, who, and the outcome code they chose
  /// (empty for none).
  final DateTime? resolved;
  final String resolvedBy;
  final String disposition;

  /// While snoozed: when it comes back by itself, and who snoozed it.
  final DateTime? snoozedUntil;
  final String snoozedBy;

  /// When it last escalated for waiting too long, and how many times.
  final DateTime? escalated;
  final int escalations;

  /// Who it was forwarded to, while they still hold it.
  final String forwardedTo;

  /// Everything done to it, oldest first: taken, let go, acknowledged,
  /// resolved, snoozed, forwarded, escalated and notes. Only a single
  /// alarm read from a 0.19 or later server carries it.
  final List<AlarmNote> history;

  /// Whether its server can resolve, snooze and forward alarms (0.19 and
  /// later).
  final bool lifecycle;

  bool get active => ended == null;

  /// Motion and analytics detections are shown but need no
  /// acknowledgement; tampering and inputs do.
  bool get needsAck => !isActivityKind(kind) && acked == null;

  /// Snoozed now: set aside for a while, not yet acknowledged.
  bool get snoozed {
    final until = snoozedUntil;
    return until != null &&
        acked == null &&
        resolved == null &&
        until.isAfter(DateTime.now());
  }

  /// Waiting in the queue: it needs acknowledging and isn't snoozed.
  bool get waiting => needsAck && !snoozed;

  /// Where it is in its handling now, as the server judges it.
  AlarmState get state => resolved != null
      ? AlarmState.resolved
      : acked != null
      ? AlarmState.acknowledged
      : snoozed
      ? AlarmState.snoozed
      : claimedBy.isNotEmpty
      ? AlarmState.inHand
      : AlarmState.waiting;

  /// The same alarm under other ids, as the app shows alarms from
  /// several servers together.
  Alarm withIds(int id, int cameraId) => Alarm(
    id: id,
    cameraId: cameraId,
    kind: kind,
    source: source,
    started: started,
    startedText: startedText,
    ended: ended,
    acked: acked,
    ackedBy: ackedBy,
    claimed: claimed,
    claimedBy: claimedBy,
    ruleId: ruleId,
    notes: notes,
    plan: plan,
    priority: _priority,
    resolved: resolved,
    resolvedBy: resolvedBy,
    disposition: disposition,
    snoozedUntil: snoozedUntil,
    snoozedBy: snoozedBy,
    escalated: escalated,
    escalations: escalations,
    forwardedTo: forwardedTo,
    history: history,
    lifecycle: lifecycle,
    hasPicture: hasPicture,
    autoAcknowledged: autoAcknowledged,
  );

  Alarm copyWith({
    DateTime? ended,
    DateTime? acked,
    String? ackedBy,
    DateTime? Function()? claimed,
    String? claimedBy,
    int? ruleId,
    List<AlarmNote>? notes,
    List<String>? plan,
    int? priority,
    DateTime? resolved,
    String? resolvedBy,
    String? disposition,
    DateTime? Function()? snoozedUntil,
    String? snoozedBy,
    DateTime? escalated,
    int? escalations,
    String? forwardedTo,
    List<AlarmNote>? history,
    bool? lifecycle,
    bool? hasPicture,
    bool? autoAcknowledged,
  }) => Alarm(
    id: id,
    cameraId: cameraId,
    kind: kind,
    source: source,
    started: started,
    startedText: startedText,
    ended: ended ?? this.ended,
    acked: acked ?? this.acked,
    ackedBy: ackedBy ?? this.ackedBy,
    claimed: claimed != null ? claimed() : this.claimed,
    claimedBy: claimedBy ?? this.claimedBy,
    ruleId: ruleId ?? this.ruleId,
    notes: notes ?? this.notes,
    plan: plan ?? this.plan,
    priority: priority ?? _priority,
    resolved: resolved ?? this.resolved,
    resolvedBy: resolvedBy ?? this.resolvedBy,
    disposition: disposition ?? this.disposition,
    snoozedUntil: snoozedUntil != null ? snoozedUntil() : this.snoozedUntil,
    snoozedBy: snoozedBy ?? this.snoozedBy,
    escalated: escalated ?? this.escalated,
    escalations: escalations ?? this.escalations,
    forwardedTo: forwardedTo ?? this.forwardedTo,
    history: history ?? this.history,
    lifecycle: lifecycle ?? this.lifecycle,
    hasPicture: hasPicture ?? this.hasPicture,
    autoAcknowledged: autoAcknowledged ?? this.autoAcknowledged,
  );

  /// This alarm's live state with the notes, history and plan of [detail],
  /// the same alarm as last read on its own.
  Alarm withDetail(Alarm detail) => copyWith(
    ruleId: detail.ruleId,
    notes: detail.notes,
    plan: detail.plan,
    history: detail.history,
    lifecycle: lifecycle || detail.lifecycle,
  );

  static DateTime? _time(Object? v) =>
      v is String ? DateTime.tryParse(v)?.toLocal() : null;

  static String _text(Object? v) => v is String ? v : '';

  static int _int(Object? v) => v is num ? v.toInt() : 0;

  static List<AlarmNote> _entries(Object? v) => [
    if (v is List)
      for (final n in v)
        if (n is Map) AlarmNote.fromJson(n.cast<String, dynamic>()),
  ];

  factory Alarm.fromJson(Map<String, dynamic> j) => Alarm(
    id: (j['id'] as num?)?.toInt() ?? 0,
    cameraId: (j['camera_id'] as num?)?.toInt() ?? 0,
    kind: j['kind'] as String? ?? '',
    source: j['source'] as String? ?? '',
    started: _time(j['started_at']) ?? DateTime.now(),
    startedText: _time(j['started_at']) == null
        ? ''
        : j['started_at'] as String,
    ended: _time(j['ended_at']),
    acked: _time(j['acked_at']),
    ackedBy: j['acked_by'] as String? ?? '',
    claimed: _time(j['claimed_at']),
    claimedBy: j['claimed_by'] as String? ?? '',
    ruleId: (j['rule_id'] as num?)?.toInt() ?? 0,
    notes: _entries(j['notes']),
    plan: [
      for (final p in j['plan'] as List? ?? const [])
        if (p is String) p,
    ],
    priority: _int(j['priority']),
    resolved: _time(j['resolved_at']),
    resolvedBy: _text(j['resolved_by']),
    disposition: _text(j['disposition']),
    snoozedUntil: _time(j['snoozed_until']),
    snoozedBy: _text(j['snoozed_by']),
    escalated: _time(j['escalated_at']),
    escalations: _int(j['escalations']),
    forwardedTo: _text(j['forwarded_to']),
    history: _entries(j['history']),
    // Servers from 0.19 always send both; older ones neither.
    lifecycle: j['state'] is String || j['priority'] is num,
    // Older servers send neither: no picture, acknowledged by a person.
    hasPicture: j['has_picture'] == true,
    autoAcknowledged: j['auto_acknowledged'] == true,
  );
}

/// Alarm history's order, newest first: by start, then by id, as the
/// server lists it, so alarms that start together keep one order.
int newestFirst(Alarm a, Alarm b) {
  final t = b.started.compareTo(a.started);
  return t != 0 ? t : b.id.compareTo(a.id);
}

/// Where a page of alarm history stops, in the newest-first order
/// ([newestFirst]): the next page holds the alarms after it in that
/// order, which are older.
class AlarmCursor {
  /// Before [started]: the alarms that started earlier, and with [id],
  /// also those that started at that very moment with a lower id.
  const AlarmCursor(this.started, {this.text = '', this.id = 0});

  /// Just past [a]: the alarms older than it, including those that
  /// started at the same moment with a lower id.
  AlarmCursor.after(Alarm a) : this(a.started, text: a.startedText, id: a.id);

  final DateTime started;

  /// [started] as the server wrote it; empty when not known.
  final String text;

  /// The alarm's id, sent as before_id; 0 for none. Servers before
  /// before_id ignore it and list only the alarms started earlier.
  final int id;

  /// [started] as sent to the server: as the server wrote it when known,
  /// so no precision is lost on the way back.
  String get wire => text.isNotEmpty ? text : started.toUtc().toIso8601String();

  /// Whether [a] belongs after this point, as a server with before_id
  /// lists it.
  bool isOlder(Alarm a) =>
      a.started.isBefore(started) ||
      id > 0 && a.started.isAtSameMomentAs(started) && a.id < id;

  /// The same point for the server whose ids the app shows moved up by
  /// [offset] (see the fleet): the alarms of that server older than it in
  /// the app's order.
  AlarmCursor forOffset(int offset) {
    if (id == 0 || offset == 0) return this;
    final local = id - offset;
    return AlarmCursor(started, text: text, id: local > 0 ? local : 0);
  }

  @override
  bool operator ==(Object other) =>
      other is AlarmCursor &&
      other.started.isAtSameMomentAs(started) &&
      other.text == text &&
      other.id == id;

  @override
  int get hashCode => Object.hash(started.microsecondsSinceEpoch, text, id);

  @override
  String toString() => 'AlarmCursor($wire, id: $id)';
}

/// Where an alarm is in its handling, in the order it gets there.
enum AlarmState {
  waiting('waiting', 'Waiting'),
  inHand('in_hand', 'In hand'),
  snoozed('snoozed', 'Snoozed'),
  acknowledged('acknowledged', 'Acknowledged'),
  resolved('resolved', 'Resolved');

  const AlarmState(this.wire, this.label);
  final String wire, label;
}

/// Who has an alarm, as the Alarms page filters by it: the user (who
/// took it, or had it forwarded to them), someone else, or nobody.
/// [wire] is the server's `claimed` filter, which older servers ignore.
enum AlarmClaim {
  mine('me'),
  others('others'),
  nobody('none');

  const AlarmClaim(this.wire);
  final String wire;

  /// Who has [a], for the user [username]. Forwarding an alarm claims it
  /// for the one it went to; usernames match whatever their case.
  static AlarmClaim of(Alarm a, String username) {
    final by = a.claimedBy.toLowerCase();
    if (by.isEmpty) return AlarmClaim.nobody;
    return by == username.toLowerCase() ? AlarmClaim.mine : AlarmClaim.others;
  }
}

/// One step in an alarm's handling, or something an operator wrote
/// about it.
class AlarmNote {
  const AlarmNote({
    required this.id,
    required this.at,
    required this.by,
    required this.text,
    this.action = 'note',
    this.detail = '',
  });

  final int id;
  final DateTime at;

  /// Who did it: a username, empty for the server itself, or "rule: name"
  /// when a rule acknowledged the alarm.
  final String by;

  /// What they wrote; empty when nothing.
  final String text;

  /// claimed, released, acknowledged, resolved, snoozed, forwarded,
  /// escalated or note.
  final String action;

  /// More about the step: the outcome code of resolved, the minutes of
  /// snoozed ("0" when brought back early), who it was forwarded to, or
  /// the escalation's count.
  final String detail;

  factory AlarmNote.fromJson(Map<String, dynamic> j) => AlarmNote(
    id: (j['id'] as num?)?.toInt() ?? 0,
    at:
        DateTime.tryParse(j['at'] as String? ?? '')?.toLocal() ??
        DateTime.now(),
    by: j['by'] as String? ?? '',
    text: j['text'] as String? ?? '',
    action: switch (j['action']) {
      final String a when a.isNotEmpty => a,
      _ => 'note',
    },
    detail: switch (j['detail']) {
      final String d => d,
      final num n => '$n',
      _ => '',
    },
  );
}

/// An outcome an alarm can be resolved with: a short code kept with the
/// alarm, and the words operators pick it by.
class Disposition {
  const Disposition(this.code, this.label);

  final String code, label;

  @override
  bool operator ==(Object other) =>
      other is Disposition && other.code == code && other.label == label;

  @override
  int get hashCode => Object.hash(code, label);
}

/// How the server handles alarms: each kind's priority, the outcomes
/// operators resolve alarms with, and how soon unattended alarms escalate.
/// Servers before 0.19 have none of it.
class AlarmSettings {
  const AlarmSettings({
    this.priorities = const {},
    this.dispositions = const [],
    this.requireDisposition = false,
    this.escalation = defaultEscalation,
    this.defaultPriorities = const {},
    this.fallbackPriority = 2,
    this.autoAcknowledge = const {},
    this.canAutoAcknowledge = false,
  });

  /// The admin's own priority for some kinds, 1 to 4.
  final Map<String, int> priorities;

  /// Kinds the server acknowledges as soon as they start: they are still
  /// logged and listed, but never wait or escalate. Only kinds that need
  /// acknowledging (not [activityKinds]).
  final Set<String> autoAcknowledge;

  /// Whether the server can acknowledge kinds automatically: it sent
  /// auto_acknowledge. Older servers can't.
  final bool canAutoAcknowledge;

  /// The most kinds the server acknowledges automatically.
  static const maxAutoAcknowledge = 100;

  /// The outcomes, in the order operators see them.
  final List<Disposition> dispositions;

  /// Whether resolving an alarm needs an outcome.
  final bool requireDisposition;

  /// Minutes an alarm of each priority (1 to 4) waits before it escalates;
  /// 0 never escalates.
  final Map<int, int> escalation;

  /// The server's built-in priorities of kinds that aren't normal, and the
  /// priority of every other kind.
  final Map<String, int> defaultPriorities;
  final int fallbackPriority;

  static const defaultEscalation = {1: 0, 2: 15, 3: 5, 4: 2};

  /// The most outcomes the server keeps.
  static const maxDispositions = 30;

  /// The longest wait the server accepts before escalating, in minutes.
  static const maxEscalationMinutes = 1440;

  /// The priority a new alarm of [kind] gets.
  int priorityOf(String kind) =>
      priorities[kind] ??
      defaultPriorities[kind] ??
      (defaultPriorities.isEmpty ? eventPriority(kind) : fallbackPriority);

  /// The priority of [kind] with no override of the admin's.
  int builtInPriorityOf(String kind) =>
      defaultPriorities[kind] ??
      (defaultPriorities.isEmpty ? eventPriority(kind) : fallbackPriority);

  /// The words for an outcome code, or the code itself if it is no longer
  /// in the list.
  String labelOf(String code) {
    for (final d in dispositions) {
      if (d.code == code) return d.label;
    }
    return code;
  }

  /// Why the server would refuse these settings, in plain words, or null.
  String? get problem {
    if (dispositions.length > maxDispositions) {
      return 'Keep to $maxDispositions outcomes or fewer.';
    }
    final codes = <String>{};
    for (final d in dispositions) {
      if (!dispositionCode.hasMatch(d.code)) {
        return 'The code "${d.code}" can only have lower-case letters, '
            'digits and _, up to 32 of them.';
      }
      if (!codes.add(d.code)) return 'Two outcomes have the code "${d.code}".';
      final label = d.label.trim();
      if (label.isEmpty) return 'Every outcome needs a name.';
      if (label.length > 100) {
        return 'Keep the name "${label.substring(0, 20)}..." to 100 '
            'characters.';
      }
    }
    if (requireDisposition && dispositions.isEmpty) {
      return 'Add an outcome, or stop asking for one when resolving.';
    }
    for (final e in escalation.entries) {
      if (e.value < 0 || e.value > maxEscalationMinutes) {
        return 'Escalate after 0 to $maxEscalationMinutes minutes.';
      }
    }
    for (final e in priorities.entries) {
      if (e.value < 1 || e.value > 4) {
        return 'The priority of "${e.key}" must be low, normal, high or '
            'critical.';
      }
    }
    if (autoAcknowledge.length > maxAutoAcknowledge) {
      return 'Acknowledge at most $maxAutoAcknowledge kinds automatically.';
    }
    for (final k in autoAcknowledge) {
      if (isActivityKind(k)) {
        final words = k.replaceAll('_', ' ');
        return '${words[0].toUpperCase()}${words.substring(1)} needs no '
            'acknowledging, so it can\'t be acknowledged automatically.';
      }
      if (k.trim().isEmpty || k.length > 64) {
        return 'A kind to acknowledge automatically needs 1 to 64 '
            'characters.';
      }
    }
    return null;
  }

  /// What an outcome code may be.
  static final dispositionCode = RegExp(r'^[a-z0-9_]{1,32}$');

  AlarmSettings copyWith({
    Map<String, int>? priorities,
    List<Disposition>? dispositions,
    bool? requireDisposition,
    Map<int, int>? escalation,
    Set<String>? autoAcknowledge,
  }) => AlarmSettings(
    priorities: priorities ?? this.priorities,
    dispositions: dispositions ?? this.dispositions,
    requireDisposition: requireDisposition ?? this.requireDisposition,
    escalation: escalation ?? this.escalation,
    defaultPriorities: defaultPriorities,
    fallbackPriority: fallbackPriority,
    autoAcknowledge: autoAcknowledge ?? this.autoAcknowledge,
    canAutoAcknowledge: canAutoAcknowledge,
  );

  static Map<String, int> _priorities(Object? v) => {
    if (v is Map)
      for (final e in v.entries)
        if (e.value is num && (e.value as num).toInt() >= 1)
          '${e.key}': (e.value as num).toInt().clamp(1, 4),
  };

  factory AlarmSettings.fromJson(Map<String, dynamic> j) {
    final esc = j['escalation'];
    return AlarmSettings(
      priorities: _priorities(j['priorities']),
      dispositions: [
        if (j['dispositions'] is List)
          for (final d in j['dispositions'] as List)
            if (d is Map && d['code'] is String)
              Disposition(
                d['code'] as String,
                d['label'] is String && (d['label'] as String).isNotEmpty
                    ? d['label'] as String
                    : d['code'] as String,
              ),
      ],
      requireDisposition: j['require_disposition'] == true,
      escalation: {
        ...defaultEscalation,
        if (esc is Map)
          for (final e in esc.entries)
            if (int.tryParse('${e.key}') case final p?
                when p >= 1 && p <= 4 && e.value is num)
              p: (e.value as num).toInt(),
      },
      defaultPriorities: _priorities(j['default_priorities']),
      fallbackPriority: switch (j['fallback_priority']) {
        final num n when n >= 1 && n <= 4 => n.toInt(),
        _ => 2,
      },
      autoAcknowledge: {
        if (j['auto_acknowledge'] is List)
          for (final k in j['auto_acknowledge'] as List)
            if (k is String && k.trim().isNotEmpty) k.trim().toLowerCase(),
      },
      canAutoAcknowledge: j['auto_acknowledge'] is List,
    );
  }

  Map<String, dynamic> toJson() => {
    'priorities': priorities,
    'dispositions': [
      for (final d in dispositions) {'code': d.code, 'label': d.label.trim()},
    ],
    'require_disposition': requireDisposition,
    'escalation': {for (final e in escalation.entries) '${e.key}': e.value},
    // Sent to servers that have it, which empty the list when it is left
    // out; older servers get what they always did.
    if (canAutoAcknowledge || autoAcknowledge.isNotEmpty)
      'auto_acknowledge': autoAcknowledge.toList()..sort(),
  };

  @override
  bool operator ==(Object other) =>
      other is AlarmSettings &&
      other.requireDisposition == requireDisposition &&
      _sameMap(other.priorities, priorities) &&
      _sameMap(other.escalation, escalation) &&
      _sameList(other.dispositions, dispositions) &&
      other.autoAcknowledge.length == autoAcknowledge.length &&
      other.autoAcknowledge.containsAll(autoAcknowledge);

  @override
  int get hashCode =>
      Object.hash(requireDisposition, priorities.length, dispositions.length);
}

bool _sameMap<K, V>(Map<K, V> a, Map<K, V> b) =>
    a.length == b.length &&
    a.entries.every((e) => b.containsKey(e.key) && b[e.key] == e.value);

bool _sameList<T>(List<T> a, List<T> b) {
  if (a.length != b.length) return false;
  for (var i = 0; i < a.length; i++) {
    if (a[i] != b[i]) return false;
  }
  return true;
}

/// Someone an alarm can be forwarded to.
class ForwardTarget {
  const ForwardTarget({required this.username, this.role = ''});

  final String username;

  /// operator or admin.
  final String role;

  factory ForwardTarget.fromJson(Map<String, dynamic> j) => ForwardTarget(
    username: j['username'] is String ? j['username'] as String : '',
    role: j['role'] is String ? j['role'] as String : '',
  );
}

/// What acknowledging many alarms at once did: the alarms acknowledged,
/// and those left alone because they were already acknowledged, gone, or
/// on a camera the user can't see.
class AckResult {
  const AckResult({this.acknowledged = const [], this.skipped = const []});

  final List<int> acknowledged, skipped;

  static List<int> _ids(Object? v) => [
    if (v is List)
      for (final i in v)
        if (i is num) i.toInt(),
  ];

  factory AckResult.fromJson(Map<String, dynamic> j) => AckResult(
    acknowledged: _ids(j['acknowledged']),
    skipped: _ids(j['skipped']),
  );
}

/// A moment, or a stretch, of a camera's recording marked with a note.
class Bookmark {
  const Bookmark({
    required this.id,
    required this.cameraId,
    required this.start,
    required this.note,
    this.end,
    this.by = '',
  });

  final int id;
  final int cameraId;
  final DateTime start;

  /// Null for a single moment.
  final DateTime? end;
  final String note;

  /// Who added it.
  final String by;

  static DateTime? _time(Object? v) =>
      v is String ? DateTime.tryParse(v)?.toLocal() : null;

  factory Bookmark.fromJson(Map<String, dynamic> j) => Bookmark(
    id: (j['id'] as num?)?.toInt() ?? 0,
    cameraId: (j['camera_id'] as num?)?.toInt() ?? 0,
    start: _time(j['start']) ?? DateTime.now(),
    end: _time(j['end']),
    note: j['note'] as String? ?? '',
    by: j['by'] as String? ?? '',
  );
}

/// A camera placed on a map, pointing [angle] degrees clockwise from up.
/// Positions are fractions of the plan's width and height.
class MapCamera {
  MapCamera({
    required this.cameraId,
    required this.x,
    required this.y,
    this.angle = 0,
  });

  final int cameraId;
  double x, y, angle;

  Map<String, Object> toJson() => {
    'camera_id': cameraId,
    'x': x,
    'y': y,
    'angle': angle,
  };

  factory MapCamera.fromJson(Map<String, dynamic> j) => MapCamera(
    cameraId: (j['camera_id'] as num?)?.toInt() ?? 0,
    x: (j['x'] as num?)?.toDouble() ?? 0,
    y: (j['y'] as num?)?.toDouble() ?? 0,
    angle: (j['angle'] as num?)?.toDouble() ?? 0,
  );
}

/// A drawing on a map: a line, rectangle or text label.
class MapShape {
  MapShape({
    required this.type,
    required this.points,
    this.text = '',
    this.color = '#1F5FAD',
  });

  /// line, arrow, rect, circle or text (zone is kept for later use).
  final String type;

  /// Fractions of the plan's size, as (x, y).
  final List<(double, double)> points;
  String text;
  String color;

  Map<String, Object> toJson() => {
    'type': type,
    'points': [
      for (final (x, y) in points) [x, y],
    ],
    if (text.isNotEmpty) 'text': text,
    'color': color,
  };

  factory MapShape.fromJson(Map<String, dynamic> j) => MapShape(
    type: j['type'] as String? ?? 'line',
    points: [
      for (final p in (j['points'] as List? ?? const []))
        (((p as List)[0] as num).toDouble(), (p[1] as num).toDouble()),
    ],
    text: j['text'] as String? ?? '',
    color: j['color'] as String? ?? '#1F5FAD',
  );
}

/// An icon on a map: a detector, door, sign or other symbol. Linked to a
/// point or door, it shows that one's state; tapping it opens its cameras.
class MapDevice {
  MapDevice({
    required this.x,
    required this.y,
    required this.icon,
    this.label = '',
    this.color = '',
    this.size = 1,
    this.pointId = 0,
    this.doorId = 0,
    List<int>? cameras,
  }) : cameras = cameras ?? [];

  double x, y;
  String icon, label;

  /// #RRGGBB, or empty for the icon's own colour.
  String color;
  double size;
  int pointId, doorId;

  /// Cameras to open; empty uses the linked point's or door's.
  final List<int> cameras;

  Map<String, Object> toJson() => {
    'x': x,
    'y': y,
    'icon': icon,
    if (label.isNotEmpty) 'label': label,
    if (color.isNotEmpty) 'color': color,
    if (size != 1) 'size': size,
    if (pointId != 0) 'point_id': pointId,
    if (doorId != 0) 'door_id': doorId,
    if (cameras.isNotEmpty) 'cameras': cameras,
  };

  factory MapDevice.fromJson(Map<String, dynamic> j) => MapDevice(
    x: (j['x'] as num?)?.toDouble() ?? 0,
    y: (j['y'] as num?)?.toDouble() ?? 0,
    icon: j['icon'] as String? ?? 'other',
    label: j['label'] as String? ?? '',
    color: j['color'] as String? ?? '',
    size: (j['size'] as num?)?.toDouble() ?? 1,
    pointId: (j['point_id'] as num?)?.toInt() ?? 0,
    doorId: (j['door_id'] as num?)?.toInt() ?? 0,
    cameras: [
      for (final c in j['cameras'] as List? ?? const []) (c as num).toInt(),
    ],
  );
}

/// A site plan with cameras and drawings on it.
class SiteMap {
  SiteMap({
    required this.id,
    required this.name,
    this.width = 0,
    this.height = 0,
    this.hasImage = false,
    List<MapCamera>? cameras,
    List<MapShape>? shapes,
    List<MapDevice>? devices,
  }) : cameras = cameras ?? [],
       shapes = shapes ?? [],
       devices = devices ?? [];

  final int id;
  String name;
  final int width, height;
  final bool hasImage;
  final List<MapCamera> cameras;
  final List<MapShape> shapes;
  final List<MapDevice> devices;

  Map<String, Object> layoutJson() => {
    'cameras': cameras.map((c) => c.toJson()).toList(),
    'shapes': shapes.map((s) => s.toJson()).toList(),
    'devices': devices.map((d) => d.toJson()).toList(),
  };

  /// A deep copy, to edit without changing the shown map until saved.
  SiteMap copy() => SiteMap.fromJson({
    'id': id,
    'name': name,
    'width': width,
    'height': height,
    'has_image': hasImage,
    'layout': layoutJson(),
  });

  factory SiteMap.fromJson(Map<String, dynamic> j) {
    final layout = (j['layout'] as Map?)?.cast<String, dynamic>() ?? const {};
    return SiteMap(
      id: (j['id'] as num?)?.toInt() ?? 0,
      name: j['name'] as String? ?? '',
      width: (j['width'] as num?)?.toInt() ?? 0,
      height: (j['height'] as num?)?.toInt() ?? 0,
      hasImage: j['has_image'] as bool? ?? false,
      cameras: [
        for (final c in (layout['cameras'] as List? ?? const []))
          MapCamera.fromJson((c as Map).cast<String, dynamic>()),
      ],
      shapes: [
        for (final s in (layout['shapes'] as List? ?? const []))
          MapShape.fromJson((s as Map).cast<String, dynamic>()),
      ],
      devices: [
        for (final d in (layout['devices'] as List? ?? const []))
          MapDevice.fromJson((d as Map).cast<String, dynamic>()),
      ],
    );
  }
}

/// A user account, as admins see it.
class UserAccount {
  const UserAccount({
    required this.id,
    required this.username,
    required this.role,
    this.disabled = false,
    this.twoFactor = false,
    this.access,
  });

  final int id;
  final String username;
  final String role;
  final bool disabled;

  /// Signs in with an authenticator code as well as the password.
  final bool twoFactor;

  /// The cameras the user may see; null means all. Admins see all anyway.
  final CameraAccess? access;

  factory UserAccount.fromJson(Map<String, dynamic> j) => UserAccount(
    id: (j['id'] as num).toInt(),
    username: j['username'] as String? ?? '',
    role: j['role'] as String? ?? 'viewer',
    disabled: j['disabled'] as bool? ?? false,
    twoFactor: j['two_factor'] as bool? ?? false,
    access: j['camera_access'] is Map<String, dynamic>
        ? CameraAccess.fromJson(j['camera_access'] as Map<String, dynamic>)
        : null,
  );
}

/// Limits a user to some cameras: the ones listed, and every camera in the
/// listed groups and their subgroups.
class CameraAccess {
  const CameraAccess({this.cameras = const [], this.groups = const []});

  final List<int> cameras;
  final List<String> groups;

  factory CameraAccess.fromJson(Map<String, dynamic> j) => CameraAccess(
    cameras: [
      for (final c in (j['cameras'] as List? ?? const [])) (c as num).toInt(),
    ],
    groups: [for (final g in (j['groups'] as List? ?? const [])) g as String],
  );

  Map<String, dynamic> toJson() => {'cameras': cameras, 'groups': groups};

  /// Whether the user may see [c].
  bool allows(Camera c) =>
      cameras.contains(c.id) ||
      groups.any((g) => c.group == g || c.group.startsWith('$g/'));
}

/// Where the server sends events.
class Webhook {
  const Webhook({
    required this.id,
    required this.url,
    required this.events,
    required this.enabled,
    this.secret = '',
    this.lastSuccess,
    this.lastFailure,
    this.lastError = '',
    this.pending,
    this.failed,
  });

  final int id;
  final String url;
  final List<String> events;
  final bool enabled;

  /// The signing secret, only in the answer to creating the webhook.
  final String secret;

  /// When an event last reached the receiver, and when a delivery last
  /// failed and why; null and empty when none has.
  final DateTime? lastSuccess, lastFailure;
  final String lastError;

  /// How many events wait to be sent, and how many were given up (after a
  /// day of retries, or refused for good). Null from servers before 0.19,
  /// which don't say how deliveries go.
  final int? pending, failed;

  /// Whether the server says how its deliveries go (0.19 and later).
  bool get reportsDelivery => pending != null;

  /// Whether the latest delivery failed, with none getting through since.
  bool get failing {
    final bad = lastFailure, ok = lastSuccess;
    return bad != null && (ok == null || bad.isAfter(ok));
  }

  factory Webhook.fromJson(Map<String, dynamic> j) {
    int? count(String key) => j[key] is num ? (j[key] as num).toInt() : null;
    DateTime? time(String key) =>
        DateTime.tryParse(j[key] as String? ?? '')?.toLocal();
    return Webhook(
      id: (j['id'] as num).toInt(),
      url: j['url'] as String? ?? '',
      events: [for (final e in (j['events'] as List? ?? const [])) e as String],
      enabled: j['enabled'] as bool? ?? true,
      secret: j['secret'] as String? ?? '',
      lastSuccess: time('last_success_at'),
      lastFailure: time('last_failure_at'),
      lastError: j['last_error'] as String? ?? '',
      pending: count('pending'),
      failed: count('failed'),
    );
  }
}

/// One line of the audit log: who did what, when, from where.
class AuditEntry {
  const AuditEntry({
    this.id = 0,
    required this.at,
    required this.actor,
    required this.action,
    this.target = '',
    this.ip = '',
  });

  /// Goes up with each entry: the newest has the highest.
  final int id;
  final DateTime at;

  /// A user name, or "system", "server" (the server's own jobs) or
  /// "server computer" (the Admin Tool).
  final String actor;

  /// A dotted name such as "user.add" or "video.live".
  final String action;
  final String target, ip;

  factory AuditEntry.fromJson(Map<String, dynamic> j) => AuditEntry(
    id: j['id'] is num ? (j['id'] as num).toInt() : 0,
    at:
        DateTime.tryParse(j['at'] is String ? j['at'] as String : '')
            ?.toLocal() ??
        DateTime(0),
    actor: j['actor'] is String ? j['actor'] as String : '',
    action: j['action'] is String ? j['action'] as String : '',
    target: j['target'] is String ? j['target'] as String : '',
    ip: j['ip'] is String ? j['ip'] as String : '',
  );
}

/// What one camera's recordings take up on the server's disk.
class CameraStorage {
  const CameraStorage({
    required this.cameraId,
    required this.name,
    required this.bytes,
    this.oldest,
    this.perDay = 0,
    this.recordsOn = const {},
  });

  final int cameraId;
  final String name;
  final int bytes;

  /// When its oldest kept recording starts; null if it has none.
  final DateTime? oldest;

  /// About how much it records in a day.
  final int perDay;

  /// The recording disk each of its streams records onto, by role
  /// ("hi", "lo"); empty from servers before 0.22, and for a stream no
  /// disk takes.
  final Map<String, int> recordsOn;

  factory CameraStorage.fromJson(Map<String, dynamic> j) => CameraStorage(
    cameraId: (j['camera_id'] as num?)?.toInt() ?? 0,
    name: j['name'] as String? ?? '',
    bytes: (j['bytes'] as num?)?.toInt() ?? 0,
    oldest: DateTime.tryParse(j['oldest'] as String? ?? '')?.toLocal(),
    perDay: (j['per_day'] as num?)?.toInt() ?? 0,
    recordsOn: {
      if (j['records_on'] case final Map m)
        for (final e in m.entries)
          if (e.key is String && e.value is num && e.value != 0)
            e.key as String: (e.value as num).toInt(),
    },
  );
}

/// The server's version, disk space and recordings, for admins.
class SystemInfo {
  const SystemInfo({
    required this.version,
    this.startedAt,
    this.mediaAvailable = false,
    this.retentionDays = 0,
    this.diskTotal = 0,
    this.diskFree = 0,
    this.minFree = 0,
    this.recordingsBytes = 0,
    this.removedCamerasBytes = 0,
    this.cameras = const [],
    this.ai = const AIStatus(),
    this.disks,
  });

  final String version;
  final AIStatus ai;

  /// The recording disks; null from servers before 0.22, which record
  /// into one folder. The disk figures above are then the pool's: the
  /// disks that take recordings, together.
  final List<RecordingDisk>? disks;
  final DateTime? startedAt;
  final bool mediaAvailable;
  final int retentionDays;
  final int diskTotal, diskFree, minFree;
  final int recordingsBytes, removedCamerasBytes;
  final List<CameraStorage> cameras;

  /// True when free space is close to the point where the server starts
  /// deleting the oldest recordings early.
  bool get diskLow => diskTotal > 0 && diskFree < minFree * 3 ~/ 2;

  /// About how many days of recordings the disk can hold at the current
  /// rate, or null when nothing is being recorded.
  double? get daysOfSpace {
    final perDay = cameras.fold(0, (n, c) => n + c.perDay);
    if (perDay <= 0 || diskTotal == 0) return null;
    final usable = recordingsBytes + diskFree - minFree;
    return usable <= 0 ? 0 : usable / perDay;
  }

  factory SystemInfo.fromJson(Map<String, dynamic> j) {
    final disk = j['disk'] as Map<String, dynamic>? ?? const {};
    int n(Object? v) => (v as num?)?.toInt() ?? 0;
    return SystemInfo(
      version: j['version'] as String? ?? '',
      startedAt: DateTime.tryParse(j['started_at'] as String? ?? '')?.toLocal(),
      mediaAvailable: j['media_available'] as bool? ?? false,
      retentionDays: n(j['retention_days']),
      diskTotal: n(disk['total']),
      diskFree: n(disk['free']),
      minFree: n(j['min_free']),
      recordingsBytes: n(j['recordings_bytes']),
      removedCamerasBytes: n(j['removed_cameras_bytes']),
      cameras: [
        for (final c in (j['cameras'] as List? ?? const []))
          CameraStorage.fromJson(c as Map<String, dynamic>),
      ],
      ai: AIStatus.fromJson(j['ai'] as Map<String, dynamic>? ?? const {}),
      disks: j['disks'] is List
          ? [
              for (final d in j['disks'] as List)
                if (d is Map) RecordingDisk.fromJson(d.cast<String, dynamic>()),
            ]
          : null,
    );
  }
}

/// What runs the server's AI models.
class AIStatus {
  const AIStatus({
    this.runtime = '',
    this.device = 'cpu',
    this.accelerated = false,
    this.engine = '',
    this.note = '',
  });

  final String runtime, device, engine, note;

  /// True when a graphics card or NPU does the work.
  final bool accelerated;

  /// A short name for where the AI runs, such as "Graphics card (NVIDIA)".
  String get label {
    if (accelerated) {
      return switch (device) {
        'cuda' => 'Graphics card (NVIDIA)',
        'openvino' => 'Intel graphics or NPU',
        'coreml' => 'Apple Neural Engine',
        _ => 'Accelerated ($device)',
      };
    }
    return runtime.isEmpty ? 'CPU, built-in engine (slower)' : 'CPU';
  }

  factory AIStatus.fromJson(Map<String, dynamic> j) => AIStatus(
    runtime: j['runtime'] as String? ?? '',
    device: j['device'] as String? ?? 'cpu',
    accelerated: j['accelerated'] as bool? ?? false,
    engine: j['engine'] as String? ?? '',
    note: j['note'] as String? ?? '',
  );
}

/// Alarm kinds that report activity in view: motion, and the camera's
/// analytics detections of a person, a vehicle or another object (line
/// crossing, loitering, a crowd). They need no acknowledgement, and the
/// server never escalates them (server/internal/store/alarms.go keeps
/// the same list). Area intrusion and left objects are alarms.
const activityKinds = {
  'motion',
  'person',
  'vehicle',
  'object',
  'line_crossing',
  'loitering',
  'crowd',
};

bool isActivityKind(String kind) => activityKinds.contains(kind);

/// Every alarm kind the server sends, in the order filters show them.
const alarmKinds = [
  'person',
  'vehicle',
  'object',
  'line_crossing',
  'intrusion',
  'loitering',
  'crowd',
  'left_object',
  'motion',
  'tamper',
  'input',
  'door_forced',
  'door_held',
  'access_denied',
];

/// Events a rule can start on, with how the app names them.
const ruleEvents = {
  'alarm.started': 'An alarm or detection starts',
  'alarm.ended': 'An alarm or detection ends',
  'alarm.escalated': 'An alarm waits too long to be acknowledged',
  'camera.offline': 'A camera goes offline',
  'camera.online': 'A camera comes back online',
  'door.event': 'A door event (access, forced, held)',
  'point.active': 'A detector or zone goes active',
  'point.fault': 'A detector or zone reports a fault',
  'point.normal': 'A detector or zone goes back to normal',
  'security.login_failed': 'Someone fails to sign in',
  'storage.pruned': 'A disk fills up',
  'object.class': 'Someone or something taught to the search is seen',
  'camera.added': 'A camera is added',
  'camera.removed': 'A camera is removed',
  'camera.changed': 'A camera\'s settings, login or device change',
  'recording.started': 'A camera starts recording',
  'recording.stopped': 'A camera stops recording',
  'server.started': 'The server starts',
  'server.stopping': 'The server shuts down',
  'mail.failed': 'An email from a rule can\'t be sent',
  'health.problem': 'Something stops working (system health)',
  'health.resolved': 'Something works again (system health)',
  'user.action': 'A user does something (sign-in, settings, export...)',
  'button.pressed': 'An operator presses its button',
  'time.of_day': 'At set times of day',
  'data.received': 'Another system sends data (plates, tills…)',
};

/// How the app names a rule's event, also one from a newer server that
/// this app doesn't know.
String ruleEventLabel(String event) =>
    ruleEvents[event] ?? 'An event this app doesn\'t know ($event)';

/// [ruleEvents] in the groups the rule editor shows them in.
const ruleEventGroups = {
  'Video and detection': [
    'alarm.started',
    'alarm.ended',
    'alarm.escalated',
    'object.class',
  ],
  'Cameras': [
    'camera.offline',
    'camera.online',
    'recording.started',
    'recording.stopped',
    'camera.added',
    'camera.removed',
    'camera.changed',
  ],
  'Doors and detectors': [
    'door.event',
    'point.active',
    'point.fault',
    'point.normal',
  ],
  'Server': [
    'health.problem',
    'health.resolved',
    'server.started',
    'server.stopping',
    'storage.pruned',
    'mail.failed',
  ],
  'Users': ['user.action', 'security.login_failed'],
  'Buttons, times and data': ['button.pressed', 'time.of_day', 'data.received'],
};

/// The areas of system health problems that 'health.problem' and
/// 'health.resolved' rules can pick, as the rule editor names them.
const healthRuleAreas = {
  'cameras': 'Cameras offline',
  'recording': 'Recording stopped',
  'storage': 'Storage',
  'integrations': 'Integrations',
  'access': 'Access control',
  'server': 'Server and media server',
  'time': 'Camera clocks',
  'certificate': 'Certificate',
  'backup': 'Backup',
};

/// What users do that rules can follow, for 'user.action' rules.
const userActionKinds = {
  'login': 'Signs in',
  'logout': 'Signs out',
  'password': 'Changes their password',
  'settings': 'Changes a setting',
  'camera': 'Adds, removes, replaces or restarts a camera',
  'bookmark': 'Adds or removes a bookmark',
  'export': 'Exports video',
  'ptz': 'Moves a PTZ camera',
  'output': 'Switches a camera output',
  'door': 'Unlocks a door',
  'alarm': 'Acknowledges or notes an alarm',
};

/// What rule texts (URL, body, MQTT topic and message) can contain, with
/// what each stands for.
const rulePlaceholders = {
  '{rule}': 'the rule’s name',
  '{event}': 'what happened',
  '{text}': 'the data’s text, or what happened',
  '{camera}': 'the camera’s name',
  '{camera_id}': 'the camera’s number',
  '{kind}': 'the alarm or door event kind',
  '{time}': 'the time',
  '{server}': 'the server’s name',
};

/// A condition that must hold for a rule to run: a point in a state.
class RuleCondition {
  const RuleCondition({required this.pointId, this.state = 'active'});

  final int pointId;

  /// active, normal or fault.
  final String state;

  factory RuleCondition.fromJson(Map<String, dynamic> j) => RuleCondition(
    pointId: (j['point_id'] as num?)?.toInt() ?? 0,
    state: j['state'] as String? ?? 'active',
  );

  Map<String, dynamic> toJson() => {
    'type': 'point',
    'point_id': pointId,
    'state': state,
  };
}

/// Does something when an event happens.
class Rule {
  const Rule({
    this.id = 0,
    required this.name,
    this.enabled = true,
    required this.event,
    this.kinds = const [],
    this.cameras = const [],
    this.groups = const [],
    this.schedule,
    this.actions = const [],
    this.cooldown = 60,
    this.doors = const [],
    this.points = const [],
    this.conditions = const [],
    this.plan = const [],
    this.description = '',
    this.times = const [],
    this.sources = const [],
    this.match = '',
    this.sourceNames = const [],
    this.broken = '',
    this.whenJson,
  });

  final int id;
  final String name;
  final bool enabled;

  /// Why the server can't read the rule's saved settings (after a hand
  /// edit or a downgrade, say); empty when it can. A broken rule never
  /// runs until it is set up again and saved, or removed.
  final String broken;

  bool get isBroken => broken.isNotEmpty;

  /// The rule's "when" as the server sent it, kept so that a rule on an
  /// event this app doesn't know goes back unchanged; null for a rule
  /// made in the app.
  final Map<String, dynamic>? whenJson;

  /// Whether the event is one a newer server knows and this app doesn't.
  /// The app leaves such an event, and all its settings, as they are.
  bool get isUnknownEvent =>
      !isBroken && event.isNotEmpty && !ruleEvents.containsKey(event);

  /// What the rule is for, for other admins.
  final String description;

  /// For timed rules: "HH:MM" times; the schedule's days pick the days.
  final List<String> times;

  /// For data rules: the HTTP integrations that count (empty: any) and
  /// text the data must contain (empty: any).
  final List<int> sources;
  final String match;

  /// For alarm rules: the alarm sources that count, such as a camera's
  /// own "Day activity" rule, matched whatever their case; empty means
  /// any. Servers before 0.21 ignore them.
  final List<String> sourceNames;

  /// Response plan: steps shown to the operator on alarms this rule raises
  /// or handles.
  final List<String> plan;

  /// Doors and points that count, for door and point events; empty means
  /// any.
  final List<int> doors, points;

  /// What must also be true for the rule to run.
  final List<RuleCondition> conditions;

  /// One of [ruleEvents]' keys.
  final String event;

  /// Alarm kinds that count; empty means any.
  final List<String> kinds;

  /// Cameras and groups that count; both empty means any camera.
  final List<int> cameras;
  final List<String> groups;

  /// When the rule works; null means always.
  final RuleSchedule? schedule;
  final List<RuleAction> actions;

  /// Least seconds between two runs for one camera.
  final int cooldown;

  bool get isAlarm => event.startsWith('alarm.');
  bool get isDoor => event == 'door.event';
  bool get isPoint => event.startsWith('point.');

  /// A person or vehicle matching a class taught in Search; [kinds] are
  /// the classes' names.
  bool get isTaught => event == 'object.class';

  /// Something a user did; [kinds] are [userActionKinds]' keys.
  bool get isUserAction => event == 'user.action';

  /// A system health problem starting or clearing; [kinds] are
  /// [healthRuleAreas]' keys.
  bool get isHealth => event == 'health.problem' || event == 'health.resolved';

  /// An action button in live view; its cameras are where it shows.
  bool get isButton => event == 'button.pressed';
  bool get isTime => event == 'time.of_day';
  bool get isData => event == 'data.received';

  /// Whether [kinds] means something for the event.
  bool get hasKinds =>
      isAlarm || isDoor || isPoint || isTaught || isUserAction || isHealth;

  /// Whether the event can come from cameras, so the camera filter counts.
  bool get hasCameras =>
      !event.startsWith('security.') &&
      !event.startsWith('server.') &&
      !event.startsWith('user.') &&
      event != 'storage.pruned' &&
      event != 'mail.failed';

  Rule copyWith({bool? enabled}) => Rule(
    id: id,
    name: name,
    enabled: enabled ?? this.enabled,
    event: event,
    kinds: kinds,
    cameras: cameras,
    groups: groups,
    schedule: schedule,
    actions: actions,
    cooldown: cooldown,
    doors: doors,
    points: points,
    conditions: conditions,
    plan: plan,
    description: description,
    times: times,
    sources: sources,
    match: match,
    sourceNames: sourceNames,
    broken: broken,
    whenJson: whenJson,
  );

  factory Rule.fromJson(Map<String, dynamic> j) {
    final when = (j['when'] as Map?)?.cast<String, dynamic>() ?? const {};
    return Rule(
      id: (j['id'] as num?)?.toInt() ?? 0,
      name: j['name'] as String? ?? '',
      enabled: j['enabled'] as bool? ?? false,
      event: when['event'] as String? ?? 'alarm.started',
      kinds: [
        for (final k in (when['kinds'] as List? ?? const [])) k as String,
      ],
      cameras: [
        for (final c in (when['cameras'] as List? ?? const []))
          (c as num).toInt(),
      ],
      groups: [
        for (final g in (when['groups'] as List? ?? const [])) g as String,
      ],
      schedule: when['schedule'] is Map
          ? RuleSchedule.fromJson(
              (when['schedule'] as Map).cast<String, dynamic>(),
            )
          : null,
      actions: [
        for (final a in (j['actions'] as List? ?? const []))
          RuleAction.fromJson((a as Map).cast<String, dynamic>()),
      ],
      cooldown: (j['cooldown'] as num?)?.toInt() ?? 0,
      doors: [
        for (final d in (when['doors'] as List? ?? const []))
          (d as num).toInt(),
      ],
      points: [
        for (final p in (when['points'] as List? ?? const []))
          (p as num).toInt(),
      ],
      conditions: [
        for (final c in (when['conditions'] as List? ?? const []))
          RuleCondition.fromJson((c as Map).cast<String, dynamic>()),
      ],
      plan: [for (final p in (j['plan'] as List? ?? const [])) p as String],
      description: j['description'] as String? ?? '',
      times: [
        for (final t in (when['times'] as List? ?? const [])) t as String,
      ],
      sources: [
        for (final s in (when['sources'] as List? ?? const []))
          (s as num).toInt(),
      ],
      match: when['match'] as String? ?? '',
      sourceNames: [
        for (final n in (when['source_names'] as List? ?? const [])) '$n',
      ],
      broken: j['broken'] as String? ?? '',
      whenJson: j['when'] is Map ? {...when} : null,
    );
  }

  Map<String, dynamic> toJson() => {
    'name': name,
    'description': description,
    'plan': plan,
    'enabled': enabled,
    'cooldown': cooldown,
    // An event this app doesn't know goes back as the server sent it, so
    // saving the rule here loses none of its settings.
    'when': isUnknownEvent && whenJson != null
        ? {...whenJson!}
        : {
            'event': event,
            'kinds': hasKinds ? kinds : const <String>[],
            'cameras': hasCameras ? cameras : const <int>[],
            'groups': hasCameras ? groups : const <String>[],
            'schedule': schedule?.toJson(),
            'doors': isDoor ? doors : const <int>[],
            'points': isPoint ? points : const <int>[],
            'conditions': [for (final c in conditions) c.toJson()],
            if (isTime) 'times': times,
            if (isData) 'sources': sources,
            if (isData) 'match': match,
            // Always sent for alarms, so [] clears them; a server keeps
            // the saved ones when an older app leaves them out.
            if (isAlarm) 'source_names': sourceNames,
          },
    'actions': [for (final a in actions) a.toJson()],
  };
}

/// A weekly window in the server's time zone; To before From runs past
/// midnight.
class RuleSchedule {
  const RuleSchedule({
    this.days = const [],
    this.from = '18:00',
    this.to = '06:00',
  });

  /// 0 Sunday to 6 Saturday; empty means every day.
  final List<int> days;
  final String from, to;

  factory RuleSchedule.fromJson(Map<String, dynamic> j) => RuleSchedule(
    days: [
      for (final d in (j['days'] as List? ?? const [])) (d as num).toInt(),
    ],
    from: j['from'] as String? ?? '00:00',
    to: j['to'] as String? ?? '00:00',
  );

  Map<String, dynamic> toJson() => {'days': days, 'from': from, 'to': to};
}

/// A named weekly recording plan cameras pick, such as "Office hours".
class RecordingTemplate {
  const RecordingTemplate({
    required this.name,
    this.windows = const [],
    this.id = '',
  });

  /// The server's id for it, which stays the same when it is renamed, so
  /// its cameras follow the new name. Empty for a new one (the server
  /// gives it one) and on servers before 0.19.
  final String id;

  final String name;

  /// When it records; none means never.
  final List<RuleSchedule> windows;

  factory RecordingTemplate.fromJson(Map<String, dynamic> j) =>
      RecordingTemplate(
        id: j['id'] as String? ?? '',
        name: j['name'] as String? ?? '',
        windows: [
          for (final w in (j['windows'] as List? ?? const []))
            RuleSchedule.fromJson((w as Map).cast<String, dynamic>()),
        ],
      );

  Map<String, dynamic> toJson() => {
    if (id.isNotEmpty) 'id': id,
    'name': name,
    'windows': [for (final w in windows) w.toJson()],
  };

  /// The week as 7 days (0 Sunday) of 24 hours, true when recording.
  List<List<bool>> get grid {
    final g = List.generate(7, (_) => List.filled(24, false));
    int hour(String hhmm, {bool up = false}) {
      final p = hhmm.split(':');
      final h = int.tryParse(p.first) ?? 0;
      final m = p.length > 1 ? int.tryParse(p[1]) ?? 0 : 0;
      return up && m > 0 ? h + 1 : h;
    }

    for (final w in windows) {
      final days = w.days.isEmpty ? [0, 1, 2, 3, 4, 5, 6] : w.days;
      final from = hour(w.from), to = hour(w.to, up: true);
      for (final d in days) {
        if (w.from == w.to) {
          g[d].fillRange(0, 24, true);
        } else if (from < to) {
          g[d].fillRange(from, to.clamp(0, 24), true);
        } else {
          g[d].fillRange(from.clamp(0, 24), 24, true);
          g[(d + 1) % 7].fillRange(0, to.clamp(0, 24), true);
        }
      }
    }
    return g;
  }

  /// Windows for a grid like [grid]'s: each day's runs of hours, days with
  /// the same run sharing a window.
  static List<RuleSchedule> windowsFor(List<List<bool>> grid) {
    String hh(int h) => '${(h % 24).toString().padLeft(2, '0')}:00';
    final byRun = <(int, int), List<int>>{};
    for (var d = 0; d < 7; d++) {
      var h = 0;
      while (h < 24) {
        if (!grid[d][h]) {
          h++;
          continue;
        }
        final start = h;
        while (h < 24 && grid[d][h]) {
          h++;
        }
        byRun.putIfAbsent((start, h), () => []).add(d);
      }
    }
    return [
      for (final e in byRun.entries)
        RuleSchedule(
          days: e.value.length == 7 ? const [] : e.value,
          from: hh(e.key.$1),
          to: hh(e.key.$2),
        ),
    ];
  }

  /// How many hours a week it records.
  int get hoursAWeek => grid.fold(0, (n, d) => n + d.where((h) => h).length);
}

/// A camera the server moved to another recording schedule, because its
/// own was renamed or removed.
class TemplateMove {
  const TemplateMove({
    required this.cameraId,
    required this.camera,
    required this.from,
    this.to = '',
  });

  final int cameraId;

  /// The camera's name.
  final String camera;

  /// The schedule it was on, and the one it is on now: empty for its own.
  final String from, to;

  factory TemplateMove.fromJson(Map<String, dynamic> j) => TemplateMove(
    cameraId: (j['camera_id'] as num?)?.toInt() ?? 0,
    camera: j['camera'] as String? ?? '',
    from: j['from'] as String? ?? '',
    to: j['to'] as String? ?? '',
  );
}

/// The recording schedules as saved, and the cameras that moved.
typedef SavedTemplates = ({
  List<RecordingTemplate> templates,
  List<TemplateMove> moved,
});

/// Kinds of rule action, with how the app names them.
const ruleActions = {
  'ptz_preset': 'Turn a PTZ camera to a preset',
  'bookmark': 'Add a bookmark',
  'email': 'Send an email',
  'http': 'Call a URL',
  'relay': 'Switch a camera output',
  'alarm': 'Raise an alarm',
  'popup': 'Show a camera to operators',
  'chat': 'Post to Teams, Slack or other chat',
  'sound': 'Play an alert sound in the app',
  'view': 'Open a saved view in the app',
  'reboot': 'Restart a camera',
  'ptz_home': 'Turn a PTZ camera to its home position',
  'ack_alarm': 'Acknowledge a camera\'s alarms',
  'mqtt': 'Publish an MQTT message',
  'record': 'Record a camera for a while',
  'set_point': 'Set a virtual input on or off',
};

/// [ruleActions] in the groups the rule editor shows them in.
const ruleActionGroups = {
  'Tell people': ['email', 'chat', 'sound', 'popup'],
  'Operators': ['alarm', 'ack_alarm', 'view', 'bookmark'],
  'Cameras': ['ptz_preset', 'ptz_home', 'relay', 'reboot', 'record'],
  'Other systems': ['http', 'mqtt', 'set_point'],
};

/// Chat systems a rule can post to, with how the app names them.
const chatServices = {
  'teams': 'Microsoft Teams',
  'slack': 'Slack',
  'google_chat': 'Google Chat',
  'discord': 'Discord',
};

/// One thing a rule does.
class RuleAction {
  const RuleAction({
    required this.type,
    this.cameraId = 0,
    this.preset = '',
    this.note = '',
    this.to = const [],
    this.method = 'POST',
    this.url = '',
    this.relay = '',
    this.seconds = 5,
    this.chat = 'teams',
    this.groups = const [],
    this.view = '',
    this.body = '',
    this.headers = const {},
    this.integrationId = 0,
    this.topic = '',
    this.pointId = 0,
    this.state = 'active',
    this.popup = false,
    this.message = '',
    this.priority = 0,
    this.kinds = const [],
  });

  final String type;

  /// For ack_alarm: the alarm kinds it acknowledges. Empty means the kind
  /// of the alarm that started the rule, or any kind when something else
  /// did. Critical alarms are never acknowledged by a rule.
  final List<String> kinds;

  /// For alarm: also bring up a window on every open app showing
  /// [message] (or, when empty, what happened).
  final bool popup;
  final String message;

  /// For alarm: its priority, 1 (low) to 4 (critical); 0 gives it the
  /// priority alarm settings give rule alarms (high unless changed).
  /// Servers before 0.19 ignore it.
  final int priority;

  /// For email: email groups, by name, as well as [to].
  final List<String> groups;

  /// For view: the saved view's name.
  final String view;

  /// For http: the request body and headers; for mqtt, [body] is the
  /// message. Both may hold [rulePlaceholders].
  final String body;
  final Map<String, String> headers;

  /// For mqtt: the MQTT integration and topic.
  final int integrationId;
  final String topic;

  /// For set_point: the HTTP integration's point and active or normal.
  final int pointId;
  final String state;

  /// For chat: one of [chatServices]' keys, with [url] the webhook.
  final String chat;

  /// The PTZ camera; 0 means the camera that started the rule.
  final int cameraId;
  final String preset, note;
  final List<String> to;
  final String method, url;

  /// The camera output to switch on for [seconds]; [cameraId] 0 means
  /// the camera that started the rule.
  final String relay;
  final int seconds;

  factory RuleAction.fromJson(Map<String, dynamic> j) => RuleAction(
    type: j['type'] as String? ?? '',
    cameraId: (j['camera_id'] as num?)?.toInt() ?? 0,
    preset: j['preset'] as String? ?? '',
    note: j['note'] as String? ?? '',
    to: [for (final t in (j['to'] as List? ?? const [])) t as String],
    method: j['method'] as String? ?? 'POST',
    url: j['url'] as String? ?? '',
    relay: j['relay'] as String? ?? '',
    seconds: (j['seconds'] as num?)?.toInt() ?? 5,
    chat: j['chat'] as String? ?? 'teams',
    groups: [for (final g in (j['groups'] as List? ?? const [])) g as String],
    view: j['view'] as String? ?? '',
    body: j['body'] as String? ?? '',
    headers: {
      for (final e in ((j['headers'] as Map?) ?? const {}).entries)
        e.key as String: e.value as String,
    },
    integrationId: (j['integration_id'] as num?)?.toInt() ?? 0,
    topic: j['topic'] as String? ?? '',
    pointId: (j['point_id'] as num?)?.toInt() ?? 0,
    state: j['state'] as String? ?? 'active',
    popup: j['popup'] == true,
    message: j['message'] as String? ?? '',
    priority: switch (j['priority']) {
      final num p when p >= 1 && p <= 4 => p.toInt(),
      _ => 0,
    },
    kinds: [for (final k in (j['kinds'] as List? ?? const [])) k as String],
  );

  Map<String, dynamic> toJson() => switch (type) {
    'ptz_preset' => {'type': type, 'camera_id': cameraId, 'preset': preset},
    'bookmark' || 'sound' => {'type': type, 'note': note},
    'email' => {
      'type': type,
      'to': to,
      if (groups.isNotEmpty) 'groups': groups,
    },
    'view' => {'type': type, 'view': view},
    'reboot' || 'ptz_home' => {'type': type, 'camera_id': cameraId},
    'ack_alarm' => {
      'type': type,
      'camera_id': cameraId,
      if (kinds.isNotEmpty) 'kinds': kinds,
    },
    'http' => {
      'type': type,
      'method': method,
      'url': url,
      if (method != 'GET' && body.isNotEmpty) 'body': body,
      if (headers.isNotEmpty) 'headers': headers,
    },
    'mqtt' => {
      'type': type,
      'integration_id': integrationId,
      'topic': topic,
      'body': body,
    },
    'record' => {'type': type, 'camera_id': cameraId, 'seconds': seconds},
    'set_point' => {'type': type, 'point_id': pointId, 'state': state},
    'relay' => {
      'type': type,
      'camera_id': cameraId,
      'relay': relay,
      'seconds': seconds,
    },
    'alarm' => {
      'type': type,
      'camera_id': cameraId,
      'note': note,
      if (popup) 'popup': true,
      if (popup && message.isNotEmpty) 'message': message,
      if (priority >= 1 && priority <= 4) 'priority': priority,
    },
    'popup' => {'type': type, 'camera_id': cameraId, 'note': note},
    'chat' => {'type': type, 'chat': chat, 'url': url, 'note': note},
    _ => {'type': type},
  };
}

/// The email server rules send through.
class MailSettings {
  const MailSettings({
    this.host = '',
    this.port = 587,
    this.security = 'starttls',
    this.username = '',
    this.passwordSet = false,
    this.from = '',
  });

  final String host;
  final int port;

  /// starttls, tls or none.
  final String security;
  final String username;
  final bool passwordSet;
  final String from;

  bool get configured => host.isNotEmpty && from.isNotEmpty;

  factory MailSettings.fromJson(Map<String, dynamic> j) => MailSettings(
    host: j['host'] as String? ?? '',
    port: (j['port'] as num?)?.toInt() ?? 587,
    security: j['security'] as String? ?? 'starttls',
    username: j['username'] as String? ?? '',
    passwordSet: j['password_set'] as bool? ?? false,
    from: j['from'] as String? ?? '',
  );

  /// The server the password goes to, written as servers after 0.19.0
  /// compare it: they send a saved password only to the host, port and
  /// security it was typed for.
  String get serverKey =>
      '${endpointKey(_joinHostPort(host.trim(), '$port'))} $security';
}

/// [address] written one way, as servers after 0.19.0 compare where a
/// saved password or key would go: the host in small letters without a
/// trailing dot, and [defaultPort] when no port is written. The same
/// server typed differently then counts as the same; another port does
/// not.
String endpointKey(String address, [String defaultPort = '']) {
  final a = address.trim();
  var (host, port) =
      _splitHostPort(a) ??
      (a.replaceAll(RegExp(r'^[\[\]]+|[\[\]]+$'), ''), defaultPort);
  host = host.toLowerCase();
  if (host.endsWith('.')) host = host.substring(0, host.length - 1);
  return _joinHostPort(host, port);
}

/// A relay's [address] as servers after 0.19.0 compare it: without
/// https:// or a trailing slash, on port 443 unless another is written.
String relayKey(String address) {
  var a = address.trim();
  if (a.startsWith('https://')) a = a.substring('https://'.length);
  if (a.endsWith('/')) a = a.substring(0, a.length - 1);
  return a.isEmpty ? '' : endpointKey(a, '443');
}

/// Splits host:port as Go's net.SplitHostPort does, or null where it
/// fails, such as for a host without a port.
(String, String)? _splitHostPort(String hostport) {
  final i = hostport.lastIndexOf(':');
  if (i < 0) return null;
  String host;
  var j = 0, k = 0;
  if (hostport.startsWith('[')) {
    final end = hostport.indexOf(']');
    if (end < 0 || end + 1 != i) return null;
    host = hostport.substring(1, end);
    j = 1;
    k = end + 1;
  } else {
    host = hostport.substring(0, i);
    if (host.contains(':')) return null;
  }
  if (hostport.indexOf('[', j) >= 0 || hostport.indexOf(']', k) >= 0) {
    return null;
  }
  return (host, hostport.substring(i + 1));
}

String _joinHostPort(String host, String port) =>
    host.contains(':') ? '[$host]:$port' : '$host:$port';

/// The kinds of access control system, as the app names them.
const accessKindLabels = {
  'push': 'Sends events with a token',
  '2n': '2N intercom or access unit',
  'net2': 'Paxton Net2',
  'acm': 'Avigilon ACM',
};

/// How the server is doing with a system it connects to.
class AccessStatus {
  const AccessStatus({
    this.connected = false,
    this.since,
    this.error = '',
    this.info = '',
    this.lastEventAt,
  });

  final bool connected;
  final DateTime? since;
  final String error;

  /// What the system is, such as its model and firmware.
  final String info;

  /// When it last reported a door event since the server started; null
  /// before one (and from servers before 0.19).
  final DateTime? lastEventAt;

  factory AccessStatus.fromJson(Map<String, dynamic> j) => AccessStatus(
    connected: j['connected'] as bool? ?? false,
    since: DateTime.tryParse(j['since'] as String? ?? '')?.toLocal(),
    error: j['error'] as String? ?? '',
    info: j['info'] as String? ?? '',
    lastEventAt: DateTime.tryParse(j['last_event_at'] as String? ?? '')
        ?.toLocal(),
  );
}

/// An access control system: one that sends door events to the server
/// with a token, or one the server connects to with an integration user.
class AccessSystem {
  const AccessSystem({
    required this.id,
    required this.name,
    this.kind = 'push',
    this.token = '',
    this.lastSeen,
    this.address = '',
    this.username = '',
    this.passwordSet = false,
    this.clientId = '',
    this.disabled = false,
    this.status,
    this.silentMinutes = 0,
    this.watchesSilence = true,
  });

  final int id;
  final String name;

  /// push, 2n, net2 or acm.
  final String kind;

  /// For a system that sends its events: how often, in minutes, it must
  /// send something (an event or a heartbeat) before System health says
  /// it has gone quiet; 0 for no check. Always 0 for the kinds the server
  /// connects to, as it watches the connection itself.
  final int silentMinutes;

  /// Whether the server can expect messages every so often: false for
  /// servers before the check, which leave [silentMinutes] out.
  final bool watchesSilence;

  /// The longest [silentMinutes] can be: a week.
  static const maxSilentMinutes = 7 * 24 * 60;

  /// Only set when the system was just added or given a new token.
  final String token;

  /// When the system last sent an event or the server last reached it.
  final DateTime? lastSeen;

  /// Where the server reaches a connected system, and as whom.
  final String address;
  final String username;
  final bool passwordSet;

  /// The API licence's client ID (Paxton Net2).
  final String clientId;

  /// The server does not connect to it while it is turned off.
  final bool disabled;
  final AccessStatus? status;

  /// Whether the server connects to the system itself.
  bool get connected => kind != 'push';

  factory AccessSystem.fromJson(Map<String, dynamic> j) => AccessSystem(
    id: (j['id'] as num).toInt(),
    name: j['name'] as String? ?? '',
    kind: j['kind'] as String? ?? 'push',
    token: j['token'] as String? ?? '',
    lastSeen: DateTime.tryParse(j['last_seen'] as String? ?? '')?.toLocal(),
    address: j['address'] as String? ?? '',
    username: j['username'] as String? ?? '',
    passwordSet: j['password_set'] as bool? ?? false,
    clientId: j['client_id'] as String? ?? '',
    disabled: j['disabled'] as bool? ?? false,
    status: j['status'] == null
        ? null
        : AccessStatus.fromJson(j['status'] as Map<String, dynamic>),
    silentMinutes: (j['silent_minutes'] as num?)?.toInt() ?? 0,
    watchesSilence: j['silent_minutes'] is num,
  );
}

/// What a test connection to an access control system found.
class AccessTestResult {
  const AccessTestResult({required this.info, this.doors = const []});

  final String info;

  /// The doors, by name, with whether the server can open each.
  final List<({String id, String name, bool canOpen})> doors;

  factory AccessTestResult.fromJson(Map<String, dynamic> j) => AccessTestResult(
    info: j['info'] as String? ?? '',
    doors: [
      for (final d in (j['doors'] as List? ?? const []))
        (
          id: (d as Map<String, dynamic>)['id'] as String? ?? '',
          name: d['name'] as String? ?? '',
          canOpen: d['can_open'] as bool? ?? false,
        ),
    ],
  );
}

/// What happened at a door, as the app names it.
const doorEventLabels = {
  'granted': 'Access granted',
  'denied': 'Access denied',
  'forced': 'Door forced open',
  'held': 'Door held open',
  'opened': 'Door opened',
  'closed': 'Door closed',
  'unlocked': 'Unlocked from the app',
};

/// Door events that are alarms.
const doorAlarmEvents = {'denied', 'forced', 'held'};

String doorEventLabel(String kind) => doorEventLabels[kind] ?? kind;

/// Something that happened at a door.
class DoorEvent {
  const DoorEvent({
    required this.id,
    required this.doorId,
    required this.kind,
    required this.at,
    this.person = '',
    this.credential = '',
  });

  final int id;
  final int doorId;
  final String kind;
  final DateTime at;
  final String person;
  final String credential;

  bool get isAlarm => doorAlarmEvents.contains(kind);

  factory DoorEvent.fromJson(Map<String, dynamic> j) => DoorEvent(
    id: (j['id'] as num).toInt(),
    doorId: (j['door_id'] as num?)?.toInt() ?? 0,
    kind: j['kind'] as String? ?? '',
    at:
        DateTime.tryParse(j['at'] as String? ?? '')?.toLocal() ??
        DateTime.now(),
    person: j['person'] as String? ?? '',
    credential: j['credential'] as String? ?? '',
  );
}

/// A door of an access control system, with the cameras that watch it.
class Door {
  const Door({
    required this.id,
    required this.systemId,
    required this.externalId,
    required this.name,
    this.cameras = const [],
    this.unlockSet = false,
    this.canOpen = false,
    this.last,
  });

  final int id;
  final int systemId;

  /// The door's id in the access control system.
  final String externalId;
  final String name;
  final List<int> cameras;

  /// Whether the door has an unlock address.
  final bool unlockSet;

  /// Whether the door can be opened from the app: through its unlock
  /// address or the system the server connects to.
  final bool canOpen;
  final DoorEvent? last;

  factory Door.fromJson(Map<String, dynamic> j) => Door(
    id: (j['id'] as num).toInt(),
    systemId: (j['system_id'] as num?)?.toInt() ?? 0,
    externalId: j['external_id'] as String? ?? '',
    name: j['name'] as String? ?? '',
    cameras: [
      for (final c in (j['cameras'] as List? ?? const [])) (c as num).toInt(),
    ],
    unlockSet: j['unlock_set'] as bool? ?? false,
    canOpen: j['can_open'] as bool? ?? (j['unlock_set'] as bool? ?? false),
    last: j['last_event'] == null
        ? null
        : DoorEvent.fromJson(j['last_event'] as Map<String, dynamic>),
  );
}

/// A person or vehicle the server's analytics followed through a camera's
/// view, for searching footage.
class SeenObject {
  const SeenObject({
    required this.id,
    required this.cameraId,
    required this.kind,
    required this.started,
    required this.ended,
    this.objectClass = '',
    this.colour = '',
    this.upper = '',
    this.lower = '',
    this.carrying = const [],
    this.match = 0,
    this.labels = const [],
  });

  final int id, cameraId;

  /// The taught classes it matches, by ID.
  final List<int> labels;

  /// How well it matched a free-text or look-alike search, 0 to 1.
  final double match;

  /// person or vehicle.
  final String kind;

  /// The detector's class: person, car, truck, bus, motorcycle or bicycle.
  final String objectClass;
  final DateTime started, ended;
  final String colour, upper, lower;
  final List<String> carrying;

  /// What it was, in words, such as "Red car" or "Person, blue top,
  /// backpack".
  String get description {
    final what = switch (objectClass) {
      'truck' => 'van or truck',
      'motorcycle' => 'motorbike',
      'person' || '' => kind,
      _ => objectClass,
    };
    final parts = <String>[
      colour.isEmpty ? what : '$colour $what',
      if (upper.isNotEmpty) '$upper top',
      if (lower.isNotEmpty) '$lower bottoms',
      ...carrying,
    ];
    final s = parts.join(', ');
    return s.isEmpty ? s : s[0].toUpperCase() + s.substring(1);
  }

  factory SeenObject.fromJson(Map<String, dynamic> j) => SeenObject(
    id: (j['id'] as num?)?.toInt() ?? 0,
    cameraId: (j['camera_id'] as num?)?.toInt() ?? 0,
    kind: j['kind'] as String? ?? '',
    objectClass: j['class'] as String? ?? '',
    started:
        DateTime.tryParse(j['started_at'] as String? ?? '')?.toLocal() ??
        DateTime.now(),
    ended:
        DateTime.tryParse(j['ended_at'] as String? ?? '')?.toLocal() ??
        DateTime.now(),
    colour: j['colour'] as String? ?? '',
    upper: j['upper'] as String? ?? '',
    lower: j['lower'] as String? ?? '',
    carrying: [for (final c in (j['carrying'] as List? ?? const [])) '$c'],
    match: (j['match'] as num?)?.toDouble() ?? 0,
    labels: [
      for (final l in (j['labels'] as List? ?? const [])) (l as num).toInt(),
    ],
  );
}

/// Something users taught the search to recognise from example
/// pictures, such as "hi-vis vest".
class TaughtClass {
  const TaughtClass({
    required this.id,
    required this.name,
    this.kind = '',
    this.positives = const [],
    this.negatives = const [],
    this.accuracy = 0,
    this.matches = 0,
    this.by = '',
  });

  final int id;
  final String name;

  /// person, vehicle, or empty for either.
  final String kind;

  /// The pictures picked as examples of it, and of what it isn't.
  final List<int> positives, negatives;

  /// The share of the examples it gets right, 0 to 1.
  final double accuracy;

  /// How many people or vehicles match it.
  final int matches;
  final String by;

  factory TaughtClass.fromJson(Map<String, dynamic> j) => TaughtClass(
    id: (j['id'] as num?)?.toInt() ?? 0,
    name: j['name'] as String? ?? '',
    kind: j['kind'] as String? ?? '',
    positives: [
      for (final v in (j['positives'] as List? ?? const [])) (v as num).toInt(),
    ],
    negatives: [
      for (final v in (j['negatives'] as List? ?? const [])) (v as num).toInt(),
    ],
    accuracy: (j['accuracy'] as num?)?.toDouble() ?? 0,
    matches: (j['matches'] as num?)?.toInt() ?? 0,
    by: j['by'] as String? ?? '',
  );
}

/// The answer to a footage search.
class ObjectResults {
  const ObjectResults({
    this.objects = const [],
    this.understood = '',
    this.ignored = const [],
    this.freeText = false,
    this.ranked = false,
  });

  final List<SeenObject> objects;

  /// Whether the server can search in free text (its model is ready).
  final bool freeText;

  /// Whether the results are best match first rather than newest first.
  final bool ranked;

  /// What the server searched for, in words, such as "red cars".
  final String understood;

  /// Words the server did not understand.
  final List<String> ignored;
}

/// Whether free-text footage search is ready on the server.
class SearchModelStatus {
  const SearchModelStatus({
    this.state = 'off',
    this.done = 0,
    this.total = 0,
    this.error = '',
    this.indexed = 0,
    this.waiting = 0,
  });

  /// off (the server can't run it), missing, downloading, loading, ready
  /// or failed.
  final String state;
  final int done, total;
  final String error;

  /// Pictures the model has looked at, and pictures waiting.
  final int indexed, waiting;

  bool get busy => state == 'downloading' || state == 'loading';

  factory SearchModelStatus.fromJson(Map<String, dynamic> j) {
    int n(Object? v) => (v as num?)?.toInt() ?? 0;
    return SearchModelStatus(
      state: j['state'] as String? ?? 'off',
      done: n(j['done']),
      total: n(j['total']),
      error: j['error'] as String? ?? '',
      indexed: n(j['indexed']),
      waiting: n(j['waiting']),
    );
  }
}

/// How the server is reached from outside the site through a relay.
class RemoteAccess {
  const RemoteAccess({
    this.address = '',
    this.joinKeySet = false,
    this.siteId = '',
    this.appAddress = '',
    this.waiting = 0,
    this.connectedAt,
    this.error = '',
    this.defaultRelay = '',
    this.pairLink = '',
    this.relayAdmin = '',
    this.pending = false,
    this.match = '',
  });

  /// The relay, as host or host:port; empty when remote access is off.
  final String address;
  final bool joinKeySet;
  final String siteId;

  /// What people type in the app to connect from anywhere.
  final String appAddress;

  /// Links open and ready at the relay; more than 0 means it is reachable.
  final int waiting;
  final DateTime? connectedAt;
  final String error;

  /// The relay the server offers when remote access is turned on.
  final String defaultRelay;

  /// What the server's QR code holds, for the app to add the site.
  final String pairLink;

  /// The relay's admin page, where its owner approves servers.
  final String relayAdmin;

  /// The relay is waiting for its owner to approve this server; [match] is
  /// the code shown next to it there.
  final bool pending;
  final String match;

  bool get enabled => address.isNotEmpty;
  bool get online => enabled && waiting > 0;

  factory RemoteAccess.fromJson(Map<String, dynamic> j) {
    final s = j['status'] as Map<String, dynamic>? ?? const {};
    final at = s['connected_at'] as String?;
    return RemoteAccess(
      address: j['address'] as String? ?? '',
      joinKeySet: j['join_key_set'] as bool? ?? false,
      siteId: j['site_id'] as String? ?? '',
      appAddress: j['app_address'] as String? ?? '',
      waiting: (s['waiting'] as num?)?.toInt() ?? 0,
      connectedAt: at == null ? null : DateTime.tryParse(at)?.toLocal(),
      error: s['error'] as String? ?? '',
      defaultRelay: j['default_relay'] as String? ?? '',
      pairLink: j['pair_link'] as String? ?? '',
      relayAdmin: j['relay_admin'] as String? ?? '',
      pending: s['pending'] as bool? ?? false,
      match: s['match'] as String? ?? '',
    );
  }
}

/// A line pattern for a panel's printer output.
class LinePattern {
  const LinePattern({
    required this.match,
    required this.action,
    this.kind = '',
  });

  /// A regular expression; its group "point" (or loop and device, or zone)
  /// names the detector.
  final String match;

  /// active, normal, fault or reset.
  final String action;
  final String kind;

  factory LinePattern.fromJson(Map<String, dynamic> j) => LinePattern(
    match: j['match'] as String? ?? '',
    action: j['action'] as String? ?? 'active',
    kind: j['kind'] as String? ?? '',
  );

  Map<String, dynamic> toJson() => {
    'match': match,
    'action': action,
    if (kind.isNotEmpty) 'kind': kind,
  };
}

/// A link to another system that reports points: a fire or intruder panel
/// through an IP serial converter, an MQTT broker, or HTTP calls.
class Integration {
  const Integration({
    this.id = 0,
    required this.type,
    required this.name,
    this.enabled = true,
    this.address = '',
    this.tls = false,
    this.username = '',
    this.passwordSet = false,
    this.topics = const [],
    this.publish = '',
    this.patterns = const [],
    this.kind = 'other',
    this.token = '',
    this.connected,
    this.since,
    this.error = '',
    this.lines = const [],
    this.silentMinutes = 0,
    this.lastMessageAt,
  });

  final int id;

  /// serial, mqtt or http.
  final String type;
  final String name;
  final bool enabled;
  final String address;
  final bool tls;
  final String username;
  final bool passwordSet;
  final List<String> topics;
  final String publish;
  final List<LinePattern> patterns;
  final String kind;

  /// Shown once for HTTP integrations, when made or replaced.
  final String token;

  /// Whether it is connected now; null when it isn't running.
  final bool? connected;
  final DateTime? since;
  final String error;

  /// The last lines a panel sent, newest last.
  final List<String> lines;

  /// How often it must send something, in minutes: quiet for longer, it
  /// shows as silent in System health. 0 for no check, and on servers
  /// older than 0.19.
  final int silentMinutes;

  /// The last time it sent something; null before the first message.
  final DateTime? lastMessageAt;

  /// The longest [silentMinutes] can be: a week.
  static const maxSilentMinutes = 7 * 24 * 60;

  factory Integration.fromJson(Map<String, dynamic> j) {
    final c = j['config'] as Map<String, dynamic>? ?? const {};
    final st = j['status'] as Map<String, dynamic>?;
    final since = st?['since'] as String?;
    return Integration(
      id: (j['id'] as num?)?.toInt() ?? 0,
      type: j['type'] as String? ?? '',
      name: j['name'] as String? ?? '',
      enabled: j['enabled'] as bool? ?? false,
      address: c['address'] as String? ?? '',
      tls: c['tls'] as bool? ?? false,
      username: c['username'] as String? ?? '',
      passwordSet: c['password_set'] as bool? ?? false,
      topics: [for (final t in c['topics'] as List? ?? const []) t as String],
      publish: c['publish'] as String? ?? '',
      patterns: [
        for (final p in c['patterns'] as List? ?? const [])
          LinePattern.fromJson(p as Map<String, dynamic>),
      ],
      kind: c['kind'] as String? ?? 'other',
      token: j['token'] as String? ?? '',
      connected: st?['connected'] as bool?,
      since: since == null ? null : DateTime.tryParse(since)?.toLocal(),
      error: st?['error'] as String? ?? '',
      lines: [for (final l in st?['lines'] as List? ?? const []) l as String],
      silentMinutes: c['silent_minutes'] is num
          ? (c['silent_minutes'] as num).toInt()
          : 0,
      lastMessageAt: _lastMessage(st?['last_message_at'], j['last_message_at']),
    );
  }

  /// The later of the live time, which is exact but only since the server
  /// started, and the saved one, which is kept across restarts but saved
  /// at most once a minute.
  static DateTime? _lastMessage(Object? live, Object? saved) {
    DateTime? read(Object? v) =>
        v is String ? DateTime.tryParse(v)?.toLocal() : null;
    final a = read(live), b = read(saved);
    if (a == null || b == null) return a ?? b;
    return a.isAfter(b) ? a : b;
  }

  /// The body for saving it; an empty [password] keeps the saved one.
  Map<String, dynamic> toJson({String password = ''}) => {
    'type': type,
    'name': name,
    'enabled': enabled,
    'config': {
      'address': address,
      'tls': tls,
      'username': username,
      'password': password,
      'topics': topics,
      'publish': publish,
      'patterns': [for (final p in patterns) p.toJson()],
      'kind': kind,
      // Every save sends it, as the server replaces the whole config.
      'silent_minutes': silentMinutes,
    },
  };
}

/// One detector, zone or input reported by an integration.
class Point {
  const Point({
    required this.id,
    required this.integrationId,
    required this.key,
    required this.name,
    required this.kind,
    this.cameras = const [],
    this.state = 'normal',
    this.text = '',
    this.changed,
  });

  final int id;
  final int integrationId;
  final String key;
  final String name;
  final String kind;
  final List<int> cameras;

  /// normal, active or fault.
  final String state;
  final String text;
  final DateTime? changed;

  bool get active => state == 'active';
  bool get fault => state == 'fault';

  factory Point.fromJson(Map<String, dynamic> j) => Point(
    id: (j['id'] as num?)?.toInt() ?? (j['point_id'] as num?)?.toInt() ?? 0,
    integrationId: (j['integration_id'] as num?)?.toInt() ?? 0,
    key: j['key'] as String? ?? '',
    name: j['name'] as String? ?? '',
    kind: j['kind'] as String? ?? 'other',
    cameras: [
      for (final c in j['cameras'] as List? ?? const []) (c as num).toInt(),
    ],
    state: j['state'] as String? ?? 'normal',
    text: j['text'] as String? ?? '',
    changed: DateTime.tryParse(j['changed_at'] as String? ?? '')?.toLocal(),
  );
}

/// The lowest and highest value a camera setting takes.
class SettingRange {
  const SettingRange(this.min, this.max);
  final double min, max;

  static SettingRange? fromJson(Object? j) {
    if (j is! Map) return null;
    final lo = (j['min'] as num?)?.toDouble();
    final hi = (j['max'] as num?)?.toDouble();
    return lo == null || hi == null || hi <= lo ? null : SettingRange(lo, hi);
  }
}

/// A camera's picture settings. A null number or empty mode is one the
/// camera does not offer; in a change, one to leave as it is.
class PictureSettings {
  const PictureSettings({
    this.brightness,
    this.contrast,
    this.saturation,
    this.sharpness,
    this.irCut = '',
    this.wdr = '',
    this.wdrLevel,
    this.backlight = '',
    this.exposure = '',
    this.focus = '',
    this.whiteBalance = '',
    this.stabilization = '',
    this.defog = '',
    this.tone = '',
    this.noiseReduction,
  });

  final double? brightness, contrast, saturation, sharpness, wdrLevel;

  /// Day/night filter: ON (day), OFF (night) or AUTO.
  final String irCut;

  /// Wide dynamic range and backlight compensation: ON or OFF.
  final String wdr, backlight;

  /// Exposure, auto focus and white balance modes: AUTO or MANUAL.
  final String exposure, focus, whiteBalance;

  /// Image stabilisation, defog and tone compensation: OFF, ON or AUTO.
  final String stabilization, defog, tone;

  /// Noise reduction, from 0 to 1.
  final double? noiseReduction;

  factory PictureSettings.fromJson(Map<String, dynamic> j) => PictureSettings(
    brightness: (j['brightness'] as num?)?.toDouble(),
    contrast: (j['contrast'] as num?)?.toDouble(),
    saturation: (j['saturation'] as num?)?.toDouble(),
    sharpness: (j['sharpness'] as num?)?.toDouble(),
    irCut: j['ir_cut'] as String? ?? '',
    wdr: j['wdr'] as String? ?? '',
    wdrLevel: (j['wdr_level'] as num?)?.toDouble(),
    backlight: j['backlight'] as String? ?? '',
    exposure: j['exposure'] as String? ?? '',
    focus: j['focus'] as String? ?? '',
    whiteBalance: j['white_balance'] as String? ?? '',
    stabilization: j['stabilization'] as String? ?? '',
    defog: j['defog'] as String? ?? '',
    tone: j['tone'] as String? ?? '',
    noiseReduction: (j['noise_reduction'] as num?)?.toDouble(),
  );

  Map<String, dynamic> toJson() => {
    'brightness': ?brightness,
    'contrast': ?contrast,
    'saturation': ?saturation,
    'sharpness': ?sharpness,
    if (irCut.isNotEmpty) 'ir_cut': irCut,
    if (wdr.isNotEmpty) 'wdr': wdr,
    'wdr_level': ?wdrLevel,
    if (backlight.isNotEmpty) 'backlight': backlight,
    if (exposure.isNotEmpty) 'exposure': exposure,
    if (focus.isNotEmpty) 'focus': focus,
    if (whiteBalance.isNotEmpty) 'white_balance': whiteBalance,
    if (stabilization.isNotEmpty) 'stabilization': stabilization,
    if (defog.isNotEmpty) 'defog': defog,
    if (tone.isNotEmpty) 'tone': tone,
    'noise_reduction': ?noiseReduction,
  };
}

/// Which picture settings a camera offers, and their ranges.
class PictureOptions {
  const PictureOptions({
    this.brightness,
    this.contrast,
    this.saturation,
    this.sharpness,
    this.wdrLevel,
    this.irCut = const [],
    this.wdr = const [],
    this.backlight = const [],
    this.exposure = const [],
    this.focus = const [],
    this.whiteBalance = const [],
    this.stabilization = const [],
    this.defog = const [],
    this.tone = const [],
    this.noiseReduction,
  });

  final SettingRange? brightness, contrast, saturation, sharpness, wdrLevel;
  final SettingRange? noiseReduction;
  final List<String> irCut, wdr, backlight;
  final List<String> exposure, focus, whiteBalance, stabilization, defog, tone;

  static List<String> _list(Object? j) => [
    for (final s in (j as List? ?? const [])) s as String,
  ];

  factory PictureOptions.fromJson(Map<String, dynamic> j) => PictureOptions(
    brightness: SettingRange.fromJson(j['brightness']),
    contrast: SettingRange.fromJson(j['contrast']),
    saturation: SettingRange.fromJson(j['saturation']),
    sharpness: SettingRange.fromJson(j['sharpness']),
    wdrLevel: SettingRange.fromJson(j['wdr_level']),
    irCut: _list(j['ir_cut']),
    wdr: _list(j['wdr']),
    backlight: _list(j['backlight']),
    exposure: _list(j['exposure']),
    focus: _list(j['focus']),
    whiteBalance: _list(j['white_balance']),
    stabilization: _list(j['stabilization']),
    defog: _list(j['defog']),
    tone: _list(j['tone']),
    noiseReduction: SettingRange.fromJson(j['noise_reduction']),
  );
}

/// What a camera offers for its lens, picture rotation and IR lamp.
class CameraLens {
  const CameraLens({
    this.focusMove = '',
    this.focusAuto = false,
    this.rotate = '',
    this.degree = 0,
    this.rotateModes = const [],
    this.degrees = const [],
    this.rotateReboot = false,
    this.rotateProblem = '',
    this.irLamp = const [],
  });

  /// How the focus moves by hand: "continuous", "relative" or "" (not at
  /// all).
  final String focusMove;

  /// True when the camera can focus by itself.
  final bool focusAuto;

  /// The rotation mode (OFF, ON or AUTO) and how far it is turned.
  final String rotate;
  final int degree;
  final List<String> rotateModes;
  final List<int> degrees;

  /// True when the camera restarts to turn its picture.
  final bool rotateReboot;

  /// Why the camera's own rotation is not offered, in a sentence; empty
  /// when it is.
  final String rotateProblem;

  /// [rotateProblem] for a camera whose settings could not be read.
  static const unreadable = 'Could not read the camera\'s rotation.';

  /// IR lamp states it can be set to: On, Off, Auto.
  final List<String> irLamp;

  bool get canFocus => focusMove.isNotEmpty || focusAuto;

  /// True when the camera can turn its own picture.
  bool get canRotate => rotateModes.contains('ON');

  /// True when the camera can choose how to turn its picture itself.
  bool get canRotateAuto => rotateModes.contains('AUTO');

  /// True when the camera offers any rotation of its own: turned by an
  /// angle, or as it chooses.
  bool get offersRotation => canRotate || canRotateAuto;

  /// The angles the camera turns its picture by, from 1 to 359. ONVIF
  /// says ON without a list of angles means half way round, so that is
  /// 180 (the server says so too; this is in case one doesn't).
  List<int> get rotateDegrees {
    final list = {
      for (final d in degrees)
        if (d > 0 && d < 360) d,
    }.toList()..sort();
    return list.isEmpty && canRotate ? const [180] : list;
  }

  /// How far the picture is turned now, 0 when not. ON without an angle
  /// is 180, as ONVIF has it.
  int get turned => rotate != 'ON'
      ? 0
      : degree > 0 && degree < 360
      ? degree
      : 180;

  /// The same, turned [rotate] (OFF, ON or AUTO) by [degree].
  CameraLens rotated(String rotate, int degree) => CameraLens(
    focusMove: focusMove,
    focusAuto: focusAuto,
    rotate: rotate,
    degree: degree,
    rotateModes: rotateModes,
    degrees: degrees,
    rotateReboot: rotateReboot,
    rotateProblem: rotateProblem,
    irLamp: irLamp,
  );

  factory CameraLens.fromJson(Map<String, dynamic> j) => CameraLens(
    focusMove: j['focus_move'] as String? ?? '',
    focusAuto: j['focus_auto'] as bool? ?? false,
    rotate: (j['rotate'] as String? ?? '').toUpperCase(),
    degree: (j['degree'] as num?)?.toInt() ?? 0,
    rotateModes: [
      for (final s in (j['rotate_modes'] as List? ?? const []))
        (s as String).toUpperCase(),
    ],
    degrees: [
      for (final d in (j['degrees'] as List? ?? const [])) (d as num).toInt(),
    ],
    rotateReboot: j['rotate_reboot'] as bool? ?? false,
    rotateProblem: j['rotate_problem'] as String? ?? '',
    irLamp: [for (final s in (j['ir_lamp'] as List? ?? const [])) s as String],
  );
}

/// One video stream's encoder settings and what the camera allows.
class StreamSettings {
  const StreamSettings({
    required this.token,
    required this.name,
    required this.encoding,
    required this.width,
    required this.height,
    required this.frameRate,
    required this.bitrate,
    this.gop = 0,
    this.quality,
    this.sizes = const [],
    this.frameRates,
    this.gops,
    this.bitrates,
    this.qualities,
  });

  final String token, name, encoding;
  final int width, height, frameRate, bitrate, gop;

  /// The camera's own image quality level, within [qualities]; null when
  /// it does not say.
  final double? quality;
  final List<(int, int)> sizes;
  final SettingRange? frameRates, gops, bitrates, qualities;

  /// The largest picture the camera offers for this stream.
  (int, int) get fullSize => [
    ...sizes,
    (width, height),
  ].reduce((a, b) => a.$1 * a.$2 >= b.$1 * b.$2 ? a : b);

  factory StreamSettings.fromJson(Map<String, dynamic> j) {
    final o = (j['options'] as Map?)?.cast<String, dynamic>() ?? const {};
    return StreamSettings(
      token: j['token'] as String? ?? '',
      name: j['name'] as String? ?? '',
      encoding: j['encoding'] as String? ?? '',
      width: (j['width'] as num?)?.toInt() ?? 0,
      height: (j['height'] as num?)?.toInt() ?? 0,
      frameRate: (j['frame_rate'] as num?)?.toInt() ?? 0,
      bitrate: (j['bitrate_kbps'] as num?)?.toInt() ?? 0,
      gop: (j['gop'] as num?)?.toInt() ?? 0,
      quality: (j['quality'] as num?)?.toDouble(),
      sizes: [
        for (final s in (o['sizes'] as List? ?? const []))
          (((s as Map)['width'] as num).toInt(), (s['height'] as num).toInt()),
      ],
      frameRates: SettingRange.fromJson(o['frame_rate']),
      gops: SettingRange.fromJson(o['gop']),
      bitrates: SettingRange.fromJson(o['bitrate_kbps']),
      qualities: SettingRange.fromJson(o['quality']),
    );
  }
}

/// A camera's own settings, read from the camera; each part has an error
/// of its own, as many cameras offer only one.
class CameraDeviceSettings {
  const CameraDeviceSettings({
    this.webPage = '',
    this.picture,
    this.pictureOptions = const PictureOptions(),
    this.pictureError = '',
    this.streams = const [],
    this.streamsError = '',
    this.lens = const CameraLens(),
  });

  final String webPage;

  /// Lens focus, rotation and IR lamp; empty when the camera has none.
  final CameraLens lens;
  final PictureSettings? picture;
  final PictureOptions pictureOptions;
  final String pictureError;
  final List<StreamSettings> streams;
  final String streamsError;

  /// The same settings with [lens] in place of the camera's.
  CameraDeviceSettings withLens(CameraLens lens) => CameraDeviceSettings(
    webPage: webPage,
    picture: picture,
    pictureOptions: pictureOptions,
    pictureError: pictureError,
    streams: streams,
    streamsError: streamsError,
    lens: lens,
  );

  factory CameraDeviceSettings.fromJson(Map<String, dynamic> j) =>
      CameraDeviceSettings(
        webPage: j['web_page'] as String? ?? '',
        picture: j['picture'] is Map
            ? PictureSettings.fromJson(
                (j['picture'] as Map).cast<String, dynamic>(),
              )
            : null,
        pictureOptions: j['picture_options'] is Map
            ? PictureOptions.fromJson(
                (j['picture_options'] as Map).cast<String, dynamic>(),
              )
            : const PictureOptions(),
        pictureError: j['picture_error'] as String? ?? '',
        streams: [
          for (final s in (j['streams'] as List? ?? const []))
            StreamSettings.fromJson((s as Map).cast<String, dynamic>()),
        ],
        streamsError: j['streams_error'] as String? ?? '',
        // The server leaves the lens out when it could not read it at
        // all, such as when the camera can't be reached.
        lens: j['lens'] is Map
            ? CameraLens.fromJson((j['lens'] as Map).cast<String, dynamic>())
            : const CameraLens(rotateProblem: CameraLens.unreadable),
      );
}

/// A box around one thing in a training picture: its class and x0, y0,
/// x1, y1 as fractions of the picture.
class TrainingBox {
  const TrainingBox(this.label, this.box);

  final String label;
  final Rect box;

  factory TrainingBox.fromJson(Map<String, dynamic> j) {
    final b = [
      for (final v in (j['box'] as List? ?? const [0, 0, 0, 0]))
        (v as num).toDouble(),
    ];
    return TrainingBox(
      j['class'] as String? ?? '',
      Rect.fromLTRB(b[0], b[1], b[2], b[3]),
    );
  }

  Map<String, dynamic> toJson() => {
    'class': label,
    'box': [box.left, box.top, box.right, box.bottom],
  };
}

/// A camera picture with boxes drawn around things, for training the
/// site detector.
class TrainingPicture {
  const TrainingPicture({
    required this.id,
    this.cameraId = 0,
    this.width = 0,
    this.height = 0,
    this.boxes = const [],
    this.by = '',
    this.created,
  });

  final int id, cameraId, width, height;
  final List<TrainingBox> boxes;
  final String by;
  final DateTime? created;

  factory TrainingPicture.fromJson(Map<String, dynamic> j) => TrainingPicture(
    id: (j['id'] as num?)?.toInt() ?? 0,
    cameraId: (j['camera_id'] as num?)?.toInt() ?? 0,
    width: (j['width'] as num?)?.toInt() ?? 0,
    height: (j['height'] as num?)?.toInt() ?? 0,
    boxes: [
      for (final b in (j['boxes'] as List? ?? const []))
        TrainingBox.fromJson(b as Map<String, dynamic>),
    ],
    by: j['by'] as String? ?? '',
    created: DateTime.tryParse(j['created_at'] as String? ?? '')?.toLocal(),
  );
}

/// The training pictures, and how many boxes each class has.
class TrainingSet {
  const TrainingSet({this.pictures = const [], this.classes = const {}});

  final List<TrainingPicture> pictures;
  final Map<String, int> classes;
}

/// Whether a detector trained on the site's own pictures is installed.
class SiteDetector {
  const SiteDetector({
    this.installed = false,
    this.classes = const [],
    this.pictures = 0,
    this.map50 = 0,
    this.trained,
    this.engine = '',
    this.error = '',
  });

  final bool installed;
  final List<String> classes;
  final int pictures;

  /// How well it found things in the pictures kept back to check it, 0
  /// to 1.
  final double map50;
  final DateTime? trained;
  final String engine, error;

  factory SiteDetector.fromJson(Map<String, dynamic> j) {
    final info = j['info'] as Map<String, dynamic>? ?? const {};
    return SiteDetector(
      installed: j['installed'] as bool? ?? false,
      classes: [for (final c in (info['classes'] as List? ?? const [])) '$c'],
      pictures: (info['pictures'] as num?)?.toInt() ?? 0,
      map50: (info['map50'] as num?)?.toDouble() ?? 0,
      trained: DateTime.tryParse(info['trained_at'] as String? ?? '')
          ?.toLocal(),
      engine: j['engine'] as String? ?? '',
      error: j['error'] as String? ?? '',
    );
  }
}

/// A named list of people rules can email, such as "Monitoring".
class EmailGroup {
  const EmailGroup({required this.name, this.to = const []});

  final String name;
  final List<String> to;

  factory EmailGroup.fromJson(Map<String, dynamic> j) => EmailGroup(
    name: j['name'] as String? ?? '',
    to: [for (final t in (j['to'] as List? ?? const [])) t as String],
  );

  Map<String, dynamic> toJson() => {'name': name, 'to': to};
}

/// How long event history is kept: alarms with their notes, door events,
/// external data and the footage search index. Servers before 0.19 have
/// no such setting.
class HistorySettings {
  const HistorySettings({
    this.retentionDays = 0,
    this.keptDays = 365,
    this.defaultRetentionDays = 365,
    this.minRetentionDays = 7,
    this.maxRetentionDays = 3660,
    this.siteLogs = false,
  });

  /// Days history is kept; 0 keeps it as long as the video.
  final int retentionDays;

  /// Days it is kept now: a camera that keeps its events' video longer
  /// keeps their alarms as long. 0 while such a camera keeps video until
  /// the disk is full.
  final int keptDays;

  /// How long it is kept, following the video, while video is kept until
  /// the disk needs the space.
  final int defaultRetentionDays;
  final int minRetentionDays, maxRetentionDays;

  /// Whether the site logs' server and device entries go with event
  /// history (servers after 0.21; older ones have no site logs).
  final bool siteLogs;

  bool get followsVideo => retentionDays == 0;

  /// What is wrong with keeping history [days] days, in words, or null.
  String? problem(int days) =>
      days == 0 || (days >= minRetentionDays && days <= maxRetentionDays)
      ? null
      : 'Keep it for $minRetentionDays to $maxRetentionDays days.';

  factory HistorySettings.fromJson(Map<String, dynamic> j) {
    int read(String key, int fallback) =>
        j[key] is num ? (j[key] as num).toInt() : fallback;
    return HistorySettings(
      retentionDays: read('retention_days', 0),
      keptDays: read('kept_days', 365),
      defaultRetentionDays: read('default_retention_days', 365),
      minRetentionDays: read('min_retention_days', 7),
      maxRetentionDays: read('max_retention_days', 3660),
      siteLogs: j['site_logs'] == true,
    );
  }
}

/// What a settings backup holds.
class BackupManifest {
  const BackupManifest({
    required this.created,
    this.version = '',
    this.host = '',
    this.cameras = 0,
    this.users = 0,
    this.rules = 0,
  });

  final DateTime created;
  final String version, host;
  final int cameras, users, rules;

  factory BackupManifest.fromJson(Map<String, dynamic> j) => BackupManifest(
    created:
        DateTime.tryParse(j['created'] as String? ?? '')?.toLocal() ??
        DateTime.fromMillisecondsSinceEpoch(0),
    version: j['version'] as String? ?? '',
    host: j['host'] as String? ?? '',
    cameras: (j['cameras'] as num?)?.toInt() ?? 0,
    users: (j['users'] as num?)?.toInt() ?? 0,
    rules: (j['rules'] as num?)?.toInt() ?? 0,
  );
}

/// One of a camera's network ports.
class NetworkPort {
  const NetworkPort({
    this.name = '',
    this.mac = '',
    this.ipv4 = '',
    this.dhcp = false,
  });

  final String name, mac, ipv4;
  final bool dhcp;

  factory NetworkPort.fromJson(Map<String, dynamic> j) => NetworkPort(
    name: j['name'] as String? ?? '',
    mac: j['mac'] as String? ?? '',
    ipv4: j['ipv4'] as String? ?? '',
    dhcp: j['dhcp'] as bool? ?? false,
  );
}

/// How the server reaches a camera, read live from it.
class DeviceDetails {
  const DeviceDetails({
    required this.cameraId,
    this.address = '',
    this.secure = false,
    this.network = const [],
    this.error = '',
  });

  final int cameraId;
  final String address;

  /// True when the server talks to the camera over HTTPS.
  final bool secure;
  final List<NetworkPort> network;

  /// Why the camera could not be read; empty when it could.
  final String error;

  String get mac =>
      network.map((n) => n.mac).where((m) => m.isNotEmpty).firstOrNull ?? '';

  factory DeviceDetails.fromJson(Map<String, dynamic> j) => DeviceDetails(
    cameraId: (j['camera_id'] as num?)?.toInt() ?? 0,
    address: j['address'] as String? ?? '',
    secure: j['secure'] as bool? ?? false,
    network: [
      for (final n in (j['network'] as List? ?? const []))
        NetworkPort.fromJson((n as Map).cast<String, dynamic>()),
    ],
    error: j['error'] as String? ?? '',
  );
}

/// A button in live view that runs a rule.
class ActionButton {
  const ActionButton({
    required this.id,
    required this.name,
    this.cameras = const [],
  });

  final int id;
  final String name;

  /// The camera tiles that show it; empty means a site-wide button.
  final List<int> cameras;

  bool get siteWide => cameras.isEmpty;

  factory ActionButton.fromJson(Map<String, dynamic> j) => ActionButton(
    id: (j['id'] as num?)?.toInt() ?? 0,
    name: j['name'] as String? ?? '',
    cameras: [
      for (final c in (j['cameras'] as List? ?? const [])) (c as num).toInt(),
    ],
  );
}

/// A record of external data, such as a number plate read or a till
/// receipt, linked to cameras and a time.
class DataRecord {
  const DataRecord({
    required this.id,
    required this.at,
    required this.text,
    this.sourceId = 0,
    this.source = '',
    this.fields = const {},
    this.cameras = const [],
  });

  final int id, sourceId;
  final String source, text;
  final DateTime at;
  final Map<String, String> fields;
  final List<int> cameras;

  factory DataRecord.fromJson(Map<String, dynamic> j) => DataRecord(
    id: (j['id'] as num?)?.toInt() ?? 0,
    sourceId: (j['source_id'] as num?)?.toInt() ?? 0,
    source: j['source'] as String? ?? '',
    at:
        DateTime.tryParse(j['at'] as String? ?? '')?.toLocal() ??
        DateTime.now(),
    text: j['text'] as String? ?? '',
    fields: {
      for (final e in ((j['fields'] as Map?) ?? const {}).entries)
        e.key as String: '${e.value}',
    },
    cameras: [
      for (final c in (j['cameras'] as List? ?? const [])) (c as num).toInt(),
    ],
  );
}

/// A system that sends data: an HTTP integration.
class DataSource {
  const DataSource({required this.id, required this.name});

  final int id;
  final String name;

  factory DataSource.fromJson(Map<String, dynamic> j) => DataSource(
    id: (j['id'] as num?)?.toInt() ?? 0,
    name: j['name'] as String? ?? '',
  );
}

/// A disk a new server can record onto.
class Volume {
  const Volume({
    required this.path,
    this.label = '',
    this.total = 0,
    this.free = 0,
    this.folder = '',
    this.system = false,
  });

  final String path, label;
  final int total, free;

  /// The recordings folder suggested on it; empty on the system disk,
  /// where recordings stay in the server's data folder.
  final String folder;
  final bool system;

  factory Volume.fromJson(Map<String, dynamic> j) => Volume(
    path: j['path'] as String? ?? '',
    label: j['label'] as String? ?? '',
    total: (j['total'] as num?)?.toInt() ?? 0,
    free: (j['free'] as num?)?.toInt() ?? 0,
    folder: j['folder'] as String? ?? '',
    system: j['system'] as bool? ?? false,
  );
}

/// What a server says before its first-run setup.
class SetupInfo {
  const SetupInfo({
    required this.needed,
    this.thisComputer = false,
    this.host = '',
    this.version = '',
    this.volumes = const [],
    this.recordings = '',
    this.recordingsFixed = false,
  });

  /// True until the first account exists.
  final bool needed;

  /// The app runs on the server computer, so no setup code is needed.
  final bool thisComputer;
  final String host, version;
  final List<Volume> volumes;

  /// Where recordings go now; empty means the server's data folder.
  final String recordings;

  /// The installer chose the recordings folder; setup can't change it.
  final bool recordingsFixed;

  factory SetupInfo.fromJson(Map<String, dynamic> j) => SetupInfo(
    needed: j['needed'] as bool? ?? false,
    thisComputer: j['this_computer'] as bool? ?? false,
    host: j['host'] as String? ?? '',
    version: j['version'] as String? ?? '',
    volumes: [
      for (final v in (j['volumes'] as List? ?? const []))
        Volume.fromJson(v as Map<String, dynamic>),
    ],
    recordings: j['recordings'] as String? ?? '',
    recordingsFixed: j['recordings_fixed'] as bool? ?? false,
  );
}

/// The result of a first-run setup: the new admin, signed in.
class SetupResult {
  const SetupResult(this.user, {this.restarting = false});
  final User user;

  /// The server restarts to record onto the disk picked.
  final bool restarting;
}

/// Limits that keep live video from overloading the server or its network.
class StreamLimits {
  const StreamLimits({
    this.maxOutboundMbps = 0,
    this.maxStreamsPerUser = 0,
    this.maxViewersPerStream = 0,
  });

  /// Live video the server sends out in all; 0 means no limit.
  final double maxOutboundMbps;

  /// Streams one user may watch at once, on all devices; 0 means no limit.
  final int maxStreamsPerUser;

  /// Viewers of any one camera stream; 0 means no limit.
  final int maxViewersPerStream;

  factory StreamLimits.fromJson(Map<String, dynamic> j) => StreamLimits(
    maxOutboundMbps: (j['max_outbound_mbps'] as num?)?.toDouble() ?? 0,
    maxStreamsPerUser: (j['max_streams_per_user'] as num?)?.toInt() ?? 0,
    maxViewersPerStream: (j['max_viewers_per_stream'] as num?)?.toInt() ?? 0,
  );

  Map<String, dynamic> toJson() => {
    'max_outbound_mbps': maxOutboundMbps,
    'max_streams_per_user': maxStreamsPerUser,
    'max_viewers_per_stream': maxViewersPerStream,
  };
}

/// How busy live video is, the limits, and how cameras are reached.
class StreamingInfo {
  const StreamingInfo({
    required this.limits,
    this.available = false,
    this.inboundMbps = 0,
    this.outboundMbps = 0,
    this.viewers = 0,
    this.cameraPulls = 0,
    this.perUser = const {},
    this.cameras = 0,
    this.controlEncrypted = 0,
    this.videoEncrypted = 0,
  });

  final StreamLimits limits;

  /// False when the server has no media server running.
  final bool available;

  /// Video coming in from cameras, once per stream however many watch.
  final double inboundMbps;

  /// Live video going out to apps.
  final double outboundMbps;
  final int viewers;

  /// Camera streams the server is pulling now.
  final int cameraPulls;

  /// Live streams each user is watching.
  final Map<String, int> perUser;
  final int cameras;
  final int controlEncrypted;
  final int videoEncrypted;

  factory StreamingInfo.fromJson(Map<String, dynamic> j) {
    final load = (j['load'] as Map?)?.cast<String, dynamic>() ?? const {};
    final enc = (j['encryption'] as Map?)?.cast<String, dynamic>() ?? const {};
    return StreamingInfo(
      limits: StreamLimits.fromJson(
        (j['limits'] as Map?)?.cast<String, dynamic>() ?? const {},
      ),
      available: j['available'] as bool? ?? false,
      inboundMbps: (load['inbound_mbps'] as num?)?.toDouble() ?? 0,
      outboundMbps: (load['outbound_mbps'] as num?)?.toDouble() ?? 0,
      viewers: (load['viewers'] as num?)?.toInt() ?? 0,
      cameraPulls: (load['camera_pulls'] as num?)?.toInt() ?? 0,
      perUser: {
        for (final e in ((load['per_user'] as Map?) ?? const {}).entries)
          e.key as String: (e.value as num).toInt(),
      },
      cameras: (enc['cameras'] as num?)?.toInt() ?? 0,
      controlEncrypted: (enc['control_encrypted'] as num?)?.toInt() ?? 0,
      videoEncrypted: (enc['video_encrypted'] as num?)?.toInt() ?? 0,
    );
  }
}

/// A camera's IP settings, read from and written to the camera.
class CameraNetworkSettings {
  const CameraNetworkSettings({
    this.interface = '',
    this.name = '',
    this.mac = '',
    this.dhcp = false,
    this.address = '',
    this.prefix = 24,
    this.gateway = '',
    this.dnsFromDhcp = false,
    this.dns = const [],
    this.httpPort = 0,
    this.httpsPort = 0,
    this.rtspPort = 0,
  });

  final String interface, name, mac;

  /// True when the camera asks the network (DHCP) for its address.
  final bool dhcp;
  final String address;

  /// The subnet as a prefix length: 24 is 255.255.255.0.
  final int prefix;
  final String gateway;
  final bool dnsFromDhcp;
  final List<String> dns;

  /// 0 when the camera did not say, or the protocol is off.
  final int httpPort, httpsPort, rtspPort;

  CameraNetworkSettings copyWith({
    bool? dhcp,
    String? address,
    int? prefix,
    String? gateway,
    bool? dnsFromDhcp,
    List<String>? dns,
    int? httpPort,
    int? httpsPort,
    int? rtspPort,
  }) => CameraNetworkSettings(
    interface: interface,
    name: name,
    mac: mac,
    dhcp: dhcp ?? this.dhcp,
    address: address ?? this.address,
    prefix: prefix ?? this.prefix,
    gateway: gateway ?? this.gateway,
    dnsFromDhcp: dnsFromDhcp ?? this.dnsFromDhcp,
    dns: dns ?? this.dns,
    httpPort: httpPort ?? this.httpPort,
    httpsPort: httpsPort ?? this.httpsPort,
    rtspPort: rtspPort ?? this.rtspPort,
  );

  factory CameraNetworkSettings.fromJson(Map<String, dynamic> j) =>
      CameraNetworkSettings(
        interface: j['interface'] as String? ?? '',
        name: j['name'] as String? ?? '',
        mac: j['mac'] as String? ?? '',
        dhcp: j['dhcp'] as bool? ?? false,
        address: j['address'] as String? ?? '',
        prefix: (j['prefix'] as num?)?.toInt() ?? 0,
        gateway: j['gateway'] as String? ?? '',
        dnsFromDhcp: j['dns_from_dhcp'] as bool? ?? false,
        dns: [for (final d in j['dns'] as List? ?? const []) '$d'],
        httpPort: (j['http_port'] as num?)?.toInt() ?? 0,
        httpsPort: (j['https_port'] as num?)?.toInt() ?? 0,
        rtspPort: (j['rtsp_port'] as num?)?.toInt() ?? 0,
      );

  Map<String, dynamic> toJson() => {
    'interface': interface,
    'dhcp': dhcp,
    'address': address,
    'prefix': prefix,
    'gateway': gateway,
    'dns_from_dhcp': dnsFromDhcp,
    'dns': dns,
    'http_port': httpPort,
    'https_port': httpsPort,
    'rtsp_port': rtspPort,
  };
}

/// How the server is getting on finding a camera after its network
/// settings changed.
class NetworkMove {
  const NetworkMove({
    required this.state,
    this.address = '',
    this.message = '',
  });

  /// waiting, done or lost.
  final String state;
  final String address;
  final String message;

  factory NetworkMove.fromJson(Map<String, dynamic> j) => NetworkMove(
    state: j['state'] as String? ?? '',
    address: j['address'] as String? ?? '',
    message: j['message'] as String? ?? '',
  );
}

/// A camera's network settings as the server read them.
class CameraNetworkReply {
  const CameraNetworkReply({this.settings, this.error = '', this.move});

  /// Null when the camera could not be read; [error] says why.
  final CameraNetworkSettings? settings;
  final String error;
  final NetworkMove? move;

  factory CameraNetworkReply.fromJson(Map<String, dynamic> j) =>
      CameraNetworkReply(
        settings: j['settings'] is Map
            ? CameraNetworkSettings.fromJson(
                (j['settings'] as Map).cast<String, dynamic>(),
              )
            : null,
        error: j['error'] as String? ?? '',
        move: j['move'] is Map
            ? NetworkMove.fromJson((j['move'] as Map).cast<String, dynamic>())
            : null,
      );
}

/// What happened when new network settings were sent.
class NetworkChange {
  const NetworkChange({
    required this.moving,
    this.address = '',
    this.reboot = false,
  });

  /// True when the server is now looking for the camera at its new
  /// address or ports.
  final bool moving;
  final String address;

  /// True when the camera restarts to use the settings.
  final bool reboot;

  factory NetworkChange.fromJson(Map<String, dynamic> j) => NetworkChange(
    moving: j['status'] == 'moving',
    address: j['address'] as String? ?? '',
    reboot: j['reboot'] as bool? ?? false,
  );
}

/// The subnet masks offered for a prefix length, 255.255.255.0 for 24.
String prefixToMask(int prefix) {
  final p = prefix.clamp(0, 32);
  final bits = p == 0 ? 0 : (0xFFFFFFFF << (32 - p)) & 0xFFFFFFFF;
  return [
    (bits >> 24) & 255,
    (bits >> 16) & 255,
    (bits >> 8) & 255,
    bits & 255,
  ].join('.');
}

/// The prefix length of a subnet mask such as 255.255.255.0, or null when
/// it is not a mask.
int? maskToPrefix(String mask) {
  final parts = mask.trim().split('.');
  if (parts.length != 4) return null;
  var bits = 0;
  for (final p in parts) {
    final n = int.tryParse(p);
    if (n == null || n < 0 || n > 255) return null;
    bits = (bits << 8) | n;
  }
  var prefix = 0;
  while (prefix < 32 && bits & (1 << (31 - prefix)) != 0) {
    prefix++;
  }
  // The rest must be zero: 255.0.255.0 is no mask.
  final rest = prefix == 32 ? 0 : bits & ((1 << (32 - prefix)) - 1);
  return rest == 0 ? prefix : null;
}

/// Something the server's analytics outlined on a camera's latest
/// picture: a person, a vehicle, what moved, or a site model's class.
class LiveBox {
  const LiveBox({required this.kind, required this.box, this.score = 0});

  final String kind;

  /// Left, top, right and bottom as fractions of the picture.
  final Rect box;
  final double score;

  factory LiveBox.fromJson(Map<String, dynamic> j) {
    final b = [
      for (final v in (j['box'] as List? ?? const [])) (v as num).toDouble(),
    ];
    return LiveBox(
      kind: j['kind'] as String? ?? '',
      score: (j['score'] as num?)?.toDouble() ?? 0,
      box: b.length == 4 ? Rect.fromLTRB(b[0], b[1], b[2], b[3]) : Rect.zero,
    );
  }

  /// How it is labelled on the video.
  String get label => switch (kind) {
    'person' => 'Person',
    'vehicle' => 'Vehicle',
    'motion' => 'Motion',
    _ => kind.isEmpty ? 'Object' : kind[0].toUpperCase() + kind.substring(1),
  };
}

/// The latest analytics outlines of each camera, by camera id.
Map<int, List<LiveBox>> liveBoxesFromJson(Map<String, dynamic> j) {
  final out = <int, List<LiveBox>>{};
  for (final e in ((j['cameras'] as Map?) ?? const {}).entries) {
    final id = int.tryParse('${e.key}');
    if (id == null) continue;
    // Only people, vehicles and other analytics objects are outlined.
    // Servers up to 0.24 also outlined what moved.
    out[id] = [
      for (final b in ((e.value as Map)['boxes'] as List? ?? const []))
        LiveBox.fromJson((b as Map).cast<String, dynamic>()),
    ].where((b) => b.kind != 'motion').toList();
  }
  return out;
}

/// The longest incident title, summary, outcome and note the server
/// takes, in characters.
const incidentTitleMax = 200;
const incidentSummaryMax = 5000;
const incidentOutcomeMax = 2000;
const incidentNoteMax = 2000;

DateTime? _incidentTime(Object? v) =>
    v is String ? DateTime.tryParse(v)?.toLocal() : null;

int _incidentInt(Object? v) => v is num ? v.toInt() : 0;

String _incidentText(Object? v) => v is String ? v : '';

Map<String, dynamic>? _incidentMap(Object? v) =>
    v is Map ? v.cast<String, dynamic>() : null;

/// An investigation: the alarms, clips, bookmarks, exports and notes about
/// one event, with someone in charge of it, a status and, once closed, how
/// it ended. Incidents are kept until an admin deletes them. Servers from
/// 0.19 keep them.
class Incident {
  const Incident({
    required this.id,
    required this.title,
    required this.created,
    required this.updated,
    this.status = 'open',
    this.priority = 2,
    this.owner = '',
    this.createdBy = '',
    this.closed,
    this.closedBy = '',
    this.summary = '',
    this.outcome = '',
    this.itemCount = 0,
    this.items = const [],
  });

  final int id;
  final String title;

  /// "open" or "closed".
  final String status;

  /// 1 (low) to 4 (critical), on the same scale as alarms.
  final int priority;

  /// Who is in charge of it; at first whoever opened it.
  final String owner;
  final String createdBy;
  final DateTime created;

  /// The last change to it or to what it holds.
  final DateTime updated;

  /// When it was closed and by whom; null and empty while open.
  final DateTime? closed;
  final String closedBy;

  /// What it is about; may be empty, may run over several lines.
  final String summary;

  /// How it ended. Kept when the incident is opened again.
  final String outcome;

  /// How many items the user may see in it.
  final int itemCount;

  /// What it holds, oldest first. Only a single incident read from the
  /// server carries them.
  final List<IncidentItem> items;

  bool get isOpen => status != 'closed';

  factory Incident.fromJson(Map<String, dynamic> j) {
    final created = _incidentTime(j['created_at']) ?? DateTime.now();
    final items = [
      for (final i in j['items'] as List? ?? const [])
        // Kinds a newer server may add, that this app can't show, are
        // left out.
        if (_incidentMap(i) case final m?) ?IncidentItem.tryParse(m),
    ];
    final p = _incidentInt(j['priority']);
    return Incident(
      id: _incidentInt(j['id']),
      title: _incidentText(j['title']),
      status: j['status'] == 'closed' ? 'closed' : 'open',
      priority: p < 1 ? 2 : (p > 4 ? 4 : p),
      owner: _incidentText(j['owner']),
      createdBy: _incidentText(j['created_by']),
      created: created,
      updated: _incidentTime(j['updated_at']) ?? created,
      closed: _incidentTime(j['closed_at']),
      closedBy: _incidentText(j['closed_by']),
      summary: _incidentText(j['summary']),
      outcome: _incidentText(j['outcome']),
      itemCount: j['item_count'] is num
          ? _incidentInt(j['item_count'])
          : items.length,
      items: items,
    );
  }
}

/// What an incident can hold.
enum IncidentItemType {
  alarm('alarm', 'Alarm'),
  bookmark('bookmark', 'Bookmark'),
  export('export', 'Export'),
  clip('clip', 'Clip'),
  note('note', 'Note');

  const IncidentItemType(this.wire, this.label);
  final String wire, label;

  static IncidentItemType? parse(Object? v) {
    for (final t in values) {
      if (t.wire == v) return t;
    }
    return null;
  }
}

/// A stretch of one camera's recordings, to play.
typedef IncidentVideo = ({int cameraId, DateTime start, DateTime? end});

/// One thing in an incident: an alarm, a bookmark, an export, a clip or a
/// note, with who added it.
class IncidentItem {
  const IncidentItem({
    required this.id,
    required this.type,
    required this.at,
    required this.added,
    this.incidentId = 0,
    this.refId = 0,
    this.cameraId = 0,
    this.cameraName = '',
    this.end,
    this.text = '',
    this.addedBy = '',
    this.bookmarkId = 0,
    this.alarm,
    this.bookmark,
    this.export,
  });

  final int id, incidentId;
  final IncidentItemType type;

  /// The alarm, bookmark or export it is about; 0 for clips and notes.
  final int refId;

  /// The camera it is about, 0 for notes and alarms with no camera, and
  /// the camera's name (empty when the server did not say).
  final int cameraId;
  final String cameraName;

  /// When it happened, and until when (null for notes and alarms still
  /// going).
  final DateTime at;
  final DateTime? end;

  /// A note's words; for the other kinds, a comment written when it was
  /// added (empty for none).
  final String text;
  final String addedBy;
  final DateTime added;

  /// The bookmark the server made to keep an alarm's or a clip's video;
  /// 0 for none.
  final int bookmarkId;

  /// The alarm, with its notes, for alarm items.
  final Alarm? alarm;

  /// The bookmark, for bookmark items.
  final Bookmark? bookmark;

  /// The export, with its SHA-256, for export items.
  final ExportRecord? export;

  /// The recording to play for it, or null for notes and items with no
  /// camera.
  IncidentVideo? get video {
    switch (type) {
      case IncidentItemType.note:
        return null;
      case IncidentItemType.bookmark:
        final b = bookmark;
        if (b != null && b.cameraId != 0) {
          return (cameraId: b.cameraId, start: b.start, end: b.end);
        }
      case IncidentItemType.export:
        final e = export;
        if (e != null && e.cameraId != 0) {
          return (
            cameraId: e.cameraId,
            start: e.start.toLocal(),
            end: e.end.toLocal(),
          );
        }
      case IncidentItemType.alarm:
        final a = alarm;
        if (cameraId == 0 && a != null && a.cameraId != 0) {
          return (cameraId: a.cameraId, start: a.started, end: a.ended);
        }
      case IncidentItemType.clip:
        break;
    }
    return cameraId == 0 ? null : (cameraId: cameraId, start: at, end: end);
  }

  /// Read from the server's answer; null for kinds this app does not know.
  static IncidentItem? tryParse(Map<String, dynamic> j) {
    final type = IncidentItemType.parse(j['type']);
    if (type == null) return null;
    final added = _incidentTime(j['added_at']) ?? DateTime.now();
    ExportRecord? export;
    if (_incidentMap(j['export']) case final m?) {
      try {
        export = ExportRecord.fromJson(m);
      } catch (_) {
        // An export record with missing times: its hash is still shown.
        export = null;
      }
    }
    return IncidentItem(
      id: _incidentInt(j['id']),
      incidentId: _incidentInt(j['incident_id']),
      type: type,
      refId: _incidentInt(j['ref_id']),
      cameraId: _incidentInt(j['camera_id']),
      cameraName: _incidentText(j['camera_name']),
      at: _incidentTime(j['at']) ?? added,
      end: _incidentTime(j['end_at']),
      text: _incidentText(j['text']),
      addedBy: _incidentText(j['added_by']),
      added: added,
      bookmarkId: _incidentInt(j['bookmark_id']),
      alarm: switch (_incidentMap(j['alarm'])) {
        final m? => Alarm.fromJson(m),
        null => null,
      },
      bookmark: switch (_incidentMap(j['bookmark'])) {
        final m? => Bookmark.fromJson(m),
        null => null,
      },
      export: export,
    );
  }

  factory IncidentItem.fromJson(Map<String, dynamic> j) =>
      tryParse(j) ??
      (throw FormatException('Unknown incident item type: ${j['type']}'));
}

/// Something to add to an incident.
class NewIncidentItem {
  const NewIncidentItem._(
    this.type, {
    this.refId = 0,
    this.cameraId = 0,
    this.start,
    this.end,
    this.sha256 = '',
    this.text = '',
  });

  /// An alarm, by its id.
  const NewIncidentItem.alarm(int id, {String comment = ''})
    : this._(IncidentItemType.alarm, refId: id, text: comment);

  /// A bookmark, by its id.
  const NewIncidentItem.bookmark(int id, {String comment = ''})
    : this._(IncidentItemType.bookmark, refId: id, text: comment);

  /// An exported file, by its SHA-256.
  const NewIncidentItem.export(String sha256, {String comment = ''})
    : this._(IncidentItemType.export, sha256: sha256, text: comment);

  /// A stretch of a camera's recordings: 1 second to 24 hours.
  const NewIncidentItem.clip(
    int cameraId,
    DateTime start,
    DateTime end, {
    String comment = '',
  }) : this._(
         IncidentItemType.clip,
         cameraId: cameraId,
         start: start,
         end: end,
         text: comment,
       );

  /// A note, written now.
  const NewIncidentItem.note(String text)
    : this._(IncidentItemType.note, text: text);

  final IncidentItemType type;
  final int refId, cameraId;
  final DateTime? start, end;
  final String sha256, text;

  /// What it is, for messages: "the alarm", "the clip".
  String get name => 'the ${type.label.toLowerCase()}';

  Map<String, dynamic> toJson() => {
    'type': type.wire,
    if (type == IncidentItemType.alarm || type == IncidentItemType.bookmark)
      'ref_id': refId,
    if (type == IncidentItemType.export) 'sha256': sha256.trim(),
    if (type == IncidentItemType.clip) ...{
      'camera_id': cameraId,
      'at': start!.toUtc().toIso8601String(),
      'end_at': end!.toUtc().toIso8601String(),
    },
    if (text.trim().isNotEmpty) 'text': text.trim(),
  };
}

/// Whether operators can talk through a camera's speaker.
class TalkInfo {
  const TalkInfo({
    required this.supported,
    this.codec = '',
    this.talking = '',
    this.error = '',
  });

  factory TalkInfo.fromJson(Map<String, dynamic> j) => TalkInfo(
    supported: j['supported'] == true,
    codec: j['codec'] as String? ?? '',
    talking: j['talking'] as String? ?? '',
    error: j['error'] as String? ?? '',
  );

  final bool supported;

  /// "PCMU" or "PCMA".
  final String codec;

  /// Who is talking on the camera now, or "".
  final String talking;

  /// Why the camera can't take sound, when it can't.
  final String error;
}
