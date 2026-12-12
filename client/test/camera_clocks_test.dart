import 'package:amax_vms/api/clocks.dart';
import 'package:amax_vms/screens/camera_clocks.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

class FakeClocks implements ClockSource {
  TimeSyncSettings settings = const TimeSyncSettings();
  int syncs = 0;
  final cams = <CameraClock>[
    const CameraClock(cameraId: 1, name: 'Gate', offsetMs: 95400, method: ''),
    const CameraClock(
      cameraId: 2,
      name: 'Car park',
      offsetMs: 300,
      method: 'ntp',
    ),
    const CameraClock(
      cameraId: 3,
      name: 'Loading bay',
      error: 'the camera did not answer',
    ),
  ];

  ClockOverview get _view => ClockOverview(
    settings: settings,
    serverTime: DateTime(2026, 12, 12, 7, 5, 9),
    zone: 'Europe/London',
    ntp: const NtpStatus(serving: true, by: 'amaxvms', port: 123),
    cameras: cams,
  );

  @override
  Future<ClockOverview> clocks() async => _view;

  @override
  Future<ClockOverview> setTimeSync(TimeSyncSettings s) async {
    settings = s;
    return _view;
  }

  @override
  Future<ClockOverview> syncClocks() async {
    syncs++;
    cams[0] = const CameraClock(
      cameraId: 1,
      name: 'Gate',
      offsetMs: 400,
      method: 'ntp',
    );
    return _view;
  }

  @override
  Future<CameraClock> setCameraClockSync(int id, bool sync) async {
    final i = cams.indexWhere((c) => c.cameraId == id);
    final c = cams[i];
    return cams[i] = CameraClock(
      cameraId: id,
      name: c.name,
      sync: sync,
      offsetMs: c.offsetMs,
    );
  }

  @override
  Future<CameraClock> syncCameraClock(int id) async {
    final i = cams.indexWhere((c) => c.cameraId == id);
    return cams[i] = CameraClock(
      cameraId: id,
      name: cams[i].name,
      offsetMs: 100,
      method: 'ntp',
    );
  }
}

void main() {
  test('drift in words', () {
    expect(driftText(400), 'In time');
    expect(driftText(-999), 'In time');
    expect(driftText(3200), '3 s fast');
    expect(driftText(-42000), '42 s slow');
    expect(driftText(125000), '2 min 5 s fast');
    expect(driftText(-3600 * 1000 * 3), '3h 0 min slow');
  });

  testWidgets('admins see each camera\'s clock and keep them on time', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1200, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final f = FakeClocks();
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: Scaffold(body: CameraClocksTab(source: f)),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.textContaining('Europe/London'), findsOneWidget);
    expect(find.textContaining('UDP port 123'), findsOneWidget);
    expect(find.text('1 min 35 s fast'), findsOneWidget);
    expect(find.text('In time'), findsOneWidget);
    expect(find.text('the camera did not answer'), findsOneWidget);
    expect(
      find.textContaining('Takes its time from the server'),
      findsOneWidget,
    );

    await tester.tap(find.text('Set directly'));
    await tester.pumpAndSettle();
    expect(f.settings.mode, 'direct');
    expect(find.textContaining('sets each camera'), findsOneWidget);

    await tester.tap(find.byKey(const ValueKey('clock-sync-all')));
    await tester.pumpAndSettle();
    expect(f.syncs, 1);
    expect(find.text('1 min 35 s fast'), findsNothing);

    // Leave the car park camera alone.
    await tester.tap(
      find.descendant(
        of: find.byKey(const ValueKey('clock-2')),
        matching: find.byType(Switch),
      ),
    );
    await tester.pumpAndSettle();
    expect(f.cams[1].sync, isFalse);
    expect(find.textContaining('Left alone'), findsOneWidget);
  });
}
