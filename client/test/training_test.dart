import 'dart:typed_data';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/fleet.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/training.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

// A 1x1 transparent PNG.
final _png = Uint8List.fromList(const [
  0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, //
  0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
  0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89, 0x00, 0x00, 0x00,
  0x0d, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
  0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00, 0x00, 0x00, 0x00, 0x49,
  0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
]);

class FakeTraining implements TrainingSource {
  final pictures = <TrainingPicture>[];
  final taken = <int>[];
  var detector = const SiteDetector();

  @override
  Future<TrainingSet> trainingPictures() async {
    final counts = <String, int>{};
    for (final p in pictures) {
      for (final b in p.boxes) {
        counts[b.label] = (counts[b.label] ?? 0) + 1;
      }
    }
    return TrainingSet(pictures: List.of(pictures.reversed), classes: counts);
  }

  @override
  Future<TrainingPicture> takeTrainingPicture(int cameraId) async {
    taken.add(cameraId);
    final p = TrainingPicture(
      id: pictures.length + 1,
      cameraId: cameraId,
      width: 400,
      height: 300,
    );
    pictures.add(p);
    return p;
  }

  /// Pictures that fail to load.
  bool broken = false;

  @override
  Future<Uint8List> trainingPicture(int id) async {
    if (broken) throw const ApiException(404, 'the picture is gone');
    return _png;
  }

  @override
  Future<TrainingPicture> setTrainingBoxes(
    int id,
    List<TrainingBox> boxes,
  ) async {
    final i = pictures.indexWhere((p) => p.id == id);
    final p = pictures[i];
    pictures[i] = TrainingPicture(
      id: id,
      cameraId: p.cameraId,
      width: p.width,
      height: p.height,
      boxes: boxes,
    );
    return pictures[i];
  }

  @override
  Future<void> deleteTrainingPicture(int id) async =>
      pictures.removeWhere((p) => p.id == id);

  @override
  Future<Uint8List> trainingKit() async => Uint8List(0);

  @override
  Future<SiteDetector> siteDetector() async => detector;

  @override
  Future<SiteDetector> installSiteDetector(List<int> zipped) async => detector;

  @override
  Future<void> removeSiteDetector() async {}
}

const _cams = [
  Camera(id: 1, name: 'Yard', manufacturer: '', model: '', streams: []),
  Camera(id: 2, name: 'Loading bay', manufacturer: '', model: '', streams: []),
];

void main() {
  testWidgets('admins label a camera picture for the detector', (tester) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final f = FakeTraining();
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: Scaffold(
          body: SiteDetectorTile(source: f, cameras: _cams),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Site detector'), findsOneWidget);
    await tester.tap(find.text('Label pictures'));
    await tester.pumpAndSettle();
    expect(find.text('No pictures yet'), findsOneWidget);

    await tester.tap(find.text('Take a picture'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Loading bay'));
    await tester.pumpAndSettle();
    expect(f.taken, [2]);
    expect(find.text('Loading bay'), findsOneWidget); // the label page

    // Draw a box over the middle of the picture.
    final pic = tester.getRect(find.byType(AspectRatio).last);
    final from = pic.topLeft + Offset(pic.width * 0.2, pic.height * 0.3);
    await tester.dragFrom(from, Offset(pic.width * 0.4, pic.height * 0.5));
    await tester.pumpAndSettle();
    expect(find.text('What is in the box?'), findsOneWidget);
    await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Forklift');
    await tester.tap(find.text('Add'));
    await tester.pumpAndSettle();
    expect(find.text('Remove box'), findsOneWidget);
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    final b = f.pictures.single.boxes.single;
    expect(b.label, 'forklift');
    expect(b.box.left, closeTo(0.2, 0.02));
    expect(b.box.top, closeTo(0.3, 0.02));
    expect(b.box.right, closeTo(0.6, 0.02));
    expect(b.box.bottom, closeTo(0.8, 0.02));
    expect(find.text('forklift: 1 boxes'), findsOneWidget);
    expect(find.text('Loading bay · 1 box'), findsOneWidget);
  });

  testWidgets('the system page says what the site detector finds', (
    tester,
  ) async {
    final f = FakeTraining()
      ..detector = const SiteDetector(
        installed: true,
        classes: ['forklift', 'hard hat'],
        pictures: 240,
        map50: 0.83,
      );
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: Scaffold(
          body: SiteDetectorTile(source: f, cameras: _cams),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Site detector on'), findsOneWidget);
    expect(find.textContaining('Also finds forklift, hard hat'), findsOne);
    expect(find.textContaining('found 83%'), findsOne);
    expect(find.text('Remove'), findsOneWidget);
  });

  Future<FakeTraining> pumpTraining(
    WidgetTester tester, {
    List<Camera> cameras = _cams,
    bool broken = false,
  }) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final f = FakeTraining()
      ..broken = broken
      ..pictures.add(
        const TrainingPicture(id: 1, cameraId: 1, width: 400, height: 300),
      );
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: TrainingPage(source: f, cameras: cameras),
      ),
    );
    await tester.pumpAndSettle();
    return f;
  }

  testWidgets('pictures come only from the home server\'s cameras', (
    tester,
  ) async {
    await pumpTraining(
      tester,
      cameras: [
        ..._cams,
        const Camera(
          id: siteStride + 1,
          name: 'Depot',
          manufacturer: '',
          model: '',
          streams: [],
        ),
      ],
    );
    await tester.tap(find.text('Take a picture'));
    await tester.pumpAndSettle();
    expect(find.text('Loading bay'), findsOneWidget);
    expect(find.text('Depot'), findsNothing);
  });

  testWidgets('deleting a picture asks first', (tester) async {
    final f = await pumpTraining(tester);
    await tester.tap(find.text('Yard · no boxes'));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('Delete picture'));
    await tester.pumpAndSettle();
    expect(find.text('Delete this picture?'), findsOneWidget);
    await tester.tap(find.text('Keep picture'));
    await tester.pumpAndSettle();
    expect(f.pictures, hasLength(1));

    await tester.tap(find.byTooltip('Delete picture'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilledButton, 'Delete picture'));
    await tester.pumpAndSettle();
    expect(f.pictures, isEmpty);
    expect(find.text('No pictures yet'), findsOneWidget);
  });

  testWidgets('a picture that does not load says so', (tester) async {
    await pumpTraining(tester, broken: true);
    expect(find.byIcon(Icons.broken_image_outlined), findsOneWidget);
    await tester.tap(find.text('Yard · no boxes'));
    await tester.pumpAndSettle();
    expect(find.text('Could not load the picture'), findsOneWidget);
    expect(find.text('the picture is gone'), findsOneWidget);
  });
}
