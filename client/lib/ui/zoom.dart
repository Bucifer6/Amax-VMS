import 'package:material_ui/material_ui.dart';

/// Digital zoom for video: pinch, or scroll with a mouse, to zoom in on
/// part of the picture and drag to look around. Buttons do the same for
/// anyone who can't pinch or scroll.
class ZoomableVideo extends StatefulWidget {
  const ZoomableVideo({
    super.key,
    required this.child,
    this.maxScale = 8,
    this.compact = false,
    this.pan = true,
    this.memoryKey,
  });

  /// Names this picture's place, such as a tile of a view, so its zoom
  /// comes back when the page is left and opened again. Null forgets the
  /// zoom with the widget.
  final Object? memoryKey;

  /// Zooms kept by [memoryKey] while the app runs: the scale, and where
  /// the picture's top-left corner sits as a fraction of its size, so a
  /// tile that comes back a little bigger or smaller shows the same part.
  static final Map<Object, (double, double, double)> _memory = {};

  /// Forgets every kept zoom (for tests).
  @visibleForTesting
  static void forgetAll() => _memory.clear();

  final Widget child;
  final double maxScale;

  /// Small tiles: the buttons show only while zoomed in, to go back.
  final bool compact;

  /// False leaves dragging to the child (such as pointing a PTZ camera);
  /// scrolling and pinching still zoom.
  final bool pan;

  @override
  State<ZoomableVideo> createState() => _ZoomableVideoState();
}

class _ZoomableVideoState extends State<ZoomableVideo> {
  final _zoom = TransformationController();
  Size _size = Size.zero;

  /// True until a kept zoom has been put back, once the size is known.
  bool _restore = true;
  bool _quiet = false;

  @override
  void initState() {
    super.initState();
    _zoom.addListener(_changed);
  }

  @override
  void dispose() {
    _zoom.removeListener(_changed);
    _zoom.dispose();
    super.dispose();
  }

  @override
  void didUpdateWidget(ZoomableVideo old) {
    super.didUpdateWidget(old);
    if (old.memoryKey != widget.memoryKey) {
      // Another place, such as a different camera on the tile.
      _restore = true;
      _quiet = true;
      _zoom.value = Matrix4.identity();
      _quiet = false;
    }
  }

  void _changed() {
    _remember();
    if (!_quiet) setState(() {});
  }

  void _remember() {
    final key = widget.memoryKey;
    if (key == null || _restore || _size.isEmpty) return;
    final s = _scale;
    if (s <= 1.001) {
      ZoomableVideo._memory.remove(key);
      return;
    }
    final t = _zoom.value.getTranslation();
    ZoomableVideo._memory[key] = (s, t.x / _size.width, t.y / _size.height);
  }

  /// Puts back the zoom kept for this place, now the size is known. Runs
  /// while building, so the change makes no second build.
  void _restoreZoom() {
    if (!_restore || _size.isEmpty) return;
    _restore = false;
    final key = widget.memoryKey;
    final kept = key == null ? null : ZoomableVideo._memory[key];
    if (kept == null) return;
    final (s, x, y) = kept;
    final scale = s.clamp(1.0, widget.maxScale);
    // Keep the picture covering the space however the size changed.
    final w = _size.width, h = _size.height;
    final tx = (x * w).clamp(w - w * scale, 0.0);
    final ty = (y * h).clamp(h - h * scale, 0.0);
    _quiet = true;
    _zoom.value = Matrix4.identity()
      ..translateByDouble(tx, ty, 0, 1)
      ..scaleByDouble(scale, scale, 1, 1);
    _quiet = false;
  }

  double get _scale => _zoom.value.getMaxScaleOnAxis();

  /// Zooms by [factor] about the middle of the picture.
  void _by(double factor) {
    final target = (_scale * factor).clamp(1.0, widget.maxScale);
    final f = target / _scale;
    final c = Offset(_size.width / 2, _size.height / 2);
    // Keep the point at the centre of the view where it is.
    final m = Matrix4.identity()
      ..translateByDouble(c.dx, c.dy, 0, 1)
      ..scaleByDouble(f, f, 1, 1)
      ..translateByDouble(-c.dx, -c.dy, 0, 1);
    final next = m * _zoom.value;
    _zoom.value = target <= 1.001 ? Matrix4.identity() : next;
  }

  @override
  Widget build(BuildContext context) {
    return LayoutBuilder(
      builder: (context, box) {
        _size = box.biggest;
        _restoreZoom();
        final zoomed = _scale > 1.01;
        return Stack(
          fit: StackFit.expand,
          children: [
            // Zoomed in, a hand shows the picture can be dragged about; a
            // live tile then leaves the drag to the picture rather than
            // moving the tile.
            MouseRegion(
              cursor: zoomed && widget.pan
                  ? SystemMouseCursors.grab
                  : MouseCursor.defer,
              child: InteractiveViewer(
                transformationController: _zoom,
                minScale: 1,
                maxScale: widget.maxScale,
                panEnabled: widget.pan,
                clipBehavior: Clip.hardEdge,
                child: SizedBox.fromSize(
                  size: box.biggest,
                  child: widget.child,
                ),
              ),
            ),
            if (zoomed || !widget.compact)
              Positioned(
                right: 8,
                bottom: 8,
                child: Material(
                  color: Colors.black54,
                  shape: const StadiumBorder(),
                  clipBehavior: Clip.antiAlias,
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      if (!widget.compact)
                        IconButton(
                          tooltip: 'Zoom out',
                          color: Colors.white,
                          onPressed: zoomed ? () => _by(1 / 1.5) : null,
                          icon: const Icon(Icons.zoom_out),
                        ),
                      if (zoomed)
                        TextButton(
                          style: TextButton.styleFrom(
                            foregroundColor: Colors.white,
                          ),
                          onPressed: () => _zoom.value = Matrix4.identity(),
                          child: Text(
                            '${_scale.toStringAsFixed(1)}×',
                            semanticsLabel:
                                'Zoomed ${_scale.toStringAsFixed(1)} times. '
                                'Reset zoom',
                          ),
                        ),
                      if (!widget.compact)
                        IconButton(
                          tooltip: 'Zoom in',
                          color: Colors.white,
                          onPressed: _scale < widget.maxScale - 0.01
                              ? () => _by(1.5)
                              : null,
                          icon: const Icon(Icons.zoom_in),
                        ),
                    ],
                  ),
                ),
              ),
          ],
        );
      },
    );
  }
}
