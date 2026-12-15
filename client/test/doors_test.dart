import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/fleet.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/doors.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;

class FakeDoors implements DoorSource {
  final now = DateTime.now();
  late var doorList = [
    Door(
      id: 1,
      systemId: 1,
      externalId: '12',
      name: 'Front door',
      cameras: const [1],
      unlockSet: true,
      canOpen: true,
      last: DoorEvent(
        id: 2,
        doorId: 1,
        kind: 'forced',
        at: now.subtract(const Duration(minutes: 2)),
      ),
    ),
    const Door(id: 2, systemId: 1, externalId: '13', name: 'Store room'),
  ];
  late final events = [
    DoorEvent(
      id: 2,
      doorId: 1,
      kind: 'forced',
      at: now.subtract(const Duration(minutes: 2)),
    ),
    DoorEvent(
      id: 1,
      doorId: 1,
      kind: 'granted',
      person: 'Jane Smith',
      credential: '4411',
      at: now.subtract(const Duration(minutes: 10)),
    ),
  ];
  final unlocked = <int>[];
  final updates = <Map<String, Object?>>[];
  final systems = <AccessSystem>[];

  @override
  Future<List<Door>> doors() async => doorList;

  @override
  Future<List<DoorEvent>> doorEvents({
    int? doorId,
    List<String> kinds = const [],
    String person = '',
    DateTime? before,
    int limit = 200,
  }) async => [
    for (final e in events)
      if ((doorId == null || e.doorId == doorId) &&
          (kinds.isEmpty || kinds.contains(e.kind)) &&
          e.person.toLowerCase().contains(person.toLowerCase()))
        e,
  ];

  @override
  Future<DoorEvent> unlockDoor(int id) async {
    unlocked.add(id);
    return DoorEvent(id: 9, doorId: id, kind: 'unlocked', at: now);
  }

  @override
  Future<List<AccessSystem>> accessSystems() async => List.of(systems);

  @override
  Future<AccessSystem> addAccessSystem(String name) async {
    final s = AccessSystem(
      id: systems.length + 1,
      name: name,
      token: 'acs_secret',
    );
    systems.add(AccessSystem(id: s.id, name: name));
    return s;
  }

  @override
  Future<AccessSystem> newAccessToken(int id) async =>
      AccessSystem(id: id, name: 'x', token: 'acs_new');

  @override
  Future<void> deleteAccessSystem(int id) async =>
      systems.removeWhere((s) => s.id == id);

  final tested = <Map<String, Object?>>[];

  @override
  Future<AccessSystem> addConnectedSystem({
    required String name,
    required String kind,
    required String address,
    required String username,
    required String password,
    String clientId = '',
  }) async {
    final s = AccessSystem(
      id: systems.length + 1,
      name: name,
      kind: kind,
      address: 'https://$address',
      username: username,
      passwordSet: true,
      clientId: clientId,
      status: const AccessStatus(
        connected: true,
        info: '2N IP Verso, firmware 2.50',
      ),
    );
    systems.add(s);
    return s;
  }

  @override
  Future<AccessSystem> updateAccessSystem(
    int id, {
    String? name,
    String? address,
    String? username,
    String? password,
    String? clientId,
    bool? disabled,
    bool trustNewCertificate = false,
  }) async {
    updates.add({
      'system': id,
      'disabled': disabled,
      'password': password,
      'address': ?address,
    });
    return systems.firstWhere((s) => s.id == id);
  }

  @override
  Future<AccessTestResult> testAccessSystem({
    int? id,
    required String kind,
    required String address,
    required String username,
    required String password,
    String clientId = '',
  }) async {
    tested.add({'kind': kind, 'address': address, 'client_id': clientId});
    if (password != 'pw') throw Exception('the system refused the password');
    return const AccessTestResult(
      info: '2N IP Verso, firmware 2.50',
      doors: [(id: 'switch1', name: 'Front gate', canOpen: true)],
    );
  }

  @override
  Future<Door> updateDoor(
    int id, {
    String? name,
    List<int>? cameras,
    String? unlockUrl,
  }) async {
    updates.add({'name': name, 'cameras': cameras, 'unlock': unlockUrl});
    return doorList.firstWhere((d) => d.id == id);
  }

  @override
  Future<void> deleteDoor(int id) async =>
      doorList = doorList.where((d) => d.id != id).toList();
}

Future<(Board, FakeDoors)> pumpDoors(
  WidgetTester tester, {
  String role = 'admin',
  void Function(DateTime? at)? played,
  List<Camera> moreCameras = const [],
}) async {
  tester.view.physicalSize = const Size(1280, 800);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  final source = FakeSource();
  source.cams = [...source.cams, ...moreCameras];
  final board = Board(source);
  await board.refresh();
  final doors = FakeDoors();
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: Scaffold(
        body: DoorsPage(
          board: board,
          user: User(id: 1, username: 'sam', role: role),
          source: doors,
          wide: true,
          actions: VmsActions(
            recordings: (context, camera, stream, {at}) => played?.call(at),
          ),
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return (board, doors);
}

void main() {
  testWidgets('doors list their last event, and events play video', (
    tester,
  ) async {
    DateTime? playedAt;
    final (_, doors) = await pumpDoors(tester, played: (at) => playedAt = at);
    expect(find.text('Front door'), findsOneWidget);
    expect(find.textContaining('Door forced open'), findsWidgets);
    expect(find.text('No events yet'), findsOneWidget);

    // All events, with person and card; search by person.
    expect(find.textContaining('Jane Smith · card 4411'), findsOneWidget);
    await tester.enterText(
      find.widgetWithText(TextField, 'Person or card'),
      'nobody',
    );
    await tester.testTextInput.receiveAction(TextInputAction.search);
    await tester.pumpAndSettle();
    expect(find.text('No door events'), findsOneWidget);
    await tester.enterText(
      find.widgetWithText(TextField, 'Person or card'),
      '',
    );
    await tester.tap(find.text('Alarms only'));
    await tester.pumpAndSettle();
    expect(find.textContaining('Jane Smith'), findsNothing);

    await tester.tap(find.text('Play Front').first);
    expect(
      playedAt,
      doors.events.first.at.subtract(const Duration(seconds: 5)),
    );
  });

  testWidgets('operators unlock a door after confirming', (tester) async {
    final (_, doors) = await pumpDoors(tester, role: 'operator');
    expect(find.text('Unlock'), findsOneWidget);
    expect(find.byTooltip('Door settings'), findsNothing);
    await tester.tap(find.text('Unlock'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilledButton, 'Unlock'));
    await tester.pumpAndSettle();
    expect(doors.unlocked, [1]);
    expect(find.text('Front door unlocked.'), findsOneWidget);
  });

  testWidgets('viewers can not unlock', (tester) async {
    await pumpDoors(tester, role: 'viewer');
    expect(find.text('Unlock'), findsNothing);
  });

  testWidgets('admins link cameras and add a system with a token', (
    tester,
  ) async {
    final (_, doors) = await pumpDoors(tester);
    await tester.tap(find.byTooltip('Door settings').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Edit door'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(CheckboxListTile, 'Yard'));
    await tester.enterText(
      find.widgetWithText(TextField, 'Unlock address'),
      'https://acs.local/open/13',
    );
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();
    expect(doors.updates.single, {
      'name': 'Store room',
      'cameras': [2],
      'unlock': 'https://acs.local/open/13',
    });

    await tester.tap(find.text('Access control systems'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(TextField, 'New system name'),
      'Main ACS',
    );
    await tester.tap(find.widgetWithText(OutlinedButton, 'Add'));
    await tester.pumpAndSettle();
    expect(find.text('acs_secret'), findsOneWidget);
    expect(find.text('Has not sent anything yet'), findsOneWidget);
  });

  testWidgets('a door offers only the home server\'s cameras', (tester) async {
    // In a fleet the board also has the second server's cameras, whose
    // ids the home server would refuse ("camera … does not exist").
    await pumpDoors(
      tester,
      moreCameras: const [
        Camera(
          id: siteStride + 1,
          name: 'Depot gate',
          manufacturer: 'Axis',
          model: 'M',
          streams: [],
        ),
      ],
    );
    await tester.tap(find.byTooltip('Door settings').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Edit door'));
    await tester.pumpAndSettle();
    expect(find.widgetWithText(CheckboxListTile, 'Yard'), findsOneWidget);
    expect(find.text('Depot gate'), findsNothing);
  });

  testWidgets('admins connect a 2N with an integration user', (tester) async {
    final (_, doors) = await pumpDoors(tester);
    await tester.tap(find.text('Access control systems'));
    await tester.pumpAndSettle();
    await tester.tap(find.textContaining('Connect a 2N'));
    await tester.pumpAndSettle();
    expect(find.textContaining('Services > HTTP API'), findsOneWidget);
    expect(find.widgetWithText(TextField, 'API client ID'), findsNothing);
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
    await tester.enterText(find.widgetWithText(TextField, 'Password'), 'bad');
    await tester.tap(find.widgetWithText(OutlinedButton, 'Test'));
    await tester.pumpAndSettle();
    expect(find.textContaining('refused the password'), findsOneWidget);
    await tester.enterText(find.widgetWithText(TextField, 'Password'), 'pw');
    await tester.tap(find.widgetWithText(OutlinedButton, 'Test'));
    await tester.pumpAndSettle();
    expect(find.text('2N IP Verso, firmware 2.50'), findsOneWidget);
    expect(doors.tested.last['address'], '192.168.1.50');
    await tester.tap(find.widgetWithText(FilledButton, 'Connect'));
    await tester.pumpAndSettle();
    expect(doors.systems.single.kind, '2n');
    expect(
      find.textContaining('Connected: 2N IP Verso, firmware 2.50'),
      findsOneWidget,
    );

    // Net2 asks for the API client ID too.
    await tester.tap(find.textContaining('Connect a 2N'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Paxton Net2'));
    await tester.pumpAndSettle();
    expect(find.widgetWithText(TextField, 'API client ID'), findsOneWidget);
    expect(find.widgetWithText(TextField, 'Net2 operator'), findsOneWidget);
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();

    // A connected system is turned off from its menu.
    await tester.tap(find.byTooltip('System settings'));
    await tester.pumpAndSettle();
    expect(find.text('New token'), findsNothing);
    await tester.tap(find.text('Turn off'));
    await tester.pumpAndSettle();
    expect(doors.updates.last, {
      'system': 1,
      'disabled': true,
      'password': null,
    });
  });

  testWidgets('a new address needs the password again', (tester) async {
    final (_, doors) = await pumpDoors(tester);
    doors.systems.add(
      AccessSystem(
        id: 1,
        name: 'Front gate',
        kind: '2n',
        address: 'https://192.168.1.50',
        username: 'vms',
        passwordSet: true,
        status: AccessStatus(
          connected: true,
          info: '2N IP Verso',
          lastEventAt: DateTime.now().subtract(const Duration(minutes: 3)),
        ),
      ),
    );
    await tester.tap(find.text('Access control systems'));
    await tester.pumpAndSettle();
    expect(
      find.textContaining('Connected: 2N IP Verso. Last door event 3 min ago'),
      findsOneWidget,
    );
    await tester.tap(find.byTooltip('System settings'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Change connection'));
    await tester.pumpAndSettle();
    expect(find.text('Leave blank to keep the saved password'), findsOneWidget);

    // The same address written another way keeps the saved password.
    await tester.enterText(
      find.byKey(const ValueKey('system-address')),
      '192.168.1.50/',
    );
    await tester.pump();
    expect(find.text('Leave blank to keep the saved password'), findsOneWidget);

    await tester.enterText(
      find.byKey(const ValueKey('system-address')),
      '192.168.1.60',
    );
    await tester.pump();
    expect(find.text('Needed again for the new address'), findsOneWidget);
    await tester.tap(find.widgetWithText(OutlinedButton, 'Test'));
    await tester.pumpAndSettle();
    const why =
        'The address has changed, so enter the integration user’s password '
        'again.';
    expect(find.text(why), findsOneWidget);
    expect(doors.tested, isEmpty);
    await tester.tap(find.widgetWithText(FilledButton, 'Save'));
    await tester.pumpAndSettle();
    expect(doors.updates, isEmpty);

    await tester.enterText(find.byKey(const ValueKey('system-password')), 'pw');
    await tester.tap(find.widgetWithText(FilledButton, 'Save'));
    await tester.pumpAndSettle();
    expect(doors.updates.single['address'], '192.168.1.60');
    expect(doors.updates.single['password'], 'pw');
    expect(find.text(why), findsNothing);
  });

  test('a system\'s status says when its last door event came', () {
    final st = AccessStatus.fromJson({
      'connected': true,
      'since': '2026-12-15T08:00:00Z',
      'last_event_at': '2026-12-15T09:30:00Z',
    });
    expect(st.lastEventAt, DateTime.utc(2026, 12, 15, 9, 30).toLocal());
    expect(AccessStatus.fromJson({'connected': true}).lastEventAt, isNull);
  });

  test('addresses compare as the server keeps them', () {
    expect(accessAddressKey(' 10.0.0.5 '), 'https://10.0.0.5');
    expect(accessAddressKey('HTTP://10.0.0.5:8080/'), 'http://10.0.0.5:8080');
    expect(
      accessAddressKey('https://acm.example:443'),
      isNot(accessAddressKey('https://acm.example')),
    );
  });

  testWidgets('a door event from the server reloads the page', (tester) async {
    final (board, doors) = await pumpDoors(tester);
    doors.doorList = [
      ...doors.doorList,
      const Door(id: 3, systemId: 1, externalId: '14', name: 'Gate'),
    ];
    board.apply(VmsEvent(id: 'x', type: 'door.event', at: DateTime.now()));
    await tester.pumpAndSettle();
    expect(find.text('Gate'), findsOneWidget);
  });

  test('door alarm kinds have labels', () {
    for (final k in ['door_forced', 'door_held', 'access_denied']) {
      expect(alarmKinds, contains(k));
      expect(alarmKindLabel(k), isNot(k));
    }
  });
}
