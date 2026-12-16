import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../state/views.dart';
import '../ui/layout_canvas.dart';
import '../ui/panel_tile.dart';
import '../ui/theme.dart';

/// What the view editor hands back: the edited view, and whether to keep
/// it as a new view instead of changing the open one.
typedef ViewEdit = ({CameraView view, bool asNew});

/// Opens the view editor for [view]; null when cancelled. [layouts] are
/// the ready-made layouts it offers: those of the layout button.
Future<ViewEdit?> editView(
  BuildContext context, {
  required CameraView view,
  required List<Camera> cameras,
  List<TileLayout>? layouts,
}) => showDialog<ViewEdit>(
  context: context,
  builder: (_) => ViewEditor(
    view: view,
    cameras: cameras,
    layouts: layouts ?? LayoutList.defaults,
  ),
);

/// Lays out a view's tiles any way the user wants: a grid of up to 8 by 8
/// squares where tiles are joined and split on a [LayoutCanvas], a camera
/// for each tile, and a name.
class ViewEditor extends StatefulWidget {
  const ViewEditor({
    super.key,
    required this.view,
    required this.cameras,
    this.layouts = const [],
  });

  final CameraView view;
  final List<Camera> cameras;

  /// Ready-made layouts to start from.
  final List<TileLayout> layouts;

  @override
  State<ViewEditor> createState() => _ViewEditorState();
}

class _ViewEditorState extends State<ViewEditor> {
  late final CameraView _draft = widget.view.copy(widget.view.name);
  late final _name = TextEditingController(text: widget.view.name);

  @override
  void dispose() {
    _name.dispose();
    super.dispose();
  }

  TileLayout get _layout => _draft.layout;

  void _apply(TileLayout layout, List<List<int>> from) =>
      setState(() => _draft.relayout(layout, from));

  void _preset(TileLayout layout) => _apply(layout, [
    for (var i = 0; i < layout.tiles.length; i++) [i],
  ]);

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
              Expanded(
                child: LayoutBuilder(
                  // The name, grid, ready-made layouts and drawing fill
                  // the dialog, or scroll when it is shorter than they
                  // need, as in a small window or with large text, so the
                  // drawing never squeezes; the buttons stay in view below.
                  builder: (context, box) => SingleChildScrollView(
                    child: ConstrainedBox(
                      constraints: BoxConstraints(minHeight: box.maxHeight),
                      child: IntrinsicHeight(child: _body(context)),
                    ),
                  ),
                ),
              ),
              const SizedBox(height: 16),
              Wrap(
                alignment: WrapAlignment.end,
                crossAxisAlignment: WrapCrossAlignment.center,
                spacing: 8,
                runSpacing: 8,
                children: [
                  Text(
                    '${_layout.tiles.length} tiles  ·  '
                    '${_draft.cells.whereType<int>().length} cameras',
                    style: theme.textTheme.labelLarge,
                  ),
                  const SizedBox(width: 16),
                  TextButton(
                    onPressed: () => Navigator.pop(context),
                    child: const Text('Cancel'),
                  ),
                  OutlinedButton(
                    onPressed: () => _done(asNew: true),
                    child: const Text('Save as new view'),
                  ),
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

  /// The name, grid, ready-made layouts and drawing. The drawing takes
  /// the height left, and wants [LayoutCanvas.minDrawingHeight] at least.
  Widget _body(BuildContext context) {
    final theme = Theme.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Wrap(
          spacing: Space.xl,
          runSpacing: Space.sm,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                Icon(
                  Icons.dashboard_customize,
                  color: theme.colorScheme.primary,
                ),
                const SizedBox(width: 10),
                Text('View editor', style: theme.textTheme.titleLarge),
              ],
            ),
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
            GridStepper(
              label: 'Columns',
              value: _layout.cols,
              onChanged: (v) {
                final (l, from) = _layout.resize(_layout.rows, v);
                _apply(l, from);
              },
            ),
            GridStepper(
              label: 'Rows',
              value: _layout.rows,
              onChanged: (v) {
                final (l, from) = _layout.resize(v, _layout.cols);
                _apply(l, from);
              },
            ),
          ],
        ),
        const SizedBox(height: 12),
        SizedBox(
          height: 64 * MediaQuery.textScalerOf(context).scale(1),
          child: ListView(
            scrollDirection: Axis.horizontal,
            children: [
              for (final layout in widget.layouts)
                Padding(
                  padding: const EdgeInsets.only(right: 8),
                  child: _PresetButton(
                    layout: layout,
                    selected: layout == _layout,
                    onTap: () => _preset(layout),
                  ),
                ),
            ],
          ),
        ),
        const SizedBox(height: 8),
        Expanded(
          child: LayoutCanvas(
            layout: _layout,
            onChanged: _apply,
            tileBuilder: (context, i) => _EditorTile(
              index: i,
              camera: _draft.cells[i],
              panel: _draft.panels[i],
              touring: _draft.tours.containsKey(i),
              cameras: widget.cameras,
              onCamera: (id) => _setCamera(i, id),
            ),
          ),
        ),
      ],
    );
  }
}

/// What a tile of the view editor shows: its camera, web page, map or
/// buttons, as a button that picks its camera.
class _EditorTile extends StatelessWidget {
  const _EditorTile({
    required this.index,
    required this.camera,
    required this.touring,
    required this.cameras,
    required this.onCamera,
    this.panel,
  });

  final int index;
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
    final selectedColor = StateColors.video.selected;
    return PopupMenuButton<int>(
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
      child: Padding(
        padding: const EdgeInsets.all(6),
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
                  color: filled ? VideoColors.text : Colors.white70,
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// A ready-made layout to start from: its drawing and name.
class _PresetButton extends StatelessWidget {
  const _PresetButton({
    required this.layout,
    required this.selected,
    required this.onTap,
  });

  final TileLayout layout;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Tooltip(
      message: '${layout.name} · ${layout.gridSpoken}',
      child: InkWell(
        onTap: onTap,
        borderRadius: BorderRadius.circular(6),
        child: Container(
          width: 72 * MediaQuery.textScalerOf(context).scale(1).clamp(1, 2),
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
              Text(
                layout.name,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: const TextStyle(fontSize: 11),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
