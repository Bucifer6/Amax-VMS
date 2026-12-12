import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';

import '../api/event_prefs.dart';
import '../api/models.dart';
import '../state/board.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import 'cameras.dart';
import 'event_prefs.dart';

/// Focus: the whole site at a glance. Every camera is a cell of a
/// honeycomb, grouped by area and coloured by what needs attention, under
/// a row of counts. Only the events the operator chose to see colour it.
/// Beside it, what needs attention now; pointing at a cell previews its
/// live video and selecting one keeps it there with its alarms.
class FocusPage extends StatefulWidget {
  const FocusPage({
    super.key,
    required this.board,
    required this.user,
    required this.actions,
    required this.wide,
  });

  final Board board;
  final User user;
  final VmsActions actions;

  /// True when there is room for the side panel.
  final bool wide;

  @override
  State<FocusPage> createState() => _FocusPageState();
}

class _FocusPageState extends State<FocusPage> {
  int? _hovered;
  int? _selected;

  /// Shows only cameras in this state; null shows all.
  Attention? _only;
  bool _byArea = true;
  bool _urgentFirst = true;

  void _open(int id) =>
      openCamera(context, widget.board, widget.user, widget.actions, id);

  void _pick(int id) =>
      widget.wide ? setState(() => _selected = id) : _open(id);

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: widget.board,
      builder: (context, _) {
        final all = widget.board.tiles;
        if (all.isEmpty) {
          return const EmptyState(
            icon: Icons.hexagon_outlined,
            title: 'No cameras yet',
            message: 'Cameras appear here once an admin adds them.',
          );
        }
        var tiles = [
          for (final t in all)
            if (_only == null ||
                t.attention == _only ||
                (_only == Attention.offline &&
                    t.attention == Attention.unknown))
              t,
        ];
        if (_urgentFirst) {
          tiles = [...tiles]
            ..sort((a, b) {
              final r = a.attention.index.compareTo(b.attention.index);
              return r != 0 ? r : b.alarms.compareTo(a.alarms);
            });
        }
        final sections = <String, List<CameraTile>>{};
        for (final t in tiles) {
          final area = _byArea && t.camera.group.isNotEmpty
              ? t.camera.group
              : (_byArea ? 'Other cameras' : '');
          (sections[area] ??= []).add(t);
        }
        if (_byArea) {
          final keys = sections.keys.toList()
            ..sort((a, b) {
              if (a == 'Other cameras') return 1;
              if (b == 'Other cameras') return -1;
              return a.toLowerCase().compareTo(b.toLowerCase());
            });
          final sorted = {for (final k in keys) k: sections[k]!};
          sections
            ..clear()
            ..addAll(sorted);
        }
        final focus = _hovered ?? _selected;
        final previewed = focus == null ? null : widget.board.tile(focus);
        final map = Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            _Summary(
              tiles: all,
              only: _only,
              onPick: (a) => setState(() => _only = _only == a ? null : a),
            ),
            _Toolbar(
              byArea: _byArea,
              urgentFirst: _urgentFirst,
              onByArea: (v) => setState(() => _byArea = v),
              onUrgentFirst: (v) => setState(() => _urgentFirst = v),
              onPrefs: () => openEventPrefs(context, widget.board),
              prefsLabel: widget.board.prefs.minPriority >= 3
                  ? 'Showing high priority only'
                  : null,
            ),
            const Divider(height: 1),
            Expanded(
              child: tiles.isEmpty
                  ? EmptyState(
                      icon: Icons.task_alt,
                      title: 'Nothing here',
                      message: 'No camera is ${attentionLabel(_only!)} now.',
                      action: TextButton(
                        onPressed: () => setState(() => _only = null),
                        child: const Text('Show every camera'),
                      ),
                    )
                  : ListView(
                      padding: const EdgeInsets.only(bottom: 24),
                      children: [
                        for (final e in sections.entries) ...[
                          if (e.key.isNotEmpty) _AreaHeading(e.key, e.value),
                          Honeycomb(
                            tiles: e.value,
                            selected: _selected,
                            onHover: widget.wide
                                ? (id) => setState(() => _hovered = id)
                                : null,
                            onTap: _pick,
                          ),
                        ],
                      ],
                    ),
            ),
          ],
        );
        if (!widget.wide) return map;
        return Row(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Expanded(child: map),
            const VerticalDivider(width: 1),
            SizedBox(
              width: 380,
              child: previewed == null
                  ? _AttentionList(board: widget.board, onPick: _pick)
                  : _Preview(
                      tile: previewed,
                      board: widget.board,
                      user: widget.user,
                      actions: widget.actions,
                      onOpen: _open,
                      onClose: _selected == null
                          ? null
                          : () => setState(() {
                              _selected = null;
                              _hovered = null;
                            }),
                    ),
            ),
          ],
        );
      },
    );
  }
}

/// Counts by state as cards; selecting one shows only those cameras.
class _Summary extends StatelessWidget {
  const _Summary({
    required this.tiles,
    required this.only,
    required this.onPick,
  });

  final List<CameraTile> tiles;
  final Attention? only;
  final ValueChanged<Attention> onPick;

  @override
  Widget build(BuildContext context) {
    final colors = StateColors.read(context);
    int count(Attention a) => tiles
        .where(
          (t) =>
              t.attention == a ||
              (a == Attention.offline && t.attention == Attention.unknown),
        )
        .length;
    final cards = [
      (Attention.alarm, 'In alarm', colors.alarm),
      (Attention.motion, 'Activity', colors.motion),
      (Attention.offline, 'Offline', colors.offline),
      (Attention.normal, 'All clear', colors.normal),
    ];
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 4),
      child: LayoutBuilder(
        builder: (context, box) {
          final narrow = box.maxWidth < 520;
          return Wrap(
            spacing: 10,
            runSpacing: 10,
            children: [
              for (final (a, label, color) in cards)
                SizedBox(
                  width: narrow
                      ? (box.maxWidth - 10) / 2
                      : math.min(200, (box.maxWidth - 30) / 4),
                  child: _CountCard(
                    label: label,
                    count: count(a),
                    icon: attentionIcon(a),
                    color: color,
                    selected: only == a,
                    onTap: () => onPick(a),
                  ),
                ),
            ],
          );
        },
      ),
    );
  }
}

class _CountCard extends StatelessWidget {
  const _CountCard({
    required this.label,
    required this.count,
    required this.icon,
    required this.color,
    required this.selected,
    required this.onTap,
  });

  final String label;
  final int count;
  final IconData icon;
  final Color color;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final lit = count > 0;
    return Semantics(
      button: true,
      selected: selected,
      label: '$label: $count',
      excludeSemantics: true,
      child: Material(
        color: selected
            ? color.withValues(alpha: 0.16)
            : theme.colorScheme.surfaceContainerHigh,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(10),
          side: BorderSide(
            color: selected ? color : theme.colorScheme.outlineVariant,
            width: selected ? 2 : 1,
          ),
        ),
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: onTap,
          child: Padding(
            padding: const EdgeInsets.fromLTRB(12, 10, 12, 10),
            child: Row(
              children: [
                Container(
                  width: 34,
                  height: 34,
                  decoration: BoxDecoration(
                    color: lit
                        ? color.withValues(alpha: 0.18)
                        : theme.colorScheme.surfaceContainerHighest,
                    shape: BoxShape.circle,
                  ),
                  child: Icon(
                    icon,
                    size: 18,
                    color: lit ? color : theme.colorScheme.onSurfaceVariant,
                  ),
                ),
                const SizedBox(width: 10),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        '$count',
                        style: theme.textTheme.titleLarge?.copyWith(
                          fontWeight: FontWeight.w700,
                          fontFeatures: const [FontFeature.tabularFigures()],
                          color:
                              lit && color != StateColors.read(context).normal
                              ? color
                              : null,
                        ),
                      ),
                      Text(
                        label,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: theme.textTheme.labelMedium?.copyWith(
                          color: theme.colorScheme.onSurfaceVariant,
                        ),
                      ),
                    ],
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

class _Toolbar extends StatelessWidget {
  const _Toolbar({
    required this.byArea,
    required this.urgentFirst,
    required this.onByArea,
    required this.onUrgentFirst,
    required this.onPrefs,
    this.prefsLabel,
  });

  final bool byArea, urgentFirst;
  final ValueChanged<bool> onByArea, onUrgentFirst;
  final VoidCallback onPrefs;
  final String? prefsLabel;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 6, 8, 6),
      child: Row(
        children: [
          Expanded(
            child: Wrap(
              spacing: 8,
              runSpacing: 4,
              children: [
                FilterChip(
                  avatar: const Icon(Icons.layers_outlined, size: 16),
                  label: const Text('By area'),
                  selected: byArea,
                  showCheckmark: false,
                  onSelected: onByArea,
                ),
                FilterChip(
                  avatar: const Icon(Icons.priority_high, size: 16),
                  label: const Text('Urgent first'),
                  selected: urgentFirst,
                  showCheckmark: false,
                  onSelected: onUrgentFirst,
                ),
              ],
            ),
          ),
          TextButton.icon(
            onPressed: onPrefs,
            icon: const Icon(Icons.tune, size: 18),
            label: Text(prefsLabel ?? 'Events I see'),
          ),
        ],
      ),
    );
  }
}

class _AreaHeading extends StatelessWidget {
  const _AreaHeading(this.name, this.tiles);

  final String name;
  final List<CameraTile> tiles;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final alarms = tiles.where((t) => t.attention == Attention.alarm).length;
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 16, 16, 0),
      child: Row(
        children: [
          Container(
            width: 4,
            height: 16,
            decoration: BoxDecoration(
              color: AmaxBrand.gold,
              borderRadius: BorderRadius.circular(2),
            ),
          ),
          const SizedBox(width: 8),
          Text(
            name.toUpperCase(),
            style: theme.textTheme.labelLarge?.copyWith(letterSpacing: 1.1),
          ),
          const SizedBox(width: 8),
          Text(
            alarms > 0
                ? '${tiles.length} cameras · $alarms in alarm'
                : '${tiles.length} ${tiles.length == 1 ? 'camera' : 'cameras'}',
            style: theme.textTheme.labelMedium?.copyWith(
              color: alarms > 0
                  ? StateColors.read(context).alarm
                  : theme.colorScheme.onSurfaceVariant,
            ),
          ),
        ],
      ),
    );
  }
}

/// Lays cameras out as touching hexagons, in rows that fill the width.
class Honeycomb extends StatelessWidget {
  const Honeycomb({
    super.key,
    required this.tiles,
    required this.onTap,
    this.onHover,
    this.selected,
  });

  final List<CameraTile> tiles;
  final ValueChanged<int> onTap;
  final ValueChanged<int?>? onHover;
  final int? selected;

  /// Distance from a hexagon's centre to a corner.
  static const radius = 62.0;
  static const gap = 5.0;

  @override
  Widget build(BuildContext context) {
    return LayoutBuilder(
      builder: (context, box) {
        // Pointy-top hexagons: odd rows shift right by half a cell.
        final w = math.sqrt(3) * radius;
        final h = 2 * radius;
        final stepX = w + gap;
        final stepY = 1.5 * radius + gap;
        final usable = box.maxWidth - 32 - w / 2;
        final perRow = math.max(1, (usable / stepX).floor());
        final rows = (tiles.length / perRow).ceil();
        final height = (rows - 1) * stepY + h + 24;
        return SizedBox(
          width: box.maxWidth,
          height: height,
          child: Stack(
            children: [
              for (var i = 0; i < tiles.length; i++)
                Positioned(
                  left:
                      16 +
                      (i % perRow) * stepX +
                      ((i ~/ perRow).isOdd ? stepX / 2 : 0),
                  top: 12 + (i ~/ perRow) * stepY,
                  width: w,
                  height: h,
                  child: HexCell(
                    tile: tiles[i],
                    selected: tiles[i].camera.id == selected,
                    onTap: () => onTap(tiles[i].camera.id),
                    onHover: onHover == null
                        ? null
                        : (inside) =>
                              onHover!(inside ? tiles[i].camera.id : null),
                  ),
                ),
            ],
          ),
        );
      },
    );
  }
}

class HexCell extends StatelessWidget {
  const HexCell({
    super.key,
    required this.tile,
    required this.onTap,
    this.onHover,
    this.selected = false,
  });

  final CameraTile tile;
  final VoidCallback onTap;
  final ValueChanged<bool>? onHover;
  final bool selected;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final colors = StateColors.read(context);
    final a = tile.attention;
    final state = colors.of(a);
    final strong = a == Attention.alarm || a == Attention.motion;
    final fill = strong
        ? state
        : a == Attention.offline || a == Attention.unknown
        ? scheme.surfaceContainerHighest
        : scheme.surfaceContainerHigh;
    // Dark text on light fills, light text on dark ones.
    final ink = strong ? readableOn(fill) : scheme.onSurface;
    final iconColor = strong ? ink : state;
    return Semantics(
      button: true,
      selected: selected,
      label:
          '${tile.name}, ${attentionLabel(a)}'
          '${tile.recording ? ', recording' : ''}',
      // Clipping to the hexagon also limits taps and pointing to its shape.
      child: ClipPath(
        clipper: const _HexClip(),
        child: MouseRegion(
          cursor: SystemMouseCursors.click,
          onEnter: onHover == null ? null : (_) => onHover!(true),
          onExit: onHover == null ? null : (_) => onHover!(false),
          child: GestureDetector(
            onTap: onTap,
            child: CustomPaint(
              painter: _HexPainter(
                fill: fill,
                // A state-coloured rim on quiet cells; Amax gold when
                // selected.
                edge: selected
                    ? AmaxBrand.gold
                    : strong
                    ? ink.withValues(alpha: 0.35)
                    : state.withValues(alpha: 0.7),
                // Half the stroke is clipped away at the edge.
                edgeWidth: selected ? 8 : 3,
              ),
              child: Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: 16,
                  vertical: 24,
                ),
                child: ExcludeSemantics(
                  child: Column(
                    mainAxisAlignment: MainAxisAlignment.center,
                    children: [
                      Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Icon(attentionIcon(a), color: iconColor, size: 22),
                          if (tile.recording) ...[
                            const SizedBox(width: 4),
                            Container(
                              width: 7,
                              height: 7,
                              decoration: BoxDecoration(
                                color: strong ? ink : colors.recording,
                                shape: BoxShape.circle,
                              ),
                            ),
                          ],
                        ],
                      ),
                      const SizedBox(height: 4),
                      Text(
                        tile.name,
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                        textAlign: TextAlign.center,
                        style: Theme.of(context).textTheme.labelMedium
                            ?.copyWith(color: ink, fontWeight: FontWeight.w600),
                      ),
                      Text(
                        a == Attention.alarm && tile.alarms > 1
                            ? '${tile.alarms} alarms'
                            : attentionLabel(a),
                        maxLines: 1,
                        style: Theme.of(context).textTheme.labelSmall
                            ?.copyWith(color: strong ? ink : state),
                      ),
                    ],
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

Path _hexPath(Size s) {
  final w = s.width, h = s.height;
  return Path()
    ..moveTo(w / 2, 0)
    ..lineTo(w, h / 4)
    ..lineTo(w, h * 3 / 4)
    ..lineTo(w / 2, h)
    ..lineTo(0, h * 3 / 4)
    ..lineTo(0, h / 4)
    ..close();
}

class _HexClip extends CustomClipper<Path> {
  const _HexClip();

  @override
  Path getClip(Size size) => _hexPath(size);

  @override
  bool shouldReclip(_HexClip old) => false;
}

class _HexPainter extends CustomPainter {
  _HexPainter({
    required this.fill,
    required this.edge,
    required this.edgeWidth,
  });

  final Color fill, edge;
  final double edgeWidth;

  @override
  void paint(Canvas canvas, Size size) {
    final path = _hexPath(size);
    canvas.drawPath(path, Paint()..color = fill);
    canvas.drawPath(
      path,
      Paint()
        ..color = edge
        ..style = PaintingStyle.stroke
        ..strokeWidth = edgeWidth,
    );
  }

  @override
  bool shouldRepaint(_HexPainter old) =>
      old.fill != fill || old.edge != edge || old.edgeWidth != edgeWidth;
}

/// What needs attention now, newest first, as the operator chose to see
/// it: alarms waiting, then recent activity.
class _AttentionList extends StatelessWidget {
  const _AttentionList({required this.board, required this.onPick});

  final Board board;
  final ValueChanged<int> onPick;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final waiting = board.shownWaiting;
    final waitingIds = {for (final a in waiting) a.id};
    final recent = board.shownAlarms
        .where((a) => !waitingIds.contains(a.id))
        .take(30)
        .toList();
    Widget heading(String text, int n) => Padding(
      padding: const EdgeInsets.fromLTRB(16, 16, 16, 6),
      child: Row(
        children: [
          Expanded(
            child: Text(
              text.toUpperCase(),
              style: theme.textTheme.labelSmall?.copyWith(
                letterSpacing: 1.1,
                color: theme.colorScheme.onSurfaceVariant,
              ),
            ),
          ),
          Text('$n', style: theme.textTheme.labelMedium),
        ],
      ),
    );
    Widget row(Alarm a) {
      final color = priorityColor(context, eventPriority(a.kind));
      final name = a.cameraId == 0
          ? alarmSourceLabel(a.source)
          : board.tile(a.cameraId)?.name ?? 'Camera ${a.cameraId}';
      return ListTile(
        dense: true,
        leading: Icon(alarmKindIcon(a.kind), color: color),
        title: Text(
          name.isEmpty
              ? alarmKindLabel(a.kind)
              : '${alarmKindLabel(a.kind)} · $name',
        ),
        subtitle: Text(
          '${formatWhen(context, a.started)}'
          '${a.active ? ' · still active' : ''}'
          '${a.claimedBy.isNotEmpty ? ' · ${a.claimedBy} has it' : ''}',
        ),
        onTap: a.cameraId == 0 ? null : () => onPick(a.cameraId),
      );
    }

    return Material(
      color: theme.colorScheme.surfaceContainerLow,
      child: ListView(
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 16, 16, 0),
            child: Text('Needs attention', style: theme.textTheme.titleMedium),
          ),
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 2, 16, 0),
            child: Text(
              'Point at a camera to preview it; select one to keep it here.',
              style: theme.textTheme.bodySmall?.copyWith(
                color: theme.colorScheme.onSurfaceVariant,
              ),
            ),
          ),
          heading('Waiting for acknowledgement', waiting.length),
          if (waiting.isEmpty)
            const ListTile(
              dense: true,
              leading: Icon(Icons.task_alt),
              title: Text('Nothing waiting'),
            ),
          for (final a in waiting) row(a),
          heading('Recent', recent.length),
          if (recent.isEmpty)
            const ListTile(
              dense: true,
              leading: Icon(Icons.hourglass_empty),
              title: Text('Nothing you chose to see yet'),
            ),
          for (final a in recent) row(a),
        ],
      ),
    );
  }
}

class _Preview extends StatelessWidget {
  const _Preview({
    required this.tile,
    required this.board,
    required this.user,
    required this.actions,
    required this.onOpen,
    this.onClose,
  });

  final CameraTile tile;
  final Board board;
  final User user;
  final VmsActions actions;
  final ValueChanged<int> onOpen;
  final VoidCallback? onClose;

  @override
  Widget build(BuildContext context) {
    final t = tile;
    final theme = Theme.of(context);
    final stream = board.media.tileStream(t.camera.id);
    final full = board.media.fullStream(t.camera.id);
    final waiting = board.shownWaiting
        .where((a) => a.cameraId == t.camera.id)
        .toList();
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        Row(
          children: [
            Expanded(child: Text(t.name, style: theme.textTheme.titleLarge)),
            if (onClose != null)
              IconButton(
                tooltip: 'Back to what needs attention',
                icon: const Icon(Icons.close),
                onPressed: onClose,
              ),
          ],
        ),
        if (t.camera.group.isNotEmpty)
          Text(
            t.camera.group,
            style: theme.textTheme.bodySmall?.copyWith(
              color: theme.colorScheme.onSurfaceVariant,
            ),
          ),
        const SizedBox(height: 8),
        StateRow(t),
        const SizedBox(height: 16),
        ClipRRect(
          borderRadius: BorderRadius.circular(8),
          child: AspectRatio(
            aspectRatio: 16 / 9,
            child: VideoTile(
              key: ValueKey(t.camera.id),
              tile: t,
              video: stream == null || actions.video == null
                  ? null
                  : actions.video!(context, stream, false),
            ),
          ),
        ),
        const SizedBox(height: 16),
        Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            FilledButton.icon(
              onPressed: () => onOpen(t.camera.id),
              icon: const Icon(Icons.open_in_full),
              label: const Text('Open'),
            ),
            if (full != null && actions.recordings != null)
              OutlinedButton.icon(
                onPressed: () => actions.recordings!(context, t.camera, full),
                icon: const Icon(Icons.history),
                label: const Text('Recordings'),
              ),
          ],
        ),
        if (waiting.isNotEmpty) ...[
          const SizedBox(height: 24),
          Text(
            'Waiting for acknowledgement',
            style: theme.textTheme.titleSmall,
          ),
          const SizedBox(height: 8),
          for (final a in waiting)
            ListTile(
              contentPadding: EdgeInsets.zero,
              leading: Icon(
                alarmKindIcon(a.kind),
                color: StateColors.read(context).alarm,
              ),
              title: Text(alarmKindLabel(a.kind)),
              subtitle: Text(
                '${formatWhen(context, a.started)}'
                '${a.active ? ', still active' : ''}',
              ),
              trailing: user.canAcknowledge
                  ? AckButton(filled: false, onAck: () => board.acknowledge(a))
                  : null,
            ),
        ],
      ],
    );
  }
}
