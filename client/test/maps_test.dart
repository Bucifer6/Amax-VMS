import 'dart:typed_data';

import 'package:amax_vms/api/client.dart';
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
  final List<SiteMap> stored = [];
  SiteMap? saved;
  var nextId = 1;

  @override
  Future<List<SiteMap>> maps() async => [for (final m in stored) m.copy()];

  @override
  Future<SiteMap> map(int id) async =>
      stored.firstWhere((m) => m.id == id).copy();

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

  @override
  Future<SiteMap> uploadMapImage(int id, List<int> image) async => map(id);
}

Future<Board> board() async {
  final b = Board(FakeSource());
  await b.refresh();
  return b;
}

Widget app(Board b, User u, FakeMaps maps) => MaterialApp(
  theme: buildTheme(Brightness.light),
  home: Scaffold(
    body: MapsPage(board: b, user: u, source: maps),
  ),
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
}
