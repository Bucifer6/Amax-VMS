import 'package:flutter/gestures.dart'
    show
        DeviceGestureSettings,
        DragStartBehavior,
        PanGestureRecognizer,
        kTouchSlop;
import 'package:flutter/semantics.dart' show SemanticsService;
import 'package:material_ui/material_ui.dart';

import '../state/views.dart';
import 'theme.dart';

/// What a change to a layout hands back: the new layout and, for each new
/// tile, the old tiles it came from (see [TileLayout.merge]).
typedef LayoutChanged = void Function(TileLayout layout, List<List<int>> from);

/// A layout drawn large, to join and split its tiles. Lines between tiles
/// are solid and lines inside a merged tile are dotted. Pointing at a
/// line shows what a click does: a solid line joins the tiles either side,
/// with any others it has to take in so every tile stays a rectangle (all
/// of them are shaded first, and the words say how many); a dotted one
/// splits its tile in two there. On a touch screen a tap near a line does
/// the same. Dragging across tiles picks them, and **Join tiles** makes
/// them one. Each tile has a numbered button whose menu joins it with a
/// neighbour or splits it, for the keyboard and screen readers; after a
/// change the keyboard is on the tile that holds the square acted on, and
/// a screen reader says what happened.
///
/// It fills the height it is given, with a line under the drawing that
/// says what a click does. Asked for its height (by [IntrinsicHeight]),
/// it wants [minDrawingHeight] for the drawing and room for that line.
class LayoutCanvas extends StatefulWidget {
  const LayoutCanvas({
    super.key,
    required this.layout,
    required this.onChanged,
    this.tileBuilder,
  });

  final TileLayout layout;
  final LayoutChanged onChanged;

  /// What a tile shows in its middle, such as its camera; null for
  /// nothing.
  final Widget Function(BuildContext context, int index)? tileBuilder;

  /// The drawing itself, without the line of words under it.
  static const drawingKey = ValueKey('layout-canvas-drawing');

  /// The least height the drawing wants, so its tiles stay big enough to
  /// point at in a short window or with large text.
  static const minDrawingHeight = 240.0;

  @override
  State<LayoutCanvas> createState() => _LayoutCanvasState();
}

class _LayoutCanvasState extends State<LayoutCanvas> {
  /// Where the mouse is over the drawing; null when it is elsewhere.
  Offset? _pointer;

  /// The drawing's size when it was last laid out.
  Size? _size;

  /// The squares picked by dragging or tapping, as a rectangle.
  TileRect? _pick;
  ({int row, int col})? _dragFrom;
  Offset? _dragStart, _dragAt;

  /// Round each tile's button, by tile number: to put the keyboard back
  /// on a tile after its menu changes the layout.
  final _buttons = <FocusNode>[];

  TileLayout get _layout => widget.layout;

  @override
  void didUpdateWidget(LayoutCanvas old) {
    super.didUpdateWidget(old);
    if (old.layout != widget.layout) {
      _pick = null;
      _dragFrom = null;
    }
  }

  @override
  void dispose() {
    for (final node in _buttons) {
      node.dispose();
    }
    super.dispose();
  }

  FocusNode _buttonNode(int i) {
    while (_buttons.length <= i) {
      _buttons.add(FocusNode(debugLabel: 'Tile ${_buttons.length + 1}'));
    }
    return _buttons[i];
  }

  /// The line the mouse is on, for a drawing of [size].
  LayoutLine? _lineFor(Size? size) {
    final p = _pointer;
    if (p == null || size == null) return null;
    return _layout.lineAt(size, p);
  }

  /// The tile **Join tiles** makes of the pick: the pick grown to take in
  /// every tile it touches.
  TileRect? get _pickJoined {
    final a = _pick;
    return a == null ? null : _layout.grow(a);
  }

  /// The tiles the pick takes in.
  List<int> get _picked {
    final a = _pickJoined;
    return a == null ? const [] : _layout.tilesIn(a);
  }

  void _apply((TileLayout, List<List<int>>) change) {
    setState(() => _pick = null);
    widget.onChanged(change.$1, change.$2);
  }

  ({int row, int col}) _square(Offset at, Size size) => (
    row: (at.dy / size.height * _layout.rows).floor().clamp(
      0,
      _layout.rows - 1,
    ),
    col: (at.dx / size.width * _layout.cols).floor().clamp(0, _layout.cols - 1),
  );

  TileRect _tileOf(({int row, int col}) sq) =>
      _layout.tiles[_layout.tileAt(sq.row, sq.col)];

  void _tap(Offset at, Size size) {
    final line = _layout.lineAt(size, at);
    if (line != null) return _apply(line.applyTo(_layout));
    final tile = _tileOf(_square(at, size));
    setState(() {
      final a = _pick;
      _pick = a == null
          ? tile
          : a == tile
          ? null
          : a.union(tile);
    });
  }

  void _panStart(Offset at, Size size) {
    _dragStart = _dragAt = at;
    final sq = _square(at, size);
    _dragFrom = sq;
    setState(() => _pick = _tileOf(sq));
  }

  void _panUpdate(Offset at, Size size) {
    _dragAt = at;
    final from = _dragFrom;
    if (from == null) return;
    setState(() => _pick = _tileOf(from).union(_tileOf(_square(at, size))));
  }

  void _panEnd(Size size) {
    final start = _dragStart, end = _dragAt;
    _dragFrom = _dragStart = _dragAt = null;
    // A click that slipped a little is still a click on its line.
    if (start == null || end == null) return;
    if ((end - start).distance >= TileLayout.lineReach) return;
    final line = _layout.lineAt(size, start);
    if (line != null) _apply(line.applyTo(_layout));
  }

  /// Runs a tile menu's [action] on tile [index], and says what it did
  /// for screen readers. From the tile's own button ([refocus]), the
  /// keyboard then goes to the button of the tile that now holds the
  /// tile's first square, as the button it was on may be gone or be
  /// another tile's.
  void _run(int index, _TileAction action, {bool refocus = false}) {
    final before = _layout;
    if (index >= before.tiles.length) return;
    if (!_actionsFor(before, index).contains(action)) return;
    final t = before.tiles[index];
    final change = action.run(before, index);
    _apply(change);
    final after = change.$1;
    final at = after.tileAt(t.row, t.col);
    SemanticsService.sendAnnouncement(
      View.of(context),
      '${action.joins ? 'Tiles joined' : 'Tile split'}. '
      '${tileDescription(at, after.tiles[at])}.',
      Directionality.of(context),
    );
    if (!refocus) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || at >= _buttons.length) return;
      for (final node in _buttons[at].descendants) {
        if (node.canRequestFocus && !node.skipTraversal) {
          node.requestFocus();
          return;
        }
      }
    });
  }

  /// Opens a tile's menu where the pointer is: a right click or a long
  /// press.
  Future<void> _menuAt(Offset local, Offset global, Size size) async {
    final sq = _square(local, size);
    final index = _layout.tileAt(sq.row, sq.col);
    final items = _tileMenuItems(_layout, index);
    if (items.isEmpty) return;
    final overlay = Overlay.of(context).context.findRenderObject() as RenderBox;
    final at = overlay.globalToLocal(global);
    final layout = _layout;
    final action = await showMenu<_TileAction>(
      context: context,
      position: RelativeRect.fromLTRB(
        at.dx,
        at.dy,
        overlay.size.width - at.dx,
        overlay.size.height - at.dy,
      ),
      items: items,
    );
    if (action != null && mounted && _layout == layout) _run(index, action);
  }

  @override
  Widget build(BuildContext context) => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    children: [
      Expanded(
        // Laid out at whatever height it is given; the height only tells
        // IntrinsicHeight the least the drawing wants.
        child: SizedBox(
          height: LayoutCanvas.minDrawingHeight,
          child: ClipRRect(
            borderRadius: BorderRadius.circular(Corners.small),
            child: LayoutBuilder(
              builder: (context, box) => _drawing(context, box.biggest),
            ),
          ),
        ),
      ),
      const SizedBox(height: Space.sm),
      _status(context, _lineFor(_size)),
    ],
  );

  Widget _drawing(BuildContext context, Size size) {
    _size = size;
    final layout = _layout;
    final line = _lineFor(size);
    final ink = _Ink.of(context);
    final w = size.width / layout.cols, h = size.height / layout.rows;
    // Room between a tile's edge and its buttons, so pointing at a line
    // never means pointing at a button.
    final inset = ((w < h ? w : h) / 4).clamp(2.0, TileLayout.lineReach + 2);
    // What a click on the line takes in: every tile a join swallows, and
    // the tile it makes; or the tile a split parts.
    final joined = line?.joinedIn(layout);
    final tiles = _TilesPainter(
      layout: layout,
      ink: ink,
      line: line,
      shaded: line == null
          ? const []
          : joined == null
          ? [line.index]
          : layout.tilesIn(joined),
      joined: joined,
      pick: _pickJoined,
      picked: _picked,
    );
    return MouseRegion(
      key: LayoutCanvas.drawingKey,
      cursor: switch (line?.action) {
        LineAction.join => SystemMouseCursors.click,
        LineAction.split => SystemMouseCursors.precise,
        null => MouseCursor.defer,
      },
      onHover: (e) => setState(() => _pointer = e.localPosition),
      onExit: (_) => setState(() => _pointer = null),
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        // Screen readers use the tiles' buttons instead.
        excludeFromSemantics: true,
        onTapUp: (d) => _tap(d.localPosition, size),
        onSecondaryTapUp: (d) =>
            _menuAt(d.localPosition, d.globalPosition, size),
        onLongPressStart: (d) =>
            _menuAt(d.localPosition, d.globalPosition, size),
        child: RawGestureDetector(
          behavior: HitTestBehavior.opaque,
          excludeFromSemantics: true,
          gestures: {
            PanGestureRecognizer:
                GestureRecognizerFactoryWithHandlers<PanGestureRecognizer>(
                  () => PanGestureRecognizer(debugOwner: this),
                  (pan) => pan
                    // A drag picks from the square the finger went down
                    // on. Inside a dialog that scrolls, it moves as soon
                    // as a scroll would, and so wins the drag: the drawing
                    // never scrolls under a finger picking tiles.
                    ..dragStartBehavior = DragStartBehavior.down
                    ..gestureSettings = _dragSettings(context)
                    ..onStart = ((d) => _panStart(d.localPosition, size))
                    ..onUpdate = ((d) => _panUpdate(d.localPosition, size))
                    ..onEnd = ((_) => _panEnd(size))
                    ..onCancel = (() =>
                        _dragFrom = _dragStart = _dragAt = null),
                ),
          },
          child: CustomPaint(
            painter: tiles,
            foregroundPainter: tiles.lines(),
            child: SizedBox.fromSize(
              size: size,
              child: Stack(
                children: [
                  for (final (i, t) in layout.tiles.indexed)
                    Positioned(
                      left: t.col * w,
                      top: t.row * h,
                      width: t.cols * w,
                      height: t.rows * h,
                      child: Padding(
                        padding: EdgeInsets.all(inset),
                        child: Stack(
                          fit: StackFit.expand,
                          children: [
                            if (widget.tileBuilder case final build?)
                              Center(child: build(context, i)),
                            Align(
                              alignment: Alignment.topLeft,
                              child: FittedBox(
                                fit: BoxFit.scaleDown,
                                alignment: Alignment.topLeft,
                                child: _TileButton(
                                  layout: layout,
                                  index: i,
                                  focusNode: _buttonNode(i),
                                  onAction: (a) => _run(i, a, refocus: true),
                                ),
                              ),
                            ),
                          ],
                        ),
                      ),
                    ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }

  /// How far a finger moves before a drag on the drawing starts: half the
  /// usual touch slop, as a pan's slop is twice it, so a pan starts with
  /// a scroll's. A mouse is not affected.
  static DeviceGestureSettings _dragSettings(BuildContext context) =>
      DeviceGestureSettings(
        touchSlop:
            (MediaQuery.maybeGestureSettingsOf(context)?.touchSlop ??
                kTouchSlop) /
            2,
      );

  /// The line under the drawing: what a click on the line pointed at
  /// does, or what is picked, always with an icon and words.
  Widget _status(BuildContext context, LayoutLine? line) {
    final theme = Theme.of(context);
    final states = StateColors.read(context);
    final picked = _picked;
    // A line is only pointed at by a mouse or pen hovering, so it says
    // click; a finger taps a line without pointing at it first. A join is
    // not a state, so it takes the theme's own colour, not a state colour.
    final (icon, colour, words) = switch (line) {
      LayoutLine(joins: true) => (
        Icons.call_merge,
        theme.colorScheme.primary,
        'Click to join these '
            '${_layout.tilesIn(line.joinedIn(_layout)!).length} tiles.',
      ),
      LayoutLine() => (
        Icons.call_split,
        states.selected,
        'Click to split this tile here.',
      ),
      null when picked.length > 1 => (
        Icons.select_all,
        states.selected,
        '${picked.length} tiles picked.',
      ),
      null when picked.length == 1 => (
        Icons.highlight_alt,
        states.selected,
        'Tile ${picked.single + 1} picked. Pick another to join the tiles '
            'between.',
      ),
      null => (
        Icons.ads_click,
        theme.colorScheme.onSurfaceVariant,
        '${touchFirst(context) ? 'Tap' : 'Point at'} a line to join or '
            'split tiles. '
            'Drag across tiles to join several.',
      ),
    };
    final message = Row(
      children: [
        Icon(icon, size: 20, color: colour),
        const SizedBox(width: Space.sm),
        Expanded(child: Text(words, style: theme.textTheme.bodyMedium)),
      ],
    );
    final pick = _pick;
    final buttons = [
      if (picked.length > 1 && pick != null)
        OutlinedButton.icon(
          onPressed: () => _apply(_layout.merge(pick)),
          icon: const Icon(Icons.call_merge),
          label: const Text('Join tiles'),
        ),
      if (pick != null)
        TextButton(
          onPressed: () => setState(() => _pick = null),
          child: const Text('Clear pick'),
        ),
    ];
    return ConstrainedBox(
      constraints: BoxConstraints(minHeight: minTarget(context) + Space.sm),
      child: buttons.isEmpty
          ? message
          : largeText(context)
          ? Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                message,
                const SizedBox(height: Space.xs),
                Wrap(
                  spacing: Space.sm,
                  runSpacing: Space.xs,
                  children: buttons,
                ),
              ],
            )
          : Row(
              children: [
                Expanded(child: message),
                for (final b in buttons) ...[
                  const SizedBox(width: Space.sm),
                  b,
                ],
              ],
            ),
    );
  }
}

/// How a screen reader names a tile of the drawing: "Tile 3, 2 by 2
/// squares", across then down.
String tileDescription(int index, TileRect t) => t.rows == 1 && t.cols == 1
    ? 'Tile ${index + 1}, 1 square'
    : 'Tile ${index + 1}, ${t.cols} by ${t.rows} squares';

/// What a tile's menu does.
enum _TileAction {
  joinRight('Join with the tile to the right', AxisDirection.right),
  joinBelow('Join with the tile below', AxisDirection.down),
  joinLeft('Join with the tile to the left', AxisDirection.left),
  joinAbove('Join with the tile above', AxisDirection.up),
  splitSideBySide('Split side by side'),
  splitAbove('Split one above the other'),
  splitAll('Split into single squares');

  const _TileAction(this.label, [this.side]);
  final String label;

  /// For a join, the side the other tile is on; null for a split.
  final AxisDirection? side;

  bool get joins => side != null;

  (TileLayout, List<List<int>>) run(TileLayout l, int i) {
    final t = l.tiles[i];
    if (side case final side?) return l.join(i, l.beside(i, side));
    return switch (this) {
      splitSideBySide => l.splitLine(i, Axis.vertical, t.col + t.cols ~/ 2),
      splitAbove => l.splitLine(i, Axis.horizontal, t.row + t.rows ~/ 2),
      _ => l.split(i),
    };
  }

  /// What the menu of tile [i] of [l] says. A join that has to take in
  /// more than the two tiles, so every tile stays a rectangle, says how
  /// many more.
  String labelFor(TileLayout l, int i) {
    final side = this.side;
    if (side == null) return label;
    final two = l.tiles[i].union(l.tiles[l.beside(i, side)]);
    final more = l.tilesIn(l.grow(two)).length - 2;
    return switch (more) {
      < 1 => label,
      1 => '$label and 1 more tile',
      _ => '$label and $more more tiles',
    };
  }
}

/// What tile [i]'s menu offers: joining with each neighbour there is,
/// then the splits a merged tile has.
List<_TileAction> _actionsFor(TileLayout l, int i) {
  final t = l.tiles[i];
  return [
    for (final action in _TileAction.values)
      if (action.side case final side? when l.beside(i, side) >= 0) action,
    if (t.cols > 1) _TileAction.splitSideBySide,
    if (t.rows > 1) _TileAction.splitAbove,
    if (t.cols > 1 || t.rows > 1) _TileAction.splitAll,
  ];
}

/// The menu of tile [i]: the same from its button and from a right click
/// or long press on the tile.
List<PopupMenuEntry<_TileAction>> _tileMenuItems(TileLayout l, int i) {
  final actions = _actionsFor(l, i);
  final joins = actions.where((a) => a.joins);
  final splits = actions.where((a) => !a.joins);
  return [
    for (final a in joins)
      PopupMenuItem(value: a, child: Text(a.labelFor(l, i))),
    if (joins.isNotEmpty && splits.isNotEmpty) const PopupMenuDivider(),
    for (final a in splits) PopupMenuItem(value: a, child: Text(a.label)),
  ];
}

/// A tile's number, as a button that opens its menu. It is how the
/// keyboard and screen readers reach each tile; a white ring shows which
/// one has the keyboard.
class _TileButton extends StatefulWidget {
  const _TileButton({
    required this.layout,
    required this.index,
    required this.focusNode,
    required this.onAction,
  });

  final TileLayout layout;
  final int index;

  /// Round the button, never focused itself: the button inside it is.
  final FocusNode focusNode;
  final ValueChanged<_TileAction> onAction;

  @override
  State<_TileButton> createState() => _TileButtonState();
}

class _TileButtonState extends State<_TileButton> {
  bool _focused = false;

  @override
  Widget build(BuildContext context) {
    final i = widget.index;
    final tile = widget.layout.tiles[i];
    final ring =
        _focused &&
        FocusManager.instance.highlightMode == FocusHighlightMode.traditional;
    final target = minTarget(context);
    final label = Theme.of(context).textTheme.labelLarge
        ?.copyWith(color: VideoColors.text);
    return Semantics(
      container: true,
      label: tileDescription(i, tile),
      child: Focus(
        focusNode: widget.focusNode,
        canRequestFocus: false,
        skipTraversal: true,
        onFocusChange: (on) => setState(() => _focused = on),
        child: PopupMenuButton<_TileAction>(
          tooltip: 'Join or split tile ${i + 1}',
          enabled: _actionsFor(widget.layout, i).isNotEmpty,
          onSelected: widget.onAction,
          itemBuilder: (_) => _tileMenuItems(widget.layout, i),
          child: ConstrainedBox(
            constraints: BoxConstraints(minWidth: target, minHeight: target),
            child: DecoratedBox(
              decoration: ShapeDecoration(
                color: VideoColors.panel,
                shape: StadiumBorder(
                  side: BorderSide(
                    color: ring ? VideoColors.text : Colors.white38,
                    width: ring ? 2 : 1,
                  ),
                ),
              ),
              child: Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: Space.sm,
                  vertical: Space.xxs,
                ),
                // The label above says it in words.
                child: ExcludeSemantics(
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Text('${i + 1}', style: label),
                      const Icon(
                        Icons.expand_more,
                        size: 16,
                        color: VideoColors.text,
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

/// The drawing's colours. It is dark in every theme, like video, so in a
/// light theme it takes the colours made for dark backgrounds.
class _Ink {
  const _Ink({required this.join, required this.split, required this.pick});

  /// The line a click takes away, the tiles it joins, and the tile they
  /// make.
  final Color join;

  /// The line a click adds, across the tile it splits.
  final Color split;

  /// Tiles picked by dragging.
  final Color pick;

  factory _Ink.of(BuildContext context) {
    final states = Theme.of(context).brightness == Brightness.dark
        ? StateColors.read(context)
        : StateColors.video;
    return _Ink(
      // A lighter shade of the pick colour: a join is an edit, not a
      // state, so it never takes a state colour such as a fault's.
      join: Color.lerp(states.selected, VideoColors.text, 0.5)!,
      split: states.selected,
      pick: states.selected,
    );
  }

  @override
  bool operator ==(Object other) =>
      other is _Ink &&
      other.join == join &&
      other.split == split &&
      other.pick == pick;

  @override
  int get hashCode => Object.hash(join, split, pick);
}

/// Paints the tiles behind their buttons and, as [lines], the lines in
/// front of them.
class _TilesPainter extends CustomPainter {
  _TilesPainter({
    required this.layout,
    required this.ink,
    required this.line,
    required this.shaded,
    required this.joined,
    required this.pick,
    required this.picked,
    this.front = false,
  });

  final TileLayout layout;
  final _Ink ink;

  /// The line under the pointer, and the tiles a click on it takes in.
  final LayoutLine? line;
  final List<int> shaded;

  /// For a join line, the tile a click makes.
  final TileRect? joined;

  /// The tile the pick makes, and the tiles in it.
  final TileRect? pick;
  final List<int> picked;
  final bool front;

  static const _solid = Color(0xB3FFFFFF);
  static const _dotted = Color(0x73FFFFFF);

  _TilesPainter lines() => _TilesPainter(
    layout: layout,
    ink: ink,
    line: line,
    shaded: shaded,
    joined: joined,
    pick: pick,
    picked: picked,
    front: true,
  );

  @override
  void paint(Canvas canvas, Size size) {
    final w = size.width / layout.cols, h = size.height / layout.rows;
    Rect rectOf(TileRect t) =>
        Rect.fromLTWH(t.col * w, t.row * h, t.cols * w, t.rows * h);
    void outline(TileRect t, Color colour) => canvas.drawRect(
      rectOf(t).deflate(1.5),
      Paint()
        ..color = colour
        ..style = PaintingStyle.stroke
        ..strokeWidth = 2.5,
    );
    if (!front) {
      canvas.drawRect(
        Offset.zero & size,
        Paint()..color = VideoColors.backdrop,
      );
      final lineInk = line?.joins == true ? ink.join : ink.split;
      for (final (i, t) in layout.tiles.indexed) {
        final r = rectOf(t).deflate(1);
        canvas.drawRect(r, Paint()..color = VideoColors.emptyTile);
        final tint = shaded.contains(i)
            ? lineInk.withValues(alpha: 0.18)
            : picked.contains(i)
            ? ink.pick.withValues(alpha: 0.22)
            : null;
        if (tint != null) canvas.drawRect(r, Paint()..color = tint);
      }
      return;
    }
    // Solid lines between tiles: each tile's right and bottom edges
    // inside the grid, and a frame round it all.
    final solid = Paint()
      ..color = _solid
      ..strokeWidth = 1.5;
    for (final t in layout.tiles) {
      final r = rectOf(t);
      if (t.right < layout.cols) {
        canvas.drawLine(r.topRight, r.bottomRight, solid);
      }
      if (t.bottom < layout.rows) {
        canvas.drawLine(r.bottomLeft, r.bottomRight, solid);
      }
    }
    canvas.drawRect(
      (Offset.zero & size).deflate(0.75),
      Paint()
        ..color = _solid
        ..style = PaintingStyle.stroke
        ..strokeWidth = 1.5,
    );
    // Dotted lines inside merged tiles, where they could be split.
    final dots = Paint()..color = _dotted;
    for (final t in layout.tiles) {
      for (var k = t.col + 1; k < t.right; k++) {
        _dots(
          canvas,
          Offset(k * w, t.row * h),
          Offset(k * w, t.bottom * h),
          dots,
        );
      }
      for (var k = t.row + 1; k < t.bottom; k++) {
        _dots(
          canvas,
          Offset(t.col * w, k * h),
          Offset(t.right * w, k * h),
          dots,
        );
      }
    }
    if (pick case final p?) outline(p, ink.pick);
    // The tile a join makes, round every tile it takes in.
    if (joined case final j?) outline(j, ink.join);
    final l = line;
    if (l != null) {
      // Short of the ends, so the line stays inside its tiles.
      final seg = l.segment;
      final along = seg.bottomRight - seg.topLeft;
      final cut = along.distance > 12
          ? along / along.distance * 4
          : Offset.zero;
      final a = seg.topLeft + cut, b = seg.bottomRight - cut;
      canvas.drawLine(
        a,
        b,
        Paint()
          ..color = Colors.black54
          ..strokeWidth = 8
          ..strokeCap = StrokeCap.round,
      );
      canvas.drawLine(
        a,
        b,
        Paint()
          ..color = l.joins ? ink.join : ink.split
          ..strokeWidth = 4
          ..strokeCap = StrokeCap.round,
      );
    }
  }

  /// Dots every 6 px from [a] to [b], leaving the ends clear.
  static void _dots(Canvas canvas, Offset a, Offset b, Paint paint) {
    final d = b - a;
    final length = d.distance;
    if (length <= 12) return;
    for (var t = 6.0; t < length - 3; t += 6) {
      canvas.drawCircle(a + d * (t / length), 1, paint);
    }
  }

  @override
  bool shouldRepaint(_TilesPainter old) =>
      old.layout != layout ||
      old.ink != ink ||
      old.line != line ||
      old.joined != joined ||
      old.pick != pick ||
      old.front != front ||
      !_sameList(old.shaded, shaded) ||
      !_sameList(old.picked, picked);

  static bool _sameList(List<int> a, List<int> b) {
    if (a.length != b.length) return false;
    for (var i = 0; i < a.length; i++) {
      if (a[i] != b[i]) return false;
    }
    return true;
  }
}

/// Fewer and more buttons round a number of grid columns or rows, from 1
/// to [TileLayout.maxSide].
class GridStepper extends StatelessWidget {
  const GridStepper({
    super.key,
    required this.label,
    required this.value,
    required this.onChanged,
  });

  /// "Columns" or "Rows".
  final String label;
  final int value;
  final ValueChanged<int> onChanged;

  @override
  Widget build(BuildContext context) => Row(
    mainAxisSize: MainAxisSize.min,
    children: [
      Semantics(
        label: '$label: $value',
        excludeSemantics: true,
        child: Text(label),
      ),
      IconButton(
        tooltip: 'Fewer ${label.toLowerCase()}',
        onPressed: value > 1 ? () => onChanged(value - 1) : null,
        icon: const Icon(Icons.remove),
      ),
      ExcludeSemantics(
        child: ConstrainedBox(
          constraints: const BoxConstraints(minWidth: 20),
          child: Text('$value', textAlign: TextAlign.center),
        ),
      ),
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
