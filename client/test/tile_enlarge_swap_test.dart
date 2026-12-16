import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/cameras.dart' show CameraPage;
import 'package:amax_vms/screens/live.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/live_controls.dart' show LiveCameraVideo;
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:amax_vms/windows/monitor_app.dart' show MonitorWall;
import 'package:flutter/gestures.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'board_test.dart' show FakeSource;
import 'shell_test.dart' show app, setSize, admin, hoverOver, videoActions;

/// A view of four tiles: Front, Yard and two empty ones.
CameraView fourTiles() => CameraView(name: 'View 1', cells: [1, 2, null, null]);

/// The Live page in a wide window with Front and Yard on a 2x2 view.
/// [saved] gets each saved copy of the views.
Future<(Board, Views)> pumpTiles(
  WidgetTester tester, {
  List<String>? saved,
  CameraView? view,
  FakeSource? source,
}) async {
  setSize(tester, const Size(1400, 900));
  final board = Board(source ?? FakeSource());
  await board.refresh();
  final views = Views([view ?? fourTiles()], onSave: saved?.add);
  await tester.pumpWidget(app(board, views, admin, actions: videoActions()));
  await tester.pumpAndSettle();
  return (board, views);
}

/// The live tile of camera [id].
Finder tileOf(int id) =>
    find.byWidgetPredicate((w) => w is VideoTile && w.tile.camera.id == id);

/// Whether the tile of camera [id] crops its picture to fill the tile.
bool covers(WidgetTester tester, int id) => tester
    .widget<LiveCameraVideo>(
      find.descendant(of: tileOf(id), matching: find.byType(LiveCameraVideo)),
    )
    .cover;

/// The Enlarge button on the tile of camera [id].
Finder enlargeOn(int id) =>
    find.descendant(of: tileOf(id), matching: find.byTooltip('Enlarge (Z)'));

/// The size of a tile covering the whole grid, inside its margin.
Size wholeGrid(WidgetTester tester) {
  final grid = tester.getSize(find.byType(LayoutGrid));
  return Size(grid.width - 4, grid.height - 4);
}

/// The middle of tile [cell] of a 2x2 view.
Offset cellCentre(WidgetTester tester, int cell) {
  final grid = tester.getRect(find.byType(LayoutGrid));
  final col = cell % 2, row = cell ~/ 2;
  return Offset(
    grid.left + grid.width * (col * 2 + 1) / 4,
    grid.top + grid.height * (row * 2 + 1) / 4,
  );
}

Future<void> doubleTap(WidgetTester tester, Offset at) async {
  await tester.tapAt(at);
  await tester.pump(const Duration(milliseconds: 60));
  await tester.tapAt(at);
  await tester.pumpAndSettle();
}

/// Ctrl+Shift and [arrow].
Future<void> swapKey(WidgetTester tester, LogicalKeyboardKey arrow) async {
  await tester.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
  await tester.sendKeyDownEvent(LogicalKeyboardKey.shiftLeft);
  await tester.sendKeyEvent(arrow);
  await tester.sendKeyUpEvent(LogicalKeyboardKey.shiftLeft);
  await tester.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
  await tester.pumpAndSettle();
}

Future<void> key(WidgetTester tester, LogicalKeyboardKey k) async {
  await tester.sendKeyEvent(k);
  await tester.pumpAndSettle();
}

/// The screen reader actions on the tile of camera [id], by label.
Map<String, VoidCallback> tileActions(WidgetTester tester, int id) {
  final s = tester.widget<Semantics>(
    find
        .ancestor(
          of: tileOf(id),
          matching: find.byWidgetPredicate(
            (w) =>
                w is Semantics &&
                (w.properties.customSemanticsActions?.isNotEmpty ?? false),
          ),
        )
        .first,
  );
  return {
    for (final e in s.properties.customSemanticsActions!.entries)
      e.key.label ?? '': e.value,
  };
}

void main() {
  setUp(() => SharedPreferences.setMockInitialValues({}));

  group('model', () {
    test('a swap moves everything a tile holds, and Undo puts it back', () {
      final saved = <String>[];
      final at = DateTime(2026, 12, 1, 9);
      final views = Views([
        CameraView(
          name: 'Gate',
          cells: [1, null, 2, null],
          tours: {
            2: const CameraTour(cameras: [2, 1]),
          },
          panels: {
            1: const TilePanel(
              kind: PanelKind.web,
              title: 'Weather',
              url: 'https://example.com',
            ),
          },
          items: {
            0: [const TileItem(kind: 'button', id: 5)],
          },
          armed: {3},
          alarms: {2: TileAlarm(alarmId: 9, cameraId: 2, at: at)},
        ),
      ], onSave: saved.add);
      final before = views.encode();
      final view = views.current;

      final one = views.swap(0, 1)!;
      expect(view.cells.take(2), [null, 1]);
      expect(view.panels.keys, [0]);
      expect(view.items.keys, [1]);
      expect(views.selectedCell, 1, reason: 'the moved tile stays selected');
      expect(saved, hasLength(1), reason: 'saved like any other change');

      final two = views.swap(2, 3)!;
      expect(view.cells.skip(2), [null, 2]);
      expect(view.tours.keys, [3]);
      expect(view.alarms.keys, [3]);
      expect(view.armed, {2}, reason: 'Arm for alarms goes with the tile');
      expect(saved, hasLength(2));

      expect(views.undoSwap(two), isTrue);
      expect(views.undoSwap(one), isTrue);
      expect(views.encode(), before, reason: 'exactly as it was');
      expect(views.selectedCell, 0);
      expect(saved, hasLength(4));
      // What was saved reads back with the swap.
      views.swap(0, 3);
      final read = Views.decode(saved.last)!;
      expect(read.current.cells, [null, null, 2, 1]);
      expect(read.current.items.keys, [3]);
      expect(read.current.armed, {0});
    });

    test('a tile moves to an empty one; nothing to move does nothing', () {
      final views = Views([fourTiles()]);
      expect(views.swap(0, 0), isNull);
      expect(views.swap(2, 3), isNull, reason: 'both empty');
      expect(views.swap(0, 9), isNull);
      final s = views.swap(1, 3)!;
      expect(views.current.cells, [1, null, null, 2]);
      // The layout changed since: Undo can't put it back. The cameras keep
      // their order in the new layout, without the empty tiles between.
      views.setColumns(3);
      expect(views.undoSwap(s), isFalse);
      expect(views.current.cells.take(4), [1, 2, null, null]);
    });

    test('an enlarged tile is not saved and goes back on changes', () {
      final saved = <String>[];
      final views = Views([
        fourTiles(),
        CameraView(name: 'View 2', cells: [2]),
      ], onSave: saved.add);
      views.enlarge(1);
      expect(views.enlarged, 1);
      expect(views.selectedCell, 1);
      expect(saved, isEmpty, reason: 'not saved');
      expect(views.encode(), isNot(contains('enlarged')));
      // Selecting another tile enlarges that one instead.
      views.selectCell(0);
      expect(views.enlarged, 0);
      views.toggleEnlarged(0);
      expect(views.enlarged, isNull);

      views.enlarge(9);
      expect(views.enlarged, isNull, reason: 'no such tile');

      views.enlarge(0);
      views.swap(0, 1);
      expect(views.enlarged, isNull, reason: 'a swap restores');

      views.enlarge(0);
      views.select(1);
      views.select(0);
      expect(views.enlarged, isNull, reason: 'another view opened');

      views.enlarge(0);
      views.setColumns(3);
      expect(views.enlarged, isNull, reason: 'the layout changed');
    });

    test('a camera picked while a tile is enlarged goes in that tile', () {
      final views = Views([fourTiles()]);
      views.enlarge(0);
      views.place(views.selectedCell, 3);
      expect(views.current.cells, [3, 2, null, null]);
      expect(views.enlarged, 0, reason: 'it stays enlarged');
      expect(views.selectedCell, 0, reason: 'and selected, so it shows');
      views.place(views.selectedCell, 4);
      expect(views.current.cells, [4, 2, null, null]);
      expect(views.selectedCell, 0);
      // Z puts back the tile in sight, not one under it.
      views.toggleEnlarged(views.selectedCell);
      expect(views.enlarged, isNull);
      // Without an enlarged tile, picking moves on to the next empty one.
      views.place(views.selectedCell, 1);
      expect(views.current.cells, [1, 2, null, null]);
      expect(views.selectedCell, 2);

      // A camera put in a tile under the enlarged one shows the grid.
      views.enlarge(1);
      views.place(3, 5);
      expect(views.current.cells, [1, 2, null, 5]);
      expect(views.enlarged, isNull);
      expect(views.selectedCell, 2);
      // So does taking a tile off the view.
      views.enlarge(0);
      views.clear(3);
      expect(views.enlarged, isNull);
      expect(views.selectedCell, 3);
    });

    test('a tile enlarged before another view opened stays put back', () {
      // A full view: an alarm opens a view of its own, then closes.
      final views = Views([
        CameraView(name: 'View 1', cells: [1, 2, 3, 4]),
      ]);
      views.enlarge(1);
      final p = views.routeAlarm(alarmId: 7, cameraId: 9)!;
      expect(views.selected, p.view);
      expect(views.enlarged, isNull);
      views.keepAlarms((_) => false);
      expect(views.current.name, 'View 1');
      expect(views.selectedCell, 0);
      expect(views.enlarged, isNull, reason: 'not over the selected tile');

      // An alarm view, full, with its first tile enlarged: the next alarm
      // replaces the oldest, under it, so the grid shows again.
      final alarms = Views([
        CameraView(name: 'View 1', cells: [1, 2, 3, 4]),
      ]);
      for (var i = 0; i < 4 * maxAlarmViews; i++) {
        alarms.routeAlarm(
          alarmId: i,
          cameraId: 10 + i,
          at: DateTime(2026, 12, 1, 9, i),
        );
      }
      final last = alarms.views.lastIndexWhere((v) => v.forAlarms);
      alarms.select(last);
      final oldest = alarms.current.alarms.entries
          .reduce((a, b) => b.value.at.isBefore(a.value.at) ? b : a)
          .key;
      final other = oldest == 0 ? 1 : 0;
      alarms.enlarge(other);
      final q = alarms.routeAlarm(alarmId: 99, cameraId: 99)!;
      expect((q.view, q.cell), (last, oldest));
      expect(alarms.enlarged, isNull, reason: 'the new alarm shows');

      // Deleting the open view opens the next one, with nothing enlarged.
      final two = Views([
        CameraView(name: 'View 1', cells: [1, 2, 3, 4]),
        CameraView(name: 'View 2', cells: [1, 2, 3, 4]),
      ]);
      two.select(1);
      two.enlarge(2);
      final gone = two.remove(1)!;
      expect(two.enlarged, isNull);
      two.restore(1, gone);
      expect(two.enlarged, isNull, reason: 'not when it comes back either');
      expect(two.selectedCell, 0);
    });
  });

  group('screen', () {
    testWidgets('double click enlarges and restores, keeping the video', (
      tester,
    ) async {
      final (_, views) = await pumpTiles(tester);
      final small = tester.getSize(tileOf(1));
      // Tiles show the whole picture unless set to fill.
      expect(find.text('full:cam1_lo'), findsOneWidget);
      final video = tester.element(find.text('full:cam1_lo'));

      expect(covers(tester, 1), isFalse, reason: 'the whole picture shows');

      await doubleTap(tester, tester.getCenter(tileOf(1)));
      expect(views.enlarged, 0);
      expect(find.byType(CameraPage), findsNothing);
      expect(tester.getSize(tileOf(1)), wholeGrid(tester));
      // The full stream connects under the small one, which plays on for
      // a moment: no reconnect, and no black picture. Both show the whole
      // picture, as the camera page does, not cut to the grid's shape.
      expect(find.text('full:cam1_hi'), findsOneWidget);
      expect(tester.element(find.text('full:cam1_lo')), same(video));
      expect(covers(tester, 1), isFalse);
      await tester.pump(streamHandOver);
      expect(find.text('full:cam1_lo'), findsNothing);
      expect(find.text('full:cam1_hi'), findsOneWidget);

      await doubleTap(tester, tester.getCenter(tileOf(1)));
      expect(views.enlarged, isNull);
      expect(tester.getSize(tileOf(1)), small);
      expect(covers(tester, 1), isFalse);
      await tester.pump(streamHandOver);
      expect(find.text('full:cam1_lo'), findsOneWidget);
      expect(find.text('full:cam1_hi'), findsNothing);
    });

    testWidgets('Enlarge and Restore buttons, Z and Esc', (tester) async {
      final saved = <String>[];
      final (_, views) = await pumpTiles(tester, saved: saved);
      final hidden = find.ancestor(
        of: tileOf(1),
        matching: find.byWidgetPredicate(
          (w) => w is ExcludeSemantics && w.excluding,
        ),
      );
      expect(hidden, findsNothing);
      await hoverOver(tester, tileOf(2));
      await tester.tap(
        find.descendant(of: tileOf(2), matching: find.byTooltip('Enlarge (Z)')),
      );
      // A tile's buttons wait to see whether a click is a double click.
      await tester.pump(kDoubleTapTimeout);
      await tester.pumpAndSettle();
      expect(views.enlarged, 1);
      expect(views.selectedCell, 1);
      // The other tiles are out of reach under it.
      expect(hidden, findsOneWidget);
      await hoverOver(tester, tileOf(2));
      await tester.tap(
        find.descendant(
          of: tileOf(2),
          matching: find.byTooltip('Restore (Esc)'),
        ),
      );
      await tester.pump(kDoubleTapTimeout);
      await tester.pumpAndSettle();
      expect(views.enlarged, isNull);
      expect(hidden, findsNothing);

      await key(tester, LogicalKeyboardKey.digit1);
      await key(tester, LogicalKeyboardKey.keyZ);
      expect(views.enlarged, 0);
      await key(tester, LogicalKeyboardKey.keyZ);
      expect(views.enlarged, isNull);
      await key(tester, LogicalKeyboardKey.keyZ);
      await key(tester, LogicalKeyboardKey.escape);
      expect(views.enlarged, isNull);
      expect(saved, isEmpty, reason: 'enlarging is not saved');
      await tester.pump(streamHandOver);
    });

    testWidgets('cameras picked from the list go in the enlarged tile', (
      tester,
    ) async {
      final (_, views) = await pumpTiles(tester);
      Future<void> pick(String name) async {
        await tester.tap(
          find.descendant(
            of: find.byType(CameraList),
            matching: find.text(name),
          ),
        );
        await tester.pump(kDoubleTapTimeout);
        await tester.pumpAndSettle();
      }

      await key(tester, LogicalKeyboardKey.digit1);
      await key(tester, LogicalKeyboardKey.keyZ);
      expect(views.enlarged, 0);
      await pick('Yard');
      expect(views.current.cells, [2, 2, null, null]);
      expect(views.enlarged, 0);
      expect(views.selectedCell, 0, reason: 'the tile in sight');
      await pick('Front');
      expect(views.current.cells, [1, 2, null, null]);
      expect(views.selectedCell, 0);
      // Z puts that tile back, rather than enlarge one under it.
      await key(tester, LogicalKeyboardKey.keyZ);
      expect(views.enlarged, isNull);
      expect(views.selectedCell, 0);
      await tester.pump(streamHandOver);
    });

    for (final cols in [4, 5]) {
      testWidgets('at 200% text a $cols by $cols tile leaves Enlarge out '
          'where its bar has no room', (tester) async {
        tester.platformDispatcher.textScaleFactorTestValue = 2;
        addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
        // On 5 by 5, Yard is online, with nothing beside its name: room
        // for Enlarge. Offline, the word takes the room on 4 by 4.
        final source = FakeSource();
        if (cols == 5) {
          source.st = const ServerStatus(
            available: true,
            streams: [
              StreamStatus(
                cameraId: 1,
                role: 'hi',
                online: true,
                recording: true,
                viewers: 0,
              ),
              StreamStatus(
                cameraId: 2,
                role: 'hi',
                online: true,
                recording: false,
                viewers: 0,
              ),
            ],
          );
        }
        final (_, views) = await pumpTiles(
          tester,
          source: source,
          view: CameraView(name: 'View 1', columns: cols, cells: [1, 2]),
        );
        for (final id in [1, 2]) {
          await hoverOver(tester, tileOf(id));
          await tester.pumpAndSettle();
          expect(tester.takeException(), isNull, reason: 'nothing overflows');
        }
        // Front records: on a small tile its recording dot has no word,
        // so a short name, the dot and the menu leave room for Enlarge.
        expect(enlargeOn(1), findsOneWidget);
        expect(enlargeOn(2), cols == 5 ? findsOneWidget : findsNothing);
        // Z still enlarges a tile without the button, and the bar of a
        // tile as big as the grid has room for Restore.
        await key(tester, LogicalKeyboardKey.digit2);
        await key(tester, LogicalKeyboardKey.keyZ);
        expect(views.enlarged, 1);
        await hoverOver(tester, tileOf(2));
        expect(
          find.descendant(
            of: tileOf(2),
            matching: find.byTooltip('Restore (Esc)'),
          ),
          findsOneWidget,
        );
        expect(tester.takeException(), isNull);
        await tester.pump(streamHandOver);
      });
    }

    testWidgets('at standard text size every tile has Enlarge', (tester) async {
      await pumpTiles(
        tester,
        view: CameraView(name: 'View 1', columns: 4, cells: [1, 2]),
      );
      expect(enlargeOn(1), findsOneWidget);
      expect(enlargeOn(2), findsOneWidget);
    });

    testWidgets('an extra window for another monitor takes Z and Esc', (
      tester,
    ) async {
      setSize(tester, const Size(1400, 900));
      final board = Board(FakeSource());
      await board.refresh();
      final views = Views([fourTiles()]);
      var escaped = 0;
      // As the extra window puts the wall's keys around its tiles.
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.dark),
          home: Builder(
            builder: (context) => CallbackShortcuts(
              bindings: wallKeys(
                context,
                views: views,
                board: board,
                onEscape: () => escaped++,
              ),
              child: Focus(
                autofocus: true,
                child: Scaffold(
                  body: MonitorWall(
                    board: board,
                    views: views,
                    user: admin,
                    actions: videoActions(),
                  ),
                ),
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      await key(tester, LogicalKeyboardKey.keyZ);
      expect(views.enlarged, 0);
      expect(find.text('full:cam1_hi'), findsOneWidget);
      await key(tester, LogicalKeyboardKey.escape);
      expect(views.enlarged, isNull);
      expect(escaped, 0, reason: 'Esc puts the tile back first');
      await key(tester, LogicalKeyboardKey.escape);
      expect(escaped, 1, reason: 'then leaves full screen');
      await swapKey(tester, LogicalKeyboardKey.arrowRight);
      expect(views.current.cells, [2, 1, null, null]);
      expect(find.text('Swapped Front and Yard.'), findsOneWidget);
      await tester.pump(streamHandOver);
      board.dispose();
    });

    testWidgets('a tile grows in steps, or at once with reduced motion', (
      tester,
    ) async {
      final (_, views) = await pumpTiles(tester);
      final whole = wholeGrid(tester);
      views.enlarge(0);
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 50));
      expect(tester.getSize(tileOf(1)).width, lessThan(whole.width));
      await tester.pumpAndSettle();
      expect(tester.getSize(tileOf(1)), whole);
      views.enlarge(null);
      await tester.pumpAndSettle();

      tester.platformDispatcher.accessibilityFeaturesTestValue =
          const FakeAccessibilityFeatures(disableAnimations: true);
      addTearDown(
        tester.platformDispatcher.clearAccessibilityFeaturesTestValue,
      );
      await tester.pump();
      views.enlarge(0);
      await tester.pump();
      expect(tester.getSize(tileOf(1)), whole);
      await tester.pump(streamHandOver);
    });

    testWidgets('full screen: Z enlarges, Esc restores, then leaves', (
      tester,
    ) async {
      final (_, views) = await pumpTiles(tester);
      await key(tester, LogicalKeyboardKey.f11);
      expect(find.text('Exit full screen (Esc)'), findsOneWidget);
      await key(tester, LogicalKeyboardKey.keyZ);
      expect(views.enlarged, 0);
      await key(tester, LogicalKeyboardKey.escape);
      expect(views.enlarged, isNull);
      expect(find.text('Exit full screen (Esc)'), findsOneWidget);
      await swapKey(tester, LogicalKeyboardKey.arrowRight);
      expect(views.current.cells.take(2), [2, 1]);
      await key(tester, LogicalKeyboardKey.escape);
      expect(find.text('Exit full screen (Esc)'), findsNothing);
      await tester.pump(streamHandOver);
    });

    testWidgets('drag a tile onto another to swap them, with Undo', (
      tester,
    ) async {
      final saved = <String>[];
      final (_, views) = await pumpTiles(tester, saved: saved);
      final g = await tester.startGesture(
        tester.getCenter(tileOf(1)),
        kind: PointerDeviceKind.mouse,
      );
      await g.moveBy(const Offset(4, 0));
      await tester.pump();
      await g.moveTo(cellCentre(tester, 1));
      await tester.pump();
      expect(find.text('Swap with Yard'), findsOneWidget);
      await g.up();
      await g.removePointer();
      await tester.pumpAndSettle();
      expect(views.current.cells, [2, 1, null, null]);
      expect(views.selectedCell, 1);
      expect(find.text('Swapped Front and Yard.'), findsOneWidget);
      expect(Views.decode(saved.last)!.current.cells, [2, 1, null, null]);

      await tester.tap(find.text('Undo'));
      await tester.pumpAndSettle();
      expect(views.current.cells, [1, 2, null, null]);
      expect(Views.decode(saved.last)!.current.cells, [1, 2, null, null]);
      await tester.pump(streamHandOver);
    });

    testWidgets('drag a tile onto an empty one to move it there', (
      tester,
    ) async {
      final (_, views) = await pumpTiles(tester);
      final g = await tester.startGesture(
        tester.getCenter(tileOf(1)),
        kind: PointerDeviceKind.mouse,
      );
      await g.moveBy(const Offset(4, 4));
      await tester.pump();
      await g.moveTo(cellCentre(tester, 3));
      await tester.pump();
      expect(find.text('Move here'), findsOneWidget);
      await g.up();
      await g.removePointer();
      await tester.pumpAndSettle();
      expect(views.current.cells, [null, 2, null, 1]);
      expect(find.text('Moved Front to tile 4.'), findsOneWidget);
      // An empty tile has nothing to drag.
      final e = await tester.startGesture(
        cellCentre(tester, 0),
        kind: PointerDeviceKind.mouse,
      );
      await e.moveBy(const Offset(4, 4));
      await e.moveTo(cellCentre(tester, 1));
      await tester.pump();
      expect(find.text('Move here'), findsNothing);
      expect(find.textContaining('Swap with'), findsNothing);
      await e.up();
      await e.removePointer();
      await tester.pumpAndSettle();
      expect(views.current.cells, [null, 2, null, 1]);

      // A drag from one of a tile's buttons is not a tile drag. The
      // buttons show while the mouse is over the tile.
      final b = await tester.createGesture(kind: PointerDeviceKind.mouse);
      await b.addPointer(location: tester.getCenter(tileOf(1)));
      await tester.pumpAndSettle();
      final button = tester.getCenter(
        find.descendant(of: tileOf(1), matching: find.byTooltip('Enlarge (Z)')),
      );
      await b.moveTo(button);
      await tester.pump();
      await b.down(button);
      await b.moveBy(const Offset(4, 4));
      await b.moveTo(cellCentre(tester, 1));
      await tester.pump();
      expect(find.textContaining('Swap with'), findsNothing);
      await b.up();
      await b.removePointer();
      await tester.pumpAndSettle();
      expect(views.current.cells, [null, 2, null, 1]);
    });

    testWidgets('on a touch screen a tile is held, then dragged', (
      tester,
    ) async {
      final (_, views) = await pumpTiles(tester);
      // A quick swipe doesn't move the tile.
      final swipe = await tester.startGesture(tester.getCenter(tileOf(1)));
      await swipe.moveBy(const Offset(40, 0));
      await tester.pump(const Duration(milliseconds: 500));
      await swipe.moveTo(cellCentre(tester, 1));
      await swipe.up();
      await tester.pumpAndSettle();
      expect(views.current.cells, [1, 2, null, null]);

      final g = await tester.startGesture(tester.getCenter(tileOf(1)));
      await tester.pump(tileHoldToDrag + const Duration(milliseconds: 20));
      await g.moveTo(cellCentre(tester, 1));
      await tester.pump();
      expect(find.text('Swap with Yard'), findsOneWidget);
      await g.up();
      await g.removePointer();
      await tester.pumpAndSettle();
      expect(views.current.cells, [2, 1, null, null]);

      // Held and let go without dragging: the tile's menu.
      final hold = await tester.startGesture(tester.getCenter(tileOf(2)));
      await tester.pump(const Duration(milliseconds: 700));
      await hold.up();
      await tester.pumpAndSettle();
      expect(find.text('Open camera page'), findsOneWidget);
      expect(views.current.cells, [2, 1, null, null]);
    });

    testWidgets('keys, the tile menu and screen readers move tiles', (
      tester,
    ) async {
      final (_, views) = await pumpTiles(tester);
      await key(tester, LogicalKeyboardKey.digit1);
      await swapKey(tester, LogicalKeyboardKey.arrowRight);
      expect(views.current.cells, [2, 1, null, null]);
      expect(views.selectedCell, 1);
      expect(find.text('Swapped Front and Yard.'), findsOneWidget);
      await swapKey(tester, LogicalKeyboardKey.arrowDown);
      expect(views.current.cells, [2, null, null, 1]);
      expect(find.text('Moved Front to tile 4.'), findsOneWidget);
      await swapKey(tester, LogicalKeyboardKey.arrowDown);
      expect(views.current.cells, [2, null, null, 1], reason: 'at the edge');

      // Move to tile… from the tile's menu.
      await tester.tapAt(
        tester.getCenter(tileOf(2)),
        buttons: kSecondaryMouseButton,
      );
      await tester.pumpAndSettle();
      expect(find.text('Open camera page'), findsOneWidget);
      expect(find.text('Enlarge'), findsOneWidget);
      await tester.tap(find.text('Move to tile…'));
      await tester.pumpAndSettle();
      expect(find.text('Move Yard to'), findsOneWidget);
      expect(find.text('Swap with Front'), findsOneWidget);
      expect(find.text('Empty: move here'), findsNWidgets(2));
      await tester.tap(find.text('Tile 2'));
      await tester.pumpAndSettle();
      expect(views.current.cells, [null, 2, null, 1]);
      expect(find.text('Moved Yard to tile 2.'), findsOneWidget);

      // Screen reader actions: enlarge, and move to a tile beside it.
      final actions = tileActions(tester, 2);
      expect(
        actions.keys,
        containsAll(['Enlarge tile', 'Move left', 'Move down']),
      );
      expect(actions.keys, isNot(contains('Move right')));
      actions['Move left']!();
      await tester.pumpAndSettle();
      expect(views.current.cells, [2, null, null, 1]);
      tileActions(tester, 1)['Enlarge tile']!();
      await tester.pumpAndSettle();
      expect(views.enlarged, 3);
      expect(tileActions(tester, 1).keys, contains('Restore tile'));

      // Open camera page moved to the menu.
      views.enlarge(null);
      await tester.pumpAndSettle();
      await tester.tapAt(
        tester.getCenter(tileOf(2)),
        buttons: kSecondaryMouseButton,
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('Open camera page'));
      await tester.pumpAndSettle();
      expect(find.byType(CameraPage), findsOneWidget);
      await tester.pump(streamHandOver);
    });

    testWidgets('a panel is dragged and enlarged by its bar', (tester) async {
      final (_, views) = await pumpTiles(
        tester,
        view: CameraView(
          name: 'View 1',
          cells: [1, null, null, null],
          panels: {
            1: const TilePanel(
              kind: PanelKind.web,
              title: 'Weather',
              url: 'https://example.com',
            ),
          },
        ),
      );
      final bar = find.text('Weather');
      expect(bar, findsOneWidget);
      await doubleTap(tester, tester.getCenter(bar));
      expect(views.enlarged, 1);
      await doubleTap(tester, tester.getCenter(bar));
      expect(views.enlarged, isNull);

      final g = await tester.startGesture(
        tester.getCenter(bar),
        kind: PointerDeviceKind.mouse,
      );
      await g.moveBy(const Offset(4, 0));
      await tester.pump();
      await g.moveTo(cellCentre(tester, 0));
      await tester.pump();
      expect(find.text('Swap with Front'), findsOneWidget);
      await g.up();
      await g.removePointer();
      await tester.pumpAndSettle();
      expect(views.current.cells, [null, 1, null, null]);
      expect(views.current.panels.keys, [0]);
      expect(find.text('Swapped Weather and Front.'), findsOneWidget);
    });
  });
}
