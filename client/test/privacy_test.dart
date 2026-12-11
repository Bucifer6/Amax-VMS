import 'dart:ui' as ui;

import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/cameras.dart';
import 'package:amax_vms/ui/privacy.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

const _square = Zone(
  name: 'Window',
  points: [Offset(0, 0), Offset(0.5, 0), Offset(0.5, 0.5), Offset(0, 0.5)],
);

void main() {
  test('the app covers zones only when the camera cannot', () {
    final app = Privacy.fromJson({
      'zones': [
        {
          'name': 'Window',
          'points': [
            [0, 0],
            [0.5, 0],
            [0.5, 0.5],
          ],
        },
      ],
      'error': 'camera has no privacy masks',
    });
    expect(app.onCamera, isFalse);
    expect(app.error, 'camera has no privacy masks');
    expect(appPrivacyZones(null), isEmpty);
    Camera cam(Privacy p) => Camera(
      id: 1,
      name: 'A',
      manufacturer: '',
      model: '',
      streams: const [],
      privacy: p,
    );
    expect(appPrivacyZones(cam(app)), hasLength(1));
    expect(
      appPrivacyZones(cam(const Privacy(zones: [_square], onCamera: true))),
      isEmpty,
    );
  });

  testWidgets('the overlay blacks out the zone and nothing else', (
    tester,
  ) async {
    final key = GlobalKey();
    await tester.pumpWidget(
      Center(
        child: RepaintBoundary(
          key: key,
          child: const SizedBox(
            width: 160,
            height: 90,
            child: ColoredBox(
              color: Color(0xFFFFFFFF),
              child: PrivacyOverlay(
                zones: [_square],
                videoWidth: 1600,
                videoHeight: 900,
              ),
            ),
          ),
        ),
      ),
    );
    expect(find.byKey(const ValueKey('privacy-overlay')), findsOneWidget);
    final pixels = await tester.runAsync(() async {
      final boundary =
          key.currentContext!.findRenderObject()! as RenderRepaintBoundary;
      final image = await boundary.toImage();
      final data = await image.toByteData(format: ui.ImageByteFormat.rawRgba);
      return (image.width, data!);
    });
    final (width, data) = pixels!;
    int red(int x, int y) => data.getUint8((y * width + x) * 4);
    expect(red(20, 20), 0, reason: 'inside the zone is black');
    expect(red(120, 20), 255, reason: 'right of the zone is clear');
    expect(red(20, 70), 255, reason: 'below the zone is clear');
  });

  testWidgets('camera dialog draws a privacy zone', (tester) async {
    tester.view.physicalSize = const Size(1000, 1600);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    CameraEdit? result;
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () async => result = await showDialog<CameraEdit>(
              context: context,
              builder: (_) => EditCameraDialog(
                name: 'Gate',
                group: '',
                groups: const [],
                privacy: const Privacy(
                  zones: [_square],
                  error: 'camera has no privacy masks',
                ),
                picture: () async => throw Exception('no snapshot'),
              ),
            ),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    final button = find.byKey(const ValueKey('privacy-zones'));
    await tester.scrollUntilVisible(
      button,
      200,
      scrollable: find.byType(Scrollable).last,
    );
    expect(
      find.textContaining('1 area hidden in the app only'),
      findsOneWidget,
    );
    expect(find.textContaining('camera has no privacy masks'), findsOneWidget);
    await tester.tap(button);
    await tester.pumpAndSettle();

    final area = tester.getRect(find.byType(AspectRatio));
    Future<void> tapAt(double x, double y) async {
      await tester.tapAt(
        Offset(area.left + area.width * x, area.top + area.height * y),
      );
      await tester.pump();
    }

    await tapAt(0.6, 0.6);
    await tapAt(0.9, 0.6);
    await tapAt(0.9, 0.9);
    await tester.tap(find.text('Done'));
    await tester.pumpAndSettle();
    expect(find.textContaining('2 areas hidden'), findsOneWidget);
    await tester.tap(find.text('Save camera'));
    await tester.pumpAndSettle();
    expect(result!.privacy, hasLength(2));
  });
}
