import '../api/client.dart';
import '../api/models.dart';

/// What each camera can do that live video offers buttons for, asked of
/// the server once per camera and remembered, so a wall of tiles doesn't
/// ask again on every redraw. A failed question is asked again next time.
class CameraCaps {
  CameraCaps._();

  static final _ptz = <(PtzSource, int), Future<PtzInfo>>{};
  static final _relays = <(PtzSource, int), Future<List<Relay>>>{};
  static final _talk = <(TalkSource, int), Future<TalkInfo>>{};

  /// The camera's pan, tilt and zoom abilities and presets.
  static Future<PtzInfo> ptz(PtzSource source, int cameraId) {
    final key = (source, cameraId);
    return _ptz[key] ??= source.ptzInfo(cameraId).catchError((Object e) {
      _ptz.remove(key);
      return const PtzInfo(supported: false);
    });
  }

  /// The camera's outputs, such as a gate or a siren.
  static Future<List<Relay>> relays(PtzSource source, int cameraId) {
    final key = (source, cameraId);
    return _relays[key] ??= source.relays(cameraId).catchError((Object e) {
      _relays.remove(key);
      return const <Relay>[];
    });
  }

  /// Whether operators can talk through the camera's speaker.
  static Future<TalkInfo> talk(TalkSource source, int cameraId) {
    final key = (source, cameraId);
    return _talk[key] ??= source.talkInfo(cameraId).catchError((Object e) {
      _talk.remove(key);
      return const TalkInfo(supported: false);
    });
  }

  /// Forgets everything, as after a camera's settings change.
  static void clear() {
    _ptz.clear();
    _relays.clear();
    _talk.clear();
  }
}
