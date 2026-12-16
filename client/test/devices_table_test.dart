import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/devices.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/add_camera.dart';
import 'package:amax_vms/screens/setup.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'setup_test.dart' show FakeSetup;

/// A server from 0.22: it lists its devices, marks found cameras added,
/// and removes cameras.
class ListingSetup extends FakeSetup implements DeviceListSource {
  ListingSetup(this.rows, {this.older = false});

  List<DeviceRow> rows;
  final bool older;
  int lists = 0, reads = 0;
  final removed = <String>[];

  @override
  Future<DeviceList> devices() async {
    lists++;
    if (older) throw const NotOnServer(404, '404 page not found');
    return DeviceList(devices: rows);
  }

  @override
  Future<DeviceDetails> deviceDetails(int cameraId) {
    reads++;
    return super.deviceDetails(cameraId);
  }

  @override
  Future<List<DiscoveredDevice>> discover() async => const [
    DiscoveredDevice(
      addresses: ['http://10.0.0.5/onvif/device_service'],
      name: 'Front door',
      added: true,
      cameraId: 1,
    ),
    DiscoveredDevice(
      addresses: ['http://10.0.0.99/onvif/device_service'],
      name: 'New dome',
      hardware: 'D100',
      added: false,
    ),
  ];

  @override
  Future<Camera> initialiseCamera({
    required String address,
    required String username,
    required String password,
    String name = '',
  }) => throw UnimplementedError();

  @override
  Future<void> removeCamera(
    int id, {
    String password = '',
    String code = '',
  }) async {
    if (password != 'my password') {
      throw const PasswordRequired(403, 'your password or code is wrong');
    }
    removed.add('$id');
    rows = [
      for (final r in rows)
        if (r.cameraId != id) r,
    ];
  }
}

/// Adds the camera the form says.
class FakeCameraAdmin implements CameraAdmin {
  final added = <String>[];

  @override
  Future<List<DiscoveredDevice>> discover() async => const [];

  @override
  Future<Camera> addCamera({
    required String address,
    required String username,
    required String password,
    String name = '',
  }) async {
    added.add('$address $username $name');
    return Camera(
      id: 9,
      name: name,
      manufacturer: '',
      model: '',
      streams: const [],
    );
  }
}

final rows = [
  DeviceRow(
    cameraId: 1,
    name: 'Front door',
    address: '10.0.0.5',
    manufacturer: 'Avigilon',
    model: 'H5A',
    mac: '00:18:85:00:00:05',
    secure: true,
    status: DeviceStatus.connected,
    replacedAt: DateTime(2026, 12, 3, 10),
  ),
  const DeviceRow(
    cameraId: 2,
    name: 'Yard',
    address: '10.0.0.10',
    manufacturer: 'Axis',
    model: 'P3268',
    mac: '00:18:85:00:00:01',
    status: DeviceStatus.notPresent,
  ),
  const DeviceRow(
    cameraId: 3,
    name: 'Car park',
    address: '10.0.0.9',
    manufacturer: 'Hanwha',
    model: 'QNV',
    status: DeviceStatus.notChecked,
  ),
];

Future<void> pumpDevices(
  WidgetTester tester,
  Widget tab, {
  Size size = const Size(1400, 900),
  double text = 1,
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      builder: (context, child) => MediaQuery(
        data: MediaQuery.of(context)
            .copyWith(textScaler: TextScaler.linear(text)),
        child: child!,
      ),
      home: Scaffold(body: tab),
    ),
  );
  await tester.pumpAndSettle();
}

/// The names in the table, top to bottom.
List<String> namesInOrder(WidgetTester tester) {
  final found = [
    for (final n in ['Front door', 'Yard', 'Car park'])
      (n, tester.getTopLeft(find.text(n).first).dy),
  ]..sort((a, b) => a.$2.compareTo(b.$2));
  return [for (final f in found) f.$1];
}

void main() {
  test('a device row reads the server\'s answer', () {
    final r = DeviceRow.fromJson({
      'camera_id': 4,
      'kind': 'camera',
      'name': 'Gate',
      'address': '10.0.0.4',
      'manufacturer': 'Axis',
      'model': 'P1',
      'mac': '00:18:85:00:00:04',
      'secure': true,
      'https_port': 443,
      'status': 'not_present',
      'checked_at': '2026-12-03T10:00:00Z',
      'replaced_at': null,
      'check_error': 'the camera did not answer',
    });
    expect(r.cameraId, 4);
    expect(r.makeModel, 'Axis P1');
    expect(r.secure, isTrue);
    expect(r.httpsPort, 443);
    expect(r.status, DeviceStatus.notPresent);
    expect(
      r.checkedAt!.isAtSameMomentAs(DateTime.utc(2026, 12, 3, 10)),
      isTrue,
    );
    expect(r.replacedAt, isNull);
    expect(r.checkError, 'the camera did not answer');
    expect(DeviceStatus.of('something new'), DeviceStatus.notChecked);
    final list = DeviceList.fromJson({
      'devices': [
        {'camera_id': 1, 'name': 'A'},
      ],
      'check_minutes': 30,
    });
    expect(list.devices.single.name, 'A');
    expect(list.checkMinutes, 30);

    final found = DiscoveredDevice.fromJson({
      'xaddrs': ['http://10.0.0.4/onvif/device_service'],
      'added': true,
      'camera_id': 4,
    });
    expect(found.added, isTrue);
    expect(found.cameraId, 4);
    // Older servers don't say.
    expect(DiscoveredDevice.fromJson({'xaddrs': []}).added, isNull);
    expect(replacedText(DateTime(2026, 12, 3)), 'Replaced on 3 Dec 2026');
  });

  test('the table sorts by each column, names breaking ties', () {
    List<String> names(DeviceColumn c, {bool up = true}) => [
      for (final r in sortDevices(rows, c, ascending: up)) r.name,
    ];
    expect(names(DeviceColumn.name), ['Car park', 'Front door', 'Yard']);
    expect(names(DeviceColumn.name, up: false), [
      'Yard',
      'Front door',
      'Car park',
    ]);
    // Addresses sort by number: .5, .9, .10.
    expect(names(DeviceColumn.address), ['Front door', 'Car park', 'Yard']);
    expect(names(DeviceColumn.mac), ['Car park', 'Yard', 'Front door']);
    expect(names(DeviceColumn.status), ['Front door', 'Yard', 'Car park']);
    expect(names(DeviceColumn.security), ['Front door', 'Car park', 'Yard']);
    expect(names(DeviceColumn.model), ['Front door', 'Yard', 'Car park']);
  });

  testWidgets('the table lists devices without asking the cameras, and sorts', (
    tester,
  ) async {
    final s = ListingSetup(rows);
    await pumpDevices(tester, DevicesTab(setup: s));
    expect(s.lists, 1);
    expect(s.reads, 0, reason: 'opening the table asks no camera');
    for (final c in DeviceColumn.values) {
      expect(find.text(c.label), findsOneWidget);
    }
    // Status and security each as an icon and a word.
    expect(find.text('Connected'), findsOneWidget);
    expect(find.text('Not present'), findsOneWidget);
    expect(find.text('Not checked'), findsOneWidget);
    expect(find.text('Encrypted (HTTPS)'), findsOneWidget);
    expect(find.text('Not encrypted (HTTP)'), findsNWidgets(2));
    expect(find.byIcon(Icons.lock), findsOneWidget);
    expect(find.byIcon(Icons.lock_open), findsNWidgets(2));
    expect(find.text('Replaced on 3 Dec 2026'), findsOneWidget);
    expect(find.text('00:18:85:00:00:05'), findsOneWidget);

    expect(namesInOrder(tester), ['Car park', 'Front door', 'Yard']);
    await tester.tap(find.byKey(const ValueKey('device-sort-name')));
    await tester.pumpAndSettle();
    expect(namesInOrder(tester), ['Yard', 'Front door', 'Car park']);
    await tester.tap(find.byKey(const ValueKey('device-sort-address')));
    await tester.pumpAndSettle();
    expect(namesInOrder(tester), ['Front door', 'Car park', 'Yard']);
    expect(find.bySemanticsLabel('Address, sorted A to Z'), findsOneWidget);
    expect(find.bySemanticsLabel('Sort by Name'), findsOneWidget);

    // A row opens its panel, with the date it was replaced.
    await tester.tap(find.byKey(const ValueKey('device-1')));
    await tester.pumpAndSettle();
    expect(find.text('Replaced on 3 Dec 2026'), findsNWidgets(2));
    expect(find.text('Remove from Amax…'), findsOneWidget);
    expect(s.reads, 0);
  });

  testWidgets('a found camera is added from the list, filled in', (
    tester,
  ) async {
    final s = ListingSetup(rows);
    final admin = FakeCameraAdmin();
    var changed = 0;
    await pumpDevices(
      tester,
      DevicesTab(setup: s, admin: admin, onChanged: () => changed++),
    );
    await tester.tap(find.text('Find cameras'));
    await tester.pumpAndSettle();
    // The camera the server has already is not offered.
    expect(find.text('FOUND ON THE NETWORK, NOT ADDED (1)'), findsOneWidget);
    expect(find.text('New dome'), findsOneWidget);
    await tester.tap(find.text('Add…'));
    await tester.pumpAndSettle();
    expect(find.text('Add a camera'), findsOneWidget);
    expect(find.text('http://10.0.0.99/onvif/device_service'), findsOneWidget);
    await tester.enterText(find.byKey(const Key('cam-username')), 'onvif');
    await tester.enterText(find.byKey(const Key('cam-password')), 'right');
    await tester.tap(find.text('Add camera'));
    await tester.pumpAndSettle();
    expect(admin.added, [
      'http://10.0.0.99/onvif/device_service onvif New dome',
    ]);
    expect(find.text('Added New dome.'), findsOneWidget);
    expect(changed, 1);
    expect(s.lists, 2, reason: 'the table is read again');
    expect(find.text('FOUND ON THE NETWORK, NOT ADDED (0)'), findsOneWidget);
  });

  testWidgets('remove from Amax asks, then wants the password again', (
    tester,
  ) async {
    final s = ListingSetup(rows);
    var changed = 0;
    await pumpDevices(tester, DevicesTab(setup: s, onChanged: () => changed++));
    await tester.tap(find.byKey(const ValueKey('device-1')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Remove from Amax…'));
    await tester.pumpAndSettle();
    expect(find.text('Remove Front door?'), findsOneWidget);
    expect(
      find.text(
        'Its recordings stay until they expire. You can add it again later.',
      ),
      findsOneWidget,
    );
    await tester.tap(find.byKey(const ValueKey('device-remove-yes')));
    await tester.pumpAndSettle();
    expect(
      find.text('Enter your password to remove Front door.'),
      findsOneWidget,
    );
    await tester.enterText(
      find.byKey(const ValueKey('identity-password')),
      'wrong',
    );
    await tester.tap(find.text('Remove'));
    await tester.pumpAndSettle();
    expect(s.removed, isEmpty);
    expect(find.text('Your password or code is wrong.'), findsOneWidget);
    await tester.enterText(
      find.byKey(const ValueKey('identity-password')),
      'my password',
    );
    await tester.tap(find.text('Remove'));
    await tester.pumpAndSettle();
    expect(s.removed, ['1']);
    expect(find.text('Removed Front door.'), findsOneWidget);
    expect(find.byKey(const ValueKey('device-1')), findsNothing);
    expect(changed, 1);
  });

  testWidgets('several servers: all by default, a heading each, or one', (
    tester,
  ) async {
    final home = ListingSetup(rows);
    final north = ListingSetup([
      const DeviceRow(cameraId: 1, name: 'Dock', address: '10.1.0.5'),
    ]);
    await pumpDevices(
      tester,
      DevicesTab(
        setup: home,
        serverName: 'Head office',
        others: [DeviceServer(name: 'North depot', setup: north)],
      ),
    );
    expect(find.text('All servers'), findsOneWidget);
    expect(find.text('Head office'), findsOneWidget);
    expect(find.text('North depot'), findsOneWidget);
    expect(find.text('Dock'), findsOneWidget);
    expect(find.text('Yard'), findsOneWidget);
    // Each server's camera 1 is its own row.
    expect(find.byKey(const ValueKey('device-1')), findsOneWidget);
    expect(find.byKey(const ValueKey('device-1-1')), findsOneWidget);

    await tester.tap(find.byKey(const ValueKey('device-server')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('North depot').last);
    await tester.pumpAndSettle();
    expect(find.text('Dock'), findsOneWidget);
    expect(find.text('Yard'), findsNothing);
  });

  testWidgets('an older server: the app reads each camera, and says so', (
    tester,
  ) async {
    final s = ListingSetup(rows, older: true);
    const cam = Camera(
      id: 1,
      name: 'Gate',
      manufacturer: 'Amax',
      model: 'B200',
      streams: [],
      deviceUrl: 'http://192.168.1.20/onvif/device_service',
    );
    await pumpDevices(
      tester,
      DevicesTab(setup: s, cameras: const [cam], online: (_) => false),
    );
    expect(s.reads, 1);
    expect(find.textContaining('older than 0.22'), findsOneWidget);
    expect(find.text('AA:BB:CC:00:11:22'), findsOneWidget);
    expect(find.text('Not present'), findsOneWidget);
  });

  testWidgets('the table reads at 200% text on a phone and a desktop', (
    tester,
  ) async {
    for (final size in const [Size(1400, 900), Size(400, 800)]) {
      await pumpDevices(
        tester,
        DevicesTab(setup: ListingSetup(rows)),
        size: size,
        text: 2,
      );
      expect(tester.takeException(), isNull);
      expect(find.text('Front door'), findsWidgets);
    }
  });

  testWidgets('add a camera: added ones are hidden; a new one gets its user', (
    tester,
  ) async {
    final admin = InitAdmin();
    tester.view.physicalSize = const Size(800, 2000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(MaterialApp(home: AddCameraPage(admin: admin)));
    await tester.pumpAndSettle();
    expect(find.textContaining('Old cam'), findsNothing);
    expect(find.text('New cam'), findsOneWidget);
    expect(
      find.textContaining('1 camera that answered is added'),
      findsOneWidget,
    );

    await tester.tap(find.text('New cam'));
    await tester.pump();
    await tester.tap(find.byKey(const Key('cam-first-user')));
    await tester.pumpAndSettle();
    expect(find.text('New user name'), findsOneWidget);
    await tester.enterText(find.byKey(const Key('cam-username')), 'amax');
    await tester.enterText(
      find.byKey(const Key('cam-password')),
      'First-pass1',
    );
    await tester.enterText(
      find.byKey(const Key('cam-password-again')),
      'Other-pass1',
    );
    await tester.ensureVisible(find.text('Set up and add camera'));
    await tester.tap(find.text('Set up and add camera'));
    await tester.pumpAndSettle();
    expect(find.text('The two passwords are not the same.'), findsOneWidget);
    expect(admin.initialised, isEmpty);

    await tester.enterText(
      find.byKey(const Key('cam-password-again')),
      'First-pass1',
    );
    await tester.ensureVisible(find.text('Set up and add camera'));
    await tester.tap(find.text('Set up and add camera'));
    await tester.pumpAndSettle();
    expect(admin.initialised, [
      'http://10.0.0.21/onvif/device_service amax First-pass1',
    ]);
  });

  testWidgets('a camera that refuses the new user says what to change', (
    tester,
  ) async {
    const why =
        'the camera refused the password: it wants a stronger one. Mix '
        'capital and small letters, digits and symbols';
    final admin = InitAdmin(refusal: why);
    tester.view.physicalSize = const Size(800, 2000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(MaterialApp(home: AddCameraPage(admin: admin)));
    await tester.pumpAndSettle();
    await tester.tap(find.text('New cam'));
    await tester.pump();
    await tester.tap(find.byKey(const Key('cam-first-user')));
    await tester.pumpAndSettle();
    await tester.enterText(find.byKey(const Key('cam-username')), 'amax');
    for (final k in ['cam-password', 'cam-password-again']) {
      await tester.enterText(find.byKey(Key(k)), 'password');
    }
    await tester.ensureVisible(find.text('Set up and add camera'));
    await tester.tap(find.text('Set up and add camera'));
    await tester.pumpAndSettle();
    expect(find.text(why), findsOneWidget);
    expect(find.byType(AddCameraPage), findsOneWidget);
    expect(find.text('Set up and add camera'), findsOneWidget);
  });
}

class InitAdmin extends FakeCameraAdmin implements CameraInitialiser {
  InitAdmin({this.refusal});

  final initialised = <String>[];

  /// What the camera says when it refuses the new user, if it does.
  final String? refusal;

  @override
  Future<List<DiscoveredDevice>> discover() async => const [
    DiscoveredDevice(
      addresses: ['http://10.0.0.20/onvif/device_service'],
      name: 'Old cam',
      added: true,
    ),
    DiscoveredDevice(
      addresses: ['http://10.0.0.21/onvif/device_service'],
      name: 'New cam',
      added: false,
    ),
  ];

  @override
  Future<Camera> initialiseCamera({
    required String address,
    required String username,
    required String password,
    String name = '',
  }) async {
    if (refusal != null) throw ApiException(422, refusal!);
    initialised.add('$address $username $password');
    return Camera(
      id: 7,
      name: name,
      manufacturer: '',
      model: '',
      streams: const [],
    );
  }
}
