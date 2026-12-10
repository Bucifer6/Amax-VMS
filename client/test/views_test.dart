import 'package:amax_vms/state/views.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('a first view fits the cameras', () {
    expect(Views.starter([1]).current.columns, 1);
    expect(Views.starter([1, 2, 3]).current.cells, [1, 2, 3, null]);
    expect(Views.starter(List.generate(10, (i) => i)).current.columns, 4);
  });

  test('placing cameras fills tiles, swaps duplicates and is saved', () {
    String? saved;
    final v = Views([CameraView(name: 'Gate')], onSave: (s) => saved = s);
    v.place(0, 7);
    expect(v.current.cells, [7, null, null, null]);
    expect(v.selectedCell, 1, reason: 'moves on to the next empty tile');
    v.place(1, 8);
    v.place(0, 8); // already in tile 1: the two swap
    expect(v.current.cells, [8, 7, null, null]);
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
}
