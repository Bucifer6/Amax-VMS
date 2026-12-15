import 'package:flutter/foundation.dart'
    show debugDefaultTargetPlatformOverride;
import 'package:flutter/gestures.dart' show kDoubleTapTimeout;
import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/view_editor.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/layout_canvas.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/tile_actions.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;
import 'shell_test.dart'
    show app, setSize, pickLayout, admin, viewer, hoverOver;

class TileFake extends FakeSource implements TileActionSource {
  final calls = <String>[];
  DateTime? until;

  @override
  Future<DateTime?> recordNow(int cameraId, int minutes) async {
    calls.add('record $cameraId $minutes');
    return until = DateTime.now().add(Duration(minutes: minutes));
  }

  @override
  Future<void> stopRecordNow(int cameraId) async {
    calls.add('stop $cameraId');
    until = null;
  }

  @override
  Future<Map<int, DateTime>> manualRecordings() async =>
      until == null ? {} : {1: until!};

  @override
  Future<Alarm> raiseAlarm(int cameraId, {String note = ''}) async {
    calls.add('alarm $cameraId $note');
    return Alarm(
      id: 99,
      cameraId: cameraId,
      kind: 'manual',
      source: 'Raised by john: $note',
      started: DateTime.now(),
      ended: DateTime.now(),
    );
  }
}

void main() {
  group('layouts', () {
    test('presets cover their grid and have names', () {
      for (final (name, l) in TileLayout.presets) {
        expect(TileLayout.of(l.rows, l.cols, l.tiles), l, reason: name);
        expect(l.presetName, name);
      }
      expect(TileLayout.spotlight.tiles, hasLength(4));
      expect(
        TileLayout.presets.firstWhere((p) => p.$1 == '1 + 5').$2.tiles,
        hasLength(6),
      );
    });

    test('bad layouts are refused', () {
      expect(TileLayout.of(2, 2, const [TileRect(0, 0)]), isNull);
      expect(
        TileLayout.of(1, 2, const [TileRect(0, 0, cols: 2), TileRect(0, 1)]),
        isNull,
      );
      expect(TileLayout.of(9, 9, const []), isNull);
      expect(TileLayout.fromJson({'rows': 2}), isNull);
    });

    test('merge grows to whole tiles; split undoes it', () {
      final grid = TileLayout.grid(3);
      final (merged, from) = grid.merge(const TileRect(0, 0, rows: 2, cols: 2));
      expect(merged.tiles, hasLength(6));
      expect(merged.tiles.first, const TileRect(0, 0, rows: 2, cols: 2));
      expect(from.first, [0, 1, 3, 4]);
      // Picking part of the big tile and a square beside it takes all of it.
      final (wider, _) = merged.merge(const TileRect(1, 1, cols: 2));
      expect(wider.tiles.first, const TileRect(0, 0, rows: 2, cols: 3));
      final (split, back) = merged.split(0);
      expect(split, grid);
      expect(back.first, [0]);
      expect(back[1], isEmpty, reason: 'a new square of the split tile');
      expect(back[2], [1], reason: 'the square right of it was tile 1');
    });

    test('resize keeps what fits', () {
      final l = TileLayout.presets.firstWhere((p) => p.$1 == '1 + 7').$2;
      final (small, from) = l.resize(2, 2);
      expect(small.tiles.single, const TileRect(0, 0, rows: 2, cols: 2));
      expect(from.single, [0]);
      final (big, _) = TileLayout.grid(2).resize(3, 3);
      expect(big, TileLayout.grid(3));
    });

    test('custom layouts are saved and read back with cameras', () {
      String? saved;
      final v = Views([CameraView(name: 'Gate')], onSave: (s) => saved = s);
      v.place(0, 1);
      v.place(1, 2);
      final l = TileLayout.presets.firstWhere((p) => p.$1 == '2 + 8').$2;
      v.setLayout(l);
      expect(v.current.cells.take(2), [1, 2]);
      expect(v.current.cells, hasLength(10));
      final back = Views.decode(saved!)!;
      expect(back.current.layout, l);
      expect(back.current.cells.take(2), [1, 2]);
      // Older saved views (columns, spotlight) still open.
      final old = Views.decode(
        '{"views":[{"name":"A","columns":2,"spotlight":true,"cells":[5]}]}',
      )!;
      expect(old.current.spotlight, isTrue);
      expect(old.current.cells, [5, null, null, null]);
    });

    test('duplicate saves a copy as a new view', () {
      final v = Views.starter([1, 2]);
      v.duplicate('Night');
      expect(v.views.map((x) => x.name), ['View 1', 'Night']);
      expect(v.current.cells, v.views.first.cells);
      v.current.cells[0] = 9;
      expect(v.views.first.cells[0], 1, reason: 'a copy, not the same list');
    });
  });

  testWidgets('the view editor merges tiles, picks cameras and saves', (
    tester,
  ) async {
    setSize(tester, const Size(1400, 900));
    final view = CameraView(name: 'Yard', columns: 3, cells: [1]);
    ViewEdit? got;
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.dark),
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () async => got = await editView(
              context,
              view: view,
              cameras: const [
                Camera(
                  id: 1,
                  name: 'Front',
                  manufacturer: '',
                  model: '',
                  streams: [],
                ),
                Camera(
                  id: 2,
                  name: 'Yard',
                  manufacturer: '',
                  model: '',
                  streams: [],
                ),
              ],
            ),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    expect(find.text('9 tiles  ·  1 cameras'), findsOneWidget);

    // Drag from tile 1 to tile 5: the four top-left squares are picked.
    final area = tester.getRect(find.byKey(LayoutCanvas.drawingKey));
    final square = Size(area.width / 3, area.height / 3);
    await tester.dragFrom(
      area.topLeft + Offset(square.width / 2, square.height / 4),
      Offset(square.width, square.height),
    );
    await tester.pump();
    expect(find.text('4 tiles picked.'), findsOneWidget);
    await tester.tap(find.text('Join tiles'));
    await tester.pumpAndSettle();
    expect(find.text('6 tiles  ·  1 cameras'), findsOneWidget);

    await tester.tap(find.text('Pick camera').first);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Yard').last);
    await tester.pumpAndSettle();
    expect(find.text('6 tiles  ·  2 cameras'), findsOneWidget);

    await tester.enterText(find.byType(TextField), 'Gatehouse');
    await tester.tap(find.text('Save as new view'));
    await tester.pumpAndSettle();
    expect(got!.asNew, isTrue);
    expect(got!.view.name, 'Gatehouse');
    expect(got!.view.layout.presetName, '1 + 5');
    expect(got!.view.cells.take(2), [1, 2]);
    expect(view.layout, TileLayout.grid(3), reason: 'the original is kept');
  });

  for (final platform in [TargetPlatform.android, TargetPlatform.windows]) {
    for (final size in const [Size(960, 600), Size(1024, 600)]) {
      final where = '${size.width.round()}×${size.height.round()}';
      testWidgets('the view editor scrolls at 200% text in a short $where '
          'window on ${platform.name}', (tester) async {
        debugDefaultTargetPlatformOverride = platform;
        addTearDown(() => debugDefaultTargetPlatformOverride = null);
        tester.platformDispatcher.textScaleFactorTestValue = 2;
        addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
        setSize(tester, size);
        final view = CameraView(name: 'Yard', columns: 3, cells: [1]);
        ViewEdit? got;
        await tester.pumpWidget(
          MaterialApp(
            theme: buildTheme(Brightness.dark),
            home: Builder(
              builder: (context) => TextButton(
                onPressed: () async => got = await editView(
                  context,
                  view: view,
                  cameras: const [],
                  layouts: LayoutList.defaults,
                ),
                child: const Text('open'),
              ),
            ),
          ),
        );
        await tester.tap(find.text('open'));
        await tester.pumpAndSettle();
        // Nothing overflowed (the test fails if it did), the drawing keeps
        // a usable height, and the buttons stay in view below it.
        final drawing = find.byKey(LayoutCanvas.drawingKey);
        expect(
          tester.getSize(drawing).height,
          greaterThanOrEqualTo(LayoutCanvas.minDrawingHeight),
        );
        expect(
          tester.getRect(find.text('Save view')).bottom,
          lessThan(size.height),
        );
        // The drawing scrolls into view, and a drag on it picks tiles
        // rather than scrolling the dialog.
        await tester.ensureVisible(drawing);
        await tester.pumpAndSettle();
        final area = tester.getRect(drawing);
        final square = Size(area.width / 3, area.height / 3);
        await tester.dragFrom(
          area.topLeft + Offset(square.width / 2, square.height / 2),
          Offset(square.width, square.height),
        );
        await tester.pump();
        expect(find.text('4 tiles picked.'), findsOneWidget);
        await tester.ensureVisible(find.text('Join tiles'));
        await tester.pumpAndSettle();
        await tester.tap(find.text('Join tiles'));
        await tester.pumpAndSettle();
        await tester.tap(find.text('Save view'));
        await tester.pumpAndSettle();
        expect(got!.view.layout.presetName, '1 + 5');
      });
    }
  }

  testWidgets('live page: layout picker, editor and tile quick actions', (
    tester,
  ) async {
    setSize(tester, const Size(1600, 1000));
    final src = TileFake();
    final board = Board(src);
    await board.refresh();
    final views = Views.starter([1]);
    await tester.pumpWidget(
      app(
        board,
        views,
        admin,
        actions: VmsActions(video: (c, s, f) => Text('tile:${s.path}')),
      ),
    );
    await tester.pumpAndSettle();

    await pickLayout(tester, '6 tiles');
    expect(views.current.layout.tiles, hasLength(6));
    expect(views.current.cells.first, 1);

    // Record now, for 15 minutes; the tile then offers to stop.
    await hoverOver(tester, find.byType(VideoTile).first);
    await tester.tap(find.byTooltip('Record now'));
    await tester.pump(kDoubleTapTimeout);
    await tester.pumpAndSettle();
    await tester.tap(find.text('For ${recordChoiceLabel(15)}'));
    await tester.pumpAndSettle();
    expect(src.calls, ['record 1 15']);
    expect(find.textContaining('REC till'), findsOneWidget);
    await tester.tap(find.byTooltip(RegExp('^Stop recording')));
    await tester.pump(kDoubleTapTimeout);
    await tester.pumpAndSettle();
    expect(src.calls.last, 'stop 1');
    expect(find.textContaining('REC till'), findsNothing);

    // The tile no longer raises alarms; Trigger action replaces it.
    expect(find.byTooltip('Raise an alarm'), findsNothing);

    // The editor opens from the bar and can save the view as a new one.
    await tester.tap(find.byTooltip(RegExp('^Edit view')));
    await tester.pumpAndSettle();
    expect(find.text('View editor'), findsOneWidget);
    await tester.tap(find.text('Save as new view'));
    await tester.pumpAndSettle();
    expect(views.views, hasLength(2));
    expect(views.current.layout.presetName, '1 + 5');
    board.dispose();
  });

  testWidgets('viewers get no record or alarm buttons', (tester) async {
    setSize(tester, const Size(1600, 1000));
    final board = Board(TileFake());
    await board.refresh();
    await tester.pumpWidget(
      app(
        board,
        Views.starter([1]),
        viewer,
        actions: VmsActions(video: (c, s, f) => Text('tile:${s.path}')),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.byTooltip('Record now'), findsNothing);
    expect(find.byTooltip('Raise an alarm'), findsNothing);
    board.dispose();
  });

  test('a recording.manual event updates the tile', () async {
    final board = Board(TileFake());
    await board.refresh();
    final until = DateTime.now().add(const Duration(minutes: 5));
    board.apply(
      VmsEvent(
        id: 'r',
        type: 'recording.manual',
        at: DateTime.now(),
        cameraId: 1,
        data: {'until': until.toUtc().toIso8601String()},
      ),
    );
    expect(board.tile(1)!.recordingUntil, isNotNull);
    board.apply(
      VmsEvent(
        id: 's',
        type: 'recording.manual',
        at: DateTime.now(),
        cameraId: 1,
        data: const {'until': null},
      ),
    );
    expect(board.tile(1)!.recordingUntil, isNull);
    board.dispose();
  });

  testWidgets('the editor shows panel tiles; a camera picked replaces one', (
    tester,
  ) async {
    setSize(tester, const Size(1400, 900));
    final view = CameraView(
      name: 'Plant',
      columns: 2,
      cells: [1],
      panels: {1: const TilePanel(kind: PanelKind.map, title: 'Ground floor')},
    );
    ViewEdit? got;
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.dark),
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () async => got = await editView(
              context,
              view: view,
              cameras: const [
                Camera(
                  id: 2,
                  name: 'Yard',
                  manufacturer: '',
                  model: '',
                  streams: [],
                ),
              ],
            ),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    expect(find.text('Ground floor'), findsOneWidget);
    await tester.tap(find.byTooltip('Camera for tile 2'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Yard').last);
    await tester.pumpAndSettle();
    expect(find.text('Ground floor'), findsNothing);
    await tester.tap(find.text('Save view'));
    await tester.pumpAndSettle();
    expect(got!.view.cells[1], 2);
    expect(got!.view.panels, isEmpty);
  });

  testWidgets('deleting a view asks first and can be undone', (tester) async {
    setSize(tester, const Size(1600, 1000));
    final board = Board(FakeSource());
    await board.refresh();
    final views = Views([
      CameraView(name: 'Site', cells: [1]),
      CameraView(name: 'Yard', cells: [2]),
    ])..select(1);
    await tester.pumpWidget(app(board, views, admin));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('View options'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Delete view…'));
    await tester.pumpAndSettle();
    expect(find.text('Delete view?'), findsOneWidget);
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    expect(views.views, hasLength(2));

    await tester.tap(find.byTooltip('View options'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Delete view…'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilledButton, 'Delete'));
    await tester.pumpAndSettle();
    expect(views.views.map((v) => v.name), ['Site']);
    expect(find.text('Deleted “Yard”.'), findsOneWidget);
    await tester.tap(find.text('Undo'));
    await tester.pumpAndSettle();
    expect(views.views.map((v) => v.name), ['Site', 'Yard']);
    expect(views.current.name, 'Yard');
    expect(views.current.cells.first, 2);
    board.dispose();
  });

  testWidgets('an edit saved after an alarm view opened changes its view', (
    tester,
  ) async {
    setSize(tester, const Size(1600, 1000));
    final board = Board(FakeSource());
    await board.refresh();
    final views = Views([
      CameraView(name: 'Site', columns: 1, cells: [1]),
    ]);
    await tester.pumpWidget(app(board, views, admin));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip(RegExp('^Edit view')));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.descendant(
        of: find.byType(Dialog),
        matching: find.byType(TextField),
      ),
      'Front door',
    );
    // The only tile is full, so an alarm opens an alarm view meanwhile.
    views.routeAlarm(alarmId: 3, cameraId: 2);
    await tester.pump();
    await tester.tap(find.text('Save view'));
    await tester.pumpAndSettle();
    expect(views.views.map((v) => v.name), ['Front door', alarmViewName]);
    expect(views.views.last.alarms.values.single.alarmId, 3);
    board.dispose();
  });

  testWidgets('a tile whose camera is missing says so', (tester) async {
    setSize(tester, const Size(1600, 1000));
    final board = Board(FakeSource());
    await board.refresh();
    final views = Views([
      CameraView(name: 'Site', columns: 2, cells: [1, 99]),
    ]);
    await tester.pumpWidget(app(board, views, admin));
    await tester.pumpAndSettle();
    expect(find.text('Camera not available'), findsOneWidget);
    board.dispose();
  });

  testWidgets('a tile whose server is signed out says so', (tester) async {
    setSize(tester, const Size(1600, 1000));
    final board = Board(FakeSource());
    await board.refresh();
    final views = Views([
      CameraView(name: 'Site', columns: 2, cells: [1, 99]),
    ]);
    await tester.pumpWidget(
      app(
        board,
        views,
        admin,
        actions: VmsActions(
          missingText: (id) => id == 99 ? 'Not signed in to Depot' : null,
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Not signed in to Depot'), findsOneWidget);
    expect(find.text('Camera not available'), findsNothing);
    board.dispose();
  });
}
