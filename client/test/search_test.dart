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

void main() {
  final now = DateTime.now();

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
}
