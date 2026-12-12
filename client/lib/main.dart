import 'package:material_ui/material_ui.dart';
import 'package:media_kit/media_kit.dart';

import 'api/client.dart';
import 'api/finder.dart';
import 'api/models.dart';
import 'screens/add_camera.dart';
import 'screens/connect.dart';
import 'screens/playback.dart';
import 'screens/shell.dart';
import 'state/alarm_tiles.dart';
import 'state/board.dart';
import 'state/data_saver.dart';
import 'state/overlays.dart';
import 'state/saved.dart';
import 'state/views.dart';
import 'ui/theme.dart';
import 'ui/widgets.dart';
import 'video/live_engine.dart';
import 'video/live_video.dart';
import 'ui/privacy.dart';
import 'web/web_page.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  MediaKit.ensureInitialized();
  final saved = await SavedServer.load();
  final theme = await ThemeChoice.load();
  await dataSaver.load();
  await OverlayPrefs.instance.load();
  await LiveEngineChoice.load();
  runApp(AmaxVmsApp(saved: saved, theme: theme));
}

class AmaxVmsApp extends StatefulWidget {
  const AmaxVmsApp({super.key, required this.saved, required this.theme});

  final SavedServer saved;
  final ThemeChoice theme;

  @override
  State<AmaxVmsApp> createState() => _AmaxVmsAppState();
}

class _AmaxVmsAppState extends State<AmaxVmsApp> {
  late SavedServer _saved = widget.saved;
  ApiClient? _client;
  User? _user;
  Board? _board;
  Views? _views;

  Future<void> _connected(ApiClient client, User user) async {
    final store = ViewStore(client.base.authority);
    final saved = await store.load();
    final board = Board(client);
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
    // New alarms come up on live tiles until acknowledged.
    AlarmTiles(board, views);
    if (!mounted) {
      board.dispose();
      return;
    }
    setState(() {
      _client = client;
      _user = user;
      _board = board;
      _views = views;
    });
  }

  Future<void> _logout() async {
    final client = _client;
    _board?.dispose();
    _views?.dispose();
    setState(() {
      _client = null;
      _user = null;
      _board = null;
      _views = null;
    });
    try {
      await client?.logout();
    } catch (_) {
      // The session ends on the server when it expires anyway.
    }
    client?.close();
    _saved = await SavedServer.load();
    if (mounted) setState(() {});
  }

  VmsActions _actions() {
    final client = _client!;
    final board = _board!;
    PlaybackPage player(
      Camera camera,
      StreamPath stream,
      DateTime? at, {
      required bool embedded,
      ValueChanged<DateTime>? onPosition,
    }) => PlaybackPage(
      embedded: embedded,
      onPosition: onPosition,
      client: client,
      media: board.media,
      stream: stream,
      privacy: appPrivacyZones(camera),
      title: camera.name.isEmpty ? 'Camera ${camera.id}' : camera.name,
      startAt: at,
      canExport: _user!.canAcknowledge,
      bookmarks: client,
      userName: _user!.username,
      isAdmin: _user!.isAdmin,
      loadAlarms: (from, to) => client.alarms(
        cameraId: camera.id,
        after: from,
        before: to,
        limit: 1000,
      ),
    );
    return VmsActions(
      webPage: platformWebPage,
      recordedSpans: (stream, from, to) =>
          client.recordings(board.media.playbackPort, stream.path, from, to),
      reviewPlayer: (camera, stream, at, onPosition) =>
          player(camera, stream, at, embedded: true, onPosition: onPosition),
      addCamera: (context) async {
        final added = await Navigator.of(context).push(
          MaterialPageRoute<Camera>(
            builder: (_) => AddCameraPage(admin: cameraAdmin(client)),
          ),
        );
        if (added != null) {
          await board.refresh();
          final views = _views!;
          final empty = [for (var i = 0; i < views.current.cells.length; i++) i]
              .where(views.current.isFree)
              .firstOrNull;
          if (empty != null) views.place(empty, added.id);
        }
      },
      removeCamera: (camera) async {
        await client.deleteCamera(camera.id);
        await board.refresh();
      },
      ptz: client,
      buttons: client,
      snapshot: (camera) => client.snapshot(camera.id),
      recordTemplates: () async => [
        for (final t in await client.recordingTemplates()) t.name,
      ],
      editCamera: (camera, e) async {
        await client.updateCamera(
          camera.id,
          recordTemplate: e.recordTemplate,
          name: e.name,
          group: e.group,
          location: e.location,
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
          analytics: e.analytics,
        );
        if (e.privacy case final zones?) {
          await client.setPrivacy(camera.id, zones);
        }
        // The same recording and analytics settings for the cameras
        // chosen; each keeps its own name, group and zones.
        final failed = <String>[];
        for (final id in e.copyTo) {
          final other = board.cameras.where((c) => c.id == id).firstOrNull;
          if (other == null) continue;
          final a = e.analytics;
          try {
            await client.updateCamera(
              id,
              recordTemplate: e.recordTemplate,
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
              analytics: a == null
                  ? null
                  : Analytics(
                      motion: a.motion,
                      sensitivity: a.sensitivity,
                      objects: a.objects,
                      targets: a.targets,
                      // Zones and rules are drawn on each camera's own
                      // picture, so each keeps its own.
                      zones: other.analytics?.zones ?? const [],
                      rules: other.analytics?.rules ?? const [],
                    ),
            );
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
              key: ValueKey(path),
              client: client,
              webrtcPort: board.media.webrtcPort,
              rtspsPort: board.media.rtspsPort,
              iceServers: board.media.iceServers,
              path: path,
              cameraId: stream.cameraId,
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

  @override
  Widget build(BuildContext context) {
    return ValueListenableBuilder(
      valueListenable: widget.theme,
      builder: (context, mode, _) => MaterialApp(
        title: 'Amax VMS',
        theme: buildTheme(Brightness.light),
        darkTheme: buildTheme(Brightness.dark),
        themeMode: mode,
        home: _board == null
            ? ConnectScreen(
                key: ValueKey(_saved.address),
                saved: _saved,
                onConnected: _connected,
                onSave: (s) => s.save(),
                finder: findServers,
              )
            : HomeShell(
                board: _board!,
                views: _views!,
                user: _user!,
                theme: widget.theme,
                onLogout: _logout,
                actions: _actions(),
                maps: _client,
                bookmarks: _client,
                objects: _client,
                admin: _client,
                onChangePassword: _client!.changePassword,
                twoFactor: _client,
                doors: _client,
                exports: _client,
              ),
      ),
    );
  }
}
