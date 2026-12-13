import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:media_kit/media_kit.dart';
import 'package:media_kit_video/media_kit_video.dart';

import '../api/client.dart';
import '../state/live_audio.dart';
import 'rtsp_tunnel.dart';
import 'seen.dart';

/// Plays one live stream with the media player (libmpv) over the server's
/// RTSPS port, and reconnects by itself if the stream stops.
///
/// Like the WebRTC view, it only plays while it can be seen: it stops a
/// couple of seconds after the app goes to the background or another
/// page covers it, and starts again when it is back.
///
/// This is the same player that plays recordings. Desktop apps use it for
/// live video where WebRTC connects but can't show a picture, as on some
/// Windows PCs.
class PlayerLiveView extends StatefulWidget {
  const PlayerLiveView({
    super.key,
    required this.client,
    required this.port,
    required this.path,
    this.cameraId,
    this.fit = BoxFit.cover,
  });

  final ApiClient client;

  /// The media server's RTSPS port.
  final int port;

  /// The media server path, such as "cam1_lo".
  final String path;

  /// The app's id for the camera, for its sound; read from [path] when
  /// not given.
  final int? cameraId;
  final BoxFit fit;

  @override
  State<PlayerLiveView> createState() => _PlayerLiveViewState();
}

class _PlayerLiveViewState extends State<PlayerLiveView> {
  late final Player _player = Player(
    configuration: const PlayerConfiguration(
      muted: true,
      // A small buffer: live video should stay close to now.
      bufferSize: 4 * 1024 * 1024,
      protocolWhitelist: ['rtsp', 'rtp', 'udp', 'tcp', 'tls', 'data'],
    ),
  );
  late final VideoController _video = VideoController(_player);
  late final _seen = StreamWhenSeen(_seenChanged);
  bool _begun = false;
  final _subs = <StreamSubscription<Object?>>[];
  Timer? _retry;
  Timer? _watchdog;
  int _failures = 0;
  bool _playing = false;
  String? _error;
  bool _disposed = false;
  String? _lastError;

  late int? _camera = widget.cameraId ?? LiveAudio.cameraOfPath(widget.path);
  bool? _audioOn;

  /// Plays the camera's sound while the user listens to it here.
  Future<void> _applyAudio() async {
    if (_disposed || !_configured) return;
    final on = _camera != null && LiveAudio.instance.plays(_camera!, this);
    try {
      if (on != _audioOn) {
        _audioOn = on;
        final p = _player.platform;
        if (p is NativePlayer) await p.setProperty('aid', on ? 'auto' : 'no');
      }
      await _player.setVolume(on ? LiveAudio.instance.volume * 100 : 0);
    } catch (_) {
      // Sound is a bonus: video carries on without it.
    }
  }

  @override
  void initState() {
    super.initState();
    if (_camera != null) LiveAudio.instance.join(_camera!, this);
    LiveAudio.instance.addListener(_applyAudio);
    _subs
      ..add(
        _player.stream.width.listen((w) {
          if (w != null && w > 0 && !_playing) {
            _failures = 0;
            _watchdog?.cancel();
            if (mounted) {
              setState(() {
                _playing = true;
                _error = null;
              });
            }
          }
        }),
      )
      ..add(
        // libmpv reports errors it recovers from, such as a hardware
        // decoder it can't use before it decodes in software, so an error
        // is only shown; the watchdog retries if no picture comes.
        _player.stream.error.listen((e) {
          if (!_playing) _lastError = withoutSignIn(e, widget.client.token);
        }),
      )
      ..add(
        _player.stream.completed.listen((done) {
          if (done) _fail('The stream stopped. Reconnecting.');
        }),
      );
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _seen.onScreen(TickerMode.valuesOf(context).enabled);
    if (!_begun) {
      _begun = true;
      if (_seen.wanted) _start();
    }
  }

  /// Stops while it can't be seen, so a covered wall or a minimised app
  /// doesn't keep decoding; plays again when it shows.
  void _seenChanged(bool wanted) {
    if (_disposed) return;
    if (wanted) {
      _failures = 0;
      _restart(Duration.zero);
    } else {
      _retry?.cancel();
      _watchdog?.cancel();
      _player.stop();
      if (mounted) {
        setState(() {
          _playing = false;
          _error = null;
        });
      }
    }
  }

  @override
  void didUpdateWidget(PlayerLiveView old) {
    super.didUpdateWidget(old);
    if (old.path != widget.path || old.port != widget.port) {
      final cam = widget.cameraId ?? LiveAudio.cameraOfPath(widget.path);
      if (cam != _camera) {
        if (_camera != null) LiveAudio.instance.leave(_camera!, this);
        _camera = cam;
        if (cam != null) LiveAudio.instance.join(cam, this);
      }
      _failures = 0;
      _restart(Duration.zero);
    }
  }

  Future<void> _configure() async {
    final p = _player.platform;
    if (p is! NativePlayer) return;
    // Low latency: no cache, no sound until asked for, start as soon as a
    // picture decodes.
    for (final (k, v) in [
      ('profile', 'low-latency'),
      ('hwdec', 'auto-safe'),
      ('cache', 'no'),
      ('aid', 'no'),
      ('untimed', 'yes'),
      ('rtsp-transport', 'tcp'),
      ('demuxer-lavf-o', 'rtsp_transport=tcp,fflags=+nobuffer'),
      ('network-timeout', '10'),
    ]) {
      try {
        await p.setProperty(k, v);
      } catch (_) {
        // An option this libmpv build doesn't know; play without it.
      }
    }
  }

  bool _configured = false;

  Future<void> _start() async {
    if (_disposed || !_seen.wanted) return;
    try {
      if (!_configured) {
        await _configure();
        _configured = true;
        await _applyAudio();
      }
      final tunnel = await RtspTunnel.forClient(widget.client, widget.port);
      if (_disposed || !_seen.wanted) return;
      // No picture in 15 seconds counts as a failure, so it tries again.
      _lastError = null;
      _watchdog?.cancel();
      _watchdog = Timer(const Duration(seconds: 15), () {
        if (!_playing) {
          final why = _lastError;
          _fail(
            why == null
                ? 'No picture from this camera yet. Retrying.'
                : 'Cannot play this stream: $why',
          );
        }
      });
      await _player.open(Media(tunnel.url(widget.path).toString()));
    } catch (e) {
      _fail(
        'Cannot play this stream: ${withoutSignIn('$e', widget.client.token)}',
      );
    }
  }

  void _fail(String message) {
    if (_disposed || !_seen.wanted) return;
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
    _watchdog?.cancel();
    _player.stop();
    _playing = false;
    if (!_seen.wanted) return;
    _retry = Timer(after, _start);
  }

  @override
  void dispose() {
    _disposed = true;
    _seen.dispose();
    LiveAudio.instance.removeListener(_applyAudio);
    if (_camera != null) LiveAudio.instance.leave(_camera!, this);
    _retry?.cancel();
    _watchdog?.cancel();
    for (final s in _subs) {
      s.cancel();
    }
    _player.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return Stack(
      fit: StackFit.expand,
      children: [
        ColoredBox(
          color: Colors.black,
          child: Video(
            controller: _video,
            fit: widget.fit,
            fill: Colors.black,
            controls: NoVideoControls,
          ),
        ),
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
