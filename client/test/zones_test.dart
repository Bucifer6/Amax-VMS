import 'dart:math' as math;

import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/cameras.dart';
import 'package:amax_vms/ui/zones.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

void main() {
  testWidgets('camera dialog turns on server motion with a drawn zone', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1000, 1600);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    CameraEdit? result;
    var pictures = 0;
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
                picture: () async {
                  pictures++;
                  throw Exception('no snapshot');
                },
              ),
            ),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    await tester.scrollUntilVisible(
      find.text('Motion detection on the server'),
      200,
      scrollable: find.byType(Scrollable).last,
    );
    await tester.tap(find.text('Motion detection on the server'));
    await tester.pumpAndSettle();
    expect(
      find.text('Movement anywhere in the picture is a motion event'),
      findsOneWidget,
    );
    // The card's preview asked for the picture; the editor asks again,
    // as that failed.
    expect(pictures, 1);
    expect(find.text('No picture'), findsOneWidget);
    await tester.tap(find.text('Draw zones'));
    await tester.pumpAndSettle();
    expect(pictures, 2);
    expect(find.textContaining('zones can still be drawn'), findsOneWidget);

    // Three taps make a triangle; Done is off until then.
    final area = tester.getRect(find.byKey(const ValueKey('zone-area')));
    Future<void> tapAt(double x, double y) async {
      await tester.tapAt(
        Offset(area.left + area.width * x, area.top + area.height * y),
      );
      await tester.pump();
    }

    await tapAt(0.1, 0.1);
    await tapAt(0.5, 0.1);
    expect(
      tester
          .widget<FilledButton>(find.widgetWithText(FilledButton, 'Done'))
          .onPressed,
      isNull,
    );
    await tapAt(0.5, 0.6);
    expect(find.text('Zone 1 (3 corners)'), findsOneWidget);
    await tester.tap(find.text('Done'));
    await tester.pumpAndSettle();
    expect(find.text('Movement in 1 zone is a motion event'), findsOneWidget);
    await tester.tap(find.text('Save camera'));
    await tester.pumpAndSettle();
    final a = result!.analytics!;
    expect(a.motion, isTrue);
    expect(a.sensitivity, 5);
    expect(a.zones.single.points.length, 3);
    expect(a.zones.single.points[1].dx, closeTo(0.5, 0.01));
    expect(a.toJson()['zones'], [
      {
        'name': 'Zone 1',
        'points': [
          for (final p in a.zones.single.points) [p.dx, p.dy],
        ],
      },
    ]);
  });

  testWidgets('people and vehicles can be on without motion events', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1000, 1600);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    CameraEdit? result;
    Future<void> open({required bool offered}) async {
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
                  objectDetection: offered,
                ),
              ),
              child: const Text('open'),
            ),
          ),
        ),
      );
      await tester.tap(find.text('open'));
      await tester.pumpAndSettle();
    }

    await open(offered: false);
    expect(find.text('Look for people and vehicles'), findsNothing);
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();

    await open(offered: true);
    await tester.scrollUntilVisible(
      find.text('Look for people and vehicles'),
      200,
      scrollable: find.byType(Scrollable).last,
    );
    await tester.tap(find.text('Look for people and vehicles'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save camera'));
    await tester.pumpAndSettle();
    expect(result!.analytics!.objects, isTrue);
    expect(result!.analytics!.motion, isFalse);
  });

  /// Opens the zone editor on [zones]; the result is what Done gave.
  Future<List<Zone>? Function()> openZones(
    WidgetTester tester,
    List<Zone> zones,
  ) async {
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
              builder: (_) => ZoneEditorDialog(zones: zones),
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

  Future<void> tapArea(WidgetTester tester, Offset at) async {
    final area = tester.getRect(find.byKey(const ValueKey('zone-area')));
    await tester.tapAt(
      Offset(area.left + area.width * at.dx, area.top + area.height * at.dy),
    );
    await tester.pump(const Duration(milliseconds: 600));
  }

  testWidgets('a tap does not start a ninth zone', (tester) async {
    final zones = [
      for (var i = 0; i < 8; i++)
        Zone(
          name: 'Zone ${i + 1}',
          points: [
            Offset(0.05 + i * 0.1, 0.05),
            Offset(0.1 + i * 0.1, 0.05),
            Offset(0.1 + i * 0.1, 0.1),
          ],
        ),
    ];
    final result = await openZones(tester, zones);
    await tapArea(tester, const Offset(0.5, 0.6));
    expect(find.textContaining('Zone 9'), findsNothing);
    expect(
      find.text('A camera takes up to 8 zones of up to 32 corners each.'),
      findsOneWidget,
    );
    await tester.tap(find.text('Done'));
    await tester.pumpAndSettle();
    expect(result()!.length, 8);
  });

  testWidgets('a full zone takes no more corners from its edges', (
    tester,
  ) async {
    final ring = [
      for (var i = 0; i < 32; i++)
        Offset(
          0.5 + 0.4 * math.cos(i * math.pi / 16),
          0.5 + 0.4 * math.sin(i * math.pi / 16),
        ),
    ];
    final result = await openZones(tester, [Zone(name: 'Yard', points: ring)]);
    // Pick the zone by its first corner, then press the dot in the middle
    // of its first edge.
    await tapArea(tester, ring[0]);
    expect(find.text('Yard (32 corners)'), findsOneWidget);
    await tapArea(tester, edgeMiddle(ring, 0));
    expect(find.text('Yard (32 corners)'), findsOneWidget);
    await tester.tap(find.text('Done'));
    await tester.pumpAndSettle();
    expect(result()!.single.points.length, 32);
  });

  test('analytics round-trip through JSON', () {
    final a = Analytics.fromJson({
      'motion': true,
      'sensitivity': 8,
      'objects': false,
      'zones': [
        {
          'name': 'Gate',
          'points': [
            [0, 0],
            [1, 0],
            [1, 1],
          ],
        },
      ],
    });
    expect(Analytics.fromJson(a.toJson()).zones.single.name, 'Gate');
    expect(a.on, isTrue);
  });
}
