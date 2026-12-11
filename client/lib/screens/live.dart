import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../state/board.dart';
import '../state/groups.dart';
import '../state/views.dart';
import '../ui/theme.dart';
import '../ui/action_buttons.dart';
import '../ui/widgets.dart';
import 'cameras.dart';

/// Live video. In a wide window: a camera list beside a grid of tiles that
/// the user arranges into saved views. On a phone: every camera as a card.
class LivePage extends StatelessWidget {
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
  Widget build(BuildContext context) {
    if (!wide) return CameraWall(board: board, user: user, actions: actions);
    return Row(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        SizedBox(
          width: 280,
          child: CameraList(
            board: board,
            onPick: (id) => views.place(views.selectedCell, id),
            onShowAll: views.showAll,
            footer: onAddCamera == null
                ? null
                : Padding(
                    padding: const EdgeInsets.all(16),
                    child: OutlinedButton.icon(
                      onPressed: () => onAddCamera!(context),
                      icon: const Icon(Icons.add),
                      label: const Text('Add camera'),
                    ),
                  ),
          ),
        ),
        const VerticalDivider(width: 1),
        Expanded(
          child: ListenableBuilder(
            listenable: views,
            builder: (context, _) => Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                _ViewBar(
                  views: views,
                  onButtons: actions.buttons == null || !user.canAcknowledge
                      ? null
                      : () => showActionButtons(context, actions.buttons!),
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
              ],
            ),
          ),
        ),
      ],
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

  bool _matches(CameraTile t, String q) {
    if (q.isEmpty) return true;
    final c = t.camera;
    return [
      t.name,
      c.manufacturer,
      c.model,
      c.group,
    ].any((s) => s.toLowerCase().contains(q));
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
            padding: const EdgeInsets.fromLTRB(16, 16, 16, 8),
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
                    .where((t) => _matches(t, q))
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
  const _ViewBar({required this.views, this.onButtons});

  final Views views;

  /// Shows the action buttons; null hides the button.
  final VoidCallback? onButtons;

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
          if (onButtons != null)
            IconButton(
              tooltip: 'Action buttons',
              icon: const Icon(Icons.touch_app_outlined),
              onPressed: onButtons,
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
    final tour = views.current.tours[index];
    if (tour == null) return _build(context, views.current.cells[index]);
    return _TourStepper(
      key: ValueKey('tour-$index-${tour.cameras.join(',')}-${tour.seconds}'),
      tour: tour,
      board: board,
      builder: (context, id, badge) => _build(context, id, badge: badge),
    );
  }

  Widget _build(BuildContext context, int? id, {Widget? badge}) {
    final tile = id == null ? null : board.tile(id);
    final selected = views.selectedCell == index;
    final tour = views.current.tours[index];
    return DragTarget<int>(
      onAcceptWithDetails: (d) => views.place(index, d.data),
      builder: (context, candidates, _) {
        final hovering = candidates.isNotEmpty;
        final Widget body;
        if (tile == null) {
          body = _EmptyCell(selected: selected || hovering);
        } else {
          final stream = board.media.fullStream(tile.camera.id);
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
              touring: tour != null,
              onOpen: () =>
                  openCamera(context, board, user, actions, tile.camera.id),
              onRecordings: actions.recordings == null || stream == null
                  ? null
                  : () => actions.recordings!(context, tile.camera, stream),
              onReplay: actions.recordings == null || stream == null
                  ? null
                  : () => actions.recordings!(
                      context,
                      tile.camera,
                      stream,
                      at: DateTime.now().subtract(const Duration(seconds: 30)),
                    ),
              onTour: () => _editTour(context, tile.camera.id),
              onClear: () => views.clear(index),
              onButtons: actions.buttons == null || !user.canAcknowledge
                  ? null
                  : () => showActionButtons(
                      context,
                      actions.buttons!,
                      cameraId: tile.camera.id,
                      cameraName: tile.name,
                    ),
            ),
          );
        }
        return Semantics(
          button: true,
          selected: selected,
          label: tile == null ? 'Empty tile ${index + 1}' : tile.name,
          child: GestureDetector(
            onTap: () => views.selectCell(index),
            child: ClipRRect(
              borderRadius: BorderRadius.circular(4),
              child: badge == null
                  ? body
                  : Stack(
                      fit: StackFit.expand,
                      children: [
                        body,
                        Positioned(left: 8, bottom: 8, child: badge),
                      ],
                    ),
            ),
          ),
        );
      },
    );
  }

  Future<void> _editTour(BuildContext context, int cameraId) async {
    final now = views.current.tours[index];
    final got = await showDialog<CameraTour?>(
      context: context,
      builder: (_) => TourDialog(
        cameras: [for (final t in board.tiles) t.camera],
        tour: now ?? CameraTour(cameras: [cameraId]),
        editing: now != null,
      ),
    );
    if (got == null) return;
    views.setTour(index, got.cameras.length < 2 ? null : got);
  }
}

/// Steps a tile through a tour's cameras, skipping removed ones; the
/// badge shows where it is and pauses or resumes.
class _TourStepper extends StatefulWidget {
  const _TourStepper({
    super.key,
    required this.tour,
    required this.board,
    required this.builder,
  });

  final CameraTour tour;
  final Board board;
  final Widget Function(BuildContext context, int? cameraId, Widget badge)
  builder;

  @override
  State<_TourStepper> createState() => _TourStepperState();
}

class _TourStepperState extends State<_TourStepper> {
  int _at = 0;
  bool _paused = false;
  Timer? _timer;

  @override
  void initState() {
    super.initState();
    _start();
  }

  void _start() {
    _timer?.cancel();
    _timer = Timer.periodic(
      Duration(seconds: widget.tour.seconds),
      (_) => _step(1),
    );
  }

  void _step(int by) {
    final cams = widget.tour.cameras;
    setState(() => _at = (_at + by) % cams.length);
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final cams = widget.tour.cameras;
    // Skip cameras that are gone.
    var i = _at;
    for (
      var n = 0;
      n < cams.length && widget.board.tile(cams[i]) == null;
      n++
    ) {
      i = (i + 1) % cams.length;
    }
    final badge = Material(
      color: Colors.black.withValues(alpha: 0.6),
      shape: const StadiumBorder(),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          const SizedBox(width: 10),
          const Icon(Icons.autorenew, size: 14, color: AmaxBrand.gold),
          const SizedBox(width: 6),
          Text(
            'Tour ${i + 1}/${cams.length}',
            style: const TextStyle(color: Colors.white, fontSize: 12),
          ),
          IconButton(
            tooltip: 'Previous camera',
            visualDensity: VisualDensity.compact,
            iconSize: 16,
            color: Colors.white,
            onPressed: () {
              _step(cams.length - 1);
              if (!_paused) _start();
            },
            icon: const Icon(Icons.chevron_left),
          ),
          IconButton(
            tooltip: _paused ? 'Carry on touring' : 'Hold this camera',
            visualDensity: VisualDensity.compact,
            iconSize: 16,
            color: Colors.white,
            onPressed: () => setState(() {
              _paused = !_paused;
              if (_paused) {
                _timer?.cancel();
              } else {
                _start();
              }
            }),
            icon: Icon(_paused ? Icons.play_arrow : Icons.pause),
          ),
          IconButton(
            tooltip: 'Next camera',
            visualDensity: VisualDensity.compact,
            iconSize: 16,
            color: Colors.white,
            onPressed: () {
              _step(1);
              if (!_paused) _start();
            },
            icon: const Icon(Icons.chevron_right),
          ),
        ],
      ),
    );
    return widget.builder(context, cams[i], badge);
  }
}

/// Picks the cameras a tile steps through and how long each shows; pops
/// the tour, or one with fewer than two cameras to stop it.
class TourDialog extends StatefulWidget {
  const TourDialog({
    super.key,
    required this.cameras,
    required this.tour,
    this.editing = false,
  });

  final List<Camera> cameras;
  final CameraTour tour;
  final bool editing;

  @override
  State<TourDialog> createState() => _TourDialogState();
}

class _TourDialogState extends State<TourDialog> {
  late final List<int> _picked = [...widget.tour.cameras];
  late int _seconds = CameraTour.choices.contains(widget.tour.seconds)
      ? widget.tour.seconds
      : 10;

  @override
  Widget build(BuildContext context) {
    final byId = {for (final c in widget.cameras) c.id: c};
    final rest = [
      for (final c in widget.cameras)
        if (!_picked.contains(c.id)) c,
    ];
    return AlertDialog(
      title: const Text('Camera tour'),
      content: SizedBox(
        width: 420,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            const Text('The tile shows these cameras in turn.'),
            const SizedBox(height: 12),
            DropdownButtonFormField<int>(
              initialValue: _seconds,
              decoration: const InputDecoration(labelText: 'Show each for'),
              items: [
                for (final s in CameraTour.choices)
                  DropdownMenuItem(value: s, child: Text('$s seconds')),
              ],
              onChanged: (v) => setState(() => _seconds = v!),
            ),
            const SizedBox(height: 12),
            Flexible(
              child: ListView(
                shrinkWrap: true,
                children: [
                  for (final (i, id) in _picked.indexed)
                    ListTile(
                      dense: true,
                      leading: CircleAvatar(
                        radius: 12,
                        child: Text(
                          '${i + 1}',
                          style: const TextStyle(fontSize: 12),
                        ),
                      ),
                      title: Text(byId[id]?.name ?? 'Camera $id'),
                      trailing: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          IconButton(
                            tooltip: 'Earlier',
                            onPressed: i == 0
                                ? null
                                : () => setState(() {
                                    _picked.insert(i - 1, _picked.removeAt(i));
                                  }),
                            icon: const Icon(Icons.arrow_upward),
                          ),
                          IconButton(
                            tooltip: 'Take out',
                            onPressed: () =>
                                setState(() => _picked.removeAt(i)),
                            icon: const Icon(Icons.close),
                          ),
                        ],
                      ),
                    ),
                  if (rest.isNotEmpty)
                    Align(
                      alignment: Alignment.centerLeft,
                      child: PopupMenuButton<int>(
                        tooltip: 'Add a camera',
                        onSelected: (id) => setState(() => _picked.add(id)),
                        itemBuilder: (_) => [
                          for (final c in rest)
                            PopupMenuItem(value: c.id, child: Text(c.name)),
                        ],
                        child: const Padding(
                          padding: EdgeInsets.symmetric(vertical: 12),
                          child: Row(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Icon(Icons.add),
                              SizedBox(width: 8),
                              Text('Add a camera'),
                            ],
                          ),
                        ),
                      ),
                    ),
                ],
              ),
            ),
          ],
        ),
      ),
      actions: [
        if (widget.editing)
          TextButton(
            onPressed: () =>
                Navigator.pop(context, const CameraTour(cameras: [])),
            child: const Text('Stop tour'),
          ),
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          onPressed: _picked.length < 2
              ? null
              : () => Navigator.pop(
                  context,
                  CameraTour(cameras: [..._picked], seconds: _seconds),
                ),
          child: const Text('Start tour'),
        ),
      ],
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
    required this.onTour,
    this.touring = false,
    this.onRecordings,
    this.onReplay,
    this.onButtons,
  });

  /// Shows the action buttons for this camera.
  final VoidCallback? onButtons;
  final CameraTile tile;
  final VoidCallback onOpen;
  final VoidCallback onClear;
  final VoidCallback onTour;
  final bool touring;
  final VoidCallback? onRecordings;

  /// Plays the last 30 seconds.
  final VoidCallback? onReplay;

  @override
  Widget build(BuildContext context) => PopupMenuButton<String>(
    tooltip: 'Tile options for ${tile.name}',
    iconColor: Colors.white,
    onSelected: (v) => switch (v) {
      'open' => onOpen(),
      'recordings' => onRecordings?.call(),
      'replay' => onReplay?.call(),
      'tour' => onTour(),
      'buttons' => onButtons?.call(),
      'clear' => onClear(),
      _ => null,
    },
    itemBuilder: (_) => [
      const PopupMenuItem(value: 'open', child: Text('Open full size')),
      if (onReplay != null)
        const PopupMenuItem(
          value: 'replay',
          child: Text('Replay last 30 seconds'),
        ),
      if (onRecordings != null)
        const PopupMenuItem(value: 'recordings', child: Text('Recordings')),
      if (onButtons != null)
        const PopupMenuItem(value: 'buttons', child: Text('Action buttons')),
      PopupMenuItem(
        value: 'tour',
        child: Text(touring ? 'Change camera tour' : 'Camera tour'),
      ),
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
