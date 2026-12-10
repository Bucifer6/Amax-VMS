import 'package:material_ui/material_ui.dart';

/// Digital zoom for video: pinch, or scroll with a mouse, to zoom in on
/// part of the picture and drag to look around. Buttons do the same for
/// anyone who can't pinch or scroll.
class ZoomableVideo extends StatefulWidget {
  const ZoomableVideo({super.key, required this.child, this.maxScale = 8});

  final Widget child;
  final double maxScale;

  @override
  State<ZoomableVideo> createState() => _ZoomableVideoState();
}

class _ZoomableVideoState extends State<ZoomableVideo> {
  final _zoom = TransformationController();
  Size _size = Size.zero;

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

  void _changed() => setState(() {});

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
    final zoomed = _scale > 1.01;
    return LayoutBuilder(
      builder: (context, box) {
        _size = box.biggest;
        return Stack(
          fit: StackFit.expand,
          children: [
            InteractiveViewer(
              transformationController: _zoom,
              minScale: 1,
              maxScale: widget.maxScale,
              clipBehavior: Clip.hardEdge,
              child: SizedBox.fromSize(size: box.biggest, child: widget.child),
            ),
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
