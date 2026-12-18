import 'dart:async';
import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';
import 'package:record/record.dart';

import '../api/client.dart';

/// The computer's microphone, as 16-bit mono PCM.
abstract class Microphone {
  /// Asks for the microphone, if the system needs asking; false when the
  /// user said no.
  Future<bool> allowed();

  /// Starts recording at [rate] Hz.
  Future<Stream<Uint8List>> start(int rate);

  Future<void> stop();
}

/// [Microphone] through the record package.
class RecordMicrophone implements Microphone {
  AudioRecorder? _rec;

  @override
  Future<bool> allowed() => (_rec ??= AudioRecorder()).hasPermission();

  @override
  Future<Stream<Uint8List>> start(int rate) =>
      (_rec ??= AudioRecorder()).startStream(
        RecordConfig(
          encoder: AudioEncoder.pcm16bits,
          sampleRate: rate,
          numChannels: 1,
          echoCancel: true,
          noiseSuppress: true,
          autoGain: true,
        ),
      );

  @override
  Future<void> stop() async {
    final r = _rec;
    _rec = null;
    if (r == null) return;
    try {
      await r.stop();
    } finally {
      await r.dispose();
    }
  }
}

/// What the app's talk-down is doing.
enum TalkState { idle, opening, talking }

/// Talking through one camera's speaker at a time: the microphone goes to
/// the camera while it is on. Starting on another camera stops the first.
class LiveTalk extends ChangeNotifier {
  LiveTalk({Microphone Function()? microphone})
    : _microphone = microphone ?? RecordMicrophone.new;

  /// The app's one talk-down switch. Tests put in one with a fake
  /// microphone.
  static LiveTalk instance = LiveTalk();

  final Microphone Function() _microphone;

  int? _camera;
  TalkState _state = TalkState.idle;
  TalkLink? _link;
  Microphone? _mic;
  StreamSubscription<Uint8List>? _sub;
  int _run = 0;

  /// The camera being talked through, or null.
  int? get camera => _camera;
  TalkState get state => _state;

  /// Whether the app is opening or talking through [cameraId]'s speaker.
  bool on(int cameraId) => _camera == cameraId && _state != TalkState.idle;

  bool talking(int cameraId) =>
      _camera == cameraId && _state == TalkState.talking;

  /// Starts talking through [cameraId]'s speaker, or stops if it is on.
  /// [onError] hears why it stopped, when it wasn't the user.
  Future<void> toggle(
    TalkSource source,
    int cameraId, {
    void Function(String why)? onError,
  }) async {
    if (on(cameraId)) return stop();
    await stop();
    final run = ++_run;
    _camera = cameraId;
    _state = TalkState.opening;
    notifyListeners();
    bool current() => run == _run;
    try {
      final mic = _microphone();
      _mic = mic;
      if (!await mic.allowed()) {
        throw const ApiException(
          403,
          'The app may not use the microphone. Allow it in the computer\'s '
          'privacy settings.',
        );
      }
      if (!current()) return;
      final link = await source.openTalk(cameraId);
      if (!current()) {
        unawaited(link.close());
        return;
      }
      _link = link;
      final pcm = await mic.start(talkSampleRate);
      if (!current()) {
        // Stopped while the microphone was starting.
        await mic.stop();
        return;
      }
      _sub = pcm.listen(link.send);
      _state = TalkState.talking;
      notifyListeners();
      unawaited(
        link.ended.then((why) {
          if (!current()) return;
          unawaited(stop());
          if (why != null) onError?.call(why);
        }),
      );
    } catch (e) {
      if (!current()) return;
      await stop();
      onError?.call(e is ApiException ? e.message : '$e');
    }
  }

  final Map<int, int> _shown = {};

  /// A picture of [cameraId] with a Talk button is on screen.
  void shown(int cameraId) => _shown[cameraId] = (_shown[cameraId] ?? 0) + 1;

  /// That picture went. Once none of the camera is left on screen (after
  /// a page rebuilds, which can put it back), talking stops, so it never
  /// goes on without a way to stop it in sight.
  void hidden(int cameraId) {
    final n = (_shown[cameraId] ?? 1) - 1;
    if (n > 0) {
      _shown[cameraId] = n;
      return;
    }
    _shown.remove(cameraId);
    if (_camera != cameraId) return;
    Timer(const Duration(milliseconds: 300), () {
      if (_camera == cameraId && !_shown.containsKey(cameraId)) stop();
    });
  }

  /// Stops talking.
  Future<void> stop() async {
    _run++;
    final sub = _sub, mic = _mic, link = _link;
    _sub = null;
    _mic = null;
    _link = null;
    final was = _camera != null;
    _camera = null;
    _state = TalkState.idle;
    if (was) notifyListeners();
    // A cancel can wait on the recorder's stream; the recorder stopping
    // ends it anyway.
    unawaited(sub?.cancel());
    try {
      await mic?.stop();
    } catch (_) {}
    await link?.close();
  }
}
