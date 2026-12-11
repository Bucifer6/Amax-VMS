import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart' show errorText;
import '../api/models.dart';

/// Draws analytics zones on a still picture from the camera: tap to add
/// corners, start a new zone, undo, remove. Returns the zones on Done.
class ZoneEditorDialog extends StatefulWidget {
  const ZoneEditorDialog({super.key, required this.zones, this.picture});

  final List<Zone> zones;

  /// Loads the camera's picture; null or a failure draws on a blank area.
  final Future<Uint8List> Function()? picture;

  @override
  State<ZoneEditorDialog> createState() => _ZoneEditorDialogState();
}

class _ZoneEditorDialogState extends State<ZoneEditorDialog> {
  late final List<List<Offset>> _zones = [
    for (final z in widget.zones) [...z.points],
  ];
  late final List<String> _names = [for (final z in widget.zones) z.name];
  int _current = -1;
  Uint8List? _image;
  String? _error;
  bool _loading = false;

  @override
  void initState() {
    super.initState();
    if (widget.picture != null) _load();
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

  void _newZone() => setState(() {
    _zones.add([]);
    _names.add('Zone ${_zones.length}');
    _current = _zones.length - 1;
  });

  void _tap(Offset p) {
    if (_current < 0 || _zones[_current].length >= 32) _newZone();
    setState(
      () => _zones[_current].add(
        Offset(p.dx.clamp(0.0, 1.0), p.dy.clamp(0.0, 1.0)),
      ),
    );
  }

  void _undo() => setState(() {
    if (_current < 0) return;
    if (_zones[_current].isNotEmpty) _zones[_current].removeLast();
  });

  void _remove() => setState(() {
    if (_current < 0) return;
    _zones.removeAt(_current);
    _names.removeAt(_current);
    _current = _zones.length - 1;
  });

  bool get _valid => _zones.every((z) => z.length >= 3);

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final incomplete = !_valid;
    return AlertDialog(
      title: const Text('Analytics zones'),
      scrollable: true,
      content: SizedBox(
        width: 720,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              _zones.isEmpty
                  ? 'No zones: the whole picture counts. Tap the picture to '
                        'start a zone, then tap each corner.'
                  : 'Tap the picture to add a corner to the selected zone. '
                        'Only movement inside the zones counts.',
              style: theme.textTheme.bodyMedium,
            ),
            const SizedBox(height: 12),
            AspectRatio(
              aspectRatio: 16 / 9,
              child: Builder(
                builder: (area) => GestureDetector(
                  onTapUp: (d) {
                    // A dialog measures its content, which LayoutBuilder
                    // can't take part in; read the size at the tap.
                    final size = area.size!;
                    _tap(
                      Offset(
                        d.localPosition.dx / size.width,
                        d.localPosition.dy / size.height,
                      ),
                    );
                  },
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
                                            : 'No picture from the camera; '
                                                  'zones can still be drawn',
                                        textAlign: TextAlign.center,
                                      ),
                              ),
                      ),
                      CustomPaint(
                        painter: ZonePainter(
                          zones: _zones,
                          selected: _current,
                          color: theme.colorScheme.primary,
                          other: theme.colorScheme.tertiary,
                        ),
                      ),
                    ],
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
                    onSelected: (_) => setState(() => _current = i),
                  ),
              ],
            ),
            const SizedBox(height: 8),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                OutlinedButton.icon(
                  onPressed: _zones.length >= 8 ? null : _newZone,
                  icon: const Icon(Icons.add),
                  label: const Text('New zone'),
                ),
                OutlinedButton.icon(
                  onPressed: _current < 0 || _zones[_current].isEmpty
                      ? null
                      : _undo,
                  icon: const Icon(Icons.undo),
                  label: const Text('Undo corner'),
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

/// Paints zones over a picture, with corners as dots.
class ZonePainter extends CustomPainter {
  ZonePainter({
    required this.zones,
    required this.selected,
    required this.color,
    required this.other,
  });

  final List<List<Offset>> zones;
  final int selected;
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
      for (final p in pts) {
        canvas.drawCircle(p, 6, Paint()..color = Colors.white);
        canvas.drawCircle(p, 4, Paint()..color = c);
      }
    }
  }

  @override
  bool shouldRepaint(ZonePainter old) => true;
}
