import 'dart:typed_data';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/camera_settings.dart';
import 'package:amax_vms/screens/search.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/overlays.dart';
import 'package:amax_vms/ui/live_controls.dart';
import 'package:amax_vms/ui/privacy.dart';
import 'package:amax_vms/ui/ptz.dart';
import 'package:amax_vms/ui/ptz_point.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/turned_picture.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:amax_vms/ui/zones.dart';
import 'package:amax_vms/workspace.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'board_test.dart' show FakeSource;
import 'live_controls_test.dart' show OverlayFake;
import 'ptz_test.dart' show FakePtz;
import 'search_test.dart' show FakeBookmarks, FakeObjects;

/// A 1x1 transparent PNG.
final png = Uint8List.fromList([
  0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, //
  0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
  0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89, 0x00, 0x00, 0x00,
  0x0d, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
  0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00, 0x00, 0x00, 0x00, 0x49,
  0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
]);

/// Camera 1 as the server lists it, turned [turn] in the apps, with
/// [privacy] and [analytics] when given, from a server that turns
/// pictures in the apps unless [serverTurns] is false.
Camera front(
  int turn, {
  Privacy? privacy,
  Analytics? analytics,
  bool serverTurns = true,
}) => Camera(
  id: 1,
  name: 'Front',
  manufacturer: 'Avigilon',
  model: 'H3A',
  streams: const [],
  turn: turn,
  privacy: privacy,
  analytics: analytics,
  serverTurns: serverTurns,
);

/// Sets how far the apps turn camera 1 on [src].
void turnFront(
  FakeSource src,
  int turn, {
  Privacy? privacy,
  Analytics? analytics,
  bool serverTurns = true,
}) => src.cams = [
  for (final c in src.cams)
    c.id == 1
        ? front(
            turn,
            privacy: privacy,
            analytics: analytics,
            serverTurns: serverTurns,
          )
        : c,
];

/// A camera whose own rotation is [lens], on a server that can turn its
/// picture in the apps (unless [serverTurns] is false), with [privacy]
/// and [analytics] zones when given.
class RotationSource extends FakeSource
    implements CameraDeviceSource, CameraLensSource, CameraTurnSource {
  RotationSource(
    this.lens, {
    int turn = 0,
    this.privacy,
    this.analytics,
    this.serverTurns = true,
  }) {
    turnFront(
      this,
      turn,
      privacy: privacy,
      analytics: analytics,
      serverTurns: serverTurns,
    );
  }

  final Privacy? privacy;
  final Analytics? analytics;
  final bool serverTurns;

  /// Makes Turn in the app fail as a server without it does.
  bool noTurn = false;

  CameraLens lens;
  final calls = <String>[];
  int reads = 0;

  /// Makes the camera's settings unreadable.
  bool broken = false;

  @override
  Future<CameraDeviceSettings> cameraSettings(int cameraId) async {
    reads++;
    if (broken) throw const ApiException(502, 'the camera did not answer');
    return CameraDeviceSettings(
      picture: const PictureSettings(brightness: 50),
      pictureOptions: const PictureOptions(brightness: SettingRange(0, 100)),
      lens: lens,
    );
  }

  @override
  Future<void> setPicture(int cameraId, PictureSettings change) async {}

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
  }) async {}

  @override
  Future<void> cameraFocus(int cameraId, String action) async {}

  @override
  Future<void> setCameraRotation(int cameraId, String rotate, int d) async {
    calls.add('rotate $rotate $d');
    lens = lens.rotated(rotate, d);
  }

  @override
  Future<void> setCameraIrLamp(int cameraId, String state) async {}

  @override
  Future<Camera> setCameraTurn(int cameraId, int turn) async {
    calls.add('turn $cameraId $turn');
    if (noTurn) throw apiError(404, null);
    turnFront(this, turn, privacy: privacy, analytics: analytics);
    return front(turn, privacy: privacy, analytics: analytics);
  }
}

/// Opens camera 1's settings on [tab] at [size].
Future<(RotationSource, Board)> openSettings(
  WidgetTester tester,
  RotationSource src, {
  CameraSettingsTab tab = CameraSettingsTab.image,
  Size size = const Size(1500, 950),
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  final b = Board(src);
  await b.refresh();
  addTearDown(b.dispose);
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: CameraSettingsPage(
        board: b,
        cameraId: 1,
        initialTab: tab,
        actions: VmsActions(
          editCamera: (c, e, {password = '', code = ''}) async {},
          snapshot: (c) async => png,
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return (src, b);
}

/// The segment [label] of the choice keyed [key].
Finder segment(String key, String label) =>
    find.descendant(of: find.byKey(ValueKey(key)), matching: find.text(label));

/// What the choice keyed [key] has selected.
Set<int> selected(WidgetTester tester, String key) =>
    tester.widget<SegmentedButton<int>>(find.byKey(ValueKey(key))).selected;

const cameraNote =
    'The camera turns the picture, so recordings and exported clips are '
    'turned too.';
const appNote =
    'The app turns the picture when it shows it. Recordings and exported '
    'clips stay as the camera sends them.';
const rebootText =
    'The camera restarts to turn its picture. Video stops for about a '
    'minute.';
const appNoteMore = 'Use it for an angle the camera doesn\'t offer.';
const zonesText =
    'Zones and lines don\'t turn with the picture. After turning it, check '
    'the privacy zones and the motion and AI zones.';
const olderText =
    'This server is 0.19.1 or older and can\'t turn pictures in the app.';
const notOffered = 'The camera does not offer rotation over ONVIF.';

/// A zone in the top left of the picture.
const window = Zone(
  name: 'Window',
  points: [Offset(0.1, 0.1), Offset(0.3, 0.1), Offset(0.3, 0.3)],
);

void main() {
  setUp(() => SharedPreferences.setMockInitialValues({}));

  group('the camera\'s rotation as the server gives it', () {
    test('ON without angles is 180, and restarting is read', () {
      final l = CameraLens.fromJson({
        'rotate': 'ON',
        'degree': 0,
        'rotate_modes': ['OFF', 'ON'],
        'rotate_reboot': true,
        'rotate_problem': '',
      });
      expect(l.canRotate, isTrue);
      expect(l.canRotateAuto, isFalse);
      expect(l.rotateDegrees, [180]);
      expect(l.turned, 180);
      expect(l.rotateReboot, isTrue);
      expect(l.rotateProblem, isEmpty);
    });

    test('AUTO is offered, angles are tidied', () {
      final l = CameraLens.fromJson({
        'rotate': 'auto',
        'degree': 90,
        'rotate_modes': ['off', 'ON', 'Auto'],
        'degrees': [270, 90, 90, 0, 400, 180],
      });
      expect(l.rotate, 'AUTO');
      expect(l.canRotateAuto, isTrue);
      expect(l.turned, 0, reason: 'AUTO is not a turn the app knows');
      expect(l.rotateDegrees, [90, 180, 270]);
      expect(l.rotateReboot, isFalse);

      final autoOnly = CameraLens.fromJson({
        'rotate_modes': ['OFF', 'AUTO'],
      });
      expect(autoOnly.canRotate, isFalse);
      expect(autoOnly.offersRotation, isTrue);
      expect(autoOnly.rotateDegrees, isEmpty);
    });

    test('a camera without rotation says why', () {
      final l = CameraLens.fromJson({
        'rotate_problem': "Could not read the camera's rotation: no answer.",
      });
      expect(l.canRotate, isFalse);
      expect(l.offersRotation, isFalse);
      expect(l.rotateDegrees, isEmpty);
      expect(l.turned, 0);
      expect(
        l.rotateProblem,
        "Could not read the camera's rotation: no answer.",
      );
      expect(const CameraLens().rotateProblem, isEmpty);
    });

    test('a camera\'s turn in the apps is 0, 90, 180 or 270', () {
      Camera cam(Object? turn) =>
          Camera.fromJson({'id': 3, 'name': 'Gate', 'turn': ?turn});
      expect(cam(90).turn, 90);
      expect(cam(180).turn, 180);
      expect(cam(270).turn, 270);
      expect(cam(0).turn, 0);
      expect(cam(90.0).turn, 90);
      for (final bad in [null, 45, 360, -90, 90.5, '90', true]) {
        expect(cam(bad).turn, 0, reason: '$bad');
      }
      // Kept when shown among another server's cameras.
      expect(cam(270).onSite(30000003, 'Depot').turn, 270);
      // A server that sends turn can set it; one from 0.19.1 or before
      // sends none.
      expect(cam(0).serverTurns, isTrue);
      expect(cam(null).serverTurns, isFalse);
      expect(cam(null).onSite(30000003, 'Depot').serverTurns, isFalse);
    });
  });

  group('TurnedPicture', () {
    test('points and boxes go round and back', () {
      const p = Offset(0.75, 0.25);
      for (final t in [0, 90, 180, 270]) {
        final back = TurnedPicture.toCamera(TurnedPicture.toShown(p, t), t);
        expect(back.dx, closeTo(p.dx, 1e-9), reason: '$t');
        expect(back.dy, closeTo(p.dy, 1e-9), reason: '$t');
      }
      // Turned a quarter clockwise, the camera's top left is top right.
      expect(TurnedPicture.toShown(Offset.zero, 90), const Offset(1, 0));
      expect(TurnedPicture.toShown(Offset.zero, 270), const Offset(0, 1));
      expect(
        TurnedPicture.rectToShown(const Rect.fromLTRB(0.1, 0.2, 0.3, 0.8), 90),
        within(distance: 1e-9, from: const Rect.fromLTRB(0.2, 0.1, 0.8, 0.3)),
      );
      expect(TurnedPicture.quarters(45), 0);
      expect(TurnedPicture.shownAspect(16 / 9, 270), 9 / 16);
      expect(TurnedPicture.shownAspect(16 / 9, 180), 16 / 9);
    });

    test('arrows move the camera the way they point on screen', () {
      // Up on a picture turned a quarter clockwise is the camera's left.
      expect(TurnedPicture.panTilt(90, 0, 1), (-1.0, 0.0));
      expect(TurnedPicture.panTilt(90, 1, 0), (0.0, 1.0));
      expect(TurnedPicture.panTilt(180, 1, 0), (-1.0, 0.0));
      expect(TurnedPicture.panTilt(270, 0, 1), (1.0, 0.0));
      expect(TurnedPicture.panTilt(0, 0.5, -0.5), (0.5, -0.5));
    });

    Future<void> lay(WidgetTester tester, int turn) async {
      tester.view.physicalSize = const Size(1600, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        Directionality(
          textDirection: TextDirection.ltr,
          child: TurnedPicture(
            turn: turn,
            aspect: 16 / 9,
            child: const SizedBox.expand(key: ValueKey('pic')),
          ),
        ),
      );
    }

    testWidgets('90° shows a 16:9 picture 9:16, whole and centred', (
      tester,
    ) async {
      await lay(tester, 90);
      // The picture keeps its own shape...
      expect(
        tester.getSize(find.byKey(const ValueKey('pic'))),
        const Size(900, 506.25),
      );
      // ...and shows upright 9:16, the full height, in the middle.
      final shown = find.byType(RotatedBox);
      expect(tester.widget<RotatedBox>(shown).quarterTurns, 1);
      expect(tester.getSize(shown), const Size(506.25, 900));
      expect(tester.getCenter(shown), const Offset(800, 450));
    });

    testWidgets('180° keeps the shape and fills the space', (tester) async {
      await lay(tester, 180);
      expect(
        tester.getSize(find.byKey(const ValueKey('pic'))),
        const Size(1600, 900),
      );
      expect(
        tester.widget<RotatedBox>(find.byType(RotatedBox)).quarterTurns,
        2,
      );
    });

    testWidgets('0° leaves the picture as it is', (tester) async {
      await lay(tester, 0);
      expect(
        tester.getSize(find.byKey(const ValueKey('pic'))),
        const Size(1600, 900),
      );
      expect(
        tester.widget<RotatedBox>(find.byType(RotatedBox)).quarterTurns,
        0,
      );
    });

    test('a sideways picture fits inside, even in a tile that fills', () {
      expect(
        TurnedPicture.pictureRect(
          const Size(1600, 900),
          aspect: 16 / 9,
          turn: 270,
          cover: true,
        ),
        const Rect.fromLTWH(546.875, 0, 506.25, 900),
      );
      // Upside down it fills, as unturned.
      expect(
        TurnedPicture.pictureRect(
          const Size(1600, 900),
          aspect: 4 / 3,
          turn: 180,
          cover: true,
        ),
        const Rect.fromLTWH(0, -150, 1600, 1200),
      );
    });

    test('analytics outlines turn with the picture', () {
      final p = BoxesPainter(boxes: const [], aspect: 16 / 9, turn: 90);
      // The 9:16 picture in the middle of a 1600 x 900 space.
      expect(
        p.picture(const Size(1600, 900)),
        const Rect.fromLTWH(546.875, 0, 506.25, 900),
      );
      final r = p.place(
        const Rect.fromLTRB(0, 0, 0.5, 0.5),
        const Size(1600, 900),
      );
      // The camera's top-left quarter is the shown top-right quarter.
      expect(r.left, closeTo(546.875 + 506.25 / 2, 1e-6));
      expect(r.right, closeTo(546.875 + 506.25, 1e-6));
      expect(r.top, closeTo(0, 1e-6));
      expect(r.bottom, closeTo(450, 1e-6));
    });
  });

  group('rotation in camera settings', () {
    testWidgets('a camera that turns its picture offers its angles and Auto', (
      tester,
    ) async {
      final (src, _) = await openSettings(
        tester,
        RotationSource(
          const CameraLens(
            rotate: 'OFF',
            rotateModes: ['OFF', 'ON', 'AUTO'],
            degrees: [90, 180, 270],
          ),
        ),
      );
      expect(find.text('Image and rotation'), findsOneWidget);
      expect(find.text('Rotation'), findsOneWidget);
      for (final s in ['0°', '90°', '180°', '270°', 'Auto']) {
        expect(segment('rotation', s), findsOneWidget, reason: s);
      }
      expect(selected(tester, 'rotation'), {0});
      expect(find.text(cameraNote), findsOneWidget);
      // Turning in the app is not needed while the camera does it.
      expect(find.byKey(const ValueKey('app-turn')), findsNothing);

      await tester.tap(segment('rotation', '90°'));
      await tester.pumpAndSettle();
      expect(find.text('The picture is turned 90°.'), findsOneWidget);
      expect(selected(tester, 'rotation'), {90}, reason: 'read again');

      await tester.tap(segment('rotation', 'Auto'));
      await tester.pumpAndSettle();
      expect(selected(tester, 'rotation'), {-1});
      await tester.tap(segment('rotation', '0°'));
      await tester.pumpAndSettle();
      expect(src.calls, ['rotate ON 90', 'rotate AUTO 0', 'rotate OFF 0']);
    });

    testWidgets('ON without angles offers 180°', (tester) async {
      await openSettings(
        tester,
        RotationSource(
          CameraLens.fromJson({
            'rotate': 'ON',
            'rotate_modes': ['OFF', 'ON'],
          }),
        ),
      );
      expect(segment('rotation', '0°'), findsOneWidget);
      expect(segment('rotation', '180°'), findsOneWidget);
      expect(segment('rotation', '90°'), findsNothing);
      expect(segment('rotation', 'Auto'), findsNothing);
      expect(selected(tester, 'rotation'), {180});
    });

    testWidgets('a camera that restarts to turn asks first', (tester) async {
      final (src, _) = await openSettings(
        tester,
        RotationSource(
          const CameraLens(
            rotate: 'OFF',
            rotateModes: ['OFF', 'ON'],
            degrees: [180],
            rotateReboot: true,
          ),
        ),
      );
      expect(find.text('$cameraNote $rebootText'), findsOneWidget);
      final reads = src.reads;

      await tester.tap(segment('rotation', '180°'));
      await tester.pumpAndSettle();
      expect(find.text('Restart the camera?'), findsOneWidget);
      expect(find.text(rebootText), findsOneWidget);
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(src.calls, isEmpty, reason: 'nothing sent');
      expect(selected(tester, 'rotation'), {0});

      await tester.tap(segment('rotation', '180°'));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('rotation-restart')));
      await tester.pumpAndSettle();
      expect(src.calls, ['rotate ON 180']);
      expect(
        find.text('The picture is turned 180°. The camera is restarting.'),
        findsOneWidget,
      );
      // A restarting camera isn't read again: what was set shows.
      expect(src.reads, reads);
      expect(selected(tester, 'rotation'), {180});
    });

    testWidgets('a camera that can\'t turn its picture is turned in the app', (
      tester,
    ) async {
      final (src, board) = await openSettings(
        tester,
        RotationSource(
          const CameraLens(
            rotateProblem: 'The camera does not offer rotation over ONVIF.',
          ),
        ),
      );
      expect(
        find.text('The camera does not offer rotation over ONVIF.'),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('rotation')), findsNothing);
      expect(find.text('Turn in the app'), findsOneWidget);
      for (final s in ['0°', '90°', '180°', '270°']) {
        expect(segment('app-turn', s), findsOneWidget, reason: s);
      }
      expect(find.text(appNote), findsOneWidget);
      expect(selected(tester, 'app-turn'), {0});
      // The still beside the settings is shown as it comes.
      expect(tester.widget<TurnedPicture>(find.byType(TurnedPicture)).turn, 0);

      await tester.tap(segment('app-turn', '90°'));
      await tester.pumpAndSettle();
      expect(src.calls, ['turn 1 90']);
      expect(find.text('The app turns the picture 90°.'), findsOneWidget);
      expect(selected(tester, 'app-turn'), {90});
      expect(board.turnOf(1), 90, reason: 'the cameras are read again');
      // The still turns too, and its frame stands upright: the camera
      // sends 4:3, so it shows 3:4.
      expect(tester.widget<TurnedPicture>(find.byType(TurnedPicture)).turn, 90);
      final frame = tester.getSize(
        find.ancestor(
          of: find.byType(TurnedPicture),
          matching: find.byType(AspectRatio),
        ),
      );
      expect(frame.width / frame.height, closeTo(3 / 4, 0.01));

      // Once the last message has gone, the next one shows.
      await tester.pump(const Duration(seconds: 5));
      await tester.pumpAndSettle();
      await tester.tap(segment('app-turn', '0°'));
      await tester.pumpAndSettle();
      expect(src.calls.last, 'turn 1 0');
      expect(
        find.text('The app shows the picture as the camera sends it.'),
        findsOneWidget,
      );
    });

    testWidgets('a turn in the app can be put back on a camera that turns', (
      tester,
    ) async {
      final (src, _) = await openSettings(
        tester,
        RotationSource(
          const CameraLens(
            rotate: 'OFF',
            rotateModes: ['OFF', 'ON'],
            degrees: [90, 180, 270],
          ),
          turn: 270,
        ),
      );
      expect(find.byKey(const ValueKey('rotation')), findsOneWidget);
      expect(selected(tester, 'app-turn'), {270});
      await tester.tap(segment('app-turn', '0°'));
      await tester.pumpAndSettle();
      expect(src.calls, ['turn 1 0']);
      expect(find.byKey(const ValueKey('app-turn')), findsNothing);
    });

    testWidgets('settings that can\'t be read still offer turning in the app', (
      tester,
    ) async {
      final (src, _) = await openSettings(
        tester,
        RotationSource(const CameraLens())..broken = true,
      );
      expect(find.textContaining('Could not read the camera:'), findsOneWidget);
      expect(
        find.text('Could not read the camera\'s rotation.'),
        findsOneWidget,
      );
      await tester.tap(segment('app-turn', '180°'));
      await tester.pumpAndSettle();
      expect(src.calls, ['turn 1 180']);
    });

    testWidgets('a camera that only turns upside down is turned on its '
        'side in the app', (tester) async {
      // ON without a list of angles: the camera offers 180° alone.
      final (src, board) = await openSettings(
        tester,
        RotationSource(
          CameraLens.fromJson({
            'rotate': 'OFF',
            'rotate_modes': ['OFF', 'ON'],
          }),
        ),
      );
      expect(segment('rotation', '180°'), findsOneWidget);
      expect(segment('rotation', '90°'), findsNothing);
      expect(segment('rotation', '270°'), findsNothing);
      for (final s in ['0°', '90°', '180°', '270°']) {
        expect(segment('app-turn', s), findsOneWidget, reason: s);
      }
      expect(find.text('$appNote $appNoteMore'), findsOneWidget);

      await tester.tap(segment('app-turn', '90°'));
      await tester.pumpAndSettle();
      expect(src.calls, ['turn 1 90']);
      expect(board.turnOf(1), 90);
      // The camera can still turn it upside down as well.
      await tester.pump(const Duration(seconds: 5));
      await tester.pumpAndSettle();
      await tester.tap(segment('rotation', '180°'));
      await tester.pumpAndSettle();
      expect(src.calls, ['turn 1 90', 'rotate ON 180']);
      expect(selected(tester, 'rotation'), {180});
      expect(selected(tester, 'app-turn'), {90});
    });

    testWidgets('one that turns all but 270° offers the app too', (
      tester,
    ) async {
      await openSettings(
        tester,
        RotationSource(
          const CameraLens(
            rotate: 'OFF',
            rotateModes: ['OFF', 'ON'],
            degrees: [90, 180],
          ),
        ),
      );
      expect(segment('rotation', '90°'), findsOneWidget);
      expect(segment('app-turn', '270°'), findsOneWidget);
    });

    for (final (what, privacy, analytics) in [
      ('privacy zones', const Privacy(zones: [window]), null),
      ('motion zones', null, const Analytics(motion: true, zones: [window])),
      (
        'analytics rules',
        null,
        const Analytics(
          objects: true,
          rules: [AnalyticsRule(type: 'line_crossing')],
        ),
      ),
    ]) {
      testWidgets('turning on the camera says to check its $what', (
        tester,
      ) async {
        final (src, _) = await openSettings(
          tester,
          RotationSource(
            const CameraLens(
              rotate: 'OFF',
              rotateModes: ['OFF', 'ON'],
              degrees: [90, 180, 270],
            ),
            privacy: privacy,
            analytics: analytics,
          ),
        );
        // Said beside the choice, with an icon, before turning...
        expect(find.text(zonesText), findsOneWidget);
        expect(
          find.descendant(
            of: find.ancestor(
              of: find.text(zonesText),
              matching: find.byType(Row),
            ),
            matching: find.byIcon(Icons.warning_amber_outlined),
          ),
          findsOneWidget,
        );
        // ...and again once turned.
        await tester.tap(segment('rotation', '90°'));
        await tester.pumpAndSettle();
        expect(src.calls, ['rotate ON 90']);
        expect(
          find.text('The picture is turned 90°. Check its zones and lines.'),
          findsOneWidget,
        );
      });
    }

    testWidgets('a camera without zones is turned without a warning', (
      tester,
    ) async {
      await openSettings(
        tester,
        RotationSource(
          const CameraLens(
            rotate: 'OFF',
            rotateModes: ['OFF', 'ON'],
            degrees: [90, 180, 270],
          ),
          analytics: const Analytics(motion: true),
        ),
      );
      expect(find.text(zonesText), findsNothing);
      await tester.tap(segment('rotation', '90°'));
      await tester.pumpAndSettle();
      expect(find.text('The picture is turned 90°.'), findsOneWidget);
    });

    testWidgets('the editors follow a turn made on the same page', (
      tester,
    ) async {
      final (_, board) = await openSettings(
        tester,
        RotationSource(
          const CameraLens(rotateProblem: notOffered),
          analytics: const Analytics(motion: true),
        ),
      );
      Future<void> tab(String name) async {
        await tester.tap(find.byKey(ValueKey('camera-tab-$name')));
        await tester.pumpAndSettle();
      }

      /// Whether the editor [open] shows says the picture is not turned.
      Future<bool> notes(Finder open) async {
        await tester.tap(open);
        await tester.pumpAndSettle();
        final said = find.text(UnturnedNote.text).evaluate().isNotEmpty;
        await tester.tap(find.text('Cancel'));
        await tester.pumpAndSettle();
        return said;
      }

      final privacy = find.byKey(const ValueKey('privacy-zones'));
      final zones = find.text('Draw zones');
      await tab('privacy');
      expect(await notes(privacy), isFalse);

      await tab('image');
      await tester.tap(segment('app-turn', '90°'));
      await tester.pumpAndSettle();
      expect(board.turnOf(1), 90);
      await tester.pump(const Duration(seconds: 5));
      await tester.pumpAndSettle();
      await tab('privacy');
      expect(await notes(privacy), isTrue);
      await tab('analytics');
      expect(await notes(zones), isTrue);

      // Back to 0°: no note.
      await tab('image');
      await tester.tap(segment('app-turn', '0°'));
      await tester.pumpAndSettle();
      await tester.pump(const Duration(seconds: 5));
      await tester.pumpAndSettle();
      await tab('privacy');
      expect(await notes(privacy), isFalse);
      await tab('analytics');
      expect(await notes(zones), isFalse);
    });

    test('settings without a lens could not read it', () {
      // The server leaves the lens out when it can't read it at all.
      final s = CameraDeviceSettings.fromJson({
        'picture_error': 'the camera did not give its picture settings',
        'streams_error': 'the camera did not give its stream settings',
      });
      expect(s.lens.rotateProblem, 'Could not read the camera\'s rotation.');
      expect(s.lens.offersRotation, isFalse);
      // An older server's lens, without rotate_problem, offers none.
      final old = CameraDeviceSettings.fromJson({
        'lens': {'focus_move': 'continuous'},
      });
      expect(old.lens.rotateProblem, isEmpty);
    });

    testWidgets('a camera that can\'t be reached says so, not that it has '
        'no rotation', (tester) async {
      final lens = CameraDeviceSettings.fromJson({
        'picture_error': 'the camera did not give its picture settings',
      }).lens;
      await openSettings(tester, RotationSource(lens));
      expect(
        find.text('Could not read the camera\'s rotation.'),
        findsOneWidget,
      );
      expect(find.text(notOffered), findsNothing);
      expect(find.byKey(const ValueKey('app-turn')), findsOneWidget);
    });

    testWidgets('an older server says it can\'t turn pictures in the app', (
      tester,
    ) async {
      final (src, _) = await openSettings(
        tester,
        RotationSource(
          const CameraLens(rotateProblem: notOffered),
          serverTurns: false,
        ),
      );
      expect(find.text(olderText), findsOneWidget);
      expect(find.byKey(const ValueKey('app-turn')), findsNothing);
      expect(src.calls, isEmpty);
    });

    testWidgets('a turn the server doesn\'t know says it is too old', (
      tester,
    ) async {
      final (src, _) = await openSettings(
        tester,
        RotationSource(const CameraLens(rotateProblem: notOffered))
          ..noTurn = true,
      );
      await tester.tap(segment('app-turn', '90°'));
      await tester.pumpAndSettle();
      expect(src.calls, ['turn 1 90']);
      expect(find.text(olderText), findsOneWidget);
      expect(find.textContaining('404'), findsNothing);
      expect(selected(tester, 'app-turn'), {0});
    });

    testWidgets('the General tab says where rotation is', (tester) async {
      await openSettings(
        tester,
        RotationSource(const CameraLens(), turn: 90),
        tab: CameraSettingsTab.general,
      );
      expect(
        find.text(
          'The app turns the picture 90°. Change it under Image and '
          'rotation.',
        ),
        findsOneWidget,
      );
      await tester.tap(find.byKey(const ValueKey('rotation-link')));
      await tester.pumpAndSettle();
      expect(selected(tester, 'app-turn'), {90});
    });

    for (final (size, what) in [
      (const Size(1500, 950), 'desktop'),
      (const Size(420, 900), 'phone'),
    ]) {
      for (final (lens, which) in [
        (
          const CameraLens(
            rotate: 'OFF',
            rotateModes: ['OFF', 'ON', 'AUTO'],
            degrees: [90, 180, 270],
            rotateReboot: true,
          ),
          'can turn',
        ),
        (
          const CameraLens(
            rotateProblem:
                'Could not read the camera\'s rotation: the camera did not '
                'answer in time.',
          ),
          'can\'t turn',
        ),
      ]) {
        testWidgets('rotation fits at 200% text on a $what ($which)', (
          tester,
        ) async {
          tester.platformDispatcher.textScaleFactorTestValue = 2;
          addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
          // An overflow fails the test on its own.
          await openSettings(
            tester,
            RotationSource(lens, turn: 90),
            size: size,
          );
          final list = find
              .descendant(
                of: find.byKey(const ValueKey('picture-1')),
                matching: find.byType(Scrollable),
              )
              .first;
          // Each part of the section in turn, as the panel scrolls.
          for (final part in [
            find.text('Rotation'),
            find.text('Turn in the app'),
            find.byKey(const ValueKey('app-turn')),
            find.text(appNote),
          ]) {
            await tester.scrollUntilVisible(part, 100, scrollable: list);
            await tester.pumpAndSettle();
            expect(part, findsOneWidget);
          }
        });
      }
    }
  });

  group('editors draw on the camera\'s own picture', () {
    testWidgets('and say so for a turned camera', (tester) async {
      tester.view.physicalSize = const Size(1400, 1000);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        const MaterialApp(
          home: Scaffold(body: ZoneEditorDialog(zones: [], turned: true)),
        ),
      );
      expect(find.text(UnturnedNote.text), findsOneWidget);
      await tester.pumpWidget(
        const MaterialApp(
          home: Scaffold(body: ZoneEditorDialog(zones: [])),
        ),
      );
      expect(find.text(UnturnedNote.text), findsNothing);
    });
  });

  group('turned cameras where they are watched', () {
    testWidgets('clicking a turned picture points the camera at that spot', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(800, 450);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final ptz = FakePtz();
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: PtzVideo(
              cameraId: 1,
              source: ptz,
              pointing: true,
              turn: 90,
              child: const ColoredBox(color: Colors.black),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      // The 16:9 picture shows 9:16 in the middle: 253.125 wide from
      // 273.4375. Three quarters across and a quarter down as shown is a
      // quarter across and a quarter down on the camera's own picture.
      await tester.tapAt(const Offset(273.4375 + 0.75 * 253.125, 112.5));
      await tester.pump(const Duration(milliseconds: 1300));
      expect(ptz.calls, ['point 1 0.25 0.25 0.00 0.00 false']);
      // The bars beside the picture are not part of it.
      ptz.calls.clear();
      await tester.tapAt(const Offset(100, 225));
      await tester.pump(const Duration(milliseconds: 1300));
      expect(ptz.calls, isEmpty);
    });

    testWidgets('arrows move a turned camera the way they point', (
      tester,
    ) async {
      final ptz = FakePtz();
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(body: PtzPanel(source: ptz, cameraId: 1, turn: 90)),
        ),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byTooltip('Tilt up'));
      await tester.pump(const Duration(milliseconds: 500));
      // Up on a picture turned a quarter clockwise is the camera's left.
      expect(ptz.calls.first, 'move 1 -0.5 0.0 0.0');
    });

    testWidgets('a live tile turns its outlines and PTZ with the picture', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(1600, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await OverlayPrefs.instance.load();
      final src = OverlayFake();
      turnFront(src, 270);
      final board = Board(src);
      await board.refresh();
      addTearDown(board.dispose);
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: LiveCameraVideo(
              board: board,
              cameraId: 1,
              controls: FakePtz(),
              cover: true,
              video: const ColoredBox(color: Colors.black),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      final painter = tester
          .widgetList<CustomPaint>(find.byType(CustomPaint))
          .map((c) => c.painter)
          .whereType<BoxesPainter>()
          .single;
      expect(painter.turn, 270);
      expect(tester.widget<PtzVideo>(find.byType(PtzVideo)).turn, 270);
    });

    /// Live video of camera 1, turned [turn] with app-covered privacy
    /// zones, as the workspace builds it for a tile ([full] false) or a
    /// full view. Returns whether the player was told to contain the
    /// whole picture.
    Future<bool> live(
      WidgetTester tester,
      int turn, {
      bool full = false,
    }) async {
      tester.view.physicalSize = const Size(1600, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final src = FakeSource();
      turnFront(src, turn, privacy: const Privacy(zones: [window]));
      final board = Board(src);
      await board.refresh();
      addTearDown(board.dispose);
      late bool contain;
      await tester.pumpWidget(
        Directionality(
          textDirection: TextDirection.ltr,
          child: turnedLiveVideo(
            board,
            const StreamPath(
              cameraId: 1,
              role: 'hi',
              path: 'cam1_hi',
              width: 1920,
              height: 1080,
              encoding: 'H264',
            ),
            full,
            (c) {
              contain = c;
              return const ColoredBox(
                key: ValueKey('player'),
                color: Colors.black,
              );
            },
          ),
        ),
      );
      return contain;
    }

    /// The privacy cover, which must sit inside the turned picture.
    PrivacyOverlay cover(WidgetTester tester) {
      final inside = find.descendant(
        of: find.byType(RotatedBox),
        matching: find.byType(PrivacyOverlay),
      );
      expect(inside, findsOneWidget);
      return tester.widget<PrivacyOverlay>(inside);
    }

    testWidgets('live video turns on its side whole, privacy cover and all', (
      tester,
    ) async {
      final contain = await live(tester, 90);
      expect(tester.widget<TurnedPicture>(find.byType(TurnedPicture)).turn, 90);
      expect(
        tester.widget<RotatedBox>(find.byType(RotatedBox)).quarterTurns,
        1,
      );
      // A sideways picture fits inside even a tile that fills, and the
      // cover is placed the same way.
      expect(contain, isTrue);
      final c = cover(tester);
      expect(c.cover, isFalse);
      expect((c.videoWidth, c.videoHeight), (1920, 1080));
      expect(
        find.descendant(
          of: find.byType(RotatedBox),
          matching: find.byKey(const ValueKey('player')),
        ),
        findsOneWidget,
      );
      // The player keeps the camera's own shape, upright 9:16 on screen.
      expect(
        tester.getSize(find.byKey(const ValueKey('player'))),
        const Size(900, 506.25),
      );
    });

    testWidgets('live video upside down fills a tile, cover and all', (
      tester,
    ) async {
      expect(await live(tester, 270, full: true), isTrue);
      expect(cover(tester).cover, isFalse);

      expect(await live(tester, 180), isFalse);
      expect(
        tester.widget<TurnedPicture>(find.byType(TurnedPicture)).turn,
        180,
      );
      expect(cover(tester).cover, isTrue);

      expect(await live(tester, 0, full: true), isTrue);
      expect(tester.widget<TurnedPicture>(find.byType(TurnedPicture)).turn, 0);
      expect(cover(tester).cover, isFalse);
    });

    testWidgets('playback turns the recording and its privacy cover', (
      tester,
    ) async {
      // How PlaybackPage shows the recording around its player, which
      // needs the native video library and so isn't built in tests.
      await tester.pumpWidget(
        const Directionality(
          textDirection: TextDirection.ltr,
          child: TurnedVideo(
            turn: 270,
            width: 1280,
            height: 720,
            zones: [window],
            video: ColoredBox(key: ValueKey('player'), color: Colors.black),
          ),
        ),
      );
      expect(
        tester.widget<TurnedPicture>(find.byType(TurnedPicture)).turn,
        270,
      );
      expect(
        tester.widget<TurnedPicture>(find.byType(TurnedPicture)).aspect,
        1280 / 720,
      );
      final c = cover(tester);
      expect(c.cover, isFalse);
      expect(c.zones, [window]);
      // Without zones nothing covers it.
      await tester.pumpWidget(
        const Directionality(
          textDirection: TextDirection.ltr,
          child: TurnedVideo(
            turn: 90,
            width: 1280,
            height: 720,
            video: ColoredBox(color: Colors.black),
          ),
        ),
      );
      expect(find.byType(PrivacyOverlay), findsNothing);
    });

    testWidgets('search shows a turned camera\'s pictures turned', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(1200, 800);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final src = FakeSource();
      turnFront(src, 90);
      final board = Board(src);
      await board.refresh();
      addTearDown(board.dispose);
      final now = DateTime.now();
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: Scaffold(
            body: SearchPage(
              board: board,
              bookmarks: FakeBookmarks(const []),
              objects: FakeObjects([
                SeenObject(
                  id: 1,
                  cameraId: 1,
                  kind: 'person',
                  objectClass: 'person',
                  started: now.subtract(const Duration(minutes: 10)),
                  ended: now.subtract(const Duration(minutes: 9)),
                ),
                SeenObject(
                  id: 2,
                  cameraId: 2,
                  kind: 'vehicle',
                  objectClass: 'car',
                  started: now.subtract(const Duration(minutes: 20)),
                  ended: now.subtract(const Duration(minutes: 19)),
                ),
              ]),
              actions: const VmsActions(),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('People and vehicles'));
      await tester.pumpAndSettle();
      final turns = [
        for (final t in tester.widgetList<TurnedPicture>(
          find.byType(TurnedPicture),
        ))
          t.turn,
      ];
      // Camera 1's person turned, camera 2's car as it came.
      expect(turns, unorderedEquals([90, 0]));
      expect(
        find.descendant(
          of: find.byWidgetPredicate((w) => w is TurnedPicture && w.turn == 90),
          matching: find.byType(Image),
        ),
        findsOneWidget,
      );
    });
  });
}
