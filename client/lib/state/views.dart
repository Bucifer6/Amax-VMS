import 'dart:convert';

import 'package:material_ui/material_ui.dart';
import 'package:flutter/foundation.dart' show listEquals;
import 'package:shared_preferences/shared_preferences.dart';

/// The grid sizes a view can use, as columns: 1x1, 2x2, 3x3 and 4x4.
const viewSizes = [1, 2, 3, 4];

/// A named grid of cameras that the user arranges and the app remembers.
/// A tile that steps through several cameras in turn.
class CameraTour {
  const CameraTour({required this.cameras, this.seconds = 10});

  /// The cameras, in the order shown; at least two.
  final List<int> cameras;

  /// How long each camera is shown.
  final int seconds;

  static const choices = [5, 10, 15, 30, 60];

  Map<String, Object?> toJson() => {'cameras': cameras, 'seconds': seconds};

  static CameraTour? fromJson(Object? j) {
    if (j is! Map) return null;
    final cams = [
      for (final c in (j['cameras'] as List? ?? const []))
        if (c is num) c.toInt(),
    ];
    final secs = (j['seconds'] as num?)?.toInt() ?? 10;
    if (cams.length < 2) return null;
    return CameraTour(cameras: cams, seconds: secs.clamp(3, 600));
  }
}

/// One tile of a layout: where it starts on the grid and how many grid
/// rows and columns it covers.
@immutable
class TileRect {
  const TileRect(this.row, this.col, {this.rows = 1, this.cols = 1});

  final int row, col, rows, cols;

  int get bottom => row + rows;
  int get right => col + cols;

  bool contains(int r, int c) =>
      r >= row && r < bottom && c >= col && c < right;

  bool overlaps(TileRect o) =>
      row < o.bottom && o.row < bottom && col < o.right && o.col < right;

  bool inside(TileRect o) =>
      row >= o.row && col >= o.col && bottom <= o.bottom && right <= o.right;

  /// The smallest rectangle covering both.
  TileRect union(TileRect o) {
    final r = row < o.row ? row : o.row;
    final c = col < o.col ? col : o.col;
    final b = bottom > o.bottom ? bottom : o.bottom;
    final ri = right > o.right ? right : o.right;
    return TileRect(r, c, rows: b - r, cols: ri - c);
  }

  List<int> toJson() => [row, col, rows, cols];

  static TileRect? fromJson(Object? j) {
    if (j is! List || j.length != 4 || j.any((v) => v is! num)) return null;
    final v = [for (final x in j) (x as num).toInt()];
    if (v[0] < 0 || v[1] < 0 || v[2] < 1 || v[3] < 1) return null;
    return TileRect(v[0], v[1], rows: v[2], cols: v[3]);
  }

  @override
  bool operator ==(Object other) =>
      other is TileRect &&
      other.row == row &&
      other.col == col &&
      other.rows == rows &&
      other.cols == cols;

  @override
  int get hashCode => Object.hash(row, col, rows, cols);

  @override
  String toString() => 'TileRect($row, $col, ${rows}x$cols)';
}

/// How a view's tiles are laid out: a grid of [rows] by [cols] where each
/// tile covers one or more grid squares. Tiles are kept in reading order
/// (top to bottom, left to right) and always cover the grid exactly.
@immutable
class TileLayout {
  TileLayout._(this.rows, this.cols, List<TileRect> tiles)
    : tiles = List.unmodifiable(
        [...tiles]
          ..sort((a, b) => a.row != b.row ? a.row - b.row : a.col - b.col),
      );

  /// The largest grid, in rows or columns.
  static const maxSide = 8;

  final int rows, cols;
  final List<TileRect> tiles;

  /// Every square its own tile.
  factory TileLayout.grid(int rows, [int? cols]) {
    final c = (cols ?? rows).clamp(1, maxSide);
    final r = rows.clamp(1, maxSide);
    return TileLayout._(r, c, [
      for (var i = 0; i < r; i++)
        for (var j = 0; j < c; j++) TileRect(i, j),
    ]);
  }

  /// Builds a layout from tiles, or null when they overlap, leave a gap
  /// or go off the grid.
  static TileLayout? of(int rows, int cols, List<TileRect> tiles) {
    if (rows < 1 || cols < 1 || rows > maxSide || cols > maxSide) return null;
    final seen = List.filled(rows * cols, false);
    for (final t in tiles) {
      if (t.bottom > rows || t.right > cols) return null;
      for (var r = t.row; r < t.bottom; r++) {
        for (var c = t.col; c < t.right; c++) {
          if (seen[r * cols + c]) return null;
          seen[r * cols + c] = true;
        }
      }
    }
    if (seen.contains(false)) return null;
    return TileLayout._(rows, cols, tiles);
  }

  /// One big tile on the left and three down the right.
  static final spotlight = TileLayout._(3, 3, const [
    TileRect(0, 0, rows: 3, cols: 2),
    TileRect(0, 2),
    TileRect(1, 2),
    TileRect(2, 2),
  ]);

  /// Ready-made layouts for the layout picker, with their names.
  static final presets = <(String, TileLayout)>[
    for (final n in viewSizes) ('$n×$n', TileLayout.grid(n)),
    ('5×5', TileLayout.grid(5)),
    ('6×6', TileLayout.grid(6)),
    ('1 + 3', spotlight),
    ('1 + 5', _big(3, 3, const [TileRect(0, 0, rows: 2, cols: 2)])),
    ('1 + 7', _big(4, 4, const [TileRect(0, 0, rows: 3, cols: 3)])),
    ('1 + 12', _big(4, 4, const [TileRect(1, 1, rows: 2, cols: 2)])),
    (
      '2 + 8',
      _big(4, 4, const [
        TileRect(0, 0, rows: 2, cols: 2),
        TileRect(0, 2, rows: 2, cols: 2),
      ]),
    ),
    ('1 + 9', _big(4, 5, const [TileRect(0, 0, rows: 3, cols: 3)])),
  ];

  /// A grid where [big] tiles are merged and every other square is a tile.
  static TileLayout _big(int rows, int cols, List<TileRect> big) =>
      TileLayout._(rows, cols, [
        ...big,
        for (var r = 0; r < rows; r++)
          for (var c = 0; c < cols; c++)
            if (!big.any((b) => b.contains(r, c))) TileRect(r, c),
      ]);

  /// The name of the preset this matches, if any.
  String? get presetName =>
      presets.where((p) => p.$2 == this).map((p) => p.$1).firstOrNull;

  /// For a square grid of single tiles, its side; otherwise null.
  int? get uniformSide =>
      rows == cols && tiles.every((t) => t.rows == 1 && t.cols == 1)
      ? rows
      : null;

  /// The tile covering a grid square.
  int tileAt(int row, int col) => tiles.indexWhere((t) => t.contains(row, col));

  /// Merges every tile touching [area] into one, growing the area until
  /// no tile sticks out of it. Returns the new layout and, for each new
  /// tile, the old tiles it came from.
  (TileLayout, List<List<int>>) merge(TileRect area) {
    var a = area;
    var grown = true;
    while (grown) {
      grown = false;
      for (final t in tiles) {
        if (t.overlaps(a) && !t.inside(a)) {
          a = a.union(t);
          grown = true;
        }
      }
    }
    final kept = <TileRect>[];
    final from = <TileRect, List<int>>{};
    final merged = <int>[];
    for (final (i, t) in tiles.indexed) {
      if (t.inside(a)) {
        merged.add(i);
      } else {
        kept.add(t);
        from[t] = [i];
      }
    }
    from[a] = merged;
    final out = TileLayout._(rows, cols, [...kept, a]);
    return (out, [for (final t in out.tiles) from[t]!]);
  }

  /// Splits a tile back into single squares. Returns the new layout and,
  /// for each new tile, the old tile it came from (the split tile's first
  /// square keeps it; the rest are new and empty).
  (TileLayout, List<List<int>>) split(int index) {
    final t = tiles[index];
    final parts = [
      for (var r = t.row; r < t.bottom; r++)
        for (var c = t.col; c < t.right; c++) TileRect(r, c),
    ];
    final out = TileLayout._(rows, cols, [
      for (final (i, x) in tiles.indexed)
        if (i != index) x,
      ...parts,
    ]);
    return (
      out,
      [
        for (final x in out.tiles)
          if (x == parts.first)
            [index]
          else if (parts.contains(x))
            <int>[]
          else
            [tiles.indexOf(x)],
      ],
    );
  }

  /// The same tiles on a grid of a new size: tiles that no longer fit are
  /// cut down or dropped and new squares become single tiles. Returns the
  /// layout and where each new tile came from, as for [merge].
  (TileLayout, List<List<int>>) resize(int newRows, int newCols) {
    final r = newRows.clamp(1, maxSide);
    final c = newCols.clamp(1, maxSide);
    final kept = <TileRect, int>{};
    for (final (i, t) in tiles.indexed) {
      if (t.row >= r || t.col >= c) continue;
      final cut = TileRect(
        t.row,
        t.col,
        rows: t.bottom > r ? r - t.row : t.rows,
        cols: t.right > c ? c - t.col : t.cols,
      );
      kept[cut] = i;
    }
    final all = [
      ...kept.keys,
      for (var i = 0; i < r; i++)
        for (var j = 0; j < c; j++)
          if (!kept.keys.any((k) => k.contains(i, j))) TileRect(i, j),
    ];
    final out = TileLayout._(r, c, all);
    return (
      out,
      [
        for (final t in out.tiles)
          if (kept.containsKey(t)) [kept[t]!] else <int>[],
      ],
    );
  }

  Map<String, Object?> toJson() => {
    'rows': rows,
    'cols': cols,
    'tiles': [for (final t in tiles) t.toJson()],
  };

  static TileLayout? fromJson(Object? j) {
    if (j is! Map) return null;
    final rows = (j['rows'] as num?)?.toInt() ?? 0;
    final cols = (j['cols'] as num?)?.toInt() ?? 0;
    final list = j['tiles'];
    if (list is! List) return null;
    final tiles = <TileRect>[];
    for (final t in list) {
      final r = TileRect.fromJson(t);
      if (r == null) return null;
      tiles.add(r);
    }
    return of(rows, cols, tiles);
  }

  @override
  bool operator ==(Object other) =>
      other is TileLayout &&
      other.rows == rows &&
      other.cols == cols &&
      listEquals(other.tiles, tiles);

  @override
  int get hashCode => Object.hash(rows, cols, Object.hashAll(tiles));
}

/// A named arrangement of cameras on a [TileLayout] that the user builds
/// and the app remembers.
class CameraView {
  CameraView({
    required this.name,
    int columns = 2,
    bool spotlight = false,
    TileLayout? layout,
    List<int?>? cells,
    Map<int, CameraTour>? tours,
  }) : layout =
           layout ??
           (spotlight ? TileLayout.spotlight : TileLayout.grid(columns)),
       cells = List.of(cells ?? const []),
       tours = {...?tours} {
    _fit();
  }

  String name;
  TileLayout layout;

  /// For a square grid, its side; for any other layout, its columns.
  int get columns => layout.uniformSide ?? layout.cols;

  /// True for the 1 + 3 layout.
  bool get spotlight => layout == TileLayout.spotlight;

  /// Which camera each tile shows, in the layout's tile order; null is an
  /// empty tile.
  List<int?> cells;

  /// Tiles that step through cameras, by tile index.
  Map<int, CameraTour> tours;

  CameraView copy(String name) =>
      CameraView(name: name, layout: layout, cells: cells, tours: tours);

  Map<String, Object?> toJson() => {
    'name': name,
    // Kept so an older app opening these views still gets a grid.
    'columns': layout.uniformSide ?? 2,
    if (spotlight) 'spotlight': true,
    if (layout.uniformSide == null && !spotlight) 'layout': layout.toJson(),
    'cells': cells,
    if (tours.isNotEmpty)
      'tours': {for (final e in tours.entries) '${e.key}': e.value.toJson()},
  };

  factory CameraView.fromJson(Map<String, dynamic> j) {
    final cols = (j['columns'] as num?)?.toInt() ?? 2;
    final layout = TileLayout.fromJson(j['layout']);
    return CameraView(
      name: j['name'] as String? ?? 'View',
      columns: viewSizes.contains(cols) ? cols : 2,
      spotlight: j['spotlight'] == true,
      layout: layout,
      cells: [
        for (final c in (j['cells'] as List? ?? const [])) (c as num?)?.toInt(),
      ],
      tours: {
        for (final e in ((j['tours'] as Map?) ?? const {}).entries)
          if (int.tryParse('${e.key}') != null &&
              CameraTour.fromJson(e.value) != null)
            int.parse('${e.key}'): CameraTour.fromJson(e.value)!,
      },
    );
  }

  /// Moves cameras and tours onto a new layout; [from] says, for each new
  /// tile, which old tiles it came from (the first with a camera wins).
  void relayout(TileLayout next, List<List<int>> from) {
    final oldCells = cells;
    final oldTours = tours;
    final used = <int>{};
    cells = [];
    tours = {};
    for (final (i, sources) in from.indexed) {
      int? cam;
      for (final s in sources) {
        final tour = oldTours[s];
        if (tour != null) {
          tours[i] = tour;
          cam = tour.cameras.first;
          break;
        }
        final c = s < oldCells.length ? oldCells[s] : null;
        if (c != null && used.add(c)) {
          cam = c;
          break;
        }
      }
      cells.add(cam);
    }
    layout = next;
    _fit();
  }

  void _fit() {
    final n = layout.tiles.length;
    if (cells.length > n) cells = cells.sublist(0, n);
    while (cells.length < n) {
      cells.add(null);
    }
    tours.removeWhere((cell, _) => cell >= n);
  }
}

/// The user's views for one server, and which one is open.
class Views extends ChangeNotifier {
  Views(List<CameraView> views, {this.onSave, this._selected = 0})
    : views = views.isEmpty ? [CameraView(name: 'View 1')] : views;

  /// Builds a first view showing the given cameras, as many as fit.
  factory Views.starter(List<int> cameraIds, {ViewSaver? onSave}) {
    final cols = cameraIds.length <= 1
        ? 1
        : cameraIds.length <= 4
        ? 2
        : cameraIds.length <= 9
        ? 3
        : 4;
    return Views([
      CameraView(
        name: 'View 1',
        columns: cols,
        cells: [
          for (var i = 0; i < cols * cols; i++)
            i < cameraIds.length ? cameraIds[i] : null,
        ],
      ),
    ], onSave: onSave);
  }

  final List<CameraView> views;
  final ViewSaver? onSave;
  int _selected;

  /// The tile that a camera picked from the list goes into.
  int selectedCell = 0;

  int get selected => _selected.clamp(0, views.length - 1);
  CameraView get current => views[selected];

  void select(int index) {
    _selected = index.clamp(0, views.length - 1);
    selectedCell = 0;
    _changed();
  }

  void selectCell(int cell) {
    selectedCell = cell;
    notifyListeners();
  }

  void setColumns(int columns, {bool spotlight = false}) {
    if (!viewSizes.contains(columns)) return;
    setLayout(
      columns == 2 && spotlight
          ? TileLayout.spotlight
          : TileLayout.grid(columns),
    );
  }

  /// Switches the open view to another layout, keeping cameras in tile
  /// order (tiles past the end are dropped).
  void setLayout(TileLayout layout) {
    final n = layout.tiles.length;
    current.relayout(layout, [
      for (var i = 0; i < n; i++) [i],
    ]);
    _pointAtEmpty();
    _changed();
  }

  /// Replaces the open view's layout, cameras and tours together, as the
  /// view editor does; [name] renames it when given.
  void replaceCurrent(CameraView edited) {
    current
      ..name = edited.name.trim().isEmpty ? current.name : edited.name.trim()
      ..layout = edited.layout
      ..cells = List.of(edited.cells)
      ..tours = {...edited.tours};
    current._fit();
    _pointAtEmpty();
    _changed();
  }

  /// Saves a copy of the open view under a new name and opens it.
  void duplicate(String name) {
    final trimmed = name.trim();
    views.add(current.copy(trimmed.isEmpty ? '${current.name} copy' : trimmed));
    select(views.length - 1);
  }

  /// Adds a ready-made view and opens it.
  void addView(CameraView view) {
    views.add(view);
    select(views.length - 1);
  }

  // Point at the first empty tile, so picking a camera adds rather than
  // replaces.
  void _pointAtEmpty() {
    final empty = current.cells.indexOf(null);
    selectedCell = empty >= 0 ? empty : 0;
  }

  /// Puts a camera in a tile. If the camera is already in another tile of
  /// this view, the two tiles swap, so a camera appears only once.
  void place(int cell, int cameraId) {
    final cells = current.cells;
    if (cell < 0 || cell >= cells.length) return;
    final from = cells.indexOf(cameraId);
    if (from >= 0 && from != cell) {
      cells[from] = cells[cell];
      current.tours.remove(from);
    }
    cells[cell] = cameraId;
    current.tours.remove(cell);
    // Move on to the next empty tile, so picking cameras fills the grid.
    final next = cells.indexOf(null);
    selectedCell = next >= 0 ? next : cell;
    _changed();
  }

  /// Shows these cameras in the current view, in order, with the smallest
  /// grid that holds them (up to 4×4; the rest are left out).
  void showAll(List<int> cameraIds) {
    if (cameraIds.isEmpty) return;
    final cols = viewSizes.firstWhere(
      (n) => n * n >= cameraIds.length,
      orElse: () => viewSizes.last,
    );
    current.tours.clear();
    current
      ..layout = TileLayout.grid(cols)
      ..cells = [
        for (var i = 0; i < cols * cols; i++)
          i < cameraIds.length ? cameraIds[i] : null,
      ];
    _pointAtEmpty();
    _changed();
  }

  void clear(int cell) {
    if (cell < 0 || cell >= current.cells.length) return;
    current.cells[cell] = null;
    current.tours.remove(cell);
    selectedCell = cell;
    _changed();
  }

  /// Makes a tile step through cameras, or with null stop it.
  void setTour(int cell, CameraTour? tour) {
    if (cell < 0 || cell >= current.cells.length) return;
    if (tour == null || tour.cameras.length < 2) {
      current.tours.remove(cell);
    } else {
      current.tours[cell] = tour;
      current.cells[cell] = tour.cameras.first;
    }
    _changed();
  }

  void add() {
    var n = views.length + 1;
    while (views.any((v) => v.name == 'View $n')) {
      n++;
    }
    views.add(CameraView(name: 'View $n'));
    select(views.length - 1);
  }

  void rename(int index, String name) {
    final trimmed = name.trim();
    if (trimmed.isEmpty) return;
    views[index].name = trimmed;
    _changed();
  }

  void remove(int index) {
    if (views.length <= 1) return;
    views.removeAt(index);
    if (_selected >= views.length) _selected = views.length - 1;
    _changed();
  }

  /// Takes out cameras that no longer exist.
  void prune(Set<int> cameraIds) {
    var changed = false;
    for (final v in views) {
      for (var i = 0; i < v.cells.length; i++) {
        final id = v.cells[i];
        if (id != null && !cameraIds.contains(id)) {
          v.cells[i] = null;
          changed = true;
        }
      }
      for (final e in v.tours.entries.toList()) {
        final kept = e.value.cameras.where(cameraIds.contains).toList();
        if (kept.length == e.value.cameras.length) continue;
        changed = true;
        if (kept.length < 2) {
          v.tours.remove(e.key);
        } else {
          v.tours[e.key] = CameraTour(cameras: kept, seconds: e.value.seconds);
          v.cells[e.key] ??= kept.first;
        }
      }
    }
    if (changed) _changed();
  }

  String encode() => jsonEncode({
    'selected': selected,
    'views': views.map((v) => v.toJson()).toList(),
  });

  static Views? decode(String text, {ViewSaver? onSave}) {
    try {
      final j = jsonDecode(text) as Map<String, dynamic>;
      return Views(
        [
          for (final v in (j['views'] as List? ?? const []))
            CameraView.fromJson(v as Map<String, dynamic>),
        ],
        selected: (j['selected'] as num?)?.toInt() ?? 0,
        onSave: onSave,
      );
    } catch (_) {
      return null;
    }
  }

  void _changed() {
    onSave?.call(encode());
    notifyListeners();
  }
}

typedef ViewSaver = void Function(String encoded);

/// Stores views per server address on this device.
class ViewStore {
  const ViewStore(this.address);

  final String address;

  String get _key => 'views.$address';

  Future<String?> load() async =>
      (await SharedPreferences.getInstance()).getString(_key);

  Future<void> save(String encoded) async =>
      (await SharedPreferences.getInstance()).setString(_key, encoded);
}
