import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/camera_device.dart';
import 'package:amax_vms/screens/camera_settings.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:amax_vms/ui/zones.dart';
import 'package:flutter/gestures.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;

StreamSettings stream(String token, int w, int h) => StreamSettings(
  token: token,
  name: token,
  encoding: 'H264',
  width: w,
  height: h,
  frameRate: 15,
  bitrate: 1000,
  frameRates: const SettingRange(1, 30),
);

/// A camera with a motorised lens, rotation, an IR lamp and three streams.
class LensSource extends FakeSource
    implements CameraDeviceSource, CameraLensSource {
  final calls = <String>[];
  int degree = 0;

  @override
  Future<CameraDeviceSettings> cameraSettings(int cameraId) async =>
      CameraDeviceSettings(
        picture: const PictureSettings(brightness: 50, defog: 'OFF'),
        pictureOptions: const PictureOptions(
          brightness: SettingRange(0, 100),
          defog: ['OFF', 'ON', 'AUTO'],
        ),
        streams: [
          stream('mobile', 320, 240),
          stream('main', 2688, 1520),
          stream('sub', 640, 360),
        ],
        lens: CameraLens(
          focusMove: 'continuous',
          focusAuto: true,
          rotate: degree == 0 ? 'OFF' : 'ON',
          degree: degree,
          rotateModes: const ['OFF', 'ON'],
          degrees: const [90, 180, 270],
          irLamp: const ['On', 'Off', 'Auto'],
        ),
      );

  @override
  Future<void> setPicture(int cameraId, PictureSettings change) async =>
      calls.add('picture ${change.toJson()}');

  @override
  Future<void> setStream(
    int cameraId,
    String token, {
    int width = 0,
    int height = 0,
    int frameRate = 0,
    int bitrate = 0,
    int gop = 0,
    double? quality,
  }) async => calls.add('stream $token $frameRate');

  @override
  Future<void> cameraFocus(int cameraId, String action) async =>
      calls.add('focus $action');

  @override
  Future<void> setCameraRotation(int cameraId, String rotate, int d) async {
    degree = rotate == 'ON' ? d : 0;
    calls.add('rotate $rotate $d');
  }

  @override
  Future<void> setCameraIrLamp(int cameraId, String state) async =>
      calls.add('ir $state');
}

Future<LensSource> open(WidgetTester tester, CameraSettingsTab tab) async {
  tester.view.physicalSize = const Size(1500, 950);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  final src = LensSource();
  final b = Board(src);
  await b.refresh();
  await tester.pumpWidget(
    MaterialApp(
      home: CameraSettingsPage(
        board: b,
        cameraId: 1,
        initialTab: tab,
        actions: VmsActions(
          editCamera: (c, e, {password = '', code = ''}) async {},
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return src;
}

void main() {
  testWidgets('image tab focuses, turns the picture and sets the IR lamp', (
    tester,
  ) async {
    final src = await open(tester, CameraSettingsTab.image);

    // Hold to focus, release to stop.
    final g = await tester.startGesture(
      tester.getCenter(find.byKey(const ValueKey('lens-near'))),
    );
    await tester.pump();
    await g.up();
    await tester.pump();
    await tester.tap(find.byKey(const ValueKey('lens-auto')));
    await tester.pumpAndSettle();

    await tester.tap(find.text('180°'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Auto').first);
    await tester.pumpAndSettle();

    // The recorded stream's image rate is on this tab too.
    await tester.drag(
      find.byKey(const ValueKey('image-rate')),
      const Offset(80, 0),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Set'));
    await tester.pumpAndSettle();

    // Newer picture settings the camera offers are shown.
    await tester.tap(
      find.descendant(
        of: find.byKey(const ValueKey('picture-defog')),
        matching: find.text('Auto'),
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save picture settings'));
    await tester.pumpAndSettle();

    expect(src.calls.take(4).toList(), [
      'focus near',
      'focus stop',
      'focus auto',
      'rotate ON 180',
    ]);
    expect(src.calls, contains('ir Auto'));
    expect(src.calls.where((c) => c.startsWith('stream main ')), hasLength(1));
    expect(src.calls.last, 'picture {defog: AUTO}');
  });

  testWidgets('holding focus sends the move again until released', (
    tester,
  ) async {
    final src = await open(tester, CameraSettingsTab.image);
    final g = await tester.startGesture(
      tester.getCenter(find.byKey(const ValueKey('lens-far'))),
    );
    await tester.pump();
    expect(src.calls, ['focus far']);
    // The server stops a move 5 seconds after the last: held for 7
    // seconds, it is sent again twice, never 5 seconds apart.
    await tester.pump(const Duration(seconds: 2));
    expect(src.calls, ['focus far']);
    await tester.pump(const Duration(seconds: 1));
    expect(src.calls, ['focus far', 'focus far']);
    await tester.pump(const Duration(seconds: 3));
    await tester.pump(const Duration(seconds: 1));
    expect(src.calls, ['focus far', 'focus far', 'focus far']);
    await g.up();
    await tester.pump();
    expect(src.calls.last, 'focus stop');
    // Nothing more once released.
    await tester.pump(const Duration(seconds: 10));
    expect(src.calls, ['focus far', 'focus far', 'focus far', 'focus stop']);
    expect(focusRenewEvery, lessThan(const Duration(seconds: 5)));
  });

  testWidgets('streams tab shows main and live, the rest under More streams', (
    tester,
  ) async {
    await open(tester, CameraSettingsTab.streams);
    expect(find.text('Main stream'), findsOneWidget);
    expect(find.text('Live stream'), findsOneWidget);
    expect(find.text('(main)'), findsOneWidget);
    expect(find.text('(mobile)'), findsOneWidget);
    expect(find.text('More streams (1)'), findsOneWidget);
    expect(find.byKey(const ValueKey('stream-sub')), findsNothing);
    await tester.ensureVisible(find.text('More streams (1)'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('More streams (1)'));
    await tester.pumpAndSettle();
    await tester.ensureVisible(find.byKey(const ValueKey('stream-sub')));
    expect(find.byKey(const ValueKey('stream-sub')), findsOneWidget);
  });

  test('live stream is the smallest, none with one stream', () {
    final list = [stream('a', 1920, 1080), stream('b', 640, 360)];
    expect(recordedStreamToken(list), 'a');
    expect(liveStreamToken(list), 'b');
    expect(liveStreamToken([stream('a', 1920, 1080)]), '');
    expect(liveStreamToken([stream('a', 640, 480), stream('b', 640, 480)]), '');
  });

  testWidgets('zone corners can be dragged, added on an edge and removed', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1400, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    List<Zone>? got;
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () async => got = await showDialog<List<Zone>>(
              context: context,
              builder: (_) => const ZoneEditorDialog(
                zones: [
                  Zone(
                    name: 'Zone 1',
                    points: [
                      Offset(0.2, 0.2),
                      Offset(0.6, 0.2),
                      Offset(0.6, 0.6),
                      Offset(0.2, 0.6),
                    ],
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
    final area = find.byKey(const ValueKey('zone-area'));
    final box = tester.getRect(area);
    Offset at(double x, double y) =>
        Offset(box.left + x * box.width, box.top + y * box.height);

    // Select the zone, then drag its top-right corner.
    await tester.tap(find.textContaining('Zone 1'));
    await tester.pumpAndSettle();
    await tester.dragFrom(at(0.6, 0.2), Offset(box.width * 0.2, 0));
    await tester.pumpAndSettle();

    // Drag the middle of the bottom edge down: a new corner.
    await tester.dragFrom(at(0.4, 0.6), Offset(0, box.height * 0.2));
    await tester.pumpAndSettle();
    expect(find.text('Zone 1 (5 corners)'), findsOneWidget);

    // Right-click the top-left corner to remove it.
    await tester.tapAt(at(0.2, 0.2), buttons: kSecondaryButton);
    await tester.pumpAndSettle();
    expect(find.text('Zone 1 (4 corners)'), findsOneWidget);

    await tester.tap(find.text('Done'));
    await tester.pumpAndSettle();
    final pts = got!.single.points;
    expect(pts, hasLength(4));
    expect(pts[0].dx, closeTo(0.8, 0.01));
    expect(pts.any((p) => (p.dy - 0.8).abs() < 0.01), isTrue);
    expect(pts.any((p) => p == const Offset(0.2, 0.2)), isFalse);
  });
}
