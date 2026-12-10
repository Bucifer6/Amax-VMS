import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../state/board.dart';
import '../state/groups.dart';
import '../state/views.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import 'cameras.dart';

/// Live video. In a wide window: a camera list beside a grid of tiles that
/// the user arranges into saved views. On a phone: every camera as a card.
class LivePage extends StatefulWidget {
  const LivePage({
    super.key,
    required this.board,
    required this.views,
    required this.user,
    required this.actions,
    required this.wide,
    this.onAddCamera,
  });

  final Board board;
  final Views views;

  /// Shown under the camera list in wide windows; admins only.
  final void Function(BuildContext context)? onAddCamera;
  final User user;
  final VmsActions actions;

  /// True when there is room for the camera list and the grid.
  final bool wide;

  @override
  State<LivePage> createState() => _LivePageState();
}

class _LivePageState extends State<LivePage> {
  bool _showCameras = true;
  final _search = TextEditingController();

  @override
  void dispose() {
    _search.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final LivePage(:board, :views, :user, :actions, :wide, :onAddCamera) =
        widget;
    if (!wide) {
      return Column(
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(12, 8, 12, 0),
            child: TextField(
              controller: _search,
              onChanged: (_) => setState(() {}),
              decoration: const InputDecoration(
                labelText: 'Find a camera',
                prefixIcon: Icon(Icons.search),
              ),
            ),
          ),
          Expanded(
            child: CameraWall(
              board: board,
              user: user,
              actions: actions,
              query: _search.text,
            ),
          ),
        ],
      );
    }
    return Row(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Offstage(
          offstage: !_showCameras,
          child: SizedBox(
            width: 256,
            child: CameraList(
              board: board,
              onPick: (id) => views.place(views.selectedCell, id),
              onShowAll: views.showAll,
              footer: onAddCamera == null
                  ? null
                  : Padding(
                      padding: const EdgeInsets.all(16),
                      child: OutlinedButton.icon(
                        onPressed: () => onAddCamera(context),
                        icon: const Icon(Icons.add),
                        label: const Text('Add camera'),
                      ),
                    ),
            ),
          ),
        ),
        if (_showCameras) const VerticalDivider(width: 1),
        Expanded(
          child: ListenableBuilder(
            listenable: views,
            builder: (context, _) => Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                _ViewBar(
                  views: views,
                  showCameras: _showCameras,
                  toggleCameras: () =>
                      setState(() => _showCameras = !_showCameras),
                ),
                const Divider(height: 1),
                Expanded(
                  child: ViewGrid(
                    board: board,
                    views: views,
                    user: user,
                    actions: actions,
                  ),
                ),
                const Divider(height: 1),
                _selectionBar(context),
              ],
            ),
          ),
        ),
      ],
    );
  }

  Widget _selectionBar(BuildContext context) {
    final views = widget.views;
    final cell = views.selectedCell;
    final id = views.current.cells[cell];
    final tile = id == null ? null : widget.board.tile(id);
    final stream = id == null ? null : widget.board.media.fullStream(id);
    final recordings = widget.actions.recordings;
    final theme = Theme.of(context);
    return ColoredBox(
      color: theme.colorScheme.surfaceContainerLow,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 2),
        child: Row(
          children: [
            Icon(Icons.grid_view, size: 16, color: theme.colorScheme.primary),
            const SizedBox(width: 8),
            Expanded(
              child: Text(
                'Tile ${cell + 1}  ·  ${tile?.name ?? 'Empty'}',
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: theme.textTheme.labelLarge,
              ),
            ),
            TextButton.icon(
              onPressed: tile == null
                  ? null
                  : () => openCamera(
                      context,
                      widget.board,
                      widget.user,
                      widget.actions,
                      tile.camera.id,
                    ),
              icon: const Icon(Icons.fullscreen),
              label: const Text('Full size'),
            ),
            if (recordings != null)
              TextButton.icon(
                onPressed: tile == null || stream == null
                    ? null
                    : () => recordings(context, tile.camera, stream),
                icon: const Icon(Icons.history),
                label: const Text('Recordings'),
              ),
          ],
        ),
      ),
    );
  }
}

/// Every camera, searchable, with its state. Drag one onto a tile, or
/// select it to put it in the selected tile.
class CameraList extends StatefulWidget {
  const CameraList({
    super.key,
    required this.board,
    required this.onPick,
    this.onShowAll,
    this.footer,
  });

  final Board board;
  final ValueChanged<int> onPick;

  /// Shows a whole group's cameras in the view.
  final ValueChanged<List<int>>? onShowAll;
  final Widget? footer;

  @override
  State<CameraList> createState() => _CameraListState();
}

class _CameraListState extends State<CameraList> {
  final _search = TextEditingController();
  final _collapsed = <String>{};

  @override
  void dispose() {
    _search.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Material(
      color: theme.colorScheme.surfaceContainerLow,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 14, 16, 0),
            child: Row(
              children: [
                const Icon(Icons.videocam_outlined, size: 18),
                const SizedBox(width: 8),
                Expanded(
                  child: Text('Cameras', style: theme.textTheme.titleMedium),
                ),
                Text(
                  '${widget.board.tiles.length}',
                  style: theme.textTheme.labelLarge,
                ),
              ],
            ),
          ),
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 12, 16, 8),
            child: TextField(
              controller: _search,
              onChanged: (_) => setState(() {}),
              style: const TextStyle(fontSize: 16),
              decoration: const InputDecoration(
                labelText: 'Find a camera',
                hintText: 'Name, model or group',
                prefixIcon: Icon(Icons.search),
              ),
            ),
          ),
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
            child: Text(
              'Drag a camera onto a tile, or select it to fill the selected '
              'tile.',
              style: theme.textTheme.bodySmall?.copyWith(
                color: theme.colorScheme.onSurfaceVariant,
              ),
            ),
          ),
          Expanded(
            child: ListenableBuilder(
              listenable: widget.board,
              builder: (context, _) {
                final q = _search.text.trim().toLowerCase();
                final tiles = widget.board.tiles
                    .where((t) => t.matchesSearch(q))
                    .toList();
                if (tiles.isEmpty) {
                  return EmptyState(
                    icon: Icons.videocam_off,
                    title: q.isEmpty ? 'No cameras yet' : 'No cameras match',
                  );
                }
                final groups = groupTiles(tiles);
                // Without any groups the list stays a plain list.
                final headed =
                    groups.length > 1 || groups.first.path.isNotEmpty;
                final items = <Widget>[
                  for (final g in groups) ...[
                    if (headed)
                      _GroupHeader(
                        group: g,
                        collapsed: _collapsed.contains(g.path) && q.isEmpty,
                        onToggle: () => setState(() {
                          if (!_collapsed.remove(g.path)) {
                            _collapsed.add(g.path);
                          }
                        }),
                        onShowAll: widget.onShowAll == null
                            ? null
                            : () => widget.onShowAll!([
                                for (final t in g.tiles) t.camera.id,
                              ]),
                      ),
                    if (!headed || !_collapsed.contains(g.path) || q.isNotEmpty)
                      for (final t in g.tiles)
                        _CameraRow(t, onPick: () => widget.onPick(t.camera.id)),
                  ],
                ];
                return ListView(children: items);
              },
            ),
          ),
          if (widget.footer != null) ...[
            const Divider(height: 1),
            widget.footer!,
          ],
        ],
      ),
    );
  }
}

class _GroupHeader extends StatelessWidget {
  const _GroupHeader({
    required this.group,
    required this.collapsed,
    required this.onToggle,
    this.onShowAll,
  });

  final CameraGroup group;
  final bool collapsed;
  final VoidCallback onToggle;
  final VoidCallback? onShowAll;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final n = group.tiles.length;
    return Padding(
      padding: const EdgeInsets.only(top: 8),
      child: Row(
        children: [
          Expanded(
            child: Semantics(
              button: true,
              expanded: !collapsed,
              child: InkWell(
                onTap: onToggle,
                child: ConstrainedBox(
                  constraints: const BoxConstraints(minHeight: 44),
                  child: Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 8),
                    child: Row(
                      children: [
                        Icon(
                          collapsed ? Icons.chevron_right : Icons.expand_more,
                        ),
                        const SizedBox(width: 4),
                        Expanded(
                          child: Text(
                            '${group.label} ($n)',
                            maxLines: 2,
                            overflow: TextOverflow.ellipsis,
                            style: theme.textTheme.titleSmall,
                          ),
                        ),
                      ],
                    ),
                  ),
                ),
              ),
            ),
          ),
          if (onShowAll != null)
            TextButton(
              onPressed: onShowAll,
              child: Text(n > 16 ? 'Show first 16' : 'Show all'),
            ),
          const SizedBox(width: 8),
        ],
      ),
    );
  }
}

class _CameraRow extends StatelessWidget {
  const _CameraRow(this.tile, {required this.onPick});

  final CameraTile tile;
  final VoidCallback onPick;

  @override
  Widget build(BuildContext context) {
    final color = StateColors.read(context).of(tile.attention);
    final row = ListTile(
      minTileHeight: 48,
      leading: Icon(attentionIcon(tile.attention), color: color),
      title: Text(tile.name, maxLines: 1, overflow: TextOverflow.ellipsis),
      subtitle: Text(
        [
          tile.attention == Attention.alarm && tile.alarms > 1
              ? '${tile.alarms} alarms'
              : attentionLabel(tile.attention),
          if (tile.recording) 'Rec',
        ].join(' · '),
      ),
      onTap: onPick,
    );
    return Draggable<int>(
      data: tile.camera.id,
      dragAnchorStrategy: pointerDragAnchorStrategy,
      feedback: Material(
        elevation: 4,
        borderRadius: BorderRadius.circular(8),
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
          child: Text(tile.name),
        ),
      ),
      child: row,
    );
  }
}

class _ViewBar extends StatelessWidget {
  const _ViewBar({
    required this.views,
    required this.showCameras,
    required this.toggleCameras,
  });

  final bool showCameras;
  final VoidCallback toggleCameras;

  final Views views;

  Future<void> _rename(BuildContext context, int index) async {
    final ctl = TextEditingController(text: views.views[index].name);
    final name = await showDialog<String>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Rename view'),
        content: TextField(
          controller: ctl,
          autofocus: true,
          style: const TextStyle(fontSize: 16),
          decoration: const InputDecoration(labelText: 'View name'),
          onSubmitted: (v) => Navigator.pop(context, v),
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, ctl.text),
            child: const Text('Rename'),
          ),
        ],
      ),
    );
    ctl.dispose();
    if (name != null) views.rename(index, name);
  }

  @override
  Widget build(BuildContext context) {
    final current = views.current;
    return Padding(
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
      child: Row(
        children: [
          IconButton(
            tooltip: showCameras ? 'Hide camera list' : 'Show camera list',
            onPressed: toggleCameras,
            icon: Icon(showCameras ? Icons.chevron_left : Icons.chevron_right),
          ),
          Expanded(
            child: SingleChildScrollView(
              scrollDirection: Axis.horizontal,
              child: Row(
                children: [
                  for (var i = 0; i < views.views.length; i++)
                    Padding(
                      padding: const EdgeInsets.only(right: 8),
                      child: ChoiceChip(
                        label: Text(views.views[i].name),
                        selected: i == views.selected,
                        onSelected: (_) => views.select(i),
                      ),
                    ),
                  IconButton(
                    tooltip: 'New view',
                    icon: const Icon(Icons.add),
                    onPressed: views.add,
                  ),
                ],
              ),
            ),
          ),
          const SizedBox(width: 16),
          SegmentedButton<int>(
            showSelectedIcon: false,
            segments: [
              for (final n in viewSizes)
                ButtonSegment(
                  value: n,
                  label: Text('$n×$n'),
                  tooltip: '${n * n} ${n == 1 ? 'tile' : 'tiles'}',
                ),
            ],
            selected: {current.columns},
            onSelectionChanged: (s) => views.setColumns(s.first),
          ),
          PopupMenuButton<String>(
            tooltip: 'View options',
            onSelected: (v) => switch (v) {
              'rename' => _rename(context, views.selected),
              'remove' => views.remove(views.selected),
              _ => null,
            },
            itemBuilder: (_) => [
              const PopupMenuItem(value: 'rename', child: Text('Rename view')),
              if (views.views.length > 1)
                const PopupMenuItem(value: 'remove', child: Text('Close view')),
            ],
          ),
        ],
      ),
    );
  }
}

/// The open view's tiles.
class ViewGrid extends StatelessWidget {
  const ViewGrid({
    super.key,
    required this.board,
    required this.views,
    required this.user,
    required this.actions,
  });

  final Board board;
  final Views views;
  final User user;
  final VmsActions actions;

  @override
  Widget build(BuildContext context) {
    final view = views.current;
    final n = view.columns;
    return ListenableBuilder(
      listenable: board,
      builder: (context, _) => Padding(
        padding: const EdgeInsets.all(4),
        child: Column(
          children: [
            for (var r = 0; r < n; r++)
              Expanded(
                child: Row(
                  children: [
                    for (var c = 0; c < n; c++)
                      Expanded(
                        child: Padding(
                          padding: const EdgeInsets.all(4),
                          child: _Cell(
                            index: r * n + c,
                            board: board,
                            views: views,
                            user: user,
                            actions: actions,
                          ),
                        ),
                      ),
                  ],
                ),
              ),
          ],
        ),
      ),
    );
  }
}

class _Cell extends StatelessWidget {
  const _Cell({
    required this.index,
    required this.board,
    required this.views,
    required this.user,
    required this.actions,
  });

  final int index;
  final Board board;
  final Views views;
  final User user;
  final VmsActions actions;

  @override
  Widget build(BuildContext context) {
    final id = views.current.cells[index];
    final tile = id == null ? null : board.tile(id);
    final selected = views.selectedCell == index;
    return DragTarget<int>(
      onAcceptWithDetails: (d) => views.place(index, d.data),
      builder: (context, candidates, _) {
        final hovering = candidates.isNotEmpty;
        final Widget body;
        if (tile == null) {
          body = _EmptyCell(selected: selected || hovering);
        } else {
          body = VideoTile(
            tile: tile,
            selected: selected || hovering,
            video: actions.video == null
                ? null
                : _AdaptiveVideo(
                    board: board,
                    cameraId: tile.camera.id,
                    actions: actions,
                  ),
            menu: _TileMenu(
              tile: tile,
              onOpen: () =>
                  openCamera(context, board, user, actions, tile.camera.id),
              onRecordings: actions.recordings == null
                  ? null
                  : () {
                      final s = board.media.fullStream(tile.camera.id);
                      if (s != null) {
                        actions.recordings!(context, tile.camera, s);
                      }
                    },
              onClear: () => views.clear(index),
            ),
          );
        }
        return Semantics(
          button: true,
          selected: selected,
          label: tile == null ? 'Empty tile ${index + 1}' : tile.name,
          child: GestureDetector(
            onTap: () => views.selectCell(index),
            onDoubleTap: tile == null
                ? null
                : () =>
                      openCamera(context, board, user, actions, tile.camera.id),
            child: ClipRRect(
              borderRadius: BorderRadius.circular(4),
              child: body,
            ),
          ),
        );
      },
    );
  }
}

class _EmptyCell extends StatelessWidget {
  const _EmptyCell({required this.selected});

  final bool selected;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return DecoratedBox(
      decoration: BoxDecoration(
        color: scheme.surfaceContainer,
        border: Border.all(
          color: selected ? scheme.primary : scheme.outlineVariant,
          width: selected ? 3 : 1,
        ),
        borderRadius: BorderRadius.circular(4),
      ),
      child: Center(
        child: Padding(
          padding: const EdgeInsets.all(8),
          child: Text(
            selected
                ? 'Pick a camera from the list, or drag one here'
                : 'Empty tile',
            textAlign: TextAlign.center,
            style: TextStyle(color: scheme.onSurfaceVariant),
          ),
        ),
      ),
    );
  }
}

class _TileMenu extends StatelessWidget {
  const _TileMenu({
    required this.tile,
    required this.onOpen,
    required this.onClear,
    this.onRecordings,
  });

  final CameraTile tile;
  final VoidCallback onOpen;
  final VoidCallback onClear;
  final VoidCallback? onRecordings;

  @override
  Widget build(BuildContext context) => PopupMenuButton<String>(
    tooltip: 'Tile options for ${tile.name}',
    iconColor: Colors.white,
    onSelected: (v) => switch (v) {
      'open' => onOpen(),
      'recordings' => onRecordings?.call(),
      'clear' => onClear(),
      _ => null,
    },
    itemBuilder: (_) => [
      const PopupMenuItem(value: 'open', child: Text('Open full size')),
      if (onRecordings != null)
        const PopupMenuItem(value: 'recordings', child: Text('Recordings')),
      const PopupMenuItem(value: 'clear', child: Text('Take off this view')),
    ],
  );
}

/// Adaptive Stream: plays the small stream while the tile is small enough
/// for it to look sharp, and the best live stream when it is larger.
class _AdaptiveVideo extends StatelessWidget {
  const _AdaptiveVideo({
    required this.board,
    required this.cameraId,
    required this.actions,
  });

  final Board board;
  final int cameraId;
  final VmsActions actions;

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, box) {
      final px = box.maxWidth * MediaQuery.devicePixelRatioOf(context);
      final stream = board.media.liveFor(cameraId, px);
      if (stream == null) return const SizedBox.shrink();
      return KeyedSubtree(
        key: ValueKey(stream.path),
        child: actions.video!(context, stream, false),
      );
    },
  );
}
