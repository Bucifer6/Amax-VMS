import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/fleet.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/maps.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;

const admin = User(id: 1, username: 'john', role: 'admin');
const viewer = User(id: 2, username: 'guard', role: 'viewer');

class FakeMaps implements MapSource {
  /// Maps whose loading waits for the test, or fails.
  final gates = <int, Completer<void>>{};
  final broken = <int>{};

  var points_ = <Point>[];
  var doors_ = <Door>[];

  @override
  Future<List<Point>> points() async => points_;

  @override
  Future<List<Door>> doors() async => doors_;

  final List<SiteMap> stored = [];
  SiteMap? saved;
  var nextId = 1;

  @override
  Future<List<SiteMap>> maps() async => [for (final m in stored) m.copy()];

  @override
  Future<SiteMap> map(int id) async {
    await gates[id]?.future;
    if (broken.contains(id)) {
      throw const ApiException(500, 'the map could not be read');
    }
    return stored.firstWhere((m) => m.id == id).copy();
  }

  @override
  Future<SiteMap> createMap(String name) async {
    final m = SiteMap(id: nextId++, name: name);
    stored.add(m);
    return m.copy();
  }

  @override
  Future<SiteMap> saveMap(SiteMap m) async {
    saved = m.copy();
    stored[stored.indexWhere((s) => s.id == m.id)] = m.copy();
    return m.copy();
  }

  @override
  Future<void> deleteMap(int id) async => stored.removeWhere((m) => m.id == id);

  @override
  Future<Uint8List> mapImage(int id) async => Uint8List(0);

  List<int>? uploaded;

  @override
  Future<SiteMap> uploadMapImage(int id, List<int> image) async {
    uploaded = image;
    return map(id);
  }
}

Future<Board> board({List<Camera> more = const []}) async {
  final source = FakeSource();
  source.cams = [...source.cams, ...more];
  final b = Board(source);
  await b.refresh();
  return b;
}

Widget app(
  Board b,
  User u,
  FakeMaps maps, {
  Future<Uint8List?> Function()? pick,
  Future<Uint8List> Function(Uint8List)? pdf,
}) => MaterialApp(
  theme: buildTheme(Brightness.light),
  home: Scaffold(
    body: MapsPage(
      board: b,
      user: u,
      source: maps,
      pickImage: pick ?? () async => null,
      pdfToImage: pdf ?? (_) async => Uint8List(0),
    ),
  ),
);

const kitchen = Point(
  id: 9,
  integrationId: 1,
  key: 'L1D12',
  name: 'Kitchen smoke',
  kind: 'smoke',
  cameras: [1],
);

void main() {
  testWidgets('viewers see an empty state without admin actions', (
    tester,
  ) async {
    await tester.pumpWidget(app(await board(), viewer, FakeMaps()));
    await tester.pumpAndSettle();
    expect(find.text('No maps yet'), findsOneWidget);
    expect(find.text('New map'), findsNothing);
  });

  testWidgets('admins create a map, place a camera and save', (tester) async {
    tester.view.physicalSize = const Size(1200, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final maps = FakeMaps();
    await tester.pumpWidget(app(await board(), admin, maps));
    await tester.pumpAndSettle();

    await tester.tap(find.text('New map'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextField), 'Ground floor');
    await tester.tap(find.text('Create map'));
    await tester.pumpAndSettle();

    // Creating a map opens it for editing.
    expect(find.text('Ground floor'), findsOneWidget);
    expect(find.text('Save map'), findsOneWidget);
    expect(find.text('Upload plan'), findsOneWidget);

    await tester.tap(find.text('Place camera'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Front').last);
    await tester.pumpAndSettle();
    expect(find.text('Direction'), findsOneWidget);

    await tester.tap(find.text('Save map'));
    await tester.pumpAndSettle();
    expect(maps.saved?.cameras.single.cameraId, 1);
    expect(find.text('Edit map'), findsOneWidget);
  });

  testWidgets('viewers see saved maps but cannot edit them', (tester) async {
    final maps = FakeMaps()
      ..stored.add(
        SiteMap(
          id: 1,
          name: 'Yard',
          cameras: [MapCamera(cameraId: 1, x: 0.3, y: 0.4)],
        ),
      );
    await tester.pumpWidget(app(await board(), viewer, maps));
    await tester.pumpAndSettle();
    expect(find.text('Yard'), findsWidgets);
    expect(find.text('Edit map'), findsNothing);
    expect(find.bySemanticsLabel(RegExp('^Front, ')), findsOneWidget);
  });

  testWidgets('admins add a smoke detector icon linked to a point', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1400, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final png = base64Decode(
      'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==',
    );
    final maps = FakeMaps()
      ..stored.add(SiteMap(id: 1, name: 'Ground'))
      ..points_ = [kitchen];
    await tester.pumpWidget(
      app(
        await board(),
        admin,
        maps,
        pick: () async => Uint8List.fromList('%PDF-1.7 plan'.codeUnits),
        pdf: (_) async => png,
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Edit map'));
    await tester.pumpAndSettle();

    // A PDF plan is drawn in the app and sent as a PNG.
    await tester.tap(find.text('Upload plan'));
    await tester.pumpAndSettle();
    expect(maps.uploaded, png);

    await tester.tap(find.text('Add icon'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Smoke detector'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Edit icon'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Nothing'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Kitchen smoke (L1D12)').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Done'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save map'));
    await tester.pumpAndSettle();
    final dev = maps.saved!.devices.single;
    expect(dev.icon, 'smoke');
    expect(dev.pointId, 9);
  });

  testWidgets('an active detector flashes and opens its camera', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1200, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final b = await board();
    final maps = FakeMaps()
      ..stored.add(
        SiteMap(
          id: 1,
          name: 'Ground',
          devices: [MapDevice(x: 0.5, y: 0.5, icon: 'smoke', pointId: 9)],
        ),
      )
      ..points_ = [kitchen];
    await tester.pumpWidget(app(b, viewer, maps));
    await tester.pumpAndSettle();
    expect(find.bySemanticsLabel('Kitchen smoke'), findsOneWidget);

    b.apply(
      VmsEvent(
        id: 'e1',
        type: 'point.changed',
        at: DateTime.now(),
        data: const {
          'point_id': 9,
          'integration_id': 1,
          'key': 'L1D12',
          'name': 'Kitchen smoke',
          'kind': 'smoke',
          'state': 'active',
          'text': 'FIRE L1 D012',
          'cameras': [1],
        },
      ),
    );
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    expect(find.bySemanticsLabel('Kitchen smoke, active'), findsOneWidget);
    expect(find.text('ACTIVE'), findsOneWidget);

    await tester.tap(find.bySemanticsLabel('Kitchen smoke, active'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 500));
    expect(find.text('Active · FIRE L1 D012'), findsOneWidget);
    await tester.tap(find.text('Front'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 500));
    expect(find.text('Open'), findsOneWidget);
  });

  testWidgets('a map offers only the home server\'s cameras', (tester) async {
    tester.view.physicalSize = const Size(1200, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    // In a fleet the board also has the second server's cameras; the
    // home server's map can't use their ids.
    final b = await board(
      more: const [
        Camera(
          id: siteStride + 1,
          name: 'Depot gate',
          manufacturer: 'Axis',
          model: 'M',
          streams: [],
        ),
      ],
    );
    final maps = FakeMaps()..stored.add(SiteMap(id: 1, name: 'Ground'));
    await tester.pumpWidget(app(b, admin, maps));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Edit map'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Place camera'));
    await tester.pumpAndSettle();
    expect(find.widgetWithText(MenuItemButton, 'Front'), findsOneWidget);
    expect(find.widgetWithText(MenuItemButton, 'Yard'), findsOneWidget);
    expect(find.text('Depot gate'), findsNothing);
  });

  testWidgets('a slow map does not replace the one picked after it', (
    tester,
  ) async {
    final maps = FakeMaps()
      ..stored.addAll([
        SiteMap(id: 1, name: 'Ground'),
        SiteMap(id: 2, name: 'Roof'),
      ]);
    await tester.pumpWidget(app(await board(), viewer, maps));
    await tester.pumpAndSettle();
    bool picked(String name) => tester
        .widget<ChoiceChip>(find.widgetWithText(ChoiceChip, name))
        .selected;
    expect(picked('Ground'), isTrue);

    final slow = maps.gates[2] = Completer<void>();
    await tester.tap(find.text('Roof'));
    await tester.pump();
    // While it loads, the page says so.
    expect(find.byType(LinearProgressIndicator), findsOneWidget);
    await tester.tap(find.text('Ground'));
    await tester.pumpAndSettle();
    slow.complete();
    await tester.pumpAndSettle();
    expect(picked('Ground'), isTrue);
    expect(picked('Roof'), isFalse);
    expect(find.byType(LinearProgressIndicator), findsNothing);
  });

  testWidgets('a map that fails to open says so', (tester) async {
    final maps = FakeMaps()
      ..stored.addAll([
        SiteMap(id: 1, name: 'Ground'),
        SiteMap(id: 2, name: 'Roof'),
      ])
      ..broken.add(2);
    await tester.pumpWidget(app(await board(), viewer, maps));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Roof'));
    await tester.pumpAndSettle();
    expect(
      find.text('Could not open the map: the map could not be read'),
      findsOneWidget,
    );
    expect(
      tester
          .widget<ChoiceChip>(find.widgetWithText(ChoiceChip, 'Ground'))
          .selected,
      isTrue,
    );
  });
}
