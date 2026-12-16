import 'package:flutter/gestures.dart' show DragStartBehavior;
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart' show errorText;
import '../api/models.dart';
import 'turned_picture.dart';

/// Draws zones on a still picture from the camera: tap to add corners,
/// drag a corner to move it, drag the small dot in the middle of an edge
/// to add a corner there, and right-click, long-press or Delete to remove
/// one. Returns the zones on Done.
class ZoneEditorDialog extends StatefulWidget {
  const ZoneEditorDialog({
    super.key,
    required this.zones,
    this.picture,
    this.turned = false,
    this.title = 'Analytics zones',
    this.explain = 'Only movement inside the zones counts.',
    this.empty = 'No zones: the whole picture counts.',
  });

  final List<Zone> zones;

  /// Loads the camera's picture; null or a failure draws on a blank area.
  final Future<Uint8List> Function()? picture;

  /// True when the apps show the camera's picture turned: zones are drawn
  /// on it as the camera sends it, and the dialog says so.
  final bool turned;

  /// The dialog's title, what the zones do, and what no zones means.
  final String title, explain, empty;

  @override
  State<ZoneEditorDialog> createState() => _ZoneEditorDialogState();
}

/// How close, in pixels, a press must be to a corner or edge dot to pick
/// it up.
const _grab = 16.0;

/// The server refuses more zones, or more corners in one, than these.
const _maxZones = 8, _maxCorners = 32;

class _ZoneEditorDialogState extends State<ZoneEditorDialog> {
  late final List<List<Offset>> _zones = [
    for (final z in widget.zones) [...z.points],
  ];
  late final List<String> _names = [for (final z in widget.zones) z.name];
  int _current = -1;

  /// The selected corner of the current zone, or -1.
  int _corner = -1;

  /// The corner being dragged, as zone and index.
  (int, int)? _drag;
  Uint8List? _image;
  String? _error;
  bool _loading = false;
  final _focus = FocusNode();

  @override
  void initState() {
    super.initState();
    if (widget.picture != null) _load();
  }

  @override
  void dispose() {
    _focus.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    setState(() => _loading = true);
    try {
      final b = await widget.picture!();
      if (mounted) setState(() => _image = b);
    } catch (e) {
      if (mounted) setState(() => _error = errorText(e));
    } finally {
      if (mounted) setState(() => _loading = false);
    }
  }

  bool _full(int zone) => _zones[zone].length >= _maxCorners;

  void _newZone() => setState(() {
    _zones.add([]);
    _names.add('Zone ${_zones.length}');
    _current = _zones.length - 1;
    _corner = -1;
  });

  static Offset _clamp(Offset p) =>
      Offset(p.dx.clamp(0.0, 1.0), p.dy.clamp(0.0, 1.0));

  /// The corner near [px] (in pixels on a [size] picture), current zone
  /// first, as zone and index.
  (int, int)? _cornerAt(Offset px, Size size) {
    final order = [
      if (_current >= 0) _current,
      for (var i = 0; i < _zones.length; i++)
        if (i != _current) i,
    ];
    for (final z in order) {
      for (var i = 0; i < _zones[z].length; i++) {
        final c = _zones[z][i];
        final at = Offset(c.dx * size.width, c.dy * size.height);
        if ((at - px).distance <= _grab) return (z, i);
      }
    }
    return null;
  }

  /// The edge of the current zone whose middle dot is near [px]: the
  /// index of the corner a new one would follow.
  int? _edgeAt(Offset px, Size size) {
    if (_current < 0) return null;
    final z = _zones[_current];
    if (z.length < 3) return null;
    for (var i = 0; i < z.length; i++) {
      final m = edgeMiddle(z, i);
      final at = Offset(m.dx * size.width, m.dy * size.height);
      if ((at - px).distance <= _grab) return i;
    }
    return null;
  }

  void _tap(Offset px, Size size) {
    _focus.requestFocus();
    final hit = _cornerAt(px, size);
    if (hit != null) {
      setState(() {
        _current = hit.$1;
        _corner = hit.$2;
      });
      return;
    }
    final edge = _edgeAt(px, size);
    if (edge != null) {
      if (_full(_current)) return;
      setState(() {
        _zones[_current].insert(edge + 1, edgeMiddle(_zones[_current], edge));
        _corner = edge + 1;
      });
      return;
    }
    if (_current < 0 || _full(_current)) {
      // With no zone picked, or the picked one full, a tap starts a new
      // zone, but only while the camera can take another.
      if (_zones.length >= _maxZones) return;
      _newZone();
    }
    final p = _clamp(Offset(px.dx / size.width, px.dy / size.height));
    setState(() {
      _zones[_current].add(p);
      _corner = _zones[_current].length - 1;
    });
  }

  void _dragStart(Offset px, Size size) {
    _focus.requestFocus();
    var hit = _cornerAt(px, size);
    if (hit == null) {
      final edge = _edgeAt(px, size);
      if (edge != null && !_full(_current)) {
        _zones[_current].insert(edge + 1, edgeMiddle(_zones[_current], edge));
        hit = (_current, edge + 1);
      }
    }
    if (hit == null) return;
    setState(() {
      _drag = hit;
      _current = hit!.$1;
      _corner = hit.$2;
    });
  }

  void _dragMove(Offset px, Size size) {
    final d = _drag;
    if (d == null) return;
    setState(
      () => _zones[d.$1][d.$2] = _clamp(
        Offset(px.dx / size.width, px.dy / size.height),
      ),
    );
  }

  /// Removes the corner near [px], for a right-click or long press.
  void _removeAt(Offset px, Size size) {
    final hit = _cornerAt(px, size);
    if (hit == null) return;
    setState(() {
      _current = hit.$1;
      _corner = hit.$2;
    });
    _removeCorner();
  }

  /// Removes the selected corner, else the zone's last one.
  void _removeCorner() => setState(() {
    if (_current < 0 || _zones[_current].isEmpty) return;
    final z = _zones[_current];
    final i = _corner >= 0 && _corner < z.length ? _corner : z.length - 1;
    z.removeAt(i);
    _corner = z.isEmpty ? -1 : (i - 1).clamp(0, z.length - 1);
  });

  void _remove() => setState(() {
    if (_current < 0) return;
    _zones.removeAt(_current);
    _names.removeAt(_current);
    _current = _zones.length - 1;
    _corner = -1;
  });

  bool get _valid => _zones.every((z) => z.length >= 3);

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final incomplete = !_valid;
    return AlertDialog(
      title: Text(widget.title),
      scrollable: true,
      content: SizedBox(
        width: 960,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              _zones.isEmpty
                  ? '${widget.empty} Tap the picture to start a zone, then '
                        'tap each corner.'
                  : 'Tap to add a corner. Drag a corner to move it, or the '
                        'small dot in the middle of an edge to add one '
                        'there. Right-click or long-press a corner to remove '
                        'it. ${widget.explain}',
              style: theme.textTheme.bodyMedium,
            ),
            if (widget.turned) ...[
              const SizedBox(height: 4),
              const UnturnedNote(),
            ],
            const SizedBox(height: 12),
            AspectRatio(
              aspectRatio: 16 / 9,
              child: Builder(
                // A dialog measures its content, which LayoutBuilder can't
                // take part in; read the size at each press.
                builder: (area) => KeyboardListener(
                  focusNode: _focus,
                  onKeyEvent: (e) {
                    if (e is KeyDownEvent &&
                        (e.logicalKey == LogicalKeyboardKey.delete ||
                            e.logicalKey == LogicalKeyboardKey.backspace)) {
                      _removeCorner();
                    }
                  },
                  child: GestureDetector(
                    key: const ValueKey('zone-area'),
                    dragStartBehavior: DragStartBehavior.down,
                    onTapUp: (d) => _tap(d.localPosition, area.size!),
                    onSecondaryTapUp: (d) =>
                        _removeAt(d.localPosition, area.size!),
                    onLongPressStart: (d) =>
                        _removeAt(d.localPosition, area.size!),
                    onPanStart: (d) => _dragStart(d.localPosition, area.size!),
                    onPanUpdate: (d) => _dragMove(d.localPosition, area.size!),
                    onPanEnd: (_) => setState(() => _drag = null),
                    child: MouseRegion(
                      cursor: SystemMouseCursors.precise,
                      child: Stack(
                        fit: StackFit.expand,
                        children: [
                          ColoredBox(
                            color: theme.colorScheme.surfaceContainerHighest,
                            child: _image != null
                                ? Image.memory(_image!, fit: BoxFit.fill)
                                : Center(
                                    child: _loading
                                        ? const CircularProgressIndicator()
                                        : Text(
                                            _error == null
                                                ? 'No picture'
                                                : 'No picture from the '
                                                      'camera; zones can '
                                                      'still be drawn',
                                            textAlign: TextAlign.center,
                                          ),
                                  ),
                          ),
                          CustomPaint(
                            painter: ZonePainter(
                              zones: _zones,
                              selected: _current,
                              corner: _corner,
                              color: theme.colorScheme.primary,
                              other: theme.colorScheme.tertiary,
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ),
            ),
            const SizedBox(height: 12),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                for (var i = 0; i < _zones.length; i++)
                  ChoiceChip(
                    label: Text('${_names[i]} (${_zones[i].length} corners)'),
                    selected: i == _current,
                    onSelected: (_) => setState(() {
                      _current = i;
                      _corner = -1;
                    }),
                  ),
              ],
            ),
            const SizedBox(height: 8),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                OutlinedButton.icon(
                  onPressed: _zones.length >= _maxZones ? null : _newZone,
                  icon: const Icon(Icons.add),
                  label: const Text('New zone'),
                ),
                OutlinedButton.icon(
                  key: const ValueKey('remove-corner'),
                  onPressed: _current < 0 || _zones[_current].isEmpty
                      ? null
                      : _removeCorner,
                  icon: const Icon(Icons.remove_circle_outline),
                  label: Text(_corner >= 0 ? 'Remove corner' : 'Undo corner'),
                ),
                OutlinedButton.icon(
                  onPressed: _current < 0 ? null : _remove,
                  icon: const Icon(Icons.delete_outline),
                  label: const Text('Remove zone'),
                ),
              ],
            ),
            if (incomplete) ...[
              const SizedBox(height: 8),
              Text(
                'Each zone needs at least 3 corners.',
                style: TextStyle(color: theme.colorScheme.error),
              ),
            ],
            if (_zones.length >= _maxZones ||
                _current >= 0 && _full(_current)) ...[
              const SizedBox(height: 8),
              Text(
                'A camera takes up to $_maxZones zones of up to '
                '$_maxCorners corners each.',
                style: theme.textTheme.bodySmall,
              ),
            ],
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          onPressed: incomplete
              ? null
              : () => Navigator.pop(context, [
                  for (var i = 0; i < _zones.length; i++)
                    Zone(name: _names[i], points: _zones[i]),
                ]),
          child: const Text('Done'),
        ),
      ],
    );
  }
}

/// The middle of a zone's edge from corner [i] to the next.
Offset edgeMiddle(List<Offset> zone, int i) {
  final a = zone[i], b = zone[(i + 1) % zone.length];
  return Offset((a.dx + b.dx) / 2, (a.dy + b.dy) / 2);
}

/// Paints zones over a picture, with corners as dots.
class ZonePainter extends CustomPainter {
  ZonePainter({
    required this.zones,
    required this.selected,
    required this.color,
    required this.other,
    this.corner = -1,
  });

  final List<List<Offset>> zones;
  final int selected;

  /// The selected corner of the selected zone, drawn larger; -1 for none.
  final int corner;
  final Color color, other;

  @override
  void paint(Canvas canvas, Size size) {
    for (var i = 0; i < zones.length; i++) {
      final c = i == selected ? color : other;
      final pts = [
        for (final p in zones[i]) Offset(p.dx * size.width, p.dy * size.height),
      ];
      if (pts.isEmpty) continue;
      final path = Path()..addPolygon(pts, pts.length >= 3);
      if (pts.length >= 3) {
        canvas.drawPath(path, Paint()..color = c.withValues(alpha: 0.25));
      }
      canvas.drawPath(
        path,
        Paint()
          ..color = c
          ..style = PaintingStyle.stroke
          ..strokeWidth = 2,
      );
      if (i == selected && pts.length >= 3) {
        // Dots in the middle of each edge: drag one to add a corner.
        for (var k = 0; k < pts.length; k++) {
          final a = pts[k], b = pts[(k + 1) % pts.length];
          final m = Offset((a.dx + b.dx) / 2, (a.dy + b.dy) / 2);
          canvas.drawCircle(m, 4, Paint()..color = Colors.white70);
          canvas.drawCircle(
            m,
            4,
            Paint()
              ..color = c
              ..style = PaintingStyle.stroke
              ..strokeWidth = 1.5,
          );
        }
      }
      for (var k = 0; k < pts.length; k++) {
        final big = i == selected && k == corner;
        canvas.drawCircle(pts[k], big ? 9 : 6, Paint()..color = Colors.white);
        canvas.drawCircle(pts[k], big ? 6 : 4, Paint()..color = c);
      }
    }
  }

  @override
  bool shouldRepaint(ZonePainter old) => true;
}
