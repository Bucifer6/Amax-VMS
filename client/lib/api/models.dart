/// Data the server sends, parsed from its JSON.
library;

class User {
  const User({required this.id, required this.username, required this.role});

  final int id;
  final String username;

  /// viewer, operator or admin.
  final String role;

  bool get isAdmin => role == 'admin';

  factory User.fromJson(Map<String, dynamic> j) => User(
    id: (j['id'] as num?)?.toInt() ?? 0,
    username: j['username'] as String? ?? '',
    role: j['role'] as String? ?? 'viewer',
  );
}

class VideoStream {
  const VideoStream({
    required this.name,
    required this.encoding,
    required this.width,
    required this.height,
    required this.frameRate,
  });

  final String name;
  final String encoding;
  final int width;
  final int height;
  final double frameRate;

  String get summary =>
      '$encoding ${width}x$height${frameRate > 0 ? ' @ ${frameRate.toStringAsFixed(0)} fps' : ''}';

  factory VideoStream.fromJson(Map<String, dynamic> j) => VideoStream(
    name: j['name'] as String? ?? '',
    encoding: j['encoding'] as String? ?? '',
    width: (j['width'] as num?)?.toInt() ?? 0,
    height: (j['height'] as num?)?.toInt() ?? 0,
    frameRate: (j['frame_rate'] as num?)?.toDouble() ?? 0,
  );
}

class Camera {
  const Camera({
    required this.id,
    required this.name,
    required this.manufacturer,
    required this.model,
    required this.streams,
  });

  final int id;
  final String name;
  final String manufacturer;
  final String model;
  final List<VideoStream> streams;

  factory Camera.fromJson(Map<String, dynamic> j) => Camera(
    id: (j['id'] as num).toInt(),
    name: j['name'] as String? ?? '',
    manufacturer: j['manufacturer'] as String? ?? '',
    model: j['model'] as String? ?? '',
    streams: [
      for (final s in (j['streams'] as List? ?? const []))
        VideoStream.fromJson(s as Map<String, dynamic>),
    ],
  );
}

/// The live state of one camera stream ("hi" is best quality, "lo" smallest).
class StreamStatus {
  const StreamStatus({
    required this.cameraId,
    required this.role,
    required this.online,
    required this.recording,
    required this.viewers,
  });

  final int cameraId;
  final String role;
  final bool online;
  final bool recording;
  final int viewers;

  factory StreamStatus.fromJson(Map<String, dynamic> j) => StreamStatus(
    cameraId: (j['camera_id'] as num?)?.toInt() ?? 0,
    role: j['role'] as String? ?? '',
    online: j['online'] as bool? ?? false,
    recording: j['recording'] as bool? ?? false,
    viewers: (j['viewers'] as num?)?.toInt() ?? 0,
  );
}

/// The server's stream status, or [available] false when it has no media server.
class ServerStatus {
  const ServerStatus({required this.available, required this.streams});

  final bool available;
  final List<StreamStatus> streams;

  factory ServerStatus.fromJson(Map<String, dynamic> j) => ServerStatus(
    available: j['available'] as bool? ?? false,
    streams: [
      for (final s in (j['streams'] as List? ?? const []))
        StreamStatus.fromJson(s as Map<String, dynamic>),
    ],
  );
}

/// Something that happened on the server, such as a camera going offline.
class VmsEvent {
  const VmsEvent({
    required this.id,
    required this.type,
    required this.at,
    this.cameraId = 0,
    this.data = const {},
  });

  final String id;
  final String type;
  final DateTime at;
  final int cameraId;
  final Map<String, dynamic> data;

  factory VmsEvent.fromJson(Map<String, dynamic> j) => VmsEvent(
    id: j['id'] as String? ?? '',
    type: j['type'] as String? ?? '',
    at: DateTime.tryParse(j['at'] as String? ?? '') ?? DateTime.now(),
    cameraId: (j['camera_id'] as num?)?.toInt() ?? 0,
    data: (j['data'] as Map?)?.cast<String, dynamic>() ?? const {},
  );
}
