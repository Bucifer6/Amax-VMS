import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../screens/maps.dart' show DeviceMarker;
import '../state/board.dart';
import '../state/views.dart';
import 'map_symbols.dart';
import 'theme.dart';
import 'widgets.dart';

/// Loads action buttons and points once for every tile, again after a
/// while, so icons know their names and first states.
class _Catalogue {
  static Future<List<ActionButton>>? _buttons;
  static Future<List<Point>>? _points;
  static DateTime _at = DateTime.fromMillisecondsSinceEpoch(0);
  static Object? _for;

  static void _fresh(Object key) {
    if (!identical(_for, key) ||
        DateTime.now().difference(_at) > const Duration(minutes: 2)) {
      _for = key;
      _at = DateTime.now();
      _buttons = null;
      _points = null;
    }
  }

  static Future<List<ActionButton>> buttons(ActionSource s) {
    _fresh(s);
    return _buttons ??= s.buttons().catchError((_) => <ActionButton>[]);
  }

  static Future<List<Point>> points(MapSource s) {
    _fresh(s);
    return _points ??= s.points().catchError((_) => <Point>[]);
  }

  /// Forgets what was loaded, as after adding an item.
  static void reset() => _at = DateTime.fromMillisecondsSinceEpoch(0);
}

/// Action buttons and input icons placed over a tile. While [placing],
/// they can be dragged and removed, and a bar adds more.
class TileItemsLayer extends StatefulWidget {
  const TileItemsLayer({
    super.key,
    required this.views,
    required this.cell,
    required this.board,
    required this.user,
    required this.actions,
    this.points,
    this.cameraId = 0,
  });

  final Views views;
  final int cell;
  final Board board;
  final User user;
  final VmsActions actions;

  /// Where points (inputs and devices) come from; null offers none.
  final MapSource? points;

  /// The camera the tile shows, passed with button presses.
  final int cameraId;

  @override
  State<TileItemsLayer> createState() => _TileItemsLayerState();
}

class _TileItemsLayerState extends State<TileItemsLayer> {
  List<ActionButton> _buttons = const [];
  List<Point> _points = const [];
  late int _resync = widget.board.resyncVersion;

  @override
  void initState() {
    super.initState();
    widget.board.addListener(_onBoard);
    _load();
  }

  @override
  void didUpdateWidget(TileItemsLayer old) {
    super.didUpdateWidget(old);
    if (old.board != widget.board) {
      old.board.removeListener(_onBoard);
      widget.board.addListener(_onBoard);
    }
  }

  @override
  void dispose() {
    widget.board.removeListener(_onBoard);
    super.dispose();
  }

  /// Reads points again after live events missed some, as their states
  /// may have changed unseen.
  void _onBoard() {
    if (widget.board.resyncVersion == _resync) return;
    _resync = widget.board.resyncVersion;
    _Catalogue.reset();
    _load();
  }

  Future<void> _load() async {
    final b = widget.actions.buttons;
    final p = widget.points;
    final got = await Future.wait([
      b == null ? Future.value(<ActionButton>[]) : _Catalogue.buttons(b),
      p == null ? Future.value(<Point>[]) : _Catalogue.points(p),
    ]);
    if (!mounted) return;
    setState(() {
      _buttons = got[0] as List<ActionButton>;
      _points = got[1] as List<Point>;
    });
  }

  bool get _placing => widget.views.placingItems == widget.cell;

  List<TileItem> get _items =>
      widget.views.current.items[widget.cell] ?? const [];

  Point? _point(int id) =>
      widget.board.pointUpdates[id] ??
      _points.where((p) => p.id == id).firstOrNull;

  ActionButton? _button(int id) =>
      _buttons.where((b) => b.id == id).firstOrNull;

  @override
  Widget build(BuildContext context) {
    final items = _items;
    if (items.isEmpty && !_placing) return const SizedBox.shrink();
    return LayoutBuilder(
      builder: (context, box) {
        final w = box.maxWidth, h = box.maxHeight;
        return Stack(
          fit: StackFit.expand,
          clipBehavior: Clip.hardEdge,
          children: [
            if (_placing)
              IgnorePointer(
                child: DecoratedBox(
                  decoration: BoxDecoration(
                    border: Border.all(
                      color: Theme.of(context).colorScheme.tertiary,
                      width: 3,
                    ),
                  ),
                ),
              ),
            for (final (i, item) in items.indexed)
              Positioned(
                left: item.x * w,
                top: item.y * h,
                child: FractionalTranslation(
                  translation: const Offset(-0.5, -0.5),
                  child: _item(context, i, item, w, h),
                ),
              ),
            if (_placing)
              Positioned(
                bottom: 8,
                left: 0,
                right: 0,
                child: Center(child: _bar(context)),
              ),
          ],
        );
      },
    );
  }

  Widget _item(BuildContext context, int i, TileItem item, double w, double h) {
    final Widget body;
    if (item.kind == TileItem.button) {
      final b = _button(item.id);
      final name = item.label.isNotEmpty ? item.label : b?.name ?? 'Button';
      final canPress = widget.user.canAcknowledge && !_placing;
      body = FilledButton.icon(
        key: ValueKey('tile-button-${item.id}'),
        style: FilledButton.styleFrom(
          backgroundColor: AmaxBrand.navy.withValues(alpha: 0.88),
          foregroundColor: Colors.white,
          disabledBackgroundColor: AmaxBrand.navy.withValues(alpha: 0.7),
          disabledForegroundColor: Colors.white70,
          visualDensity: compactDensity(context),
        ),
        onPressed: _placing
            ? () {}
            : canPress
            ? () => _press(item, name)
            : null,
        icon: const Icon(Icons.touch_app, size: 16),
        label: Text(name),
      );
    } else {
      final p = _point(item.id);
      final name = item.label.isNotEmpty ? item.label : p?.name ?? 'Input';
      body = DeviceMarker(
        key: ValueKey('tile-point-${item.id}'),
        device: MapDevice(
          x: item.x,
          y: item.y,
          icon: item.icon.isNotEmpty ? item.icon : p?.kind ?? 'other',
          label: name,
          pointId: item.id,
        ),
        name: name,
        state: p?.state ?? 'normal',
        onTap: _placing ? () {} : () => _showPoint(context, item, p, name),
      );
    }
    if (!_placing) return body;
    return GestureDetector(
      onPanUpdate: (d) {
        final now = _items[i];
        widget.views.setItem(
          widget.cell,
          i,
          now.moved(now.x + d.delta.dx / w, now.y + d.delta.dy / h),
          save: false,
        );
      },
      onPanEnd: (_) => widget.views.saveItems(),
      child: Stack(
        clipBehavior: Clip.none,
        children: [
          MouseRegion(cursor: SystemMouseCursors.move, child: body),
          // Centred just inside the item's corner, 24 px for a mouse and
          // 48 for a finger.
          Positioned(
            right: 2 - minTarget(context) / 2,
            top: 2 - minTarget(context) / 2,
            child: IconButton.filled(
              tooltip: 'Remove from the tile',
              iconSize: 14,
              visualDensity: compactDensity(context),
              constraints: BoxConstraints.tightFor(
                width: minTarget(context),
                height: minTarget(context),
              ),
              padding: EdgeInsets.zero,
              onPressed: () => widget.views.setItem(widget.cell, i, null),
              icon: const Icon(Icons.close),
            ),
          ),
        ],
      ),
    );
  }

  Widget _bar(BuildContext context) => Material(
    elevation: 3,
    borderRadius: BorderRadius.circular(20),
    color: Theme.of(context).colorScheme.surfaceContainerHighest,
    child: Padding(
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
      child: Wrap(
        crossAxisAlignment: WrapCrossAlignment.center,
        spacing: 4,
        children: [
          if (widget.actions.buttons != null)
            TextButton.icon(
              onPressed: () => _addButton(context),
              icon: const Icon(Icons.touch_app_outlined, size: 18),
              label: const Text('Add button'),
            ),
          if (widget.points != null)
            TextButton.icon(
              onPressed: () => _addPoint(context),
              icon: const Icon(Icons.sensors, size: 18),
              label: const Text('Add input icon'),
            ),
          FilledButton(
            onPressed: () => widget.views.placeItems(null),
            child: const Text('Done'),
          ),
        ],
      ),
    ),
  );

  Future<void> _press(TileItem item, String name) async {
    final messenger = ScaffoldMessenger.of(context);
    try {
      await widget.actions.buttons!.pressButton(
        item.id,
        cameraId: widget.cameraId,
      );
      messenger.showSnackBar(SnackBar(content: Text('Done: $name')));
    } catch (e) {
      messenger.showSnackBar(SnackBar(content: Text(errorText(e))));
    }
  }

  // New items go a little apart, so they don't land on each other.
  (double, double) get _spot {
    final n = _items.length;
    return (0.2 + (n % 4) * 0.2, 0.3 + (n ~/ 4 % 3) * 0.2);
  }

  Future<void> _addButton(BuildContext context) async {
    _Catalogue.reset();
    final list = await _Catalogue.buttons(widget.actions.buttons!);
    if (!context.mounted) return;
    final picked = await _pick<ActionButton>(
      context,
      title: 'Add an action button',
      empty:
          'No action buttons yet. An admin adds them in Settings > Rules, '
          'with the event “An operator presses its button”.',
      items: list,
      name: (b) => b.name,
      icon: (_) => Icons.touch_app_outlined,
    );
    if (picked == null) return;
    setState(() => _buttons = list);
    final (x, y) = _spot;
    widget.views.addItem(
      widget.cell,
      TileItem(kind: TileItem.button, id: picked.id, x: x, y: y),
    );
  }

  Future<void> _addPoint(BuildContext context) async {
    _Catalogue.reset();
    final list = await _Catalogue.points(widget.points!);
    if (!context.mounted) return;
    final picked = await _pick<Point>(
      context,
      title: 'Add an input icon',
      empty:
          'No inputs yet. Inputs and devices come from integrations '
          '(alarm panels, I/O units such as MOXA) and virtual inputs, in '
          'Settings > Integrations.',
      items: list,
      name: (p) => p.name.isEmpty ? p.key : p.name,
      icon: (p) => mapSymbol(p.kind).$2,
    );
    if (picked == null) return;
    setState(() => _points = list);
    final (x, y) = _spot;
    widget.views.addItem(
      widget.cell,
      TileItem(kind: TileItem.point, id: picked.id, x: x, y: y),
    );
  }

  Future<T?> _pick<T>(
    BuildContext context, {
    required String title,
    required String empty,
    required List<T> items,
    required String Function(T) name,
    required IconData Function(T) icon,
  }) => showDialog<T>(
    context: context,
    builder: (context) => AlertDialog(
      title: Text(title),
      content: SizedBox(
        width: 400,
        child: items.isEmpty
            ? Text(empty)
            : ListView(
                shrinkWrap: true,
                children: [
                  for (final t in items)
                    ListTile(
                      leading: Icon(icon(t)),
                      title: Text(name(t)),
                      onTap: () => Navigator.pop(context, t),
                    ),
                ],
              ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
      ],
    ),
  );

  Future<void> _showPoint(
    BuildContext context,
    TileItem item,
    Point? p,
    String name,
  ) async {
    final state = switch (p?.state) {
      'active' => 'Active',
      'fault' => 'Fault',
      null => 'Unknown',
      _ => 'Normal',
    };
    final cams = p?.cameras ?? const <int>[];
    await showDialog<void>(
      context: context,
      builder: (context) => AlertDialog(
        icon: Icon(
          mapSymbol(item.icon.isNotEmpty ? item.icon : p?.kind ?? '').$2,
        ),
        title: Text(name),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              state,
              style: TextStyle(
                fontWeight: FontWeight.w700,
                color: p?.active == true
                    ? StateColors.read(context).alarm
                    : p?.fault == true
                    ? faultColor(context)
                    : null,
              ),
            ),
            if (p != null) Text(pointKinds[p.kind]?.$1 ?? p.kind),
            if (p?.text.isNotEmpty == true) Text(p!.text),
            if (p?.changed != null)
              Text('Changed ${formatWhen(context, p!.changed!)}'),
            if (cams.isNotEmpty)
              Text(
                'Cameras: ${cams.map((c) => widget.board.tile(c)?.name ?? 'Camera $c').join(', ')}',
              ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context),
            child: const Text('Close'),
          ),
        ],
      ),
    );
  }
}
