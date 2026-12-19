import 'package:material_ui/material_ui.dart';

import '../state/views.dart';
import '../ui/layout_canvas.dart';
import '../ui/theme.dart';

/// What Edit layouts hands back: the edited list for the layout button,
/// and the layout to put the open view on, or null when the user neither
/// picked nor changed one.
typedef LayoutsEdit = ({List<TileLayout> layouts, TileLayout? apply});

/// Opens Edit layouts on [layouts], with [current] (the open view's
/// layout) selected when it is in the list; null when cancelled.
Future<LayoutsEdit?> editLayouts(
  BuildContext context, {
  required List<TileLayout> layouts,
  TileLayout? current,
}) => showDialog<LayoutsEdit>(
  context: context,
  builder: (_) => LayoutEditor(layouts: layouts, current: current),
);

/// Opens Edit layouts for the open view of [views]. OK keeps the edited
/// list for the layout button and puts the view on the layout selected,
/// keeping its cameras in tile order, as picking it from the button does.
/// Returns that change, so the caller can say what didn't fit, or null.
Future<LayoutChange?> openLayoutEditor(
  BuildContext context,
  Views views,
) async {
  // An alarm may open another view meanwhile: the layout goes to the
  // view the editor started from.
  final view = views.current;
  final got = await editLayouts(
    context,
    layouts: views.layouts.layouts,
    current: view.layout,
  );
  if (got == null) return null;
  views.layouts.replaceAll(got.layouts);
  final next = got.apply;
  if (next == null || next == view.layout) return null;
  return views.setLayout(next, view: view);
}

/// The layouts the layout button offers, to add to, remove, put in order
/// and change: the number of columns and rows, and tiles joined or split
/// on a large drawing. Nothing is kept until OK.
///
/// The list and the drawing fill the dialog. When it is too short for
/// them, as in a small window or with large text, everything but OK and
/// Cancel scrolls, and the list and the drawing keep a usable height.
class LayoutEditor extends StatefulWidget {
  const LayoutEditor({super.key, required this.layouts, this.current});

  final List<TileLayout> layouts;

  /// The open view's layout, selected first when it is in the list.
  final TileLayout? current;

  @override
  State<LayoutEditor> createState() => _LayoutEditorState();
}

class _LayoutEditorState extends State<LayoutEditor> {
  late List<TileLayout> _list = List.of(LayoutList.fit(widget.layouts));
  late int _selected = _indexOfCurrent();

  /// True once the user has picked or changed a layout, so OK puts the
  /// open view on it. Until then OK only keeps the list.
  bool _touched = false;

  /// Each row's key, by place in the list, so the selected row can be
  /// scrolled into view. A row keeps its key when the selection moves,
  /// so the row the keyboard is on is never built afresh.
  final _rows = <GlobalKey>[];

  final _listScroll = ScrollController();

  /// The least height of the list's box: two or three rows.
  static const _listMinHeight = 200.0;

  TileLayout get _layout => _list[_selected];

  @override
  void initState() {
    super.initState();
    _reveal();
  }

  @override
  void dispose() {
    _listScroll.dispose();
    super.dispose();
  }

  GlobalKey _rowKey(int i) {
    while (_rows.length <= i) {
      _rows.add(GlobalKey(debugLabel: 'layout row ${_rows.length}'));
    }
    return _rows[i];
  }

  int _indexOfCurrent() {
    final at = _list.indexOf(widget.current ?? _list.first);
    return at < 0 ? 0 : at;
  }

  void _select(int i) => setState(() {
    _selected = i;
    _touched = true;
  });

  void _edit(TileLayout next) => setState(() {
    _list[_selected] = next;
    _touched = true;
  });

  /// Adds a copy of the selected layout after it, and selects the copy.
  void _add() {
    if (_list.length >= LayoutList.max) return;
    setState(() {
      _list.insert(_selected + 1, _layout);
      _selected++;
      _touched = true;
    });
    _reveal();
  }

  void _remove() {
    if (_list.length <= 1) return;
    setState(() {
      _list.removeAt(_selected);
      if (_selected >= _list.length) _selected = _list.length - 1;
      // The next one is selected, but not picked by the user.
      _touched = false;
    });
  }

  void _move(int by) {
    final to = _selected + by;
    if (to < 0 || to >= _list.length) return;
    setState(() {
      _list.insert(to, _list.removeAt(_selected));
      _selected = to;
    });
    _reveal();
  }

  Future<void> _restore() async {
    final sure = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Restore the default layouts?'),
        content: const Text(
          'The layout button goes back to the layouts the app came with, '
          'and your own are removed. Views keep the layouts they have.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Restore defaults'),
          ),
        ],
      ),
    );
    if (sure != true || !mounted) return;
    setState(() {
      _list = List.of(LayoutList.defaults);
      _selected = _indexOfCurrent();
      _touched = false;
    });
    _reveal();
  }

  /// Scrolls the list to the selected row, once it is laid out. Only the
  /// list moves, not the dialog round it.
  void _reveal() => WidgetsBinding.instance.addPostFrameCallback((_) {
    if (!mounted || !_listScroll.hasClients) return;
    final row = _rowKey(_selected).currentContext?.findRenderObject();
    if (row != null && row.attached) {
      _listScroll.position.ensureVisible(row, alignment: 0.5);
    }
  });

  void _ok() => Navigator.pop<LayoutsEdit>(context, (
    layouts: List.unmodifiable(_list),
    apply: _touched ? _layout : null,
  ));

  @override
  Widget build(BuildContext context) {
    final screen = MediaQuery.sizeOf(context);
    final listWidth = largeText(context) ? 320.0 : 260.0;
    return Dialog(
      insetPadding: const EdgeInsets.all(Space.xl),
      child: ConstrainedBox(
        constraints: BoxConstraints(
          maxWidth: 1100,
          maxHeight: screen.height - 2 * Space.xl,
        ),
        child: Padding(
          padding: const EdgeInsets.all(20),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Expanded(
                child: LayoutBuilder(
                  builder: (context, box) {
                    final stacked = box.maxWidth < 2 * listWidth + Space.lg;
                    final Widget panes = stacked
                        ? Column(
                            crossAxisAlignment: CrossAxisAlignment.stretch,
                            children: [
                              _listPane(context, fill: false),
                              const SizedBox(height: Space.md),
                              Expanded(child: _editPane(context)),
                            ],
                          )
                        : Row(
                            crossAxisAlignment: CrossAxisAlignment.stretch,
                            children: [
                              SizedBox(
                                width: listWidth,
                                child: _listPane(context, fill: true),
                              ),
                              const SizedBox(width: Space.lg),
                              Expanded(child: _editPane(context)),
                            ],
                          );
                    // The words, list and drawing fill the dialog, or
                    // scroll when it is shorter than they need, so they
                    // never squeeze; OK and Cancel stay in view below.
                    return SingleChildScrollView(
                      child: ConstrainedBox(
                        constraints: BoxConstraints(minHeight: box.maxHeight),
                        child: IntrinsicHeight(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.stretch,
                            children: [
                              _heading(context),
                              const SizedBox(height: Space.md),
                              Expanded(child: panes),
                            ],
                          ),
                        ),
                      ),
                    );
                  },
                ),
              ),
              const SizedBox(height: Space.lg),
              Row(
                mainAxisAlignment: MainAxisAlignment.end,
                children: [
                  TextButton(
                    onPressed: () => Navigator.pop(context),
                    child: const Text('Cancel'),
                  ),
                  const SizedBox(width: Space.sm),
                  FilledButton(
                    onPressed: _ok,
                    child: const Text('Save layouts'),
                  ),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }

  /// The title and what the dialog is for.
  Widget _heading(BuildContext context) {
    final theme = Theme.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            Icon(Icons.dashboard_customize, color: theme.colorScheme.primary),
            const SizedBox(width: 10),
            Expanded(
              child: Text('Edit layouts', style: theme.textTheme.titleLarge),
            ),
          ],
        ),
        const SizedBox(height: Space.xs),
        Text(
          'The layout button offers these layouts, in this order. '
          'Select one and choose OK to use it in the open view.',
          style: theme.textTheme.bodySmall,
        ),
      ],
    );
  }

  /// The list and its buttons. With [fill] the list takes the height
  /// the pane is given; otherwise it is [_listMinHeight] high.
  Widget _listPane(BuildContext context, {required bool fill}) {
    final theme = Theme.of(context);
    final n = _list.length;
    // The height is the least the list wants: IntrinsicHeight reads it,
    // and with [fill] the list takes any more there is.
    final Widget box = SizedBox(
      height: _listMinHeight,
      child: DecoratedBox(
        decoration: BoxDecoration(
          border: Border.all(color: theme.colorScheme.outlineVariant),
          borderRadius: BorderRadius.circular(Corners.medium),
        ),
        child: ClipRRect(
          borderRadius: BorderRadius.circular(Corners.medium),
          // At most 40 rows, all laid out, so the selected one can
          // always be scrolled to. Tab goes down the rows before it
          // leaves the list.
          child: FocusTraversalGroup(
            child: SingleChildScrollView(
              controller: _listScroll,
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  for (final (i, l) in _list.indexed)
                    _LayoutRow(
                      key: _rowKey(i),
                      layout: l,
                      selected: i == _selected,
                      onTap: () => _select(i),
                    ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text('Layouts', style: theme.textTheme.titleSmall),
        const SizedBox(height: Space.xs),
        if (fill) Expanded(child: box) else box,
        const SizedBox(height: Space.sm),
        Wrap(
          spacing: Space.xs,
          runSpacing: Space.xs,
          children: [
            TextButton.icon(
              onPressed: n < LayoutList.max ? _add : null,
              icon: const Icon(Icons.add),
              label: const Text('Add a copy'),
            ),
            TextButton.icon(
              onPressed: n > 1 ? _remove : null,
              icon: const Icon(Icons.remove_circle_outline),
              label: const Text('Remove'),
            ),
            TextButton.icon(
              onPressed: _selected > 0 ? () => _move(-1) : null,
              icon: const Icon(Icons.arrow_upward),
              label: const Text('Move up'),
            ),
            TextButton.icon(
              onPressed: _selected < n - 1 ? () => _move(1) : null,
              icon: const Icon(Icons.arrow_downward),
              label: const Text('Move down'),
            ),
            TextButton.icon(
              onPressed: _restore,
              icon: const Icon(Icons.restore),
              label: const Text('Restore defaults'),
            ),
          ],
        ),
      ],
    );
  }

  Widget _editPane(BuildContext context) {
    final l = _layout;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Wrap(
          spacing: Space.xl,
          runSpacing: Space.xs,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            GridStepper(
              label: 'Columns',
              value: l.cols,
              onChanged: (v) => _edit(l.resize(l.rows, v).$1),
            ),
            GridStepper(
              label: 'Rows',
              value: l.rows,
              onChanged: (v) => _edit(l.resize(v, l.cols).$1),
            ),
          ],
        ),
        const SizedBox(height: Space.sm),
        Expanded(
          child: LayoutCanvas(layout: l, onChanged: (next, _) => _edit(next)),
        ),
      ],
    );
  }
}

/// A layout in the list: its drawing, its name and its grid.
class _LayoutRow extends StatelessWidget {
  const _LayoutRow({
    super.key,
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
    return ListTile(
      selected: selected,
      onTap: onTap,
      leading: SizedBox(
        width: 44,
        child: LayoutIcon(
          layout: layout,
          color: selected ? scheme.primary : null,
        ),
      ),
      title: Text(layout.name),
      // A screen reader also hears where the bigger tiles are, as it
      // can't see the drawing.
      subtitle: Text(layout.gridText, semanticsLabel: layout.gridSpoken),
      trailing: selected ? const Icon(Icons.check) : null,
    );
  }
}
