/// The devices table (Setup > Devices): every camera with its MAC
/// address, status and security, as the server keeps them, so the table
/// opens without asking any camera. Servers from 0.22 list them; older
/// ones answer 404 (see [olderServer]), and the app reads each camera
/// itself as before.
library;

import 'models.dart' show Camera;

/// Whether the server gets a camera's video.
enum DeviceStatus {
  connected('connected', 'Connected'),
  notPresent('not_present', 'Not present'),
  notChecked('not_checked', 'Not checked');

  const DeviceStatus(this.code, this.label);

  /// The server's word for it.
  final String code;

  /// What the app calls it.
  final String label;

  /// The status the server calls [code]; not checked when unknown.
  static DeviceStatus of(String code) => switch (code) {
    'connected' => connected,
    'not_present' => notPresent,
    _ => notChecked,
  };
}

/// One camera in the devices table.
class DeviceRow {
  const DeviceRow({
    required this.cameraId,
    required this.name,
    this.kind = 'camera',
    this.group = '',
    this.address = '',
    this.manufacturer = '',
    this.model = '',
    this.firmware = '',
    this.serial = '',
    this.mac = '',
    this.secure = false,
    this.httpPort = 0,
    this.httpsPort = 0,
    this.rtspPort = 0,
    this.status = DeviceStatus.notChecked,
    this.checkedAt,
    this.readAt,
    this.checkError = '',
    this.replacedAt,
    this.addedAt,
  });

  final int cameraId;
  final String kind, name, group, address, manufacturer, model, firmware;
  final String serial, mac;

  /// True when the server talks to the camera over HTTPS.
  final bool secure;

  /// The ports the camera serves on; 0 when it did not say.
  final int httpPort, httpsPort, rtspPort;
  final DeviceStatus status;

  /// When the server last read the camera, and when a read last worked
  /// (the MAC address and ports are from then); null when never.
  final DateTime? checkedAt, readAt;

  /// Why the last read failed; empty when it worked.
  final String checkError;

  /// When the camera was last moved onto another device; null when never.
  final DateTime? replacedAt;
  final DateTime? addedAt;

  /// Make and model, as one.
  String get makeModel => '$manufacturer $model'.trim();

  static DateTime? _time(Object? v) =>
      v is String && v.isNotEmpty ? DateTime.tryParse(v)?.toLocal() : null;

  factory DeviceRow.fromJson(Map<String, dynamic> j) => DeviceRow(
    cameraId: (j['camera_id'] as num?)?.toInt() ?? 0,
    kind: j['kind'] as String? ?? 'camera',
    name: j['name'] as String? ?? '',
    group: j['group'] as String? ?? '',
    address: j['address'] as String? ?? '',
    manufacturer: j['manufacturer'] as String? ?? '',
    model: j['model'] as String? ?? '',
    firmware: j['firmware'] as String? ?? '',
    serial: j['serial'] as String? ?? '',
    mac: j['mac'] as String? ?? '',
    secure: j['secure'] as bool? ?? false,
    httpPort: (j['http_port'] as num?)?.toInt() ?? 0,
    httpsPort: (j['https_port'] as num?)?.toInt() ?? 0,
    rtspPort: (j['rtsp_port'] as num?)?.toInt() ?? 0,
    status: DeviceStatus.of(j['status'] as String? ?? ''),
    checkedAt: _time(j['checked_at']),
    readAt: _time(j['read_at']),
    checkError: j['check_error'] as String? ?? '',
    replacedAt: _time(j['replaced_at']),
    addedAt: _time(j['added_at']),
  );

  /// A row for a camera from a server too old to list its devices: what
  /// the camera list says, with [mac], [secure] and [status] as the app
  /// read them.
  factory DeviceRow.ofCamera(
    Camera c, {
    String mac = '',
    bool? secure,
    DeviceStatus status = DeviceStatus.notChecked,
  }) {
    final host = Uri.tryParse(c.deviceUrl)?.host ?? '';
    return DeviceRow(
      cameraId: c.id,
      name: c.name,
      group: c.group,
      address: host.isEmpty ? c.deviceUrl : host,
      manufacturer: c.manufacturer,
      model: c.model,
      firmware: c.firmware,
      serial: c.serial,
      mac: mac,
      secure: secure ?? c.deviceUrl.startsWith('https://'),
      status: status,
    );
  }
}

/// The devices table of one server.
class DeviceList {
  const DeviceList({this.devices = const [], this.checkMinutes = 60});

  final List<DeviceRow> devices;

  /// How often the server reads each camera again, in minutes.
  final int checkMinutes;

  factory DeviceList.fromJson(Map<String, dynamic> j) => DeviceList(
    devices: [
      for (final d in (j['devices'] as List? ?? const []))
        if (d is Map) DeviceRow.fromJson(d.cast<String, dynamic>()),
    ],
    checkMinutes: (j['check_minutes'] as num?)?.toInt() ?? 60,
  );
}

/// The devices table's calls; [ApiClient] in the app.
abstract interface class DeviceListSource {
  /// Every camera as a device, from the server's own records. Servers up
  /// to 0.21 throw [NotOnServer].
  Future<DeviceList> devices();

  /// Gives a factory-new camera at [address] its first user, an
  /// administrator named [username] with [password], then adds it.
  /// Servers up to 0.21 throw [NotOnServer].
  Future<Camera> initialiseCamera({
    required String address,
    required String username,
    required String password,
    String name = '',
  });

  /// Removes a camera from the server; its recordings stay until they
  /// expire. Unless the user signed in moments ago the server may want
  /// their [password], and [code] with two-factor sign-in.
  Future<void> removeCamera(int id, {String password = '', String code = ''});
}
