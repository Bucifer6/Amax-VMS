import 'dart:async';

import 'package:flutter_webrtc/flutter_webrtc.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart';

/// Plays one stream from the media server over WebRTC (WHEP), and
/// reconnects by itself if the stream stops.
class LiveView extends StatefulWidget {
  const LiveView({
    super.key,
    required this.client,
    required this.port,
    required this.path,
    this.fit = RTCVideoViewObjectFit.RTCVideoViewObjectFitCover,
    this.iceServers = const [],
  });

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

class _LiveViewState extends State<LiveView> {
  final _renderer = RTCVideoRenderer();
  RTCPeerConnection? _pc;
  Uri? _session;
  Timer? _retry;
  int _failures = 0;
  bool _playing = false;
  String? _error;
  bool _disposed = false;

  @override
  void initState() {
    super.initState();
    _renderer.initialize().then((_) {
      _renderer.onFirstFrameRendered = () {
        _failures = 0;
        if (mounted) setState(() => _playing = true);
      };
      _connect();
    });
  }

  @override
  void didUpdateWidget(LiveView old) {
    super.didUpdateWidget(old);
    if (old.path != widget.path || old.port != widget.port) {
      _restart(Duration.zero);
    }
  }

  Future<void> _connect() async {
    if (_disposed) return;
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
        widget.path,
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
    _retry?.cancel();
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
        if (!_playing)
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
