/// Which events each operator wants brought to their attention. Every
/// event is still recorded and searchable; these choices only decide what
/// the Event monitor, the Focus page and alerts show to this user. They
/// are kept on the server, so they follow the user to every device.
library;

/// How loudly an event reaches the operator, quietest first.
enum EventLevel {
  /// Kept in history and search only.
  log('log', 'Log only', 'Kept in history and search, nothing on screen'),

  /// Listed in the Event monitor and coloured on Focus.
  show('show', 'Show', 'Listed in the Event monitor and on Focus'),

  /// Also plays an alert sound.
  sound('sound', 'Sound', 'Shown, with an alert sound'),

  /// Also brings the camera up on screen.
  popup('popup', 'Pop up', 'Shown with a sound, and the camera opens');

  const EventLevel(this.wire, this.label, this.about);
  final String wire, label, about;

  static EventLevel parse(String? s, [EventLevel fallback = EventLevel.show]) {
    for (final l in values) {
      if (l.wire == s) return l;
    }
    return fallback;
  }

  bool get visible => index >= EventLevel.show.index;
  bool get audible => index >= EventLevel.sound.index;
}

/// How urgent a kind of event usually is, 1 (low) to 4 (critical). From
/// 0.19 the server sets each alarm's priority, which admins can change
/// per kind; this is its built-in default, for older servers.
int eventPriority(String kind) => switch (kind) {
  'motion' => 1,
  'fire' || 'smoke' || 'heat' || 'call_point' || 'panic' || 'manual' => 4,
  'tamper' ||
  'door_forced' ||
  'intruder' ||
  'sprinkler' ||
  'input' ||
  'rule' => 3,
  _ => 2,
};

const priorityLabels = {1: 'Low', 2: 'Normal', 3: 'High', 4: 'Critical'};

/// The "Show at least" choices: value, label.
const minPriorityChoices = [
  (0, 'Everything'),
  (2, 'Hide low priority (raw motion)'),
  (3, 'High and critical only'),
  (4, 'Critical only'),
];

/// Event kinds as the settings list them, in groups.
const eventKindGroups = <(String, List<String>)>[
  ('Activity in view', ['motion', 'person', 'vehicle', 'object']),
  (
    'Enhanced analytics',
    ['line_crossing', 'intrusion', 'loitering', 'crowd', 'left_object'],
  ),
  ('Camera alarms', ['tamper', 'input', 'offline', 'manual', 'rule']),
  ('Doors', ['door_forced', 'door_held', 'access_denied']),
  (
    'Alarm panels and detectors',
    [
      'fire',
      'smoke',
      'heat',
      'call_point',
      'sprinkler',
      'panic',
      'intruder',
      'pir',
      'contact',
      'fault',
      'technical',
    ],
  ),
];

/// One user's (or one role's) choices.
class EventPrefs {
  const EventPrefs({
    this.kinds = const {},
    this.other = EventLevel.show,
    this.cameras = const {},
    this.groups = const {},
    this.minPriority = 0,
  });

  /// Level by event kind; kinds not listed use [other].
  final Map<String, EventLevel> kinds;
  final EventLevel other;

  /// Cameras and camera groups to hear from; both empty means all.
  /// Events not tied to a camera are not limited by them.
  final Set<int> cameras;
  final Set<String> groups;

  /// Events below this priority are only logged; 0 keeps all.
  final int minPriority;

  bool get allCameras => cameras.isEmpty && groups.isEmpty;

  /// Whether events from the camera [cameraId] in [group] reach this user
  /// at all: it is picked, its group is, or every camera is.
  bool hears(int cameraId, String group) =>
      allCameras ||
      cameras.contains(cameraId) ||
      (group.isNotEmpty && groups.contains(group));

  EventLevel levelFor(String kind) => kinds[kind] ?? other;

  /// How an event of [kind] on a camera (0 for none) in [group] reaches
  /// this user. [priority] is the event's own, as the server set it; the
  /// kind's usual priority stands in when it is not known.
  EventLevel levelOf(
    String kind, {
    int cameraId = 0,
    String group = '',
    int? priority,
  }) {
    if ((priority ?? eventPriority(kind)) < minPriority) return EventLevel.log;
    if (cameraId != 0 && !hears(cameraId, group)) return EventLevel.log;
    return levelFor(kind);
  }

  EventPrefs copyWith({
    Map<String, EventLevel>? kinds,
    EventLevel? other,
    Set<int>? cameras,
    Set<String>? groups,
    int? minPriority,
  }) => EventPrefs(
    kinds: kinds ?? this.kinds,
    other: other ?? this.other,
    cameras: cameras ?? this.cameras,
    groups: groups ?? this.groups,
    minPriority: minPriority ?? this.minPriority,
  );

  /// The same choices with one kind at [level].
  EventPrefs withKind(String kind, EventLevel level) =>
      copyWith(kinds: {...kinds, kind: level});

  factory EventPrefs.fromJson(Map<String, dynamic> j) => EventPrefs(
    kinds: {
      for (final e in ((j['kinds'] as Map?) ?? const {}).entries)
        '${e.key}': EventLevel.parse('${e.value}'),
    },
    other: EventLevel.parse(j['other'] as String?),
    cameras: {
      for (final c in (j['cameras'] as List?) ?? const [])
        if (c is num) c.toInt(),
    },
    groups: {for (final g in (j['groups'] as List?) ?? const []) '$g'},
    minPriority: (j['min_priority'] as num?)?.toInt() ?? 0,
  );

  Map<String, dynamic> toJson() => {
    'kinds': {for (final e in kinds.entries) e.key: e.value.wire},
    'other': other.wire,
    'cameras': cameras.toList()..sort(),
    'groups': groups.toList()..sort(),
    'min_priority': minPriority,
  };

  @override
  bool operator ==(Object other) =>
      other is EventPrefs &&
      other.other == this.other &&
      other.minPriority == minPriority &&
      _sameSet(other.cameras, cameras) &&
      _sameSet(other.groups, groups) &&
      other.kinds.length == kinds.length &&
      kinds.entries.every((e) => other.kinds[e.key] == e.value);

  @override
  int get hashCode => Object.hash(other, minPriority, kinds.length);
}

bool _sameSet<T>(Set<T> a, Set<T> b) =>
    a.length == b.length && a.containsAll(b);

/// The server's built-in default, for servers that keep no choices:
/// raw motion is logged only, detections listed, alarms sound, and
/// life-safety and operator alarms pop up.
const builtInEventPrefs = EventPrefs(
  kinds: {
    'motion': EventLevel.log,
    'person': EventLevel.show,
    'vehicle': EventLevel.show,
    'object': EventLevel.show,
    'line_crossing': EventLevel.show,
    'intrusion': EventLevel.sound,
    'loitering': EventLevel.show,
    'crowd': EventLevel.show,
    'left_object': EventLevel.sound,
    'tamper': EventLevel.sound,
    'input': EventLevel.sound,
    'door_forced': EventLevel.sound,
    'door_held': EventLevel.show,
    'access_denied': EventLevel.show,
    'rule': EventLevel.sound,
    'manual': EventLevel.popup,
    'fire': EventLevel.popup,
    'smoke': EventLevel.popup,
    'heat': EventLevel.popup,
    'call_point': EventLevel.popup,
    'sprinkler': EventLevel.sound,
    'panic': EventLevel.popup,
    'intruder': EventLevel.sound,
    'pir': EventLevel.show,
    'contact': EventLevel.show,
    'fault': EventLevel.show,
    'technical': EventLevel.show,
    'offline': EventLevel.show,
  },
);

/// Ready-made starting points.
final eventPresets = <(String, String, EventPrefs)>[
  (
    'Alarms only',
    'Nothing from motion or detections; alarms sound',
    EventPrefs(
      kinds: {
        ...builtInEventPrefs.kinds,
        for (final k in ['motion', 'person', 'vehicle', 'object'])
          k: EventLevel.log,
      },
    ),
  ),
  ('Balanced', 'Detections listed, raw motion logged only', builtInEventPrefs),
  (
    'Everything',
    'Every event listed, motion included',
    EventPrefs(
      kinds: {
        for (final e in builtInEventPrefs.kinds.entries)
          e.key: e.value == EventLevel.log ? EventLevel.show : e.value,
      },
    ),
  ),
];

/// Where a user's choices come from.
enum PrefsOrigin {
  mine('Your own choices'),
  role('Your role\'s default, set by an admin'),
  builtIn('The standard default');

  const PrefsOrigin(this.label);
  final String label;

  static PrefsOrigin parse(String? s) => switch (s) {
    'mine' => PrefsOrigin.mine,
    'role' => PrefsOrigin.role,
    _ => PrefsOrigin.builtIn,
  };
}

/// A user's choices as the server returned them.
class MyEventPrefs {
  const MyEventPrefs({
    required this.prefs,
    required this.origin,
    required this.roleDefault,
  });

  final EventPrefs prefs;
  final PrefsOrigin origin;

  /// What "Reset to default" goes back to.
  final EventPrefs roleDefault;

  factory MyEventPrefs.fromJson(Map<String, dynamic> j) {
    final prefs = EventPrefs.fromJson(
      (j['prefs'] as Map?)?.cast<String, dynamic>() ?? const {},
    );
    final def = j['role_default'] as Map?;
    return MyEventPrefs(
      prefs: prefs,
      origin: PrefsOrigin.parse(j['source'] as String?),
      roleDefault: def == null
          ? prefs
          : EventPrefs.fromJson(def.cast<String, dynamic>()),
    );
  }
}

/// The default for one role, and whether an admin set it.
class RoleEventDefault {
  const RoleEventDefault(this.prefs, {this.custom = false});
  final EventPrefs prefs;
  final bool custom;
}

/// Keeps a user's event choices, and admins' defaults per role, on the
/// server. Servers before 0.18 have none.
abstract interface class EventPrefsSource {
  Future<MyEventPrefs> myEventPrefs();
  Future<MyEventPrefs> saveMyEventPrefs(EventPrefs prefs);

  /// Drops the user's own choices so their role's default applies.
  Future<MyEventPrefs> resetMyEventPrefs();

  /// The default for viewer, operator and admin.
  Future<Map<String, RoleEventDefault>> eventDefaults();

  /// Saves the defaults; with [resetUsers], users of those roles lose
  /// their own choices and follow the defaults.
  Future<Map<String, RoleEventDefault>> saveEventDefaults(
    Map<String, EventPrefs> roles, {
    bool resetUsers = false,
  });
}

Map<String, RoleEventDefault> parseEventDefaults(Map<String, dynamic> j) => {
  for (final e in ((j['roles'] as Map?) ?? const {}).entries)
    if (e.value is Map)
      '${e.key}': RoleEventDefault(
        EventPrefs.fromJson(
          ((e.value as Map)['prefs'] as Map?)?.cast<String, dynamic>() ??
              const {},
        ),
        custom: (e.value as Map)['custom'] == true,
      ),
};
