import 'dart:async';

import 'package:flutter_webrtc/flutter_webrtc.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart';

/// Plays one stream from the media server over WebRTC (WHEP), and
/// reconnects by itself if the stream stops.
///
/// To spare the server, the network and the phone's battery and data, it
/// only streams while it can be seen: it stops when the app goes to the
/// background or another page covers it, and starts again when it is back.
/// When the server refuses [path] (it is busy, or the user watches too
/// many streams) it plays [fallbackPath], the camera's small stream, and
/// tries [path] again a minute later.
class LiveView extends StatefulWidget {
  const LiveView({
    super.key,
    required this.client,
    required this.port,
    required this.path,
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
  final RTCVideoViewObjectFit fit;

  @override
  State<LiveView> createState() => _LiveViewState();
}

class _LiveViewState extends State<LiveView> with WidgetsBindingObserver {
  final _renderer = RTCVideoRenderer();

  /// The path playing: [LiveView.path], or its fallback while the server
  /// refuses it.
  late String _path = widget.path;
  Timer? _backToBest;

  /// Whether the app is in front and this view on a visible page.
  bool _foreground = true;
  bool _onScreen = true;
  bool get _wanted => _foreground && _onScreen;
  bool _ready = false;
  Timer? _pause;
  RTCPeerConnection? _pc;
  Uri? _session;
  Timer? _retry;
  int _failures = 0;
  bool _playing = false;
  String? _error;
  bool _disposed = false;
  Timer? _noPicture;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    final life = WidgetsBinding.instance.lifecycleState;
    _foreground = life == null || life == AppLifecycleState.resumed;
    _renderer.initialize().then((_) {
      _renderer.onFirstFrameRendered = () {
        _failures = 0;
        _noPicture?.cancel();
        if (mounted) setState(() => _playing = true);
      };
      _ready = true;
      if (_wanted) _connect();
    });
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    // Pages under another full-screen page have their tickers turned off.
    _setVisible(onScreen: TickerMode.valuesOf(context).enabled);
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    _setVisible(foreground: state == AppLifecycleState.resumed);
  }

  void _setVisible({bool? foreground, bool? onScreen}) {
    final was = _wanted;
    _foreground = foreground ?? _foreground;
    _onScreen = onScreen ?? _onScreen;
    if (_wanted == was || !_ready || _disposed) return;
    _pause?.cancel();
    if (_wanted) {
      _restart(Duration.zero);
    } else {
      // A short wait, so a quick switch away and back keeps playing.
      _pause = Timer(const Duration(seconds: 2), () {
        if (_wanted || _disposed) return;
        _retry?.cancel();
        _teardown();
        if (mounted) setState(() => _playing = false);
      });
    }
  }

  @override
  void didUpdateWidget(LiveView old) {
    super.didUpdateWidget(old);
    if (old.path != widget.path || old.port != widget.port) {
      _backToBest?.cancel();
      _path = widget.path;
      _restart(Duration.zero);
    }
  }

  Future<void> _connect() async {
    if (_disposed || !_wanted) return;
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
      final pc = await createPeerConnection({
        'iceServers': <Map<String, dynamic>>[
          for (final u in widget.iceServers) {'urls': u},
        ],
        'sdpSemantics': 'unified-plan',
      });
      if (_disposed) {
        await pc.close();
        return;
      }
      _pc = pc;
      pc.onTrack = (e) {
        if (e.track.kind == 'video' && e.streams.isNotEmpty) {
          _renderer.srcObject = e.streams.first;
        }
      };
      pc.onConnectionState = (s) {
        if (s == RTCPeerConnectionState.RTCPeerConnectionStateFailed ||
            s == RTCPeerConnectionState.RTCPeerConnectionStateDisconnected) {
          _fail('The stream stopped. Reconnecting.');
        }
      };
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
      await pc.setLocalDescription(await pc.createOffer());
      // On a local network host candidates arrive at once; don't wait long.
      await gathered.future.timeout(
        const Duration(seconds: 3),
        onTimeout: () {},
      );
      final offer = await pc.getLocalDescription();
      final answer = await widget.client.whepOffer(
        widget.port,
        _path,
        offer!.sdp!,
      );
      if (_disposed || _pc != pc) {
        // Restarted while waiting: end the session this answer opened.
        if (answer.session != null) widget.client.whepClose(answer.session!);
        return;
      }
      _session = answer.session;
      await pc.setRemoteDescription(
        RTCSessionDescription(answer.sdp, 'answer'),
      );
      if (mounted) setState(() => _error = null);
    } on ApiException catch (e) {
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
      _fail(e.toString());
    } catch (e) {
      _fail('Cannot play this stream: $e');
    }
  }

  void _fail(String message) {
    if (_disposed) return;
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
    if (!_wanted) return;
    _retry = Timer(after, _connect);
  }

  void _teardown() {
    final pc = _pc, session = _session;
    _pc = null;
    _session = null;
    if (session != null) widget.client.whepClose(session);
    pc?.onConnectionState = null;
    pc?.close();
    _renderer.srcObject = null;
  }

  @override
  void dispose() {
    _disposed = true;
    WidgetsBinding.instance.removeObserver(this);
    _pause?.cancel();
    _backToBest?.cancel();
    _retry?.cancel();
    _noPicture?.cancel();
    _teardown();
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
                  color: Color(0x99000000),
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
