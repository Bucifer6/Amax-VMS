import 'package:amax_vms/state/views.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('a first view fits the cameras', () {
    expect(Views.starter([1]).current.columns, 1);
    expect(Views.starter([1, 2, 3]).current.cells, [1, 2, 3, null]);
    expect(Views.starter(List.generate(10, (i) => i)).current.columns, 4);
  });

  test('placing cameras fills tiles, allows duplicates and is saved', () {
    String? saved;
    final v = Views([CameraView(name: 'Gate')], onSave: (s) => saved = s);
    v.place(0, 7);
    expect(v.current.cells, [7, null, null, null]);
    expect(v.selectedCell, 1, reason: 'moves on to the next empty tile');
    v.place(1, 8);
    v.place(0, 8); // already in tile 1: now in both
    expect(v.current.cells, [8, 8, null, null]);
    v.setColumns(1);
    expect(v.current.cells, [8]);
    v.setColumns(3);
    expect(v.current.cells, hasLength(9));

    final back = Views.decode(saved!)!;
    expect(back.current.name, 'Gate');
    expect(back.current.columns, 3);
    expect(back.current.cells.first, 8);
  });

  test('views can be added, renamed, removed and pruned', () {
    final v = Views.starter([1, 2]);
    v.add();
    expect(v.views.map((x) => x.name), ['View 1', 'View 2']);
    expect(v.selected, 1);
    v.rename(1, '  Yard  ');
    expect(v.current.name, 'Yard');
    v.remove(1);
    expect(v.views, hasLength(1));
    v.remove(0);
    expect(v.views, hasLength(1), reason: 'the last view stays');
    v.prune({2});
    expect(v.current.cells, [null, 2, null, null]);
  });

  test('bad saved data is ignored', () {
    expect(Views.decode('not json'), isNull);
  });

  test('tours are kept, pruned and cleared with their tile', () {
    String? saved;
    final v = Views([CameraView(name: 'Gate')], onSave: (s) => saved = s);
    v.setTour(1, const CameraTour(cameras: [3, 4, 5], seconds: 15));
    expect(v.current.cells[1], 3);
    final back = Views.decode(saved!)!;
    expect(back.current.tours[1]!.cameras, [3, 4, 5]);
    expect(back.current.tours[1]!.seconds, 15);

    back.prune({3, 5});
    expect(back.current.tours[1]!.cameras, [3, 5]);
    back.prune({5});
    expect(back.current.tours, isEmpty, reason: 'one camera is no tour');

    v.place(1, 9);
    expect(v.current.tours, isEmpty, reason: 'a picked camera ends the tour');
    v.setTour(3, const CameraTour(cameras: [1, 2]));
    v.setColumns(1);
    expect(v.current.tours, isEmpty);
  });

  test('deleting the open view keeps the selected tile on the next one', () {
    final v = Views([
      CameraView(name: 'Wall', columns: 4),
      CameraView(name: 'Gate', columns: 2, cells: [5, null, null, null]),
    ]);
    v.selectCell(12);
    final gone = v.remove(0)!;
    expect(gone.name, 'Wall');
    expect(v.current.name, 'Gate');
    expect(v.selectedCell, inInclusiveRange(0, 3));
    expect(v.current.cells[v.selectedCell], anyOf(isNull, 5));
    // Even a tile picked before a smaller layout stays in range.
    v.selectedCell = 9;
    expect(v.selectedCell, 3);
  });

  test('deleting a view before the open one keeps the same view open', () {
    final v = Views([
      CameraView(name: 'A'),
      CameraView(name: 'B'),
      CameraView(name: 'C'),
    ])..select(2);
    v.remove(0);
    expect(v.current.name, 'C');
    v.remove(1);
    expect(v.current.name, 'B', reason: 'the open view went: the next opens');
  });

  test('a deleted view comes back where it was', () {
    String? saved;
    final v = Views([
      CameraView(name: 'A'),
      CameraView(name: 'B', cells: [3]),
      CameraView(name: 'C'),
    ], onSave: (s) => saved = s);
    final gone = v.remove(1)!;
    expect(v.views.map((x) => x.name), ['A', 'C']);
    v.restore(1, gone);
    expect(v.views.map((x) => x.name), ['A', 'B', 'C']);
    expect(v.current.name, 'B');
    expect(Views.decode(saved!)!.views[1].cells.first, 3);
  });

  test('deleting a view still returns from an alarm view to the right one', () {
    final v = Views([
      CameraView(name: 'A'),
      CameraView(name: 'Site', columns: 1, cells: [1]),
      CameraView(name: 'D'),
    ])..select(1);
    v.routeAlarm(alarmId: 1, cameraId: 1);
    expect(v.current.name, alarmViewName);
    v.remove(0);
    v.keepAlarms((_) => false);
    expect(v.current.name, 'Site');
  });

  test('an edit goes to the view edited, even if another opened since', () {
    final v = Views([
      CameraView(name: 'Site', columns: 2, cells: [1, 2, null, null]),
    ]);
    final editing = v.current;
    final draft = editing.copy('Gatehouse')..cells[2] = 3;
    // An alarm opens an alarm view while the editor is open.
    v.current.cells
      ..[2] = 4
      ..[3] = 5;
    v.routeAlarm(alarmId: 9, cameraId: 1);
    expect(v.current.forAlarms, isTrue);
    v.replaceView(editing, draft);
    expect(v.views.map((x) => x.name), ['Gatehouse', alarmViewName]);
    expect(v.views.first.cells, [1, 2, 3, null]);
    expect(v.views.last.alarms.values.single.alarmId, 9);
    expect(v.current.forAlarms, isTrue, reason: 'the alarm view stays open');
  });

  test(
    'an edit keeps alarms that came up meanwhile, not ones acknowledged',
    () {
      final v = Views([
        CameraView(name: 'Site', columns: 2, cells: [1, 2, null, null]),
      ]);
      v.routeAlarm(alarmId: 1, cameraId: 1);
      final draft = v.current.copy('Site');
      expect(draft.alarms.values.single.alarmId, 1);
      // Meanwhile alarm 1 is acknowledged and alarm 2 comes up.
      v.keepAlarms((a) => a.alarmId != 1);
      v.routeAlarm(alarmId: 2, cameraId: 2);
      v.replaceCurrent(draft);
      expect([for (final a in v.current.alarms.values) a.alarmId], [2]);
    },
  );

  test('an edit of a view that closed meanwhile is kept as a new view', () {
    final v = Views([
      CameraView(name: 'Site', columns: 1, cells: [1]),
    ]);
    v.routeAlarm(alarmId: 1, cameraId: 1);
    final editing = v.current;
    final draft = editing.copy('My alarms');
    v.keepAlarms((_) => false);
    expect(v.views, hasLength(1));
    v.replaceView(editing, draft);
    expect(v.views.map((x) => x.name), ['Site', 'My alarms']);
    expect(v.current.forAlarms, isFalse);
  });

  test('cameras on a server that did not answer stay in views', () {
    final v = Views([
      CameraView(name: 'Fleet', columns: 2, cells: [1, 101, 102, null]),
    ]);
    v.setTour(3, const CameraTour(cameras: [1, 101, 2]));
    v.prune({1}, unsure: (id) => id > 100);
    expect(v.current.cells, [1, 101, 102, 1]);
    expect(v.current.tours[3]!.cameras, [1, 101]);
    v.prune({1});
    expect(v.current.cells, [1, null, null, 1]);
  });

  group('a new layout', () {
    test('takes the cameras in order, skipping empty tiles', () {
      final saved = <String>[];
      final v = Views([
        CameraView(
          name: 'Site',
          columns: 3,
          cells: [1, null, 2, null, null, 3, null, null, 4],
          tours: {
            6: const CameraTour(cameras: [5, 6]),
          },
          fills: {2: true},
        ),
      ], onSave: saved.add);
      final change = v.setLayout(TileLayout.grid(2))!;
      // 1, 2, 3, the tour and 4 held something: four fit. A tour's tile
      // holds its first camera.
      expect(v.current.cells, [1, 2, 3, 5]);
      expect(v.current.tours.keys, [3]);
      expect(v.current.fills, {1: true}, reason: 'the fit goes with it');
      expect(change.dropped, [8]);
      expect(change.droppedCameras, 1);
      expect(saved, hasLength(1));

      // The same layout again changes nothing.
      expect(v.setLayout(TileLayout.grid(2)), isNull);
      expect(saved, hasLength(1));

      // A bigger layout leaves the rest empty, and drops nothing.
      final bigger = v.setLayout(TileLayout.grid(3))!;
      expect(v.current.cells, [1, 2, 3, 5, null, null, null, null, null]);
      expect(v.current.tours.keys, [3]);
      expect(bigger.dropped, isEmpty);
    });

    test('Undo puts back the layout and everything that did not fit', () {
      final at = DateTime(2026, 12, 15, 15, 11);
      final v = Views([
        CameraView(
          name: 'Site',
          columns: 3,
          cells: [1, 2, null, 3, 4, 5, null, null, null],
          panels: {
            6: const TilePanel(
              kind: PanelKind.web,
              title: 'Weather',
              url: 'https://example.com',
            ),
          },
          armed: {2},
        ),
      ]);
      final before = v.encode();
      final change = v.setColumns(2)!;
      // 1, 2, the armed tile and 3 fit; 4, 5 and the page didn't.
      expect(v.current.cells, [1, 2, null, 3]);
      expect(v.current.armed, {2});
      expect(change.dropped, [4, 5, 6]);
      expect(change.droppedCameras, 2, reason: 'the page is not a camera');

      expect(v.undoLayout(change), isTrue);
      expect(v.encode(), before);
      expect(v.undoLayout(change), isFalse, reason: 'once');

      // An alarm that came up on a dropped tile's camera in the meantime
      // stays, on its tile, when Undo leaves that tile free.
      final again = v.setColumns(2)!;
      v.current.alarms[2] = TileAlarm(alarmId: 9, cameraId: 7, at: at);
      expect(v.undoLayout(again), isTrue);
      expect(v.current.layout, TileLayout.grid(3));
      expect(v.current.alarms[2]?.alarmId, 9);

      // Once the layout changed again, Undo can't.
      final third = v.setColumns(2)!;
      v.setColumns(1);
      expect(v.undoLayout(third), isFalse);
    });
  });

  test('taking a tile off and Undo', () {
    final v = Views([
      CameraView(
        name: 'Site',
        cells: [1, null, null, null],
        tours: {
          2: const CameraTour(cameras: [3, 4]),
        },
      ),
    ]);
    expect(v.clear(1), isNull, reason: 'nothing on it');
    final one = v.clear(0)!;
    expect(one.camera, 1);
    expect(v.current.cells.first, isNull);
    final tour = v.clear(2)!;
    expect(tour.tour?.cameras, [3, 4]);
    expect(v.undoClear(tour), isTrue);
    expect(v.current.tours[2]?.cameras, [3, 4]);
    expect(v.selectedCell, 2);
    // A camera put there since stays.
    v.place(0, 5);
    expect(v.undoClear(one), isFalse);
    expect(v.current.cells.first, 5);
  });

  test('a tile keeps its own fit, saved, swapped and read back', () {
    String? saved;
    final v = Views([
      CameraView(name: 'Site', cells: [1, 2, null, null]),
    ], onSave: (s) => saved = s);
    v.setFill(0, true);
    v.setFill(1, false);
    expect(v.current.fills, {0: true, 1: false});
    v.swap(0, 3);
    expect(v.current.fills, {3: true, 1: false});
    v.setFill(1, null);
    expect(v.current.fills, {3: true});
    final back = Views.decode(saved!)!;
    expect(back.current.fills, {3: true});
    // A view without fits saves none.
    v.setFill(3, null);
    expect(saved, isNot(contains('fills')));
  });
}
