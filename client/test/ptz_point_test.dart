import 'package:amax_vms/ui/ptz_point.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/zoom.dart';
import 'package:flutter/gestures.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'ptz_test.dart' show FakePtz;

Widget video(FakePtz ptz, int cameraId, {double aspect = 16 / 9}) =>
    MaterialApp(
      theme: buildTheme(Brightness.dark),
      home: Scaffold(
        body: PtzVideo(
          cameraId: cameraId,
          source: ptz,
          aspect: aspect,
          child: const ColoredBox(color: Colors.black),
        ),
      ),
    );

void main() {
  setUp(() {});

  Future<void> sized(WidgetTester tester) async {
    // 800 x 450: a 16:9 picture fills it exactly.
    tester.view.physicalSize = const Size(800, 450);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
  }

  testWidgets('a click centres the camera on that spot', (tester) async {
    await sized(tester);
    final ptz = FakePtz();
    await tester.pumpWidget(video(ptz, 1));
    await tester.pumpAndSettle();
    expect(find.textContaining('Click to centre'), findsOneWidget);
    await tester.tapAt(const Offset(600, 112.5));
    await tester.pump(const Duration(milliseconds: 1300));
    expect(ptz.calls, ['point 1 0.75 0.25 0.00 0.00 false']);
    // The server could only estimate: say so once.
    expect(find.textContaining('aimed roughly'), findsOneWidget);
  });

  testWidgets('a dragged box zooms in, right to left zooms out', (
    tester,
  ) async {
    await sized(tester);
    final ptz = FakePtz();
    await tester.pumpWidget(video(ptz, 1));
    await tester.pumpAndSettle();
    final g = await tester.startGesture(const Offset(200, 90));
    await g.moveTo(const Offset(300, 120));
    await g.moveTo(const Offset(400, 180));
    await tester.pump();
    expect(find.byIcon(Icons.zoom_in), findsOneWidget);
    await g.up();
    await tester.pump(const Duration(milliseconds: 1300));

    final h = await tester.startGesture(const Offset(400, 180));
    await h.moveTo(const Offset(300, 120));
    await h.moveTo(const Offset(200, 90));
    await h.up();
    await tester.pump(const Duration(milliseconds: 1300));
    expect(ptz.calls, [
      'point 1 0.38 0.30 0.25 0.20 false',
      'point 1 0.38 0.30 0.25 0.20 true',
    ]);
  });

  testWidgets('letterboxed video maps clicks to the picture only', (
    tester,
  ) async {
    await sized(tester);
    final ptz = FakePtz();
    // A 4:3 picture in a 16:9 space: 600 wide, bars of 100 each side.
    await tester.pumpWidget(video(ptz, 1, aspect: 4 / 3));
    await tester.pumpAndSettle();
    await tester.tapAt(const Offset(50, 200)); // on the bar: nothing
    await tester.tapAt(const Offset(100 + 150, 225));
    await tester.pump(const Duration(milliseconds: 1300));
    expect(ptz.calls, ['point 1 0.25 0.50 0.00 0.00 false']);
  });

  testWidgets('scrolling zooms and stops after the last step', (tester) async {
    await sized(tester);
    final ptz = FakePtz();
    await tester.pumpWidget(video(ptz, 1));
    await tester.pumpAndSettle();
    final mouse = TestPointer(1, PointerDeviceKind.mouse);
    await tester.sendEventToBinding(mouse.hover(const Offset(400, 225)));
    await tester.sendEventToBinding(mouse.scroll(const Offset(0, -40)));
    await tester.sendEventToBinding(mouse.scroll(const Offset(0, -40)));
    await tester.pump(const Duration(milliseconds: 100));
    expect(ptz.calls, ['move 1 0.0 0.0 0.6']);
    await tester.pump(PtzVideo.scrollHold);
    expect(ptz.calls, ['move 1 0.0 0.0 0.6', 'stop 1']);
  });

  testWidgets('switches to digital zoom, and fixed cameras only get that', (
    tester,
  ) async {
    await sized(tester);
    final ptz = FakePtz();
    await tester.pumpWidget(video(ptz, 1));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Digital zoom'));
    await tester.pump();
    expect(find.byKey(const ValueKey('ptz-point-area')), findsNothing);
    expect(find.byType(ZoomableVideo), findsOneWidget);
    await tester.tap(find.text('Point camera'));
    await tester.pump();
    expect(find.byKey(const ValueKey('ptz-point-area')), findsOneWidget);

    await tester.pumpWidget(video(ptz, 2));
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('ptz-point-area')), findsNothing);
    expect(find.text('Point camera'), findsNothing);
    expect(find.byType(ZoomableVideo), findsOneWidget);
    expect(ptz.calls, isEmpty);
  });
}
