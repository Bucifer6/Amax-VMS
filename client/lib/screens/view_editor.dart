import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../state/views.dart';
import '../ui/panel_tile.dart';
import '../ui/theme.dart';

/// What the view editor hands back: the edited view, and whether to keep
/// it as a new view instead of changing the open one.
typedef ViewEdit = ({CameraView view, bool asNew});

/// Opens the view editor for [view]; null when cancelled.
Future<ViewEdit?> editView(
  BuildContext context, {
  required CameraView view,
  required List<Camera> cameras,
}) => showDialog<ViewEdit>(
  context: context,
  builder: (_) => ViewEditor(view: view, cameras: cameras),
);

/// Lays out a view's tiles any way the user wants: a grid of up to 8 by 8
/// squares where neighbouring squares merge into bigger tiles, a camera
/// for each tile, and a name.
class ViewEditor extends StatefulWidget {
  const ViewEditor({super.key, required this.view, required this.cameras});

  final CameraView view;
  final List<Camera> cameras;

  @override
  State<ViewEditor> createState() => _ViewEditorState();
}

class _ViewEditorState extends State<ViewEditor> {
  late final CameraView _draft = widget.view.copy(widget.view.name);
  late final _name = TextEditingController(text: widget.view.name);

  /// The grid squares picked for merging, as a rectangle; or one tile.
  TileRect? _area;
  ({int row, int col})? _dragFrom;

  @override
  void dispose() {
    _name.dispose();
    super.dispose();
  }

  TileLayout get _layout => _draft.layout;

  /// Tiles inside the picked area.
  List<int> get _picked {
    final a = _area;
    if (a == null) return const [];
    return [
      for (final (i, t) in _layout.tiles.indexed)
        if (t.overlaps(a)) i,
    ];
  }

  void _apply((TileLayout, List<List<int>>) change) {
    setState(() {
      _draft.relayout(change.$1, change.$2);
      _area = null;
    });
  }

  void _preset(TileLayout layout) {
    setState(() {
      _draft.relayout(layout, [
        for (var i = 0; i < layout.tiles.length; i++) [i],
      ]);
      _area = null;
    });
  }

  void _merge() {
    final a = _area;
    if (a == null) return;
    _apply(_layout.merge(a));
  }

  void _split() {
    final picked = _picked;
    if (picked.length != 1) return;
    _apply(_layout.split(picked.single));
  }

  ({int row, int col}) _square(Offset at, Size size) => (
    row: (at.dy / size.height * _layout.rows).floor().clamp(
      0,
      _layout.rows - 1,
    ),
    col: (at.dx / size.width * _layout.cols).floor().clamp(0, _layout.cols - 1),
  );

  void _pickBetween(({int row, int col}) a, ({int row, int col}) b) {
    final ta = _layout.tiles[_layout.tileAt(a.row, a.col)];
    final tb = _layout.tiles[_layout.tileAt(b.row, b.col)];
    setState(() => _area = ta.union(tb));
  }

  void _setCamera(int tile, int? camera) {
    setState(() {
      // A camera may be in several tiles. It takes the place of a web
      // page, map or buttons the tile showed.
      _draft.cells[tile] = camera;
      _draft.tours.remove(tile);
      _draft.panels.remove(tile);
    });
  }

  void _done({required bool asNew}) {
    _draft.name = _name.text.trim().isEmpty
        ? widget.view.name
        : _name.text.trim();
    Navigator.pop(context, (view: _draft, asNew: asNew));
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final picked = _picked;
    final canMerge = picked.length > 1;
    final canSplit =
        picked.length == 1 &&
        (_layout.tiles[picked.single].rows > 1 ||
            _layout.tiles[picked.single].cols > 1);
    final size = MediaQuery.sizeOf(context);
    return Dialog(
      insetPadding: const EdgeInsets.all(24),
      child: ConstrainedBox(
        constraints: BoxConstraints(
          maxWidth: 1100,
          maxHeight: size.height - 48,
        ),
        child: Padding(
          padding: const EdgeInsets.all(20),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                children: [
                  Icon(
                    Icons.dashboard_customize,
                    color: theme.colorScheme.primary,
                  ),
                  const SizedBox(width: 10),
                  Text('View editor', style: theme.textTheme.titleLarge),
                  const SizedBox(width: 24),
                  SizedBox(
                    width: 260,
                    child: TextField(
                      controller: _name,
                      decoration: const InputDecoration(
                        labelText: 'View name',
                        isDense: true,
                      ),
                    ),
                  ),
                  const Spacer(),
                  _Stepper(
                    label: 'Rows',
                    value: _layout.rows,
                    onChanged: (v) => _apply(_layout.resize(v, _layout.cols)),
                  ),
                  const SizedBox(width: 12),
                  _Stepper(
                    label: 'Columns',
                    value: _layout.cols,
                    onChanged: (v) => _apply(_layout.resize(_layout.rows, v)),
                  ),
                ],
              ),
              const SizedBox(height: 12),
              SizedBox(
                height: 64,
                child: ListView(
                  scrollDirection: Axis.horizontal,
                  children: [
                    for (final (name, layout) in TileLayout.presets)
                      Padding(
                        padding: const EdgeInsets.only(right: 8),
                        child: _PresetButton(
                          name: name,
                          layout: layout,
                          selected: layout == _layout,
                          onTap: () => _preset(layout),
                        ),
                      ),
                  ],
                ),
              ),
              const SizedBox(height: 8),
              Row(
                children: [
                  Expanded(
                    child: Text(
                      'Drag across squares, or tap one tile and then '
                      'another, to pick them. Merge makes them one big '
                      'tile; Split breaks a big tile up again.',
                      style: theme.textTheme.bodySmall,
                    ),
                  ),
                  OutlinedButton.icon(
                    onPressed: canMerge ? _merge : null,
                    icon: const Icon(Icons.call_merge),
                    label: const Text('Merge'),
                  ),
                  const SizedBox(width: 8),
                  OutlinedButton.icon(
                    onPressed: canSplit ? _split : null,
                    icon: const Icon(Icons.call_split),
                    label: const Text('Split'),
                  ),
                  const SizedBox(width: 8),
                  TextButton(
                    onPressed: _area == null
                        ? null
                        : () => setState(() => _area = null),
                    child: const Text('Clear pick'),
                  ),
                ],
              ),
              const SizedBox(height: 8),
              Expanded(
                child: ColoredBox(
                  color: VideoColors.backdrop,
                  child: Padding(
                    padding: const EdgeInsets.all(4),
                    child: LayoutBuilder(
                      builder: (context, box) {
                        final area = Size(box.maxWidth, box.maxHeight);
                        return GestureDetector(
                          behavior: HitTestBehavior.opaque,
                          onPanStart: (d) {
                            _dragFrom = _square(d.localPosition, area);
                            _pickBetween(_dragFrom!, _dragFrom!);
                          },
                          onPanUpdate: (d) {
                            final from = _dragFrom;
                            if (from != null) {
                              _pickBetween(
                                from,
                                _square(d.localPosition, area),
                              );
                            }
                          },
                          onPanEnd: (_) => _dragFrom = null,
                          onTapUp: (d) {
                            final sq = _square(d.localPosition, area);
                            final a = _area;
                            final tile =
                                _layout.tiles[_layout.tileAt(sq.row, sq.col)];
                            setState(() {
                              if (a == null) {
                                _area = tile;
                              } else if (a == tile) {
                                _area = null;
                              } else {
                                _area = a.union(tile);
                              }
                            });
                          },
                          child: Stack(
                            children: [
                              for (final (i, t) in _layout.tiles.indexed)
                                Positioned(
                                  left: t.col * area.width / _layout.cols,
                                  top: t.row * area.height / _layout.rows,
                                  width: t.cols * area.width / _layout.cols,
                                  height: t.rows * area.height / _layout.rows,
                                  child: Padding(
                                    padding: const EdgeInsets.all(2),
                                    child: _EditorTile(
                                      index: i,
                                      picked: picked.contains(i),
                                      camera: _draft.cells[i],
                                      panel: _draft.panels[i],
                                      touring: _draft.tours.containsKey(i),
                                      cameras: widget.cameras,
                                      onCamera: (id) => _setCamera(i, id),
                                    ),
                                  ),
                                ),
                            ],
                          ),
                        );
                      },
                    ),
                  ),
                ),
              ),
              const SizedBox(height: 16),
              Row(
                children: [
                  Text(
                    '${_layout.tiles.length} tiles  ·  '
                    '${_draft.cells.whereType<int>().length} cameras',
                    style: theme.textTheme.labelLarge,
                  ),
                  const Spacer(),
                  TextButton(
                    onPressed: () => Navigator.pop(context),
                    child: const Text('Cancel'),
                  ),
                  const SizedBox(width: 8),
                  OutlinedButton(
                    onPressed: () => _done(asNew: true),
                    child: const Text('Save as new view'),
                  ),
                  const SizedBox(width: 8),
                  FilledButton(
                    onPressed: () => _done(asNew: false),
                    child: const Text('Save view'),
                  ),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _EditorTile extends StatelessWidget {
  const _EditorTile({
    required this.index,
    required this.picked,
    required this.camera,
    required this.touring,
    required this.cameras,
    required this.onCamera,
    this.panel,
  });

  final int index;
  final bool picked;
  final int? camera;

  /// The web page, map or buttons the tile shows instead of a camera.
  final TilePanel? panel;
  final bool touring;
  final List<Camera> cameras;
  final ValueChanged<int?> onCamera;

  @override
  Widget build(BuildContext context) {
    final shows = panel;
    final name = shows != null
        ? panelTitle(shows)
        : camera == null
        ? null
        : cameras.where((c) => c.id == camera).map((c) => c.name).firstOrNull ??
              'Camera $camera';
    final filled = name != null;
    final selectedColor = StateColors.read(context).selected;
    return DecoratedBox(
      decoration: BoxDecoration(
        color: picked
            ? selectedColor.withValues(alpha: 0.22)
            : VideoColors.emptyTile,
        border: Border.all(
          color: picked ? selectedColor : Colors.white24,
          width: picked ? 2 : 1,
        ),
        borderRadius: BorderRadius.circular(4),
      ),
      child: Stack(
        children: [
          Positioned(
            left: 8,
            top: 6,
            child: Text(
              '${index + 1}',
              style: const TextStyle(color: Colors.white54, fontSize: 12),
            ),
          ),
          Center(
            child: Padding(
              padding: const EdgeInsets.all(6),
              child: PopupMenuButton<int>(
                tooltip: 'Camera for tile ${index + 1}',
                onSelected: (id) => onCamera(id < 0 ? null : id),
                itemBuilder: (_) => [
                  const PopupMenuItem(value: -1, child: Text('Empty')),
                  for (final c in cameras)
                    CheckedPopupMenuItem(
                      value: c.id,
                      checked: c.id == camera,
                      child: Text(c.name.isEmpty ? 'Camera ${c.id}' : c.name),
                    ),
                ],
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Icon(
                      shows != null
                          ? shows.kind.icon
                          : touring
                          ? Icons.autorenew
                          : camera == null
                          ? Icons.add_circle_outline
                          : Icons.videocam,
                      size: 16,
                      color: filled ? selectedColor : Colors.white54,
                    ),
                    const SizedBox(width: 6),
                    Flexible(
                      child: Text(
                        name ?? 'Pick camera',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                          color: filled ? Colors.white : Colors.white54,
                        ),
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }
}

class _Stepper extends StatelessWidget {
  const _Stepper({
    required this.label,
    required this.value,
    required this.onChanged,
  });

  final String label;
  final int value;
  final ValueChanged<int> onChanged;

  @override
  Widget build(BuildContext context) => Row(
    mainAxisSize: MainAxisSize.min,
    children: [
      Text(label),
      IconButton(
        tooltip: 'Fewer ${label.toLowerCase()}',
        onPressed: value > 1 ? () => onChanged(value - 1) : null,
        icon: const Icon(Icons.remove),
      ),
      SizedBox(width: 20, child: Text('$value', textAlign: TextAlign.center)),
      IconButton(
        tooltip: 'More ${label.toLowerCase()}',
        onPressed: value < TileLayout.maxSide
            ? () => onChanged(value + 1)
            : null,
        icon: const Icon(Icons.add),
      ),
    ],
  );
}

class _PresetButton extends StatelessWidget {
  const _PresetButton({
    required this.name,
    required this.layout,
    required this.selected,
    required this.onTap,
  });

  final String name;
  final TileLayout layout;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Tooltip(
      message: '$name · ${layout.tiles.length} tiles',
      child: InkWell(
        onTap: onTap,
        borderRadius: BorderRadius.circular(6),
        child: Container(
          width: 72,
          padding: const EdgeInsets.all(6),
          decoration: BoxDecoration(
            border: Border.all(
              color: selected
                  ? StateColors.read(context).selected
                  : scheme.outlineVariant,
              width: selected ? 2 : 1,
            ),
            borderRadius: BorderRadius.circular(6),
          ),
          child: Column(
            children: [
              Expanded(child: LayoutIcon(layout: layout)),
              const SizedBox(height: 2),
              Text(name, style: const TextStyle(fontSize: 11)),
            ],
          ),
        ),
      ),
    );
  }
}

/// A small drawing of a layout's tiles, for pickers.
class LayoutIcon extends StatelessWidget {
  const LayoutIcon({super.key, required this.layout, this.color});

  final TileLayout layout;
  final Color? color;

  @override
  Widget build(BuildContext context) => AspectRatio(
    aspectRatio: 16 / 10,
    child: CustomPaint(
      painter: _LayoutPainter(
        layout,
        color ?? Theme.of(context).colorScheme.onSurfaceVariant,
      ),
    ),
  );
}

class _LayoutPainter extends CustomPainter {
  _LayoutPainter(this.layout, this.color);

  final TileLayout layout;
  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    final w = size.width / layout.cols;
    final h = size.height / layout.rows;
    final paint = Paint()
      ..color = color
      ..style = PaintingStyle.stroke
      ..strokeWidth = 1.2;
    for (final t in layout.tiles) {
      canvas.drawRRect(
        RRect.fromRectAndRadius(
          Rect.fromLTWH(
            t.col * w + 1,
            t.row * h + 1,
            t.cols * w - 2,
            t.rows * h - 2,
          ),
          const Radius.circular(1.5),
        ),
        paint,
      );
    }
  }

  @override
  bool shouldRepaint(_LayoutPainter old) =>
      old.layout != layout || old.color != color;
}
