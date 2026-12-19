import 'package:flutter/gestures.dart'
    show kDoubleTapTimeout, kSecondaryMouseButton, PointerDeviceKind;

// Renders the app's main screens to PNG files with made-up data, for
// documentation. Not part of the test suite; run it with:
//
//   flutter test tool/screenshots/screens_test.dart --update-goldens
//
// The PNGs are written to tool/screenshots/out/. Video is shown as still
// pictures from tool/screenshots/assets, since no cameras are connected.
import 'dart:async';
import 'dart:io';

import 'package:amax_vms/api/audit.dart';
import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/event_prefs.dart';
import 'package:amax_vms/api/finder.dart';
import 'package:amax_vms/api/fleet.dart';
import 'package:amax_vms/screens/servers.dart';
import 'package:amax_vms/state/live_talk.dart';
import 'package:amax_vms/ui/live_controls.dart' show TalkButton;
import 'package:amax_vms/state/servers.dart';
import 'package:amax_vms/state/sessions.dart';
import 'package:amax_vms/screens/first_run.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/api/health.dart';
import 'package:amax_vms/api/reports.dart';
import 'package:amax_vms/screens/camera_device.dart';
import 'package:amax_vms/screens/camera_settings.dart';
import 'package:amax_vms/screens/cameras.dart';
import 'package:amax_vms/screens/connect.dart';
import 'package:amax_vms/screens/doors.dart';
import 'package:amax_vms/screens/maps.dart';
import 'package:amax_vms/screens/settings.dart';
import 'package:amax_vms/screens/shell.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/saved.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/two_factor.dart';
import 'package:amax_vms/ui/verify_export.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:amax_vms/ui/zones.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

import '../../test/camera_device_test.dart' show FakeDevice;
import '../../test/live_talk_test.dart' show FakeMic, FakeTalk;
import '../../test/ptz_test.dart' show FakePtz;
import '../../test/shell_test.dart' show openPage;
import '../../test/camera_clocks_test.dart' show FakeClocks;

import 'package:amax_vms/screens/camera_clocks.dart';

import 'package:material_ui/material_ui.dart';

final _now = DateTime.now();
const _assets = 'tool/screenshots/assets';

Uint8List _file(String name) => File('$_assets/$name').readAsBytesSync();

class _Source
    implements
        VmsSource,
        AlarmResponseSource,
        TileActionSource,
        EventPrefsSource,
        LiveBoxSource {
  EventPrefs? _mine;

  @override
  Future<Map<int, List<LiveBox>>> liveBoxes() async => {
    1: const [
      LiveBox(
        kind: 'person',
        score: 0.91,
        box: Rect.fromLTRB(0.42, 0.38, 0.5, 0.78),
      ),
      LiveBox(
        kind: 'vehicle',
        score: 0.84,
        box: Rect.fromLTRB(0.08, 0.5, 0.36, 0.86),
      ),
    ],
    5: const [LiveBox(kind: 'motion', box: Rect.fromLTRB(0.55, 0.3, 0.8, 0.7))],
  };

  @override
  Future<MyEventPrefs> myEventPrefs() async => MyEventPrefs(
    prefs: _mine ?? builtInEventPrefs,
    origin: _mine == null ? PrefsOrigin.role : PrefsOrigin.mine,
    roleDefault: builtInEventPrefs,
  );

  @override
  Future<MyEventPrefs> saveMyEventPrefs(EventPrefs prefs) async {
    _mine = prefs;
    return myEventPrefs();
  }

  @override
  Future<MyEventPrefs> resetMyEventPrefs() async {
    _mine = null;
    return myEventPrefs();
  }

  @override
  Future<Map<String, RoleEventDefault>> eventDefaults() async => {
    for (final r in ['viewer', 'operator', 'admin'])
      r: const RoleEventDefault(builtInEventPrefs),
  };

  @override
  Future<Map<String, RoleEventDefault>> saveEventDefaults(
    Map<String, EventPrefs> roles, {
    bool resetUsers = false,
  }) async => eventDefaults();

  @override
  Future<DateTime?> recordNow(int cameraId, int minutes) async =>
      DateTime.now().add(Duration(minutes: minutes));

  @override
  Future<void> stopRecordNow(int cameraId) async {}

  @override
  Future<Map<int, DateTime>> manualRecordings() async => {
    2: DateTime.now().add(const Duration(minutes: 14)),
  };

  @override
  Future<Alarm> raiseAlarm(int cameraId, {String note = ''}) async =>
      throw UnimplementedError();

  static const _cams = [
    (1, 'Main gate', 'Head office/Outside', 'Avigilon', '3.0C-H3A-BO1-IR'),
    (2, 'Car park north', 'Head office/Car park', 'Axis', 'P3268-LVE'),
    (3, 'Reception', 'Head office/Ground floor', 'Avigilon', '3.0C-H3A-BO1-IR'),
    (4, 'Corridor A', 'Head office/Ground floor', 'Axis', 'P3268-LVE'),
    (5, 'Loading bay', 'Warehouse', 'Axis', 'P3268-LVE'),
    (6, 'Perimeter east', 'Warehouse', 'Avigilon', '3.0C-H3A-BO1-IR'),
    (7, 'Car park south', 'Head office/Car park', 'Axis', 'P3268-LVE'),
    (8, 'Stores', 'Warehouse', 'Avigilon', '3.0C-H3A-BO1-IR'),
  ];

  @override
  Future<List<Camera>> cameras() async => [
    for (final (id, name, group, make, model) in _cams)
      Camera(
        id: id,
        name: name,
        group: group,
        manufacturer: make,
        model: model,
        streams: const [],
      ),
  ];

  @override
  Future<ServerStatus> status() async => ServerStatus(
    available: true,
    streams: [
      for (final (id, _, _, _, _) in _cams)
        StreamStatus(
          cameraId: id,
          role: 'hi',
          online: id != 8,
          recording: id != 8,
          viewers: 1,
          audio: id == 1 || id == 6 ? 'G711' : '',
        ),
    ],
  );

  @override
  Future<MediaInfo> mediaInfo() async => MediaInfo(
    available: true,
    playbackPort: 9996,
    retentionDays: 30,
    streams: [
      for (final (id, _, _, make, _) in _cams) ...[
        StreamPath(
          cameraId: id,
          role: 'hi',
          path: 'cam${id}_hi',
          width: make == 'Axis' ? 3840 : 2048,
          height: make == 'Axis' ? 2160 : 1536,
          encoding: 'H264',
        ),
        StreamPath(
          cameraId: id,
          role: 'lo',
          path: 'cam${id}_lo',
          width: 640,
          height: 360,
          encoding: 'H264',
        ),
      ],
    ],
  );

  @override
  Stream<VmsEvent> events({void Function()? onOpen}) => const Stream.empty();

  final alarmList = [
    Alarm(
      id: 41,
      cameraId: 6,
      kind: 'tamper',
      started: _now.subtract(const Duration(minutes: 3)),
      claimed: _now.subtract(const Duration(minutes: 2)),
      claimedBy: 'john',
      ruleId: 3,
      notes: [
        AlarmNote(
          id: 1,
          at: _now.subtract(const Duration(minutes: 1)),
          by: 'john',
          text: 'Camera knocked off line. Picture shows the fence, no one in view.',
        ),
      ],
      plan: const [
        'Look at the camera and the cameras either side',
        'Call the keyholder on 07700 900123',
        'If someone is on site, call the police on 999',
        'Book an engineer visit to re-aim the camera',
      ],
    ),
    Alarm(
      id: 40,
      cameraId: 1,
      kind: 'motion',
      started: _now.subtract(const Duration(seconds: 20)),
    ),
    Alarm(
      id: 39,
      cameraId: 5,
      kind: 'input',
      source: 'Door contact',
      started: _now.subtract(const Duration(minutes: 42)),
      ended: _now.subtract(const Duration(minutes: 40)),
      acked: _now.subtract(const Duration(minutes: 38)),
      ackedBy: 'sam',
    ),
    Alarm(
      id: 38,
      cameraId: 2,
      kind: 'motion',
      started: _now.subtract(const Duration(hours: 1, minutes: 5)),
      ended: _now.subtract(const Duration(hours: 1, minutes: 4)),
    ),
  ];

  @override
  Future<List<Alarm>> alarms({
    int? cameraId,
    DateTime? after,
    DateTime? before,
    AlarmCursor? olderThan,
    bool unacked = false,
    int limit = 200,
    bool byPriority = false,
    int minPriority = 0,
    String state = '',
    String claimed = '',
  }) async => [
    for (final a in alarmList)
      if ((!unacked || a.acked == null) &&
          (cameraId == null || a.cameraId == cameraId))
        a,
  ];

  @override
  Future<Alarm> acknowledge(int alarmId) async =>
      alarmList.firstWhere((a) => a.id == alarmId);

  @override
  Future<Alarm> alarm(int id) async => alarmList.firstWhere((a) => a.id == id);

  @override
  Future<Alarm> claimAlarm(int id, {bool release = false}) async => alarm(id);

  @override
  Future<AlarmNote> addAlarmNote(int id, String text) async =>
      AlarmNote(id: 9, at: DateTime.now(), by: 'john', text: text);

  @override
  Future<Alarm> acknowledgeWithNote(int id, String note) async => alarm(id);
}

class _Maps implements MapSource {
  var points_ = <Point>[
    const Point(
      id: 1,
      integrationId: 1,
      key: 'L1D12',
      name: 'Kitchen smoke',
      kind: 'smoke',
      cameras: [3],
    ),
    const Point(
      id: 2,
      integrationId: 1,
      key: 'L1D3',
      name: 'Reception call point',
      kind: 'call_point',
      cameras: [3],
    ),
  ];
  var doors_ = <Door>[];

  @override
  Future<List<Point>> points() async => points_;

  @override
  Future<List<Door>> doors() async => doors_;

  final plan = SiteMap(
    id: 1,
    name: 'Head office, ground floor',
    width: 1600,
    height: 1000,
    hasImage: true,
    cameras: [
      MapCamera(cameraId: 1, x: 0.19, y: 0.08, angle: 180),
      MapCamera(cameraId: 3, x: 0.5, y: 0.3, angle: 135),
      MapCamera(cameraId: 4, x: 0.62, y: 0.55, angle: 270),
      MapCamera(cameraId: 2, x: 0.95, y: 0.66, angle: 225),
      MapCamera(cameraId: 7, x: 0.55, y: 0.9, angle: 45),
    ],
    shapes: [
      MapShape(
        type: 'rect',
        points: [(0.53, 0.63), (0.95, 0.92)],
        color: '#2E7D32',
      ),
      MapShape(type: 'text', points: [(0.6, 0.66)], text: 'Car park'),
      MapShape(type: 'text', points: [(0.12, 0.5)], text: 'Open office'),
      MapShape(type: 'text', points: [(0.42, 0.45)], text: 'Reception'),
      MapShape(
        type: 'line',
        points: [(0.04, 0.97), (0.96, 0.97)],
        color: '#C62828',
      ),
      MapShape(
        type: 'arrow',
        points: [(0.3, 0.75), (0.3, 0.93)],
        color: '#2E7D32',
      ),
    ],
    devices: [
      MapDevice(x: 0.36, y: 0.22, icon: 'smoke', label: 'Kitchen', pointId: 1),
      MapDevice(x: 0.42, y: 0.36, icon: 'call_point', pointId: 2),
      MapDevice(x: 0.3, y: 0.7, icon: 'fire_exit', label: 'Fire exit'),
      MapDevice(x: 0.08, y: 0.3, icon: 'extinguisher'),
      MapDevice(x: 0.47, y: 0.62, icon: 'assembly', label: 'Assembly point'),
    ],
  );

  @override
  Future<List<SiteMap>> maps() async => [plan.copy()];
  @override
  Future<SiteMap> map(int id) async => plan.copy();
  @override
  Future<SiteMap> createMap(String name) async => plan.copy();
  @override
  Future<SiteMap> saveMap(SiteMap m) async => m;
  @override
  Future<void> deleteMap(int id) async {}
  @override
  Future<Uint8List> mapImage(int id) async => _file('plan.png');
  @override
  Future<SiteMap> uploadMapImage(int id, List<int> image) async => plan.copy();
}

class _Admin implements AdminSource, AuditSource {
  @override
  Future<List<UserAccount>> users() async => const [
    UserAccount(id: 1, username: 'john', role: 'admin'),
    UserAccount(id: 2, username: 'sam', role: 'operator'),
    UserAccount(id: 3, username: 'priya', role: 'operator'),
    UserAccount(
      id: 4,
      username: 'front-desk',
      role: 'viewer',
      access: CameraAccess(groups: ['Head office/Ground floor'], cameras: [1]),
    ),
    UserAccount(id: 5, username: 'contractor', role: 'viewer', disabled: true),
  ];
  @override
  Future<UserAccount> addUser(
    String u,
    String p,
    String r, {
    String confirmPassword = '',
    String confirmCode = '',
  }) => throw UnimplementedError();
  @override
  Future<UserAccount> updateUser(
    int id, {
    String? role,
    String? password,
    bool? disabled,
    bool twoFactorOff = false,
    bool setAccess = false,
    CameraAccess? access,
    String confirmPassword = '',
    String confirmCode = '',
  }) => throw UnimplementedError();
  @override
  Future<List<Rule>> rules() async => const [
    Rule(
      id: 1,
      name: 'Person in the car park at night',
      event: 'alarm.started',
      kinds: ['person'],
      groups: ['Head office/Car park'],
      schedule: RuleSchedule(days: [1, 2, 3, 4, 5], from: '19:00', to: '06:30'),
      actions: [
        RuleAction(type: 'ptz_preset', cameraId: 1, preset: '2'),
        RuleAction(type: 'bookmark'),
        RuleAction(type: 'email', to: ['security@example.com']),
      ],
    ),
    Rule(
      id: 2,
      name: 'Camera offline',
      event: 'camera.offline',
      actions: [
        RuleAction(type: 'email', to: ['it@example.com']),
      ],
      cooldown: 900,
    ),
    Rule(
      id: 3,
      name: 'Loading bay siren',
      enabled: false,
      event: 'alarm.started',
      kinds: ['vehicle'],
      cameras: [5],
      actions: [RuleAction(type: 'http', url: 'http://10.0.20.15/siren/on')],
    ),
    Rule(
      id: 4,
      name: 'Fire in the kitchen',
      event: 'point.active',
      kinds: ['smoke', 'heat'],
      points: [1],
      conditions: [RuleCondition(pointId: 2, state: 'normal')],
      cooldown: 0,
      actions: [
        RuleAction(type: 'popup', note: 'Fire alarm: check the kitchen'),
        RuleAction(type: 'alarm'),
        RuleAction(
          type: 'chat',
          chat: 'teams',
          url: 'https://example.webhook.office.com/fire',
          note: 'Fire panel',
        ),
      ],
    ),
  ];
  @override
  Future<Rule> saveRule(Rule rule) async => rule;
  @override
  Future<void> deleteRule(int id) async {}
  @override
  Future<MailSettings> mail() async => const MailSettings(
    host: 'smtp.office365.com',
    username: 'vms@example.com',
    passwordSet: true,
    from: 'Amax VMS <vms@example.com>',
  );
  @override
  Future<MailSettings> setMail(MailSettings m, {String password = ''}) async =>
      m;
  @override
  Future<RemoteAccess> remote() async => RemoteAccess(
    address: 'relay.amaxvms.example',
    joinKeySet: true,
    siteId: '5bdfc49c5df696a24cf8',
    appAddress: 'relay.amaxvms.example/5bdfc49c5df696a24cf8',
    waiting: 3,
    connectedAt: DateTime(2026, 12, 10, 19, 9),
    defaultRelay: 'relay.amaxvms.example',
    pairLink: 'amaxvms://add?name=NVR-01&relay=relay.amaxvms.example&site=5bdfc49c5df696a24cf8',
  );

  @override
  Future<RemoteAccess> setRemote(
    String address, {
    String joinKey = '',
    bool clearJoinKey = false,
    String enrolCode = '',
  }) async => remote();

  var integrations_ = <Integration>[
    Integration(
      id: 1,
      type: 'serial',
      name: 'Main fire panel',
      address: '192.168.1.50:4001',
      kind: 'fire',
      connected: true,
      since: DateTime(2026, 12, 10, 18),
    ),
    const Integration(
      id: 2,
      type: 'mqtt',
      name: 'Building management',
      address: 'bms.local:1883',
      topics: ['plant/#'],
      connected: false,
      error: 'dial tcp: connection refused',
    ),
  ];
  var points_ = <Point>[
    const Point(
      id: 1,
      integrationId: 1,
      key: 'L1D12',
      name: 'Kitchen smoke',
      kind: 'smoke',
      cameras: [3],
      state: 'active',
      text: 'FIRE L1 D012 KITCHEN SMOKE',
    ),
    const Point(
      id: 2,
      integrationId: 1,
      key: 'L1D3',
      name: 'Reception call point',
      kind: 'call_point',
      cameras: [3],
    ),
    const Point(
      id: 3,
      integrationId: 1,
      key: 'Z4',
      name: 'Z4',
      kind: 'fire',
      state: 'fault',
      text: 'FAULT ZONE 4 OPEN CIRCUIT',
    ),
  ];

  @override
  Future<List<Integration>> integrations() async => integrations_;

  @override
  Future<List<LinePattern>> firePanelPatterns() async => const [
    LinePattern(
      match: r'(?i)fire.*?zone (?P<zone>\d+)',
      action: 'active',
      kind: 'fire',
    ),
  ];

  @override
  Future<String?> testLine(
    List<LinePattern> patterns,
    String kind,
    String line,
  ) async => line.contains('FIRE') ? 'Z3 active (fire)' : null;

  @override
  Future<Integration> saveIntegration(
    Integration i, {
    String password = '',
    bool clearPassword = false,
  }) async {
    final saved = Integration(
      id: i.id == 0 ? integrations_.length + 1 : i.id,
      type: i.type,
      name: i.name,
      enabled: i.enabled,
      address: i.address,
      topics: i.topics,
      patterns: i.patterns,
      kind: i.kind,
      token: i.id == 0 && i.type == 'http' ? 'int_secret' : '',
    );
    integrations_ = [
      for (final x in integrations_)
        if (x.id != saved.id) x,
      saved,
    ];
    return saved;
  }

  @override
  Future<void> deleteIntegration(int id) async => integrations_ = [
    for (final x in integrations_)
      if (x.id != id) x,
  ];

  @override
  Future<Integration> newIntegrationToken(int id) async =>
      Integration(id: id, type: 'http', name: 'x', token: 'int_new');

  @override
  Future<List<Point>> points() async => points_;

  @override
  Future<Point> updatePoint(Point p) async {
    points_ = [for (final x in points_) x.id == p.id ? p : x];
    return p;
  }

  @override
  Future<void> deletePoint(int id) async => points_ = [
    for (final x in points_)
      if (x.id != id) x,
  ];

  @override
  Future<String?> testMail(String to) async => null;
  @override
  Future<void> deleteUser(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  }) async {}
  @override
  Future<int> endUserSessions(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  }) async => 0;
  @override
  Future<List<Webhook>> webhooks() async => const [
    Webhook(
      id: 1,
      url: 'https://alerts.example.com/amax',
      events: ['alarm.*', 'camera.*'],
      enabled: true,
    ),
    Webhook(
      id: 2,
      url: 'https://hooks.example.org/security',
      events: ['security.*'],
      enabled: false,
    ),
  ];
  @override
  Future<Webhook> addWebhook(String url, List<String> events) =>
      throw UnimplementedError();
  @override
  Future<Webhook> setWebhookEnabled(int id, bool enabled) =>
      throw UnimplementedError();
  @override
  Future<void> deleteWebhook(int id) async {}
  @override
  Future<String?> testWebhook(int id) async => null;
  @override
  Future<SearchModelStatus> searchModel() async =>
      const SearchModelStatus(state: 'ready', indexed: 18240, waiting: 12);
  @override
  Future<SearchModelStatus> downloadSearchModel() async => searchModel();
  @override
  Future<SystemInfo> systemInfo() async => SystemInfo(
    version: '0.7.0',
    startedAt: _now.subtract(const Duration(days: 3, hours: 4)),
    mediaAvailable: true,
    retentionDays: 30,
    diskTotal: 4000000000000,
    diskFree: 1350000000000,
    minFree: 50000000000,
    recordingsBytes: 2580000000000,
    removedCamerasBytes: 12000000000,
    cameras: [
      for (final (id, name, _, make, _) in _Source._cams)
        if (id != 8)
          CameraStorage(
            cameraId: id,
            name: name,
            bytes: make == 'Axis' ? 520000000000 : 210000000000,
            oldest: _now.subtract(const Duration(days: 30)),
            perDay: make == 'Axis' ? 17300000000 : 7000000000,
          )
        else
          CameraStorage(cameraId: id, name: name, bytes: 0),
    ],
  );

  @override
  Future<AuditPage> auditPage(
    AuditQuery query, {
    int? beforeId,
    int limit = 200,
  }) async => AuditPage(entries: _audit().where(query.matches).toList());

  @override
  Future<CsvFile> auditCsv(AuditQuery query) async =>
      (fileName: 'audit.csv', bytes: Uint8List(0), truncated: false);

  @override
  Future<AuditSettings> auditSettings() async => const AuditSettings();

  @override
  Future<AuditSettings> setAuditSettings(
    int retentionDays, {
    String password = '',
    String code = '',
  }) async => AuditSettings(retentionDays: retentionDays);

  List<AuditEntry> _audit() {
    var t = _now;
    AuditEntry e(String actor, String action, String target, int minsAgo) {
      t = _now.subtract(Duration(minutes: minsAgo));
      return AuditEntry(
        at: t,
        actor: actor,
        action: action,
        target: target,
        ip: '10.0.0.${actor.length + 20}',
      );
    }

    return [
      e('sam', 'bookmark.add', 'bookmark 7 on camera 5 (Loading bay)', 37),
      e('sam', 'video.live', 'camera 5 (Loading bay), stream hi', 36),
      e('sam', 'alarm.acknowledge', 'alarm 39 on camera 5 (Loading bay)', 38),
      e('priya', 'export', 'camera 2, 14:02 to 14:07, SHA-256 3f9a…c21e', 55),
      e('john', 'camera.update', 'camera 7 (Car park south)', 80),
      e('john', 'user.add', 'priya (operator)', 95),
      e('john', 'login', '', 96),
      e('contractor', 'login.failed', '', 130),
    ];
  }
}

class _Objects implements ObjectSource {
  SeenObject _o(
    int id,
    int cam,
    String kind,
    String cls,
    int minutesAgo, {
    String colour = '',
    String upper = '',
    String lower = '',
    List<String> carrying = const [],
  }) => SeenObject(
    id: id,
    cameraId: cam,
    kind: kind,
    objectClass: cls,
    started: _now.subtract(Duration(minutes: minutesAgo)),
    ended: _now.subtract(Duration(minutes: minutesAgo - 1)),
    colour: colour,
    upper: upper,
    lower: lower,
    carrying: carrying,
  );

  @override
  Future<ObjectResults> objects({
    String query = '',
    int? cameraId,
    DateTime? after,
    int limit = 200,
    int? like,
  }) async {
    final all = [
      _o(1, 2, 'vehicle', 'car', 12, colour: 'red'),
      _o(
        2,
        1,
        'person',
        'person',
        26,
        upper: 'blue',
        lower: 'black',
        carrying: const ['backpack'],
      ),
      _o(3, 5, 'vehicle', 'truck', 37, colour: 'white'),
      _o(4, 2, 'vehicle', 'car', 58, colour: 'grey'),
      _o(5, 3, 'person', 'person', 95, upper: 'red', lower: 'blue'),
      _o(6, 2, 'vehicle', 'car', 140, colour: 'blue'),
    ];
    final car = query.contains('car');
    return ObjectResults(
      objects: [
        for (final o in all)
          if (!car || o.objectClass == 'car') o,
      ],
      understood: car ? 'cars' : 'people and vehicles',
      freeText: true,
    );
  }

  @override
  Future<Uint8List> objectPicture(int id) async => _file('obj$id.jpg');

  @override
  Future<List<TaughtClass>> classes() async => const [
    TaughtClass(id: 1, name: 'hi-vis vest', kind: 'person', matches: 14),
    TaughtClass(id: 2, name: 'forklift', matches: 6),
  ];
  @override
  Future<TaughtClass> teachClass({
    required String name,
    String kind = '',
    required List<int> positives,
    List<int> negatives = const [],
  }) => throw UnimplementedError();
  @override
  Future<void> deleteClass(int id) async {}
}

class _Bookmarks implements BookmarkSource {
  final list = [
    Bookmark(
      id: 3,
      cameraId: 5,
      start: _now.subtract(const Duration(minutes: 37)),
      end: _now.subtract(const Duration(minutes: 33)),
      note: 'White van unloading without a booking',
      by: 'sam',
    ),
    Bookmark(
      id: 2,
      cameraId: 1,
      start: _now.subtract(const Duration(hours: 5, minutes: 12)),
      note: 'Gate left open after delivery',
      by: 'priya',
    ),
    Bookmark(
      id: 1,
      cameraId: 3,
      start: _now.subtract(const Duration(days: 2, hours: 3)),
      note: 'Visitor without a badge',
      by: 'sam',
    ),
  ];

  @override
  Future<List<Bookmark>> bookmarks({
    int? cameraId,
    DateTime? after,
    DateTime? before,
    String query = '',
    int limit = 200,
  }) async => [
    for (final b in list)
      if (b.note.toLowerCase().contains(query.toLowerCase())) b,
  ];
  @override
  Future<Bookmark> addBookmark(
    int cameraId,
    DateTime start,
    String note, {
    DateTime? end,
  }) => throw UnimplementedError();
  @override
  Future<void> deleteBookmark(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  }) async {}
}

const _john = User(id: 1, username: 'john', role: 'admin');

Future<void> _loadFonts() async {
  final cache = '${Platform.environment['FLUTTER_ROOT']}/bin/cache/artifacts';
  // Text painted without a font family uses the test font, so give it
  // Roboto too, and Roboto stands in for monospace.
  for (final family in ['Roboto', 'FlutterTest', 'monospace']) {
    final roboto = FontLoader(family);
    for (final w in ['Regular', 'Medium', 'Bold', 'Light']) {
      roboto.addFont(
        Future.value(
          ByteData.sublistView(
            File('$cache/material_fonts/Roboto-$w.ttf').readAsBytesSync(),
          ),
        ),
      );
    }
    await roboto.load();
  }
  final inter = FontLoader('Inter');
  for (final w in ['Regular', 'Medium', 'SemiBold', 'Bold']) {
    inter.addFont(
      Future.value(
        ByteData.sublistView(
          File('assets/fonts/Inter-$w.ttf').readAsBytesSync(),
        ),
      ),
    );
  }
  await inter.load();
  final icons = FontLoader('MaterialIcons')
    ..addFont(
      Future.value(
        ByteData.sublistView(
          File('$cache/material_fonts/MaterialIcons-Regular.otf')
              .readAsBytesSync(),
        ),
      ),
    );
  await icons.load();
}

const _sceneOf = {1: 1, 2: 2, 3: 3, 4: 4, 5: 5, 6: 6, 7: 2, 8: 1};
final _scenes = {
  for (final e in _sceneOf.entries) e.key: _file('scene${e.value}.jpg'),
};

class _ShotButtons implements ActionSource {
  @override
  Future<List<ActionButton>> buttons() async => const [
    ActionButton(id: 1, name: 'Lockdown'),
    ActionButton(id: 2, name: 'Open main gate', cameras: [1]),
    ActionButton(id: 3, name: 'Yard lights on'),
    ActionButton(id: 4, name: 'Sound the siren'),
    ActionButton(id: 5, name: 'Unlock reception'),
    ActionButton(id: 6, name: 'Call the keyholder'),
  ];

  @override
  Future<void> pressButton(int id, {int cameraId = 0}) async {}

  @override
  Future<List<DataRecord>> data({
    String query = '',
    int? sourceId,
    int? cameraId,
    DateTime? after,
    DateTime? before,
    int? beforeId,
    int limit = 200,
  }) async => const [];

  @override
  Future<List<DataSource>> dataSources() async => const [];
}

/// Stands in for a web page in a tile, as the screenshots have no web view.
Widget _shotPage(BuildContext context, String url) => ColoredBox(
  color: const Color(0xFFF4F6F8),
  child: Padding(
    padding: const EdgeInsets.all(16),
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        const Text(
          'Plant room',
          style: TextStyle(
            fontSize: 20,
            fontWeight: FontWeight.w700,
            color: Color(0xFF1B2733),
          ),
        ),
        const SizedBox(height: 12),
        for (final (k, v) in [
          ('Boiler 1', 'Running · 68 °C'),
          ('Boiler 2', 'Standby'),
          ('Chiller', 'Running · 7 °C'),
          ('Generator', 'Ready'),
          ('UPS', 'Mains · 100 %'),
        ])
          Padding(
            padding: const EdgeInsets.only(bottom: 8),
            child: Row(
              children: [
                Expanded(
                  child: Text(
                    k,
                    style: const TextStyle(color: Color(0xFF1B2733)),
                  ),
                ),
                Text(v, style: const TextStyle(color: Color(0xFF2E7D32))),
              ],
            ),
          ),
      ],
    ),
  ),
);

VmsActions _actions() => VmsActions(
  recordedSpans: (stream, from, to) async => [
    for (final hour in [0, 4, 8, 13, 18])
      RecordingSpan(from.add(Duration(hours: hour)), const Duration(hours: 3)),
  ],
  video: (context, stream, full) => Image.memory(
    _scenes[stream.cameraId % siteStride]!,
    fit: BoxFit.cover,
    gaplessPlayback: true,
  ),
  recordings: (context, camera, stream, {at}) {},
  ptz: FakeTalk(),
  addCamera: (_) {},
  removeCamera: (_, {password = '', code = ''}) async {},
  editCamera: (_, _, {password = '', code = ''}) async {},
);

Future<void> _precache(WidgetTester tester) async {
  await tester.runAsync(() async {
    final ctx = tester.element(find.byType(Scaffold).first);
    for (final b in [
      ..._scenes.values,
      _file('plan.png'),
      for (var i = 1; i <= 6; i++) _file('obj$i.jpg'),
    ]) {
      await precacheImage(MemoryImage(b), ctx);
    }
    await precacheImage(const AssetImage(AppBrand.mark), ctx);
  });
  await tester.pumpAndSettle();
}

Future<void> _shot(WidgetTester tester, String name) async {
  await tester.runAsync(
    () => Future<void>.delayed(const Duration(milliseconds: 300)),
  );
  await tester.pump();
  await expectLater(
    find.byType(MaterialApp).first,
    matchesGoldenFile('out/$name.png'),
  );
}

String _ago(Duration d) => _now.subtract(d).toUtc().toIso8601String();

/// A week of alarm handling across the sample cameras, as a server from
/// 0.19 reports it: busiest on weekday mornings, with one burst.
class _Reports implements ReportSource {
  @override
  Future<AlarmReport> alarmReport(ReportQuery query) async {
    final before = query.before ?? _now;
    final after = query.after ?? before.subtract(const Duration(days: 7));
    final days = [
      for (
        var d = DateTime(after.year, after.month, after.day);
        d.isBefore(before);
        d = DateTime(d.year, d.month, d.day + 1)
      )
        d,
    ];
    const perDay = [
      (2, 5, 14, 9),
      (1, 3, 11, 6),
      (0, 4, 18, 12),
      (3, 6, 22, 15),
      (1, 2, 9, 7),
      (0, 1, 4, 3),
      (0, 2, 6, 2),
      (1, 4, 12, 8),
    ];
    final byDay = [
      for (final (i, d) in days.indexed)
        () {
          final (c, h, n, l) = perDay[i % perDay.length];
          return {
            'day':
                '${d.year}-${'${d.month}'.padLeft(2, '0')}-'
                '${'${d.day}'.padLeft(2, '0')}',
            'count': c + h + n + l,
            'by_priority': {'4': c, '3': h, '2': n, '1': l},
          };
        }(),
    ];
    int sum(String p) =>
        byDay.fold(0, (t, d) => t + ((d['by_priority'] as Map)[p] as int));
    final total = byDay.fold(0, (t, d) => t + (d['count'] as int));
    Map<String, dynamic> times(int m, int p90, int n) => {
      'median_seconds': m,
      'p90_seconds': p90,
      'count': n,
    };
    return AlarmReport.fromJson({
      'after': after.toUtc().toIso8601String(),
      'before': before.toUtc().toIso8601String(),
      'time_zone': 'GMT',
      'totals': {
        'alarms': total,
        'acknowledged': total - 6,
        'resolved': total - 11,
        'escalated': 7,
        'waiting': 6,
        'false_alarms': 38,
      },
      'by_priority': {
        for (final p in ['1', '2', '3', '4']) p: sum(p),
      },
      'by_kind': [
        {'kind': 'motion', 'count': 61},
        {'kind': 'intrusion', 'count': 34},
        {'kind': 'tamper', 'count': 18},
        {'kind': 'door_forced', 'count': 12},
        {'kind': 'input', 'count': 9},
        {'kind': 'rule', 'count': total - 134},
      ],
      'by_disposition': [
        {
          'code': 'genuine',
          'label': 'Genuine: police or keyholder called',
          'count': 9,
        },
        {
          'code': 'false_environment',
          'label': 'False alarm: weather, animals or light',
          'count': 27,
        },
        {
          'code': 'false_equipment',
          'label': 'False alarm: equipment fault',
          'count': 11,
        },
        {'code': 'test', 'label': 'Test or maintenance', 'count': 6},
        {'code': '', 'label': 'No outcome given', 'count': total - 64},
      ],
      'false_alarm_rate': 38 / (total - 11),
      'by_day': byDay,
      'by_hour': const [
        1, 0, 1, 0, 0, 2, 4, 9, 16, 14, 11, 8, //
        7, 9, 10, 8, 12, 15, 9, 5, 4, 3, 2, 1,
      ],
      'top_cameras': [
        {
          'camera_id': 6,
          'name': 'Perimeter east',
          'count': 41,
          'false_alarms': 17,
        },
        {'camera_id': 1, 'name': 'Main gate', 'count': 29, 'false_alarms': 6},
        {'camera_id': 5, 'name': 'Loading bay', 'count': 22, 'false_alarms': 8},
        {
          'camera_id': 2,
          'name': 'Car park north',
          'count': 18,
          'false_alarms': 4,
        },
        {'camera_id': 8, 'name': 'Stores', 'count': 11, 'false_alarms': 1},
        {'camera_id': 3, 'name': 'Reception', 'count': 9, 'false_alarms': 2},
      ],
      'time_to_ack': {
        ...times(52, 340, total - 6),
        'by_priority': {
          '4': times(18, 41, 8),
          '3': times(35, 120, 27),
          '2': times(64, 410, 95),
          '1': times(140, 900, 60),
        },
      },
      'time_to_resolve': {
        ...times(420, 1860, total - 11),
        'by_priority': {
          '4': times(600, 1500, 8),
          '3': times(480, 1700, 26),
          '2': times(390, 1900, 92),
          '1': times(300, 2100, 59),
        },
      },
      'operators': [
        {
          'username': 'john',
          'acknowledged': 88,
          'resolved': 81,
          'median_ack_seconds': 41,
        },
        {
          'username': 'priya',
          'acknowledged': 72,
          'resolved': 70,
          'median_ack_seconds': 58,
        },
        {
          'username': 'sam',
          'acknowledged': 30,
          'resolved': 26,
          'median_ack_seconds': 95,
        },
      ],
      'alarm_rate': {
        'average_per_10_minutes': total / (7 * 144),
        'peak_per_10_minutes': 12,
        'peak_at': _ago(const Duration(days: 3, hours: 4)),
      },
      'truncated': false,
      'generated_at': _now.toUtc().toIso8601String(),
    });
  }

  @override
  Future<CsvFile> alarmReportCsv(ReportQuery query) async =>
      throw UnimplementedError();
}

/// The server's health: a camera offline, a quiet fire panel and an
/// old backup, with the media server running.
class _Health implements HealthSource {
  @override
  Future<void> acceptClock({String password = '', String code = ''}) async {}

  @override
  Future<HealthOverview> healthOverview() async => HealthOverview.fromJson({
    'status': 'critical',
    'checked_at': _ago(Duration.zero),
    'problems': [
      {
        'key': 'camera.offline:6',
        'severity': 'critical',
        'area': 'cameras',
        'title': 'Perimeter east is offline',
        'detail':
            'Its video isn\'t arriving. Check its power and network '
            'cable.',
        'camera_id': 6,
        'since': _ago(const Duration(minutes: 18)),
      },
      {
        'key': 'integration.silent:1',
        'severity': 'warning',
        'area': 'integrations',
        'title': 'Fire panel is silent',
        'detail':
            'Nothing came for over 60 minutes. Check the panel\'s '
            'printer port.',
        'integration_id': 1,
        'since': _ago(const Duration(hours: 2)),
      },
      {
        'key': 'backup.old',
        'severity': 'warning',
        'area': 'backup',
        'title': 'The settings were last backed up 41 days ago',
        'detail':
            'Make a backup in Server settings and keep it somewhere '
            'safe.',
        'since': _ago(const Duration(days: 11)),
      },
    ],
    'cameras': {
      'total': 8,
      'online': 7,
      'offline': 1,
      'recording': 7,
      'not_recording': 0,
      'recording_off': 0,
    },
    'storage': {
      'available': true,
      'total': 8000000000000,
      'free': 2600000000000,
      'min_free': 100000000000,
      'recordings_bytes': 5200000000000,
      'per_day': 160000000000,
      'days_held_estimate': 49,
      'retention_target_days': 30,
      'retention_met': true,
    },
    'integrations': [
      {
        'id': 1,
        'name': 'Fire panel',
        'kind': 'serial',
        'point_kind': 'smoke',
        'state': 'silent',
        'last_message_at': _ago(const Duration(hours: 2)),
        'silent_minutes': 60,
      },
      {
        'id': 2,
        'name': 'Intruder alarm',
        'kind': 'mqtt',
        'point_kind': 'pir',
        'state': 'connected',
        'last_message_at': _ago(const Duration(minutes: 3)),
        'silent_minutes': 0,
      },
    ],
    'access_systems': [
      {
        'id': 1,
        'name': 'Head office doors',
        'kind': '2n',
        'state': 'connected',
        'last_event_at': _ago(const Duration(minutes: 7)),
        'last_contact_at': _ago(Duration.zero),
        'error': '',
      },
    ],
    'media_server': {
      'installed': true,
      'running': true,
      'checked_at': _ago(Duration.zero),
      'down_since': null,
      'restarts': 0,
    },
    'certificate': {
      'expires_at': _now
          .add(const Duration(days: 300))
          .toUtc()
          .toIso8601String(),
    },
    'last_backup_at': _ago(const Duration(days: 41)),
    'ai': {
      'runtime': 'onnxruntime 1.23.2',
      'device': 'cuda',
      'accelerated': true,
    },
    'server': {
      'version': '0.19.0',
      'started_at': _ago(const Duration(days: 12, hours: 5)),
    },
  });
}

/// The sample cameras without the site name their groups start with, as
/// one of several servers.
class _OneSite extends _Source {
  @override
  Future<List<Camera>> cameras() async => [
    for (final c in await super.cameras())
      Camera(
        id: c.id,
        name: c.name,
        group: c.group.split('/').skip(1).join('/'),
        manufacturer: c.manufacturer,
        model: c.model,
        streams: c.streams,
      ),
  ];
}

/// A server whose cameras' network, image and stream settings can be read.
class _SettingsSource extends _Source
    implements
        CameraNetworkSource,
        CameraDeviceSource,
        CameraLensSource,
        CameraTurnSource {
  final _device = FakeDevice(quality: 6);

  @override
  Future<CameraNetworkReply> cameraNetwork(int cameraId) async =>
      const CameraNetworkReply(
        settings: CameraNetworkSettings(
          interface: 'eth0',
          name: 'eth0',
          mac: '00:18:85:32:5C:33',
          address: '192.168.100.64',
          prefix: 24,
          gateway: '192.168.100.1',
          dns: ['192.168.100.1', '8.8.8.8'],
          httpPort: 80,
          httpsPort: 443,
          rtspPort: 554,
        ),
        move: NetworkMove(
          state: 'done',
          address: '192.168.100.64',
          message: 'The camera answered at 192.168.100.64',
        ),
      );

  @override
  Future<NetworkChange> setCameraNetwork(
    int cameraId,
    CameraNetworkSettings settings,
  ) async => const NetworkChange(moving: false);

  @override
  Future<CameraDeviceSettings> cameraSettings(int cameraId) async {
    final d = await _device.cameraSettings(cameraId);
    StreamSettings extra(String token, String name, int w, int h, int kbps) =>
        StreamSettings(
          token: token,
          name: name,
          encoding: 'H264',
          width: w,
          height: h,
          frameRate: 15,
          bitrate: kbps,
          gop: 30,
          sizes: [(w, h)],
          frameRates: const SettingRange(1, 30),
          gops: const SettingRange(1, 250),
        );
    final p = d.picture!;
    return CameraDeviceSettings(
      webPage: d.webPage,
      picture: PictureSettings(
        brightness: p.brightness,
        contrast: p.contrast,
        saturation: p.saturation,
        sharpness: p.sharpness,
        irCut: p.irCut,
        wdr: p.wdr,
        wdrLevel: p.wdrLevel,
        backlight: p.backlight,
        whiteBalance: 'AUTO',
        defog: 'OFF',
        noiseReduction: 0.5,
      ),
      pictureOptions: PictureOptions(
        brightness: d.pictureOptions.brightness,
        contrast: d.pictureOptions.contrast,
        saturation: d.pictureOptions.saturation,
        sharpness: d.pictureOptions.sharpness,
        wdrLevel: d.pictureOptions.wdrLevel,
        irCut: d.pictureOptions.irCut,
        wdr: d.pictureOptions.wdr,
        backlight: d.pictureOptions.backlight,
        whiteBalance: const ['AUTO', 'MANUAL'],
        defog: const ['OFF', 'ON', 'AUTO'],
        noiseReduction: const SettingRange(0, 1),
      ),
      streams: [
        ...d.streams,
        extra('v2', 'Secondary', 640, 360, 512),
        extra('v3', 'Mobile', 320, 180, 256),
      ],
      lens: const CameraLens(
        focusMove: 'continuous',
        focusAuto: true,
        rotate: 'OFF',
        rotateModes: ['OFF', 'ON'],
        degrees: [90, 180, 270],
        irLamp: ['On', 'Off', 'Auto'],
      ),
    );
  }

  @override
  Future<void> cameraFocus(int cameraId, String action) async {}

  @override
  Future<void> setCameraRotation(int cameraId, String rotate, int d) async {}

  @override
  Future<void> setCameraIrLamp(int cameraId, String state) async {}

  @override
  Future<Camera> setCameraTurn(int cameraId, int turn) async =>
      (await cameras()).firstWhere((c) => c.id == cameraId);

  @override
  Future<void> setPicture(int cameraId, PictureSettings change) async {}

  @override
  Future<void> setStream(
    int cameraId,
    String token, {
    int width = 0,
    int height = 0,
    int frameRate = 0,
    int bitrate = 0,
    int gop = 0,
    double? quality,
  }) async {}
}

void main() {
  setUpAll(_loadFonts);

  for (final (tab, dark) in [
    (CameraSettingsTab.general, false),
    (CameraSettingsTab.network, true),
    (CameraSettingsTab.image, true),
    (CameraSettingsTab.image, false),
    (CameraSettingsTab.streams, true),
    (CameraSettingsTab.recording, false),
  ]) {
    testWidgets(
      'camera settings page: ${tab.name} ${dark ? 'dark' : 'light'}',
      (tester) async {
        tester.view.physicalSize = const Size(1600, 950);
        tester.view.devicePixelRatio = 1;
        addTearDown(tester.view.reset);
        final board = Board(_SettingsSource());
        await tester.runAsync(board.refresh);
        await tester.pumpWidget(
          MaterialApp(
            debugShowCheckedModeBanner: false,
            theme: buildTheme(dark ? Brightness.dark : Brightness.light),
            home: CameraSettingsPage(
              board: board,
              cameraId: 1,
              initialTab: tab,
              templates: const ['Office hours'],
              actions: VmsActions(
                editCamera: (c, e, {password = '', code = ''}) async {},
                video: _actions().video,
                ptz: FakePtz(),
              ),
            ),
          ),
        );
        await _precache(tester);
        await _shot(
          tester,
          'camera-settings-${tab.name}-${dark ? 'dark' : 'light'}',
        );
      },
    );
  }

  Future<Board> shell(
    WidgetTester tester, {
    required Size size,
    required Brightness brightness,
    required Views views,
    VmsSource? source,
    String? serverName,
    VmsActions? actions,
    bool controlRoom = false,
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final board = Board(source ?? _Source());
    // The board's timers (such as the recording dot's) end with it.
    addTearDown(board.dispose);
    await tester.runAsync(board.refresh);
    board.live = true;
    await tester.pumpWidget(
      MaterialApp(
        debugShowCheckedModeBanner: false,
        theme: buildTheme(brightness, controlRoom: controlRoom),
        home: HomeShell(
          board: board,
          views: views,
          user: _john,
          theme: ThemeChoice(
            controlRoom
                ? ThemeLook.controlRoom
                : brightness == Brightness.dark
                ? ThemeLook.dark
                : ThemeLook.light,
          ),
          onLogout: () {},
          onServers: serverName == null ? null : () {},
          serverName: serverName,
          actions: actions ?? _actions(),
          maps: _Maps(),
          bookmarks: _Bookmarks(),
          objects: _Objects(),
          admin: _Admin(),
          doors: _Doors(),
          reports: _Reports(),
          health: _Health(),
          onChangePassword: (_, _, {code = ''}) async {},
        ),
      ),
    );
    await _precache(tester);
    return board;
  }

  /// Opens Reports or System health from the account menu, as a tab,
  /// shoots it as [name], and closes the tab.
  Future<void> menuPage(WidgetTester tester, String page, String name) async {
    await tester.tap(find.byTooltip('Account and settings'));
    await tester.pumpAndSettle();
    await tester.tap(find.text(page).last);
    await tester.pumpAndSettle();
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 300)),
    );
    await tester.pumpAndSettle();
    await _shot(tester, name);
    await tester.tap(find.byTooltip('Close $page'));
    await tester.pumpAndSettle();
  }

  Views nine() => Views([
    CameraView(
      name: 'All sites',
      columns: 3,
      cells: [1, 2, 3, 4, 5, 6, 7, 8, null],
      tours: {
        8: const CameraTour(cameras: [5, 7, 2], seconds: 10),
      },
    ),
  ]);

  // The control room theme (ISA-101) on Live, Focus and Alarms.
  testWidgets('desktop control room', (tester) async {
    await shell(
      tester,
      size: const Size(1600, 1000),
      brightness: Brightness.dark,
      views: nine(),
      controlRoom: true,
    );
    await _shot(tester, 'desktop-live-control-room');
    for (final page in ['Focus', 'Alarms']) {
      await openPage(tester, page);
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 300)),
      );
      await tester.pumpAndSettle();
      await _shot(tester, 'desktop-${page.toLowerCase()}-control-room');
    }
    await menuPage(tester, 'Reports', 'desktop-reports-control-room');
    await menuPage(tester, 'System health', 'desktop-health-control-room');
  });

  for (final b in Brightness.values) {
    testWidgets('reports and health ${b.name}', (tester) async {
      await shell(
        tester,
        size: const Size(1600, 1000),
        brightness: b,
        views: nine(),
      );
      await menuPage(tester, 'Reports', 'desktop-reports-${b.name}');
      await menuPage(tester, 'System health', 'desktop-health-${b.name}');
    });
  }

  for (final b in Brightness.values) {
    testWidgets('panels ${b.name}', (tester) async {
      final base = _actions();
      final actions = VmsActions(
        video: base.video,
        recordedSpans: base.recordedSpans,
        recordings: base.recordings,
        buttons: _ShotButtons(),
        webPage: _shotPage,
      );
      final views = Views([
        CameraView(
          name: 'Gatehouse',
          columns: 2,
          cells: [1, null, null, null],
          panels: {
            1: const TilePanel(kind: PanelKind.map),
            2: const TilePanel(kind: PanelKind.buttons, title: 'Site controls'),
            3: const TilePanel(
              kind: PanelKind.web,
              url: 'https://bms.example/plant',
              title: 'Building management',
            ),
          },
          items: {
            0: const [
              TileItem(kind: TileItem.button, id: 2, x: 0.18, y: 0.85),
              TileItem(kind: TileItem.point, id: 1, x: 0.85, y: 0.5),
              TileItem(kind: TileItem.point, id: 2, x: 0.85, y: 0.78),
            ],
          },
        ),
      ]);
      final board = await shell(
        tester,
        size: const Size(1600, 1000),
        brightness: b,
        views: views,
        actions: actions,
      );
      board.apply(
        VmsEvent(
          id: 'pt',
          type: 'point.changed',
          at: _now,
          cameraId: 0,
          data: {
            'point_id': 1,
            'name': 'Kitchen smoke',
            'kind': 'smoke',
            'state': 'active',
          },
        ),
      );
      for (var i = 0; i < 3; i++) {
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 200)),
        );
        await tester.pump(const Duration(milliseconds: 100));
      }
      await _shot(tester, 'desktop-panels-${b.name}');
      views.placeItems(0);
      await tester.pump(const Duration(milliseconds: 300));
      await _shot(tester, 'desktop-place-items-${b.name}');
      views.placeItems(null);
      await tester.pump(const Duration(milliseconds: 300));
      await tester.tap(
        find.byTooltip('Tile options for Building management').first,
      );
      await tester.pump(kDoubleTapTimeout);
      await tester.pump(const Duration(milliseconds: 500));
      await _shot(tester, 'desktop-panel-menu-${b.name}');
    });

    testWidgets('alarm tiles ${b.name}', (tester) async {
      final views = Views([
        CameraView(
          name: 'Control room',
          columns: 3,
          cells: [1, 2, 3, 4, null, 5, 7, 8, null],
          armed: {4, 8},
          alarms: {
            4: TileAlarm(
              alarmId: 41,
              cameraId: 6,
              at: _now.subtract(const Duration(minutes: 3)),
            ),
          },
        ),
      ]);
      final board = await shell(
        tester,
        size: const Size(1600, 1000),
        brightness: b,
        views: views,
      );
      await _shot(tester, 'desktop-alarm-tiles-${b.name}');
      await tester.tap(find.byTooltip('Tile options for Loading bay').first);
      await tester.pump(kDoubleTapTimeout);
      await tester.pumpAndSettle();
      await _shot(tester, 'desktop-arm-tile-menu-${b.name}');
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();
      board.apply(
        VmsEvent(
          id: 'p',
          type: 'alarm.started',
          at: _now,
          cameraId: 3,
          data: {
            'alarm_id': 60,
            'kind': 'rule',
            'source': 'Smoke detector: Kitchen',
            'popup': true,
            'message':
                'Smoke in the kitchen. Check the camera, then call the fire '
                'brigade on 999 and the keyholder on 07700 900123.',
            'rule': 'Kitchen smoke',
          },
        ),
      );
      await tester.pumpAndSettle();
      await _shot(tester, 'desktop-alarm-popup-${b.name}');
    });

    testWidgets('desktop ${b.name}', (tester) async {
      await shell(
        tester,
        size: const Size(1600, 1000),
        brightness: b,
        views: nine(),
      );
      await _shot(tester, 'desktop-live-${b.name}');
      await tester.tap(find.byTooltip('Layout'));
      await tester.pumpAndSettle();
      await _shot(tester, 'desktop-layout-picker-${b.name}');
      await tester.tap(find.text('6 tiles').last);
      await tester.pumpAndSettle();
      await _shot(tester, 'desktop-layout-1plus5-${b.name}');
      await tester.tap(find.byTooltip(RegExp('^Edit view')));
      await tester.pumpAndSettle();
      await _shot(tester, 'desktop-view-editor-${b.name}');
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      for (final page in ['Focus', 'Alarms', 'Search', 'Doors', 'Maps']) {
        await openPage(tester, page);
        if (page == 'Alarms') {
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 300)),
          );
          await tester.pumpAndSettle();
          await _shot(tester, 'desktop-alarm-response-${b.name}');
          await tester.tap(find.text('History'));
        }
        if (page == 'Focus') {
          await _shot(tester, 'desktop-focus-attention-${b.name}');
          await tester.tap(find.text('Events I see'));
          await tester.pumpAndSettle();
          await _shot(tester, 'desktop-events-i-see-${b.name}');
          await tester.pageBack();
          await tester.pumpAndSettle();
          await tester.tap(find.text('Perimeter east').last);
        }
        await tester.pumpAndSettle();
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 300)),
        );
        await tester.pumpAndSettle();
        await _shot(tester, 'desktop-${page.toLowerCase()}-${b.name}');
        if (page == 'Search') {
          await tester.tap(find.text('People and vehicles'));
          await tester.pumpAndSettle();
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 300)),
          );
          await tester.pumpAndSettle();
          await _shot(tester, 'desktop-search-objects-${b.name}');
          if (b == Brightness.dark) {
            await tester.tap(find.text('Teach it something new'));
            await tester.pumpAndSettle();
            for (final d in ['Person, blue top', 'Person, red top']) {
              await tester.tap(find.textContaining(d));
              await tester.pump();
            }
            await tester.tap(find.text('Grey car'));
            await tester.pump();
            await tester.tap(find.text('Grey car'));
            await tester.enterText(
              find.widgetWithText(TextField, 'Name'),
              'delivery driver',
            );
            await tester.pumpAndSettle();
            await _shot(tester, 'desktop-search-teach-${b.name}');
            await tester.tap(find.text('Cancel'));
            await tester.pumpAndSettle();
          }
          await tester.tap(find.text('Events'));
          await tester.pumpAndSettle();
        }
      }
    });
  }

  for (final b in Brightness.values) {
    testWidgets('sign in ${b.name}', (tester) async {
      tester.view.physicalSize = const Size(1600, 1000);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        MaterialApp(
          debugShowCheckedModeBanner: false,
          theme: buildTheme(b),
          home: ConnectScreen(
            saved: const SavedServer(
              address: 'vms.amax.local',
              username: 'john',
            ),
            onConnected: (_, _) {},
          ),
        ),
      );
      await _precache(tester);
      await _shot(tester, 'sign-in-${b.name}');
    });
  }

  for (final b in Brightness.values) {
    testWidgets('several servers ${b.name}', (tester) async {
      const far = 1 * siteStride;
      await shell(
        tester,
        size: const Size(1600, 1000),
        brightness: b,
        source: FleetSource(
          fleetSites([
            (slot: 0, name: 'Head office', source: _OneSite()),
            (slot: 1, name: 'Depot', source: _OneSite()),
          ]),
        ),
        serverName: 'Head office',
        views: Views([
          CameraView(
            name: 'Both sites',
            columns: 3,
            cells: [1, 2, 3, far + 4, far + 5, far + 6],
          ),
        ]),
      );
      await _shot(tester, 'servers-live-${b.name}');
    });

    testWidgets('server list ${b.name}', (tester) async {
      tester.view.physicalSize = const Size(1200, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final sessions = Sessions(
        ServerBook(const [
          ServerEntry(slot: 0, name: 'Head office', address: 'vms.amax.local'),
          ServerEntry(slot: 1, name: 'Depot', address: '10.20.0.5'),
          ServerEntry(
            slot: 2,
            name: 'Retail park',
            address: 'relay.amaxportal.uk/3f0a9c',
          ),
        ]),
        persist: false,
      );
      await tester.pumpWidget(
        MaterialApp(
          debugShowCheckedModeBanner: false,
          theme: buildTheme(b),
          home: ServersScreen(sessions: sessions, onOpen: () {}),
        ),
      );
      await _precache(tester);
      await _shot(tester, 'servers-list-${b.name}');
    });
  }

  testWidgets('sign in with servers found', (tester) async {
    tester.view.physicalSize = const Size(1600, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      MaterialApp(
        debugShowCheckedModeBanner: false,
        theme: buildTheme(Brightness.light),
        home: ConnectScreen(
          saved: const SavedServer(address: 'localhost', username: 'john'),
          finder: () async => const [
            FoundServer(
              host: 'localhost',
              port: 7443,
              name: 'AMAX-NVR1',
              thisComputer: true,
            ),
            FoundServer(
              host: '192.168.1.40',
              port: 7443,
              name: 'GATEHOUSE',
              setupNeeded: true,
            ),
          ],
          onConnected: (_, _) {},
        ),
      ),
    );
    await tester.pumpAndSettle();
    await _precache(tester);
    await _shot(tester, 'sign-in-found-light');
  });

  for (final b in Brightness.values) {
    testWidgets('first-run setup ${b.name}', (tester) async {
      tester.view.physicalSize = const Size(1600, 1100);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        MaterialApp(
          debugShowCheckedModeBanner: false,
          theme: buildTheme(b),
          home: FirstRunPage(
            source: _ShotFirstRun(),
            address: 'localhost',
            info: const SetupInfo(
              needed: true,
              thisComputer: true,
              host: 'AMAX-NVR1',
              volumes: [
                Volume(
                  path: r'D:\',
                  label: 'Video (D:)',
                  total: 8000 << 30,
                  free: 7900 << 30,
                  folder: r'D:\Amax VMS Recordings',
                ),
                Volume(
                  path: r'C:\',
                  label: 'Local Disk (C:)',
                  total: 500 << 30,
                  free: 310 << 30,
                  system: true,
                ),
              ],
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      await tester.enterText(find.byKey(const Key('setup-username')), 'john');
      await tester.enterText(
        find.byKey(const Key('setup-password')),
        'a-long-password',
      );
      await tester.enterText(
        find.byKey(const Key('setup-confirm')),
        'a-long-password',
      );
      await _precache(tester);
      await _shot(tester, 'first-run-1-account-${b.name}');
      await tester.tap(find.byKey(const Key('setup-next')));
      await tester.pumpAndSettle();
      await _shot(tester, 'first-run-2-disk-${b.name}');
      await tester.tap(find.byKey(const Key('setup-finish')));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('more-ways')));
      await tester.pumpAndSettle();
      await tester.enterText(
        find.byKey(const Key('scan-range')),
        '192.168.20.0/24',
      );
      await tester.enterText(
        find.byKey(const Key('camera-password')),
        'camera-pass',
      );
      await tester.pumpAndSettle();
      await _shot(tester, 'first-run-3-cameras-${b.name}');
    });
  }

  testWidgets('desktop camera page', (tester) async {
    await shell(
      tester,
      size: const Size(1600, 1000),
      brightness: Brightness.dark,
      views: nine(),
    );
    // A double click on a tile opens the camera full size.
    final atPerimeter =
        tester.getCenter(find.byTooltip('Tile options for Perimeter east')) +
        const Offset(-150, 120);
    await tester.tapAt(atPerimeter);
    await tester.pump(const Duration(milliseconds: 50));
    await tester.tapAt(atPerimeter);
    await tester.pumpAndSettle();
    await _precache(tester);
    await _shot(tester, 'desktop-camera-dark');
  });

  testWidgets('desktop camera page with PTZ', (tester) async {
    await shell(
      tester,
      size: const Size(1600, 1000),
      brightness: Brightness.dark,
      views: nine(),
    );
    // A double click on a tile opens the camera full size.
    final atMain =
        tester.getCenter(find.byTooltip('Tile options for Main gate')) +
        const Offset(-150, 120);
    await tester.tapAt(atMain);
    await tester.pump(const Duration(milliseconds: 50));
    await tester.tapAt(atMain);
    await tester.pumpAndSettle();
    await tester.tap(find.text('PTZ'));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('Listen to the camera'));
    await tester.pumpAndSettle();
    await _precache(tester);
    await _shot(tester, 'desktop-camera-ptz-dark');
    await tester.tap(find.byTooltip('Outputs'));
    await tester.pumpAndSettle();
    await _shot(tester, 'desktop-camera-outputs-dark');
    await tester.tap(find.text('Close'));
    await tester.pumpAndSettle();
    await tester.pageBack();
    await tester.pumpAndSettle();
    final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
    await mouse.addPointer(location: Offset.zero);
    await mouse.moveTo(
      tester.getCenter(find.byTooltip('Tile options for Main gate')) +
          const Offset(-150, 120),
    );
    await tester.pumpAndSettle();
    await _shot(tester, 'desktop-live-hover-dark');
    await mouse.removePointer();
    await tester.tapAt(
      tester.getCenter(find.byTooltip('Tile options for Car park north')) +
          const Offset(-150, 120),
      buttons: kSecondaryMouseButton,
    );
    await tester.pumpAndSettle();
    await _shot(tester, 'desktop-tile-right-click-dark');
  });

  testWidgets('phone', (tester) async {
    await shell(
      tester,
      size: const Size(412, 900),
      brightness: Brightness.dark,
      views: nine(),
    );
    await _shot(tester, 'phone-live-dark');
    await tester.tap(find.text('Alarms').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('History'));
    await tester.pumpAndSettle();
    await _shot(tester, 'phone-alarms-dark');
  });

  // Every page on a phone, light and dark, and the More sheet.
  for (final b in Brightness.values) {
    testWidgets('phone tour ${b.name}', (tester) async {
      await shell(
        tester,
        size: const Size(412, 900),
        brightness: b,
        views: nine(),
      );
      Future<void> settle() async {
        await tester.pumpAndSettle();
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 300)),
        );
        await tester.pumpAndSettle();
      }

      final bar = find.byType(NavigationBar);
      Finder tab(String label) =>
          find.descendant(of: bar, matching: find.text(label));
      await _shot(tester, 'phone-tour-live-${b.name}');
      for (final page in ['Focus', 'Alarms', 'Search', 'Maps', 'Doors']) {
        if (tab(page).evaluate().isNotEmpty) {
          await tester.tap(tab(page));
        } else {
          await tester.tap(tab('More'));
          await tester.pumpAndSettle();
          if (page == 'Focus') await _shot(tester, 'phone-tour-more-${b.name}');
          final entry = find.descendant(
            of: find.byType(BottomSheet),
            matching: find.text(page),
          );
          await tester.ensureVisible(entry.first);
          await tester.pumpAndSettle();
          await tester.tap(entry.first);
        }
        await settle();
        await _shot(tester, 'phone-tour-${page.toLowerCase()}-${b.name}');
      }
      await tester.tap(tab('More'));
      await tester.pumpAndSettle();
      await _shot(tester, 'phone-tour-more-${b.name}');
    });
  }

  // The Live / Recordings switch in both places, the drawer from Menu
  // and a message with its close button.
  for (final b in Brightness.values) {
    testWidgets('live and recordings bar ${b.name}', (tester) async {
      final base = _actions();
      await shell(
        tester,
        size: const Size(1600, 1000),
        brightness: b,
        views: nine(),
        actions: VmsActions(
          recordedSpans: base.recordedSpans,
          video: base.video,
          recordings: base.recordings,
          ptz: base.ptz,
          reviewPlayer: (camera, stream, at, onPosition) => ColoredBox(
            color: Colors.black,
            child: Center(
              child: Image.memory(
                _scenes[camera.id % siteStride]!,
                fit: BoxFit.contain,
              ),
            ),
          ),
        ),
      );
      ScaffoldMessenger.of(tester.element(find.byType(HomeShell))).showSnackBar(
        SnackBar(
          content: const Text('Deleted “View 1 copy”.'),
          action: SnackBarAction(label: 'Undo', onPressed: () {}),
        ),
      );
      await tester.pumpAndSettle();
      await _shot(tester, 'desktop-live-bar-message-${b.name}');
      await tester.tap(find.byTooltip('Close').last);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Recordings').first);
      await tester.pumpAndSettle();
      await _shot(tester, 'desktop-recordings-bar-${b.name}');
      await tester.tap(
        find.descendant(
          of: find.byType(SegmentedButton<bool>),
          matching: find.text('Live'),
        ),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(TextButton, 'Menu'));
      await tester.pumpAndSettle();
      await _shot(tester, 'desktop-menu-drawer-${b.name}');
    });
  }

  testWidgets('settings', (tester) async {
    tester.view.physicalSize = const Size(1400, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      MaterialApp(
        debugShowCheckedModeBanner: false,
        theme: buildTheme(Brightness.light),
        home: SettingsPage(
          source: _Admin(),
          me: _john,
          cameras: await _Source().cameras(),
        ),
      ),
    );
    await tester.pumpAndSettle();
    await _shot(tester, 'settings-system-light');
    // Remote access, with the QR code phones scan to add the site.
    await tester.tap(find.widgetWithText(Tab, 'System'));
    await tester.pumpAndSettle();
    await tester.scrollUntilVisible(
      find.byKey(const Key('remote-qr')),
      300,
      scrollable: find
          .descendant(
            of: find.byType(SystemTab),
            matching: find.byType(Scrollable),
          )
          .first,
    );
    await tester.pumpAndSettle();
    await tester.drag(
      find.byKey(const Key('remote-qr')),
      const Offset(0, -150),
    );
    await tester.pumpAndSettle();
    await _shot(tester, 'settings-remote-access-light');
    await tester.tap(find.text('Users').last);
    await tester.pumpAndSettle();
    await _shot(tester, 'settings-users-light');
    await tester.tap(find.byTooltip('Change front-desk'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Choose cameras'));
    await tester.pumpAndSettle();
    await _shot(tester, 'settings-user-cameras-light');
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Rules'));
    await tester.pumpAndSettle();
    await _shot(tester, 'settings-rules-light');
    await tester.tap(find.text('Person in the car park at night'));
    await tester.pumpAndSettle();
    await _shot(tester, 'settings-rule-light');
    await tester.drag(find.text('Only at some times'), const Offset(0, -700));
    await tester.pumpAndSettle();
    await _shot(tester, 'settings-rule-actions-light');
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Fire in the kitchen'));
    await tester.pumpAndSettle();
    await _shot(tester, 'settings-rule-fire-light');
    await tester.drag(find.text('Only while'), const Offset(0, -600));
    await tester.pumpAndSettle();
    await _shot(tester, 'settings-rule-fire-actions-light');
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    await tester.tap(find.textContaining('Email server'));
    await tester.pumpAndSettle();
    await _shot(tester, 'settings-email-light');
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Integrations'));
    await tester.pumpAndSettle();
    await _shot(tester, 'settings-integrations-light');
    await tester.tap(find.text('Add integration'));
    await tester.pumpAndSettle();
    await _shot(tester, 'settings-integration-panel-light');
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Webhooks'));
    await tester.pumpAndSettle();
    await _shot(tester, 'settings-webhooks-light');
    // The audit log is under Logs.
    await tester.tap(find.text('Logs'));
    await tester.pumpAndSettle();
    await _shot(tester, 'settings-audit-light');
  });

  testWidgets('analytics zones', (tester) async {
    tester.view.physicalSize = const Size(1000, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final picture = File('tool/screenshots/assets/scene3.jpg')
        .readAsBytesSync();
    await tester.pumpWidget(
      MaterialApp(
        debugShowCheckedModeBanner: false,
        theme: buildTheme(Brightness.dark),
        home: Builder(
          builder: (context) => Scaffold(
            body: Center(
              child: FilledButton(
                onPressed: () => showDialog<void>(
                  context: context,
                  builder: (_) => ZoneEditorDialog(
                    picture: () async => picture,
                    zones: const [
                      Zone(
                        name: 'Zone 1',
                        points: [
                          Offset(0.05, 0.55),
                          Offset(0.45, 0.45),
                          Offset(0.6, 0.95),
                          Offset(0.08, 0.97),
                        ],
                      ),
                      Zone(
                        name: 'Zone 2',
                        points: [
                          Offset(0.62, 0.4),
                          Offset(0.95, 0.38),
                          Offset(0.97, 0.7),
                        ],
                      ),
                    ],
                  ),
                ),
                child: const Text('open'),
              ),
            ),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    await tester.runAsync(() async {
      final img = find.byType(Image).evaluate().first;
      await precacheImage((img.widget as Image).image, img);
    });
    await tester.pumpAndSettle();
    await _shot(tester, 'analytics-zones-dark');
  });

  testWidgets('camera analytics settings', (tester) async {
    tester.view.physicalSize = const Size(1000, 1100);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      MaterialApp(
        debugShowCheckedModeBanner: false,
        theme: buildTheme(Brightness.dark),
        home: Builder(
          builder: (context) => Scaffold(
            body: Center(
              child: FilledButton(
                onPressed: () => showDialog<void>(
                  context: context,
                  builder: (_) => const EditCameraDialog(
                    name: 'Reception',
                    group: 'Head office',
                    groups: ['Head office'],
                    defaultRetentionDays: 30,
                    objectDetection: true,
                    analytics: Analytics(
                      motion: true,
                      sensitivity: 6,
                      objects: true,
                      zones: [
                        Zone(
                          name: 'Zone 1',
                          points: [
                            Offset(0, 0.5),
                            Offset(1, 0.5),
                            Offset(1, 1),
                          ],
                        ),
                      ],
                    ),
                  ),
                ),
                child: const Text('open'),
              ),
            ),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    await tester.scrollUntilVisible(
      find.text('Change zones'),
      300,
      scrollable: find.byType(Scrollable).last,
    );
    await tester.pumpAndSettle();
    await _shot(tester, 'camera-analytics-dark');
  });

  for (final b in Brightness.values) {
    testWidgets('camera clocks ${b.name}', (tester) async {
      tester.view.physicalSize = const Size(1100, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        MaterialApp(
          debugShowCheckedModeBanner: false,
          theme: buildTheme(b),
          home: Scaffold(
            appBar: AppBar(title: const Text('Camera clocks')),
            body: CameraClocksTab(source: FakeClocks()),
          ),
        ),
      );
      await tester.pumpAndSettle();
      await _shot(tester, 'camera-clocks-${b.name}');
    });
  }

  testWidgets('camera recording schedule', (tester) async {
    tester.view.physicalSize = const Size(1000, 1100);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      MaterialApp(
        debugShowCheckedModeBanner: false,
        theme: buildTheme(Brightness.dark),
        home: Builder(
          builder: (context) => Scaffold(
            body: Center(
              child: FilledButton(
                onPressed: () => showDialog<void>(
                  context: context,
                  builder: (_) => const EditCameraDialog(
                    name: 'Loading bay',
                    group: 'Warehouse',
                    groups: ['Warehouse'],
                    defaultRetentionDays: 30,
                    retentionDays: 60,
                    recordSchedule: RuleSchedule(
                      days: [1, 2, 3, 4, 5, 6],
                      from: '18:00',
                      to: '07:00',
                    ),
                  ),
                ),
                child: const Text('open'),
              ),
            ),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    await _shot(tester, 'camera-schedule-dark');
  });

  testWidgets('two-factor setup', (tester) async {
    tester.view.physicalSize = const Size(1000, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      MaterialApp(
        debugShowCheckedModeBanner: false,
        theme: buildTheme(Brightness.dark),
        home: Builder(
          builder: (context) => Scaffold(
            body: Center(
              child: TextButton(
                onPressed: () => showDialog<bool>(
                  context: context,
                  builder: (_) =>
                      TwoFactorDialog(source: _TwoFactor(), enabled: false),
                ),
                child: const Text('open'),
              ),
            ),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextField), 'my password');
    await tester.tap(find.text('Continue'));
    await tester.pumpAndSettle();
    await _shot(tester, 'two-factor-dark');
  });

  for (final b in Brightness.values) {
    testWidgets('camera picture and streams ${b.name}', (tester) async {
      tester.view.physicalSize = const Size(1000, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        MaterialApp(
          debugShowCheckedModeBanner: false,
          theme: buildTheme(b),
          home: Builder(
            builder: (context) => Scaffold(
              body: Center(
                child: TextButton(
                  onPressed: () => showDialog<void>(
                    context: context,
                    builder: (_) => CameraDeviceDialog(
                      source: FakeDevice(),
                      camera: const Camera(
                        id: 6,
                        name: 'Perimeter east',
                        manufacturer: 'Avigilon',
                        model: '3.0C-H3A-BO1-IR',
                        streams: [],
                      ),
                    ),
                  ),
                  child: const Text('open'),
                ),
              ),
            ),
          ),
        ),
      );
      await tester.tap(find.text('open'));
      await tester.pumpAndSettle();
      await _shot(tester, 'camera-picture-${b.name}');
      await tester.tap(find.text('Streams'));
      await tester.pumpAndSettle();
      await _shot(tester, 'camera-streams-${b.name}');
    });
  }

  testWidgets('check an exported clip', (tester) async {
    tester.view.physicalSize = const Size(1000, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      MaterialApp(
        debugShowCheckedModeBanner: false,
        theme: buildTheme(Brightness.dark),
        home: Builder(
          builder: (context) => Scaffold(
            body: Center(
              child: TextButton(
                onPressed: () => showDialog<void>(
                  context: context,
                  builder: (_) => VerifyExportDialog(
                    source: _Exports(),
                    hasher: () async => (
                      'Gate_2026-12-10_09-00-00.mp4',
                      '3f0a9c2e7d4b51a8e6c0f2d9b7a4e1c3d5f8a0b2c4e6f8091a2b3c4d5e6f7a8b',
                    ),
                  ),
                ),
                child: const Text('open'),
              ),
            ),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Choose file'));
    await tester.pumpAndSettle();
    await _shot(tester, 'verify-export-dark');
  });
  testWidgets('talking through a camera speaker', (tester) async {
    tester.view.physicalSize = const Size(1600, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final realTalk = LiveTalk.instance;
    LiveTalk.instance = LiveTalk(microphone: FakeMic.new);
    addTearDown(() => LiveTalk.instance = realTalk);
    final board = Board(_Source());
    addTearDown(board.dispose);
    await tester.runAsync(board.refresh);
    await tester.pumpWidget(
      MaterialApp(
        debugShowCheckedModeBanner: false,
        theme: buildTheme(Brightness.dark),
        home: CameraPage(
          board: board,
          user: _john,
          cameraId: 1,
          actions: _actions(),
        ),
      ),
    );
    await _precache(tester);
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip(TalkButton.startText));
    await tester.pumpAndSettle();
    await _shot(tester, 'desktop-camera-talk-dark');
    await tester.tap(find.byTooltip(TalkButton.stopText));
    await tester.pumpAndSettle();
  });

  testWidgets('access control systems', (tester) async {
    tester.view.physicalSize = const Size(1600, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final board = Board(_Source());
    await tester.runAsync(board.refresh);
    await tester.pumpWidget(
      MaterialApp(
        debugShowCheckedModeBanner: false,
        theme: buildTheme(Brightness.dark),
        home: Scaffold(
          body: DoorsPage(
            board: board,
            user: _john,
            source: _Doors(),
            actions: _actions(),
            wide: true,
          ),
        ),
      ),
    );
    await _precache(tester);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Access control systems'));
    await tester.pumpAndSettle();
    await _shot(tester, 'access-systems-dark');
    await tester.tap(find.textContaining('Connect a 2N'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(TextField, 'Name'),
      'Front gate',
    );
    await tester.enterText(
      find.widgetWithText(TextField, 'Address'),
      '192.168.1.50',
    );
    await tester.enterText(
      find.widgetWithText(TextField, 'Integration user'),
      'vms',
    );
    await tester.enterText(find.widgetWithText(TextField, 'Password'), 'pw');
    await tester.tap(find.widgetWithText(OutlinedButton, 'Test'));
    await tester.pumpAndSettle();
    await _shot(tester, 'access-connect-2n-dark');
  });

  testWidgets('map with an active detector', (tester) async {
    tester.view.physicalSize = const Size(1600, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final board = Board(_Source());
    await tester.runAsync(board.refresh);
    board.pointUpdates[1] = const Point(
      id: 1,
      integrationId: 1,
      key: 'L1D12',
      name: 'Kitchen smoke',
      kind: 'smoke',
      cameras: [3],
      state: 'active',
      text: 'FIRE L1 D012 KITCHEN SMOKE',
    );
    await tester.pumpWidget(
      MaterialApp(
        debugShowCheckedModeBanner: false,
        theme: buildTheme(Brightness.dark),
        // Reduced motion shows the alarm steady, so the picture is stable.
        builder: (context, child) => MediaQuery(
          data: MediaQuery.of(context).copyWith(disableAnimations: true),
          child: child!,
        ),
        home: Scaffold(
          body: MapsPage(board: board, user: _john, source: _Maps()),
        ),
      ),
    );
    await _precache(tester);
    await tester.pumpAndSettle();
    await _shot(tester, 'map-active-detector-dark');
    await tester.tap(find.bySemanticsLabel('Kitchen, active'));
    await tester.pumpAndSettle();
    await _shot(tester, 'map-detector-sheet-dark');
  });
}

class _TwoFactor implements TwoFactorSource {
  @override
  Future<TwoFactorSetup> setupTwoFactor(
    String password, {
    String code = '',
  }) async => (
    secret: 'K5XG2ZLTMFWGKYLNMF4HMZLTOVZWK4TT',
    uri: 'otpauth://totp/Amax%20VMS:john?secret=K5XG2ZLTMFWGKYLNMF4HMZLTOVZWK4TT&issuer=Amax+VMS',
  );
  @override
  Future<void> enableTwoFactor(String code) async {}
  @override
  Future<void> disableTwoFactor(String code) async {}
}

class _Doors implements DoorSource {
  static DoorEvent _e(
    int id,
    int door,
    String kind,
    int minutes, [
    String person = '',
    String card = '',
  ]) => DoorEvent(
    id: id,
    doorId: door,
    kind: kind,
    person: person,
    credential: card,
    at: _now.subtract(Duration(minutes: minutes)),
  );

  final events = [
    _e(9, 3, 'forced', 4),
    _e(8, 1, 'granted', 11, 'Priya Patel', '30418'),
    _e(7, 2, 'denied', 18, '', '55102'),
    _e(6, 1, 'unlocked', 26, 'john'),
    _e(5, 4, 'held', 41),
    _e(4, 1, 'granted', 52, 'Tom Evans', '30377'),
    _e(3, 2, 'granted', 63, 'Priya Patel', '30418'),
    _e(2, 1, 'granted', 75, 'Sam Okafor', '30102'),
  ];

  @override
  Future<List<Door>> doors() async => [
    for (final (id, name, cams) in [
      (1, 'Main entrance', [1]),
      (2, 'Staff door', [2]),
      (3, 'Loading bay', [5]),
      (4, 'Server room', [4]),
    ])
      Door(
        id: id,
        systemId: 1,
        externalId: '$id',
        name: name,
        cameras: cams,
        unlockSet: id != 4,
        last: events.firstWhere((e) => e.doorId == id),
      ),
  ];

  @override
  Future<List<DoorEvent>> doorEvents({
    int? doorId,
    List<String> kinds = const [],
    String person = '',
    DateTime? before,
    int limit = 200,
  }) async => [
    for (final e in events)
      if (doorId == null || e.doorId == doorId) e,
  ];

  @override
  Future<DoorEvent> unlockDoor(int id) async => events.first;
  @override
  Future<List<AccessSystem>> accessSystems() async => [
    AccessSystem(id: 1, name: 'Head office ACS', lastSeen: _now),
    AccessSystem(
      id: 3,
      name: 'Front gate',
      kind: '2n',
      address: 'https://192.168.1.50',
      username: 'vms',
      passwordSet: true,
      lastSeen: _now,
      status: AccessStatus(
        connected: true,
        since: _now,
        info: '2N IP Verso, firmware 2.50.0.76.2',
      ),
    ),
    AccessSystem(
      id: 4,
      name: 'Main building',
      kind: 'net2',
      address: 'https://192.168.1.20:8443',
      username: 'VMS operator',
      passwordSet: true,
      clientId: '00000000-0000-0000-0000-000000000000',
      status: const AccessStatus(
        error:
            'Net2 refused the sign-in (HTTP 400); check the operator\'s '
            'name and password and the API client ID',
      ),
    ),
  ];
  @override
  Future<AccessSystem> addAccessSystem(
    String name, {
    int silentMinutes = 0,
  }) async => AccessSystem(id: 2, name: name, token: 'acs_example');
  @override
  Future<AccessSystem> newAccessToken(int id) async =>
      AccessSystem(id: id, name: 'x');
  @override
  Future<void> deleteAccessSystem(int id) async {}

  @override
  Future<AccessSystem> addConnectedSystem({
    required String name,
    required String kind,
    required String address,
    required String username,
    required String password,
    String clientId = '',
  }) async => AccessSystem(id: 5, name: name, kind: kind);

  @override
  Future<AccessSystem> updateAccessSystem(
    int id, {
    String? name,
    String? address,
    String? username,
    String? password,
    String? clientId,
    bool? disabled,
    int? silentMinutes,
    bool trustNewCertificate = false,
  }) async => AccessSystem(id: id, name: name ?? 'x');

  @override
  Future<AccessTestResult> testAccessSystem({
    int? id,
    required String kind,
    required String address,
    required String username,
    required String password,
    String clientId = '',
  }) async => const AccessTestResult(
    info: '2N IP Verso, firmware 2.50.0.76.2',
    doors: [(id: 'switch1', name: 'Front gate', canOpen: true)],
  );
  @override
  Future<Door> updateDoor(
    int id, {
    String? name,
    List<int>? cameras,
    String? unlockUrl,
  }) async => (await doors()).first;
  @override
  Future<void> deleteDoor(int id) async {}
}

class _Exports implements ExportSource {
  @override
  Future<List<ExportRecord>> verifyExport(String sha256) async => [
    ExportRecord(
      cameraName: 'Gate',
      start: DateTime(2026, 12, 10, 9),
      end: DateTime(2026, 12, 10, 9, 1, 30),
      by: 'jsmith',
      at: DateTime(2026, 12, 10, 10, 12, 4),
      bytes: 48 * 1048576,
    ),
  ];
}

class _ShotFirstRun implements FirstRunSource {
  @override
  Future<SetupResult> runSetup({
    required String username,
    required String password,
    String code = '',
    String recordings = '',
  }) async => SetupResult(User(id: 1, username: username, role: 'admin'));

  @override
  Future<bool> waitUntilUp({
    Duration limit = const Duration(seconds: 90),
  }) async => true;

  @override
  Future<List<DiscoveredDevice>> discover() async => const [
    DiscoveredDevice(
      addresses: ['http://192.168.1.21/onvif/device_service'],
      name: 'P3268-LVE',
      hardware: 'AXIS',
    ),
    DiscoveredDevice(
      addresses: ['http://192.168.1.22/onvif/device_service'],
      name: '3.0C-H3A-BO1-IR',
      hardware: 'Avigilon',
    ),
    DiscoveredDevice(
      addresses: ['http://192.168.1.23/onvif/device_service'],
      name: 'QNV-8080R',
      hardware: 'Hanwha',
    ),
    DiscoveredDevice(
      addresses: ['http://192.168.1.24/onvif/device_service'],
      name: 'IPC-HDW3849H',
      hardware: 'Dahua',
    ),
  ];

  @override
  Future<List<DiscoveredDevice>> scanCameras(String range) async => const [];

  @override
  Future<Camera> addCamera({
    required String address,
    required String username,
    required String password,
    String name = '',
  }) async => Camera.fromJson({'id': 1, 'name': name});
}
