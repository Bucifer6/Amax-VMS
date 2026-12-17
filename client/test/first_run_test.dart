import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/finder.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/connect.dart';
import 'package:amax_vms/state/saved.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

const fp = 'aa11aa11aa11aa11aa11aa11aa11aa11aa11aa11aa11aa11aa11aa11aa11aa11';

/// A new server: needs setup, has two cameras on its network and one more
/// at 10.0.5.9.
class NewServer extends ApiClient {
  NewServer(
    super.base, {
    super.pinnedFingerprint,
    this.thisComputer = true,
    this.slow = false,
  });

  final bool thisComputer;

  /// The restarted server is back only after the first wait times out.
  final bool slow;
  int _waits = 0;
  bool get up => !slow || _waits >= 2;
  final setups = <Map<String, String>>[];
  final added = <String>[];
  bool done = false;

  @override
  Future<SetupInfo> setupInfo() async {
    if (pinnedFingerprint != fp) {
      throw const UntrustedCertificate(fp, changed: false);
    }
    return SetupInfo(
      needed: !done,
      thisComputer: thisComputer,
      host: 'nvr1',
      volumes: const [
        Volume(
          path: r'D:\',
          label: 'Video (D:)',
          total: 4000 << 30,
          free: 3900 << 30,
          folder: r'D:\Amax VMS Recordings',
        ),
        Volume(
          path: r'C:\',
          label: 'Local Disk (C:)',
          total: 500 << 30,
          free: 200 << 30,
          system: true,
        ),
      ],
    );
  }

  @override
  Future<SetupResult> runSetup({
    required String username,
    required String password,
    String code = '',
    String recordings = '',
  }) async {
    if (!thisComputer && code != 'ABCD-EFGH-JKMN') {
      throw const ApiException(
        403,
        'enter the setup code shown on the server computer',
      );
    }
    setups.add({
      'username': username,
      'password': password,
      'recordings': recordings,
    });
    done = true;
    return SetupResult(
      User(id: 1, username: username, role: 'admin'),
      restarting: true,
    );
  }

  @override
  Future<bool> waitUntilUp({
    Duration limit = const Duration(seconds: 90),
  }) async {
    if (!slow) return true;
    await Future<void>.delayed(const Duration(seconds: 1));
    _waits++;
    return up;
  }

  @override
  Future<List<DiscoveredDevice>> discover() async {
    if (!up) throw const SocketException('connection refused');
    return _found;
  }

  static const _found = [
    DiscoveredDevice(
      addresses: ['http://10.0.0.21/onvif/device_service'],
      name: 'Gate',
    ),
    DiscoveredDevice(
      addresses: ['http://10.0.0.22/onvif/device_service'],
      name: 'Yard',
    ),
  ];

  @override
  Future<List<DiscoveredDevice>> scanCameras(String range) async {
    if (range != '10.0.5.0/24') throw const ApiException(400, 'bad range');
    return const [
      DiscoveredDevice(addresses: ['http://10.0.5.9/onvif/device_service']),
      // Already in the list.
      DiscoveredDevice(addresses: ['http://10.0.0.21/onvif/device_service']),
    ];
  }

  @override
  Future<Camera> addCamera({
    required String address,
    required String username,
    required String password,
    String name = '',
  }) async {
    if (password != 'campass') {
      throw const ApiException(401, 'the camera refused the login');
    }
    added.add(address);
    return Camera.fromJson({'id': added.length, 'name': name});
  }
}

Future<void> settle(WidgetTester tester) async {
  for (var i = 0; i < 12; i++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
}

Future<void> tapKey(WidgetTester tester, String key) async {
  await tester.ensureVisible(find.byKey(Key(key)));
  await tester.tap(find.byKey(Key(key)));
  await settle(tester);
}

void main() {
  testWidgets(
    'a new server on this computer is found and set up, then cameras are added',
    (tester) async {
      tester.view.physicalSize = const Size(1400, 2400);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      NewServer? server;
      User? signedIn;
      SavedServer? saved;
      await tester.pumpWidget(
        MaterialApp(
          home: ConnectScreen(
            saved: const SavedServer(),
            finder: () async => const [
              FoundServer(
                host: 'localhost',
                port: 7443,
                name: 'nvr1',
                setupNeeded: true,
                fingerprint: fp,
                thisComputer: true,
              ),
            ],
            clientFactory: (base, pin) =>
                server = NewServer(base, pinnedFingerprint: pin),
            onConnected: (_, u) => signedIn = u,
            onSave: (s) async => saved = s,
          ),
        ),
      );
      await settle(tester);
      // Straight into setup: the server on this computer is trusted as it said.
      expect(find.text('Set up your server'), findsOneWidget);
      expect(find.byKey(const Key('setup-code')), findsNothing);

      await tester.enterText(find.byKey(const Key('setup-password')), 'short');
      await tester.enterText(find.byKey(const Key('setup-confirm')), 'short');
      await tapKey(tester, 'setup-next');
      expect(find.textContaining('at least 10 characters'), findsWidgets);

      await tester.enterText(find.byKey(const Key('setup-username')), 'john');
      await tester.enterText(
        find.byKey(const Key('setup-password')),
        'a-long-password',
      );
      await tester.enterText(
        find.byKey(const Key('setup-confirm')),
        'a-long-password',
      );
      await tapKey(tester, 'setup-next');
      expect(find.text('Where to keep video'), findsOneWidget);
      // The big video disk is picked for recordings.
      expect(
        find.textContaining(r'Recordings go in D:\Amax VMS Recordings'),
        findsOneWidget,
      );
      expect(
        find.text(
          'You can add more disks later, in Server settings › Recording '
          'disks.',
        ),
        findsOneWidget,
      );
      await tapKey(tester, 'setup-finish');
      expect(server!.setups.single, {
        'username': 'john',
        'password': 'a-long-password',
        'recordings': r'D:\Amax VMS Recordings',
      });

      // Cameras: two found by the network search.
      expect(find.text('10.0.0.21'), findsOneWidget);
      expect(find.text('10.0.0.22'), findsOneWidget);
      await tapKey(tester, 'more-ways');
      await tester.enterText(
        find.byKey(const Key('scan-range')),
        '10.0.5.0/24',
      );
      await tapKey(tester, 'scan-button');
      expect(find.text('10.0.5.9'), findsOneWidget);
      expect(find.textContaining('1 new camera found'), findsOneWidget);
      await tester.enterText(
        find.byKey(const Key('manual-address')),
        '10.0.7.7',
      );
      await tapKey(tester, 'manual-add');
      expect(find.text('10.0.7.7'), findsOneWidget);
      // Search the list, then untick Yard.
      await tester.enterText(find.byKey(const Key('camera-search')), 'yard');
      await settle(tester);
      expect(find.text('10.0.0.21'), findsNothing);
      await tester.tap(find.byKey(const ValueKey('cam-10.0.0.22')));
      await tester.enterText(find.byKey(const Key('camera-search')), '');
      await settle(tester);

      // A wrong camera password adds nothing; the right one adds the three.
      await tester.enterText(find.byKey(const Key('camera-password')), 'wrong');
      await tapKey(tester, 'cameras-add');
      expect(
        find.textContaining('Not added: the camera refused'),
        findsNWidgets(3),
      );
      await tester.enterText(
        find.byKey(const Key('camera-password')),
        'campass',
      );
      await tapKey(tester, 'cameras-add');
      expect(server!.added, [
        'http://10.0.0.21/onvif/device_service',
        'http://10.0.5.9/onvif/device_service',
        '10.0.7.7',
      ]);
      expect(find.text('Finish'), findsOneWidget);
      await tapKey(tester, 'cameras-done');

      expect(signedIn?.username, 'john');
      expect(saved?.address, 'localhost');
      expect(saved?.fingerprint, fp);
      expect(saved?.username, 'john');
    },
  );

  testWidgets(
    'a server slow to restart is waited for, then cameras are searched for',
    (tester) async {
      tester.view.physicalSize = const Size(1400, 2400);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        MaterialApp(
          home: ConnectScreen(
            saved: const SavedServer(),
            finder: () async => const [
              FoundServer(
                host: 'localhost',
                port: 7443,
                name: 'nvr1',
                setupNeeded: true,
                fingerprint: fp,
                thisComputer: true,
              ),
            ],
            clientFactory: (base, pin) =>
                NewServer(base, pinnedFingerprint: pin, slow: true),
            onConnected: (_, u) {},
          ),
        ),
      );
      await settle(tester);
      await tester.enterText(
        find.byKey(const Key('setup-password')),
        'a-long-password',
      );
      await tester.enterText(
        find.byKey(const Key('setup-confirm')),
        'a-long-password',
      );
      await tapKey(tester, 'setup-next');
      await tapKey(tester, 'setup-finish');
      // The first wait timed out: the cameras step says so, and its
      // network search failed while the server was down.
      expect(find.textContaining('taking longer than usual'), findsOneWidget);
      expect(find.text('10.0.0.21'), findsNothing);
      // The longer wait finds it back: the warning goes and the search
      // runs again.
      await tester.pump(const Duration(seconds: 1));
      await settle(tester);
      expect(find.textContaining('taking longer than usual'), findsNothing);
      expect(find.text('10.0.0.21'), findsOneWidget);
    },
  );

  testWidgets('setting up from another computer asks for the setup code', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1400, 2400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      MaterialApp(
        home: ConnectScreen(
          saved: const SavedServer(address: '10.0.0.5', fingerprint: fp),
          finder: () async => const [
            FoundServer(
              host: '10.0.0.5',
              port: 7443,
              name: 'nvr1',
              setupNeeded: true,
              fingerprint: fp,
            ),
          ],
          clientFactory: (base, pin) =>
              NewServer(base, pinnedFingerprint: pin, thisComputer: false),
          onConnected: (_, u) {},
        ),
      ),
    );
    await settle(tester);
    // A saved server is not set up by itself; the list offers it.
    expect(find.text('Set up your server'), findsNothing);
    expect(find.text('10.0.0.5 · new, not set up yet'), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('found-10.0.0.5')));
    await settle(tester);
    expect(find.byKey(const Key('setup-code')), findsOneWidget);
    await tester.enterText(
      find.byKey(const Key('setup-password')),
      'a-long-password',
    );
    await tester.enterText(
      find.byKey(const Key('setup-confirm')),
      'a-long-password',
    );
    await tapKey(tester, 'setup-next');
    expect(find.textContaining('Enter the setup code'), findsOneWidget);
    await tester.enterText(find.byKey(const Key('setup-code')), 'WRONG');
    await tapKey(tester, 'setup-next');
    await tapKey(tester, 'setup-finish');
    // The server refuses the code: back to the first step with its reason.
    expect(find.byKey(const Key('setup-code')), findsOneWidget);
    expect(
      find.text('enter the setup code shown on the server computer'),
      findsOneWidget,
    );
  });

  test('a server answer is read; others are not', () {
    final local = parseAnswer(
      utf8.encode(
        jsonEncode({
          'service': 'amaxvms',
          'name': 'nvr1',
          'port': 7443,
          'setup_needed': true,
          'fingerprint': fp,
        }),
      ),
      InternetAddress.loopbackIPv4,
    );
    expect(local?.thisComputer, isTrue);
    expect(local?.address, 'localhost');
    expect(local?.title, 'This computer (nvr1)');
    final lan = parseAnswer(
      utf8.encode(
        jsonEncode({'service': 'amaxvms', 'name': 'nvr2', 'port': 8443}),
      ),
      InternetAddress('192.168.1.9'),
    );
    expect(lan?.address, '192.168.1.9:8443');
    expect(lan?.setupNeeded, isFalse);
    expect(
      parseAnswer(
        utf8.encode('{"service":"other"}'),
        InternetAddress('192.168.1.9'),
      ),
      isNull,
    );
    expect(
      parseAnswer(utf8.encode('garbage'), InternetAddress('192.168.1.9')),
      isNull,
    );
  });

  test('a long name in an answer is cut short', () {
    final long = parseAnswer(
      utf8.encode(jsonEncode({'service': 'amaxvms', 'name': 'N' * 5000})),
      InternetAddress('192.168.1.9'),
    );
    expect(long?.name, '${'N' * 63}…');
    expect(long?.name.runes, hasLength(mostNameLength));
  });
}
