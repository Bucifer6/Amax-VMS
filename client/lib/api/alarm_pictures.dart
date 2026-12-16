import 'dart:typed_data';

/// Pictures of a camera's view from the moment an alarm or event started,
/// kept by the server (GET /api/v1/alarms/{id}/picture). Servers up to
/// 0.19.1 keep none: they answer with NotOnServer.
abstract interface class AlarmPictureSource {
  /// The small JPEG (about 320 pixels wide, privacy zones covered) of
  /// alarm [id]. An alarm without one fails with a 404 ApiException.
  Future<Uint8List> alarmPicture(int id);
}
