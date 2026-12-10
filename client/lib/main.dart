import 'package:flutter_webrtc/flutter_webrtc.dart';
import 'package:material_ui/material_ui.dart';
import 'package:media_kit/media_kit.dart';

import 'api/client.dart';
import 'api/models.dart';
import 'screens/cameras.dart';
import 'screens/add_camera.dart';
import 'screens/connect.dart';
import 'screens/playback.dart';
import 'state/board.dart';
import 'state/saved.dart';
import 'video/live_view.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  MediaKit.ensureInitialized();
  final saved = await SavedServer.load();
  runApp(AmaxVmsApp(saved: saved));
}

class AmaxVmsApp extends StatefulWidget {
  const AmaxVmsApp({super.key, required this.saved});

  final SavedServer saved;

  @override
  State<AmaxVmsApp> createState() => _AmaxVmsAppState();
}

class _AmaxVmsAppState extends State<AmaxVmsApp> {
  late SavedServer _saved = widget.saved;
  ApiClient? _client;
  User? _user;
  Board? _board;

  void _connected(ApiClient client, User user) {
    final board = Board(client)..start();
    setState(() {
      _client = client;
      _user = user;
      _board = board;
    });
  }

  Future<void> _logout() async {
    final client = _client;
    _board?.dispose();
    setState(() {
      _client = null;
      _user = null;
      _board = null;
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

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'Amax VMS',
      theme: ThemeData(
        colorSchemeSeed: const Color(0xFF1F5FAD),
        useMaterial3: true,
      ),
      darkTheme: ThemeData(
        colorSchemeSeed: const Color(0xFF1F5FAD),
        brightness: Brightness.dark,
        useMaterial3: true,
      ),
      home: _board == null
          ? ConnectScreen(
              key: ValueKey(_saved.address),
              saved: _saved,
              onConnected: _connected,
              onSave: (s) => s.save(),
            )
          : CamerasScreen(
              board: _board!,
              user: _user!,
              onLogout: _logout,
              onAddCamera: (context) async {
                final added = await Navigator.of(context).push(
                  MaterialPageRoute<Camera>(
                    builder: (_) => AddCameraPage(admin: cameraAdmin(_client!)),
                  ),
                );
                if (added != null) _board?.refresh();
              },
              onRemoveCamera: (camera) async {
                await _client!.deleteCamera(camera.id);
                await _board?.refresh();
              },
              onRecordings: (context, camera, stream) =>
                  Navigator.of(context).push(
                    MaterialPageRoute<void>(
                      builder: (_) => PlaybackPage(
                        client: _client!,
                        media: _board!.media,
                        stream: stream,
                        title: camera.name.isEmpty
                            ? 'Camera ${camera.id}'
                            : camera.name,
                      ),
                    ),
                  ),
              videoBuilder: (context, stream, full) => LiveView(
                key: ValueKey(stream.path),
                client: _client!,
                port: _board!.media.webrtcPort,
                path: stream.path,
                fit: full
                    ? RTCVideoViewObjectFit.RTCVideoViewObjectFitContain
                    : RTCVideoViewObjectFit.RTCVideoViewObjectFitCover,
              ),
            ),
    );
  }
}
