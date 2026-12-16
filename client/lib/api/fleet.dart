import 'dart:async';
import 'dart:typed_data';

import 'activity.dart';
import 'alarm_pictures.dart';
import 'client.dart';
import 'event_prefs.dart';
import 'models.dart';

/// Ids from different servers are kept apart by adding a multiple of this:
/// camera 5 on the server in slot 2 is 2 * [siteStride] + 5 in the app.
/// Big enough that no server's own ids reach it (2^36), small enough that
/// the result stays exact everywhere Dart runs.
const int siteStride = 1 << 36;

/// Whether an app-wide camera id is the home server's own. The home server
/// keeps its ids, so they stay below [siteStride]; with one server every
/// id is. Pages that save camera ids on the home server (maps, doors,
/// rules, training) offer only these, as the home server can't use the
/// others.
bool isHomeId(int id) => id < siteStride;

/// Whether an app-wide id is in the range of the server whose ids move
/// up by [offset].
bool onSiteOf(int id, int offset) => id ~/ siteStride == offset ~/ siteStride;

/// Added by [FleetSource] to `media.down` and `media.up`, which name no
/// camera: the id offset of the server whose media server stopped or came
/// back, so only that server's streams change.
const mediaSiteKey = 'fleet_offset';

/// One server the app is signed in to, as part of a [FleetSource].
class FleetSite {
  FleetSite({
    required this.slot,
    required this.name,
    required this.source,
    required this.offset,
  });

  /// The server's slot in the saved server list.
  final int slot;

  /// What the user calls the server; cameras are grouped under it.
  final String name;

  /// The signed-in connection; an [ApiClient] in the app.
  final VmsSource source;

  /// What is added to the server's own camera and alarm ids: 0 for the
  /// home server, whose ids stay as they are.
  final int offset;

  /// Where to watch this server's cameras, as last loaded.
  MediaInfo media = const MediaInfo(available: false);

  /// Why the server could not be reached at the last refresh, or null.
  String? error;

  /// The connection, when it is an [ApiClient] (always in the app).
  ApiClient? get client => source is ApiClient ? source as ApiClient : null;

  /// The app-wide id for one of this server's ids. 0 (none) stays 0.
  int global(int id) => id == 0 ? 0 : id + offset;

  /// The server's own id for an app-wide one.
  int local(int id) => id == 0 ? 0 : id - offset;

  /// Whether an app-wide id belongs to this server.
  bool owns(int id) => id > 0 && onSiteOf(id, offset);

  Camera camera(Camera c) => c.onSite(global(c.id), name);
  Alarm alarm(Alarm a) => a.withIds(global(a.id), global(a.cameraId));

  Bookmark bookmark(Bookmark b) => Bookmark(
    id: global(b.id),
    cameraId: global(b.cameraId),
    start: b.start,
    end: b.end,
    note: b.note,
    by: b.by,
  );

  /// A person or vehicle seen, with app-wide ids for it, its camera and
  /// the classes it matches.
  SeenObject seen(SeenObject o) => SeenObject(
    id: global(o.id),
    cameraId: global(o.cameraId),
    kind: o.kind,
    started: o.started,
    ended: o.ended,
    objectClass: o.objectClass,
    colour: o.colour,
    upper: o.upper,
    lower: o.lower,
    carrying: o.carrying,
    match: o.match,
    labels: [for (final l in o.labels) global(l)],
  );

  /// A taught class with app-wide ids. Classes from servers other than
  /// home carry the server's name, as each server learns its own.
  TaughtClass taughtClass(TaughtClass c) => TaughtClass(
    id: global(c.id),
    name: offset == 0 ? c.name : '$name: ${c.name}',
    kind: c.kind,
    positives: [for (final p in c.positives) global(p)],
    negatives: [for (final n in c.negatives) global(n)],
    accuracy: c.accuracy,
    matches: c.matches,
    by: c.by,
  );

  /// A record of external data with app-wide ids. Data from servers other
  /// than home carries the server's name with its source's.
  DataRecord record(DataRecord r) => DataRecord(
    id: global(r.id),
    at: r.at,
    text: r.text,
    sourceId: global(r.sourceId),
    source: offset == 0 || r.source.isEmpty ? r.source : '$name: ${r.source}',
    fields: r.fields,
    cameras: [for (final c in r.cameras) global(c)],
  );

  DataSource dataSource(DataSource d) => DataSource(
    id: global(d.id),
    name: offset == 0 ? d.name : '$name: ${d.name}',
  );

  /// A button with app-wide ids. Buttons from servers other than home
  /// carry the server's name, as two servers may both have an "Open gate".
  ActionButton button(ActionButton b) => ActionButton(
    id: global(b.id),
    name: offset == 0 ? b.name : '$name: ${b.name}',
    cameras: [for (final c in b.cameras) global(c)],
  );

  StreamPath stream(StreamPath s) => StreamPath(
    cameraId: global(s.cameraId),
    role: s.role,
    path: s.path,
    width: s.width,
    height: s.height,
    encoding: s.encoding,
  );

  /// The same stream with the server's own camera id, for pages that talk
  /// to this server alone (playback).
  StreamPath localStream(StreamPath s) => StreamPath(
    cameraId: local(s.cameraId),
    role: s.role,
    path: s.path,
    width: s.width,
    height: s.height,
    encoding: s.encoding,
  );
}

/// Event types about things only the home server's pages show (maps,
/// doors, points, rule sounds, saved views and incidents); the same
/// events from other servers are left out, as their ids would mix with
/// the home server's.
const _homeOnlyEvents = {
  'map.changed',
  'door.event',
  'point.changed',
  'rule.view',
  'incident.created',
  'incident.changed',
  'incident.closed',
};

/// Several servers seen as one: cameras, status, alarms and live events
/// from all of them, with each server's ids moved into its own range (see
/// [siteStride]), and calls about a camera or an alarm sent to the server
/// it belongs to. The first site is the home server: its ids are kept, and
/// it answers everything that is not about one camera (settings, maps,
/// event choices).
class FleetSource
    implements
        VmsSource,
        TileActionSource,
        ActionSource,
        LiveBoxSource,
        AlarmResponseSource,
        AlarmLifecycleSource,
        EventPrefsSource,
        PtzSource,
        CameraDeviceSource,
        CameraLensSource,
        CameraTurnSource,
        CameraNetworkSource,
        SetupSource,
        BookmarkSource,
        ObjectSource,
        ActivitySource,
        AlarmPictureSource,
        AlarmNameSource,
        MotionPreviewSource {
  FleetSource(this.sites, {this.retryAfter = const Duration(seconds: 30)})
    : assert(sites.isNotEmpty),
      assert(sites.first.offset == 0);

  /// The servers, home first.
  final List<FleetSite> sites;

  /// While a server cannot be reached, live events restart this often so
  /// the board tries it again.
  final Duration retryAfter;

  FleetSite get home => sites.first;

  /// The server a camera or alarm id belongs to.
  FleetSite siteOf(int id) {
    for (final s in sites) {
      if (s.owns(id)) return s;
    }
    throw const ApiException(
      404,
      'That camera is on a server the app is not signed in to.',
    );
  }

  /// The site whose source has [T] for [id], or an error saying the
  /// server is too old.
  T _as<T>(FleetSite s) {
    final src = s.source;
    if (src is T) return src as T;
    throw ApiException(501, '${s.name} does not offer this yet.');
  }

  /// Runs [f] on every server; servers that fail are left out, unless all
  /// do, when the first error is thrown.
  Future<List<(FleetSite, R)>> _all<R>(
    Future<R> Function(FleetSite s) f, {
    bool markErrors = false,
  }) async {
    Object? first;
    final results = await Future.wait([
      for (final s in sites)
        f(s).then<(FleetSite, R)?>(
          (r) {
            if (markErrors) s.error = null;
            return (s, r);
          },
          onError: (Object e) {
            if (markErrors) s.error = errorText(e);
            first ??= e;
            return null;
          },
        ),
    ]);
    final ok = results.nonNulls.toList();
    if (ok.isEmpty && first != null) throw first!;
    return ok;
  }

  // ---- VmsSource ----

  @override
  Future<List<Camera>> cameras() async => [
    for (final (s, list) in await _all(
      (s) => s.source.cameras(),
      markErrors: true,
    ))
      for (final c in list) s.camera(c),
  ];

  @override
  Future<ServerStatus> status() async {
    final all = await _all((s) => s.source.status());
    return ServerStatus(
      available: all.any((r) => r.$2.available),
      // Each server's own says 0 for itself.
      stopped: {
        for (final (s, st) in all)
          if (!st.running) s.offset,
      },
      checkedAt: all.where((r) => r.$1 == home).firstOrNull?.$2.checkedAt,
      streams: [
        for (final (s, st) in all)
          for (final x in st.streams)
            StreamStatus(
              cameraId: s.global(x.cameraId),
              role: x.role,
              online: x.online,
              recording: x.recording,
              viewers: x.viewers,
              audio: x.audio,
            ),
      ],
    );
  }

  @override
  Future<MediaInfo> mediaInfo() async {
    final all = await _all((s) => s.source.mediaInfo());
    for (final (s, m) in all) {
      s.media = m;
    }
    final h = home.media;
    return MediaInfo(
      available: all.any((r) => r.$2.available),
      webrtcPort: h.webrtcPort,
      playbackPort: h.playbackPort,
      rtspsPort: h.rtspsPort,
      retentionDays: h.retentionDays,
      objectDetection: all.any((r) => r.$2.objectDetection),
      iceServers: h.iceServers,
      // The home server's clock, for its cameras' recordings; each other
      // server's cameras go by that server's own.
      timeZone: h.timeZone,
      posixTz: h.posixTz,
      // 0 while any server is older and can't set how long movement must
      // last or how sure detection must be; a camera's own analytics say
      // so too (Analytics.tuning).
      analyticsIntervalMs: all.every((r) => r.$2.analyticsIntervalMs > 0)
          ? h.analyticsIntervalMs
          : 0,
      streams: [
        for (final (s, m) in all)
          for (final x in m.streams) s.stream(x),
      ],
    );
  }

  /// The event as the app sees it, or null when it is left out.
  VmsEvent? event(FleetSite s, VmsEvent e) {
    // One server's media server stopping says nothing about the others'.
    final media = e.type == 'media.down' || e.type == 'media.up';
    if (s.offset == 0 && !media) return e;
    if (s.offset != 0 && _homeOnlyEvents.contains(e.type)) return null;
    final data = Map<String, dynamic>.of(e.data);
    if (media) data[mediaSiteKey] = s.offset;
    for (final k in const ['alarm_id', 'camera_id']) {
      final v = data[k];
      if (v is num) data[k] = s.global(v.toInt());
    }
    return VmsEvent(
      id: e.id.isEmpty || s.offset == 0 ? e.id : '${s.slot}:${e.id}',
      type: e.type,
      at: e.at,
      cameraId: s.global(e.cameraId),
      data: data,
    );
  }

  /// Live events from every server. The stream fails when a server that
  /// answered at the last refresh, and whose live events opened, drops,
  /// so the board catches up on all of them. A server that did not answer
  /// then, or whose live events don't open now, is left out while the
  /// others go on, and tried again every [retryAfter]. Once its live
  /// events open, an events.resync event asks the board to read what it
  /// missed. The stream ends at once when no server is left to follow, so
  /// the board goes on trying as it would for one server. [onOpen] runs
  /// when the first server's stream opens.
  ///
  /// Up to 0.19.0 the whole stream ended every [retryAfter] while a
  /// server was down, and on a quiet fleet the board's reconnect waits
  /// grew each time, so the others went unheard for up to a minute.
  @override
  Stream<VmsEvent> events({void Function()? onOpen}) {
    final subs = <StreamSubscription<VmsEvent>>{};
    final retries = <Timer>{};
    var opened = false;
    late final StreamController<VmsEvent> out;
    void stop() {
      for (final t in retries) {
        t.cancel();
      }
      retries.clear();
      for (final s in subs) {
        s.cancel();
      }
      subs.clear();
    }

    void end([Object? error]) {
      if (out.isClosed) return;
      stop();
      if (error != null) out.addError(error);
      out.close();
    }

    // [trusted]: the server answered at the last refresh, so the board
    // has all its events until this stream opens.
    void follow(FleetSite s, {required bool trusted}) {
      if (out.isClosed) return;
      var open = false;
      StreamSubscription<VmsEvent>? sub;
      void opens() {
        if (open || out.isClosed || !subs.contains(sub)) return;
        open = true;
        if (!opened) {
          opened = true;
          onOpen?.call();
        }
        if (!trusted) {
          // Its events since the last refresh may be missing.
          out.add(VmsEvent(id: '', type: 'events.resync', at: DateTime.now()));
        }
      }

      // Left out, and tried again in a while; the others go on.
      void leave() {
        subs.remove(sub);
        if (subs.isEmpty) return end();
        late final Timer t;
        t = Timer(retryAfter, () {
          retries.remove(t);
          follow(s, trusted: false);
        });
        retries.add(t);
      }

      final listening = s.source
          .events(onOpen: opens)
          .listen(
            (e) {
              opens();
              final mapped = event(s, e);
              if (mapped != null) out.add(mapped);
            },
            onError: (Object e) => trusted && open ? end(e) : leave(),
            onDone: () => trusted && open ? end() : leave(),
            cancelOnError: true,
          );
      sub = listening;
      subs.add(listening);
    }

    out = StreamController<VmsEvent>(
      onListen: () {
        for (final s in sites) {
          follow(s, trusted: s.error == null);
        }
      },
      onCancel: stop,
    );
    return out.stream;
  }

  /// One camera's alarm names come from its server; without a camera,
  /// every server's are merged, with app-wide camera ids. A server too
  /// old for them adds none; when all are, it throws as they do.
  @override
  Future<List<AlarmName>> alarmNames({
    int? cameraId,
    DateTime? after,
    DateTime? before,
  }) async {
    Future<List<AlarmName>> on(FleetSite s, int? id) async {
      final src = s.source;
      if (src is! AlarmNameSource) {
        throw const NotOnServer(404, 'This server is older.');
      }
      return [
        for (final n in await (src as AlarmNameSource).alarmNames(
          cameraId: id,
          after: after,
          before: before,
        ))
          AlarmName(
            kind: n.kind,
            source: n.source,
            cameraIds: [for (final c in n.cameraIds) s.global(c)],
            count: n.count,
            origin: n.origin,
          ),
      ];
    }

    if (cameraId != null) {
      final s = siteOf(cameraId);
      return on(s, s.local(cameraId));
    }
    final merged = <(String, String, String?), AlarmName>{};
    for (final (_, list) in await _all((s) => on(s, null))) {
      for (final n in list) {
        final k = (n.kind, n.source, n.origin);
        final had = merged[k];
        merged[k] = had == null
            ? n
            : AlarmName(
                kind: n.kind,
                source: n.source,
                cameraIds: [...had.cameraIds, ...n.cameraIds]..sort(),
                count: had.count + n.count,
                origin: n.origin,
              );
      }
    }
    return merged.values.toList()..sort((a, b) => b.count - a.count);
  }

  @override
  Future<List<Alarm>> alarms({
    int? cameraId,
    DateTime? after,
    DateTime? before,
    AlarmCursor? olderThan,
    bool unacked = false,
    int limit = 200,
    bool byPriority = false,
    int minPriority = 0,
    String state = '',
    String claimed = '',
  }) async {
    if (cameraId != null) {
      final s = siteOf(cameraId);
      return [
        for (final a in await s.source.alarms(
          cameraId: s.local(cameraId),
          after: after,
          before: before,
          olderThan: olderThan?.forOffset(s.offset),
          unacked: unacked,
          limit: limit,
          byPriority: byPriority,
          minPriority: minPriority,
          state: state,
          claimed: claimed,
        ))
          s.alarm(a),
      ];
    }
    final all = await _all(
      (s) => s.source.alarms(
        after: after,
        before: before,
        olderThan: olderThan?.forOffset(s.offset),
        unacked: unacked,
        limit: limit,
        byPriority: byPriority,
        minPriority: minPriority,
        state: state,
        // Each server answers for the user signed in to it.
        claimed: claimed,
      ),
    );
    final merged = [
      for (final (s, list) in all)
        for (final a in list) s.alarm(a),
    ];
    // Alarms that start together go by id, as on one server, so a page
    // ends at one place in one order.
    merged.sort((a, b) {
      final p = byPriority ? b.priority.compareTo(a.priority) : 0;
      return p != 0 ? p : newestFirst(a, b);
    });
    return merged.take(limit).toList();
  }

  @override
  Future<Alarm> acknowledge(int alarmId) async {
    final s = siteOf(alarmId);
    return s.alarm(await s.source.acknowledge(s.local(alarmId)));
  }

  // ---- TileActionSource ----

  @override
  Future<DateTime?> recordNow(int cameraId, int minutes) {
    final s = siteOf(cameraId);
    return _as<TileActionSource>(s).recordNow(s.local(cameraId), minutes);
  }

  @override
  Future<void> stopRecordNow(int cameraId) {
    final s = siteOf(cameraId);
    return _as<TileActionSource>(s).stopRecordNow(s.local(cameraId));
  }

  @override
  Future<Map<int, DateTime>> manualRecordings() async {
    final all = await _all((s) => _as<TileActionSource>(s).manualRecordings());
    return {
      for (final (s, m) in all)
        for (final e in m.entries) s.global(e.key): e.value,
    };
  }

  @override
  Future<Alarm> raiseAlarm(int cameraId, {String note = ''}) async {
    final s = siteOf(cameraId);
    return s.alarm(
      await _as<TileActionSource>(s).raiseAlarm(s.local(cameraId), note: note),
    );
  }

  // ---- ActionSource: each button runs on its own server ----

  /// Every server's action buttons, with app-wide ids.
  @override
  Future<List<ActionButton>> buttons() async => [
    for (final (s, list) in await _all((s) => _as<ActionSource>(s).buttons()))
      for (final b in list) s.button(b),
  ];

  /// Presses a button on the server it belongs to, with that server's own
  /// ids. A site-wide button pressed on a tile of another server's camera
  /// runs without a camera: its server cannot act on that camera.
  @override
  Future<void> pressButton(int id, {int cameraId = 0}) {
    final s = siteOf(id);
    return _as<ActionSource>(s).pressButton(
      s.local(id),
      cameraId: s.owns(cameraId) ? s.local(cameraId) : 0,
    );
  }

  /// External data from every server, newest first, each asked with its
  /// own ids. A source, a camera or [beforeId] picks the server it
  /// belongs to; a source and a camera on different servers match
  /// nothing.
  @override
  Future<List<DataRecord>> data({
    String query = '',
    int? sourceId,
    int? cameraId,
    DateTime? after,
    DateTime? before,
    int? beforeId,
    int limit = 200,
  }) async {
    final one = [sourceId, cameraId, beforeId].nonNulls.map(siteOf).toSet();
    if (one.length > 1) return const [];
    Future<List<DataRecord>> ask(FleetSite s) => _as<ActionSource>(s).data(
      query: query,
      sourceId: sourceId == null ? null : s.local(sourceId),
      cameraId: cameraId == null ? null : s.local(cameraId),
      after: after,
      before: before,
      beforeId: beforeId == null ? null : s.local(beforeId),
      limit: limit,
    );
    if (one.isNotEmpty) {
      final s = one.single;
      return [for (final r in await ask(s)) s.record(r)];
    }
    final merged = [
      for (final (s, list) in await _all(ask))
        for (final r in list) s.record(r),
    ]..sort((a, b) => b.at.compareTo(a.at));
    return merged.take(limit).toList();
  }

  /// Every server's data sources, with app-wide ids.
  @override
  Future<List<DataSource>> dataSources() async => [
    for (final (s, list) in await _all(
      (s) => _as<ActionSource>(s).dataSources(),
    ))
      for (final d in list) s.dataSource(d),
  ];

  // ---- ObjectSource: each server sees its own cameras' people and
  // vehicles, and learns its own classes ----

  /// People and vehicles from every server, or from the server of
  /// [cameraId] or of the picture [like] (look-alikes are found among
  /// that server's pictures). Best match first when any server ranks
  /// them, else newest first.
  @override
  Future<ObjectResults> objects({
    String query = '',
    int? cameraId,
    DateTime? after,
    int limit = 200,
    int? like,
  }) async {
    final one = [cameraId, like].nonNulls.map(siteOf).toSet();
    if (one.length > 1) return const ObjectResults();
    Future<ObjectResults> ask(FleetSite s) => _as<ObjectSource>(s).objects(
      query: query,
      cameraId: cameraId == null ? null : s.local(cameraId),
      after: after,
      limit: limit,
      like: like == null ? null : s.local(like),
    );
    final all = one.isEmpty
        ? await _all(ask)
        : [(one.single, await ask(one.single))];
    final ranked = all.any((r) => r.$2.ranked);
    final found = [
      for (final (s, r) in all)
        for (final o in r.objects) s.seen(o),
    ];
    found.sort((a, b) {
      final m = ranked ? b.match.compareTo(a.match) : 0;
      return m != 0 ? m : b.started.compareTo(a.started);
    });
    // A word is ignored when no server understood it.
    final ignored = [
      for (final w in all.first.$2.ignored)
        if (all.every((r) => r.$2.ignored.contains(w))) w,
    ];
    return ObjectResults(
      objects: found.take(limit).toList(),
      understood: all
          .map((r) => r.$2.understood)
          .firstWhere((u) => u.isNotEmpty, orElse: () => ''),
      ignored: ignored,
      freeText: all.any((r) => r.$2.freeText),
      ranked: ranked,
    );
  }

  @override
  Future<Uint8List> objectPicture(int id) {
    final s = siteOf(id);
    return _as<ObjectSource>(s).objectPicture(s.local(id));
  }

  /// Every server's taught classes, with app-wide ids.
  @override
  Future<List<TaughtClass>> classes() async => [
    for (final (s, list) in await _all((s) => _as<ObjectSource>(s).classes()))
      for (final c in list) s.taughtClass(c),
  ];

  /// Teaches the server whose pictures the examples are: each server
  /// learns from its own.
  @override
  Future<TaughtClass> teachClass({
    required String name,
    String kind = '',
    required List<int> positives,
    List<int> negatives = const [],
  }) async {
    final from = [...positives, ...negatives].map(siteOf).toSet();
    if (from.length > 1) {
      throw const ApiException(
        400,
        'Pick examples from one server: each server learns from its own '
        'cameras’ pictures.',
      );
    }
    final s = from.isEmpty ? home : from.single;
    return s.taughtClass(
      await _as<ObjectSource>(s).teachClass(
        name: name,
        kind: kind,
        positives: [for (final p in positives) s.local(p)],
        negatives: [for (final n in negatives) s.local(n)],
      ),
    );
  }

  @override
  Future<void> deleteClass(int id) {
    final s = siteOf(id);
    return _as<ObjectSource>(s).deleteClass(s.local(id));
  }

  // ---- ActivitySource: a camera's timeline comes from its own server ----

  @override
  Future<CameraActivity> activity(
    int cameraId,
    DateTime from,
    DateTime to,
  ) async {
    final s = siteOf(cameraId);
    final a = await _as<ActivitySource>(s)
        .activity(s.local(cameraId), from, to);
    return a.withAlarmIds(s.global);
  }

  // ---- AlarmPictureSource: an alarm's picture is on its own server ----

  @override
  Future<Uint8List> alarmPicture(int id) {
    final s = siteOf(id);
    return _as<AlarmPictureSource>(s).alarmPicture(s.local(id));
  }

  // ---- BookmarkSource: each server keeps its own cameras' bookmarks ----

  @override
  Future<List<Bookmark>> bookmarks({
    int? cameraId,
    DateTime? after,
    DateTime? before,
    String query = '',
    int limit = 200,
  }) async {
    if (cameraId != null) {
      final s = siteOf(cameraId);
      return [
        for (final b in await _as<BookmarkSource>(s).bookmarks(
          cameraId: s.local(cameraId),
          after: after,
          before: before,
          query: query,
          limit: limit,
        ))
          s.bookmark(b),
      ];
    }
    final all = await _all(
      (s) => _as<BookmarkSource>(s)
          .bookmarks(after: after, before: before, query: query, limit: limit),
    );
    final merged = [
      for (final (s, list) in all)
        for (final b in list) s.bookmark(b),
    ]..sort((a, b) => b.start.compareTo(a.start));
    return merged.take(limit).toList();
  }

  @override
  Future<Bookmark> addBookmark(
    int cameraId,
    DateTime start,
    String note, {
    DateTime? end,
  }) async {
    final s = siteOf(cameraId);
    return s.bookmark(
      await _as<BookmarkSource>(s)
          .addBookmark(s.local(cameraId), start, note, end: end),
    );
  }

  @override
  Future<void> deleteBookmark(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  }) {
    final s = siteOf(id);
    return _as<BookmarkSource>(s).deleteBookmark(
      s.local(id),
      confirmPassword: confirmPassword,
      confirmCode: confirmCode,
    );
  }

  // ---- MotionPreviewSource ----

  /// The camera's server's previews; an older server's is [NotOnServer].
  (MotionPreviewSource, int) _preview(int cameraId) {
    final s = siteOf(cameraId);
    final src = s.source;
    if (src is! MotionPreviewSource) {
      throw const NotOnServer(404, 'This server is older.');
    }
    return (src as MotionPreviewSource, s.local(cameraId));
  }

  @override
  Future<MotionLevel> startMotionPreview(int cameraId, Analytics draft) {
    final (src, id) = _preview(cameraId);
    return src.startMotionPreview(id, draft);
  }

  @override
  Future<MotionLevel> motionPreview(int cameraId) {
    final (src, id) = _preview(cameraId);
    return src.motionPreview(id);
  }

  @override
  Future<void> stopMotionPreview(int cameraId) {
    final (src, id) = _preview(cameraId);
    return src.stopMotionPreview(id);
  }

  // ---- LiveBoxSource ----

  @override
  Future<Map<int, List<LiveBox>>> liveBoxes() async {
    final all = await _all((s) => _as<LiveBoxSource>(s).liveBoxes());
    return {
      for (final (s, m) in all)
        for (final e in m.entries) s.global(e.key): e.value,
    };
  }

  // ---- AlarmResponseSource ----

  @override
  Future<Alarm> alarm(int id) async {
    final s = siteOf(id);
    return s.alarm(await _as<AlarmResponseSource>(s).alarm(s.local(id)));
  }

  @override
  Future<Alarm> claimAlarm(int id, {bool release = false}) async {
    final s = siteOf(id);
    return s.alarm(
      await _as<AlarmResponseSource>(s)
          .claimAlarm(s.local(id), release: release),
    );
  }

  @override
  Future<AlarmNote> addAlarmNote(int id, String text) {
    final s = siteOf(id);
    return _as<AlarmResponseSource>(s).addAlarmNote(s.local(id), text);
  }

  @override
  Future<Alarm> acknowledgeWithNote(int id, String note) async {
    final s = siteOf(id);
    return s.alarm(
      await _as<AlarmResponseSource>(s).acknowledgeWithNote(s.local(id), note),
    );
  }

  // ---- AlarmLifecycleSource: each alarm's own server handles it ----

  @override
  Future<Alarm> resolveAlarm(
    int id, {
    String disposition = '',
    String note = '',
  }) async {
    final s = siteOf(id);
    return s.alarm(
      await _as<AlarmLifecycleSource>(s)
          .resolveAlarm(s.local(id), disposition: disposition, note: note),
    );
  }

  @override
  Future<Alarm> snoozeAlarm(int id, int minutes, {String note = ''}) async {
    final s = siteOf(id);
    return s.alarm(
      await _as<AlarmLifecycleSource>(s)
          .snoozeAlarm(s.local(id), minutes, note: note),
    );
  }

  @override
  Future<Alarm> forwardAlarm(int id, String to, {String note = ''}) async {
    final s = siteOf(id);
    return s.alarm(
      await _as<AlarmLifecycleSource>(s)
          .forwardAlarm(s.local(id), to, note: note),
    );
  }

  @override
  Future<List<ForwardTarget>> forwardTargets(int id) {
    final s = siteOf(id);
    return _as<AlarmLifecycleSource>(s).forwardTargets(s.local(id));
  }

  /// Sends each server its own alarms. The alarms of a server that fails
  /// or is too old count as skipped, unless every server fails.
  @override
  Future<AckResult> acknowledgeAlarms(List<int> ids, {String note = ''}) async {
    final bySite = <FleetSite, List<int>>{};
    final skipped = <int>[];
    for (final id in ids) {
      final s = sites.where((s) => s.owns(id)).firstOrNull;
      if (s == null) {
        skipped.add(id);
      } else {
        bySite.putIfAbsent(s, () => []).add(id);
      }
    }
    final acknowledged = <int>[];
    Object? first;
    var answered = 0;
    for (final MapEntry(key: s, value: mine) in bySite.entries) {
      try {
        final r = await _as<AlarmLifecycleSource>(
          s,
        ).acknowledgeAlarms([for (final id in mine) s.local(id)], note: note);
        answered++;
        acknowledged.addAll(r.acknowledged.map(s.global));
        skipped.addAll(r.skipped.map(s.global));
      } catch (e) {
        first ??= e;
        skipped.addAll(mine);
      }
    }
    if (answered == 0 && first != null) throw first;
    return AckResult(acknowledged: acknowledged, skipped: skipped);
  }

  @override
  Future<AlarmSettings> alarmSettings({int alarmId = 0}) {
    final s = alarmId == 0 ? home : siteOf(alarmId);
    return _as<AlarmLifecycleSource>(s).alarmSettings();
  }

  /// Saved on the home server, as Server settings are.
  @override
  Future<AlarmSettings> saveAlarmSettings(AlarmSettings settings) =>
      _as<AlarmLifecycleSource>(home).saveAlarmSettings(settings);

  // ---- EventPrefsSource: the home server keeps the user's choices ----

  @override
  Future<MyEventPrefs> myEventPrefs() =>
      _as<EventPrefsSource>(home).myEventPrefs();

  @override
  Future<MyEventPrefs> saveMyEventPrefs(EventPrefs prefs) =>
      _as<EventPrefsSource>(home).saveMyEventPrefs(prefs);

  @override
  Future<MyEventPrefs> resetMyEventPrefs() =>
      _as<EventPrefsSource>(home).resetMyEventPrefs();

  @override
  Future<Map<String, RoleEventDefault>> eventDefaults() =>
      _as<EventPrefsSource>(home).eventDefaults();

  @override
  Future<Map<String, RoleEventDefault>> saveEventDefaults(
    Map<String, EventPrefs> roles, {
    bool resetUsers = false,
  }) =>
      _as<EventPrefsSource>(home)
          .saveEventDefaults(roles, resetUsers: resetUsers);

  // ---- PtzSource ----

  /// The source for a camera, as [T], with the server's own camera id.
  (T, int) _cam<T>(int cameraId) {
    final s = siteOf(cameraId);
    return (_as<T>(s), s.local(cameraId));
  }

  @override
  Future<PtzInfo> ptzInfo(int cameraId) {
    final (p, id) = _cam<PtzSource>(cameraId);
    return p.ptzInfo(id);
  }

  @override
  Future<void> ptzMove(
    int cameraId, {
    double pan = 0,
    double tilt = 0,
    double zoom = 0,
  }) {
    final (p, id) = _cam<PtzSource>(cameraId);
    return p.ptzMove(id, pan: pan, tilt: tilt, zoom: zoom);
  }

  @override
  Future<void> ptzStop(int cameraId) {
    final (p, id) = _cam<PtzSource>(cameraId);
    return p.ptzStop(id);
  }

  @override
  Future<void> ptzPreset(int cameraId, String token) {
    final (p, id) = _cam<PtzSource>(cameraId);
    return p.ptzPreset(id, token);
  }

  @override
  Future<PtzPointResult> ptzPoint(
    int cameraId, {
    required double x,
    required double y,
    double w = 0,
    double h = 0,
    bool out = false,
    double aspect = 0,
  }) {
    final (p, id) = _cam<PtzSource>(cameraId);
    return p.ptzPoint(id, x: x, y: y, w: w, h: h, out: out, aspect: aspect);
  }

  @override
  Future<List<Relay>> relays(int cameraId) {
    final (p, id) = _cam<PtzSource>(cameraId);
    return p.relays(id);
  }

  @override
  Future<void> setRelay(
    int cameraId,
    String token, {
    required bool active,
    int seconds = 0,
  }) {
    final (p, id) = _cam<PtzSource>(cameraId);
    return p.setRelay(id, token, active: active, seconds: seconds);
  }

  // ---- CameraDeviceSource ----

  @override
  Future<CameraDeviceSettings> cameraSettings(int cameraId) {
    final (d, id) = _cam<CameraDeviceSource>(cameraId);
    return d.cameraSettings(id);
  }

  @override
  Future<void> setPicture(int cameraId, PictureSettings change) {
    final (d, id) = _cam<CameraDeviceSource>(cameraId);
    return d.setPicture(id, change);
  }

  @override
  Future<void> setStream(
    int cameraId,
    String token, {
    int width = 0,
    int height = 0,
    int frameRate = 0,
    int bitrate = 0,
    int gop = 0,
    double? quality,
  }) {
    final (d, id) = _cam<CameraDeviceSource>(cameraId);
    return d.setStream(
      id,
      token,
      width: width,
      height: height,
      frameRate: frameRate,
      bitrate: bitrate,
      gop: gop,
      quality: quality,
    );
  }

  // ---- CameraLensSource ----

  @override
  Future<void> cameraFocus(int cameraId, String action) {
    final (l, id) = _cam<CameraLensSource>(cameraId);
    return l.cameraFocus(id, action);
  }

  @override
  Future<void> setCameraRotation(int cameraId, String rotate, int degree) {
    final (l, id) = _cam<CameraLensSource>(cameraId);
    return l.setCameraRotation(id, rotate, degree);
  }

  @override
  Future<void> setCameraIrLamp(int cameraId, String state) {
    final (l, id) = _cam<CameraLensSource>(cameraId);
    return l.setCameraIrLamp(id, state);
  }

  // ---- CameraTurnSource ----

  @override
  Future<Camera> setCameraTurn(int cameraId, int turn) async {
    final site = siteOf(cameraId);
    final c = await _as<CameraTurnSource>(site)
        .setCameraTurn(site.local(cameraId), turn);
    return site.camera(c);
  }

  // ---- CameraNetworkSource ----

  @override
  Future<CameraNetworkReply> cameraNetwork(int cameraId) {
    final (n, id) = _cam<CameraNetworkSource>(cameraId);
    return n.cameraNetwork(id);
  }

  @override
  Future<NetworkChange> setCameraNetwork(
    int cameraId,
    CameraNetworkSettings settings,
  ) {
    final (n, id) = _cam<CameraNetworkSource>(cameraId);
    return n.setCameraNetwork(id, settings);
  }

  // ---- SetupSource: camera calls go to the camera's server, the rest
  // to the home server ----

  @override
  Future<List<DiscoveredDevice>> discover() =>
      _as<SetupSource>(home).discover();

  @override
  Future<DeviceDetails> deviceDetails(int cameraId) {
    final (s, id) = _cam<SetupSource>(cameraId);
    return s.deviceDetails(id);
  }

  @override
  Future<void> rebootCamera(int cameraId) {
    final (s, id) = _cam<SetupSource>(cameraId);
    return s.rebootCamera(id);
  }

  @override
  Future<void> setCameraPassword(int cameraId, String password) {
    final (s, id) = _cam<SetupSource>(cameraId);
    return s.setCameraPassword(id, password);
  }

  @override
  Future<Camera> replaceCamera(
    int cameraId, {
    required String address,
    required String username,
    required String password,
  }) async {
    final site = siteOf(cameraId);
    final c = await _as<SetupSource>(site).replaceCamera(
      site.local(cameraId),
      address: address,
      username: username,
      password: password,
    );
    return site.camera(c);
  }

  @override
  Future<List<EmailGroup>> emailGroups() =>
      _as<SetupSource>(home).emailGroups();

  @override
  Future<List<EmailGroup>> setEmailGroups(List<EmailGroup> groups) =>
      _as<SetupSource>(home).setEmailGroups(groups);

  @override
  Future<List<RecordingTemplate>> recordingTemplates() =>
      _as<SetupSource>(home).recordingTemplates();

  @override
  Future<SavedTemplates> setRecordingTemplates(
    List<RecordingTemplate> templates, {
    Map<String, String> reassign = const {},
    String confirmPassword = '',
    String confirmCode = '',
  }) => _as<SetupSource>(home).setRecordingTemplates(
    templates,
    reassign: reassign,
    confirmPassword: confirmPassword,
    confirmCode: confirmCode,
  );

  @override
  Future<List<int>> applyRecordingDefaults({
    List<int> cameras = const [],
    String confirmPassword = '',
    String confirmCode = '',
  }) async {
    if (cameras.isEmpty) {
      final all = await _all(
        (s) => _as<SetupSource>(s).applyRecordingDefaults(
          confirmPassword: confirmPassword,
          confirmCode: confirmCode,
        ),
      );
      return [
        for (final (s, ids) in all)
          for (final id in ids) s.global(id),
      ];
    }
    final out = <int>[];
    for (final s in sites) {
      final mine = [
        for (final id in cameras)
          if (s.owns(id)) s.local(id),
      ];
      if (mine.isEmpty) continue;
      final done = await _as<SetupSource>(s).applyRecordingDefaults(
        cameras: mine,
        confirmPassword: confirmPassword,
        confirmCode: confirmCode,
      );
      for (final id in done) {
        out.add(s.global(id));
      }
    }
    return out;
  }

  @override
  Future<Uint8List> backup(
    String passphrase, {
    String password = '',
    String code = '',
  }) =>
      _as<SetupSource>(home).backup(passphrase, password: password, code: code);

  @override
  Future<({BackupManifest manifest, bool restarting})> restore(
    List<int> file,
    String passphrase, {
    bool restart = false,
    String password = '',
    String code = '',
  }) => _as<SetupSource>(
    home,
  ).restore(file, passphrase, restart: restart, password: password, code: code);
}

/// Gives each signed-in server its id range: the one in the lowest slot
/// is home and keeps its ids; the rest move up by slot * [siteStride].
List<FleetSite> fleetSites(
  List<({int slot, String name, VmsSource source})> signedIn,
) {
  final sorted = [...signedIn]..sort((a, b) => a.slot.compareTo(b.slot));
  return [
    for (final (i, s) in sorted.indexed)
      FleetSite(
        slot: s.slot,
        name: s.name,
        source: s.source,
        offset: i == 0 ? 0 : s.slot * siteStride,
      ),
  ];
}
