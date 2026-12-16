import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/camera_fields.dart';
import 'package:amax_vms/screens/camera_settings.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:amax_vms/ui/zones.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;
import 'rotation_test.dart' show png;

Camera _cam({
  Analytics? analytics,
  String mode = 'motion',
  int pre = 0,
  int post = 0,
}) => Camera(
  id: 1,
  name: 'Gate',
  manufacturer: '',
  model: '',
  streams: const [],
  recordMode: mode,
  preEventSeconds: pre,
  postEventSeconds: post,
  analytics: analytics,
);

Widget _host(Widget child, {double text = 1}) => MaterialApp(
  theme: buildTheme(Brightness.light),
  home: MediaQuery.withClampedTextScaling(
    minScaleFactor: text,
    maxScaleFactor: text,
    child: Scaffold(
      body: SingleChildScrollView(
        padding: const EdgeInsets.all(16),
        child: child,
      ),
    ),
  ),
);

/// A server that knows motion_seconds and detect_sensitivity, with a
/// camera that has motion and detection on.
class _TuningSource extends FakeSource {
  _TuningSource() {
    cams = [_cam(analytics: const Analytics(motion: true, objects: true))];
  }

  @override
  Future<MediaInfo> mediaInfo() async => const MediaInfo(
    available: true,
    objectDetection: true,
    analyticsIntervalMs: 1000,
  );
}

void main() {
  test('analytics read and write the new fields; older servers lack them', () {
    final old = Analytics.fromJson({'motion': true, 'sensitivity': 6});
    expect(old.tuning, isFalse);
    expect(old.motionSeconds, 0);
    expect(old.detectSensitivity, 0);
    final now = Analytics.fromJson({
      'motion': true,
      'motion_seconds': 5,
      'detect_sensitivity': 8,
    });
    expect(now.tuning, isTrue);
    expect(now.motionSeconds, 5);
    expect(now.detectSensitivity, 8);
    expect(now.toJson()['motion_seconds'], 5);
    expect(now.toJson()['detect_sensitivity'], 8);
    expect(MediaInfo.fromJson({'available': true}).analyticsIntervalMs, 0);
    expect(
      MediaInfo.fromJson({'available': true, 'analytics_interval_ms': 500})
          .analyticsIntervalMs,
      500,
    );
    expect(shortSeconds(10), '10 s');
    expect(shortSeconds(120), '2 min');
    expect(shortSeconds(90), '90 s');
  });

  testWidgets('one card sets motion and detection, and saves both', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(900, 1800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    var opened = 0;
    final d = CameraDraft.of(
      _cam(analytics: const Analytics(motion: true, objects: true)),
      objectDetection: true,
      analyticsTuning: true,
      analyticsIntervalMs: 1000,
    );
    await tester.pumpWidget(
      _host(CameraAnalyticsFields(draft: d, onOpenRecording: () => opened++)),
    );
    expect(find.text('Motion and object detection'), findsOneWidget);
    expect(find.byKey(const ValueKey('zone-preview')), findsOneWidget);
    expect(find.text('No zones: the whole picture counts.'), findsOneWidget);
    expect(find.text('Look for'), findsOneWidget);
    expect(
      find.text('Sensitivity: how much a spot must change'),
      findsOneWidget,
    );
    expect(find.text('Detection sensitivity: 5 of 10'), findsOneWidget);
    expect(
      find.text(
        'Higher finds more people and vehicles, and more false events.',
      ),
      findsOneWidget,
    );
    expect(find.text('Movement must last'), findsOneWidget);
    // Left at 0, the server's 2 pictures in a row, a second apart.
    expect(find.text('Default (about 2 s)'), findsOneWidget);
    expect(
      find.text('Shorter catches more. Longer ignores flicker and rain.'),
      findsOneWidget,
    );
    expect(
      find.text(
        'Keeps 10 s before and 30 s after each event. Shown in blue either '
        'side of red on the timeline.',
      ),
      findsOneWidget,
    );
    await tester.tap(find.byKey(const ValueKey('kept-change')));
    expect(opened, 1);

    // Unchanged, the defaults go back as 0.
    var a = d.toEdit()!.analytics!;
    expect(a.motionSeconds, 0);
    expect(a.detectSensitivity, 0);

    await tester.tap(find.byKey(const ValueKey('motion-seconds')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('5 seconds').last);
    await tester.pumpAndSettle();
    final slider = find.descendant(
      of: find.byKey(const ValueKey('detect-sensitivity')),
      matching: find.byType(Slider),
    );
    await tester.drag(slider, const Offset(1000, 0));
    await tester.pumpAndSettle();
    expect(find.text('Detection sensitivity: 10 of 10'), findsOneWidget);
    a = d.toEdit()!.analytics!;
    expect(a.motionSeconds, 5);
    expect(a.detectSensitivity, 10);
    expect(a.toJson()['motion_seconds'], 5);
    expect(a.toJson()['detect_sensitivity'], 10);
    expect(a.sensitivity, 5);
  });

  testWidgets('a value not offered is kept, and the line follows recording', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(900, 1600);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final d = CameraDraft.of(
      _cam(
        analytics: Analytics.fromJson({
          'motion': true,
          'motion_seconds': 4,
          'detect_sensitivity': 0,
        }),
        pre: 15,
        post: 120,
      ),
    );
    await tester.pumpWidget(_host(CameraAnalyticsFields(draft: d)));
    // Recording is set just above in the compact dialog: no Change.
    expect(find.byKey(const ValueKey('kept-change')), findsNothing);
    expect(find.text('4 seconds'), findsOneWidget);
    expect(
      find.textContaining('Keeps 15 s before and 2 min after each event.'),
      findsOneWidget,
    );
    // Detection is off: no detection sensitivity.
    expect(find.byKey(const ValueKey('detect-sensitivity')), findsNothing);
    expect(d.toEdit()!.analytics!.motionSeconds, 4);

    d.update(() => d.recordMode = RecordMode.continuous);
    await tester.pump();
    expect(
      find.text('Records all the time. Events show in red on the timeline.'),
      findsOneWidget,
    );
    d.update(() => d.recording = false);
    await tester.pump();
    expect(
      find.text('Not recording, so no video is kept around events.'),
      findsOneWidget,
    );
  });

  testWidgets('an older server shows what it can set, and says so', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(900, 1600);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final d = CameraDraft.of(
      _cam(analytics: const Analytics(motion: true, objects: true)),
      objectDetection: true,
    );
    await tester.pumpWidget(_host(CameraAnalyticsFields(draft: d)));
    expect(find.text('Motion sensitivity: 5 of 10'), findsOneWidget);
    expect(find.byKey(const ValueKey('detect-sensitivity')), findsNothing);
    expect(find.byKey(const ValueKey('motion-seconds')), findsNothing);
    expect(find.textContaining('This server is older.'), findsOneWidget);
    // The camera's own analytics say a newer server knows them.
    final known = CameraDraft.of(
      _cam(
        analytics: Analytics.fromJson({
          'motion': true,
          'objects': true,
          'motion_seconds': 0,
          'detect_sensitivity': 0,
        }),
      ),
      objectDetection: true,
    );
    expect(known.tuning, isTrue);
  });

  testWidgets('the card has screen-reader labels and fits 200% text', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(390, 2400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final handle = tester.ensureSemantics();
    final d = CameraDraft.of(
      _cam(
        analytics: const Analytics(
          motion: true,
          objects: true,
          zones: [
            Zone(
              name: 'Yard',
              points: [Offset(0, 0), Offset(1, 0), Offset(1, 1)],
            ),
          ],
        ),
      ),
      objectDetection: true,
      analyticsTuning: true,
    );
    await tester.pumpWidget(
      _host(CameraAnalyticsFields(draft: d, onOpenRecording: () {}), text: 2),
    );
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
    expect(
      find.bySemanticsLabel('Camera picture with 1 zone. Tap to change them.'),
      findsOneWidget,
    );
    expect(
      find.bySemanticsLabel('Sensitivity: how much a spot must change'),
      findsOneWidget,
    );
    expect(find.bySemanticsLabel('Detection sensitivity'), findsOneWidget);
    expect(
      find.bySemanticsLabel('Change the video kept around events'),
      findsOneWidget,
    );
    handle.dispose();
  });

  testWidgets('a tap on the picture opens the zone editor', (tester) async {
    tester.view.physicalSize = const Size(1400, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final d = CameraDraft.of(_cam(analytics: const Analytics(motion: true)));
    await tester.pumpWidget(_host(CameraAnalyticsFields(draft: d)));
    await tester.tap(find.byKey(const ValueKey('zone-preview')));
    await tester.pumpAndSettle();
    expect(find.byType(ZoneEditorDialog), findsOneWidget);
    expect(find.text('Analytics zones'), findsOneWidget);
  });

  testWidgets('Change on the settings page opens the Recording tab', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1300, 1600);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final b = Board(_TuningSource());
    await b.refresh();
    CameraEdit? saved;
    await tester.pumpWidget(
      MaterialApp(
        home: CameraSettingsPage(
          board: b,
          cameraId: 1,
          initialTab: CameraSettingsTab.analytics,
          actions: VmsActions(
            editCamera: (c, e, {password = '', code = ''}) async => saved = e,
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Detection sensitivity: 5 of 10'), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('motion-seconds')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('3 seconds').last);
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('kept-change')));
    await tester.pumpAndSettle();
    expect(find.text('Keep before'), findsOneWidget);
    await tester.tap(find.text('Save changes'));
    await tester.pumpAndSettle();
    expect(saved?.analytics?.motionSeconds, 3);
  });

  test('the default wait follows the analytics interval', () {
    expect(
      CameraAnalyticsFields.defaultMotionWait(1000),
      'Default (about 2 s)',
    );
    expect(CameraAnalyticsFields.defaultMotionWait(500), 'Default (about 1 s)');
    expect(
      CameraAnalyticsFields.defaultMotionWait(200),
      'Default (about 0.4 s)',
    );
    expect(CameraAnalyticsFields.defaultMotionWait(0), 'Default');
  });

  testWidgets('a camera left at 0 says the real wait, and 2 seconds saves', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(900, 1600);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final d = CameraDraft.of(
      _cam(analytics: const Analytics(motion: true)),
      analyticsTuning: true,
      analyticsIntervalMs: 200,
    );
    await tester.pumpWidget(_host(CameraAnalyticsFields(draft: d)));
    expect(find.text('Default (about 0.4 s)'), findsOneWidget);
    expect(find.text('2 seconds'), findsNothing);
    await tester.tap(find.byKey(const ValueKey('motion-seconds')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('2 seconds').last);
    await tester.pumpAndSettle();
    expect(d.dirty, isTrue);
    expect(d.toEdit()!.analytics!.motionSeconds, 2);
    // And back to the default saves 0.
    await tester.tap(find.byKey(const ValueKey('motion-seconds')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Default (about 0.4 s)').last);
    await tester.pumpAndSettle();
    expect(d.toEdit()!.analytics!.motionSeconds, 0);
  });

  testWidgets('recording on detections says motion alone is not kept', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(900, 1600);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final d = CameraDraft.of(
      _cam(
        analytics: const Analytics(motion: true),
        mode: RecordMode.detections,
        pre: 5,
        post: 45,
      ),
    );
    await tester.pumpWidget(_host(CameraAnalyticsFields(draft: d)));
    expect(
      find.text(
        'Keeps 5 s before and 45 s after each person, vehicle or other '
        'detection, and each alarm. Motion alone isn\'t kept.',
      ),
      findsOneWidget,
    );
    expect(find.textContaining('either side of red'), findsNothing);
    d.update(() => d.recordMode = RecordMode.motion);
    await tester.pump();
    expect(
      find.text(
        'Keeps 5 s before and 45 s after each event. Shown in blue either '
        'side of red on the timeline.',
      ),
      findsOneWidget,
    );
  });

  testWidgets('each zone editor open takes a new picture; so does the '
      'preview', (tester) async {
    tester.view.physicalSize = const Size(1400, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    var shots = 0;
    final d = CameraDraft.of(
      _cam(analytics: const Analytics(motion: true)),
      picture: () async {
        shots++;
        return png;
      },
    );
    await tester.pumpWidget(_host(CameraAnalyticsFields(draft: d)));
    await tester.pumpAndSettle();
    expect(shots, 1, reason: 'the preview');
    // The preview keeps its picture while the draft changes.
    d.update(() => d.sensitivity = 7);
    await tester.pumpAndSettle();
    expect(shots, 1);
    for (final n in [2, 3]) {
      await tester.tap(find.text('Draw zones'));
      await tester.pumpAndSettle();
      expect(find.byType(ZoneEditorDialog), findsOneWidget);
      expect(shots, n, reason: 'open $n takes a new picture');
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      // The preview shows the editor's picture, not another one.
      expect(shots, n);
    }
    // Forgotten, as when Motion and AI is shown again: a new one.
    d.forgetPicture();
    expect(await d.loadPicture(), png);
    expect(shots, 4);
  });

  // The camera may have turned its picture on Image and rotation
  // meanwhile.
  testWidgets('Motion and AI shown again takes a new picture', (tester) async {
    tester.view.physicalSize = const Size(1300, 1600);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final b = Board(_TuningSource());
    await b.refresh();
    var shots = 0;
    await tester.pumpWidget(
      MaterialApp(
        home: CameraSettingsPage(
          board: b,
          cameraId: 1,
          initialTab: CameraSettingsTab.analytics,
          actions: VmsActions(
            editCamera: (c, e, {password = '', code = ''}) async {},
            snapshot: (c) async {
              shots++;
              return png;
            },
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(shots, 1);
    await tester.tap(find.text('General').first);
    await tester.pumpAndSettle();
    final before = shots;
    await tester.tap(find.text('Motion and AI').first);
    await tester.pumpAndSettle();
    expect(shots, before + 1, reason: 'a new picture for the preview');
    // Changes on the tab keep it.
    await tester.tap(find.byKey(const ValueKey('motion-seconds')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('3 seconds').last);
    await tester.pumpAndSettle();
    expect(shots, before + 1);
  });

  group('zone editor zoom', () {
    Future<List<Zone>? Function()> open(WidgetTester tester) async {
      tester.view.physicalSize = const Size(1400, 1200);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      List<Zone>? result;
      await tester.pumpWidget(
        MaterialApp(
          home: Builder(
            builder: (context) => TextButton(
              onPressed: () async => result = await showDialog<List<Zone>>(
                context: context,
                builder: (_) => const ZoneEditorDialog(zones: []),
              ),
              child: const Text('open'),
            ),
          ),
        ),
      );
      await tester.tap(find.text('open'));
      await tester.pumpAndSettle();
      return () => result;
    }

    Rect area(WidgetTester tester) =>
        tester.getRect(find.byKey(const ValueKey('zone-area')));

    Future<void> tapAt(WidgetTester tester, double x, double y) async {
      final r = area(tester);
      await tester.tapAt(Offset(r.left + r.width * x, r.top + r.height * y));
      await tester.pump(const Duration(milliseconds: 600));
    }

    bool on(WidgetTester tester, String key) =>
        tester.widget<IconButton>(find.byKey(ValueKey(key))).onPressed != null;

    testWidgets('buttons have tooltips and zoom about the middle', (
      tester,
    ) async {
      final result = await open(tester);
      expect(find.byTooltip('Zoom in'), findsOneWidget);
      expect(find.byTooltip('Zoom out'), findsOneWidget);
      expect(find.byTooltip('Fit'), findsOneWidget);
      expect(on(tester, 'zone-zoom-in'), isTrue);
      expect(on(tester, 'zone-zoom-out'), isFalse);
      expect(on(tester, 'zone-zoom-fit'), isFalse);
      expect(find.text('Not zoomed'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('zone-zoom-in')));
      await tester.pump();
      expect(find.textContaining('Zoomed 1.5 times'), findsOneWidget);
      expect(on(tester, 'zone-zoom-out'), isTrue);
      // Zoomed 1.5 times about the middle, a quarter of the way across
      // the area is a third of the way across the picture.
      await tapAt(tester, 0.25, 0.25);
      await tapAt(tester, 0.75, 0.25);
      await tapAt(tester, 0.5, 0.75);
      await tester.tap(find.text('Done'));
      await tester.pumpAndSettle();
      final pts = result()!.single.points;
      expect(pts[0].dx, closeTo(1 / 3, 0.01));
      expect(pts[0].dy, closeTo(1 / 3, 0.01));
      expect(pts[1].dx, closeTo(2 / 3, 0.01));
      expect(pts[2].dy, closeTo(2 / 3, 0.01));
    });

    testWidgets('zoom stops at 4 times; Fit shows the whole picture', (
      tester,
    ) async {
      final result = await open(tester);
      for (var i = 0; i < 6; i++) {
        if (on(tester, 'zone-zoom-in')) {
          await tester.tap(find.byKey(const ValueKey('zone-zoom-in')));
          await tester.pump();
        }
      }
      expect(find.textContaining('Zoomed 4.0 times'), findsOneWidget);
      expect(on(tester, 'zone-zoom-in'), isFalse);
      await tester.tap(find.byKey(const ValueKey('zone-zoom-fit')));
      await tester.pump();
      expect(find.text('Not zoomed'), findsOneWidget);
      await tapAt(tester, 0.1, 0.1);
      await tapAt(tester, 0.9, 0.1);
      await tapAt(tester, 0.5, 0.9);
      await tester.tap(find.text('Done'));
      await tester.pumpAndSettle();
      expect(result()!.single.points.first.dx, closeTo(0.1, 0.01));
    });

    testWidgets('zoomed in, a drag away from the corners moves the picture', (
      tester,
    ) async {
      final result = await open(tester);
      await tester.tap(find.byKey(const ValueKey('zone-zoom-in')));
      await tester.pump();
      await tester.tap(find.byKey(const ValueKey('zone-zoom-in')));
      await tester.pump(); // 2.25 times, the middle in the middle
      // Drag the picture as far right and down as it goes: its top left
      // is then at the area's top left.
      final r = area(tester);
      await tester.dragFrom(r.center, const Offset(2000, 2000));
      await tester.pump(const Duration(milliseconds: 600));
      await tapAt(tester, 0.45, 0.45);
      await tapAt(tester, 0.9, 0.45);
      await tapAt(tester, 0.45, 0.9);
      await tester.tap(find.text('Done'));
      await tester.pumpAndSettle();
      final p = result()!.single.points.first;
      expect(p.dx, closeTo(0.2, 0.01));
      expect(p.dy, closeTo(0.2, 0.01));
    });
  });
}
