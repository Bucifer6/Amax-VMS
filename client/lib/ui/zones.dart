import 'package:flutter/gestures.dart' show DragStartBehavior;
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart' show errorText;
import '../api/models.dart';
import 'turned_picture.dart';

/// Draws zones on a still picture from the camera: tap to add corners,
/// drag a corner to move it, drag the small dot in the middle of an edge
/// to add a corner there, and right-click, long-press or Delete to remove
/// one. Zoom in for fine corners; zoomed in, a drag that misses a corner
/// moves the picture. Returns the zones on Done; with [ignore], a
/// [ZoneSet] of the zones and the areas to ignore.
class ZoneEditorDialog extends StatefulWidget {
  const ZoneEditorDialog({
    super.key,
    required this.zones,
    this.picture,
    this.turned = false,
    this.title = 'Analytics zones',
    this.explain = 'Only movement inside the zones counts.',
    this.empty = 'No zones: the whole picture counts.',
    this.ignore,
  });

  final List<Zone> zones;

  /// Areas to ignore, for motion zones; null offers none. With them, the
  /// dialog offers "Whole picture", "Clear all" and "Add area to
  /// ignore", hatches each area to ignore and labels it "Ignored", and
  /// returns a [ZoneSet].
  final List<Zone>? ignore;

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

/// The zone editor's zoom: from the whole picture to 4 times, by 1.5
/// times a step.
const _maxZoom = 4.0, _zoomStep = 1.5;

class _ZoneEditorDialogState extends State<ZoneEditorDialog> {
  late final List<List<Offset>> _zones = [
    for (final z in widget.zones) [...z.points],
    for (final z in widget.ignore ?? const <Zone>[]) [...z.points],
  ];
  late final List<String> _names = [
    for (final z in widget.zones) z.name,
    for (final z in widget.ignore ?? const <Zone>[]) z.name,
  ];

  /// Whether each of [_zones] is an area to ignore.
  late final List<bool> _ignored = [
    for (final _ in widget.zones) false,
    for (final _ in widget.ignore ?? const <Zone>[]) true,
  ];
  int _current = -1;

  /// The selected corner of the current zone, or -1.
  int _corner = -1;

  /// The corner being dragged, as zone and index.
  (int, int)? _drag;

  /// How far the picture is zoomed (1 shows it whole), and where its top
  /// left is in the drawing area, in pixels (0 or less).
  double _zoom = 1;
  Offset _pan = Offset.zero;

  /// True while a drag moves the zoomed picture rather than a corner.
  bool _panning = false;
  final _area = GlobalKey();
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

  /// How many zones, or areas to ignore, there are.
  int _count(bool ignored) => _ignored.where((i) => i == ignored).length;

  /// Whether another zone, or area to ignore, can be added.
  bool _canAdd(bool ignored) => _count(ignored) < _maxZones;

  /// A press at [px] in the drawing area, as pixels on the picture at its
  /// whole size, the size every other step works in.
  Offset _onPicture(Offset px) => (px - _pan) / _zoom;

  /// How close a press must be, on the picture at its whole size, to a
  /// corner or edge dot: the same on screen at any zoom.
  double get _reach => _grab / _zoom;

  /// Keeps the zoomed picture covering the drawing area.
  Offset _clampPan(Offset p, Size size) => Offset(
    p.dx.clamp(size.width * (1 - _zoom), 0.0),
    p.dy.clamp(size.height * (1 - _zoom), 0.0),
  );

  /// Zooms by [factor] about the middle of the drawing area; to 1 when
  /// [fit].
  void _zoomBy(double factor, {bool fit = false}) {
    final size = _area.currentContext?.size;
    if (size == null) return;
    setState(() {
      final old = _zoom;
      _zoom = fit ? 1 : (_zoom * factor).clamp(1.0, _maxZoom);
      final mid = size.center(Offset.zero);
      _pan = _clampPan(mid - (mid - _pan) * (_zoom / old), size);
    });
  }

  void _newZone({bool ignored = false}) => setState(() {
    _zones.add([]);
    _names.add(
      ignored ? 'Ignored ${_count(true) + 1}' : 'Zone ${_count(false) + 1}',
    );
    _ignored.add(ignored);
    _current = _zones.length - 1;
    _corner = -1;
  });

  /// Removes every zone (or with [all], every area to ignore too), so
  /// the whole picture counts.
  void _clear({bool all = false}) => setState(() {
    for (var i = _zones.length - 1; i >= 0; i--) {
      if (all || !_ignored[i]) {
        _zones.removeAt(i);
        _names.removeAt(i);
        _ignored.removeAt(i);
      }
    }
    _current = -1;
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
        if ((at - px).distance <= _reach) return (z, i);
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
      if ((at - px).distance <= _reach) return i;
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
      // one of the same kind, but only while the camera can take another.
      final ignored = _current >= 0 && _ignored[_current];
      if (!_canAdd(ignored)) return;
      _newZone(ignored: ignored);
    }
    final p = _clamp(Offset(px.dx / size.width, px.dy / size.height));
    setState(() {
      _zones[_current].add(p);
      _corner = _zones[_current].length - 1;
    });
  }

  void _dragStart(Offset px, Size size) {
    _focus.requestFocus();
    _panning = false;
    var hit = _cornerAt(px, size);
    if (hit == null) {
      final edge = _edgeAt(px, size);
      if (edge != null && !_full(_current)) {
        _zones[_current].insert(edge + 1, edgeMiddle(_zones[_current], edge));
        hit = (_current, edge + 1);
      }
    }
    if (hit == null) {
      // Zoomed in, a drag that misses every corner moves the picture.
      _panning = _zoom > 1;
      return;
    }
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
    _ignored.removeAt(_current);
    _current = _zones.length - 1;
    _corner = -1;
  });

  bool get _valid => _zones.every((z) => z.length >= 3);

  /// What Done returns: the zones, or with areas to ignore a [ZoneSet].
  Object _result() {
    final zones = [
      for (var i = 0; i < _zones.length; i++)
        if (!_ignored[i]) Zone(name: _names[i], points: _zones[i]),
    ];
    if (widget.ignore == null) return zones;
    return ZoneSet(
      zones: zones,
      ignore: [
        for (var i = 0; i < _zones.length; i++)
          if (_ignored[i]) Zone(name: _names[i], points: _zones[i]),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final incomplete = !_valid;
    final tools = widget.ignore != null;
    final explain = tools
        ? '${widget.explain} Nothing in an area to ignore counts, even '
              'inside a zone.'
        : widget.explain;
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
                        'it. $explain',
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
                    onTapUp: (d) =>
                        _tap(_onPicture(d.localPosition), area.size!),
                    onSecondaryTapUp: (d) =>
                        _removeAt(_onPicture(d.localPosition), area.size!),
                    onLongPressStart: (d) =>
                        _removeAt(_onPicture(d.localPosition), area.size!),
                    onPanStart: (d) =>
                        _dragStart(_onPicture(d.localPosition), area.size!),
                    onPanUpdate: (d) {
                      if (_panning) {
                        setState(
                          () => _pan = _clampPan(_pan + d.delta, area.size!),
                        );
                      } else {
                        _dragMove(_onPicture(d.localPosition), area.size!);
                      }
                    },
                    onPanEnd: (_) => setState(() {
                      _drag = null;
                      _panning = false;
                    }),
                    child: MouseRegion(
                      cursor: SystemMouseCursors.precise,
                      child: ClipRect(
                        key: _area,
                        child: Transform(
                          transform: Matrix4.identity()
                            ..translateByDouble(_pan.dx, _pan.dy, 0, 1)
                            ..scaleByDouble(_zoom, _zoom, 1, 1),
                          child: Stack(
                            fit: StackFit.expand,
                            children: [
                              ColoredBox(
                                color:
                                    theme.colorScheme.surfaceContainerHighest,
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
                                  ignored: _ignored,
                                  textScaler: MediaQuery.textScalerOf(context),
                                  selected: _current,
                                  corner: _corner,
                                  color: theme.colorScheme.primary,
                                  other: theme.colorScheme.tertiary,
                                  scale: _zoom,
                                ),
                              ),
                            ],
                          ),
                        ),
                      ),
                    ),
                  ),
                ),
              ),
            ),
            const SizedBox(height: 4),
            Row(
              children: [
                IconButton(
                  key: const ValueKey('zone-zoom-in'),
                  tooltip: 'Zoom in',
                  onPressed: _zoom < _maxZoom ? () => _zoomBy(_zoomStep) : null,
                  icon: const Icon(Icons.zoom_in),
                ),
                IconButton(
                  key: const ValueKey('zone-zoom-out'),
                  tooltip: 'Zoom out',
                  onPressed: _zoom > 1 ? () => _zoomBy(1 / _zoomStep) : null,
                  icon: const Icon(Icons.zoom_out),
                ),
                IconButton(
                  key: const ValueKey('zone-zoom-fit'),
                  tooltip: 'Fit',
                  onPressed: _zoom > 1 ? () => _zoomBy(1, fit: true) : null,
                  icon: const Icon(Icons.fit_screen_outlined),
                ),
                const SizedBox(width: 4),
                Expanded(
                  child: Text(
                    _zoom > 1
                        ? 'Zoomed ${_zoom.toStringAsFixed(1)} times. Drag '
                              'away from the corners to move the picture.'
                        : 'Not zoomed',
                    style: theme.textTheme.bodySmall,
                  ),
                ),
              ],
            ),
            const SizedBox(height: 8),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                for (var i = 0; i < _zones.length; i++)
                  ChoiceChip(
                    avatar: _ignored[i]
                        ? const Icon(Icons.block, size: 18)
                        : null,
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
                  onPressed: _canAdd(false) ? _newZone : null,
                  icon: const Icon(Icons.add),
                  label: const Text('New zone'),
                ),
                if (tools)
                  OutlinedButton.icon(
                    key: const ValueKey('zone-add-ignore'),
                    onPressed: _canAdd(true)
                        ? () => _newZone(ignored: true)
                        : null,
                    icon: const Icon(Icons.block),
                    label: const Text('Add area to ignore'),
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
                  label: Text(
                    _current >= 0 && _ignored[_current]
                        ? 'Remove area'
                        : 'Remove zone',
                  ),
                ),
                if (tools) ...[
                  OutlinedButton.icon(
                    key: const ValueKey('zone-whole-picture'),
                    onPressed: _count(false) > 0 ? _clear : null,
                    icon: const Icon(Icons.crop_free),
                    label: const Text('Whole picture'),
                  ),
                  OutlinedButton.icon(
                    key: const ValueKey('zone-clear-all'),
                    onPressed: _zones.isEmpty ? null : () => _clear(all: true),
                    icon: const Icon(Icons.layers_clear_outlined),
                    label: const Text('Clear all'),
                  ),
                ],
              ],
            ),
            if (tools) ...[
              const SizedBox(height: 8),
              Text(
                watchedText(_count(false), _count(true)),
                style: theme.textTheme.bodySmall,
              ),
            ],
            if (incomplete) ...[
              const SizedBox(height: 8),
              Text(
                'Each zone needs at least 3 corners.',
                style: TextStyle(color: theme.colorScheme.error),
              ),
            ],
            if (!_canAdd(false) ||
                tools && !_canAdd(true) ||
                _current >= 0 && _full(_current)) ...[
              const SizedBox(height: 8),
              Text(
                tools
                    ? 'A camera takes up to $_maxZones zones and '
                          '$_maxZones areas to ignore, of up to $_maxCorners '
                          'corners each.'
                    : 'A camera takes up to $_maxZones zones of up to '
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
              : () => Navigator.pop(context, _result()),
          child: const Text('Done'),
        ),
      ],
    );
  }
}

/// Motion zones and areas to ignore, as the zone editor returns them
/// when it offers areas to ignore.
class ZoneSet {
  const ZoneSet({this.zones = const [], this.ignore = const []});

  /// Where to look; none means the whole picture.
  final List<Zone> zones;

  /// Areas to ignore, even inside a zone.
  final List<Zone> ignore;
}

/// What is watched with [zones] zones and [ignored] areas to ignore.
String watchedText(int zones, int ignored) {
  final apart = ignored == 0
      ? ''
      : ignored == 1
      ? ', apart from 1 area to ignore'
      : ', apart from $ignored areas to ignore';
  return zones == 0
      ? 'No zones: the whole picture counts$apart.'
      : zones == 1
      ? 'Only the zone counts$apart.'
      : 'Only the $zones zones count$apart.';
}

/// The middle of a zone's edge from corner [i] to the next.
Offset edgeMiddle(List<Offset> zone, int i) {
  final a = zone[i], b = zone[(i + 1) % zone.length];
  return Offset((a.dx + b.dx) / 2, (a.dy + b.dy) / 2);
}

/// Paints zones over a picture, with corners as dots. Areas to ignore
/// are hatched and labelled "Ignored".
class ZonePainter extends CustomPainter {
  ZonePainter({
    required this.zones,
    required this.selected,
    required this.color,
    required this.other,
    this.corner = -1,
    this.scale = 1,
    this.ignored = const [],
    this.textScaler = TextScaler.noScaling,
  });

  /// Whether each zone is an area to ignore; missing ones are not.
  final List<bool> ignored;

  /// Scales the "Ignored" labels with the user's text size.
  final TextScaler textScaler;

  /// How far the picture is zoomed: lines and dots are drawn this much
  /// thinner and smaller, so they look the same size on screen.
  final double scale;

  final List<List<Offset>> zones;
  final int selected;

  /// The selected corner of the selected zone, drawn larger; -1 for none.
  final int corner;
  final Color color, other;

  @override
  void paint(Canvas canvas, Size size) {
    final k1 = 1 / scale;
    for (var i = 0; i < zones.length; i++) {
      final ignore = i < ignored.length && ignored[i];
      final c = i == selected ? color : other;
      final pts = [
        for (final p in zones[i]) Offset(p.dx * size.width, p.dy * size.height),
      ];
      if (pts.isEmpty) continue;
      final path = Path()..addPolygon(pts, pts.length >= 3);
      if (pts.length >= 3 && ignore) {
        _hatch(canvas, path, c, k1);
      } else if (pts.length >= 3) {
        canvas.drawPath(path, Paint()..color = c.withValues(alpha: 0.25));
      }
      canvas.drawPath(
        path,
        Paint()
          ..color = c
          ..style = PaintingStyle.stroke
          ..strokeWidth = 2 * k1,
      );
      if (i == selected && pts.length >= 3) {
        // Dots in the middle of each edge: drag one to add a corner.
        for (var k = 0; k < pts.length; k++) {
          final a = pts[k], b = pts[(k + 1) % pts.length];
          final m = Offset((a.dx + b.dx) / 2, (a.dy + b.dy) / 2);
          canvas.drawCircle(m, 4 * k1, Paint()..color = Colors.white70);
          canvas.drawCircle(
            m,
            4 * k1,
            Paint()
              ..color = c
              ..style = PaintingStyle.stroke
              ..strokeWidth = 1.5 * k1,
          );
        }
      }
      for (var k = 0; k < pts.length; k++) {
        final big = i == selected && k == corner;
        canvas.drawCircle(
          pts[k],
          (big ? 9 : 6) * k1,
          Paint()..color = Colors.white,
        );
        canvas.drawCircle(pts[k], (big ? 6 : 4) * k1, Paint()..color = c);
      }
      if (ignore && pts.length >= 3) _label(canvas, pts, k1);
    }
  }

  /// Hatches an area to ignore with dark and light lines, which show on
  /// any picture.
  void _hatch(Canvas canvas, Path path, Color c, double k1) {
    final b = path.getBounds();
    canvas.save();
    canvas.clipPath(path);
    canvas.drawPath(path, Paint()..color = Colors.black.withValues(alpha: 0.3));
    final gap = 10 * k1;
    final dark = Paint()
      ..color = Colors.black54
      ..strokeWidth = 3 * k1;
    final light = Paint()
      ..color = Colors.white
      ..strokeWidth = 1.5 * k1;
    for (var x = b.left - b.height; x < b.right; x += gap) {
      final a = Offset(x, b.bottom), z = Offset(x + b.height, b.top);
      canvas.drawLine(a, z, dark);
      canvas.drawLine(a, z, light);
    }
    canvas.restore();
  }

  /// "Ignored", on a dark pill in the middle of the area.
  void _label(Canvas canvas, List<Offset> pts, double k1) {
    var mid = Offset.zero;
    for (final p in pts) {
      mid += p;
    }
    mid /= pts.length.toDouble();
    final tp = TextPainter(
      text: TextSpan(
        text: 'Ignored',
        style: TextStyle(
          color: Colors.white,
          fontSize: 12 * k1,
          fontWeight: FontWeight.w600,
        ),
      ),
      textDirection: TextDirection.ltr,
      textScaler: textScaler,
    )..layout();
    final box = Rect.fromCenter(
      center: mid,
      width: tp.width + 12 * k1,
      height: tp.height + 4 * k1,
    );
    canvas.drawRRect(
      RRect.fromRectAndRadius(box, Radius.circular(4 * k1)),
      Paint()..color = Colors.black.withValues(alpha: 0.75),
    );
    tp.paint(canvas, box.topLeft + Offset(6 * k1, 2 * k1));
    tp.dispose();
  }

  @override
  bool shouldRepaint(ZonePainter old) => true;
}

/// The camera's picture with its zones drawn on it, small, for a
/// settings page; a tap opens the zone editor.
class ZonePreview extends StatefulWidget {
  const ZonePreview({
    super.key,
    required this.zones,
    required this.onTap,
    this.picture,
    this.ignore = const [],
  });

  final List<Zone> zones;

  /// Areas to ignore, drawn hatched and labelled "Ignored".
  final List<Zone> ignore;
  final VoidCallback onTap;

  /// Loads the camera's picture; null or a failure shows a blank area.
  final Future<Uint8List> Function()? picture;

  @override
  State<ZonePreview> createState() => _ZonePreviewState();
}

class _ZonePreviewState extends State<ZonePreview> {
  late Future<Uint8List>? _picture = widget.picture?.call();

  @override
  void didUpdateWidget(ZonePreview old) {
    super.didUpdateWidget(old);
    if ((old.picture == null) != (widget.picture == null)) {
      _picture = widget.picture?.call();
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final n = widget.zones.length, ig = widget.ignore.length;
    final ignored = ig == 0
        ? ''
        : ig == 1
        ? ' 1 area to ignore.'
        : ' $ig areas to ignore.';
    final label = n == 0
        ? 'Camera picture. No zones: the whole picture counts.$ignored Tap '
              'to draw zones.'
        : 'Camera picture with ${n == 1 ? '1 zone' : '$n zones'}.$ignored '
              'Tap to change them.';
    return Align(
      alignment: AlignmentDirectional.centerStart,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 360),
        child: Semantics(
          button: true,
          label: label,
          excludeSemantics: true,
          child: Tooltip(
            message: n == 0 ? 'Draw zones' : 'Change zones',
            child: Material(
              key: const ValueKey('zone-preview'),
              color: theme.colorScheme.surfaceContainerHighest,
              clipBehavior: Clip.antiAlias,
              borderRadius: BorderRadius.circular(8),
              child: InkWell(
                onTap: widget.onTap,
                child: AspectRatio(
                  aspectRatio: 16 / 9,
                  child: Stack(
                    fit: StackFit.expand,
                    children: [
                      FutureBuilder<Uint8List>(
                        future: _picture,
                        builder: (context, snap) => snap.hasData
                            ? Image.memory(snap.data!, fit: BoxFit.fill)
                            : Center(
                                child:
                                    snap.connectionState ==
                                        ConnectionState.waiting
                                    ? const SizedBox.square(
                                        dimension: 24,
                                        child: CircularProgressIndicator(
                                          strokeWidth: 2,
                                        ),
                                      )
                                    : Column(
                                        mainAxisSize: MainAxisSize.min,
                                        children: [
                                          Icon(
                                            Icons.image_not_supported_outlined,
                                            color: theme
                                                .colorScheme
                                                .onSurfaceVariant,
                                          ),
                                          Text(
                                            'No picture',
                                            style: theme.textTheme.bodySmall,
                                          ),
                                        ],
                                      ),
                              ),
                      ),
                      CustomPaint(
                        painter: ZonePainter(
                          zones: [
                            for (final z in widget.zones) z.points,
                            for (final z in widget.ignore) z.points,
                          ],
                          ignored: [
                            for (final _ in widget.zones) false,
                            for (final _ in widget.ignore) true,
                          ],
                          textScaler: MediaQuery.textScalerOf(context),
                          selected: -1,
                          color: theme.colorScheme.primary,
                          other: theme.colorScheme.primary,
                        ),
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
