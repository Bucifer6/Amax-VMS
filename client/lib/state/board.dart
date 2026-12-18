import 'dart:async';
import 'dart:math';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/event_prefs.dart';
import '../api/fleet.dart' show mediaSiteKey, onSiteOf;
import '../api/models.dart';

/// What most needs an operator's attention on a camera, most urgent first.
enum Attention { alarm, motion, offline, normal, unknown }

/// What a camera's video is doing, as the recording dot on its tile shows
/// it. It is a state, not an alert, so the user's event choices don't
/// change it.
enum VideoState {
  /// Activity that keeps video is going on: a red dot.
  motion,

  /// The camera records all the time, by hand or by a rule, or keeps the
  /// video after an event or during an alarm: a blue dot.
  recording,

  /// A camera that records on motion, with nothing going on: a ring.
  standby,

  /// Recording is off, or outside its schedule: a grey stop.
  notRecording,
}

/// Works out a camera's [VideoState]; null while it is offline or its
/// state is unknown. [recording] is true while the media server records
/// it (or it records on demand); [activity] while activity that keeps
/// its video goes on; [kept] while an alarm goes on, or the video kept
/// after an event still runs.
VideoState? videoStateOf({
  required bool? online,
  required bool recording,
  required String recordMode,
  required bool onDemand,
  required bool activity,
  required bool kept,
}) {
  if (online != true) return null;
  if (!recording && !onDemand) return VideoState.notRecording;
  if (activity) return VideoState.motion;
  final onEvents =
      recordMode == RecordMode.motion || recordMode == RecordMode.detections;
  if (!onEvents || onDemand || kept) return VideoState.recording;
  return VideoState.standby;
}

/// A camera with its live state, for one tile.
class CameraTile {
  const CameraTile(
    this.camera, {
    this.online,
    this.recording = false,
    this.motion = false,
    this.alarms = 0,
    this.recordingUntil,
    this.mediaStopped = false,
    this.last,
    this.glowUntil,
    this.offlineSince,
    this.videoState,
  });

  final Camera camera;

  /// What its video is doing, for the recording dot (see [VideoState]);
  /// null while it is offline or its state is unknown.
  final VideoState? videoState;

  /// While the camera is offline: since when, as far as the app heard;
  /// null when it is online or the time is not known.
  final DateTime? offlineSince;

  /// The newest event on this camera that the user chose to see, with
  /// its kind and time, if the board has one.
  final Alarm? last;

  /// While activity that ended a moment ago still shows on Focus (see
  /// [Board.afterglow]): until when. Null when there is none, or while
  /// [motion] goes on.
  final DateTime? glowUntil;

  /// Whether activity just ended, so Focus still shows the camera as
  /// Activity, fading, until [glowUntil].
  bool get afterglow => glowUntil != null && !motion;

  /// The state Focus shows: as [attention], but activity that ended in
  /// the last few seconds still counts as activity.
  Attention get focusAttention =>
      alarms == 0 && afterglow ? Attention.motion : attention;

  /// True while the media server that carries this camera has stopped,
  /// so it shows no live video and doesn't record; [online] is false.
  final bool mediaStopped;

  /// When recording started from a tile (or by a rule) stops; null when
  /// the camera is not recording on demand.
  final DateTime? recordingUntil;

  /// Null when the server has no media server, so the state is unknown.
  final bool? online;
  final bool recording;

  /// True while the camera reports motion.
  final bool motion;

  /// Alarms on this camera that nobody has acknowledged yet.
  final int alarms;

  Attention get attention => alarms > 0
      ? Attention.alarm
      : motion
      ? Attention.motion
      : switch (online) {
          false => Attention.offline,
          true => Attention.normal,
          null => Attention.unknown,
        };

  bool matchesSearch(String lowerCaseQuery) =>
      lowerCaseQuery.isEmpty ||
      [
        name,
        camera.manufacturer,
        camera.model,
        camera.group,
      ].any((value) => value.toLowerCase().contains(lowerCaseQuery));

  String get name => camera.name.isEmpty ? 'Camera ${camera.id}' : camera.name;
}

/// Keeps the camera list and each camera's state up to date from the
/// server's status and live events.
/// A rule asking the app to show a camera, with why.
class RulePopup {
  const RulePopup({required this.cameraId, this.rule = '', this.note = ''});

  final int cameraId;
  final String rule, note;

  /// The line shown with the camera.
  String get message =>
      [if (rule.isNotEmpty) rule, if (note.isNotEmpty) note].join(': ');
}

/// A rule asking the app to play an alert sound or open a saved view.
class RuleNotice {
  const RuleNotice({
    required this.sound,
    this.view = '',
    this.rule = '',
    this.note = '',
  });

  /// True to play a sound; false to open [view].
  final bool sound;
  final String view, rule, note;

  String get message =>
      [if (rule.isNotEmpty) rule, if (note.isNotEmpty) note].join(': ');
}

/// An alarm whose rule asked for a pop-up window with a message.
class AlarmPopup {
  const AlarmPopup({
    required this.alarm,
    required this.message,
    this.rule = '',
  });

  final Alarm alarm;
  final String message, rule;
}

/// Someone handing an alarm to another operator.
class ForwardNotice {
  const ForwardNotice({
    required this.alarmId,
    required this.by,
    required this.to,
  });

  final int alarmId;

  /// Who forwarded it, and who to.
  final String by, to;

  /// Whether it went to [username] (usernames match whatever their case).
  bool isFor(String username) =>
      to.isNotEmpty && to.toLowerCase() == username.toLowerCase();
}

/// A change to an incident, from its live event.
class IncidentNotice {
  const IncidentNotice({
    required this.incidentId,
    required this.type,
    this.change = '',
    this.title = '',
    this.status = 'open',
    this.owner = '',
    this.previousOwner = '',
    this.by = '',
  });

  /// Read from an incident.created, incident.changed or incident.closed
  /// event; null when it names no incident.
  static IncidentNotice? fromEvent(VmsEvent e) {
    final d = e.data;
    final id = d['incident_id'];
    if (id is! num || id <= 0) return null;
    String text(String key) => d[key] is String ? d[key] as String : '';
    return IncidentNotice(
      incidentId: id.toInt(),
      type: e.type,
      change: text('change'),
      title: text('title'),
      status: text('status') == 'closed' ? 'closed' : 'open',
      owner: text('owner'),
      previousOwner: text('previous_owner'),
      by: text('by'),
    );
  }

  final int incidentId;

  /// The event: incident.created, incident.changed or incident.closed.
  final String type;

  /// For incident.changed: edited, reopened, item_added, item_removed or
  /// deleted.
  final String change;
  final String title, status;

  /// Who owns it now, and who did before when this change moved it.
  final String owner, previousOwner;

  /// Who made the change.
  final String by;

  bool get deleted => change == 'deleted';

  /// Whether someone else just made [username] the owner (usernames match
  /// whatever their case).
  bool madeOwner(String username) {
    final me = username.toLowerCase();
    return previousOwner.isNotEmpty &&
        owner.toLowerCase() == me &&
        previousOwner.toLowerCase() != me &&
        by.toLowerCase() != me;
  }
}

/// An event the user asked to hear about or have brought up on screen.
class EventAlert {
  const EventAlert({
    required this.kind,
    required this.cameraId,
    required this.level,
    required this.at,
    this.source = '',
    this.alarmId = 0,
    this.waited,
  });

  final String kind;
  final int cameraId;
  final EventLevel level;
  final DateTime at;
  final String source;

  /// The alarm it is about; 0 for an event that isn't one.
  final int alarmId;

  /// For an alarm that escalated, how long it has waited to be
  /// acknowledged; null for something new.
  final Duration? waited;
}

/// A camera going offline or coming back, as the Event monitor lists it.
class HealthEvent {
  const HealthEvent({
    required this.cameraId,
    required this.online,
    required this.at,
  });

  final int cameraId;
  final bool online;
  final DateTime at;
}

class Board extends ChangeNotifier {
  Board(
    this.source, {
    this.retryDelay = const Duration(seconds: 5),
    this.maxRetryDelay = const Duration(minutes: 1),
    double Function()? jitter,
    DateTime Function()? now,
  }) : _jitter = jitter ?? Random().nextDouble,
       _now = now ?? DateTime.now;

  final VmsSource source;

  /// The time now, for how long activity glows; tests stand in their own.
  final DateTime Function() _now;

  /// How long a camera stays Activity on Focus after its activity ends,
  /// or after a single moment of it, so a short event isn't missed.
  static const afterglow = Duration(seconds: 10);

  /// How long to wait before reconnecting live events the first time;
  /// each failure in a row doubles it, up to [maxRetryDelay].
  final Duration retryDelay;
  final Duration maxRetryDelay;

  /// A number from 0 to 1 that spreads reconnects out, so many apps that
  /// lost the server at once don't all come back at the same moment.
  final double Function() _jitter;

  List<Camera> _cameras = const [];

  /// Every camera the user can see, as last loaded.
  List<Camera> get cameras => _cameras;

  /// Goes up each time the camera list loads.
  int camerasVersion = 0;
  final Map<String, StreamStatus> _status = {};
  bool _mediaAvailable = false;

  /// The servers whose media server has stopped, by their cameras' id
  /// offset (0 for a server on its own); see [ServerStatus.stopped].
  final Set<int> _mediaStopped = {};

  /// Whether the media server carrying [cameraId] has stopped.
  bool mediaStopped(int cameraId) =>
      _mediaStopped.any((site) => onSiteOf(cameraId, site));

  /// Where to watch each camera; empty until loaded.
  MediaInfo media = const MediaInfo(available: false);
  bool loading = true;
  String? error;

  /// True while live events are arriving.
  bool live = false;

  /// Goes up whenever someone changes a site map, so open maps reload.
  int mapsVersion = 0;

  /// Goes up with each door event, so the Doors page reloads.
  int doorsVersion = 0;

  /// Goes up with each change to an incident, and after live events come
  /// back, so the Incidents page reloads; [incident] is the latest change.
  int incidentsVersion = 0;
  IncidentNotice? incident;

  /// Goes up when the server says a health problem started or cleared, or
  /// the media server stopped or came back, and after live events come
  /// back, so the health indicator and page check again.
  int healthVersion = 0;

  /// Goes up when an admin changes how long the audit log is kept, so an
  /// open Audit log shows it; [auditRetentionDays] is the new setting (0
  /// keeps entries forever). Only admins get the event.
  int auditSettingsVersion = 0;
  int? auditRetentionDays;

  /// Goes up when an admin changes how long event history is kept, so an
  /// open System tab shows it. Only admins get the event.
  int historySettingsVersion = 0;

  /// Goes up when a recording disk changes (added, removed, not
  /// connected, full, cameras moved: `storage.disks`) or a disk filled up
  /// and old recordings were deleted (`storage.pruned`), so an open
  /// Recording disks tab and System tab read theirs again. Only admins
  /// get these events.
  int storageVersion = 0;

  /// The latest state of each point that changed since the board started,
  /// by point id; maps lay these over the points they loaded.
  final Map<int, Point> pointUpdates = {};

  /// The latest camera a rule asked to show, and a count that goes up with
  /// each such request so the app can open it.
  RulePopup? popup;
  int popupVersion = 0;

  /// The latest sound or saved view a rule asked for, and a count that
  /// goes up with each.
  RuleNotice? notice;
  int noticeVersion = 0;

  /// The latest events, newest first.
  final List<VmsEvent> recent = [];

  /// Which events this user wants to see, hear or have brought up, as
  /// kept on the server (or the standard default for older servers).
  EventPrefs get prefs => _prefs;
  set prefs(EventPrefs p) {
    // A refresh sets the same choices again; keep what each camera last
    // showed unless the choices really changed.
    if (p != _prefs) _lastShown.clear();
    _prefs = p;
    _tilesChanged();
  }

  EventPrefs _prefs = builtInEventPrefs;
  PrefsOrigin prefsOrigin = PrefsOrigin.builtIn;
  EventPrefs prefsDefault = builtInEventPrefs;

  /// Saving choices, when the server keeps them.
  EventPrefsSource? get eventPrefsSource =>
      source is EventPrefsSource ? source as EventPrefsSource : null;

  void _takePrefs(MyEventPrefs p) {
    prefs = p.prefs;
    prefsOrigin = p.origin;
    prefsDefault = p.roleDefault;
  }

  Future<void> _loadPrefs() async {
    final s = eventPrefsSource;
    if (s == null) return;
    try {
      _takePrefs(await s.myEventPrefs());
    } catch (_) {
      // An older server keeps no choices; the standard default applies.
    }
  }

  /// Saves the user's own choices on the server.
  Future<void> savePrefs(EventPrefs p) async {
    _takePrefs(await eventPrefsSource!.saveMyEventPrefs(p));
    _notify();
  }

  /// Goes back to the role's default.
  Future<void> resetPrefs() async {
    _takePrefs(await eventPrefsSource!.resetMyEventPrefs());
    _notify();
  }

  final Map<int, Camera> _byId = {};

  /// How an event of [kind] on [cameraId] reaches this user. [priority]
  /// is the event's own; without it, the kind's priority on this server.
  EventLevel levelOf(String kind, int cameraId, {int? priority}) =>
      prefs.levelOf(
        kind,
        cameraId: cameraId,
        group: _byId[cameraId]?.group ?? '',
        priority: priority ?? priorityOf(kind),
      );

  bool shows(Alarm a) =>
      levelOf(a.kind, a.cameraId, priority: a.priority).visible;

  /// Whether the user's choices take in events from [c] at all (see
  /// [EventPrefs.hears]).
  bool hearsFrom(Camera c) => prefs.hears(c.id, c.group);

  /// Recent alarms this user chose to see, newest first.
  List<Alarm> get shownAlarms => alarms.where(shows).toList();

  /// Alarms waiting for acknowledgement that this user chose to see.
  List<Alarm> get shownWaiting => unacknowledged.where(shows).toList();

  /// Snoozed alarms that this user chose to see.
  List<Alarm> get shownSnoozed => snoozed.where(shows).toList();

  /// How the server handles alarms: priorities, outcomes and escalation.
  /// Null until loaded, and for servers before 0.19.
  AlarmSettings? alarmSettings;

  /// The priority a new alarm of [kind] gets on this server.
  int priorityOf(String kind) =>
      alarmSettings?.priorityOf(kind) ?? eventPriority(kind);

  /// Resolving, snoozing, forwarding and acknowledging many at once, when
  /// the server has them.
  AlarmLifecycleSource? get lifecycle =>
      source is AlarmLifecycleSource ? source as AlarmLifecycleSource : null;

  Future<void> _loadAlarmSettings() async {
    final l = lifecycle;
    if (l == null) return;
    try {
      alarmSettings = await l.alarmSettings();
    } catch (_) {
      // An older server: priorities are the kinds' usual ones.
    }
  }

  /// The latest alarm someone forwarded, and a count that goes up with
  /// each, so the app can tell the person it went to.
  ForwardNotice? forwarded;
  int forwardedVersion = 0;

  /// Cameras going offline and back, newest first.
  final List<HealthEvent> health = [];

  /// The latest new alarm, waiting for acknowledgement on a camera this
  /// user sees and chose to be shown, that live tiles should bring up;
  /// the count goes up with each.
  Alarm? tileAlarm;
  int tileAlarmVersion = 0;

  /// The latest alarm pop-up window a rule asked for, shown only to users
  /// who chose to see that alarm; the count goes up with each.
  AlarmPopup? alarmPopup;
  int alarmPopupVersion = 0;

  /// The pop-up window a rule asked for with each alarm still waiting,
  /// by alarm id, so it comes up again when the alarm escalates.
  final Map<int, AlarmPopup> _popups = {};

  /// Alarms open on screen now, in an alarm's panel or pop-up window,
  /// with how many places show each.
  final Map<int, int> _open = {};

  /// Notes that the user has an alarm open, until [closedAlarm]. While it
  /// is open, its escalations aren't announced again: the user is
  /// already looking at it.
  void openedAlarm(int id) => _open[id] = (_open[id] ?? 0) + 1;

  void closedAlarm(int id) {
    final n = (_open[id] ?? 0) - 1;
    if (n > 0) {
      _open[id] = n;
    } else {
      _open.remove(id);
    }
  }

  /// Whether the user has the alarm open on screen.
  bool isOpen(int id) => _open.containsKey(id);

  /// True once the alarms waiting for acknowledgement have been loaded.
  bool alarmsLoaded = false;

  /// Where the board's unbroken run of alarms starts: it holds every
  /// alarm after it in the newest-first order, and older ones only while
  /// they wait, so older alarms are asked for from past it. It is just
  /// past the oldest of the newest alarms, so alarms that started at the
  /// same moment aren't lost across the page. Null until alarms load, and
  /// when the server had none.
  AlarmCursor? historyFrom;

  /// An alarm this board knows, by id.
  Alarm? alarmById(int id) => _alarms[id];

  /// The latest event to sound or pop up, and a count that goes up with
  /// each.
  EventAlert? alert;
  int alertVersion = 0;

  void _raise(EventAlert a) {
    if (!a.level.audible) return;
    alert = a;
    alertVersion++;
  }

  /// Recent alarms and every unacknowledged one, by id.
  final Map<int, Alarm> _alarms = {};

  /// Recent alarms, newest first.
  List<Alarm> get alarms => _alarms.values.toList()..sort(newestFirst);

  /// The alarm with this id, if the board holds it.
  Alarm? alarm(int id) => _alarms[id];

  /// Alarms waiting for someone to acknowledge them, newest first.
  /// Snoozed alarms are left out until they come back.
  List<Alarm> get unacknowledged => alarms.where((a) => a.waiting).toList();

  /// Alarms set aside for a while, newest first.
  List<Alarm> get snoozed =>
      alarms.where((a) => a.needsAck && a.snoozed).toList();

  /// Goes up each time something happens to an alarm (it is taken,
  /// noted, acknowledged, resolved, snoozed, forwarded or escalated), so
  /// a page showing it reads its history again.
  int historyVersion(int alarmId) => (_history[alarmId] ?? 0) + resyncVersion;
  final Map<int, int> _history = {};

  void _changed(int alarmId) =>
      _history[alarmId] = (_history[alarmId] ?? 0) + 1;

  /// Brings snoozed alarms back on screen when their time is up; the
  /// server says nothing when that happens.
  Timer? _wake;
  DateTime? _wakeAt;

  void _scheduleWake() {
    DateTime? next;
    for (final a in _alarms.values) {
      final until = a.snoozedUntil;
      if (until == null || !a.snoozed) continue;
      if (next == null || until.isBefore(next)) next = until;
    }
    if (next == _wakeAt) return;
    _wake?.cancel();
    _wake = null;
    _wakeAt = next;
    if (next == null || _disposed) return;
    _wake = Timer(next.difference(DateTime.now()), () {
      _wakeAt = null;
      _notify();
    });
  }

  StreamSubscription<VmsEvent>? _sub;
  Timer? _retry;
  bool _disposed = false;

  /// How long after the media server comes back the streams are read
  /// again: the server gives cameras 15 seconds to reconnect, then
  /// announces only those still off, so the ones that came back are
  /// learnt from the status.
  static Duration mediaSettle = const Duration(seconds: 20);
  Timer? _mediaBack;

  /// Reads every stream's state again once cameras have had time to
  /// reconnect to the media server.
  void _statusAfterMedia() {
    _mediaBack?.cancel();
    if (_disposed) return;
    _mediaBack = Timer(mediaSettle, _readStatus);
  }

  /// Reads every stream's state, and which media servers run, again.
  Future<void> _readStatus() async {
    try {
      final st = await source.status();
      if (_disposed) return;
      _takeStatus(st);
      _notify();
    } catch (_) {
      // The next event or refresh puts it right.
    }
  }

  void _takeStatus(ServerStatus st) {
    _mediaAvailable = st.available;
    _status
      ..clear()
      ..addEntries(
        st.streams.map((s) => MapEntry('${s.cameraId}:${s.role}', s)),
      );
    _mediaStopped
      ..clear()
      ..addAll(st.stopped);
    _watchMedia();
    _tilesChanged();
  }

  /// While a media server is stopped, how often the status is read again.
  /// A server that has only just started says its media server isn't
  /// running until it first answers, and sends no event when it does.
  static Duration mediaRecheck = const Duration(seconds: 10);
  Timer? _mediaWatch;

  /// Reads the status every [mediaRecheck] while a media server is
  /// stopped, and stops when none is.
  void _watchMedia() {
    if (_mediaStopped.isEmpty || _disposed) {
      _mediaWatch?.cancel();
      _mediaWatch = null;
      return;
    }
    _mediaWatch ??= Timer.periodic(mediaRecheck, (_) => _readStatus());
  }

  // Every camera's tile, worked out once after each change rather than on
  // each look-up: a wall of 64 tiles over 500 cameras asks many times a
  // frame during an alarm burst.
  List<CameraTile>? _tileList;
  Map<int, CameraTile> _tileById = const {};

  /// When the next recording on demand stops, so tiles are worked out
  /// again then.
  DateTime? _tilesUntil;

  void _tilesChanged() => _tileList = null;

  /// The newest event the user chose to see on each camera, kept when
  /// the board lets older alarms go; cleared when their choices change.
  final Map<int, Alarm> _lastShown = {};

  /// When each offline camera went offline, as the app heard it: from
  /// the camera.offline event, or the health problem's start.
  final Map<int, DateTime> _offlineSince = {};

  /// Keeps the earlier of [at] and the time already kept for [cameraId].
  void _wentOffline(int cameraId, DateTime at) {
    final had = _offlineSince[cameraId];
    if (cameraId != 0 && (had == null || at.isBefore(had))) {
      _offlineSince[cameraId] = at.toLocal();
    }
  }

  /// Every camera with its live state, in the server's order.
  List<CameraTile> get tiles => _tiles();

  CameraTile? tile(int cameraId) {
    _tiles();
    return _tileById[cameraId];
  }

  /// How far the apps turn a camera's picture, clockwise: 0, 90, 180 or
  /// 270 (see [Camera.turn]).
  int turnOf(int cameraId) => tile(cameraId)?.camera.turn ?? 0;

  List<CameraTile> _tiles() {
    final now = _now();
    final until = _tilesUntil;
    final have = _tileList;
    if (have != null && (until == null || now.isBefore(until))) return have;
    final online = <int>{}, recording = <int>{}, motion = <int>{};
    for (final s in _status.values) {
      if (s.online) online.add(s.cameraId);
      if (s.recording) recording.add(s.cameraId);
    }
    final waiting = <int, int>{};
    final glow = <int, DateTime>{};
    for (final a in _alarms.values) {
      if (a.cameraId == 0 || !shows(a)) continue;
      final last = _lastShown[a.cameraId];
      if (last == null || last.id == a.id || newestFirst(a, last) < 0) {
        _lastShown[a.cameraId] = a;
      }
      final ended = a.ended;
      if (isActivityKind(a.kind) && ended != null) {
        // Activity that ended, or a single moment of it, glows a while.
        final fades = ended.add(afterglow);
        final had = glow[a.cameraId];
        if (fades.isAfter(now) && (had == null || fades.isAfter(had))) {
          glow[a.cameraId] = fades;
        }
      }
      if (!(a.active || a.needsAck)) continue;
      if (a.active && isActivityKind(a.kind)) motion.add(a.cameraId);
      if (a.waiting) waiting[a.cameraId] = (waiting[a.cameraId] ?? 0) + 1;
    }
    final (:keeping, :alarmOn) = _videoActivity();
    // When a recording dot next changes with nothing from the server.
    DateTime? video;
    // The tiles are worked out again when the first glow fades.
    DateTime? next;
    for (final g in glow.values) {
      if (next == null || g.isBefore(next)) next = g;
    }
    final list = <CameraTile>[];
    for (final c in _cameras) {
      final stops = _manual[c.id];
      final manual = stops != null && stops.isAfter(now) ? stops : null;
      if (manual != null && (next == null || manual.isBefore(next))) {
        next = manual;
      }
      final stopped = _mediaStopped.isNotEmpty && mediaStopped(c.id);
      final isOnline = online.contains(c.id) && !stopped;
      // A camera back online forgets when it went offline.
      if (isOnline) _offlineSince.remove(c.id);
      // The video kept after its latest event, while it runs.
      var keptTo = _keptUntil(c);
      if (keptTo != null && !keptTo.isAfter(now)) keptTo = null;
      for (final change in [keptTo, manual]) {
        if (change == null) continue;
        if (next == null || change.isBefore(next)) next = change;
        if (video == null || change.isBefore(video)) video = change;
      }
      list.add(
        CameraTile(
          c,
          offlineSince: _mediaAvailable && !isOnline
              ? _offlineSince[c.id]
              : null,
          online: _mediaAvailable ? isOnline : null,
          mediaStopped: _mediaAvailable && stopped,
          recording: recording.contains(c.id),
          motion: motion.contains(c.id),
          alarms: waiting[c.id] ?? 0,
          recordingUntil: manual,
          last: _lastShown[c.id],
          glowUntil: glow[c.id],
          videoState: videoStateOf(
            online: _mediaAvailable ? isOnline : null,
            recording: recording.contains(c.id),
            recordMode: c.recordMode,
            onDemand: manual != null,
            activity: keeping.contains(c.id),
            kept: keptTo != null || alarmOn.contains(c.id),
          ),
        ),
      );
    }
    final byId = <int, CameraTile>{};
    for (final t in list) {
      byId.putIfAbsent(t.camera.id, () => t);
    }
    _tileById = byId;
    _tilesUntil = next;
    _wakeForVideo(video);
    return _tileList = List.unmodifiable(list);
  }

  /// When each camera's latest plain motion, and its latest other event,
  /// ended: kept when the board lets older alarms go, for the video kept
  /// after them (see [_keptUntil]).
  final Map<int, DateTime> _motionEnded = {}, _eventEnded = {};

  /// The cameras where activity that keeps video goes on ([keeping]),
  /// and those with another alarm going on ([alarmOn]), whatever the user
  /// chose to see; notes when each camera's latest event ended. The
  /// server keeps the video around every alarm, but plain motion only on
  /// cameras that record on motion, not on detections only.
  ({Set<int> keeping, Set<int> alarmOn}) _videoActivity() {
    final keeping = <int>{}, alarmOn = <int>{};
    for (final a in _alarms.values) {
      if (a.cameraId == 0) continue;
      final plain = a.kind == 'motion';
      final ended = a.ended;
      if (ended != null) {
        final ends = plain ? _motionEnded : _eventEnded;
        final had = ends[a.cameraId];
        if (had == null || ended.isAfter(had)) ends[a.cameraId] = ended;
      } else if (!isActivityKind(a.kind)) {
        alarmOn.add(a.cameraId);
      } else if (!plain ||
          _byId[a.cameraId]?.recordMode != RecordMode.detections) {
        keeping.add(a.cameraId);
      }
    }
    return (keeping: keeping, alarmOn: alarmOn);
  }

  /// For a camera that records on motion, when the video it keeps after
  /// its latest event stops: the event's end and the camera's post-event
  /// time. Null for other cameras, and before any event.
  DateTime? _keptUntil(Camera c) {
    final detections = c.recordMode == RecordMode.detections;
    if (!detections && c.recordMode != RecordMode.motion) return null;
    final motion = detections ? null : _motionEnded[c.id];
    final event = _eventEnded[c.id];
    final last = motion == null || (event != null && event.isAfter(motion))
        ? event
        : motion;
    final post = c.postEventSeconds > 0
        ? c.postEventSeconds
        : RecordMode.defaultPost;
    return last?.add(Duration(seconds: post));
  }

  /// Tells pages when a camera's recording dot changes though the server
  /// says nothing: the video kept after an event stops, or recording on
  /// demand ends.
  Timer? _videoWake;
  DateTime? _videoWakeAt;

  void _wakeForVideo(DateTime? at) {
    if (at == _videoWakeAt) return;
    _videoWake?.cancel();
    _videoWake = null;
    _videoWakeAt = at;
    if (at == null || _disposed) return;
    _videoWake = Timer(at.difference(_now()), () {
      _videoWakeAt = null;
      _notify();
    });
  }

  /// Recording on demand, by camera, with when it stops.
  final Map<int, DateTime> _manual = {};

  /// Quick tile actions, when the server has them.
  TileActionSource? get tileActions =>
      source is TileActionSource ? source as TileActionSource : null;

  /// Records a camera for [minutes] from now.
  Future<void> recordNow(int cameraId, int minutes) async {
    final until = await tileActions!.recordNow(cameraId, minutes);
    if (until != null) _manual[cameraId] = until;
    _notify();
  }

  /// Stops recording started from a tile.
  Future<void> stopRecordNow(int cameraId) async {
    await tileActions!.stopRecordNow(cameraId);
    _manual.remove(cameraId);
    _notify();
  }

  /// Raises an alarm on a camera; it arrives back as a live event.
  Future<void> raiseAlarm(int cameraId, {String note = ''}) async {
    final a = await tileActions!.raiseAlarm(cameraId, note: note);
    _alarms[a.id] = a;
    _notify();
  }

  /// Whether the camera sends sound with its video.
  bool hasAudio(int cameraId) =>
      _status.values.any((s) => s.cameraId == cameraId && s.audio.isNotEmpty);

  bool _online(int id) =>
      _status.values.any((s) => s.cameraId == id && s.online);

  /// Follows live events, and loads cameras and status meanwhile. As
  /// when reconnecting, events that come while it loads are applied again
  /// over what it reads, so none is lost between the two.
  Future<void> start() async {
    _listen();
    await refresh();
  }

  Future<void>? _refreshing;
  Future<void>? _refreshAgain;

  /// Live events that arrived while a refresh was loading. The refresh's
  /// lists may be older than they are, so they are applied again on top.
  final List<VmsEvent> _sinceLoad = [];

  /// Reloads cameras, status, alarms and choices from the server. One
  /// refresh runs at a time: asking while one loads runs one more after
  /// it, which the callers share.
  Future<void> refresh() {
    final running = _refreshing;
    if (running != null) {
      return _refreshAgain ??= running.then((_) {
        _refreshAgain = null;
        return refresh();
      });
    }
    _sinceLoad.clear();
    final f = _load().whenComplete(() {
      _refreshing = null;
      _sinceLoad.clear();
    });
    return _refreshing = f;
  }

  /// Applies the state changes of events that arrived during the load
  /// again, over lists that may be older than they are.
  void _catchUp() {
    for (final e in _sinceLoad) {
      _applyState(e);
    }
    _tilesChanged();
  }

  Future<void> _load() async {
    try {
      final results = await Future.wait([
        source.cameras(),
        source.status(),
        source.mediaInfo(),
      ]);
      _cameras = results[0] as List<Camera>;
      camerasVersion++;
      _byId
        ..clear()
        ..addEntries(_cameras.map((c) => MapEntry(c.id, c)));
      final st = results[1] as ServerStatus;
      media = results[2] as MediaInfo;
      _takeStatus(st);
      error = null;
      _catchUp();
    } catch (e) {
      error = errorText(e);
    }
    await Future.wait([_loadAlarms(), _loadPrefs(), _loadAlarmSettings()]);
    final t = tileActions;
    if (t != null) {
      try {
        final m = await t.manualRecordings();
        _manual
          ..clear()
          ..addAll(m);
        _catchUp();
      } catch (_) {
        // An older server records only by schedule.
      }
    }
    loading = false;
    _notify();
  }

  Future<void> _loadAlarms() async {
    try {
      final results = await Future.wait([
        source.alarms(limit: 200),
        // The most urgent first, so a flood keeps the ones that matter.
        source.alarms(unacked: true, limit: 500, byPriority: true),
      ]);
      _alarms
        ..clear()
        ..addEntries(results.expand((l) => l).map((a) => MapEntry(a.id, a)));
      // The newest alarms run unbroken back to the oldest of them; the
      // waiting ones may be far older, with gaps between.
      Alarm? oldest;
      for (final a in results[0]) {
        if (oldest == null || newestFirst(a, oldest) > 0) oldest = a;
      }
      historyFrom = oldest == null ? null : AlarmCursor.after(oldest);
      alarmsLoaded = true;
      _catchUp();
    } catch (_) {
      // An older server has no alarms; the rest of the board still works.
    }
  }

  /// Acknowledges an alarm; the server tells every client. A note, when
  /// given and the server takes them, is kept with it.
  Future<void> acknowledge(Alarm a, {String note = ''}) {
    final r = response;
    return _keep(
      a.id,
      () => r != null && note.trim().isNotEmpty
          ? r.acknowledgeWithNote(a.id, note.trim())
          : source.acknowledge(a.id),
    );
  }

  /// Claims, notes and response plans, when the server has them.
  AlarmResponseSource? get response =>
      source is AlarmResponseSource ? source as AlarmResponseSource : null;

  /// Says the user is dealing with an alarm, or no longer is.
  Future<void> claim(Alarm a, {bool release = false}) =>
      _keep(a.id, () => response!.claimAlarm(a.id, release: release));

  /// Makes a change to an alarm and keeps the alarm as the server returned
  /// it after the change.
  ///
  /// The server's answer is the alarm as it was when the change was
  /// stored. Another user's change stored just after can reach the board
  /// over live events before the answer does. So when an event about the
  /// alarm came while waiting, the board keeps what the events said and
  /// takes from the answer only what can't be undone: that the alarm
  /// ended, was acknowledged or resolved, and how often it escalated. The
  /// change's own event follows and brings the rest.
  Future<void> _keep(int id, Future<Alarm> Function() change) async {
    _sending[id] = (_sending[id] ?? 0) + 1;
    final before = _events[id];
    try {
      final a = await change();
      final have = _alarms[a.id];
      final kept = have == null || _events[id] == before
          ? a
          : _lasting(have, a);
      // A picture, once taken, stays: its event may have come while the
      // answer was on its way.
      _alarms[a.id] = have != null && have.hasPicture && !kept.hasPicture
          ? kept.copyWith(hasPicture: true)
          : kept;
      _changed(a.id);
      _notify();
    } finally {
      final left = _sending[id]! - 1;
      if (left > 0) {
        _sending[id] = left;
      } else {
        _sending.remove(id);
        _events.remove(id);
      }
    }
  }

  /// Alarms with a change on its way to the server, with how many, and
  /// how many events about each have come since, so an answer that events
  /// overtook is noticed.
  final Map<int, int> _sending = {}, _events = {};

  /// [have], as live events left it, with what [answer] says that can't
  /// be undone, and the detail only a single alarm read carries.
  static Alarm _lasting(Alarm have, Alarm answer) {
    final acked = have.acked == null && answer.acked != null;
    final resolved = have.resolved == null && answer.resolved != null;
    return have
        .withDetail(answer)
        .copyWith(
          hasPicture: have.hasPicture || answer.hasPicture,
          autoAcknowledged: have.autoAcknowledged || answer.autoAcknowledged,
          ended: have.ended ?? answer.ended,
          acked: acked ? answer.acked : null,
          ackedBy: acked ? answer.ackedBy : null,
          resolved: resolved ? answer.resolved : null,
          resolvedBy: resolved ? answer.resolvedBy : null,
          disposition: resolved ? answer.disposition : null,
          // As on the server, acknowledging ends a snooze.
          snoozedUntil: acked || resolved ? () => null : null,
          escalations: max(have.escalations, answer.escalations),
          escalated: answer.escalations > have.escalations
              ? answer.escalated
              : null,
        );
  }

  /// Closes an alarm with an outcome code (empty for none) and a note.
  Future<void> resolve(Alarm a, {String disposition = '', String note = ''}) =>
      _keep(
        a.id,
        () =>
            lifecycle!.resolveAlarm(a.id, disposition: disposition, note: note),
      );

  /// Sets an alarm aside for [minutes]; 0 brings it back now.
  Future<void> snooze(Alarm a, int minutes, {String note = ''}) =>
      _keep(a.id, () => lifecycle!.snoozeAlarm(a.id, minutes, note: note));

  /// Hands an alarm to another operator.
  Future<void> forward(Alarm a, String to, {String note = ''}) =>
      _keep(a.id, () => lifecycle!.forwardAlarm(a.id, to, note: note));

  /// Acknowledges many alarms at once. Those acknowledged leave the queue
  /// at once; their events then say who did it.
  Future<AckResult> acknowledgeAll(
    Iterable<int> ids, {
    String note = '',
  }) async {
    final r = await lifecycle!.acknowledgeAlarms(ids.toList(), note: note);
    final now = DateTime.now();
    for (final id in r.acknowledged) {
      final a = _alarms[id];
      if (a != null && a.acked == null) {
        _alarms[id] = a.copyWith(acked: now, snoozedUntil: () => null);
        _changed(id);
      }
    }
    _notify();
    return r;
  }

  void _listen() {
    if (_disposed) return;
    final stream = ++_streams;
    var heard = false;
    // Live once the stream is open: a quiet server may send no event for
    // a long time, but the watchdog in [VmsSource.events] notices when
    // even its signs of life stop.
    void opened() {
      if (stream != _streams || _disposed || live) return;
      live = true;
      _notify();
    }

    _sub = source
        .events(onOpen: opened)
        .listen(
          (e) {
            opened();
            // The waits start again from the shortest only once an event
            // came through: a stream that opens and fails at once still
            // waits longer each time.
            if (!heard) {
              heard = true;
              _drops = 0;
            }
            apply(e);
          },
          onError: (_) => _reconnect(),
          onDone: _reconnect,
          cancelOnError: true,
        );
  }

  /// Counts the live event streams opened, so a late word that an older
  /// one opened is ignored.
  int _streams = 0;

  /// Times in a row live events failed without an event coming through.
  int _drops = 0;

  /// How long to wait before reconnecting after [drops] failures in a
  /// row: [retryDelay], doubling each time up to [maxRetryDelay], give or
  /// take a fifth.
  @visibleForTesting
  Duration reconnectDelay(int drops) {
    final base = retryDelay * (1 << min(drops, 10));
    final capped = base > maxRetryDelay ? maxRetryDelay : base;
    return capped * (0.8 + 0.4 * _jitter());
  }

  void _reconnect() {
    live = false;
    // A late word that the stream that ended had opened changes nothing.
    _streams++;
    _notify();
    _sub = null;
    if (_disposed) return;
    _retry = Timer(reconnectDelay(_drops++), () {
      // Live events first, then catch up on anything missed while
      // disconnected: events that arrive during the catch-up are applied
      // again over what it reads, and a catch-up that is slow to answer
      // doesn't keep them away.
      _listen();
      _missed();
    });
  }

  /// Goes up each time live events missed some: they came back after a
  /// break, or the server said this app fell behind (events.resync). The
  /// board then reads everything again, and pages that keep their own
  /// state read theirs.
  int resyncVersion = 0;

  /// Reads cameras, status, alarms and choices again, and tells open
  /// pages to read theirs: incidents, system health, doors, maps and
  /// points, the audit log's and event history's settings, and an open
  /// alarm's history.
  Future<void> _missed() {
    resyncVersion++;
    incident = null;
    incidentsVersion++;
    healthVersion++;
    doorsVersion++;
    mapsVersion++;
    auditSettingsVersion++;
    historySettingsVersion++;
    storageVersion++;
    // Points may have changed unseen: maps and tiles read them again.
    pointUpdates.clear();
    _notify();
    return refresh();
  }

  /// Updates state from one event.
  void apply(VmsEvent e) {
    recent.insert(0, e);
    if (recent.length > 50) recent.removeLast();
    if (_refreshing != null) _sinceLoad.add(e);
    _applyState(e, quiet: false);
    _tilesChanged();
    _notify();
  }

  /// Updates cameras' and alarms' state from one event. With [quiet], as
  /// when catching up after a refresh, nothing is announced again: no
  /// health entry, sound, pop-up or tile alarm.
  void _applyState(VmsEvent e, {bool quiet = true}) {
    final role = e.data['role'] as String? ?? '';
    final key = '${e.cameraId}:$role';
    final was = _status[key];
    StreamStatus update({bool? online, bool? recording}) => StreamStatus(
      cameraId: e.cameraId,
      role: role,
      online: online ?? was?.online ?? false,
      recording: recording ?? was?.recording ?? false,
      viewers: was?.viewers ?? 0,
      audio: was?.audio ?? '',
    );
    switch (e.type) {
      case 'camera.added':
      case 'camera.removed':
      case 'camera.changed':
        if (!quiet) refresh();
      case 'camera.online':
        final before = _online(e.cameraId);
        _status[key] = update(online: true);
        _offlineSince.remove(e.cameraId);
        if (!quiet && !before && health.any((h) => h.cameraId == e.cameraId)) {
          _health(e, true);
        }
      case 'camera.offline':
        final before = _online(e.cameraId);
        _status[key] = update(online: false);
        if (before) _wentOffline(e.cameraId, e.at);
        if (!quiet && before && !_online(e.cameraId)) _health(e, false);
      case 'recording.started':
        _status[key] = update(recording: true);
      case 'recording.stopped':
        _status[key] = update(recording: false);
      case 'recording.manual':
        final until = DateTime.tryParse(e.data['until'] as String? ?? '');
        if (until == null) {
          _manual.remove(e.cameraId);
        } else {
          _manual[e.cameraId] = until.toLocal();
        }
      case 'alarm.started':
      case 'alarm.ended':
      case 'alarm.acknowledged':
      case 'alarm.claimed':
      case 'alarm.resolved':
      case 'alarm.snoozed':
      case 'alarm.forwarded':
      case 'alarm.escalated':
      case 'alarm.note':
      case 'alarm.picture':
        _alarmEvent(e, quiet: quiet);
      case 'media.down':
        // The media server stopped, so every stream did. The server sends
        // no camera.offline for each camera then, so tiles learn it here.
        // With several servers, only the streams of the one that said so.
        final site = e.data[mediaSiteKey];
        for (final k in _status.keys.toList()) {
          final s = _status[k]!;
          if (site is num && !onSiteOf(s.cameraId, site.toInt())) continue;
          _status[k] = StreamStatus(
            cameraId: s.cameraId,
            role: s.role,
            online: false,
            recording: false,
            viewers: 0,
            audio: s.audio,
          );
        }
        // A read due after another server came back reads every server,
        // so it still has work to do.
        if (site is! num) _mediaBack?.cancel();
        _mediaStopped.add(site is num ? site.toInt() : 0);
        _watchMedia();
        if (!quiet) healthVersion++;
      case 'media.up':
        // Nor does it send camera.online for those that come back with it.
        final site = e.data[mediaSiteKey];
        _mediaStopped.remove(site is num ? site.toInt() : 0);
        _watchMedia();
        _statusAfterMedia();
        if (!quiet) healthVersion++;
      case _ when quiet:
        // The rest only announce something; nothing to catch up on.
        break;
      case 'events.resync':
        // The server dropped events this app was too slow to take.
        _missed();
      case 'alarm_settings.changed':
        _loadAlarmSettings().then((_) => _notify());
      case 'audit_settings.changed':
        final days = e.data['retention_days'];
        auditRetentionDays = days is num ? days.toInt() : null;
        auditSettingsVersion++;
      case 'history_settings.changed':
        historySettingsVersion++;
      case 'storage.disks' || 'storage.pruned':
        storageVersion++;
      case 'map.changed':
        mapsVersion++;
      case 'door.event':
        doorsVersion++;
      case 'incident.created' || 'incident.changed' || 'incident.closed':
        incident = IncidentNotice.fromEvent(e);
        incidentsVersion++;
      case 'health.problem' || 'health.resolved':
        healthVersion++;
        // A camera offline since before the app heard: the problem says
        // when it began.
        final problem = e.data['key'];
        final since = DateTime.tryParse(e.data['since'] as String? ?? '');
        if (e.type == 'health.problem' &&
            problem is String &&
            problem.startsWith('camera.offline:') &&
            since != null) {
          final id = int.tryParse(problem.substring('camera.offline:'.length));
          if (id != null) {
            _wentOffline(e.cameraId != 0 ? e.cameraId : id, since);
          }
        }
      case 'point.changed':
        final p = Point.fromJson(e.data);
        if (p.id != 0) pointUpdates[p.id] = p;
      case 'rule.sound' || 'rule.view':
        notice = RuleNotice(
          sound: e.type == 'rule.sound',
          view: e.data['view'] as String? ?? '',
          rule: e.data['name'] as String? ?? '',
          note: e.data['note'] as String? ?? '',
        );
        noticeVersion++;
      case 'rule.popup':
        if (e.cameraId != 0) {
          popup = RulePopup(
            cameraId: e.cameraId,
            rule: e.data['name'] as String? ?? '',
            note: e.data['note'] as String? ?? '',
          );
          popupVersion++;
        }
    }
  }

  void _health(VmsEvent e, bool online) {
    final level = levelOf('offline', e.cameraId);
    if (!level.visible) return;
    health.insert(
      0,
      HealthEvent(cameraId: e.cameraId, online: online, at: e.at.toLocal()),
    );
    if (health.length > 100) health.removeLast();
    if (!online) {
      _raise(
        EventAlert(
          kind: 'offline',
          cameraId: e.cameraId,
          level: level,
          at: e.at.toLocal(),
        ),
      );
    }
  }

  void _alarmEvent(VmsEvent e, {required bool quiet}) {
    final id = (e.data['alarm_id'] as num?)?.toInt();
    if (id == null) return;
    final was = _alarms[id];
    // A picture changes nothing that is sent or kept in the history.
    final picture = e.type == 'alarm.picture';
    if (!quiet && !picture && _sending.containsKey(id)) {
      _events[id] = (_events[id] ?? 0) + 1;
    }
    if (e.type != 'alarm.started' && e.type != 'alarm.ended' && !picture) {
      _changed(id);
    }
    // Servers from 0.19 send each alarm's priority with its events.
    final priority = e.data['priority'] is num
        ? (e.data['priority'] as num).toInt()
        : 0;
    String text(String key) =>
        e.data[key] is String ? e.data[key] as String : '';
    switch (e.type) {
      case 'alarm.started':
        // Acknowledged by the server as it started, as the alarm settings
        // ask for its kind: it never waits, so nothing brings it up.
        final auto = e.data['auto_acknowledged'] == true;
        final a =
            was ??
            Alarm(
              id: id,
              cameraId: e.cameraId,
              kind: e.data['kind'] as String? ?? '',
              source: e.data['source'] as String? ?? '',
              started: e.at.toLocal(),
              priority: priority,
              ruleId: (e.data['rule_id'] as num?)?.toInt() ?? 0,
              lifecycle: priority > 0,
              acked: auto ? e.at.toLocal() : null,
              ackedBy: auto ? text('acked_by') : '',
              autoAcknowledged: auto,
            );
        _alarms[id] = a;
        if (quiet) break;
        if (was == null && a.needsAck && shows(a)) {
          if (a.cameraId != 0 && _byId.containsKey(a.cameraId)) {
            tileAlarm = a;
            tileAlarmVersion++;
          }
          if (e.data['popup'] == true) {
            alarmPopup = AlarmPopup(
              alarm: a,
              message: e.data['message'] as String? ?? a.source,
              rule: e.data['rule'] as String? ?? '',
            );
            alarmPopupVersion++;
            _popups[id] = alarmPopup!;
            if (_popups.length > maxPopups) _popups.remove(_popups.keys.first);
          }
        }
        if (was == null) {
          _raise(
            EventAlert(
              kind: a.kind,
              cameraId: a.cameraId,
              level: levelOf(a.kind, a.cameraId, priority: a.priority),
              at: a.started,
              source: a.source,
              alarmId: a.id,
            ),
          );
        }
      case 'alarm.ended':
        if (was == null && !isActivityKind(e.data['kind'] as String? ?? '')) {
          // An alarm older than the board holds: the event doesn't say
          // whether someone acknowledged it (most likely), so it is read
          // rather than guessed and queued as waiting.
          if (!quiet) _readAlarm(id);
          break;
        }
        _alarms[id] =
            (was ??
                    Alarm(
                      id: id,
                      cameraId: e.cameraId,
                      kind: e.data['kind'] as String? ?? '',
                      source: e.data['source'] as String? ?? '',
                      started:
                          DateTime.tryParse(
                            e.data['started_at'] as String? ?? '',
                          )?.toLocal() ??
                          e.at.toLocal(),
                      priority: priority,
                      lifecycle: priority > 0,
                    ))
                .copyWith(ended: e.at.toLocal());
      case 'alarm.acknowledged':
        if (was != null) {
          _alarms[id] = was.copyWith(
            acked: e.at.toLocal(),
            ackedBy: e.data['by'] as String? ?? '',
            // As on the server, acknowledging ends a snooze.
            snoozedUntil: () => null,
            autoAcknowledged: e.data['automatic'] == true ? true : null,
          );
        }
      case 'alarm.picture':
        // Taken a moment after the alarm started; older alarms than the
        // board holds show theirs once read.
        if (was != null && !was.hasPicture) {
          _alarms[id] = was.copyWith(hasPicture: true);
        }
      case 'alarm.claimed':
        if (was != null) {
          final by = e.data['by'] as String? ?? '';
          _alarms[id] = was.copyWith(
            claimed: () => by.isEmpty ? null : e.at.toLocal(),
            claimedBy: by,
            // Taking an alarm, or letting it go, ends a forward.
            forwardedTo: '',
          );
        }
      case 'alarm.resolved':
        if (was != null) {
          _alarms[id] = was.copyWith(
            acked: was.acked ?? e.at.toLocal(),
            ackedBy: was.acked == null ? text('by') : null,
            resolved: e.at.toLocal(),
            resolvedBy: text('by'),
            disposition: text('disposition'),
            snoozedUntil: () => null,
          );
        }
      case 'alarm.snoozed':
        if (was != null) {
          final minutes = (e.data['minutes'] as num?)?.toInt() ?? 0;
          final until =
              DateTime.tryParse(text('until'))?.toLocal() ??
              e.at.toLocal().add(Duration(minutes: minutes));
          _alarms[id] = was.copyWith(
            snoozedUntil: () => minutes > 0 ? until : null,
            snoozedBy: minutes > 0 ? text('by') : '',
          );
        }
      case 'alarm.forwarded':
        final to = text('to');
        if (was != null && to.isNotEmpty) {
          _alarms[id] = was.copyWith(
            forwardedTo: to,
            claimedBy: to,
            claimed: () => was.claimed ?? e.at.toLocal(),
            snoozedUntil: () => null,
          );
        }
        if (!quiet && to.isNotEmpty) {
          forwarded = ForwardNotice(alarmId: id, by: text('by'), to: to);
          forwardedVersion++;
        }
      case 'alarm.escalated':
        if (was != null) {
          _alarms[id] = was.copyWith(
            escalated: e.at.toLocal(),
            // The count so far, so catching up never counts one twice.
            escalations:
                (e.data['escalations'] as num?)?.toInt() ?? was.escalations + 1,
          );
        } else if (!quiet) {
          // Older than the board holds: read it, so it is queued.
          _readAlarm(id);
        }
        if (!quiet) _escalated(e, id, priority);
    }
    if (e.type == 'alarm.acknowledged' || e.type == 'alarm.resolved') {
      _popups.remove(id);
    }
    // Keep memory bounded: drop the oldest acknowledged or motion alarms.
    if (_alarms.length > 1000) {
      final old = alarms.reversed.where((a) => !a.needsAck && !a.active);
      final drop = old.take(_alarms.length - 1000).toList();
      for (final a in drop) {
        _alarms.remove(a.id);
      }
      // The unbroken run now starts after the newest one dropped: the
      // next page starts a millisecond later, so it takes in the alarms
      // that started with it, on servers with or without before_id (the
      // page leaves out the ones the board still has).
      final from = historyFrom;
      if (drop.isNotEmpty && (from == null || !from.isOlder(drop.last))) {
        historyFrom = AlarmCursor(
          drop.last.started.add(const Duration(milliseconds: 1)),
        );
      }
    }
  }

  /// At most this many alarms' pop-up windows are kept to bring up again.
  static const maxPopups = 200;

  /// Whether alarms that escalate are announced again (App settings >
  /// Notifications > Remind me about unacknowledged alarms). Off, they
  /// are still counted and wait in the queue, but nothing sounds or
  /// pops up.
  bool remindWaiting = true;

  /// Announces an alarm that escalated again, as when it started: the
  /// alert sound (and the camera brought up, for those who chose that),
  /// its tile and a rule's pop-up window. Only for users who hear alarms
  /// like it, and not while they have it open.
  void _escalated(VmsEvent e, int id, int priority) {
    if (!remindWaiting) return;
    final a = _alarms[id];
    if (isOpen(id) || (a != null && !a.waiting)) return;
    String text(String key) =>
        e.data[key] is String ? e.data[key] as String : '';
    final kind = a?.kind ?? text('kind');
    final cameraId = a?.cameraId ?? e.cameraId;
    final level = levelOf(
      kind,
      cameraId,
      priority: a?.priority ?? (priority > 0 ? priority : null),
    );
    if (!level.audible) return;
    final started =
        a?.started ?? DateTime.tryParse(text('started_at'))?.toLocal();
    final seconds = e.data['waiting_seconds'];
    _raise(
      EventAlert(
        kind: kind,
        cameraId: cameraId,
        level: level,
        at: e.at.toLocal(),
        source: a?.source ?? text('source'),
        alarmId: id,
        waited: seconds is num
            ? Duration(seconds: seconds.toInt())
            : started == null
            ? Duration.zero
            : e.at.difference(started),
      ),
    );
    if (a == null) return;
    if (a.cameraId != 0 && _byId.containsKey(a.cameraId)) {
      tileAlarm = a;
      tileAlarmVersion++;
    }
    final popup = _popups[id];
    if (popup != null) {
      alarmPopup = AlarmPopup(
        alarm: a,
        message: popup.message,
        rule: popup.rule,
      );
      alarmPopupVersion++;
    }
  }

  /// Alarms being read because an event named them while the board
  /// didn't hold them, and how many may be read at once.
  final Set<int> _reading = {};
  static const maxAlarmReads = 8;

  /// Reads one alarm from the server and keeps it, unless the board has
  /// it by then; nothing is announced, as it isn't new. A burst of them
  /// is read a few at a time at most; the rest are left to the next
  /// refresh, so the server isn't flooded.
  Future<void> _readAlarm(int id) async {
    final r = response;
    if (r == null || _reading.length >= maxAlarmReads || !_reading.add(id)) {
      return;
    }
    try {
      final a = await r.alarm(id);
      if (_disposed || _alarms.containsKey(id)) return;
      _alarms[id] = a;
      _notify();
    } catch (_) {
      // Gone, or a server without it: the next refresh has it if it is
      // still waiting.
    } finally {
      _reading.remove(id);
    }
  }

  void _notify() {
    _tilesChanged();
    _scheduleWake();
    _scheduleFade();
    if (!_disposed) notifyListeners();
  }

  /// Tells pages when the next camera's activity stops glowing; the
  /// server says nothing then.
  Timer? _fade;
  DateTime? _fadeAt;

  void _scheduleFade() {
    final now = _now();
    DateTime? next;
    for (final a in _alarms.values) {
      final ended = a.ended;
      if (ended == null || a.cameraId == 0 || !isActivityKind(a.kind)) {
        continue;
      }
      final fades = ended.add(afterglow);
      if (fades.isAfter(now) && (next == null || fades.isBefore(next))) {
        next = fades;
      }
    }
    if (next == _fadeAt) return;
    _fade?.cancel();
    _fade = null;
    _fadeAt = next;
    if (next == null || _disposed) return;
    _fade = Timer(next.difference(now), () {
      _fadeAt = null;
      _notify();
    });
  }

  @override
  void dispose() {
    _disposed = true;
    _wake?.cancel();
    _fade?.cancel();
    _videoWake?.cancel();
    _retry?.cancel();
    _mediaBack?.cancel();
    _mediaWatch?.cancel();
    _sub?.cancel();
    super.dispose();
  }
}
