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
  Future<void> deleteBookmark(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  }) async {}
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

  final taught = <TaughtClass>[];
  final teachCalls = <Map<String, Object>>[];

  @override
  Future<List<TaughtClass>> classes() async => taught;

  @override
  Future<TaughtClass> teachClass({
    required String name,
    String kind = '',
    required List<int> positives,
    List<int> negatives = const [],
  }) async {
    teachCalls.add({
      'name': name,
      'kind': kind,
      'positives': positives,
      'negatives': negatives,
    });
    final c = TaughtClass(
      id: taught.length + 1,
      name: name,
      kind: kind,
      positives: positives,
      negatives: negatives,
      accuracy: 1,
      matches: positives.length,
    );
    taught.add(c);
    return c;
  }

  @override
  Future<void> deleteClass(int id) async =>
      taught.removeWhere((c) => c.id == id);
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

  testWidgets('an admin teaches a class from example pictures', (tester) async {
    tester.view.physicalSize = const Size(1400, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final board = Board(FakeSource());
    await board.refresh();
    final seen = FakeObjects([
      for (var i = 1; i <= 5; i++)
        SeenObject(
          id: i,
          cameraId: 1,
          kind: 'person',
          objectClass: 'person',
          upper: i <= 3 ? 'yellow' : 'blue',
          started: now.subtract(Duration(minutes: 10 * i)),
          ended: now.subtract(Duration(minutes: 10 * i - 1)),
          labels: i == 5 ? const [9] : const [],
        ),
    ]);
    seen.taught.add(const TaughtClass(id: 9, name: 'forklift', matches: 1));
    var played = false;
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: Scaffold(
          body: SearchPage(
            board: board,
            bookmarks: FakeBookmarks(const []),
            objects: _FreeText(seen),
            canTeach: true,
            actions: VmsActions(
              recordings: (context, camera, stream, {at}) => played = true,
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('People and vehicles'));
    await tester.pumpAndSettle();
    // Classes show by name, on the pictures they match too.
    expect(find.text('forklift (1)'), findsOneWidget);
    expect(find.text('Person, blue top, forklift'), findsOneWidget);

    await tester.tap(find.text('Teach it something new'));
    await tester.pumpAndSettle();
    final pictures = find.byType(Card);
    // Three of it, one tapped twice for "it isn't".
    for (final i in [1, 2, 3, 4, 4]) {
      await tester.tap(
        find
            .ancestor(
              of: find.text(i <= 3 ? 'Person, yellow top' : 'Person, blue top'),
              matching: find.byType(InkWell),
            )
            .at(i <= 3 ? i - 1 : 0),
      );
      await tester.pump();
    }
    expect(played, isFalse);
    expect(pictures, findsWidgets);
    expect(find.textContaining('3 picked, 1 not it'), findsOneWidget);
    expect(
      tester.widget<FilledButton>(find.byType(FilledButton)).onPressed,
      isNull,
    );
    await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Hi-vis');
    await tester.pump();
    await tester.tap(find.text('Teach it'));
    await tester.pumpAndSettle();
    expect(seen.teachCalls.single, {
      'name': 'Hi-vis',
      'kind': 'person',
      'positives': [1, 2, 3],
      'negatives': [4],
    });
    expect(find.textContaining('Taught "Hi-vis"'), findsOneWidget);
    expect(find.text('Hi-vis (3)'), findsOneWidget);

    // Tapping a class searches for it; an admin can forget one.
    await tester.tap(find.text('Hi-vis (3)'));
    await tester.pumpAndSettle();
    expect(seen.queries.last, 'Hi-vis');
    await tester.tap(find.byTooltip('Forget it').first);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Forget it'));
    await tester.pumpAndSettle();
    expect(seen.taught.map((c) => c.name), ['Hi-vis']);
    board.dispose();
  });
}

/// FakeObjects with free-text search ready, which teaching needs.
class _FreeText implements ObjectSource {
  _FreeText(this.inner);
  final FakeObjects inner;

  @override
  Future<ObjectResults> objects({
    String query = '',
    int? cameraId,
    DateTime? after,
    int limit = 200,
    int? like,
  }) async {
    final r = await inner.objects(query: query, like: like);
    return ObjectResults(
      objects: r.objects,
      understood: r.understood,
      freeText: true,
    );
  }

  @override
  Future<Uint8List> objectPicture(int id) => inner.objectPicture(id);
  @override
  Future<List<TaughtClass>> classes() => inner.classes();
  @override
  Future<TaughtClass> teachClass({
    required String name,
    String kind = '',
    required List<int> positives,
    List<int> negatives = const [],
  }) => inner.teachClass(
    name: name,
    kind: kind,
    positives: positives,
    negatives: negatives,
  );
  @override
  Future<void> deleteClass(int id) => inner.deleteClass(id);
}
