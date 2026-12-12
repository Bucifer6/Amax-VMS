import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/setup.dart';
import 'package:amax_vms/screens/streaming.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'setup_test.dart' show FakeSetup, gate;

class FakeStreaming implements StreamingSource {
  StreamLimits limits = const StreamLimits(maxStreamsPerUser: 64);

  @override
  Future<StreamingInfo> streaming() async => StreamingInfo.fromJson({
    'available': true,
    'limits': limits.toJson(),
    'encryption': {'cameras': 8, 'control_encrypted': 4, 'video_encrypted': 8},
    'load': {
      'inbound_mbps': 31.2,
      'outbound_mbps': 65.9,
      'viewers': 100,
      'camera_pulls': 16,
      'per_user': {'admin': 60, 'guard': 40},
    },
  });

  @override
  Future<StreamLimits> setStreamLimits(StreamLimits l) async => limits = l;
}

class EncryptingSetup extends FakeSetup implements CameraEncryptionSource {
  final encryptionCalls = <(int, bool)>[];

  @override
  Future<Camera> setCameraEncryption(
    int cameraId, {
    required bool video,
  }) async {
    encryptionCalls.add((cameraId, video));
    return Camera.fromJson({
      'id': cameraId,
      'name': 'Gate',
      'device_url': 'https://192.168.1.20/onvif/device_service',
      'encryption': {'control': 'https', 'video': video ? 'rtsps' : 'rtsp'},
      'plain_video': !video,
      'streams': [],
    });
  }
}

void main() {
  test('cameras say how the server reaches them', () {
    final c = Camera.fromJson({
      'id': 3,
      'encryption': {'control': 'https', 'video': 'mixed'},
      'plain_video': false,
      'streams': [],
    });
    expect(c.controlEncryption, 'https');
    expect(c.videoEncryption, 'mixed');
    // Older servers say nothing.
    expect(Camera.fromJson({'id': 1, 'streams': []}).videoEncryption, '');
  });

  testWidgets('the system tab shows live video load and saves limits', (
    tester,
  ) async {
    final src = FakeStreaming();
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: Scaffold(
          body: ListView(children: [StreamingSection(source: src)]),
        ),
      ),
    );
    await tester.pump();
    await tester.pump();
    expect(find.text('100 streams'), findsOneWidget);
    expect(find.text('66 Mbps'), findsOneWidget);
    expect(find.text('16'), findsOneWidget);
    expect(find.textContaining('admin 60, guard 40'), findsOneWidget);
    expect(
      find.textContaining('Encrypted video from 8 of 8 cameras'),
      findsOneWidget,
    );

    final mbps = find.widgetWithText(
      TextField,
      'Live video sent out, at most (Mbps)',
    );
    await tester.ensureVisible(mbps);
    await tester.enterText(mbps, '200');
    await tester.ensureVisible(find.text('Save limits'));
    await tester.tap(find.text('Save limits'));
    await tester.pump();
    await tester.pump();
    expect(src.limits.maxOutboundMbps, 200);
    expect(src.limits.maxStreamsPerUser, 64);
    expect(find.text('66 Mbps of 200 Mbps.'), findsOneWidget);
    // Stop the 5-second refresh.
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('an admin turns a camera\'s encrypted video off and on', (
    tester,
  ) async {
    final s = EncryptingSetup();
    tester.view.physicalSize = const Size(1400, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    const encrypted = Camera(
      id: 1,
      name: 'Gate',
      manufacturer: 'Amax',
      model: 'B200',
      streams: [],
      deviceUrl: 'https://192.168.1.20/onvif/device_service',
      controlEncryption: 'https',
      videoEncryption: 'rtsps',
    );
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: Scaffold(
          body: DevicesTab(
            setup: s,
            cameras: const [encrypted],
            online: (_) => true,
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text(gate.name).first);
    await tester.pumpAndSettle();
    expect(find.text('RTSPS (encrypted)'), findsOneWidget);
    await tester.tap(find.text('Use plain video'));
    await tester.pumpAndSettle();
    expect(s.encryptionCalls, [(1, false)]);
    expect(find.text('RTSP (not encrypted, as chosen)'), findsOneWidget);
    await tester.tap(find.text('Encrypt video'));
    await tester.pumpAndSettle();
    expect(s.encryptionCalls.last, (1, true));
    expect(find.text('RTSPS (encrypted)'), findsOneWidget);
  });
}
