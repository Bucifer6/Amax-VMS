import 'dart:typed_data';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/cameras.dart';
import 'package:amax_vms/screens/rules.dart';
import 'package:amax_vms/screens/settings.dart';
import 'package:amax_vms/screens/setup.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'settings_test.dart' show FakeAdmin;

class FakeSetup implements SetupSource {
  final calls = <String>[];
  var groups = <EmailGroup>[
    const EmailGroup(name: 'Monitoring', to: ['ops@example.com']),
  ];

  @override
  Future<List<DiscoveredDevice>> discover() async => const [
    DiscoveredDevice(
      addresses: ['http://192.168.1.20/onvif/device_service'],
      name: 'Gate',
    ),
    DiscoveredDevice(
      addresses: ['http://192.168.1.99/onvif/device_service'],
      name: 'New dome',
      hardware: 'D100',
    ),
  ];

  @override
  Future<DeviceDetails> deviceDetails(int cameraId) async => DeviceDetails(
    cameraId: cameraId,
    address: 'http://192.168.1.20/onvif/device_service',
    network: const [
      NetworkPort(
        name: 'eth0',
        mac: 'AA:BB:CC:00:11:22',
        ipv4: '192.168.1.20',
        dhcp: false,
      ),
    ],
  );

  @override
  Future<void> rebootCamera(int cameraId) async =>
      calls.add('reboot $cameraId');

  @override
  Future<void> setCameraPassword(int cameraId, String password) async =>
      calls.add('password $cameraId $password');

  @override
  Future<Camera> replaceCamera(
    int cameraId, {
    required String address,
    required String username,
    required String password,
  }) async {
    calls.add('replace $cameraId $address');
    return Camera(
      id: cameraId,
      name: 'Gate',
      manufacturer: '',
      model: '',
      streams: const [],
      deviceUrl: 'http://$address/onvif/device_service',
      username: username,
    );
  }

  var templates = <RecordingTemplate>[];

  @override
  Future<List<RecordingTemplate>> recordingTemplates() async => templates;

  @override
  Future<List<int>> applyRecordingDefaults([
    List<int> cameras = const [],
  ]) async {
    calls.add('defaults ${cameras.join(',')}');
    return cameras.isEmpty ? [1, 2] : cameras;
  }

  @override
  Future<List<RecordingTemplate>> setRecordingTemplates(
    List<RecordingTemplate> t,
  ) async => templates = t;

  @override
  Future<List<EmailGroup>> emailGroups() async => groups;

  @override
  Future<List<EmailGroup>> setEmailGroups(List<EmailGroup> g) async {
    calls.add(
      'groups ${g.map((x) => '${x.name}=${x.to.join('+')}').join(';')}',
    );
    return groups = g;
  }

  /// Whether a backup needs the password again, as after a sign-in more
  /// than ten minutes old.
  bool stepUp = false;

  @override
  Future<Uint8List> backup(
    String passphrase, {
    String password = '',
    String code = '',
  }) async {
    calls.add('backup ${password.isEmpty ? '-' : password}');
    if (stepUp && password != 'right') {
      throw PasswordRequired(
        403,
        password.isEmpty
            ? 'enter your password to make a backup'
            : 'your password or code is wrong',
      );
    }
    return Uint8List(4);
  }

  @override
  Future<({BackupManifest manifest, bool restarting})> restore(
    List<int> file,
    String passphrase, {
    bool restart = false,
  }) async =>
      (manifest: BackupManifest(created: DateTime(2026)), restarting: restart);
}

const gate = Camera(
  id: 1,
  name: 'Gate',
  manufacturer: 'Amax',
  model: 'B200',
  streams: [],
  deviceUrl: 'http://192.168.1.20/onvif/device_service',
  username: 'admin',
  firmware: '1.2.3',
);

void main() {
  testWidgets('the setup page opens the tab a tile names', (tester) async {
    tester.view.physicalSize = const Size(1200, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final s = FakeSetup();
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: SettingsPage(
          source: FakeAdmin(),
          me: const User(id: 1, username: 'john', role: 'admin'),
          cameras: const [gate],
          setup: s,
          online: (_) => true,
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('setup-Devices')), findsOneWidget);
    expect(find.byKey(const ValueKey('setup-Email groups')), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('setup-Devices')));
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('device-1')), findsOneWidget);
    expect(find.textContaining('AA:BB:CC:00:11:22'), findsWidgets);
  });

  testWidgets('devices: find cameras, restart one and change its password', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1200, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final s = FakeSetup();
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: Scaffold(
          body: DevicesTab(
            setup: s,
            cameras: const [gate],
            online: (_) => true,
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.byIcon(Icons.check_circle), findsWidgets);

    // Only the camera not added yet is listed as found.
    await tester.tap(find.text('Find cameras'));
    await tester.pumpAndSettle();
    expect(find.textContaining('New dome'), findsOneWidget);
    expect(find.textContaining('192.168.1.99'), findsWidgets);

    await tester.tap(find.byKey(const ValueKey('device-1')));
    await tester.pumpAndSettle();
    expect(find.text('1.2.3'), findsOneWidget);

    await tester.tap(find.byKey(const ValueKey('device-reboot')));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilledButton, 'Restart'));
    await tester.pumpAndSettle();
    expect(s.calls, ['reboot 1']);

    await tester.tap(find.byKey(const ValueKey('device-password')));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(TextField, 'New password'),
      'Str0ngPass!',
    );
    await tester.enterText(
      find.widgetWithText(TextField, 'Again'),
      'Str0ngPass!',
    );
    await tester.tap(find.widgetWithText(FilledButton, 'Change'));
    await tester.pumpAndSettle();
    expect(s.calls.last, 'password 1 Str0ngPass!');
  });

  testWidgets('email groups are added and saved', (tester) async {
    final s = FakeSetup();
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: Scaffold(body: EmailGroupsTab(setup: s)),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Monitoring'), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('add-email-group')));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.byKey(const ValueKey('group-name')),
      'Managers',
    );
    await tester.enterText(
      find.byKey(const ValueKey('group-to')),
      'a@example.com, b@example.com',
    );
    await tester.tap(find.text('Done'));
    await tester.pumpAndSettle();
    expect(s.calls.last, contains('Managers=a@example.com+b@example.com'));
    expect(find.text('Managers'), findsOneWidget);
  });

  test('a rule reads as a plain sentence', () {
    const r = Rule(
      name: 'Gate at night',
      event: 'camera.offline',
      cameras: [1],
      actions: [
        RuleAction(type: 'email', groups: ['Monitoring']),
        RuleAction(type: 'sound'),
        RuleAction(type: 'reboot', cameraId: 1),
      ],
    );
    final s = ruleSentence(r, const [gate]);
    expect(s, startsWith('When '));
    expect(s, contains('Gate'));
    expect(
      s,
      endsWith(
        'email Monitoring, then play an alert sound in the app, '
        'then restart Gate.',
      ),
    );
  });

  testWidgets('camera settings can be applied to other cameras', (
    tester,
  ) async {
    CameraEdit? result;
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () async => result = await showDialog<CameraEdit>(
              context: context,
              builder: (_) => const EditCameraDialog(
                name: 'Gate',
                group: '',
                groups: [],
                others: [
                  Camera(
                    id: 2,
                    name: 'Yard',
                    manufacturer: '',
                    model: '',
                    streams: [],
                  ),
                  Camera(
                    id: 3,
                    name: 'Car park',
                    manufacturer: '',
                    model: '',
                    streams: [],
                  ),
                ],
              ),
            ),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('apply-to-others')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('apply-3')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Choose 1'));
    await tester.pumpAndSettle();
    expect(find.text('Also apply to 1 camera'), findsOneWidget);
    await tester.tap(find.text('Save camera'));
    await tester.pumpAndSettle();
    expect(result?.copyTo, [3]);
  });
}
