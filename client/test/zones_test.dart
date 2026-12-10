import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/cameras.dart';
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
    await tester.tap(find.text('Draw zones'));
    await tester.pumpAndSettle();
    expect(pictures, 1);
    expect(find.textContaining('zones can still be drawn'), findsOneWidget);

    // Three taps make a triangle; Done is off until then.
    final area = tester.getRect(find.byType(AspectRatio));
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
