import 'package:material_ui/material_ui.dart';

import 'api/client.dart';
import 'api/fleet.dart';
import 'api/models.dart';
import 'screens/add_camera.dart';
import 'screens/event_replay.dart';
import 'screens/playback.dart';
import 'state/alarm_tiles.dart';
import 'state/board.dart';
import 'state/data_saver.dart';
import 'state/servers.dart';
import 'state/sessions.dart';
import 'state/views.dart';
import 'ui/privacy.dart';
import 'ui/save_picture.dart';
import 'ui/turned_picture.dart';
import 'ui/widgets.dart';
import 'video/live_video.dart';
import 'web/web_page.dart';

/// Where calls about one camera go: its server's connection, media
/// server and signed-in user, and the camera's id on that server.
typedef CameraRoute = ({ApiClient client, MediaInfo media, User user, int id});

/// What the app shows once signed in: one server, or several together.
class Workspace {
  Workspace._(this.sessions, this.board, this.views, this.fleet, this._servers);

  /// The servers shown, home first. The home server answers everything
  /// that is not about one camera: settings, maps, doors, search.
  final List<Session> sessions;
  final Board board;
  final Views views;

  /// The merged source when several servers are shown; null for one.
  final FleetSource? fleet;

  Session get home => sessions.first;

  /// Which servers, under which names: a change means a new workspace.
  String get signature =>
      [for (final s in sessions) '${s.entry.slot}:${s.entry.label}'].join(',');

  /// Loads the cameras of [sessions] (home first) and the saved views.
  /// With [readOnlyViews], changes to views are not saved: for extra
  /// windows, which show the views the main window keeps.
  ///
  /// [servers] is the server list: it names the servers of a fleet's
  /// views that are not signed in now, and the cameras of servers no
  /// longer in it leave the views. Without it, those cameras stay.
  static Future<Workspace> open(
    List<Session> sessions, {
    bool readOnlyViews = false,
    List<ServerEntry>? servers,
  }) async {
    final home = sessions.first;
    FleetSource? fleet;
    if (sessions.length > 1) {
      fleet = FleetSource(
        fleetSites([
          for (final s in sessions)
            (slot: s.entry.slot, name: s.entry.label, source: s.client),
        ]),
      );
    }
    final store = ViewStore(viewStoreAddress(sessions));
    final saved = await store.load();
    Future<void> save(String v) async {
      if (!readOnlyViews) await store.save(v);
    }

    final board = Board(fleet ?? home.client);
    await board.start();
    final views =
        (saved == null ? null : Views.decode(saved, onSave: save)) ??
        Views.starter([for (final c in board.cameras) c.id], onSave: save);
    // The layout button's layouts are this device's, whatever the server.
    views.layouts = await const LayoutStore().open(readOnly: readOnlyViews);
    keepViewsInStep(
      board,
      views,
      fleet: fleet,
      savedSlots: servers == null ? null : {for (final e in servers) e.slot},
    );
    // New alarms come up on live tiles until acknowledged.
    AlarmTiles(board, views);
    return Workspace._(
      sessions,
      board,
      views,
      fleet,
      List<ServerEntry>.unmodifiable(servers ?? const <ServerEntry>[]),
    );
  }

  /// The server list as it was when the workspace opened.
  final List<ServerEntry> _servers;

  /// Why a view's camera can't be shown, when the app knows; see
  /// [missingCameraText].
  String? missingText(int cameraId) =>
      missingCameraText(cameraId, fleet, _servers);

  CameraRoute route(int cameraId) {
    final f = fleet;
    if (f == null) {
      return (
        client: home.client,
        media: board.media,
        user: home.user,
        id: cameraId,
      );
    }
    final site = f.siteOf(cameraId);
    final s = sessions.firstWhere((s) => s.entry.slot == site.slot);
    return (
      client: s.client,
      media: site.media,
      user: s.user,
      id: site.local(cameraId),
    );
  }

  /// The stream with its server's own camera id.
  StreamPath localStream(StreamPath s) {
    final f = fleet;
    return f == null ? s : f.siteOf(s.cameraId).localStream(s);
  }

  void dispose() {
    board.dispose();
    views.dispose();
  }
}

/// Where a sign-in's views are kept on this device, the same each time
/// for the same servers. Views that mix servers are kept apart from each
/// server's own. Through a relay the app reaches the server on a new local
/// port each time, so the relay address's site ID names it instead.
String viewStoreAddress(List<Session> sessions) {
  final home = sessions.first;
  if (sessions.length > 1) return 'fleet.${home.entry.slot}';
  final relay = RelayAddress.parse(home.entry.address);
  if (relay != null) return 'relay.${relay.siteId}';
  return home.client.base.authority;
}

/// Takes cameras that were removed out of the saved views, each time the
/// camera list loads. Nothing is taken out when the list did not load, and
/// in a [fleet] cameras of a server that did not answer stay: they come
/// back when it does, rather than being lost while it restarts.
///
/// The fleet's views are kept for the same home server whichever others
/// are signed in, so cameras of a server not signed in to now stay too:
/// they come back when it is signed in again. Only once it is removed
/// from the list, so that its slot is not in [savedSlots], do they go.
/// Without [savedSlots] they always stay.
void keepViewsInStep(
  Board board,
  Views views, {
  FleetSource? fleet,
  Set<int>? savedSlots,
}) {
  int? seen;
  bool unanswered(int id) {
    for (final s in fleet?.sites ?? const <FleetSite>[]) {
      if (s.owns(id)) return s.error != null;
    }
    final away = _awaySlot(id, fleet);
    return away != null && (savedSlots == null || savedSlots.contains(away));
  }

  void prune() {
    if (board.loading || board.error != null) return;
    if (board.camerasVersion == seen) return;
    seen = board.camerasVersion;
    views.prune({
      for (final c in board.cameras) c.id,
    }, unsure: fleet == null ? null : unanswered);
  }

  prune();
  board.addListener(prune);
}

/// Why a view's camera can't be shown, when the app knows: its server is
/// one of the [fleet]'s, kept in the [saved] list, but not signed in to
/// now. Null otherwise.
String? missingCameraText(int id, FleetSource? fleet, List<ServerEntry> saved) {
  final slot = _awaySlot(id, fleet);
  if (slot == null) return null;
  final e = saved.where((e) => e.slot == slot).firstOrNull;
  return e == null ? null : 'Not signed in to ${e.label}';
}

/// The slot of the server an app-wide camera id in a [fleet]'s views
/// belongs to, when that server is not part of the fleet now; else null.
/// The home server keeps its own ids, and the others' ids carry their
/// slot (see [fleetSites]).
int? _awaySlot(int id, FleetSource? fleet) {
  if (fleet == null || isHomeId(id)) return null;
  if (fleet.sites.any((s) => s.owns(id))) return null;
  return id ~/ siteStride;
}

/// What the Live page and tiles do, with calls about each camera sent to
/// the camera's own server.
VmsActions workspaceActions(Workspace ws) {
  final board = ws.board;
  final home = ws.home.client;
  PlaybackPage player(
    Camera camera,
    StreamPath stream,
    DateTime? at, {
    required bool embedded,
    ValueChanged<DateTime>? onPosition,
  }) {
    final r = ws.route(stream.cameraId);
    return PlaybackPage(
      embedded: embedded,
      onPosition: onPosition,
      client: r.client,
      media: r.media,
      stream: ws.localStream(stream),
      privacy: appPrivacyZones(camera),
      turn: camera.turn,
      title: camera.name.isEmpty ? 'Camera ${r.id}' : camera.name,
      startAt: at,
      canExport: r.user.canAcknowledge,
      bookmarks: r.client,
      userName: r.user.username,
      isAdmin: r.user.isAdmin,
      // Incidents are the home server's, so they hold only its cameras.
      incidents: r.user.canAcknowledge && isHomeId(stream.cameraId)
          ? home
          : null,
      loadAlarms: (from, to) =>
          r.client.alarms(cameraId: r.id, after: from, before: to, limit: 1000),
      loadActivity: (from, to) => r.client.activity(r.id, from, to),
      // The board's alarms carry the app's camera ids.
      liveAlarms: () => [
        for (final a in board.alarms)
          if (a.cameraId == stream.cameraId) a,
      ],
      liveChanges: board,
      recordMode: camera.recordMode,
      retentionDays: camera.retentionDays,
    );
  }

  Future<void> update(
    int cameraId,
    CameraEdit e, {
    bool own = false,
    String password = '',
    String code = '',
  }) {
    final r = ws.route(cameraId);
    final a = e.analytics;
    final other = board.cameras.where((c) => c.id == cameraId).firstOrNull;
    return r.client.updateCamera(
      r.id,
      confirmPassword: password,
      confirmCode: code,
      recordTemplate: e.recordTemplate,
      name: own ? e.name : null,
      group: own ? e.group : null,
      location: own ? e.location : null,
      recordingOff: e.recordingOff,
      mainStreamOnly: e.mainStreamOnly,
      recordMode: e.recordMode,
      preEventSeconds: e.preEventSeconds,
      postEventSeconds: e.postEventSeconds,
      retentionDays: e.retentionDays,
      keepAllDays: e.keepAllDays,
      setSchedule: true,
      schedule: e.recordSchedule,
      setAnalytics: true,
      analytics: own || a == null
          ? a
          : Analytics(
              motion: a.motion,
              sensitivity: a.sensitivity,
              motionSeconds: a.motionSeconds,
              detectSensitivity: a.detectSensitivity,
              threshold: a.threshold,
              objects: a.objects,
              targets: a.targets,
              // Zones, areas to ignore and rules are drawn on each
              // camera's own picture, so each keeps its own.
              zones: other?.analytics?.zones ?? const [],
              ignoreZones: other?.analytics?.ignoreZones ?? const [],
              rules: other?.analytics?.rules ?? const [],
            ),
    );
  }

  return VmsActions(
    webPage: platformWebPage,
    missingText: ws.missingText,
    recordedSpans: (stream, from, to) {
      final r = ws.route(stream.cameraId);
      return r.client.recordings(r.media.playbackPort, stream.path, from, to);
    },
    reviewPlayer: (camera, stream, at, onPosition) =>
        player(camera, stream, at, embedded: true, onPosition: onPosition),
    clipPlayer: (camera, stream, from, length) {
      final r = ws.route(stream.cameraId);
      return ClipPlayer(
        client: r.client,
        playbackPort: r.media.playbackPort,
        stream: ws.localStream(stream),
        from: from,
        length: length,
        turn: camera.turn,
        privacy: appPrivacyZones(camera),
      );
    },
    // Exporting is for those who may export in Playback too.
    exportClip: ws.home.user.canAcknowledge
        ? (context, camera, stream, from, to) {
            final r = ws.route(stream.cameraId);
            if (!r.user.canAcknowledge) {
              ScaffoldMessenger.of(context).showSnackBar(
                const SnackBar(
                  content: Text('You may not export from this server.'),
                ),
              );
              return Future.value();
            }
            return exportClipToFile(
              context,
              client: r.client,
              cameraId: r.id,
              title: camera.name.isEmpty ? 'Camera ${r.id}' : camera.name,
              from: from,
              to: to,
              // Incidents are the home server's, so they hold only its
              // cameras.
              incidents: isHomeId(stream.cameraId) ? home : null,
            );
          }
        : null,
    addCamera: (context) async {
      final added = await Navigator.of(context).push(
        MaterialPageRoute<Camera>(
          builder: (_) => AddCameraPage(admin: cameraAdmin(home)),
        ),
      );
      if (added != null) {
        await board.refresh();
        final views = ws.views;
        final empty = [for (var i = 0; i < views.current.cells.length; i++) i]
            .where(views.current.isFree)
            .firstOrNull;
        // Added to the home server, whose ids the board keeps.
        if (empty != null) views.place(empty, added.id);
      }
    },
    removeCamera: (camera, {password = '', code = ''}) async {
      final r = ws.route(camera.id);
      await r.client.deleteCamera(
        r.id,
        confirmPassword: password,
        confirmCode: code,
      );
      await board.refresh();
    },
    ptz: ws.fleet ?? home,
    buttons: ws.fleet ?? home,
    snapshot: (camera) {
      final r = ws.route(camera.id);
      return r.client.snapshot(r.id);
    },
    savePicture: (context, camera, frame) {
      final r = ws.route(camera.id);
      return saveTilePicture(
        context,
        camera: camera,
        user: r.user.username,
        frame: frame,
        snapshot: () => r.client.snapshot(r.id),
        audit: (at) => r.client.notePicture(r.id, at),
      );
    },
    recordTemplates: () async => [
      for (final t in await home.recordingTemplates()) t.name,
    ],
    editCamera: (camera, e, {password = '', code = ''}) async {
      await update(camera.id, e, own: true, password: password, code: code);
      if (e.privacy case final zones?) {
        final r = ws.route(camera.id);
        await r.client.setPrivacy(r.id, zones);
      }
      // The same recording and analytics settings for the cameras
      // chosen; each keeps its own name, group and zones.
      final failed = <String>[];
      for (final id in e.copyTo) {
        final other = board.cameras.where((c) => c.id == id).firstOrNull;
        if (other == null) continue;
        try {
          await update(id, e, password: password, code: code);
        } on PasswordRequired {
          // Keeping less video on another camera needs the password too:
          // the save asks for it and runs again, which changes nothing
          // already saved.
          rethrow;
        } catch (_) {
          failed.add(other.name.isEmpty ? 'Camera $id' : other.name);
        }
      }
      await board.refresh();
      if (failed.isNotEmpty) {
        throw Exception('not copied to ${failed.join(', ')}');
      }
    },
    recordings: (context, camera, stream, {at}) {
      // What the timeline shows first, such as a search result's stretch.
      final start = PlaybackStart.of(context);
      Navigator.of(context).push(
        MaterialPageRoute<void>(
          builder: (_) => PlaybackStart.pass(
            start,
            player(camera, stream, at, embedded: false),
          ),
        ),
      );
    },
    video: (context, stream, full) {
      final r = ws.route(stream.cameraId);
      // The small stream: played when "Save data" is on, and when the
      // server is too busy for this one.
      final small = board.media.tileStream(stream.cameraId);
      final smallPath = small == null || small.path == stream.path
          ? null
          : small.path;
      return turnedLiveVideo(
        board,
        stream,
        full,
        (contain) => ValueListenableBuilder(
          valueListenable: dataSaver,
          builder: (context, saving, _) {
            final path = saving && smallPath != null ? smallPath : stream.path;
            return LiveVideo(
              key: ValueKey('${r.client.base}$path'),
              client: r.client,
              webrtcPort: r.media.webrtcPort,
              rtspsPort: r.media.rtspsPort,
              iceServers: r.media.iceServers,
              path: path,
              cameraId: stream.cameraId,
              fallbackPath: path == smallPath ? null : smallPath,
              contain: contain,
            );
          },
        ),
      );
    },
  );
}

/// Live video of a camera on [board] as the app shows it everywhere:
/// turned as an admin set it for a camera that can't turn its own
/// picture (see [Camera.turn]), with the privacy zones the app covers.
/// [play] plays [stream], filling its space unless told to contain the
/// whole picture: in a [full] view, and always when the picture is on its
/// side, which fits inside whatever the tile.
Widget turnedLiveVideo(
  Board board,
  StreamPath stream,
  bool full,
  Widget Function(bool contain) play,
) {
  final camera = board.tile(stream.cameraId)?.camera;
  final turn = camera?.turn ?? 0;
  final whole = full || TurnedPicture.sideways(turn);
  return TurnedVideo(
    turn: turn,
    width: stream.width,
    height: stream.height,
    zones: appPrivacyZones(camera),
    cover: !whole,
    video: play(whole),
  );
}
