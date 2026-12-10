import 'dart:typed_data';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/search.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;

class FakeBookmarks implements BookmarkSource {
  FakeBookmarks(this.list);
  final List<Bookmark> list;
  final queries = <String>[];

  @override
  Future<List<Bookmark>> bookmarks({
    int? cameraId,
    DateTime? after,
    DateTime? before,
    String query = '',
    int limit = 200,
  }) async {
    queries.add(query);
    return [
      for (final b in list)
        if (b.note.toLowerCase().contains(query.toLowerCase()) &&
            (cameraId == null || b.cameraId == cameraId))
          b,
    ];
  }

  @override
  Future<Bookmark> addBookmark(
    int cameraId,
    DateTime start,
    String note, {
    DateTime? end,
  }) => throw UnimplementedError();

  @override
  Future<void> deleteBookmark(int id) async {}
}

/// A 1x1 transparent PNG.
final _png = Uint8List.fromList([
  0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, //
  0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
  0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89, 0x00, 0x00, 0x00,
  0x0d, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
  0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00, 0x00, 0x00, 0x00, 0x49,
  0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
]);

class FakeObjects implements ObjectSource {
  FakeObjects(this.list);
  final List<SeenObject> list;
  final queries = <String>[];

  @override
  Future<ObjectResults> objects({
    String query = '',
    int? cameraId,
    DateTime? after,
    int limit = 200,
    int? like,
  }) async {
    queries.add(query);
    final red = query.contains('red');
    return ObjectResults(
      objects: [
        for (final o in list)
          if (!red || o.colour == 'red') o,
      ],
      understood: red ? 'red cars' : 'people and vehicles',
      ignored: query.contains('shiny') ? const ['shiny'] : const [],
    );
  }

  @override
  Future<Uint8List> objectPicture(int id) async => _png;
}

void main() {
  final now = DateTime.now();

  test('describes seen objects', () {
    expect(
      SeenObject.fromJson({
        'id': 1,
        'camera_id': 2,
        'kind': 'vehicle',
        'class': 'truck',
        'colour': 'white',
        'started_at': '2026-12-10T09:00:00Z',
        'ended_at': '2026-12-10T09:00:05Z',
      }).description,
      'White van or truck',
    );
    expect(
      SeenObject(
        id: 2,
        cameraId: 1,
        kind: 'person',
        objectClass: 'person',
        started: now,
        ended: now,
        upper: 'blue',
        lower: 'black',
        carrying: const ['backpack'],
      ).description,
      'Person, blue top, black bottoms, backpack',
    );
  });

  test('merges bookmarks and matching alarms, newest first', () {
    final hits = mergeHits(
      bookmarks: [
        Bookmark(
          id: 1,
          cameraId: 1,
          start: now.subtract(const Duration(hours: 2)),
          note: 'Van at the gate',
          by: 'sam',
        ),
      ],
      alarms: [
        Alarm(
          id: 5,
          cameraId: 2,
          kind: 'tamper',
          started: now.subtract(const Duration(hours: 1)),
        ),
        Alarm(
          id: 6,
          cameraId: 1,
          kind: 'motion',
          started: now.subtract(const Duration(hours: 3)),
        ),
      ],
      query: 'tamper',
      cameraName: (id) => id == 1 ? 'Front' : 'Yard',
    );
    expect(hits.map((h) => h.title), ['Tampering', 'Van at the gate']);
    expect(hits[1].detail, 'Front · bookmarked by sam');

    final all = mergeHits(
      bookmarks: const [],
      alarms: [Alarm(id: 6, cameraId: 1, kind: 'motion', started: now)],
      query: 'front',
      cameraName: (_) => 'Front',
    );
    expect(all, hasLength(1));
  });

  testWidgets('search finds a bookmark and plays from it', (tester) async {
    tester.view.physicalSize = const Size(1200, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final src = FakeSource()
      ..alarmList = [
        Alarm(
          id: 9,
          cameraId: 2,
          kind: 'motion',
          started: now.subtract(const Duration(minutes: 30)),
        ),
      ];
    final board = Board(src);
    await board.refresh();
    final marks = FakeBookmarks([
      Bookmark(
        id: 1,
        cameraId: 1,
        start: now.subtract(const Duration(hours: 1)),
        note: 'Van at the gate',
        by: 'sam',
      ),
    ]);
    DateTime? playedAt;
    String? playedPath;
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: Scaffold(
          body: SearchPage(
            board: board,
            bookmarks: marks,
            actions: VmsActions(
              recordings: (context, camera, stream, {at}) {
                playedAt = at;
                playedPath = stream.path;
              },
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('2 results'), findsOneWidget);

    await tester.enterText(find.widgetWithText(TextField, 'Search'), 'van');
    await tester.testTextInput.receiveAction(TextInputAction.search);
    await tester.pumpAndSettle();
    expect(marks.queries.last, 'van');
    expect(find.text('1 result'), findsOneWidget);
    await tester.tap(find.text('Van at the gate'));
    expect(playedPath, 'cam1_hi');
    expect(playedAt, marks.list.first.start);

    await tester.enterText(find.widgetWithText(TextField, 'Search'), 'lorry');
    await tester.tap(find.byTooltip('Search now'));
    await tester.pumpAndSettle();
    expect(find.text('Nothing found'), findsOneWidget);
    board.dispose();
  });

  testWidgets('finds people and vehicles and plays from them', (tester) async {
    tester.view.physicalSize = const Size(1200, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final board = Board(FakeSource());
    await board.refresh();
    final seen = FakeObjects([
      SeenObject(
        id: 1,
        cameraId: 1,
        kind: 'vehicle',
        objectClass: 'car',
        colour: 'red',
        started: now.subtract(const Duration(minutes: 10)),
        ended: now.subtract(const Duration(minutes: 9)),
      ),
      SeenObject(
        id: 2,
        cameraId: 1,
        kind: 'person',
        objectClass: 'person',
        upper: 'blue',
        carrying: const ['backpack'],
        started: now.subtract(const Duration(minutes: 20)),
        ended: now.subtract(const Duration(minutes: 19)),
      ),
    ]);
    DateTime? playedAt;
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: Scaffold(
          body: SearchPage(
            board: board,
            bookmarks: FakeBookmarks(const []),
            objects: seen,
            actions: VmsActions(
              recordings: (context, camera, stream, {at}) => playedAt = at,
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('People and vehicles'));
    await tester.pumpAndSettle();
    expect(find.text('2 results for people and vehicles'), findsOneWidget);
    expect(find.text('Person, blue top, backpack'), findsOneWidget);

    await tester.enterText(
      find.widgetWithText(TextField, 'Search'),
      'shiny red car',
    );
    await tester.testTextInput.receiveAction(TextInputAction.search);
    await tester.pumpAndSettle();
    expect(seen.queries.last, 'shiny red car');
    expect(find.text('1 result for red cars'), findsOneWidget);
    expect(find.textContaining('left out: shiny'), findsOneWidget);
    await tester.tap(find.text('Red car'));
    expect(
      playedAt,
      seen.list.first.started.subtract(const Duration(seconds: 5)),
    );
    board.dispose();
  });
}
