import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../state/board.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import 'cameras.dart';

/// Every camera as one cell of a honeycomb, coloured by what needs
/// attention, so an operator sees the whole site at a glance. Pointing at a
/// cell previews its live video; selecting it opens it.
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

  /// True when there is room for the preview panel.
  final bool wide;

  @override
  State<FocusPage> createState() => _FocusPageState();
}

class _FocusPageState extends State<FocusPage> {
  int? _hovered;
  int? _selected;

  void _open(int id) =>
      openCamera(context, widget.board, widget.user, widget.actions, id);

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: widget.board,
      builder: (context, _) {
        final tiles = widget.board.tiles;
        if (tiles.isEmpty) {
          return const EmptyState(
            icon: Icons.hexagon_outlined,
            title: 'No cameras yet',
            message: 'Cameras appear here once an admin adds them.',
          );
        }
        final focus = _hovered ?? _selected;
        final previewed = focus == null ? null : widget.board.tile(focus);
        final map = Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            _Legend(tiles),
            const Divider(height: 1),
            Expanded(
              child: Honeycomb(
                tiles: tiles,
                selected: _selected,
                onHover: widget.wide
                    ? (id) => setState(() => _hovered = id)
                    : null,
                onTap: (id) =>
                    widget.wide ? setState(() => _selected = id) : _open(id),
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
              width: 360,
              child: _Preview(
                tile: previewed,
                board: widget.board,
                user: widget.user,
                actions: widget.actions,
                onOpen: _open,
              ),
            ),
          ],
        );
      },
    );
  }
}

class _Legend extends StatelessWidget {
  const _Legend(this.tiles);

  final List<CameraTile> tiles;

  @override
  Widget build(BuildContext context) {
    int count(Attention a) => tiles.where((t) => t.attention == a).length;
    final shown = [
      Attention.alarm,
      Attention.motion,
      Attention.offline,
      Attention.normal,
    ];
    return Padding(
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
      child: Wrap(
        spacing: 24,
        runSpacing: 8,
        children: [
          for (final a in shown)
            Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                StateLabel(a),
                const SizedBox(width: 4),
                Text(
                  '${count(a)}',
                  style: Theme.of(context).textTheme.labelMedium?.copyWith(
                    fontFeatures: const [FontFeature.tabularFigures()],
                    fontWeight: FontWeight.w600,
                  ),
                ),
              ],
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
  static const radius = 64.0;
  static const gap = 4.0;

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
        final height = (rows - 1) * stepY + h + 32;
        return SingleChildScrollView(
          child: SizedBox(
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
                    top: 16 + (i ~/ perRow) * stepY,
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
    final strong = a == Attention.alarm || a == Attention.motion;
    final fill = strong ? colors.of(a) : scheme.surfaceContainerHigh;
    // Dark text on light fills, light text on dark ones.
    final ink = strong ? readableOn(fill) : scheme.onSurface;
    final iconColor = strong ? ink : colors.of(a);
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
                edge: selected ? scheme.primary : scheme.outlineVariant,
                // Half the stroke is clipped away at the edge.
                edgeWidth: selected ? 6 : 2,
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
                      Icon(attentionIcon(a), color: iconColor, size: 24),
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
                            ?.copyWith(color: ink),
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

class _Preview extends StatelessWidget {
  const _Preview({
    required this.tile,
    required this.board,
    required this.user,
    required this.actions,
    required this.onOpen,
  });

  final CameraTile? tile;
  final Board board;
  final User user;
  final VmsActions actions;
  final ValueChanged<int> onOpen;

  @override
  Widget build(BuildContext context) {
    final t = tile;
    final theme = Theme.of(context);
    if (t == null) {
      return const EmptyState(
        icon: Icons.ads_click,
        title: 'Point at a camera to preview it',
        message: 'Select one to keep it here, with its alarms.',
      );
    }
    final stream = board.media.tileStream(t.camera.id);
    final full = board.media.fullStream(t.camera.id);
    final waiting = board.unacknowledged
        .where((a) => a.cameraId == t.camera.id)
        .toList();
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        Text(t.name, style: theme.textTheme.titleLarge),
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
