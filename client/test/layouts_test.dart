import 'package:amax_vms/screens/layout_editor.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/layout_canvas.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter/foundation.dart'
    show debugDefaultTargetPlatformOverride;
import 'package:flutter/gestures.dart'
    show PointerDeviceKind, kSecondaryMouseButton;
import 'package:flutter/rendering.dart' show RendererBinding;
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'board_test.dart' show FakeSource;
import 'keyboard_test.dart' show highlighted, paletteBox, press;
import 'shell_test.dart' show admin, app, setSize;

/// A preset by its old name.
TileLayout preset(String name) =>
    TileLayout.presets.firstWhere((p) => p.$1 == name).$2;

void main() {
  group('join and split', () {
    test('join makes two tiles side by side one', () {
      final (joined, from) = TileLayout.grid(3).join(0, 1);
      expect(joined.tiles, hasLength(8));
      expect(joined.tiles.first, const TileRect(0, 0, cols: 2));
      expect(from.first, [0, 1]);
      expect(from[1], [2], reason: 'the top right square was tile 2');
      expect(joined.name, '8 tiles');
    });

    test('join grows until no tile sticks out', () {
      // The big tile and the square under it take the square beside that.
      final (joined, from) = preset('1 + 5').join(0, 3);
      expect(joined, TileLayout.spotlight);
      expect(from, [
        [0, 3, 4],
        [1],
        [2],
        [5],
      ]);
      // A wide tile on top and a wide tile below, out of step.
      final stepped = TileLayout.of(2, 3, const [
        TileRect(0, 0, cols: 2),
        TileRect(0, 2),
        TileRect(1, 0),
        TileRect(1, 1, cols: 2),
      ])!;
      final (all, from2) = stepped.join(0, 2);
      expect(all.tiles.single, const TileRect(0, 0, rows: 2, cols: 3));
      expect(from2.single, [0, 1, 2, 3]);
    });

    test('splitLine parts a tile side by side; the left part keeps it', () {
      final (split, from) = preset('1 + 5').splitLine(0, Axis.vertical, 1);
      expect(split.tiles, hasLength(7));
      expect(split.tiles.take(2), const [
        TileRect(0, 0, rows: 2),
        TileRect(0, 1, rows: 2),
      ]);
      expect(from, [
        [0],
        <int>[],
        [1],
        [2],
        [3],
        [4],
        [5],
      ]);
      expect(split.name, '7 tiles');
    });

    test('splitLine parts a tile one above the other', () {
      final (split, from) = preset('1 + 5').splitLine(0, Axis.horizontal, 1);
      expect(split.tiles.first, const TileRect(0, 0, cols: 2));
      expect(split.tiles[2], const TileRect(1, 0, cols: 2));
      expect(from, [
        [0],
        [1],
        <int>[],
        [2],
        [3],
        [4],
        [5],
      ]);
      // Joining the two parts again gives the layout back.
      expect(split.join(0, 2).$1, preset('1 + 5'));
    });

    test('splitLine only takes a line that crosses the tile', () {
      final l = preset('1 + 5');
      for (final (index, axis, at) in [
        (0, Axis.vertical, 0),
        (0, Axis.vertical, 2),
        (0, Axis.horizontal, 2),
        (0, Axis.vertical, -1),
        (1, Axis.vertical, 2),
        (1, Axis.horizontal, 1),
        (5, Axis.vertical, 3),
      ]) {
        expect(
          () => l.splitLine(index, axis, at),
          throwsArgumentError,
          reason: '$index $axis $at',
        );
      }
      expect(() => l.splitLine(6, Axis.vertical, 1), throwsRangeError);
    });

    test('a split carries the camera to the first part only', () {
      final view = CameraView(
        name: 'Yard',
        layout: preset('1 + 5'),
        cells: [7, 8, 9],
        tours: {
          1: const CameraTour(cameras: [8, 9]),
        },
      );
      final (l, from) = view.layout.splitLine(0, Axis.vertical, 1);
      view.relayout(l, from);
      expect(view.cells.take(4), [7, null, 8, 9]);
      expect(view.tours.keys, [2], reason: 'the tour moved with its tile');
    });

    test('a join line knows every tile its click takes in', () {
      const size = Size(300, 300);
      final l = preset('1 + 5');
      // Beside the big tile: it, the square there and the square under.
      final line = l.lineAt(size, const Offset(200, 50))!;
      final joined = line.joinedIn(l)!;
      expect(joined, const TileRect(0, 0, rows: 2, cols: 3));
      expect(l.tilesIn(joined), [0, 1, 2]);
      final (after, from) = line.applyTo(l);
      expect(after.tiles.first, joined);
      expect(from.first, l.tilesIn(joined));
      // Between two squares: just the two.
      final two = l.lineAt(size, const Offset(100, 250))!;
      expect(l.tilesIn(two.joinedIn(l)!), [3, 4]);
      // A split line takes in nothing more.
      expect(l.lineAt(size, const Offset(100, 50))!.joinedIn(l), isNull);
      // A pick grows the same way as a join: here, to the whole grid.
      expect(
        l.grow(const TileRect(1, 1, rows: 2, cols: 2)),
        const TileRect(0, 0, rows: 3, cols: 3),
      );
      expect(l.tilesIn(l.grow(const TileRect(1, 1, rows: 2, cols: 2))), [
        0,
        1,
        2,
        3,
        4,
        5,
      ]);
    });

    test('beside finds the neighbouring tile on each side', () {
      final l = preset('1 + 5');
      expect(l.beside(0, AxisDirection.right), 1);
      expect(l.beside(0, AxisDirection.down), 3);
      expect(l.beside(0, AxisDirection.left), -1);
      expect(l.beside(0, AxisDirection.up), -1);
      expect(l.beside(2, AxisDirection.left), 0);
      expect(l.beside(4, AxisDirection.up), 0);
      expect(l.beside(5, AxisDirection.right), -1);
    });
  });

  group('lineAt', () {
    const size = Size(300, 300);

    test('a line between two tiles joins them', () {
      final grid = TileLayout.grid(3);
      final line = grid.lineAt(size, const Offset(100, 50))!;
      expect(line.action, LineAction.join);
      expect((line.a, line.b), (0, 1));
      expect(line.axis, Axis.vertical);
      expect((line.at, line.start, line.end), (1, 0, 1));
      expect(line.segment, const Rect.fromLTRB(100, 0, 100, 100));
      expect(line.applyTo(grid).$1, grid.join(0, 1).$1);

      final across = grid.lineAt(size, const Offset(250, 196))!;
      expect(across.joins, isTrue);
      expect((across.a, across.b), (5, 8));
      expect(across.axis, Axis.horizontal);
      expect(across.segment, const Rect.fromLTRB(200, 200, 300, 200));
    });

    test('a line inside a merged tile splits it, across the whole tile', () {
      final l = preset('1 + 5');
      final down = l.lineAt(size, const Offset(102, 150))!;
      expect(down.action, LineAction.split);
      expect(down.index, 0);
      expect(
        (down.axis, down.at, down.start, down.end),
        (Axis.vertical, 1, 0, 2),
      );
      expect(down.segment, const Rect.fromLTRB(100, 0, 100, 200));
      expect(down.applyTo(l).$1, l.splitLine(0, Axis.vertical, 1).$1);

      final across = l.lineAt(size, const Offset(30, 95))!;
      expect(across.action, LineAction.split);
      expect((across.axis, across.at), (Axis.horizontal, 1));
      expect(across.segment, const Rect.fromLTRB(0, 100, 200, 100));

      // Beside the big tile, the edge it shares with each square joins.
      final top = l.lineAt(size, const Offset(200, 50))!;
      expect((top.action, top.a, top.b), (LineAction.join, 0, 1));
      expect((top.start, top.end), (0, 1));
      final next = l.lineAt(size, const Offset(200, 150))!;
      expect((next.a, next.b, next.start, next.end), (0, 2, 1, 2));
      expect(next.segment, const Rect.fromLTRB(200, 100, 200, 200));
    });

    test('only within reach of the line', () {
      final grid = TileLayout.grid(3);
      expect(grid.lineAt(size, const Offset(108, 50)), isNotNull);
      expect(grid.lineAt(size, const Offset(92, 50)), isNotNull);
      expect(grid.lineAt(size, const Offset(109, 50)), isNull);
      expect(grid.lineAt(size, const Offset(50, 50)), isNull);
      expect(grid.lineAt(size, const Offset(109, 50), reach: 12), isNotNull);
      // Small squares keep their middles: reach is a third of a square.
      final tiny = TileLayout.grid(8);
      const small = Size(80, 80);
      expect(tiny.lineAt(small, const Offset(13, 5)), isNotNull);
      expect(tiny.lineAt(small, const Offset(14, 5)), isNull);
    });

    test('the outer edge is never a line', () {
      final grid = TileLayout.grid(3);
      for (final p in const [
        Offset(0, 50),
        Offset(3, 50),
        Offset(297, 50),
        Offset(300, 50),
        Offset(50, 0),
        Offset(50, 4),
        Offset(50, 300),
        Offset(0, 0),
        Offset(300, 300),
        Offset(2, 298),
        Offset(-1, 50),
        Offset(301, 100),
        Offset(100, -2),
      ]) {
        expect(grid.lineAt(size, p), isNull, reason: '$p');
      }
      // On the edge but by an inner line, the inner line counts.
      expect(grid.lineAt(size, const Offset(100, 2))!.axis, Axis.vertical);
      expect(TileLayout.grid(1).lineAt(size, const Offset(150, 150)), isNull);
      expect(grid.lineAt(Size.zero, Offset.zero), isNull);
    });

    test('where lines cross, the nearer one wins', () {
      final grid = TileLayout.grid(3);
      final across = grid.lineAt(size, const Offset(103, 98))!;
      expect(across.axis, Axis.horizontal);
      expect((across.a, across.b), (1, 4));
      final down = grid.lineAt(size, const Offset(98, 103))!;
      expect(down.axis, Axis.vertical);
      expect((down.a, down.b), (3, 4));
      expect(down.segment, const Rect.fromLTRB(100, 100, 100, 200));
      // Right on the crossing, the line down.
      expect(grid.lineAt(size, const Offset(100, 100))!.axis, Axis.vertical);
      // A crossing inside a merged tile splits it either way.
      final big = preset('1 + 5').lineAt(size, const Offset(101, 104))!;
      expect(
        (big.action, big.axis, big.index),
        (LineAction.split, Axis.vertical, 0),
      );
      // Where a split line meets a join line, still the nearer one.
      final l = preset('1 + 5').lineAt(size, const Offset(195, 102))!;
      expect((l.action, l.axis), (LineAction.split, Axis.horizontal));
    });

    test('lines on a grid that is not square', () {
      final l = preset('1 + 9'); // 5 across, 4 down
      const wide = Size(500, 400);
      final line = l.lineAt(wide, const Offset(300, 250))!;
      expect(
        (line.action, line.axis, line.at),
        (LineAction.join, Axis.vertical, 3),
      );
      expect(line.segment, const Rect.fromLTRB(300, 200, 300, 300));
    });
  });

  group('names', () {
    test('square grids by their side, the rest by their tiles', () {
      expect(TileLayout.grid(1).name, '1×1');
      expect(TileLayout.grid(3).name, '3×3');
      expect(TileLayout.grid(2, 3).name, '6 tiles');
      expect(preset('1 + 5').name, '6 tiles');
      expect(preset('1 + 9').name, '12 tiles');
      expect(TileLayout.grid(2).merge(const TileRect(0, 0)).$1.name, '2×2');
      expect(
        TileLayout.grid(2)
            .merge(const TileRect(0, 0, rows: 2, cols: 2))
            .$1
            .name,
        '1 tile',
      );
    });

    test('the grid size goes across then down', () {
      expect(TileLayout.grid(4).gridText, '4 × 4 grid');
      expect(preset('1 + 9').gridText, '5 × 4 grid');
    });

    test('every default layout has its own name', () {
      final names = [for (final l in LayoutList.defaults) l.name];
      expect(names.toSet(), hasLength(names.length), reason: '$names');
    });

    test('screen readers hear where the bigger tiles are', () {
      expect(TileLayout.grid(3).shapeText, '');
      expect(TileLayout.grid(2, 3).gridSpoken, '3 × 2 grid');
      expect(
        TileLayout.spotlight.shapeText,
        '2 by 3 tile on the left, 3 single squares',
      );
      expect(
        preset('1 + 5').gridSpoken,
        '3 × 3 grid, 2 by 2 tile at the top left, 5 single squares',
      );
      expect(
        preset('2 + 8').shapeText,
        '2 by 2 tile at the top left, 2 by 2 tile at the top right, '
        '8 single squares',
      );
      expect(
        preset('1 + 12').shapeText,
        '2 by 2 tile 1 square from the top and 1 square from the left, '
        '12 single squares',
      );
      for (final (rows, cols, tile, words) in const [
        (
          2,
          2,
          TileRect(0, 0, rows: 2, cols: 2),
          '2 by 2 tile filling the grid',
        ),
        (
          3,
          3,
          TileRect(0, 2, rows: 3),
          '1 by 3 tile on the right, 6 single squares',
        ),
        (
          3,
          3,
          TileRect(0, 1, rows: 3),
          '1 by 3 tile from top to bottom, 1 square from the left, '
              '6 single squares',
        ),
        (
          3,
          3,
          TileRect(2, 0, cols: 3),
          '3 by 1 tile across the bottom, 6 single squares',
        ),
        (
          3,
          3,
          TileRect(1, 0, cols: 3),
          '3 by 1 tile from side to side, 1 square from the top, '
              '6 single squares',
        ),
        (
          3,
          4,
          TileRect(0, 1, cols: 2),
          '2 by 1 tile at the top, 1 square from the left, 10 single squares',
        ),
        (
          4,
          4,
          TileRect(1, 0, rows: 2),
          '1 by 2 tile on the left, 1 square from the top, 14 single squares',
        ),
        (
          3,
          3,
          TileRect(1, 1, rows: 2, cols: 2),
          '2 by 2 tile at the bottom right, 5 single squares',
        ),
        (
          1,
          3,
          TileRect(0, 0, cols: 2),
          '2 by 1 tile on the left, 1 single square',
        ),
      ]) {
        expect(withBig(rows, cols, [tile]).shapeText, words, reason: '$tile');
      }
    });

    test('layouts with the same name and grid sound different', () {
      // Both "4 tiles, 3 × 3 grid": a tall tile on the left, or a wide
      // one across the top.
      final top = withBig(3, 3, const [TileRect(0, 0, rows: 2, cols: 3)]);
      expect(top.name, TileLayout.spotlight.name);
      expect(top.gridText, TileLayout.spotlight.gridText);
      expect(
        top.gridSpoken,
        '3 × 3 grid, 3 by 2 tile across the top, 3 single squares',
      );
      final all = [...LayoutList.defaults, top];
      final words = {for (final l in all) '${l.name}, ${l.gridSpoken}'};
      expect(words, hasLength(all.length));
    });
  });

  group('layout list', () {
    setUp(() => SharedPreferences.setMockInitialValues({}));

    test('starts as the presets', () {
      final list = LayoutList();
      expect(list.layouts, [for (final (_, l) in TileLayout.presets) l]);
      expect(list.isDefault, isTrue);
      expect(() => list.layouts.add(TileLayout.grid(1)), throwsA(anything));
    });

    test('keeps at least one layout and at most 40', () {
      final list = LayoutList([TileLayout.grid(2)]);
      list.replaceAll(const []);
      expect(list.layouts, LayoutList.defaults);
      list.replaceAll([for (var i = 0; i < 50; i++) TileLayout.grid(2)]);
      expect(list.layouts, hasLength(LayoutList.max));
    });

    test('duplicates are kept and saved; the store reads them back', () async {
      const store = LayoutStore();
      final list = await store.open();
      expect(list.isDefault, isTrue);
      final mine = [TileLayout.grid(2), TileLayout.grid(2), preset('1 + 7')];
      list.replaceAll(mine);
      await pumpEventQueue();
      final again = await store.open();
      expect(again.layouts, mine);
      again.restoreDefaults();
      await pumpEventQueue();
      expect((await store.open()).isDefault, isTrue);
    });

    test('a read-only list is not saved', () async {
      const store = LayoutStore();
      final list = await store.open(readOnly: true);
      list.replaceAll([TileLayout.grid(5)]);
      await pumpEventQueue();
      expect(await store.load(), isNull);
      expect(list.layouts, [TileLayout.grid(5)]);
    });

    test('bad or missing saved layouts fall back to the defaults', () async {
      for (final text in [
        null,
        '',
        'not json',
        '[]',
        '{"layouts": 3}',
        '{"layouts": []}',
        '{"layouts": [{"rows": "x"}]}',
        '{"layouts": [{"rows": 2, "cols": 2, "tiles": [[0, 0, 1, 1]]}]}',
      ]) {
        expect(LayoutList.decode(text).isDefault, isTrue, reason: text);
      }
      // A good layout beside a bad one is kept.
      final good = TileLayout.grid(2);
      final kept = LayoutList.decode(
        '{"layouts": [7, ${jsonOf(good)}, {"rows": 9}]}',
      );
      expect(kept.layouts, [good]);
      // Something other than text under the key.
      SharedPreferences.setMockInitialValues({LayoutStore.key: 5});
      expect((await const LayoutStore().open()).isDefault, isTrue);
    });

    test('a change saves; no change saves nothing', () {
      final saved = <String>[];
      final list = LayoutList(null, saved.add);
      var told = 0;
      list.addListener(() => told++);
      list.restoreDefaults();
      expect(saved, isEmpty);
      list.replaceAll([TileLayout.grid(3)]);
      expect(told, 1);
      expect(LayoutList.decode(saved.single).layouts, [TileLayout.grid(3)]);
    });
  });

  test('setLayout changes the view it is given, if it is still open', () {
    final views = Views([
      CameraView(name: 'A', columns: 2, cells: [1, 2]),
      CameraView(name: 'B', columns: 1, cells: [3]),
    ])..select(1);
    final a = views.views.first;
    views.setLayout(TileLayout.grid(3), view: a);
    expect(a.layout, TileLayout.grid(3));
    expect(a.cells.take(2), [1, 2]);
    expect(views.current.layout, TileLayout.grid(1));
    final gone = CameraView(name: 'Gone');
    views.setLayout(TileLayout.grid(4), view: gone);
    expect(gone.layout, TileLayout.grid(2), reason: 'not in the views');
  });

  group('Edit layouts', () {
    setUp(() => SharedPreferences.setMockInitialValues({}));

    testWidgets('opens from the layout button; lines split and join tiles', (
      tester,
    ) async {
      // A desktop, where a mouse points at lines.
      debugDefaultTargetPlatformOverride = TargetPlatform.windows;
      addTearDown(() => debugDefaultTargetPlatformOverride = null);
      final views = Views.starter([1, 2]);
      views.layouts = await const LayoutStore().open();
      await pumpLive(tester, views);
      await openEditor(tester);
      expect(selected(tester), '2×2', reason: 'the open view\'s layout');
      await pickRow(tester, '6 tiles');
      await tester.pump();

      final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
      await mouse.addPointer(location: Offset.zero);
      addTearDown(mouse.removePointer);
      MouseCursor cursor() =>
          RendererBinding.instance.mouseTracker.debugDeviceActiveCursor(1)!;
      await mouse.moveTo(point(tester, 0.5, 0.95));
      await tester.pump();
      expect(
        find.text(
          'Point at a line to join or split tiles. Drag across tiles to '
          'join several.',
        ),
        findsOneWidget,
      );

      // The dotted line down the big tile splits it in two.
      final dotted = point(tester, 1 / 3, 1 / 6);
      await mouse.moveTo(dotted);
      await tester.pump();
      expect(find.text('Click to split this tile here.'), findsOneWidget);
      expect(find.byIcon(Icons.call_split), findsOneWidget);
      expect(cursor(), SystemMouseCursors.precise);
      await mouse.down(dotted);
      await mouse.up();
      await tester.pump();
      expect(selected(tester), '7 tiles');
      expect(row('6 tiles'), findsNothing);
      // Now the line is solid: the same click joins the two again.
      expect(find.text('Click to join these 2 tiles.'), findsOneWidget);
      expect(find.byIcon(Icons.call_merge), findsOneWidget);
      expect(cursor(), SystemMouseCursors.click);
      await mouse.down(dotted);
      await mouse.up();
      await tester.pump();
      expect(selected(tester), '6 tiles');

      // The solid line beside the big tile joins it with the square there,
      // and the square under that so the tile stays a rectangle: the words
      // count all three. A tap on a touch screen does the same as a click.
      final solid = point(tester, 2 / 3, 1 / 6);
      await mouse.moveTo(solid);
      await tester.pump();
      expect(find.text('Click to join these 3 tiles.'), findsOneWidget);
      await tester.tapAt(solid);
      await tester.pump();
      expect(selected(tester), '4 tiles');
      expect(find.text('3 × 3 grid'), findsWidgets);

      // OK keeps the list and puts the view on the layout, cameras in
      // tile order.
      await tester.tap(find.text('Save layouts'));
      await tester.pumpAndSettle();
      expect(find.byType(LayoutEditor), findsNothing);
      final edited = TileLayout.of(3, 3, const [
        TileRect(0, 0, rows: 2, cols: 3),
        TileRect(2, 0),
        TileRect(2, 1),
        TileRect(2, 2),
      ]);
      expect(views.current.layout, edited);
      expect(views.current.cells, [1, 2, null, null]);
      expect(views.layouts.layouts[7], edited, reason: 'where 6 tiles was');
      await tester.pump();
      final saved = LayoutList.decode(await const LayoutStore().load());
      expect(saved.layouts, views.layouts.layouts);

      // The layout button offers the edited list.
      await tester.tap(find.byTooltip('Layout'));
      await tester.pumpAndSettle();
      expect(find.text('6 tiles'), findsNothing);
      expect(find.text('4 tiles'), findsNWidgets(3), reason: 'button, 2 items');
      await tester.tap(find.text('3×3').last);
      await tester.pumpAndSettle();
      expect(views.current.layout, TileLayout.grid(3));
    });

    testWidgets('Columns and Rows change the layout; Cancel keeps nothing', (
      tester,
    ) async {
      final views = Views.starter([1]);
      await pumpLive(tester, views);
      await openEditor(tester);
      expect(selected(tester), '1×1');
      expect(enabled(tester, 'Fewer columns'), isFalse);
      await pickRow(tester, '3×3');
      await tester.pump();
      await tester.tap(find.byTooltip('More columns'));
      await tester.pump();
      expect(selected(tester), '12 tiles');
      expect(find.text('4 × 3 grid'), findsOneWidget);
      await tester.tap(find.byTooltip('More rows'));
      await tester.pump();
      expect(selected(tester), '4×4');
      for (var i = 0; i < 3; i++) {
        await tester.tap(find.byTooltip('Fewer rows'));
        await tester.pump();
      }
      expect(selected(tester), '4 tiles');
      expect(find.text('4 × 1 grid'), findsOneWidget);
      expect(enabled(tester, 'Fewer rows'), isFalse);
      for (var i = 0; i < 4; i++) {
        await tester.tap(find.byTooltip('More columns'));
        await tester.pump();
      }
      expect(find.text('8 × 1 grid'), findsOneWidget);
      expect(enabled(tester, 'More columns'), isFalse);

      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(find.byType(LayoutEditor), findsNothing);
      expect(views.layouts.isDefault, isTrue);
      expect(views.current.layout, TileLayout.grid(1));
    });

    testWidgets('add, remove, move and restore the defaults', (tester) async {
      final views = Views.starter([1]);
      views.layouts = await const LayoutStore().open();
      await pumpLive(tester, views, size: const Size(1600, 1500));
      await openEditor(tester);
      expect(enabled(tester, 'Move up'), isFalse);
      await pickRow(tester, '2×2');
      await tester.pump();
      await tester.tap(find.text('Add a copy'));
      await tester.pump();
      expect(names(tester).take(3), ['1×1', '2×2', '2×2']);
      expect(selected(tester), '2×2');
      // The copy is selected: change it.
      await tester.tap(find.byTooltip('Fewer columns'));
      await tester.pump();
      expect(names(tester).take(4), ['1×1', '2×2', '2 tiles', '3×3']);
      await tester.tap(find.text('Move up'));
      await tester.pump();
      await tester.tap(find.text('Move up'));
      await tester.pump();
      expect(names(tester).take(3), ['2 tiles', '1×1', '2×2']);
      expect(enabled(tester, 'Move up'), isFalse);
      await tester.tap(find.text('Move down'));
      await tester.pump();
      expect(names(tester).take(3), ['1×1', '2 tiles', '2×2']);
      await tester.tap(find.text('Add a copy'));
      await tester.pump();
      expect(names(tester), hasLength(14));
      await tester.tap(find.text('Remove'));
      await tester.pump();
      expect(names(tester), hasLength(13));
      expect(names(tester).take(3), ['1×1', '2 tiles', '2×2']);

      // Restore defaults asks first.
      await tester.tap(find.text('Restore defaults'));
      await tester.pumpAndSettle();
      expect(find.text('Restore the default layouts?'), findsOneWidget);
      await tester.tap(find.text('Cancel').last);
      await tester.pumpAndSettle();
      expect(names(tester), hasLength(13));
      await tester.tap(find.text('Restore defaults'));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(FilledButton, 'Restore defaults'));
      await tester.pumpAndSettle();
      expect(names(tester), [for (final l in LayoutList.defaults) l.name]);

      // A list of my own, kept with OK.
      await pickRow(tester, '2×2');
      await tester.pump();
      await tester.tap(find.text('Add a copy'));
      await tester.pump();
      await tester.tap(find.byTooltip('Fewer columns'));
      await tester.pump();
      await tester.tap(find.text('Save layouts'));
      await tester.pumpAndSettle();
      expect(views.current.layout.name, '2 tiles');
      expect(views.layouts.layouts.take(3).map((l) => l.name), [
        '1×1',
        '2×2',
        '2 tiles',
      ]);
      await tester.pump();
      final saved = LayoutList.decode(await const LayoutStore().load());
      expect(saved.layouts, hasLength(13));

      await tester.tap(find.byTooltip('Layout'));
      await tester.pumpAndSettle();
      expect(find.text('1 × 2 grid'), findsOneWidget);
      expect(find.text('2 tiles'), findsNWidgets(2), reason: 'button, item');
    });

    testWidgets('the last layout can\'t be removed', (tester) async {
      final views = Views.starter([1])
        ..layouts = LayoutList([TileLayout.grid(2)]);
      await pumpLive(tester, views);
      await openEditor(tester);
      expect(names(tester), ['2×2']);
      expect(enabled(tester, 'Remove'), isFalse);
      expect(enabled(tester, 'Add a copy'), isTrue);
      // OK without picking anything leaves the view as it is.
      await tester.tap(find.text('Save layouts'));
      await tester.pumpAndSettle();
      expect(views.current.layout, TileLayout.grid(1));
    });

    testWidgets('the keyboard opens a tile\'s menu to join and split', (
      tester,
    ) async {
      final semantics = tester.ensureSemantics();
      final views = Views.starter([1]);
      views.setLayout(preset('1 + 5'));
      await pumpLive(tester, views);
      await openEditor(tester);
      expect(selected(tester), '6 tiles');
      expect(find.bySemanticsLabel('Tile 1, 2 by 2 squares'), findsOneWidget);
      expect(find.bySemanticsLabel('Tile 2, 1 square'), findsOneWidget);

      Focus.of(tester.element(chip('1'))).requestFocus();
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      // Either join takes in one more square, to keep the tile a
      // rectangle, and says so.
      expect(
        find.text('Join with the tile to the right and 1 more tile'),
        findsOneWidget,
      );
      expect(
        find.text('Join with the tile below and 1 more tile'),
        findsOneWidget,
      );
      expect(find.textContaining('to the left'), findsNothing);
      expect(find.textContaining('tile above'), findsNothing);
      expect(find.text('Split side by side'), findsOneWidget);
      expect(find.text('Split one above the other'), findsOneWidget);
      expect(find.text('Split into single squares'), findsOneWidget);
      for (var i = 0; i < 3; i++) {
        await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
        await tester.pump();
      }
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      expect(selected(tester), '7 tiles');
      expect(find.bySemanticsLabel('Tile 1, 1 by 2 squares'), findsOneWidget);

      // A single square offers only its neighbours.
      Focus.of(tester.element(chip('3'))).requestFocus();
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.space);
      await tester.pumpAndSettle();
      // The tile to the left is two squares high, so the join takes in
      // the square under this one too, and the menu says so.
      const left = 'Join with the tile to the left and 1 more tile';
      expect(find.text(left), findsOneWidget);
      expect(find.text('Join with the tile below'), findsOneWidget);
      expect(find.textContaining('to the right'), findsNothing);
      expect(find.textContaining('Split'), findsNothing);
      await tester.tap(find.text(left));
      await tester.pumpAndSettle();
      expect(selected(tester), '5 tiles');
      expect(find.bySemanticsLabel('Tile 2, 2 by 2 squares'), findsOneWidget);

      // A right click on a tile opens the same menu. The tile above is
      // 2 by 2, so the square beside this one comes too.
      await tester.tapAt(
        point(tester, 0.5, 5 / 6),
        buttons: kSecondaryMouseButton,
        kind: PointerDeviceKind.mouse,
      );
      await tester.pumpAndSettle();
      const above = 'Join with the tile above and 1 more tile';
      expect(find.text(above), findsOneWidget);
      await tester.tap(find.text(above));
      await tester.pumpAndSettle();
      expect(selected(tester), '3 tiles');
      semantics.dispose();
    });

    testWidgets('dragging across tiles picks them to join', (tester) async {
      final views = Views.starter([1]);
      await pumpLive(tester, views);
      await openEditor(tester);
      await pickRow(tester, '3×3');
      await tester.pump();
      // From the middle left square to the bottom right one.
      await tester.dragFrom(
        point(tester, 1 / 6, 1 / 2),
        point(tester, 5 / 6, 5 / 6) - point(tester, 1 / 6, 1 / 2),
      );
      await tester.pump();
      expect(find.text('6 tiles picked.'), findsOneWidget);
      await tester.tap(find.text('Join tiles'));
      await tester.pump();
      expect(selected(tester), '4 tiles');
      // One tap picks a tile, and the next the tiles between.
      await tester.tapAt(point(tester, 0.5, 1 / 6));
      await tester.pump();
      expect(
        find.text('Tile 2 picked. Pick another to join the tiles between.'),
        findsOneWidget,
      );
      await tester.tap(find.text('Clear pick'));
      await tester.pump();
      expect(find.textContaining('picked'), findsNothing);
    });

    testWidgets('the command palette opens it', (tester) async {
      final views = Views.starter([1]);
      await pumpLive(tester, views, size: const Size(1400, 900));
      await press(tester, LogicalKeyboardKey.keyK, control: true);
      await tester.enterText(paletteBox(), 'edit lay');
      await tester.pump();
      expect(highlighted(tester), 'Edit layouts');
      await press(tester, LogicalKeyboardKey.enter);
      expect(find.byType(LayoutEditor), findsOneWidget);
    });

    for (final (size, what) in [
      (const Size(1280, 800), 'laptop'),
      (const Size(1600, 1000), 'desktop'),
    ]) {
      testWidgets('fits 200% text on a $what, every target labelled', (
        tester,
      ) async {
        tester.platformDispatcher.textScaleFactorTestValue = 2;
        addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
        final views = Views.starter([1]);
        views.setLayout(preset('1 + 5'));
        await pumpLive(tester, views, size: size);
        await openEditor(tester);
        expect(selected(tester), '6 tiles');
        await expectLater(tester, meetsGuideline(labeledTapTargetGuideline));
        await expectLater(tester, meetsGuideline(pointerTarget));
        // Long words under the drawing, and the pick's buttons.
        await tester.tapAt(point(tester, 0.5, 5 / 6));
        await tester.pump();
        expect(find.text('Clear pick'), findsOneWidget);
        await tester.dragFrom(
          point(tester, 1 / 6, 5 / 6),
          Offset(
            tester.getSize(find.byKey(LayoutCanvas.drawingKey)).width / 2,
            0,
          ),
        );
        await tester.pump();
        expect(find.text('Join tiles'), findsOneWidget);
      });
    }

    testWidgets('stacks the list over the drawing in a narrow window', (
      tester,
    ) async {
      tester.platformDispatcher.textScaleFactorTestValue = 2;
      addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
      setSize(tester, const Size(700, 900));
      LayoutsEdit? got;
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.dark),
          home: Builder(
            builder: (context) => TextButton(
              onPressed: () async => got = await editLayouts(
                context,
                layouts: LayoutList.defaults,
                current: preset('1 + 5'),
              ),
              child: const Text('open'),
            ),
          ),
        ),
      );
      await tester.tap(find.text('open'));
      await tester.pumpAndSettle();
      expect(selected(tester), '6 tiles');
      await tester.tap(find.byTooltip('More rows'));
      await tester.pump();
      await tester.tap(find.text('Save layouts'));
      await tester.pumpAndSettle();
      expect(got!.apply!.name, '9 tiles');
      expect(got!.layouts[7], got!.apply);
    });

    for (final platform in [TargetPlatform.android, TargetPlatform.windows]) {
      for (final size in const [Size(960, 600), Size(1024, 600)]) {
        final where = '${size.width.round()}×${size.height.round()}';
        testWidgets('scrolls at 200% text in a short $where window on '
            '${platform.name}', (tester) async {
          debugDefaultTargetPlatformOverride = platform;
          addTearDown(() => debugDefaultTargetPlatformOverride = null);
          tester.platformDispatcher.textScaleFactorTestValue = 2;
          addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
          await openDirect(tester, size, current: preset('1 + 5'));
          // Nothing overflowed on the way (the test fails if it did), the
          // drawing keeps a usable height, and OK stays in view.
          final drawing = find.byKey(LayoutCanvas.drawingKey);
          expect(
            tester.getSize(drawing).height,
            greaterThanOrEqualTo(LayoutCanvas.minDrawingHeight),
          );
          expect(
            tester.getRect(find.text('Save layouts')).bottom,
            lessThan(size.height),
          );
          // The drawing scrolls into view and still works. A drag down it
          // picks the tiles from the square it starts on; it doesn't
          // scroll the dialog, which would pick nothing.
          await tester.ensureVisible(drawing);
          await tester.pumpAndSettle();
          await tester.dragFrom(
            point(tester, 5 / 6, 1 / 6),
            point(tester, 5 / 6, 5 / 6) - point(tester, 5 / 6, 1 / 6),
          );
          await tester.pump();
          expect(find.text('3 tiles picked.'), findsOneWidget);
          await tester.ensureVisible(find.text('Clear pick'));
          await tester.pumpAndSettle();
          await tester.tap(find.text('Clear pick'));
          await tester.pump();
          await tester.ensureVisible(drawing);
          await tester.pumpAndSettle();
          await tester.tapAt(point(tester, 1 / 3, 1 / 6));
          await tester.pump();
          expect(selected(tester), '7 tiles');
          // So do the list's buttons.
          await tester.ensureVisible(find.text('Restore defaults'));
          await tester.pumpAndSettle();
          await tester.tap(find.text('Restore defaults'));
          await tester.pumpAndSettle();
          expect(find.text('Restore the default layouts?'), findsOneWidget);
        });
      }
    }

    testWidgets('fits or scrolls in any window, at any text size', (
      tester,
    ) async {
      addTearDown(() => debugDefaultTargetPlatformOverride = null);
      addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
      for (final platform in [TargetPlatform.android, TargetPlatform.windows]) {
        for (final scale in const [1.0, 1.3, 1.5, 2.0]) {
          for (final size in const [
            Size(700, 900),
            Size(900, 500),
            Size(960, 600),
            Size(1024, 600),
            Size(1280, 600),
            Size(1280, 720),
            Size(1366, 768),
            Size(1920, 1080),
          ]) {
            final what = '${platform.name} $scale× $size';
            debugDefaultTargetPlatformOverride = platform;
            tester.platformDispatcher.textScaleFactorTestValue = scale;
            await tester.pumpWidget(const SizedBox());
            await openDirect(tester, size, current: preset('1 + 9'));
            expect(tester.takeException(), isNull, reason: what);
            expect(
              tester.getSize(find.byKey(LayoutCanvas.drawingKey)).height,
              greaterThanOrEqualTo(LayoutCanvas.minDrawingHeight),
              reason: what,
            );
            final list = find.ancestor(
              of: find.byType(ListTile).first,
              matching: find.byType(SingleChildScrollView),
            );
            expect(
              tester.getSize(list.first).height,
              greaterThanOrEqualTo(150),
              reason: what,
            );
            // The selected layout, the last, is scrolled into the list's
            // view; the dialog round it is not scrolled.
            final tick = find.ancestor(
              of: find.byIcon(Icons.check),
              matching: find.byType(ListTile),
            );
            expect(
              tester.getRect(tick).overlaps(tester.getRect(list.first)),
              isTrue,
              reason: what,
            );
            final dialog = find.ancestor(
              of: find.text('Edit layouts'),
              matching: find.byType(Scrollable),
            );
            expect(
              tester.state<ScrollableState>(dialog.first).position.pixels,
              0,
              reason: what,
            );
          }
        }
      }
    });

    testWidgets('the keyboard stays on a row it selects', (tester) async {
      debugDefaultTargetPlatformOverride = TargetPlatform.windows;
      addTearDown(() => debugDefaultTargetPlatformOverride = null);
      final views = Views.starter([1, 2]);
      await pumpLive(tester, views);
      await openEditor(tester);
      expect(selected(tester), '2×2');
      FocusNode rowFocus(String name) => Focus.of(
        tester.element(
          find.descendant(of: row(name), matching: find.text(name)),
        ),
      );
      rowFocus('5×5').requestFocus();
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      expect(selected(tester), '5×5');
      expect(rowFocus('5×5').hasPrimaryFocus, isTrue);
      // Tab goes on to the next row, not back to the first.
      await tester.sendKeyEvent(LogicalKeyboardKey.tab);
      await tester.pumpAndSettle();
      expect(rowFocus('6×6').hasPrimaryFocus, isTrue);
      await tester.sendKeyEvent(LogicalKeyboardKey.space);
      await tester.pumpAndSettle();
      expect(selected(tester), '6×6');
      expect(rowFocus('6×6').hasPrimaryFocus, isTrue);
    });

    testWidgets('after a tile\'s menu, the keyboard is on the tile it made', (
      tester,
    ) async {
      debugDefaultTargetPlatformOverride = TargetPlatform.windows;
      addTearDown(() => debugDefaultTargetPlatformOverride = null);
      final semantics = tester.ensureSemantics();
      final views = Views.starter([1]);
      views.setLayout(preset('1 + 5'));
      await pumpLive(tester, views);
      await openEditor(tester);
      FocusNode button(String n) => Focus.of(tester.element(chip(n)));
      tester.takeAnnouncements();

      // The last tile joins with the one to its left: the button it was
      // on is gone, and the keyboard goes to the tile they made.
      button('6').requestFocus();
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Join with the tile to the left'));
      await tester.pumpAndSettle();
      expect(selected(tester), '5 tiles');
      expect(chip('6'), findsNothing);
      expect(button('5').hasPrimaryFocus, isTrue);
      expect(tester.takeAnnouncements().map((a) => a.message), [
        'Tiles joined. Tile 5, 2 by 1 squares.',
      ]);

      // Tile 3 joins with the big tile, which takes in the square under
      // it too: the keyboard goes to the big tile, now tile 1, not to
      // whatever tile is third now.
      button('3').requestFocus();
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      await tester.tap(
        find.text('Join with the tile to the left and 1 more tile'),
      );
      await tester.pumpAndSettle();
      expect(selected(tester), '3 tiles');
      expect(button('1').hasPrimaryFocus, isTrue);
      expect(tester.takeAnnouncements().map((a) => a.message), [
        'Tiles joined. Tile 1, 3 by 2 squares.',
      ]);

      // A split says so too, and stays on the first part.
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Split one above the other'));
      await tester.pumpAndSettle();
      expect(button('1').hasPrimaryFocus, isTrue);
      expect(tester.takeAnnouncements().map((a) => a.message), [
        'Tile split. Tile 1, 3 by 1 squares.',
      ]);
      semantics.dispose();
    });

    testWidgets('a join shows every tile it takes in, in no state colour', (
      tester,
    ) async {
      debugDefaultTargetPlatformOverride = TargetPlatform.windows;
      addTearDown(() => debugDefaultTargetPlatformOverride = null);
      final views = Views.starter([1]);
      views.setLayout(preset('1 + 5'));
      await pumpLive(tester, views);
      await openEditor(tester);
      final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
      await mouse.addPointer(location: Offset.zero);
      addTearDown(mouse.removePointer);
      await mouse.moveTo(point(tester, 2 / 3, 1 / 6));
      await tester.pump();
      expect(find.text('Click to join these 3 tiles.'), findsOneWidget);
      final context = tester.element(find.byType(LayoutCanvas));
      final icon = tester.widget<Icon>(find.byIcon(Icons.call_merge));
      expect(icon.color, Theme.of(context).colorScheme.primary);
      expect(icon.color, isNot(StateColors.read(context).fault));
      // Between two squares, just the two.
      await mouse.moveTo(point(tester, 1 / 3, 5 / 6));
      await tester.pump();
      expect(find.text('Click to join these 2 tiles.'), findsOneWidget);
      await mouse.moveTo(point(tester, 0.5, 0.5) + const Offset(30, 30));
      await tester.pump();

      // A pick counts the tiles Join tiles takes in, not only those it
      // touches: from tile 3 to tile 5 takes in the big tile, and with it
      // the whole grid.
      await tester.dragFrom(
        point(tester, 5 / 6, 1 / 2),
        point(tester, 1 / 2, 5 / 6) - point(tester, 5 / 6, 1 / 2),
      );
      await tester.pump();
      expect(find.text('6 tiles picked.'), findsOneWidget);
      await tester.tap(find.text('Join tiles'));
      await tester.pump();
      expect(selected(tester), '1 tile');
    });

    testWidgets('layouts with the same name sound different to a screen '
        'reader', (tester) async {
      final semantics = tester.ensureSemantics();
      final top = withBig(3, 3, const [TileRect(0, 0, rows: 2, cols: 3)]);
      final views = Views.starter([1])
        ..layouts = LayoutList([TileLayout.spotlight, top]);
      await pumpLive(tester, views);
      await tester.tap(find.byTooltip('Layout'));
      await tester.pumpAndSettle();
      expect(find.text('4 tiles'), findsNWidgets(2));
      expect(
        find.bySemanticsLabel(RegExp('3 × 3 grid, 2 by 3 tile on the left')),
        findsOneWidget,
      );
      expect(
        find.bySemanticsLabel(RegExp('3 × 3 grid, 3 by 2 tile across the top')),
        findsOneWidget,
      );
      await tester.tap(find.text('Edit layouts…'));
      await tester.pumpAndSettle();
      expect(
        find.bySemanticsLabel(RegExp('2 by 3 tile on the left')),
        findsOneWidget,
      );
      expect(
        find.bySemanticsLabel(RegExp('3 by 2 tile across the top')),
        findsOneWidget,
      );
      semantics.dispose();
    });
  });
}

/// WCAG 2.2's smallest target for a mouse.
const pointerTarget = MinimumTapTargetGuideline(
  size: Size(24, 24),
  link: 'https://www.w3.org/WAI/WCAG22/Understanding/target-size-minimum',
);

/// The Live page in a wide window with [views], for an admin.
Future<Board> pumpLive(
  WidgetTester tester,
  Views views, {
  Size size = const Size(1600, 1000),
}) async {
  setSize(tester, size);
  final board = Board(FakeSource());
  await board.refresh();
  addTearDown(board.dispose);
  await tester.pumpWidget(app(board, views, admin));
  await tester.pumpAndSettle();
  return board;
}

/// Opens Edit layouts from the bottom of the layout button's menu.
Future<void> openEditor(WidgetTester tester) async {
  await tester.tap(find.byTooltip('Layout'));
  await tester.pumpAndSettle();
  // With large text the menu scrolls to it.
  await tester.ensureVisible(find.text('Edit layouts…'));
  await tester.pumpAndSettle();
  await tester.tap(find.text('Edit layouts…'));
  await tester.pumpAndSettle();
  expect(find.text('Edit layouts'), findsOneWidget);
}

/// The row of the dialog's list that has [name].
Finder row(String name) => find.descendant(
  of: find.byType(LayoutEditor),
  matching: find.widgetWithText(ListTile, name),
);

Iterable<ListTile> _rows(WidgetTester tester) => tester.widgetList<ListTile>(
  find.descendant(
    of: find.byType(LayoutEditor),
    matching: find.byType(ListTile),
  ),
);

/// Selects the row of the dialog's list that has [name].
Future<void> pickRow(WidgetTester tester, String name) async {
  await tester.ensureVisible(row(name).first);
  await tester.pump();
  await tester.tap(row(name).first);
}

/// The names in the dialog's list.
List<String> names(WidgetTester tester) => [
  for (final t in _rows(tester)) (t.title! as Text).data!,
];

/// The name of the selected layout in the dialog's list.
String selected(WidgetTester tester) =>
    (_rows(tester).singleWhere((t) => t.selected).title! as Text).data!;

/// Whether the dialog's button with [text] or [text] as tooltip is on.
bool enabled(WidgetTester tester, String text) {
  final button = find.ancestor(
    of: find.byTooltip(text).evaluate().isEmpty
        ? find.text(text)
        : find.byTooltip(text),
    matching: find.byWidgetPredicate(
      (w) => w is ButtonStyleButton || w is IconButton,
    ),
  );
  return switch (tester.widget(button.first)) {
    final ButtonStyleButton b => b.onPressed != null,
    final IconButton b => b.onPressed != null,
    _ => false,
  };
}

/// A point on the drawing, as fractions of its width and height.
Offset point(WidgetTester tester, double x, double y) {
  final r = tester.getRect(find.byKey(LayoutCanvas.drawingKey));
  return Offset(r.left + r.width * x, r.top + r.height * y);
}

/// The number button of a tile on the drawing.
Finder chip(String number) => find.descendant(
  of: find.byKey(LayoutCanvas.drawingKey),
  matching: find.text(number),
);

/// Opens Edit layouts on its own, on the default layouts with [current]
/// selected, in a window of [size].
Future<Future<LayoutsEdit?>> openDirect(
  WidgetTester tester,
  Size size, {
  TileLayout? current,
}) async {
  setSize(tester, size);
  late Future<LayoutsEdit?> got;
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.dark),
      home: Builder(
        builder: (context) => TextButton(
          onPressed: () => got = editLayouts(
            context,
            layouts: LayoutList.defaults,
            current: current,
          ),
          child: const Text('open'),
        ),
      ),
    ),
  );
  await tester.tap(find.text('open'));
  await tester.pumpAndSettle();
  return got;
}

/// A grid where the [big] tiles are merged and every other square is a
/// tile of its own.
TileLayout withBig(int rows, int cols, List<TileRect> big) =>
    TileLayout.of(rows, cols, [
      ...big,
      for (var r = 0; r < rows; r++)
        for (var c = 0; c < cols; c++)
          if (!big.any((b) => b.contains(r, c))) TileRect(r, c),
    ])!;

String jsonOf(TileLayout l) =>
    '{"rows": ${l.rows}, "cols": ${l.cols}, "tiles": '
    '[${l.tiles.map((t) => '[${t.row}, ${t.col}, ${t.rows}, ${t.cols}]').join(', ')}]}';
