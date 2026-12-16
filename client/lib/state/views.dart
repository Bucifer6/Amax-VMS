import 'dart:convert';
import 'dart:math' as math;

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

  /// What the layout is called in lists: a square grid of single tiles by
  /// its side ("3×3"), anything else by how many tiles it has ("12 tiles").
  String get name {
    final side = uniformSide;
    if (side != null) return '$side×$side';
    return tiles.length == 1 ? '1 tile' : '${tiles.length} tiles';
  }

  /// Its grid, in squares across by squares down ("4 × 3 grid").
  String get gridText => '$cols × $rows grid';

  /// Its tiles bigger than one square, with their size across by down and
  /// where they are, then the single squares: "2 by 3 tile on the left, 3
  /// single squares". Empty when every tile is one square, as [name] and
  /// [gridText] then say it all.
  String get shapeText {
    final big = [
      for (final t in tiles)
        if (t.rows > 1 || t.cols > 1) t,
    ];
    if (big.isEmpty) return '';
    final singles = tiles.length - big.length;
    return [
      for (final t in big) '${t.cols} by ${t.rows} tile ${_where(t)}',
      if (singles == 1) '1 single square',
      if (singles > 1) '$singles single squares',
    ].join(', ');
  }

  /// [gridText] and then [shapeText], for screen readers, which can't see
  /// the drawing: layouts with the same name and grid sound different.
  String get gridSpoken =>
      shapeText.isEmpty ? gridText : '$gridText, $shapeText';

  /// Where tile [t] is on the grid, in words.
  String _where(TileRect t) {
    String squares(int n) => n == 1 ? '1 square' : '$n squares';
    final top = t.row == 0, bottom = t.bottom == rows;
    final left = t.col == 0, right = t.right == cols;
    // The edge it is on, if any; a tile on both edges fills that way.
    final edgeDown = top == bottom
        ? null
        : top
        ? 'top'
        : 'bottom';
    final edgeAcross = left == right
        ? null
        : left
        ? 'left'
        : 'right';
    final fromTop = '${squares(t.row)} from the top';
    final fromLeft = '${squares(t.col)} from the left';
    if (top && bottom && left && right) return 'filling the grid';
    if (top && bottom) {
      return edgeAcross == null
          ? 'from top to bottom, $fromLeft'
          : 'on the $edgeAcross';
    }
    if (left && right) {
      return edgeDown == null
          ? 'from side to side, $fromTop'
          : 'across the $edgeDown';
    }
    return switch ((edgeDown, edgeAcross)) {
      (final d?, final a?) => 'at the $d $a',
      (final d?, null) => 'at the $d, $fromLeft',
      (null, final a?) => 'on the $a, $fromTop',
      (null, null) => '$fromTop and $fromLeft',
    };
  }

  /// The tile covering a grid square.
  int tileAt(int row, int col) => tiles.indexWhere((t) => t.contains(row, col));

  /// The tile next to tile [index] on [side], or -1 at the edge of the
  /// grid. Where several tiles touch that side, it is the one level with
  /// the tile's top (for left and right) or left edge (for above and
  /// below).
  int beside(int index, AxisDirection side) {
    final t = tiles[index];
    final (r, c) = switch (side) {
      AxisDirection.right => (t.row, t.right),
      AxisDirection.down => (t.bottom, t.col),
      AxisDirection.left => (t.row, t.col - 1),
      AxisDirection.up => (t.row - 1, t.col),
    };
    if (r < 0 || c < 0 || r >= rows || c >= cols) return -1;
    return tileAt(r, c);
  }

  /// Joins tiles [a] and [b], which share an edge, into one. Like
  /// [merge], the joined tile grows until no other tile sticks out of it.
  /// Returns the new layout and where each new tile came from.
  (TileLayout, List<List<int>>) join(int a, int b) =>
      merge(tiles[a].union(tiles[b]));

  /// Splits tile [index] in two along grid line [at]: a line between
  /// columns for [Axis.vertical] (two tiles side by side), between rows
  /// for [Axis.horizontal] (one above the other). The line has to cross
  /// the tile. Returns the new layout and where each new tile came from:
  /// the left or top part keeps what the tile showed, and the other part
  /// is new and empty.
  (TileLayout, List<List<int>>) splitLine(int index, Axis axis, int at) {
    final t = tiles[index];
    final (first, second) = switch (axis) {
      Axis.vertical when t.col < at && at < t.right => (
        TileRect(t.row, t.col, rows: t.rows, cols: at - t.col),
        TileRect(t.row, at, rows: t.rows, cols: t.right - at),
      ),
      Axis.horizontal when t.row < at && at < t.bottom => (
        TileRect(t.row, t.col, rows: at - t.row, cols: t.cols),
        TileRect(at, t.col, rows: t.bottom - at, cols: t.cols),
      ),
      _ => throw ArgumentError.value(at, 'at', 'is not a line across $t'),
    };
    final out = TileLayout._(rows, cols, [
      for (final (i, x) in tiles.indexed)
        if (i != index) x,
      first,
      second,
    ]);
    return (
      out,
      [
        for (final x in out.tiles)
          if (x == first)
            [index]
          else if (x == second)
            <int>[]
          else
            [tiles.indexOf(x)],
      ],
    );
  }

  /// How near, in logical pixels, a pointer has to be to a line.
  static const lineReach = 8.0;

  /// The line under [p] when the layout is drawn at [size], or null: a
  /// line between two tiles, which joins them, or a line inside a merged
  /// tile, which splits it. Lines count within [reach] of the pointer (a
  /// third of a square at most, so the middle of a small square is never
  /// a line); the outer edge of the grid is never one. Where a line across
  /// meets a line down, the nearer one wins.
  LayoutLine? lineAt(Size size, Offset p, {double reach = lineReach}) {
    if (size.isEmpty ||
        p.dx < 0 ||
        p.dy < 0 ||
        p.dx > size.width ||
        p.dy > size.height) {
      return null;
    }
    final w = size.width / cols, h = size.height / rows;
    LayoutLine? down, across;
    var downGap = double.infinity, acrossGap = double.infinity;
    final k = (p.dx / w).round();
    if (k > 0 && k < cols) {
      final gap = (p.dx - k * w).abs();
      if (gap <= math.min(reach, w / 3)) {
        down = _lineAt(Axis.vertical, k, (p.dy / h).floor(), size);
        downGap = gap;
      }
    }
    final j = (p.dy / h).round();
    if (j > 0 && j < rows) {
      final gap = (p.dy - j * h).abs();
      if (gap <= math.min(reach, h / 3)) {
        across = _lineAt(Axis.horizontal, j, (p.dx / w).floor(), size);
        acrossGap = gap;
      }
    }
    return acrossGap < downGap ? across : down ?? across;
  }

  /// The line [at] that runs along [axis], where it passes square [along]
  /// (a row for a line down, a column for one across).
  LayoutLine _lineAt(Axis axis, int at, int along, Size size) {
    final w = size.width / cols, h = size.height / rows;
    final down = axis == Axis.vertical;
    final n = along.clamp(0, (down ? rows : cols) - 1);
    final a = down ? tileAt(n, at - 1) : tileAt(at - 1, n);
    final b = down ? tileAt(n, at) : tileAt(at, n);
    final ta = tiles[a], tb = tiles[b];
    final int start, end;
    if (down) {
      start = math.max(ta.row, tb.row);
      end = math.min(ta.bottom, tb.bottom);
    } else {
      start = math.max(ta.col, tb.col);
      end = math.min(ta.right, tb.right);
    }
    return LayoutLine._(
      action: a == b ? LineAction.split : LineAction.join,
      a: a,
      b: b,
      axis: axis,
      at: at,
      start: start,
      end: end,
      segment: down
          ? Rect.fromLTRB(at * w, start * h, at * w, end * h)
          : Rect.fromLTRB(start * w, at * h, end * w, at * h),
    );
  }

  /// [area] grown until no tile sticks out of it: the tile that [merge]
  /// makes of it, so a join can show beforehand every tile it takes in.
  TileRect grow(TileRect area) {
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
    return a;
  }

  /// The tiles wholly inside [area], in order.
  List<int> tilesIn(TileRect area) => [
    for (final (i, t) in tiles.indexed)
      if (t.inside(area)) i,
  ];

  /// Merges every tile touching [area] into one, growing the area until
  /// no tile sticks out of it. Returns the new layout and, for each new
  /// tile, the old tiles it came from.
  (TileLayout, List<List<int>>) merge(TileRect area) {
    final a = grow(area);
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

/// What clicking a [LayoutLine] does.
enum LineAction {
  /// The line is between two tiles: clicking it makes them one.
  join,

  /// The line runs inside a merged tile: clicking it parts the tile there.
  split,
}

/// A grid line under the pointer in a layout editor, found by
/// [TileLayout.lineAt].
@immutable
class LayoutLine {
  const LayoutLine._({
    required this.action,
    required this.a,
    required this.b,
    required this.axis,
    required this.at,
    required this.start,
    required this.end,
    required this.segment,
  });

  final LineAction action;

  /// The tiles either side, left or top first. For a [LineAction.split]
  /// line both are the tile it crosses.
  final int a, b;

  /// The tile a split line crosses, or the first of the two it joins.
  int get index => a;

  bool get joins => action == LineAction.join;

  /// Which way the line runs: an [Axis.vertical] line stands between
  /// tiles side by side.
  final Axis axis;

  /// Which grid line: between columns [at] - 1 and [at] for a vertical
  /// line, between rows for a horizontal one.
  final int at;

  /// Where the line starts and ends, in squares: rows for a vertical
  /// line, columns for a horizontal one. A join line is the edge the two
  /// tiles share; a split line crosses its whole tile.
  final int start, end;

  /// The line where the layout is drawn, from one end to the other.
  final Rect segment;

  /// What clicking the line makes of [layout], the layout it was found in:
  /// the new layout and where each new tile came from.
  (TileLayout, List<List<int>>) applyTo(TileLayout layout) =>
      joins ? layout.join(a, b) : layout.splitLine(index, axis, at);

  /// For a join line, the tile a click makes of [layout]: the two tiles
  /// either side, grown to take in any tile that would stick out of it.
  /// Null for a split line.
  TileRect? joinedIn(TileLayout layout) =>
      joins ? layout.grow(layout.tiles[a].union(layout.tiles[b])) : null;

  @override
  bool operator ==(Object other) =>
      other is LayoutLine &&
      other.action == action &&
      other.a == a &&
      other.b == b &&
      other.axis == axis &&
      other.at == at &&
      other.start == start &&
      other.end == end;

  @override
  int get hashCode => Object.hash(action, a, b, axis, at, start, end);

  @override
  String toString() =>
      'LayoutLine(${action.name} $a/$b, ${axis.name} $at, $start-$end)';
}

/// What a tile shows in place of a camera.
enum PanelKind {
  /// A web page, such as a building management or weather page.
  web('web', 'Web page', Icons.language),

  /// One of the site maps.
  map('map', 'Map', Icons.map_outlined),

  /// The action buttons, to run rules with one press.
  buttons('buttons', 'Action buttons', Icons.touch_app_outlined);

  const PanelKind(this.wire, this.label, this.icon);
  final String wire, label;
  final IconData icon;

  static PanelKind? parse(Object? s) {
    for (final k in values) {
      if (k.wire == s) return k;
    }
    return null;
  }
}

/// A tile's content other than a camera: a web page, a map or buttons.
class TilePanel {
  const TilePanel({
    required this.kind,
    this.title = '',
    this.url = '',
    this.mapId = 0,
  });

  final PanelKind kind;

  /// Shown at the top of the tile; empty uses the kind's name (or the
  /// page's address, or the map's name).
  final String title;

  /// For [PanelKind.web]: an http or https address.
  final String url;

  /// For [PanelKind.map]: the site map; 0 shows the first.
  final int mapId;

  Map<String, Object?> toJson() => {
    'kind': kind.wire,
    if (title.isNotEmpty) 'title': title,
    if (url.isNotEmpty) 'url': url,
    if (mapId != 0) 'map': mapId,
  };

  static TilePanel? fromJson(Object? j) {
    if (j is! Map) return null;
    final kind = PanelKind.parse(j['kind']);
    if (kind == null) return null;
    final url = j['url'] as String? ?? '';
    if (kind == PanelKind.web && !isWebAddress(url)) return null;
    return TilePanel(
      kind: kind,
      title: j['title'] as String? ?? '',
      url: url,
      mapId: (j['map'] as num?)?.toInt() ?? 0,
    );
  }

  @override
  bool operator ==(Object other) =>
      other is TilePanel &&
      other.kind == kind &&
      other.title == title &&
      other.url == url &&
      other.mapId == mapId;

  @override
  int get hashCode => Object.hash(kind, title, url, mapId);
}

/// An action button or an input's icon placed on a tile, where the
/// operator dragged it.
class TileItem {
  const TileItem({
    required this.kind,
    required this.id,
    this.x = 0.5,
    this.y = 0.5,
    this.label = '',
    this.icon = '',
  });

  /// button (an action button) or point (an input or device whose icon
  /// shows its state).
  final String kind;

  /// The action button's or point's id.
  final int id;

  /// Where its centre is, as fractions of the tile's width and height.
  final double x, y;

  /// Shown on it; empty uses the button's or point's name.
  final String label;

  /// For a point, the map symbol to draw; empty uses the point's kind.
  final String icon;

  static const button = 'button', point = 'point';

  TileItem moved(double x, double y) => TileItem(
    kind: kind,
    id: id,
    x: x.clamp(0.0, 1.0),
    y: y.clamp(0.0, 1.0),
    label: label,
    icon: icon,
  );

  Map<String, Object?> toJson() => {
    'kind': kind,
    'id': id,
    'x': double.parse(x.toStringAsFixed(4)),
    'y': double.parse(y.toStringAsFixed(4)),
    if (label.isNotEmpty) 'label': label,
    if (icon.isNotEmpty) 'icon': icon,
  };

  static TileItem? fromJson(Object? j) {
    if (j is! Map) return null;
    final kind = j['kind'];
    final id = (j['id'] as num?)?.toInt() ?? 0;
    if ((kind != button && kind != point) || id <= 0) return null;
    return TileItem(
      kind: kind as String,
      id: id,
      x: ((j['x'] as num?)?.toDouble() ?? 0.5).clamp(0.0, 1.0),
      y: ((j['y'] as num?)?.toDouble() ?? 0.5).clamp(0.0, 1.0),
      label: j['label'] as String? ?? '',
      icon: j['icon'] as String? ?? '',
    );
  }
}

/// True for an http or https address with a host.
bool isWebAddress(String s) {
  final u = Uri.tryParse(s.trim());
  return u != null &&
      (u.scheme == 'http' || u.scheme == 'https') &&
      u.host.isNotEmpty;
}

/// An alarm brought up on a tile. The tile shows the alarm's camera
/// until someone acknowledges the alarm, then goes back to what it showed.
class TileAlarm {
  const TileAlarm({
    required this.alarmId,
    required this.cameraId,
    required this.at,
  });

  final int alarmId, cameraId;

  /// When it came to the tile.
  final DateTime at;

  Map<String, Object?> toJson() => {
    'alarm': alarmId,
    'camera': cameraId,
    'at': at.toUtc().toIso8601String(),
  };

  static TileAlarm? fromJson(Object? j) {
    if (j is! Map) return null;
    final id = (j['alarm'] as num?)?.toInt() ?? 0;
    final cam = (j['camera'] as num?)?.toInt() ?? 0;
    if (id <= 0 || cam <= 0) return null;
    return TileAlarm(
      alarmId: id,
      cameraId: cam,
      at:
          DateTime.tryParse(j['at'] as String? ?? '')?.toLocal() ??
          DateTime.now(),
    );
  }
}

/// Where [Views.routeAlarm] put an alarm.
class AlarmPlace {
  const AlarmPlace(this.view, this.cell, {this.armed = false});

  final int view, cell;

  /// True when it went to a tile the operator armed.
  final bool armed;
}

/// The name of views the app makes for alarms that found no free tile.
const alarmViewName = 'Alarms';

/// At most this many alarm views are made; after that, new alarms take
/// the tile of the oldest alarm in the last one.
const maxAlarmViews = 5;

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
    Set<int>? armed,
    Map<int, TileAlarm>? alarms,
    Map<int, TilePanel>? panels,
    Map<int, List<TileItem>>? items,
    Map<int, bool>? fills,
    this.forAlarms = false,
  }) : layout =
           layout ??
           (spotlight ? TileLayout.spotlight : TileLayout.grid(columns)),
       cells = List.of(cells ?? const []),
       tours = {...?tours},
       armed = {...?armed},
       alarms = {...?alarms},
       panels = {...?panels},
       items = {
         for (final e in (items ?? const <int, List<TileItem>>{}).entries)
           e.key: List.of(e.value),
       },
       fills = {...?fills} {
    _fit();
  }

  /// Tiles armed for alarms, by tile index: alarms go to them first.
  Set<int> armed;

  /// How tiles show their camera's picture where the operator chose for
  /// that tile, by tile index: true fills the tile, cutting off the edges
  /// of the picture; false shows the whole picture, with black bars.
  /// Tiles not here follow the device's setting (see TileFit).
  Map<int, bool> fills;

  /// Tiles showing a web page, map or buttons in place of a camera, by
  /// tile index.
  Map<int, TilePanel> panels;

  /// Action buttons and input icons placed over tiles, by tile index.
  Map<int, List<TileItem>> items;

  /// Alarms shown on tiles until acknowledged, by tile index.
  Map<int, TileAlarm> alarms;

  /// True for a view the app made to hold alarms; it closes by itself
  /// once they are all acknowledged.
  bool forAlarms;

  /// True when the tile shows nothing: no camera, tour or alarm.
  bool isFree(int cell) =>
      cell >= 0 &&
      cell < cells.length &&
      cells[cell] == null &&
      !tours.containsKey(cell) &&
      !panels.containsKey(cell) &&
      !alarms.containsKey(cell);

  /// True when the tile holds nothing at all: it [isFree], has no buttons
  /// or input icons on it and is not armed for alarms.
  bool isBare(int cell) =>
      isFree(cell) && !armed.contains(cell) && (items[cell]?.isEmpty ?? true);

  /// Swaps everything tiles [a] and [b] hold: camera, camera tour, web
  /// page, map or buttons, buttons and input icons, a waiting alarm, Arm
  /// for alarms and how the picture fits. Swapping again puts them back.
  void _swap(int a, int b) {
    void swapIn<V>(Map<int, V> m) {
      final x = m.remove(a), y = m.remove(b);
      if (x != null) m[b] = x;
      if (y != null) m[a] = y;
    }

    final cam = cells[a];
    cells[a] = cells[b];
    cells[b] = cam;
    swapIn(tours);
    swapIn(panels);
    swapIn(alarms);
    swapIn(items);
    swapIn(fills);
    final armedA = armed.remove(a), armedB = armed.remove(b);
    if (armedA) armed.add(b);
    if (armedB) armed.add(a);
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

  CameraView copy(String name) => CameraView(
    name: name,
    layout: layout,
    cells: cells,
    tours: tours,
    armed: armed,
    alarms: alarms,
    panels: panels,
    items: items,
    fills: fills,
    forAlarms: forAlarms,
  );

  /// Takes the layout and everything each tile holds from [other], as
  /// copies, keeping the name.
  void _takeTiles(CameraView other) {
    layout = other.layout;
    cells = List.of(other.cells);
    tours = {...other.tours};
    armed = {...other.armed};
    alarms = {...other.alarms};
    panels = {...other.panels};
    items = {for (final e in other.items.entries) e.key: List.of(e.value)};
    fills = {...other.fills};
    _fit();
  }

  Map<String, Object?> toJson() => {
    'name': name,
    // Kept so an older app opening these views still gets a grid.
    'columns': layout.uniformSide ?? 2,
    if (spotlight) 'spotlight': true,
    if (layout.uniformSide == null && !spotlight) 'layout': layout.toJson(),
    'cells': cells,
    if (tours.isNotEmpty)
      'tours': {for (final e in tours.entries) '${e.key}': e.value.toJson()},
    if (armed.isNotEmpty) 'armed': (armed.toList()..sort()),
    if (alarms.isNotEmpty)
      'alarms': {for (final e in alarms.entries) '${e.key}': e.value.toJson()},
    if (panels.isNotEmpty)
      'panels': {for (final e in panels.entries) '${e.key}': e.value.toJson()},
    if (items.values.any((l) => l.isNotEmpty))
      'items': {
        for (final e in items.entries)
          if (e.value.isNotEmpty)
            '${e.key}': [for (final i in e.value) i.toJson()],
      },
    if (fills.isNotEmpty)
      'fills': {for (final e in fills.entries) '${e.key}': e.value},
    if (forAlarms) 'for_alarms': true,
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
      armed: {
        for (final a in (j['armed'] as List? ?? const []))
          if (a is num) a.toInt(),
      },
      alarms: {
        for (final e in ((j['alarms'] as Map?) ?? const {}).entries)
          if (int.tryParse('${e.key}') != null &&
              TileAlarm.fromJson(e.value) != null)
            int.parse('${e.key}'): TileAlarm.fromJson(e.value)!,
      },
      panels: {
        for (final e in ((j['panels'] as Map?) ?? const {}).entries)
          if (int.tryParse('${e.key}') != null &&
              TilePanel.fromJson(e.value) != null)
            int.parse('${e.key}'): TilePanel.fromJson(e.value)!,
      },
      items: {
        for (final e in ((j['items'] as Map?) ?? const {}).entries)
          if (int.tryParse('${e.key}') != null && e.value is List)
            int.parse('${e.key}'): [
              for (final i in e.value as List)
                if (TileItem.fromJson(i) != null) TileItem.fromJson(i)!,
            ],
      },
      fills: {
        for (final e in ((j['fills'] as Map?) ?? const {}).entries)
          if (int.tryParse('${e.key}') != null && e.value is bool)
            int.parse('${e.key}'): e.value as bool,
      },
      forAlarms: j['for_alarms'] == true,
    );
  }

  /// Moves cameras and tours onto a new layout; [from] says, for each new
  /// tile, which old tiles it came from (the first with a camera wins).
  void relayout(TileLayout next, List<List<int>> from) {
    final oldCells = cells;
    final oldTours = tours;
    final oldArmed = armed;
    final oldAlarms = alarms;
    final oldPanels = panels;
    final oldItems = items;
    final oldFills = fills;
    final used = <int>{};
    cells = [];
    tours = {};
    armed = {};
    alarms = {};
    panels = {};
    items = {};
    fills = {};
    for (final (i, sources) in from.indexed) {
      if (sources.any(oldArmed.contains)) armed.add(i);
      final placed = [for (final s in sources) ...?oldItems[s]];
      if (placed.isNotEmpty) items[i] = placed;
      final fill = sources.map((s) => oldFills[s]).nonNulls.firstOrNull;
      if (fill != null) fills[i] = fill;
      for (final s in sources) {
        final a = oldAlarms[s];
        if (a != null) {
          alarms[i] = a;
          break;
        }
      }
      int? cam;
      for (final s in sources) {
        final panel = oldPanels[s];
        if (panel != null) {
          panels[i] = panel;
          break;
        }
        final tour = oldTours[s];
        if (tour != null) {
          tours[i] = tour;
          cam = tour.cameras.first;
          break;
        }
        final c = s < oldCells.length ? oldCells[s] : null;
        // Each old tile's camera goes to one new tile only (splitting a
        // tile doesn't copy it), but a camera shown twice stays twice.
        if (c != null && used.add(s)) {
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
    armed.removeWhere((cell) => cell < 0 || cell >= n);
    alarms.removeWhere((cell, _) => cell < 0 || cell >= n);
    panels.removeWhere((cell, _) => cell < 0 || cell >= n);
    items.removeWhere((cell, l) => cell < 0 || cell >= n || l.isEmpty);
    fills.removeWhere((cell, _) => cell < 0 || cell >= n);
    // A tile shows one thing: a panel wins over a camera or tour.
    for (final cell in panels.keys) {
      cells[cell] = null;
      tours.remove(cell);
    }
  }

  /// The tile in this view showing [alarmId], or -1.
  int cellOfAlarm(int alarmId) {
    for (final e in alarms.entries) {
      if (e.value.alarmId == alarmId) return e.key;
    }
    return -1;
  }

  /// Where an alarm on [cameraId] goes in this view, or -1: a tile
  /// already showing an alarm of that camera, else an armed tile (a free
  /// one first, then the one with the oldest alarm), else, unless
  /// [armedOnly], the free tile nearest [near].
  (int, bool) _slotFor(int cameraId, int near, {bool armedOnly = false}) {
    for (final e in alarms.entries) {
      if (e.value.cameraId == cameraId) return (e.key, armed.contains(e.key));
    }
    if (armed.isNotEmpty) {
      final order = armed.toList()..sort();
      final free = order.where((c) => !alarms.containsKey(c));
      if (free.isNotEmpty) return (free.first, true);
      order.sort((a, b) => alarms[a]!.at.compareTo(alarms[b]!.at));
      return (order.first, true);
    }
    if (armedOnly) return (-1, false);
    return (_nearestFree(near), false);
  }

  int _nearestFree(int near) {
    final tiles = layout.tiles;
    if (tiles.isEmpty) return -1;
    final from = tiles[near.clamp(0, tiles.length - 1)];
    double centre(int a, int span) => a + span / 2;
    var best = -1;
    var bestDist = double.infinity;
    for (final (i, t) in tiles.indexed) {
      if (!isFree(i)) continue;
      final dr = centre(t.row, t.rows) - centre(from.row, from.rows);
      final dc = centre(t.col, t.cols) - centre(from.col, from.cols);
      final d = dr * dr + dc * dc;
      if (d < bestDist) {
        best = i;
        bestDist = d;
      }
    }
    return best;
  }

  /// The tile with the oldest alarm, or -1.
  int _oldestAlarm() {
    var best = -1;
    DateTime? at;
    for (final e in alarms.entries) {
      if (at == null || e.value.at.isBefore(at)) {
        best = e.key;
        at = e.value.at;
      }
    }
    return best;
  }
}

/// The user's views for one server, and which one is open.
class Views extends ChangeNotifier {
  Views(
    List<CameraView> views, {
    this.onSave,
    this._selected = 0,
    LayoutList? layouts,
  }) : views = views.isEmpty ? [CameraView(name: 'View 1')] : views,
       layouts = layouts ?? LayoutList();

  /// The layouts the layout button offers, kept on this device apart
  /// from the views (see [LayoutStore]).
  LayoutList layouts;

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
  int _cell = 0;

  /// The tile that a camera picked from the list goes into: always one of
  /// the open view's tiles, whatever happened to the view since.
  int get selectedCell => _cell.clamp(0, current.cells.length - 1);
  set selectedCell(int cell) => _cell = cell;

  int get selected => _selected.clamp(0, views.length - 1);
  CameraView get current => views[selected];

  void select(int index) {
    _selected = index.clamp(0, views.length - 1);
    selectedCell = 0;
    placingItems = null;
    _enlarged = null;
    _changed();
  }

  /// Selects a tile of the open view. While a tile is enlarged, the
  /// tile selected is the one enlarged, so it shows.
  void selectCell(int cell) {
    selectedCell = cell;
    final e = _enlarged;
    if (enlarged != null && e != null && cell != e.cell) {
      if (cell >= 0 && cell < current.cells.length) {
        _enlarged = (view: e.view, layout: e.layout, cell: cell);
      }
    }
    notifyListeners();
  }

  ({CameraView view, TileLayout layout, int cell})? _enlarged;

  /// The open view's tile shown over the whole grid, or null. It is not
  /// saved, and it clears when another view opens or the layout changes.
  int? get enlarged {
    final e = _enlarged;
    if (e == null ||
        !identical(e.view, current) ||
        !identical(e.layout, current.layout) ||
        e.cell >= current.cells.length) {
      return null;
    }
    return e.cell;
  }

  /// Shows tile [cell] of the open view over the whole grid, and selects
  /// it; null puts the tile back in its place. Not saved.
  void enlarge(int? cell) {
    if (cell != null && (cell < 0 || cell >= current.cells.length)) return;
    if (cell == enlarged) return;
    _enlarged = cell == null
        ? null
        : (view: current, layout: current.layout, cell: cell);
    if (cell != null) selectedCell = cell;
    notifyListeners();
  }

  /// Enlarges tile [cell], or puts it back when it is the one enlarged.
  void toggleEnlarged(int cell) => enlarge(enlarged == cell ? null : cell);

  /// Swaps everything tiles [from] and [to] of the open view hold: its
  /// camera or camera tour, web page, map or buttons, the buttons and
  /// input icons on it, an alarm waiting on it, and Arm for alarms. With
  /// an empty tile, it moves there. The tile moved stays selected, an
  /// enlarged tile goes back in its place, and the view is saved as after
  /// any other change. Returns the swap, for [undoSwap]; null when there
  /// was nothing to move.
  TileSwap? swap(int from, int to) {
    final view = current;
    final n = view.cells.length;
    if (from == to || from < 0 || to < 0 || from >= n || to >= n) return null;
    if (view.isBare(from) && view.isBare(to)) return null;
    view._swap(from, to);
    selectedCell = to;
    _swapped(from, to);
    return TileSwap._(view, view.layout, from, to);
  }

  /// Puts back what [swap] did, while its view still has the same layout.
  /// Returns false, changing nothing, when it can't.
  bool undoSwap(TileSwap s) {
    if (!views.any((v) => identical(v, s.view)) ||
        !identical(s.view.layout, s.layout)) {
      return false;
    }
    s.view._swap(s.from, s.to);
    if (identical(s.view, current)) {
      selectedCell = s.from;
      _swapped(s.from, s.to);
    } else {
      _changed();
    }
    return true;
  }

  void _swapped(int a, int b) {
    // The buttons and icons being placed went with their tile.
    final placing = placingItems;
    if (placing == a) placingItems = b;
    if (placing == b) placingItems = a;
    _enlarged = null;
    _changed();
  }

  LayoutChange? setColumns(int columns, {bool spotlight = false}) {
    if (!viewSizes.contains(columns)) return null;
    return setLayout(
      columns == 2 && spotlight
          ? TileLayout.spotlight
          : TileLayout.grid(columns),
    );
  }

  /// Switches the open view, or [view] wherever it is now, to another
  /// layout, as the site's old system does: the new layout's tiles take
  /// what the view showed in tile order, skipping tiles that held nothing,
  /// so no camera is lost to an empty tile before it. Each tile takes all
  /// it held: camera or tour, page, map or buttons, its buttons and input
  /// icons, a waiting alarm, Arm for alarms and how its picture fits. What
  /// doesn't fit is taken off the view; the change says how many, for
  /// [undoLayout]. A [view] that has been closed meanwhile, or a layout
  /// it already has, is left alone and gives null.
  LayoutChange? setLayout(TileLayout layout, {CameraView? view}) {
    final target = view ?? current;
    if (!views.any((v) => identical(v, target)) || layout == target.layout) {
      return null;
    }
    final before = target.copy(target.name);
    final held = [
      for (var i = 0; i < target.cells.length; i++)
        if (!target.isBare(i)) i,
    ];
    final n = layout.tiles.length;
    target.relayout(layout, [
      for (var i = 0; i < n; i++) i < held.length ? [held[i]] : <int>[],
    ]);
    if (identical(target, current)) {
      _pointAtEmpty();
      _enlarged = null;
    }
    _changed();
    final dropped = held.skip(n).toList();
    return LayoutChange._(target, target.layout, before, dropped: dropped);
  }

  /// Puts back the layout and tiles [change] replaced, while its view
  /// still has the layout it gave. Alarms that came up on the view since
  /// stay where they are when the old layout has that tile free, and
  /// alarms acknowledged since stay off. Returns false, changing nothing,
  /// when it can't.
  bool undoLayout(LayoutChange change) {
    final view = change.view;
    if (!views.any((v) => identical(v, view)) ||
        !identical(view.layout, change.layout)) {
      return false;
    }
    final now = view.alarms;
    final droppedAlarms = {
      for (final c in change.dropped) ?change.before.alarms[c]?.alarmId,
    };
    final back = change.before.copy(view.name);
    back.alarms.removeWhere(
      (_, a) =>
          !droppedAlarms.contains(a.alarmId) &&
          !now.values.any((x) => x.alarmId == a.alarmId),
    );
    for (final e in now.entries) {
      if (back.alarms.values.any((a) => a.alarmId == e.value.alarmId)) {
        continue;
      }
      if (e.key < back.cells.length && back.isFree(e.key)) {
        back.alarms[e.key] = e.value;
      }
    }
    view._takeTiles(back);
    if (identical(view, current)) {
      _pointAtEmpty();
      _enlarged = null;
    }
    _changed();
    return true;
  }

  /// Replaces the open view's layout, cameras and tours together, as the
  /// view editor does; [name] renames it when given.
  void replaceCurrent(CameraView edited) => replaceView(current, edited);

  /// Replaces [target]'s layout, cameras and tours with [edited], as the
  /// view editor does, wherever it is now. The editor works on a copy, so alarms
  /// that came up on [target] meanwhile are kept, and alarms acknowledged
  /// meanwhile stay off. If [target] was closed meanwhile (an alarm view
  /// whose alarms were all acknowledged), the edit is kept as a new view.
  void replaceView(CameraView target, CameraView edited) {
    final i = views.indexWhere((v) => identical(v, target));
    final name = edited.name.trim().isEmpty ? target.name : edited.name.trim();
    if (i < 0) {
      addView(edited.copy(name)..forAlarms = false);
      return;
    }
    final now = target.alarms;
    final kept = <int, TileAlarm>{
      for (final e in edited.alarms.entries)
        if (now.values.any((a) => a.alarmId == e.value.alarmId)) e.key: e.value,
    };
    final n = edited.layout.tiles.length;
    for (final e in now.entries) {
      final a = e.value;
      if (kept.values.any((k) => k.alarmId == a.alarmId)) continue;
      if (e.key < n && !kept.containsKey(e.key)) kept[e.key] = a;
    }
    target
      ..name = name
      ..layout = edited.layout
      ..cells = List.of(edited.cells)
      ..tours = {...edited.tours}
      ..armed = {...edited.armed}
      ..alarms = kept
      ..panels = {...edited.panels}
      ..items = {for (final e in edited.items.entries) e.key: List.of(e.value)}
      ..fills = {...edited.fills};
    target._fit();
    if (i == selected) {
      _pointAtEmpty();
      _enlarged = null;
    }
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

  /// Puts a camera in a tile. A camera may be in several tiles of a view,
  /// such as a wide shot beside a zoomed-in one.
  ///
  /// While a tile is enlarged, a camera put in it stays in sight: the
  /// tile stays enlarged and selected, so the next camera picked replaces
  /// it. A camera put in a tile under it puts the enlarged tile back, so
  /// the change shows.
  void place(int cell, int cameraId) {
    final cells = current.cells;
    if (cell < 0 || cell >= cells.length) return;
    cells[cell] = cameraId;
    current.tours.remove(cell);
    current.panels.remove(cell);
    if (enlarged == cell) {
      selectedCell = cell;
    } else {
      _enlarged = null;
      // Move on to the next empty tile, so picking cameras fills the grid.
      final next = cells.indexOf(null);
      selectedCell = next >= 0 ? next : cell;
    }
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
    _enlarged = null;
    _changed();
  }

  /// Takes the camera, camera tour, page, map or buttons off tile [cell]
  /// of the open view, leaving the tile empty and the layout as it is.
  /// Returns what it took, for [undoClear]; null when the tile showed
  /// none of them.
  TileClear? clear(int cell) {
    final view = current;
    if (cell < 0 || cell >= view.cells.length) return null;
    final took = TileClear._(
      view,
      view.layout,
      cell,
      view.cells[cell],
      view.tours[cell],
      view.panels[cell],
    );
    view.cells[cell] = null;
    view.tours.remove(cell);
    view.panels.remove(cell);
    selectedCell = cell;
    // The whole grid shows again, with the emptied tile selected.
    _enlarged = null;
    _changed();
    return took.camera == null && took.tour == null && took.panel == null
        ? null
        : took;
  }

  /// Puts back what [clear] took, while the tile is still empty and its
  /// view has the same layout. Returns false, changing nothing, when it
  /// can't.
  bool undoClear(TileClear c) {
    final view = c.view;
    if (!views.any((v) => identical(v, view)) ||
        !identical(view.layout, c.layout) ||
        c.cell >= view.cells.length ||
        view.cells[c.cell] != null ||
        view.tours.containsKey(c.cell) ||
        view.panels.containsKey(c.cell)) {
      return false;
    }
    view.cells[c.cell] = c.camera;
    if (c.tour != null) view.tours[c.cell] = c.tour!;
    if (c.panel != null) view.panels[c.cell] = c.panel!;
    if (identical(view, current)) selectedCell = c.cell;
    _changed();
    return true;
  }

  /// Fills tile [cell] of the open view with its camera's picture (true),
  /// cutting off the edges, or shows the whole picture (false); null
  /// goes back to the device's setting.
  void setFill(int cell, bool? fill) {
    if (cell < 0 || cell >= current.cells.length) return;
    if (current.fills[cell] == fill) return;
    if (fill == null) {
      current.fills.remove(cell);
    } else {
      current.fills[cell] = fill;
    }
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
      current.panels.remove(cell);
    }
    _changed();
  }

  /// Shows a web page, map or buttons in a tile of the open view, in place
  /// of its camera; null takes the panel off.
  void setPanel(int cell, TilePanel? panel) {
    if (cell < 0 || cell >= current.cells.length) return;
    if (panel == null) {
      if (current.panels.remove(cell) == null) return;
    } else {
      current.panels[cell] = panel;
      current.cells[cell] = null;
      current.tours.remove(cell);
    }
    _changed();
  }

  /// The tile whose buttons and icons are being placed, or null. Not
  /// saved.
  int? placingItems;

  /// Starts or stops placing buttons and icons on a tile.
  void placeItems(int? cell) {
    placingItems = cell;
    notifyListeners();
  }

  /// Puts an action button or input icon on a tile of the open view.
  void addItem(int cell, TileItem item) {
    if (cell < 0 || cell >= current.cells.length) return;
    (current.items[cell] ??= []).add(item);
    _changed();
  }

  /// Moves or changes the [i]th item on a tile; null removes it.
  void setItem(int cell, int i, TileItem? item, {bool save = true}) {
    final list = current.items[cell];
    if (list == null || i < 0 || i >= list.length) return;
    if (item == null) {
      list.removeAt(i);
      if (list.isEmpty) current.items.remove(cell);
    } else {
      list[i] = item;
    }
    if (save) {
      _changed();
    } else {
      notifyListeners();
    }
  }

  /// Saves after items were moved without saving.
  void saveItems() => _changed();

  /// Arms a tile of the open view for alarms, or disarms it.
  void arm(int cell, bool on) {
    if (cell < 0 || cell >= current.cells.length) return;
    if (on ? !current.armed.add(cell) : !current.armed.remove(cell)) return;
    _changed();
  }

  /// The view the user had open before the app opened an alarm view.
  int? _beforeAlarms;

  /// Brings an alarm up on a tile, as an alarm-monitoring operator
  /// expects: a tile already showing an alarm of the same camera, else
  /// a tile armed for alarms in the open view (replacing the alarm it
  /// shows when all are busy), else the free tile nearest the selected
  /// one, else a free tile in a view made for alarms, which opens. Null
  /// if the alarm is already on a tile.
  AlarmPlace? routeAlarm({
    required int alarmId,
    required int cameraId,
    DateTime? at,
  }) {
    for (final v in views) {
      if (v.cellOfAlarm(alarmId) >= 0) return null;
    }
    final alarm = TileAlarm(
      alarmId: alarmId,
      cameraId: cameraId,
      at: at ?? DateTime.now(),
    );
    final open = selected;
    var (cell, armed) = current._slotFor(cameraId, selectedCell);
    if (cell >= 0) {
      current.alarms[cell] = alarm;
      // An enlarged tile would hide it: the view goes back to every tile.
      if (enlarged != null && enlarged != cell) _enlarged = null;
      _changed();
      return AlarmPlace(open, cell, armed: armed);
    }
    // No room here: use, or make, a view for alarms.
    var target = -1;
    for (final (i, v) in views.indexed) {
      if (!v.forAlarms) continue;
      final (c, _) = v._slotFor(cameraId, 0);
      if (c >= 0) {
        target = i;
        cell = c;
        break;
      }
    }
    if (target < 0) {
      final made = views.where((v) => v.forAlarms).length;
      if (made >= maxAlarmViews) {
        target = views.lastIndexWhere((v) => v.forAlarms);
        cell = views[target]._oldestAlarm();
      } else {
        var name = alarmViewName;
        var n = 2;
        while (views.any((v) => v.name == name)) {
          name = '$alarmViewName ${n++}';
        }
        views.add(CameraView(name: name, columns: 2, forAlarms: true));
        target = views.length - 1;
        cell = 0;
      }
    }
    views[target].alarms[cell] = alarm;
    // A tile left enlarged would come back over the selection when the
    // alarm view closes, or would hide the alarm's tile in this one.
    if (target != open || enlarged != cell) _enlarged = null;
    if (target != open) {
      if (!current.forAlarms) _beforeAlarms = open;
      _selected = target;
      selectedCell = cell;
    }
    _changed();
    return AlarmPlace(target, cell);
  }

  /// Takes alarms off tiles once [waiting] says they no longer wait for
  /// acknowledgement, and closes alarm views left with none, going back
  /// to the view the user had open.
  void keepAlarms(bool Function(TileAlarm a) waiting) {
    var changed = false;
    for (final v in views) {
      final before = v.alarms.length;
      v.alarms.removeWhere((_, a) => !waiting(a));
      changed |= v.alarms.length != before;
    }
    if (!changed) return;
    final openName = current.name;
    final closing = [
      for (final (i, v) in views.indexed)
        if (v.forAlarms && v.alarms.isEmpty) i,
    ];
    if (closing.length == views.length) closing.removeLast();
    final wasOnClosing = closing.contains(selected);
    for (final i in closing.reversed) {
      views.removeAt(i);
    }
    if (closing.isNotEmpty) {
      if (wasOnClosing) {
        final back = _beforeAlarms;
        _selected = back != null && back < views.length ? back : 0;
        selectedCell = 0;
        _beforeAlarms = null;
        _enlarged = null;
      } else {
        _selected = views.indexWhere((v) => v.name == openName);
        if (_selected < 0) _selected = 0;
      }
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

  /// Deletes a view and returns it, for [restore]; the last view stays.
  /// The open view stays open, or, when it is the one deleted, the next
  /// one opens.
  CameraView? remove(int index) {
    if (views.length <= 1 || index < 0 || index >= views.length) return null;
    final open = selected;
    final gone = views.removeAt(index);
    if (open > index) {
      _selected = open - 1;
    } else {
      _selected = open.clamp(0, views.length - 1);
    }
    if (open == index) {
      selectedCell = 0;
      placingItems = null;
      _enlarged = null;
    }
    final back = _beforeAlarms;
    if (back != null) {
      _beforeAlarms = back == index ? null : (back > index ? back - 1 : back);
    }
    _changed();
    return gone;
  }

  /// Puts back a view [remove] deleted, where it was, and opens it.
  void restore(int index, CameraView view) {
    final at = index.clamp(0, views.length);
    final back = _beforeAlarms;
    if (back != null && back >= at) _beforeAlarms = back + 1;
    views.insert(at, view);
    select(at);
  }

  /// Takes out cameras that no longer exist. Cameras for which [unsure]
  /// is true stay: their server did not answer, so they come back when it
  /// does.
  void prune(Set<int> cameraIds, {bool Function(int id)? unsure}) {
    bool known(int id) => cameraIds.contains(id) || (unsure?.call(id) ?? false);
    var changed = false;
    for (final v in views) {
      for (var i = 0; i < v.cells.length; i++) {
        final id = v.cells[i];
        if (id != null && !known(id)) {
          v.cells[i] = null;
          changed = true;
        }
      }
      for (final e in v.tours.entries.toList()) {
        final kept = e.value.cameras.where(known).toList();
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

/// What [Views.setLayout] did, for [Views.undoLayout].
class LayoutChange {
  LayoutChange._(this.view, this.layout, this.before, {required this.dropped});

  /// The view and the layout it was given.
  final CameraView view;
  final TileLayout layout;

  /// A copy of the view as it was.
  final CameraView before;

  /// The tiles, in the old layout, whose contents didn't fit.
  final List<int> dropped;

  /// How many of [dropped] showed a camera: its own, a tour's or a
  /// waiting alarm's.
  int get droppedCameras => dropped
      .where(
        (c) =>
            before.alarms.containsKey(c) ||
            !before.panels.containsKey(c) &&
                (before.cells[c] != null || before.tours.containsKey(c)),
      )
      .length;
}

/// What [Views.clear] took off a tile, for [Views.undoClear].
@immutable
class TileClear {
  const TileClear._(
    this.view,
    this.layout,
    this.cell,
    this.camera,
    this.tour,
    this.panel,
  );

  /// The view and its layout when the tile was emptied.
  final CameraView view;
  final TileLayout layout;
  final int cell;

  /// What the tile showed.
  final int? camera;
  final CameraTour? tour;
  final TilePanel? panel;
}

/// What [Views.swap] did, for [Views.undoSwap].
@immutable
class TileSwap {
  const TileSwap._(this.view, this.layout, this.from, this.to);

  /// The view and its layout when the tiles were swapped.
  final CameraView view;
  final TileLayout layout;

  /// The tile moved, and the tile it went to.
  final int from, to;
}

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

/// The layouts the layout button offers, in the user's order. They start
/// as [TileLayout.presets] and the user changes them in Edit layouts. The
/// same layout may be in the list twice, and there is always at least one.
class LayoutList extends ChangeNotifier {
  LayoutList([List<TileLayout>? layouts, this.onSave])
    : _layouts = fit(layouts);

  /// The most layouts the list keeps.
  static const max = 40;

  /// The layouts the app comes with.
  static List<TileLayout> get defaults =>
      List.unmodifiable([for (final (_, l) in TileLayout.presets) l]);

  /// [layouts] as the list keeps them: the first [max], or the defaults
  /// for none at all.
  static List<TileLayout> fit(List<TileLayout>? layouts) =>
      layouts == null || layouts.isEmpty
      ? defaults
      : List.unmodifiable(layouts.take(max));

  /// Called with [encode] after each change; null keeps changes in memory.
  final ViewSaver? onSave;

  List<TileLayout> _layouts;

  /// The layouts, in order; it can't be changed in place.
  List<TileLayout> get layouts => _layouts;

  /// True while the list is the one the app comes with.
  bool get isDefault => listEquals(_layouts, defaults);

  /// Replaces every layout, keeping at least one and at most [max].
  void replaceAll(List<TileLayout> layouts) {
    final next = fit(layouts);
    if (listEquals(next, _layouts)) return;
    _layouts = next;
    onSave?.call(encode());
    notifyListeners();
  }

  /// Puts back the layouts the app comes with.
  void restoreDefaults() => replaceAll(defaults);

  String encode() => jsonEncode({
    'layouts': [for (final l in _layouts) l.toJson()],
  });

  /// The list saved by [encode]. Layouts that can't be read are left out,
  /// and with none left, or nothing saved, the list is the defaults.
  static LayoutList decode(String? text, {ViewSaver? onSave}) {
    List<TileLayout>? read;
    try {
      final j = text == null ? null : jsonDecode(text);
      final list = j is Map ? j['layouts'] : null;
      if (list is List) {
        read = [for (final l in list) ?TileLayout.fromJson(l)];
      }
    } catch (_) {
      // Not JSON, or not in the shape saved: use the defaults.
      read = null;
    }
    return LayoutList(read, onSave);
  }
}

/// Keeps the layout button's layouts on this device, beside the views,
/// for every server.
class LayoutStore {
  const LayoutStore();

  static const key = 'live.layouts';

  Future<String?> load() async =>
      (await SharedPreferences.getInstance()).getString(key);

  Future<void> save(String encoded) async =>
      (await SharedPreferences.getInstance()).setString(key, encoded);

  /// The saved layouts, or the defaults when there are none or they can't
  /// be read. Changes are saved, unless [readOnly].
  Future<LayoutList> open({bool readOnly = false}) async {
    String? text;
    try {
      text = await load();
    } catch (_) {
      // Anything stored under the key that isn't text: use the defaults.
      text = null;
    }
    return LayoutList.decode(text, onSave: readOnly ? null : save);
  }
}
