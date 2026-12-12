import 'package:flutter_webrtc/flutter_webrtc.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import 'live_engine.dart';
import 'live_view.dart';
import 'player_live_view.dart';

/// Live video for one stream, played with WebRTC or the media player as
/// the device's [LiveEngineChoice] says, switching to the media player
/// when WebRTC shows no picture.
class LiveVideo extends StatefulWidget {
  const LiveVideo({
    super.key,
    required this.client,
    required this.webrtcPort,
    required this.rtspsPort,
    required this.path,
    this.cameraId,
    this.iceServers = const [],
    this.fallbackPath,
    this.contain = false,
  });

  /// The camera's small stream, which WebRTC plays when the server
  /// refuses [path] because it is busy.
  final String? fallbackPath;

  final ApiClient client;
  final int webrtcPort;

  /// The media server's RTSPS port; 0 when it can't be reached (relay).
  final int rtspsPort;
  final String path;

  /// The app's id for the camera, for its sound; read from [path] when
  /// not given.
  final int? cameraId;
  final List<String> iceServers;

  /// Show the whole picture (full view) rather than filling the tile.
  final bool contain;

  @override
  State<LiveVideo> createState() => _LiveVideoState();
}

class _LiveVideoState extends State<LiveVideo> {
  final _choice = LiveEngineChoice.instance;
  late bool _player = _choice.startWithPlayer(widget.rtspsPort);

  @override
  void initState() {
    super.initState();
    _choice.addListener(_changed);
  }

  void _changed() {
    if (mounted) {
      setState(() => _player = _choice.startWithPlayer(widget.rtspsPort));
    }
  }

  @override
  void dispose() {
    _choice.removeListener(_changed);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    if (_player) {
      return PlayerLiveView(
        client: widget.client,
        port: widget.rtspsPort,
        path: widget.path,
        cameraId: widget.cameraId,
        fit: widget.contain ? BoxFit.contain : BoxFit.cover,
      );
    }
    return LiveView(
      client: widget.client,
      port: widget.webrtcPort,
      iceServers: widget.iceServers,
      path: widget.path,
      cameraId: widget.cameraId,
      fallbackPath: widget.fallbackPath,
      fit: widget.contain
          ? RTCVideoViewObjectFit.RTCVideoViewObjectFitContain
          : RTCVideoViewObjectFit.RTCVideoViewObjectFitCover,
      onNoPicture: _choice.fallBackToPlayer(widget.rtspsPort)
          ? () {
              if (mounted) setState(() => _player = true);
            }
          : null,
    );
  }
}
