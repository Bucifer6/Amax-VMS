import 'package:material_ui/material_ui.dart';
import 'package:media_kit/media_kit.dart';

import 'api/client.dart';
import 'api/fleet.dart';
import 'api/finder.dart';
import 'api/models.dart';
import 'screens/add_camera.dart';
import 'screens/connect.dart';
import 'screens/playback.dart';
import 'screens/servers.dart';
import 'screens/shell.dart';
import 'state/board.dart';
import 'state/data_saver.dart';
import 'state/saved.dart';
import 'state/servers.dart';
import 'state/sessions.dart';
import 'state/views.dart';
import 'ui/theme.dart';
import 'ui/widgets.dart';
import 'video/live_engine.dart';
import 'video/live_video.dart';
import 'ui/privacy.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  MediaKit.ensureInitialized();
  final book = await ServerBook.load();
  final theme = await ThemeChoice.load();
  await dataSaver.load();
  await LiveEngineChoice.load();
  runApp(AmaxVmsApp(sessions: Sessions(book), theme: theme));
}

/// Where calls about one camera go: its server's connection, media
/// server and signed-in user, and the camera's id on that server.
typedef CameraRoute = ({ApiClient client, MediaInfo media, User user, int id});

/// What the app shows once signed in: one server, or several together.
class Workspace {
  Workspace._(this.sessions, this.board, this.views, this.fleet);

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
  static Future<Workspace> open(List<Session> sessions) async {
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
    // Views that mix servers are kept apart from each server's own.
    final store = ViewStore(
      fleet == null ? home.client.base.authority : 'fleet.${home.entry.slot}',
    );
    final saved = await store.load();
    final board = Board(fleet ?? home.client);
    await board.start();
    final ids = {for (final t in board.tiles) t.camera.id};
    final views =
        (saved == null ? null : Views.decode(saved, onSave: store.save)) ??
        Views.starter(ids.toList(), onSave: store.save);
    views.prune(ids);
    // Cameras removed later leave the views too.
    board.addListener(() {
      if (!board.loading && board.error == null) {
        views.prune({for (final t in board.tiles) t.camera.id});
      }
    });
    return Workspace._(sessions, board, views, fleet);
  }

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

class AmaxVmsApp extends StatefulWidget {
  const AmaxVmsApp({super.key, required this.sessions, required this.theme});

  final Sessions sessions;
  final ThemeChoice theme;

  @override
  State<AmaxVmsApp> createState() => _AmaxVmsAppState();
}

class _AmaxVmsAppState extends State<AmaxVmsApp> {
  Sessions get _sessions => widget.sessions;
  Workspace? _ws;

  /// Bumped with each workspace opened, so an older one still loading
  /// is dropped.
  int _opening = 0;

  /// Details from the sign-in form, for the server list.
  ({String address, String? fingerprint, String username})? _saved;

  @override
  void initState() {
    super.initState();
    _sessions.addListener(_sessionsChanged);
  }

  @override
  void dispose() {
    _sessions.removeListener(_sessionsChanged);
    _ws?.dispose();
    super.dispose();
  }

  String get _signature =>
      [for (final s in _sessions.signedIn) '${s.entry.slot}:${s.entry.label}']
          .join(',');

  /// Signing in to or out of a server while the app is open shows the
  /// new set of servers.
  void _sessionsChanged() {
    final ws = _ws;
    if (ws == null || ws.signature == _signature) return;
    if (_sessions.signedIn.isEmpty) {
      _close();
    } else {
      _open();
    }
  }

  Future<void> _open() async {
    final list = _sessions.signedIn;
    if (list.isEmpty) return;
    final n = ++_opening;
    final ws = await Workspace.open(list);
    if (!mounted || n != _opening) {
      ws.dispose();
      return;
    }
    final old = _ws;
    setState(() => _ws = ws);
    old?.dispose();
  }

  void _close() {
    _opening++;
    final old = _ws;
    setState(() => _ws = null);
    old?.dispose();
  }

  Future<void> _logout() async {
    _close();
    await _sessions.signOutAll();
    if (mounted) setState(() {});
  }

  void _openServers(BuildContext context) {
    Navigator.of(context).push(
      MaterialPageRoute<void>(
        builder: (_) => ServersScreen(
          sessions: _sessions,
          onOpenOne: (s) {
            Navigator.of(context).pop();
            _openOne(context, s);
          },
          finder: findServers,
        ),
      ),
    );
  }

  /// Opens one server on its own, for its settings, maps and doors.
  Future<void> _openOne(BuildContext context, Session s) async {
    final ws = await Workspace.open([s]);
    if (!context.mounted) {
      ws.dispose();
      return;
    }
    await Navigator.of(context).push(
      MaterialPageRoute<void>(
        builder: (context) => _shell(
          ws,
          onLogout: () => Navigator.of(context).pop(),
          logoutLabel: 'Close ${s.entry.label}',
        ),
      ),
    );
    ws.dispose();
  }

  VmsActions _actions(Workspace ws) {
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
        title: camera.name.isEmpty ? 'Camera ${r.id}' : camera.name,
        startAt: at,
        canExport: r.user.canAcknowledge,
        bookmarks: r.client,
        userName: r.user.username,
        isAdmin: r.user.isAdmin,
        loadAlarms: (from, to) => r.client.alarms(
          cameraId: r.id,
          after: from,
          before: to,
          limit: 1000,
        ),
      );
    }

    Future<void> update(int cameraId, CameraEdit e, {bool own = false}) {
      final r = ws.route(cameraId);
      final a = e.analytics;
      final other = board.cameras.where((c) => c.id == cameraId).firstOrNull;
      return r.client.updateCamera(
        r.id,
        recordTemplate: e.recordTemplate,
        name: own ? e.name : null,
        group: own ? e.group : null,
        location: own ? e.location : null,
        recordingOff: e.recordingOff,
        mainStreamOnly: e.mainStreamOnly,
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
                objects: a.objects,
                zones: other?.analytics?.zones ?? const [],
              ),
      );
    }

    return VmsActions(
      recordedSpans: (stream, from, to) {
        final r = ws.route(stream.cameraId);
        return r.client.recordings(r.media.playbackPort, stream.path, from, to);
      },
      reviewPlayer: (camera, stream, at, onPosition) =>
          player(camera, stream, at, embedded: true, onPosition: onPosition),
      addCamera: (context) async {
        final added = await Navigator.of(context).push(
          MaterialPageRoute<Camera>(
            builder: (_) => AddCameraPage(admin: cameraAdmin(home)),
          ),
        );
        if (added != null) {
          await board.refresh();
          final views = ws.views;
          final empty = views.current.cells.indexOf(null);
          // Added to the home server, whose ids the board keeps.
          if (empty >= 0) views.place(empty, added.id);
        }
      },
      removeCamera: (camera) async {
        final r = ws.route(camera.id);
        await r.client.deleteCamera(r.id);
        await board.refresh();
      },
      ptz: ws.fleet ?? home,
      buttons: home,
      snapshot: (camera) {
        final r = ws.route(camera.id);
        return r.client.snapshot(r.id);
      },
      recordTemplates: () async => [
        for (final t in await home.recordingTemplates()) t.name,
      ],
      editCamera: (camera, e) async {
        await update(camera.id, e, own: true);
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
            await update(id, e);
          } catch (_) {
            failed.add(other.name.isEmpty ? 'Camera $id' : other.name);
          }
        }
        await board.refresh();
        if (failed.isNotEmpty) {
          throw Exception('not copied to ${failed.join(', ')}');
        }
      },
      recordings: (context, camera, stream, {at}) => Navigator.of(context).push(
        MaterialPageRoute<void>(
          builder: (_) => player(camera, stream, at, embedded: false),
        ),
      ),
      video: (context, stream, full) {
        final r = ws.route(stream.cameraId);
        // The small stream: played when "Save data" is on, and when the
        // server is too busy for this one.
        final small = board.media.tileStream(stream.cameraId);
        final smallPath = small == null || small.path == stream.path
            ? null
            : small.path;
        final view = ValueListenableBuilder(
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
              fallbackPath: path == smallPath ? null : smallPath,
              contain: full,
            );
          },
        );
        final hide = appPrivacyZones(board.tile(stream.cameraId)?.camera);
        if (hide.isEmpty) return view;
        return Stack(
          fit: StackFit.expand,
          children: [
            view,
            PrivacyOverlay(
              zones: hide,
              videoWidth: stream.width,
              videoHeight: stream.height,
              cover: !full,
            ),
          ],
        );
      },
    );
  }

  Widget _shell(
    Workspace ws, {
    required VoidCallback onLogout,
    String logoutLabel = 'Log out',
    void Function(BuildContext context)? onServers,
  }) {
    final client = ws.home.client;
    return Builder(
      builder: (context) => HomeShell(
        key: ObjectKey(ws),
        board: ws.board,
        views: ws.views,
        user: ws.home.user,
        theme: widget.theme,
        onLogout: onLogout,
        logoutLabel: logoutLabel,
        onServers: onServers == null ? null : () => onServers(context),
        serverName: ws.fleet == null ? null : ws.home.entry.label,
        actions: _actions(ws),
        maps: client,
        bookmarks: client,
        objects: client,
        admin: client,
        onChangePassword: client.changePassword,
        twoFactor: client,
        doors: client,
        exports: client,
      ),
    );
  }

  Widget _start() {
    final servers = _sessions.book.servers;
    if (servers.length > 1) {
      return ServersScreen(
        sessions: _sessions,
        onOpen: _open,
        finder: findServers,
      );
    }
    final entry = servers.firstOrNull;
    final saved = entry?.saved ?? const SavedServer();
    return ConnectScreen(
      key: ValueKey(saved.address),
      saved: saved,
      clientFactory: _sessions.clientFactory,
      relayClientFactory: _sessions.relayClientFactory,
      onSave: (s) async => _saved = (
        address: s.address,
        fingerprint: s.fingerprint,
        username: s.username,
      ),
      onConnected: (client, user) async {
        await _sessions.signedInTo(entry, _saved!, client, user);
        await _open();
      },
      finder: findServers,
      footer: Builder(
        builder: (context) => TextButton(
          key: const Key('several-servers'),
          onPressed: () => Navigator.of(context).push(
            MaterialPageRoute<void>(
              builder: (context) => ServersScreen(
                sessions: _sessions,
                onOpen: () {
                  Navigator.of(context).pop();
                  _open();
                },
                finder: findServers,
              ),
            ),
          ),
          child: const Text('Sign in to several servers'),
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final ws = _ws;
    return ValueListenableBuilder(
      valueListenable: widget.theme,
      builder: (context, mode, _) => MaterialApp(
        title: 'Amax VMS',
        theme: buildTheme(Brightness.light),
        darkTheme: buildTheme(Brightness.dark),
        themeMode: mode,
        home: ws == null
            ? _start()
            : _shell(ws, onLogout: _logout, onServers: _openServers),
      ),
    );
  }
}
