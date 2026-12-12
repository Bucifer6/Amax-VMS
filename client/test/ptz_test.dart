import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/cameras.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;

class FakePtz implements PtzSource {
  final calls = <String>[];

  @override
  Future<PtzInfo> ptzInfo(int cameraId) async => cameraId == 1
      ? const PtzInfo(
          supported: true,
          presets: [PtzPreset(token: '1', name: 'Gate')],
        )
      : const PtzInfo(supported: false);

  @override
  Future<void> ptzMove(
    int cameraId, {
    double pan = 0,
    double tilt = 0,
    double zoom = 0,
  }) async => calls.add('move $cameraId $pan $tilt $zoom');

  @override
  Future<void> ptzStop(int cameraId) async => calls.add('stop $cameraId');

  @override
  Future<PtzPointResult> ptzPoint(
    int cameraId, {
    required double x,
    required double y,
    double w = 0,
    double h = 0,
    bool out = false,
    double aspect = 0,
  }) async {
    String f(double v) => v.toStringAsFixed(2);
    calls.add('point $cameraId ${f(x)} ${f(y)} ${f(w)} ${f(h)} $out');
    return const PtzPointResult(exact: false, method: 'estimate');
  }

  @override
  Future<void> ptzPreset(int cameraId, String token) async =>
      calls.add('preset $cameraId $token');

  final relayCalls = <String>[];

  @override
  Future<List<Relay>> relays(int cameraId) async =>
      cameraId == 1 ? const [Relay(token: 'Gate')] : const [];

  @override
  Future<void> setRelay(
    int cameraId,
    String token, {
    required bool active,
    int seconds = 0,
  }) async => relayCalls.add('$cameraId $token $active $seconds');
}

const op = User(id: 3, username: 'op', role: 'operator');
const viewer = User(id: 2, username: 'guard', role: 'viewer');

Future<Widget> page(User user, int cameraId, FakePtz ptz) async {
  final board = Board(FakeSource());
  await board.refresh();
  return MaterialApp(
    theme: buildTheme(Brightness.light),
    home: CameraPage(
      board: board,
      user: user,
      cameraId: cameraId,
      actions: VmsActions(
        ptz: ptz,
        video: (c, s, f) => const ColoredBox(color: Colors.black),
      ),
    ),
  );
}

void main() {
  testWidgets('operators hold a button to move and release to stop', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1000, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final ptz = FakePtz();
    await tester.pumpWidget(await page(op, 1, ptz));
    await tester.pumpAndSettle();

    // The PTZ pad is hidden until its button turns it on.
    expect(find.byTooltip('Pan left'), findsNothing);
    await tester.tap(find.text('PTZ'));
    await tester.pumpAndSettle();
    final left = find.byTooltip('Pan left');
    expect(left, findsOneWidget);
    final g = await tester.startGesture(tester.getCenter(left));
    await tester.pump(const Duration(milliseconds: 900));
    await g.up();
    await tester.pump();
    expect(ptz.calls, [
      'move 1 -0.5 0.0 0.0',
      'move 1 -0.5 0.0 0.0',
      'move 1 -0.5 0.0 0.0',
      'stop 1',
    ]);

    ptz.calls.clear();
    await tester.tap(find.byTooltip('Go to preset'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Gate'));
    await tester.pumpAndSettle();
    expect(ptz.calls, ['preset 1 1']);
  });

  testWidgets('fixed cameras and viewers get no controls', (tester) async {
    final ptz = FakePtz();
    await tester.pumpWidget(await page(op, 2, ptz));
    await tester.pumpAndSettle();
    expect(find.text('PTZ'), findsNothing);
    expect(find.byTooltip('Outputs'), findsNothing);

    await tester.pumpWidget(await page(viewer, 1, ptz));
    await tester.pumpAndSettle();
    expect(find.text('PTZ'), findsNothing);
    expect(find.byTooltip('Outputs'), findsNothing);
    expect(ptz.calls, isEmpty);
  });

  testWidgets('operators switch a camera output', (tester) async {
    tester.view.physicalSize = const Size(1000, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final ptz = FakePtz();
    await tester.pumpWidget(await page(op, 1, ptz));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('Outputs'));
    await tester.pumpAndSettle();
    expect(find.text('Output 1 (Gate)'), findsOneWidget);
    await tester.tap(find.text('Trigger for 5 s'));
    await tester.pumpAndSettle();
    expect(find.text('Output 1 (Gate) is on for 5 seconds'), findsOneWidget);
    await tester.tap(find.text('Off'));
    await tester.pumpAndSettle();
    expect(ptz.relayCalls, ['1 Gate true 5', '1 Gate false 0']);

    await tester.tap(find.text('Close'));
    await tester.pumpAndSettle();
  });
}
