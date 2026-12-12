import 'dart:math' as math;
import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart' show errorText;

/// A line on a still picture from the camera, from A to B, with its two
/// ends dragged into place. An arrow shows the "forward" crossing
/// direction: from the left of A to B to its right, as the server counts
/// it. Positions run from 0,0 (top left) to 1,1.
class LineEditor extends StatefulWidget {
  const LineEditor({
    super.key,
    required this.line,
    required this.onChanged,
    this.picture,
    this.direction = 'both',
  });

  final List<Offset> line;
  final ValueChanged<List<Offset>> onChanged;

  /// Loads the camera's picture; null or a failure draws on a blank area.
  final Future<Uint8List> Function()? picture;

  /// "both", "forward" or "back": which arrows to draw.
  final String direction;

  @override
  State<LineEditor> createState() => _LineEditorState();
}

class _LineEditorState extends State<LineEditor> {
  Uint8List? _image;
  bool _loading = false;
  String? _error;
  int? _dragging;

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

  Offset _norm(Offset p, Size size) => Offset(
    (p.dx / size.width).clamp(0.0, 1.0),
    (p.dy / size.height).clamp(0.0, 1.0),
  );

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return AspectRatio(
      aspectRatio: 16 / 9,
      child: Builder(
        builder: (area) => GestureDetector(
          key: const ValueKey('line-editor'),
          onPanStart: (d) {
            final size = area.size!;
            final p = _norm(d.localPosition, size);
            // The nearer end follows the finger; far from both, a new
            // line starts where the drag starts.
            double dist(Offset a) => Offset(
              (a.dx - p.dx) * size.width,
              (a.dy - p.dy) * size.height,
            ).distance;
            final a = dist(widget.line[0]), b = dist(widget.line[1]);
            if (math.min(a, b) <= 40) {
              _dragging = a <= b ? 0 : 1;
            } else {
              _dragging = 1;
              widget.onChanged([p, p]);
            }
          },
          onPanUpdate: (d) {
            final i = _dragging;
            if (i == null) return;
            final p = _norm(d.localPosition, area.size!);
            final next = [...widget.line];
            next[i] = p;
            widget.onChanged(next);
          },
          onPanEnd: (_) {
            _dragging = null;
            // A line too short to use goes back to a sensible one.
            final l = widget.line;
            if ((l[0] - l[1]).distance < 0.02) {
              widget.onChanged(const [Offset(0.2, 0.6), Offset(0.8, 0.6)]);
            }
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
                                    : 'No picture from the camera; the line '
                                          'can still be drawn',
                                textAlign: TextAlign.center,
                              ),
                      ),
              ),
              CustomPaint(
                painter: LinePainter(
                  line: widget.line,
                  direction: widget.direction,
                  color: theme.colorScheme.primary,
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// Paints a crossing line with its ends marked A and B and arrows for
/// the directions that count.
class LinePainter extends CustomPainter {
  LinePainter({
    required this.line,
    required this.direction,
    required this.color,
  });

  final List<Offset> line;
  final String direction;
  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    if (line.length != 2) return;
    Offset px(Offset p) => Offset(p.dx * size.width, p.dy * size.height);
    final a = px(line[0]), b = px(line[1]);
    final shadow = Paint()
      ..color = Colors.black54
      ..strokeWidth = 6
      ..strokeCap = StrokeCap.round;
    final stroke = Paint()
      ..color = color
      ..strokeWidth = 3
      ..strokeCap = StrokeCap.round;
    canvas.drawLine(a, b, shadow);
    canvas.drawLine(a, b, stroke);
    // Forward is to the right of A to B, with y pointing down.
    final ab = b - a;
    if (ab.distance > 1) {
      final n = Offset(-ab.dy, ab.dx) / ab.distance;
      final mid = (a + b) / 2;
      void arrow(Offset dir) {
        final tip = mid + dir * 36;
        final side = Offset(-dir.dy, dir.dx);
        final path = Path()
          ..moveTo(tip.dx, tip.dy)
          ..lineTo(
            (tip - dir * 12 + side * 8).dx,
            (tip - dir * 12 + side * 8).dy,
          )
          ..lineTo(
            (tip - dir * 12 - side * 8).dx,
            (tip - dir * 12 - side * 8).dy,
          )
          ..close();
        canvas.drawLine(mid + dir * 6, tip - dir * 10, shadow);
        canvas.drawLine(mid + dir * 6, tip - dir * 10, stroke);
        canvas.drawPath(path, Paint()..color = color);
      }

      if (direction != 'back') arrow(n);
      if (direction != 'forward') arrow(-n);
    }
    for (final (p, label) in [(a, 'A'), (b, 'B')]) {
      canvas.drawCircle(p, 11, Paint()..color = Colors.black54);
      canvas.drawCircle(p, 9, Paint()..color = color);
      final tp = TextPainter(
        text: TextSpan(
          text: label,
          style: const TextStyle(
            color: Colors.white,
            fontSize: 11,
            fontWeight: FontWeight.w700,
          ),
        ),
        textDirection: TextDirection.ltr,
      )..layout();
      tp.paint(canvas, p - Offset(tp.width / 2, tp.height / 2));
    }
  }

  @override
  bool shouldRepaint(LinePainter old) =>
      old.line != line || old.direction != direction || old.color != color;
}
