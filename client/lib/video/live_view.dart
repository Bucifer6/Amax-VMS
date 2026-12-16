import 'dart:async';
import 'dart:typed_data';

import 'package:flutter_webrtc/flutter_webrtc.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../state/live_audio.dart';
import '../ui/theme.dart';
import 'live_frames.dart';
import 'seen.dart';
import 'stream_keeper.dart';

/// Makes the native peer connection for a stream; tests swap in a fake.
@visibleForTesting
Future<RTCPeerConnection> Function(Map<String, dynamic> config) createPeer =
    createPeerConnection;

/// Ends a peer connection for good. Closing alone leaves the native
/// connection and its event listener behind, so it is disposed as well.
Future<void> closePeer(RTCPeerConnection pc) async {
  pc.onTrack = null;
  pc.onConnectionState = null;
  pc.onIceGatheringState = null;
  try {
    await pc.close();
  } catch (_) {
    // Already closed: disposing still frees it.
  }
  try {
    await pc.dispose();
  } catch (_) {
    // The platform no longer knows it: nothing is left to free.
  }
}

/// Plays one stream from the media server over WebRTC (WHEP), and
/// reconnects by itself if the stream stops.
///
/// To spare the server, the network and the phone's battery and data, it
/// only streams while it can be seen: it stops when the app goes to the
/// background or another page covers it, and starts again when it is back.
/// A connection that drops for a moment is given a few seconds to come
/// back before it reconnects, and one that played and ends (as servers
/// after 0.19.0 end streams to check the sign-in again) reconnects once
/// at once, quietly. When the server refuses [path] (it is busy, or the
/// user watches too many streams) it plays [fallbackPath], the camera's
/// small stream, and tries [path] again a minute later. When the sign-in
/// has ended it stops and says so.
class LiveView extends StatefulWidget {
  const LiveView({
    super.key,
    required this.client,
    required this.port,
    required this.path,
    this.cameraId,
    this.fit = RTCVideoViewObjectFit.RTCVideoViewObjectFitCover,
    this.iceServers = const [],
    this.fallbackPath,
    this.onNoPicture,
  });

  /// The camera's small stream, played when the server refuses [path].
  final String? fallbackPath;

  /// Called once if no picture has shown 8 seconds after connecting, for
  /// switching to another way of playing.
  final VoidCallback? onNoPicture;

  /// STUN servers for reaching the media server from outside its site.
  final List<String> iceServers;

  final ApiClient client;
  final int port;

  /// The media server path, such as "cam1_lo".
  final String path;

  /// The app's id for the camera, for its sound; read from [path] when
  /// not given.
  final int? cameraId;
  final RTCVideoViewObjectFit fit;

  /// How long a dropped connection may take to come back by itself.
  static const dropGrace = Duration(seconds: 5);

  @override
  State<LiveView> createState() => _LiveViewState();
}

class _LiveViewState extends State<LiveView> {
  final _renderer = RTCVideoRenderer();
  late final _seen = StreamWhenSeen(_seenChanged);

  /// Counts connects and teardowns, so a connect overtaken by a newer one
  /// stops at its next step and leaves the newer one alone.
  int _generation = 0;
  Timer? _dropped;

  /// The path playing: [LiveView.path], or its fallback while the server
  /// refuses it.
  late String _path = widget.path;
  Timer? _backToBest;

  /// Whether the app is in front and this view on a visible page.
  bool get _wanted => _seen.wanted;
  bool _ready = false;
  RTCPeerConnection? _pc;
  Uri? _session;
  Timer? _retry;
  int _failures = 0;
  bool _playing = false;
  String? _error;
  bool _disposed = false;
  Timer? _noPicture;
  late StreamKeeper _keeper = StreamKeeper(
    widget.client,
    onSignedOut: _stopSignedOut,
  );

  // Sound: asked for only while the user listens to this camera, so other
  // tiles don't play it or spend the bandwidth.
  late int? _camera = widget.cameraId ?? LiveAudio.cameraOfPath(widget.path);
  MediaStreamTrack? _audioTrack;
  bool _withAudio = false;

  bool get _wantsAudio =>
      _camera != null && LiveAudio.instance.plays(_camera!, this);

  void _audioChanged() {
    if (_disposed) return;
    final want = _wantsAudio;
    if (want && !_withAudio && _pc != null) {
      _restart(Duration.zero); // connect again, asking for the sound
      return;
    }
    _applyAudio();
  }

  void _applyAudio() {
    final t = _audioTrack;
    if (t == null) return;
    final on = _wantsAudio;
    t.enabled = on;
    if (on) {
      // The native volume runs 0 to 10.
      Helper.setVolume(LiveAudio.instance.volume * 10, t).catchError((_) {});
    }
  }

  @override
  void initState() {
    super.initState();
    if (_camera != null) LiveAudio.instance.join(_camera!, this);
    LiveAudio.instance.addListener(_audioChanged);
    _renderer.initialize().then((_) {
      if (_disposed) return;
      _renderer.onFirstFrameRendered = () {
        _failures = 0;
        _noPicture?.cancel();
        _keeper.picture();
        if (mounted) setState(() => _playing = true);
      };
      _ready = true;
      if (_wanted && _pc == null) _connect();
    });
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _seen.onScreen(TickerMode.valuesOf(context).enabled);
    final frames = LiveFramesScope.of(context);
    if (frames != _frames) {
      _frames?.unregister(this);
      _frames = frames?..register(this, _grabFrame);
    }
  }

  /// The tile this view is in, for "Save picture".
  LiveFrames? _frames;

  /// The frame on screen as PNG, or null when nothing plays yet.
  Future<Uint8List?> _grabFrame() async {
    if (!_playing || _disposed) return null;
    final tracks = _renderer.srcObject?.getVideoTracks() ?? const [];
    if (tracks.isEmpty) return null;
    final frame = await tracks.first.captureFrame();
    return frame.asUint8List();
  }

  void _seenChanged(bool wanted) {
    if (!_ready || _disposed) return;
    if (wanted) {
      _restart(Duration.zero);
    } else {
      _retry?.cancel();
      _teardown();
      if (mounted) setState(() => _playing = false);
    }
  }

  @override
  void didUpdateWidget(LiveView old) {
    super.didUpdateWidget(old);
    if (old.client != widget.client) {
      _keeper.dispose();
      _keeper = StreamKeeper(widget.client, onSignedOut: _stopSignedOut);
      if (mounted) setState(() => _error = null);
      _restart(Duration.zero);
    }
    if (old.path != widget.path || old.port != widget.port) {
      _backToBest?.cancel();
      _path = widget.path;
      final cam = widget.cameraId ?? LiveAudio.cameraOfPath(widget.path);
      if (cam != _camera) {
        if (_camera != null) LiveAudio.instance.leave(_camera!, this);
        _camera = cam;
        if (cam != null) LiveAudio.instance.join(cam, this);
      }
      _restart(Duration.zero);
    }
  }

  Future<void> _connect() async {
    if (_disposed || !_wanted || !_ready) return;
    if (_keeper.signedOut) {
      _stopSignedOut();
      return;
    }
    if (_pc != null) _teardown();
    final gen = ++_generation;
    bool stale() => _disposed || gen != _generation;
    if (widget.onNoPicture != null && !_playing) {
      _noPicture ??= Timer(const Duration(seconds: 8), () {
        if (_playing || _disposed) return;
        if (_wanted) {
          widget.onNoPicture!();
        } else {
          _noPicture = null; // hidden: start counting again when shown
        }
      });
    }
    try {
      final pc = await createPeer({
        'iceServers': <Map<String, dynamic>>[
          for (final u in widget.iceServers) {'urls': u},
        ],
        'sdpSemantics': 'unified-plan',
      });
      if (stale()) {
        unawaited(closePeer(pc));
        return;
      }
      _pc = pc;
      pc.onTrack = (e) {
        if (stale()) return;
        if (e.track.kind == 'video' && e.streams.isNotEmpty) {
          _renderer.srcObject = e.streams.first;
        } else if (e.track.kind == 'audio') {
          _audioTrack = e.track;
          _applyAudio();
        }
      };
      pc.onConnectionState = (s) => _connectionState(gen, s);
      final gathered = Completer<void>();
      pc.onIceGatheringState = (s) {
        if (s == RTCIceGatheringState.RTCIceGatheringStateComplete &&
            !gathered.isCompleted) {
          gathered.complete();
        }
      };
      await pc.addTransceiver(
        kind: RTCRtpMediaType.RTCRtpMediaTypeVideo,
        init: RTCRtpTransceiverInit(direction: TransceiverDirection.RecvOnly),
      );
      if (stale()) return;
      _withAudio = _wantsAudio;
      if (_withAudio) {
        await pc.addTransceiver(
          kind: RTCRtpMediaType.RTCRtpMediaTypeAudio,
          init: RTCRtpTransceiverInit(direction: TransceiverDirection.RecvOnly),
        );
        if (stale()) return;
      }
      await pc.setLocalDescription(await pc.createOffer());
      if (stale()) return;
      // On a local network host candidates arrive at once; don't wait long.
      await gathered.future.timeout(
        const Duration(seconds: 3),
        onTimeout: () {},
      );
      if (stale()) return;
      final offer = await pc.getLocalDescription();
      if (stale()) return;
      final answer = await widget.client.whepOffer(
        widget.port,
        _path,
        offer!.sdp!,
      );
      if (stale() || _pc != pc) {
        // Restarted while waiting: end the session this answer opened.
        if (answer.session != null) widget.client.whepClose(answer.session!);
        return;
      }
      _session = answer.session;
      await pc.setRemoteDescription(
        RTCSessionDescription(answer.sdp, 'answer'),
      );
      if (stale()) return;
      if (mounted) setState(() => _error = null);
    } on ApiException catch (e) {
      // A connect overtaken by a newer one says nothing.
      if (stale()) return;
      // The media server turns a stream down the same way when the server
      // is busy and when the sign-in has ended: the API tells which.
      if (e.statusCode == 401 && (!await _keeper.check() || stale())) return;
      final fallback = widget.fallbackPath;
      if (e.statusCode == 401 && fallback != null && _path != fallback) {
        // Refused: most likely the server is busy. The small stream costs
        // far less; try the full one again in a minute.
        _path = fallback;
        _backToBest?.cancel();
        _backToBest = Timer(const Duration(minutes: 1), () {
          if (_disposed || _path == widget.path) return;
          _path = widget.path;
          if (_wanted) _restart(Duration.zero);
        });
        if (mounted) setState(() {});
        _restart(Duration.zero);
        return;
      }
      _fail(e.message);
    } on UntrustedCertificate catch (e) {
      if (!stale()) _fail(e.toString());
    } catch (e) {
      if (!stale()) _fail('Cannot play this stream: $e');
    }
  }

  /// A failed connection reconnects. One that drops is given a few
  /// seconds, as it often comes back by itself after a network blip.
  void _connectionState(int gen, RTCPeerConnectionState s) {
    if (_disposed || gen != _generation) return;
    switch (s) {
      case RTCPeerConnectionState.RTCPeerConnectionStateFailed:
        _ended();
      case RTCPeerConnectionState.RTCPeerConnectionStateDisconnected:
        _dropped ??= Timer(LiveView.dropGrace, () {
          _dropped = null;
          if (!_disposed && gen == _generation) _ended();
        });
      case RTCPeerConnectionState.RTCPeerConnectionStateConnected:
        _dropped?.cancel();
        _dropped = null;
      default:
        break;
    }
  }

  /// The stream ended. One that was playing reconnects at once without a
  /// message, once; else it says so and reconnects after a while.
  void _ended() {
    if (_disposed) return;
    if (_keeper.quietReconnect()) {
      if (mounted) setState(() => _playing = false);
      _restart(Duration.zero);
      return;
    }
    _fail('The stream stopped. Reconnecting.');
  }

  /// The sign-in has ended: stop for good and say so.
  void _stopSignedOut() {
    if (_disposed) return;
    _retry?.cancel();
    _backToBest?.cancel();
    _noPicture?.cancel();
    _teardown();
    if (mounted) {
      setState(() {
        _playing = false;
        _error = signedOutText;
      });
    }
  }

  void _fail(String message) {
    if (_disposed) return;
    if (_keeper.signedOut) {
      _stopSignedOut();
      return;
    }
    _failures++;
    if (mounted) {
      setState(() {
        _error = message;
        _playing = false;
      });
    }
    // Back off: 2, 4, 8, 16, then every 30 seconds.
    final secs = _failures >= 5 ? 30 : 1 << _failures;
    _restart(Duration(seconds: secs));
  }

  void _restart(Duration after) {
    _retry?.cancel();
    _teardown();
    if (_keeper.signedOut) {
      _stopSignedOut();
      return;
    }
    if (!_wanted) return;
    _retry = Timer(after, _connect);
  }

  void _teardown() {
    _generation++;
    _keeper.stopped();
    _dropped?.cancel();
    _dropped = null;
    final pc = _pc, session = _session;
    _pc = null;
    _session = null;
    _audioTrack = null;
    if (session != null) widget.client.whepClose(session);
    if (pc != null) unawaited(closePeer(pc));
    if (_ready) _renderer.srcObject = null;
  }

  @override
  void dispose() {
    _disposed = true;
    _frames?.unregister(this);
    LiveAudio.instance.removeListener(_audioChanged);
    if (_camera != null) LiveAudio.instance.leave(_camera!, this);
    _seen.dispose();
    _backToBest?.cancel();
    _retry?.cancel();
    _noPicture?.cancel();
    _teardown();
    _keeper.dispose();
    _renderer.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return Stack(
      fit: StackFit.expand,
      children: [
        RTCVideoView(_renderer, objectFit: widget.fit),
        if (_playing && _path != widget.path)
          const Positioned(
            left: 6,
            bottom: 6,
            child: Tooltip(
              message:
                  'The server is busy, so this shows the camera\'s small '
                  'stream. The full one is tried again in a minute.',
              child: DecoratedBox(
                decoration: BoxDecoration(
                  color: VideoColors.shade,
                  borderRadius: BorderRadius.all(Radius.circular(4)),
                ),
                child: Padding(
                  padding: EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                  child: Text(
                    'Lower quality',
                    style: TextStyle(color: Colors.white, fontSize: 11),
                  ),
                ),
              ),
            ),
          ),
        if (!_playing && _wanted)
          Center(
            child: _error == null
                ? const SizedBox.square(
                    dimension: 24,
                    child: CircularProgressIndicator(
                      strokeWidth: 2,
                      color: Colors.white54,
                    ),
                  )
                : Padding(
                    padding: const EdgeInsets.all(12),
                    child: Text(
                      _error!,
                      textAlign: TextAlign.center,
                      style: const TextStyle(
                        color: Colors.white70,
                        fontSize: 12,
                      ),
                    ),
                  ),
          ),
      ],
    );
  }
}
