import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/camera_settings.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;

/// A server whose cameras' network settings can be read and changed.
class NetSource extends FakeSource implements CameraNetworkSource {
  CameraNetworkSettings net = const CameraNetworkSettings(
    interface: 'eth0',
    name: 'eth0',
    mac: '00:18:85:32:5C:33',
    address: '192.168.1.64',
    prefix: 24,
    gateway: '192.168.1.1',
    dns: ['192.168.1.1'],
    httpPort: 80,
    rtspPort: 554,
  );
  final sent = <CameraNetworkSettings>[];
  NetworkMove? move;

  @override
  Future<CameraNetworkReply> cameraNetwork(int cameraId) async =>
      CameraNetworkReply(settings: net, move: move);

  @override
  Future<NetworkChange> setCameraNetwork(
    int cameraId,
    CameraNetworkSettings settings,
  ) async {
    sent.add(settings);
    final moving = settings.address != net.address;
    if (moving) {
      move = NetworkMove(
        state: 'done',
        address: settings.address,
        message: 'The camera answered at ${settings.address}',
      );
    }
    net = settings;
    return NetworkChange(moving: moving, address: settings.address);
  }
}

Future<Board> board(FakeSource src) async {
  final b = Board(src);
  await b.refresh();
  return b;
}

void main() {
  testWidgets('general tab saves name and location; tabs are listed', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1300, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final src = NetSource();
    final b = await board(src);
    CameraEdit? saved;
    await tester.pumpWidget(
      MaterialApp(
        home: CameraSettingsPage(
          board: b,
          cameraId: 1,
          actions: VmsActions(
            editCamera: (c, e, {password = '', code = ''}) async => saved = e,
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    for (final t in [
      'General',
      'Network',
      'Recording',
      'Motion and AI',
      'Privacy',
    ]) {
      expect(find.text(t), findsWidgets, reason: t);
    }
    expect(find.text('Saved'), findsOneWidget);
    await tester.enterText(
      find.byKey(const ValueKey('camera-name')),
      'Front gate',
    );
    await tester.enterText(
      find.byKey(const ValueKey('camera-location')),
      '  Above the   gate ',
    );
    await tester.pump();
    await tester.tap(find.text('Save changes'));
    await tester.pumpAndSettle();
    expect(saved?.name, 'Front gate');
    expect(saved?.location, 'Above the gate');
    expect(find.text('Saved'), findsOneWidget);

    // Recording settings are on their own tab and saved the same way.
    await tester.tap(find.byKey(const ValueKey('camera-tab-recording')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Record'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save changes'));
    await tester.pumpAndSettle();
    expect(saved?.recordingOff, isTrue);
  });

  testWidgets('network tab sends a new address and shows the camera found', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1300, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final src = NetSource();
    final b = await board(src);
    await tester.pumpWidget(
      MaterialApp(
        home: CameraSettingsPage(
          board: b,
          cameraId: 1,
          initialTab: CameraSettingsTab.network,
          actions: VmsActions(
            editCamera: (c, e, {password = '', code = ''}) async {},
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('00:18:85:32:5C:33'), findsOneWidget);
    expect(find.text('255.255.255.0'), findsOneWidget);

    // A mistyped address is caught before anything is sent.
    await tester.enterText(
      find.byKey(const ValueKey('network-address')),
      '192.168.1',
    );
    await tester.tap(find.byKey(const ValueKey('network-apply')));
    await tester.pumpAndSettle();
    expect(find.textContaining('four numbers'), findsOneWidget);
    expect(src.sent, isEmpty);

    await tester.enterText(
      find.byKey(const ValueKey('network-address')),
      '192.168.1.80',
    );
    await tester.tap(find.byKey(const ValueKey('network-apply')));
    await tester.pumpAndSettle();
    expect(find.textContaining('moves to 192.168.1.80'), findsOneWidget);
    await tester.tap(find.text('Change it'));
    await tester.pumpAndSettle();
    expect(src.sent.single.address, '192.168.1.80');
    expect(src.sent.single.prefix, 24);
    expect(src.sent.single.rtspPort, 554);
    expect(find.text('The camera answered at 192.168.1.80'), findsOneWidget);
  });

  test('subnet masks and prefixes', () {
    expect(prefixToMask(24), '255.255.255.0');
    expect(prefixToMask(16), '255.255.0.0');
    expect(prefixToMask(27), '255.255.255.224');
    expect(maskToPrefix('255.255.255.0'), 24);
    expect(maskToPrefix('255.255.255.224'), 27);
    expect(maskToPrefix('255.0.255.0'), isNull);
    expect(maskToPrefix('nope'), isNull);
  });
}
