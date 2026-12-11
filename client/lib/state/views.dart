import 'dart:convert';

import 'package:material_ui/material_ui.dart';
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

class CameraView {
  CameraView({
    required this.name,
    this.columns = 2,
    this.spotlight = false,
    List<int?>? cells,
    Map<int, CameraTour>? tours,
  }) : cells = List.of(cells ?? List.filled(columns * columns, null)),
       tours = {...?tours};

  String name;
  int columns;
  bool spotlight;

  /// Which camera each tile shows, row by row; null is an empty tile.
  List<int?> cells;

  /// Tiles that step through cameras, by tile index.
  Map<int, CameraTour> tours;

  Map<String, Object?> toJson() => {
    'name': name,
    'columns': columns,
    if (spotlight) 'spotlight': true,
    'cells': cells,
    if (tours.isNotEmpty)
      'tours': {for (final e in tours.entries) '${e.key}': e.value.toJson()},
  };

  factory CameraView.fromJson(Map<String, dynamic> j) {
    final cols = (j['columns'] as num?)?.toInt() ?? 2;
    final view = CameraView(
      name: j['name'] as String? ?? 'View',
      columns: viewSizes.contains(cols) ? cols : 2,
      spotlight: cols == 2 && j['spotlight'] == true,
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
    view._fit();
    return view;
  }

  void _fit() {
    final n = columns * columns;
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
    current
      ..spotlight = columns == 2 && spotlight
      ..columns = columns
      .._fit();
    // Point at the first empty tile, so picking a camera adds rather than
    // replaces.
    final empty = current.cells.indexOf(null);
    selectedCell = empty >= 0 ? empty : 0;
    _changed();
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
      ..spotlight = false
      ..columns = cols
      ..cells = [
        for (var i = 0; i < cols * cols; i++)
          i < cameraIds.length ? cameraIds[i] : null,
      ];
    final empty = current.cells.indexOf(null);
    selectedCell = empty >= 0 ? empty : 0;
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
