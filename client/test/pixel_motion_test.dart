import 'dart:async';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/fleet.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/camera_fields.dart';
import 'package:amax_vms/screens/motion_now.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/zones.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;

/// A newer server's previews, by its own camera ids.
class _PreviewSource extends FakeSource implements MotionPreviewSource {
  final asked = <String>[];

  @override
  Future<MotionLevel> startMotionPreview(int cameraId, Analytics draft) async {
    asked.add('start $cameraId ${draft.threshold}');
    return const MotionLevel(running: true);
  }

  @override
  Future<MotionLevel> motionPreview(int cameraId) async {
    asked.add('read $cameraId');
    return const MotionLevel(running: true);
  }

  @override
  Future<void> stopMotionPreview(int cameraId) async =>
      asked.add('stop $cameraId');
}

Camera _cam({Analytics? analytics}) => Camera(
  id: 1,
  name: 'Gate',
  manufacturer: '',
  model: '',
  streams: const [],
  recordMode: 'motion',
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

const _square = [Offset(0.1, 0.1), Offset(0.4, 0.1), Offset(0.4, 0.4)];

/// A server's motion preview: records what was asked, and answers with
/// [level] (or throws [error]).
class _Preview {
  final started = <Analytics>[];
  int reads = 0, stops = 0;
  MotionLevel level = const MotionLevel(
    level: 0.004,
    need: 0.008,
    running: true,
    pictures: 3,
  );
  Object? error;

  /// When set, a start waits for it, as a slow server.
  Completer<void>? gate;

  MotionPreviewer get api => (
    start: (a) async {
      await gate?.future;
      if (error != null) throw error!;
      started.add(a);
      return MotionLevel(need: level.need, running: true);
    },
    read: () async {
      reads++;
      if (error != null) throw error!;
      return level;
    },
    stop: () async => stops++,
  );
}

CameraDraft _draft({Analytics? analytics, _Preview? preview}) => CameraDraft.of(
  _cam(analytics: analytics ?? const Analytics(motion: true)),
  analyticsTuning: true,
  analyticsIntervalMs: 1000,
  motionPreview: preview?.api,
);

void main() {
  test('analytics read threshold and areas to ignore; older JSON has none', () {
    final old = Analytics.fromJson({'motion': true, 'sensitivity': 7});
    expect(old.threshold, 0);
    expect(old.ignoreZones, isEmpty);
    expect(old.effectiveThreshold, 4);
    // A newer server sends null for a camera saved before.
    expect(
      Analytics.fromJson({'motion': true, 'ignore_zones': null}).ignoreZones,
      isEmpty,
    );
    final now = Analytics.fromJson({
      'motion': true,
      'threshold': 8,
      'ignore_zones': [
        {
          'name': 'Tree',
          'points': [
            [0, 0],
            [0.2, 0],
            [0.2, 0.2],
          ],
        },
      ],
    });
    expect(now.threshold, 8);
    expect(now.effectiveThreshold, 8);
    expect(now.ignoreZones.single.name, 'Tree');
    final j = now.toJson();
    expect(j['threshold'], 8);
    expect((j['ignore_zones'] as List).single['name'], 'Tree');
    expect(followedThreshold(0, 5), 6);
    expect(followedThreshold(0, 0), 6);
    expect(followedThreshold(0, 10), 1);
    expect(followedThreshold(3, 10), 3);
  });

  test(
    'a fleet sends previews to the camera\'s server; older ones say so',
    () async {
      final newer = _PreviewSource();
      final fleet = FleetSource([
        FleetSite(slot: 0, name: 'Home', source: FakeSource(), offset: 0),
        FleetSite(
          slot: 3,
          name: 'Depot',
          source: newer,
          offset: 3 * siteStride,
        ),
      ]);
      await fleet.startMotionPreview(
        3 * siteStride + 2,
        const Analytics(threshold: 4),
      );
      await fleet.motionPreview(3 * siteStride + 2);
      await fleet.stopMotionPreview(3 * siteStride + 2);
      expect(newer.asked, ['start 2 4', 'read 2', 'stop 2']);
      expect(
        () => fleet.startMotionPreview(1, const Analytics()),
        throwsA(isA<NotOnServer>()),
      );
    },
  );

  test('motion levels, percentages and the meter scale', () {
    final m = MotionLevel.fromJson({
      'level': 0.012,
      'need': 0.009,
      'active': true,
      'box': [0.1, 0.2, 0.3, 0.4],
      'running': true,
      'pictures': 4,
      'until': '2026-12-16T12:02:00Z',
    });
    expect(m.moving, isTrue);
    expect(m.box, const Rect.fromLTRB(0.1, 0.2, 0.3, 0.4));
    expect(m.until, isNotNull);
    expect(m.error, isNull);
    expect(
      MotionLevel.fromJson({'error': 'the camera did not send a picture'})
          .error,
      'the camera did not send a picture',
    );
    expect(const MotionLevel().moving, isFalse);
    expect(percentText(0), '0%');
    expect(percentText(0.004), '0.4%');
    expect(percentText(0.0005), '0.05%');
    expect(percentText(0.25), '25%');
    expect(meterPosition(0), closeTo(0, 1e-9));
    expect(meterPosition(0.0001), closeTo(0, 1e-9));
    expect(meterPosition(0.01), closeTo(0.5, 1e-9));
    expect(meterPosition(1), closeTo(1, 1e-9));
    expect(meterPosition(0.008), greaterThan(meterPosition(0.004)));
  });

  testWidgets('the meter says Still or Motion, with the numbers', (
    tester,
  ) async {
    final handle = tester.ensureSemantics();
    await tester.pumpWidget(
      _host(
        const MotionMeter(
          level: MotionLevel(level: 0.004, need: 0.008, pictures: 3),
          wholePicture: false,
        ),
      ),
    );
    expect(find.text('Still'), findsOneWidget);
    expect(find.byIcon(Icons.pause_circle_outline), findsOneWidget);
    expect(
      find.text('Motion now: 0.4% of the zones changed. Needs 0.8%.'),
      findsOneWidget,
    );
    expect(find.text('Enough change from here'), findsOneWidget);
    expect(
      find.bySemanticsLabel(
        'Still. Motion now: 0.4% of the zones changed. Needs 0.8%.',
      ),
      findsOneWidget,
    );
    await tester.pumpWidget(
      _host(
        const MotionMeter(
          level: MotionLevel(
            level: 0.02,
            need: 0.008,
            active: true,
            pictures: 3,
          ),
        ),
      ),
    );
    expect(find.text('Motion'), findsOneWidget);
    expect(find.byIcon(Icons.directions_run), findsOneWidget);
    expect(
      find.text('Motion now: 2.0% of the picture changed. Needs 0.8%.'),
      findsOneWidget,
    );
    // Enough has changed, but movement must last longer before it is
    // motion: the server says it isn't yet.
    await tester.pumpWidget(
      _host(
        const MotionMeter(
          level: MotionLevel(level: 0.02, need: 0.01, pictures: 5),
        ),
      ),
    );
    expect(find.text('Motion'), findsNothing);
    expect(find.text('Changing'), findsOneWidget);
    expect(
      find.bySemanticsLabel(
        'Changing, not motion yet. Motion now: 2.0% of the picture changed. '
        'Needs 1.0%.',
      ),
      findsOneWidget,
    );
    // Movement has stopped, but the event the settings start is still
    // on.
    await tester.pumpWidget(
      _host(
        const MotionMeter(
          level: MotionLevel(level: 0, need: 0.01, active: true, pictures: 9),
        ),
      ),
    );
    expect(find.text('Motion'), findsOneWidget);
    expect(find.text('Still'), findsNothing);
    handle.dispose();
  });

  testWidgets('the arrow under the meter points at the tick', (tester) async {
    tester.view.physicalSize = const Size(800, 600);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    for (final text in [1.0, 2.0]) {
      for (final need in [0.0075, 0.3]) {
        await tester.pumpWidget(
          _host(
            MotionMeter(
              level: MotionLevel(level: 0.004, need: need, pictures: 3),
            ),
            text: text,
          ),
        );
        final bar = tester.getRect(find.byKey(const ValueKey('motion-meter')));
        final tick = bar.left + bar.width * meterPosition(need);
        final arrow = tester
            .getCenter(find.byKey(const ValueKey('motion-meter-arrow')))
            .dx;
        expect(
          (arrow - tick).abs(),
          lessThan(1),
          reason: 'need $need at text ${text}x: tick $tick, arrow $arrow',
        );
        // The words stay beside it, on the side with room, and fit.
        final words = tester.getRect(find.text('Enough change from here'));
        expect(words.left, greaterThanOrEqualTo(bar.left - 0.5));
        expect(words.right, lessThanOrEqualTo(bar.right + 0.5));
        if (meterPosition(need) > 0.5) {
          expect(words.right, lessThanOrEqualTo(arrow));
        } else {
          expect(words.left, greaterThanOrEqualTo(arrow));
        }
      }
    }
    expect(tester.takeException(), isNull);
  });

  testWidgets('two sliders: sensitivity, and a threshold that follows it', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(900, 1800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final d = _draft();
    await tester.pumpWidget(_host(CameraAnalyticsFields(draft: d)));
    expect(
      find.text('Sensitivity: how much a spot must change'),
      findsOneWidget,
    );
    expect(
      find.text('Threshold: how much of the zones must change'),
      findsOneWidget,
    );
    // Left at 0, the threshold follows sensitivity 5 as 6.
    expect(find.text('6 of 10'), findsOneWidget);
    expect(find.textContaining('Follows the sensitivity'), findsOneWidget);
    final slider = find.descendant(
      of: find.byKey(const ValueKey('motion-threshold')),
      matching: find.byType(Slider),
    );
    tester.widget<Slider>(slider).onChanged!(9);
    await tester.pump();
    expect(d.threshold, 9);
    expect(find.textContaining('Follows the sensitivity'), findsNothing);
    final a = d.toEdit()!.analytics!;
    expect(a.threshold, 9);
    expect(a.toJson()['ignore_zones'], isEmpty);
    // No preview on this server connection: no meter.
    expect(find.byKey(const ValueKey('motion-now')), findsNothing);
  });

  testWidgets('Motion now runs a preview with the draft and reads it', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(900, 2000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final p = _Preview();
    final d = _draft(
      analytics: const Analytics(
        motion: true,
        zones: [Zone(name: 'Gate', points: _square)],
      ),
      preview: p,
    );
    await tester.pumpWidget(_host(CameraAnalyticsFields(draft: d)));
    await tester.pump();
    expect(p.started, hasLength(1));
    expect(find.text('Waiting for pictures from the camera.'), findsOneWidget);
    // Once a second.
    await tester.pump(const Duration(seconds: 1));
    expect(p.reads, 1);
    expect(
      find.text('Motion now: 0.4% of the zones changed. Needs 0.8%.'),
      findsOneWidget,
    );
    expect(find.text('Still'), findsOneWidget);
    await tester.pump(const Duration(seconds: 1));
    expect(p.reads, 2);

    // A change starts it again, a moment later, with the new settings.
    d.update(() => d.threshold = 3);
    await tester.pump();
    expect(p.started, hasLength(1));
    await tester.pump(const Duration(milliseconds: 700));
    expect(p.started, hasLength(2));
    expect(p.started.last.threshold, 3);
    expect(p.started.last.zones.single.name, 'Gate');

    p.level = const MotionLevel(
      level: 0.02,
      need: 0.0045,
      active: true,
      running: true,
      pictures: 9,
    );
    await tester.pump(const Duration(seconds: 1));
    expect(find.text('Motion'), findsOneWidget);

    // After 2 minutes it stops, and can be watched again.
    p.level = const MotionLevel(level: 0, need: 0.0045, pictures: 120);
    await tester.pump(const Duration(seconds: 1));
    expect(find.text('Stopped after 2 minutes.'), findsOneWidget);
    final reads = p.reads;
    await tester.pump(const Duration(seconds: 3));
    expect(p.reads, reads, reason: 'no reads once stopped');
    p.level = const MotionLevel(level: 0, need: 0.0045, running: true);
    await tester.tap(find.byKey(const ValueKey('motion-now-again')));
    await tester.pump();
    expect(p.started, hasLength(3));
    expect(find.text('Stopped after 2 minutes.'), findsNothing);

    // Leaving stops it.
    await tester.pumpWidget(const SizedBox());
    expect(p.stops, 1);
  });

  testWidgets('Motion now can try again when it cannot start', (tester) async {
    final p = _Preview()
      ..error = const ApiException(
        429,
        'too many motion previews at once; try again in a minute',
      );
    await tester.pumpWidget(
      _host(
        MotionNow(
          preview: p.api,
          draft: () => const Analytics(motion: true),
          settingsKey: 'a',
        ),
      ),
    );
    await tester.pump();
    expect(
      find.text(
        'No motion now. Too many motion previews at once; try again in a '
        'minute.',
      ),
      findsOneWidget,
    );
    expect(find.text('Try again'), findsOneWidget);
    expect(find.text('Stopped after 2 minutes.'), findsNothing);
    await tester.pump(const Duration(seconds: 3));
    expect(p.reads, 0, reason: 'nothing to read until it starts');

    p.error = null;
    await tester.tap(find.byKey(const ValueKey('motion-now-again')));
    await tester.pump();
    expect(p.started, hasLength(1));
    expect(find.text('Try again'), findsNothing);
    expect(find.textContaining('Too many motion previews'), findsNothing);
    await tester.pump(const Duration(seconds: 1));
    expect(p.reads, 1);
    await tester.pumpWidget(const SizedBox());
    expect(p.stops, 1);
  });

  testWidgets('a preview that ends early does not claim 2 minutes', (
    tester,
  ) async {
    final p = _Preview();
    await tester.pumpWidget(
      _host(
        MotionNow(
          preview: p.api,
          draft: () => const Analytics(motion: true),
          settingsKey: 'a',
        ),
      ),
    );
    await tester.pump();
    await tester.pump(const Duration(seconds: 1));
    expect(find.text('Still'), findsOneWidget);
    // Another admin stopped it, or the server restarted: it is gone.
    p.error = const ApiException(404, 'no motion preview on this camera');
    await tester.pump(const Duration(seconds: 1));
    expect(find.text('Motion now stopped.'), findsOneWidget);
    expect(find.text('Stopped after 2 minutes.'), findsNothing);
    expect(find.byIcon(Icons.pause_outlined), findsOneWidget);
    p.error = null;
    await tester.tap(find.byKey(const ValueKey('motion-now-again')));
    await tester.pump();
    expect(p.started, hasLength(2));
    expect(find.text('Motion now stopped.'), findsNothing);
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('Motion now stops while its page is hidden and starts again '
      'when it shows', (tester) async {
    final p = _Preview();
    // Hidden as a page kept in place is, such as camera settings in a
    // Server settings tab while Live shows.
    Widget host(bool shown, String key) => _host(
      TickerMode(
        enabled: shown,
        child: MotionNow(
          preview: p.api,
          draft: () => const Analytics(motion: true),
          settingsKey: key,
        ),
      ),
    );
    await tester.pumpWidget(host(true, 'a'));
    await tester.pump();
    await tester.pump(const Duration(seconds: 1));
    expect(p.started, hasLength(1));
    expect(p.reads, 1);

    await tester.pumpWidget(host(false, 'a'));
    expect(p.stops, 1, reason: 'the server stops taking pictures');
    // A setting changed meanwhile does not start it while hidden.
    await tester.pumpWidget(host(false, 'b'));
    await tester.pump(const Duration(minutes: 1));
    expect(p.reads, 1);
    expect(p.started, hasLength(1));

    await tester.pumpWidget(host(true, 'b'));
    await tester.pump();
    expect(p.started, hasLength(2));
    await tester.pump(const Duration(seconds: 1));
    expect(p.reads, greaterThan(1));
    await tester.pumpWidget(const SizedBox());
    expect(p.stops, 2);
  });

  testWidgets('hidden while a preview starts, it stops it and starts again '
      'when shown', (tester) async {
    final p = _Preview()..gate = Completer<void>();
    Widget host(bool shown) => _host(
      TickerMode(
        enabled: shown,
        child: MotionNow(
          preview: p.api,
          draft: () => const Analytics(motion: true),
          settingsKey: 'a',
        ),
      ),
    );
    await tester.pumpWidget(host(true));
    await tester.pumpWidget(host(false));
    p.gate!.complete();
    await tester.pump();
    expect(p.started, hasLength(1));
    expect(p.stops, 1, reason: 'what started while hidden is stopped');
    p.gate = null;
    await tester.pumpWidget(host(true));
    await tester.pump();
    expect(p.started, hasLength(2));
    await tester.pumpWidget(const SizedBox());
    expect(p.stops, 2);
  });

  testWidgets('leaving while a preview starts stops it', (tester) async {
    final p = _Preview()..gate = Completer<void>();
    await tester.pumpWidget(
      _host(
        MotionNow(
          preview: p.api,
          draft: () => const Analytics(motion: true),
          settingsKey: 'a',
        ),
      ),
    );
    await tester.pump();
    expect(p.started, isEmpty);
    // Gone before the server answered.
    await tester.pumpWidget(const SizedBox());
    expect(p.stops, 0);
    p.gate!.complete();
    await tester.pump();
    expect(p.started, hasLength(1));
    expect(p.stops, 1, reason: 'what started late is stopped');
  });

  testWidgets('Motion now on an older server, and a camera error', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(900, 2000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final p = _Preview()..error = const NotOnServer(404, 'not found');
    await tester.pumpWidget(
      _host(CameraAnalyticsFields(draft: _draft(preview: p))),
    );
    await tester.pump();
    expect(find.textContaining('Update it to see motion now'), findsOneWidget);
    await tester.pump(const Duration(seconds: 3));
    expect(p.reads, 0);
    await tester.pumpWidget(const SizedBox());
    expect(p.stops, 0);

    final q = _Preview()
      ..level = const MotionLevel(
        running: true,
        error: 'the camera did not send a picture',
      );
    await tester.pumpWidget(
      _host(CameraAnalyticsFields(draft: _draft(preview: q))),
    );
    await tester.pump(const Duration(seconds: 1));
    expect(
      find.text('No motion now. The camera did not send a picture.'),
      findsOneWidget,
    );
    expect(find.byIcon(Icons.warning_amber_outlined), findsOneWidget);
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('zone tools: area to ignore, whole picture, clear all', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1400, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    Object? result;
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () async => result = await showDialog<Object>(
              context: context,
              builder: (_) => const ZoneEditorDialog(
                zones: [Zone(name: 'Yard', points: _square)],
                ignore: [],
              ),
            ),
            child: const Text('open'),
          ),
        ),
      ),
    );
    Future<void> open() async {
      await tester.tap(find.text('open'));
      await tester.pumpAndSettle();
    }

    Future<void> tapAt(double x, double y) async {
      final r = tester.getRect(find.byKey(const ValueKey('zone-area')));
      await tester.tapAt(Offset(r.left + r.width * x, r.top + r.height * y));
      await tester.pump(const Duration(milliseconds: 600));
    }

    await open();
    expect(find.text('Add area to ignore'), findsOneWidget);
    expect(find.text('Whole picture'), findsOneWidget);
    expect(find.text('Clear all'), findsOneWidget);
    expect(find.text('Only the zone counts.'), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('zone-add-ignore')));
    await tester.pump();
    await tapAt(0.6, 0.6);
    await tapAt(0.9, 0.6);
    await tapAt(0.9, 0.9);
    expect(find.text('Ignored 1 (3 corners)'), findsOneWidget);
    expect(find.byIcon(Icons.block), findsWidgets);
    expect(
      find.text('Only the zone counts, apart from 1 area to ignore.'),
      findsOneWidget,
    );
    final painter =
        tester
                .widget<CustomPaint>(
                  find.descendant(
                    of: find.byKey(const ValueKey('zone-area')),
                    matching: find.byType(CustomPaint),
                  ),
                )
                .painter!
            as ZonePainter;
    expect(painter.ignored, [false, true]);
    await tester.tap(find.text('Done'));
    await tester.pumpAndSettle();
    var set = result! as ZoneSet;
    expect(set.zones.single.name, 'Yard');
    expect(set.ignore.single.name, 'Ignored 1');
    expect(set.ignore.single.points.first.dx, closeTo(0.6, 0.01));

    // Whole picture drops the zones and keeps the areas to ignore.
    await open();
    await tester.tap(find.byKey(const ValueKey('zone-whole-picture')));
    await tester.pump();
    expect(find.text('No zones: the whole picture counts.'), findsOneWidget);
    await tester.tap(find.text('Done'));
    await tester.pumpAndSettle();
    set = result! as ZoneSet;
    expect(set.zones, isEmpty);
    expect(set.ignore, isEmpty, reason: 'the dialog started from none');

    // Clear all drops both.
    await open();
    await tester.tap(find.byKey(const ValueKey('zone-add-ignore')));
    await tester.pump();
    await tapAt(0.6, 0.6);
    await tapAt(0.9, 0.6);
    await tapAt(0.9, 0.9);
    await tester.tap(find.byKey(const ValueKey('zone-clear-all')));
    await tester.pump();
    await tester.tap(find.text('Done'));
    await tester.pumpAndSettle();
    set = result! as ZoneSet;
    expect(set.zones, isEmpty);
    expect(set.ignore, isEmpty);
  });

  testWidgets('without areas to ignore the editor returns zones, as before', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1400, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    Object? result;
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () async => result = await showDialog<Object>(
              context: context,
              builder: (_) => const ZoneEditorDialog(
                zones: [Zone(name: 'Yard', points: _square)],
              ),
            ),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    expect(find.text('Add area to ignore'), findsNothing);
    expect(find.text('Clear all'), findsNothing);
    await tester.tap(find.text('Done'));
    await tester.pumpAndSettle();
    expect(result, isA<List<Zone>>());
  });

  testWidgets('the card draws areas to ignore and saves them', (tester) async {
    tester.view.physicalSize = const Size(1400, 1800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final handle = tester.ensureSemantics();
    final d = _draft(
      analytics: const Analytics(
        motion: true,
        ignoreZones: [Zone(name: 'Tree', points: _square)],
      ),
    );
    await tester.pumpWidget(_host(CameraAnalyticsFields(draft: d)));
    expect(
      find.text(
        'No zones: the whole picture counts, apart from 1 area to '
        'ignore.',
      ),
      findsOneWidget,
    );
    expect(
      find.bySemanticsLabel(
        'Camera picture. No zones: the whole picture counts. 1 area to '
        'ignore. Tap to draw zones.',
      ),
      findsOneWidget,
    );
    await tester.tap(find.byKey(const ValueKey('zone-preview')));
    await tester.pumpAndSettle();
    expect(find.text('Tree (3 corners)'), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('zone-clear-all')));
    await tester.pump();
    await tester.tap(find.text('Done'));
    await tester.pumpAndSettle();
    expect(d.ignoreZones, isEmpty);
    expect(d.dirty, isTrue);
    expect(d.toEdit()!.analytics!.ignoreZones, isEmpty);
    handle.dispose();
  });

  testWidgets('an older server: no threshold, meter or areas to ignore', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1400, 1800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final p = _Preview();
    final d = CameraDraft.of(
      _cam(analytics: const Analytics(motion: true)),
      motionPreview: p.api,
    );
    await tester.pumpWidget(_host(CameraAnalyticsFields(draft: d)));
    expect(find.text('Motion sensitivity: 5 of 10'), findsOneWidget);
    expect(find.byKey(const ValueKey('motion-threshold')), findsNothing);
    expect(find.byKey(const ValueKey('motion-now')), findsNothing);
    expect(find.text('Restore defaults'), findsNothing);
    expect(p.started, isEmpty);
    expect(find.textContaining('the threshold and areas to ignore'), findsOne);
    await tester.tap(find.byKey(const ValueKey('zone-preview')));
    await tester.pumpAndSettle();
    expect(find.text('Add area to ignore'), findsNothing);
  });

  testWidgets('Restore defaults asks first', (tester) async {
    tester.view.physicalSize = const Size(900, 1800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final d = _draft(
      analytics: const Analytics(
        motion: true,
        sensitivity: 8,
        threshold: 2,
        zones: [Zone(name: 'Gate', points: _square)],
        ignoreZones: [Zone(name: 'Tree', points: _square)],
        motionSeconds: 3,
      ),
    );
    await tester.pumpWidget(_host(CameraAnalyticsFields(draft: d)));
    final restore = find.byKey(const ValueKey('motion-restore-defaults'));
    await tester.tap(restore);
    await tester.pumpAndSettle();
    expect(find.text('Restore default motion settings?'), findsOneWidget);
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    expect(d.sensitivity, 8);
    expect(d.dirty, isFalse);

    await tester.tap(restore);
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilledButton, 'Restore defaults'));
    await tester.pumpAndSettle();
    expect(d.sensitivity, 5);
    expect(d.threshold, 0);
    expect(d.zones, isEmpty);
    expect(d.ignoreZones, isEmpty);
    expect(d.motionSeconds, 3, reason: 'not a pixel motion setting');
    expect(d.dirty, isTrue);
    expect(tester.widget<TextButton>(restore).onPressed, isNull);
  });

  testWidgets('fits 200% text, with labels for a screen reader', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(390, 3200);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final handle = tester.ensureSemantics();
    final p = _Preview();
    final d = _draft(
      analytics: const Analytics(
        motion: true,
        zones: [Zone(name: 'Gate', points: _square)],
        ignoreZones: [Zone(name: 'Tree', points: _square)],
      ),
      preview: p,
    );
    await tester.pumpWidget(
      MediaQuery(
        data: const MediaQueryData(disableAnimations: true),
        child: _host(CameraAnalyticsFields(draft: d), text: 2),
      ),
    );
    await tester.pump(const Duration(seconds: 1));
    expect(tester.takeException(), isNull);
    expect(
      find.bySemanticsLabel('Threshold: how much of the zones must change'),
      findsOneWidget,
    );
    expect(
      find.bySemanticsLabel(
        'Still. Motion now: 0.4% of the zones changed. Needs 0.8%.',
      ),
      findsOneWidget,
    );
    expect(
      find.bySemanticsLabel(
        'Camera picture with 1 zone. 1 area to ignore. Tap to change them.',
      ),
      findsOneWidget,
    );
    expect(find.text('Restore defaults'), findsOneWidget);
    await tester.pumpWidget(const SizedBox());
    handle.dispose();
  });
}
