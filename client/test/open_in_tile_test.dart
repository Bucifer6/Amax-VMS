import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/live.dart' show LivePage;
import 'package:amax_vms/screens/playback_controls.dart';
import 'package:amax_vms/screens/shell.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/timeline.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;
import 'search_test.dart' show FakeBookmarks;

const operator = User(id: 3, username: 'sam', role: 'operator');

/// What the Live page's review played: the camera, the moment and the
/// timeline it first showed.
typedef Opened = ({int camera, DateTime? at, TimelineView? view});

void main() {
  final time = DateTime.now().subtract(const Duration(hours: 2));
  final alarm = Alarm(id: 12, cameraId: 2, kind: 'tamper', started: time);
  final mark = Bookmark(
    id: 5,
    cameraId: 2,
    start: time,
    end: time.add(const Duration(minutes: 2)),
    note: 'Van at the gate',
    by: 'sam',
  );

  Future<(Board, Views, List<Opened>)> open(
    WidgetTester tester, {
    Size size = const Size(1600, 1000),
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final board = Board(FakeSource()..alarmList = [alarm]);
    await board.refresh();
    addTearDown(board.dispose);
    final views = Views.starter([1]);
    views.setColumns(2);
    // The second tile, empty, is the one picked.
    views.selectCell(1);
    final opened = <Opened>[];
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: HomeShell(
          board: board,
          views: views,
          user: operator,
          theme: ThemeChoice(),
          onLogout: () {},
          bookmarks: FakeBookmarks([mark]),
          actions: VmsActions(
            reviewPlayer: (camera, stream, at, onPosition) => Builder(
              builder: (context) {
                opened.add((
                  camera: camera.id,
                  at: at,
                  view: PlaybackStart.of(context)?.viewFor(at),
                ));
                return Text('Review camera ${camera.id}');
              },
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    return (board, views, opened);
  }

  /// What Open in tile should have done: camera 2 in the picked tile, at
  /// the moment itself, with a minute of timeline around it.
  void openedInTile(Views views, List<Opened> opened, DateTime at) {
    expect(find.text('Review camera 2'), findsOneWidget);
    expect(views.current.cells[1], 2);
    expect(views.selectedCell, 1);
    expect(opened.last.at, at);
    expect(
      opened.last.view,
      TimelineView.around(at, const Duration(minutes: 1)),
    );
  }

  Future<void> goTo(WidgetTester tester, String page) async {
    await tester.tap(find.text(page).last);
    await tester.pumpAndSettle();
  }

  testWidgets('an alarm opens in the selected tile at its moment', (
    tester,
  ) async {
    final (_, views, opened) = await open(tester);
    // A wide Alarms page opens the first alarm beside the queue.
    await goTo(tester, 'Alarms');
    await tester.tap(find.widgetWithText(OutlinedButton, 'Open in tile'));
    await tester.pumpAndSettle();
    openedInTile(views, opened, time);
  });

  testWidgets('an alarm on its own page closes it to show the tile', (
    tester,
  ) async {
    // Wide enough for tiles, too narrow for the queue beside the alarm.
    final (_, views, opened) = await open(tester, size: const Size(920, 900));
    await goTo(tester, 'Alarms');
    await tester.tap(find.text('Tampering on Yard'));
    await tester.pumpAndSettle();
    expect(find.widgetWithText(OutlinedButton, 'Open in tile'), findsOne);
    await tester.tap(find.widgetWithText(OutlinedButton, 'Open in tile'));
    await tester.pumpAndSettle();
    openedInTile(views, opened, time);
    expect(find.widgetWithText(OutlinedButton, 'Open in tile'), findsNothing);
  });

  testWidgets('a later Recordings from a tile shows the whole day', (
    tester,
  ) async {
    final (board, views, opened) = await open(tester);
    await goTo(tester, 'Alarms');
    await tester.tap(find.widgetWithText(OutlinedButton, 'Open in tile'));
    await tester.pumpAndSettle();
    openedInTile(views, opened, time);
    // Back to live, then a tile's Recordings, which asks for no stretch.
    await tester.tap(
      find.descendant(
        of: find.byType(SegmentedButton<bool>),
        matching: find.text('Live'),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Review camera 2'), findsNothing);
    final live = tester.widget<LivePage>(find.byType(LivePage));
    final at = DateTime.now().subtract(const Duration(seconds: 30));
    live.actions.recordings!(
      tester.element(find.byType(LivePage)),
      board.tile(1)!.camera,
      board.media.fullStream(1)!,
      at: at,
    );
    await tester.pumpAndSettle();
    expect(find.text('Review camera 1'), findsOneWidget);
    expect(opened.last.camera, 1);
    expect(opened.last.view, isNull, reason: 'no stale one-minute view');
  });

  testWidgets('a search result opens the same way', (tester) async {
    final (_, views, opened) = await open(tester);
    await goTo(tester, 'Search');
    expect(find.text('Van at the gate'), findsOneWidget);
    final row = find.ancestor(
      of: find.text('Van at the gate'),
      matching: find.byType(ListTile),
    );
    await tester.tap(
      find.descendant(of: row, matching: find.byTooltip('Open in tile')),
    );
    await tester.pumpAndSettle();
    openedInTile(views, opened, time);

    // Playing it instead opens there too, on a desktop, with the
    // timeline fitted to the bookmark's two minutes.
    await goTo(tester, 'Search');
    await tester.tap(find.text('Van at the gate'));
    await tester.pumpAndSettle();
    expect(find.text('Review camera 2'), findsOneWidget);
    expect(opened.last.at, time.subtract(const Duration(seconds: 10)));
    expect(
      opened.last.view,
      TimelineView.around(
        time.add(const Duration(minutes: 1)),
        const Duration(minutes: 3),
      ),
    );
  });

  testWidgets('a phone has no tiles to open in', (tester) async {
    tester.view.physicalSize = const Size(400, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final board = Board(FakeSource()..alarmList = [alarm]);
    await board.refresh();
    addTearDown(board.dispose);
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: HomeShell(
          board: board,
          views: Views.starter([1]),
          user: operator,
          theme: ThemeChoice(),
          onLogout: () {},
          bookmarks: FakeBookmarks([mark]),
          actions: VmsActions(
            recordings: (context, camera, stream, {at}) {},
            reviewPlayer: (camera, stream, at, onPosition) =>
                const Text('Review'),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.byTooltip('Open in tile'), findsNothing);
    expect(find.text('Open in tile'), findsNothing);
  });
}
