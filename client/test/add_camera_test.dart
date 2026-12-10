import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/add_camera.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

class FakeAdmin implements CameraAdmin {
  final added = <Map<String, String>>[];

  @override
  Future<List<DiscoveredDevice>> discover() async => const [
    DiscoveredDevice(
      addresses: ['http://192.168.1.20/onvif/device_service'],
      name: 'Front door',
      hardware: '3.0C-H3A-BO1-IR',
    ),
  ];

  @override
  Future<Camera> addCamera({
    required String address,
    required String username,
    required String password,
    String name = '',
  }) async {
    if (password != 'right') {
      throw const ApiException(
        422,
        'the camera rejected the username or password',
      );
    }
    added.add({'address': address, 'username': username, 'name': name});
    return Camera(
      id: 5,
      name: name,
      manufacturer: 'Avigilon',
      model: 'H3A',
      streams: const [],
    );
  }
}

void main() {
  testWidgets('pick a found camera, fix the password, and add it', (
    tester,
  ) async {
    final admin = FakeAdmin();
    Camera? result;
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () async => result = await Navigator.of(context)
                .push<Camera>(
                  MaterialPageRoute(
                    builder: (_) => AddCameraPage(admin: admin),
                  ),
                ),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();

    expect(find.text('Front door · 3.0C-H3A-BO1-IR'), findsOneWidget);
    expect(find.text('192.168.1.20'), findsOneWidget);
    await tester.tap(find.text('Front door · 3.0C-H3A-BO1-IR'));
    await tester.pump();
    expect(
      find.text('http://192.168.1.20/onvif/device_service'),
      findsOneWidget,
    );

    await tester.enterText(find.byKey(const Key('cam-username')), 'onvif');
    await tester.enterText(find.byKey(const Key('cam-password')), 'wrong');
    await tester.tap(find.text('Add camera'));
    await tester.pumpAndSettle();
    expect(
      find.text('the camera rejected the username or password'),
      findsOneWidget,
    );

    await tester.enterText(find.byKey(const Key('cam-password')), 'right');
    await tester.tap(find.text('Add camera'));
    await tester.pumpAndSettle();
    expect(admin.added.single, {
      'address': 'http://192.168.1.20/onvif/device_service',
      'username': 'onvif',
      'name': 'Front door',
    });
    expect(result?.id, 5);
  });

  testWidgets('asks for an address when none is given', (tester) async {
    await tester.pumpWidget(
      MaterialApp(home: AddCameraPage(admin: FakeAdmin())),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Add camera'));
    await tester.pump();
    expect(find.textContaining('Pick a camera from the list'), findsOneWidget);
  });
}
