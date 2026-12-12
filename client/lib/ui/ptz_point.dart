import 'dart:async';

import 'package:flutter/gestures.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import 'zoom.dart';

/// The camera page's video. On a PTZ camera it points the camera: click to
/// centre the camera on that spot, drag a box to zoom in on it (drag right
/// to left to zoom out), and scroll to zoom. A switch in the corner turns
/// back to digital zoom. Other cameras get digital zoom only.
class PtzVideo extends StatefulWidget {
  const PtzVideo({
    super.key,
    required this.child,
    required this.cameraId,
    this.source,
    this.aspect = 16 / 9,
  });

  /// The video, filling the space with its picture fitted inside.
  final Widget child;
  final int cameraId;

  /// Null for users who can't move cameras.
  final PtzSource? source;

  /// The picture's width over its height, to find it inside the space.
  final double aspect;

  /// A box smaller than this, as a fraction of the picture, is a click.
  static const minBox = 0.03;

  /// How long scrolling zooms after the last wheel step.
  static const scrollHold = Duration(milliseconds: 350);

  @override
  State<PtzVideo> createState() => _PtzVideoState();
}

class _PtzVideoState extends State<PtzVideo> {
  bool _supported = false;
  bool _pointing = true;

  // Picture-relative (0..1) drag corners while a box is drawn.
  Offset? _from, _to;
  // Where the last click landed, shown as a ring for a moment.
  Offset? _mark;
  Timer? _markTimer;
  String? _note;
  bool _noteIsError = false;
  bool _toldApproximate = false;

  Timer? _scrollStop;
  DateTime _lastScroll = DateTime.fromMillisecondsSinceEpoch(0);
  int _scrollDir = 0;

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void didUpdateWidget(PtzVideo old) {
    super.didUpdateWidget(old);
    if (old.cameraId != widget.cameraId || old.source != widget.source) {
      _supported = false;
      _load();
    }
  }

  @override
  void dispose() {
    _markTimer?.cancel();
    if (_scrollStop?.isActive ?? false) {
      _scrollStop!.cancel();
      widget.source?.ptzStop(widget.cameraId).ignore();
    }
    super.dispose();
  }

  Future<void> _load() async {
    final src = widget.source;
    if (src == null) return;
    try {
      final info = await src.ptzInfo(widget.cameraId);
      if (mounted) setState(() => _supported = info.supported);
    } catch (_) {
      // No controls for a camera that can't be reached.
    }
  }

  /// The picture's rectangle inside a box of [size], as the video fits it.
  Rect _picture(Size size) {
    final a = widget.aspect > 0 ? widget.aspect : 16 / 9;
    var w = size.width, h = size.width / a;
    if (h > size.height) {
      h = size.height;
      w = h * a;
    }
    return Rect.fromLTWH((size.width - w) / 2, (size.height - h) / 2, w, h);
  }

  Offset _frac(Rect pic, Offset p) => Offset(
    ((p.dx - pic.left) / pic.width).clamp(0.0, 1.0),
    ((p.dy - pic.top) / pic.height).clamp(0.0, 1.0),
  );

  void _say(String? text, {bool error = false}) {
    if (!mounted) return;
    setState(() {
      _note = text;
      _noteIsError = error;
    });
  }

  Future<void> _point(
    double x,
    double y, {
    double w = 0,
    double h = 0,
    bool out = false,
  }) async {
    setState(() {
      _mark = Offset(x, y);
      _note = null;
    });
    _markTimer?.cancel();
    _markTimer = Timer(const Duration(milliseconds: 1200), () {
      if (mounted) setState(() => _mark = null);
    });
    try {
      final r = await widget.source!.ptzPoint(
        widget.cameraId,
        x: x,
        y: y,
        w: w,
        h: h,
        out: out,
        aspect: widget.aspect,
      );
      if (!r.exact && !_toldApproximate) {
        _toldApproximate = true;
        _say('This camera can only be aimed roughly: click again to close in.');
      }
    } catch (e) {
      _say(errorText(e), error: true);
    }
  }

  void _tap(Rect pic, Offset at) {
    if (!pic.contains(at)) return;
    final f = _frac(pic, at);
    _point(f.dx, f.dy);
  }

  void _dragEnd() {
    final a = _from, b = _to;
    setState(() => _from = _to = null);
    if (a == null || b == null) return;
    final w = (b.dx - a.dx).abs(), h = (b.dy - a.dy).abs();
    if (w < PtzVideo.minBox && h < PtzVideo.minBox) {
      _point(b.dx, b.dy);
      return;
    }
    _point((a.dx + b.dx) / 2, (a.dy + b.dy) / 2, w: w, h: h, out: b.dx < a.dx);
  }

  void _scroll(PointerSignalEvent e) {
    if (e is! PointerScrollEvent || e.scrollDelta.dy == 0) return;
    GestureBinding.instance.pointerSignalResolver.register(e, (_) {
      final dir = e.scrollDelta.dy < 0 ? 1 : -1;
      final now = DateTime.now();
      // Repeat the move at most every 300 ms, or at once on a turn of
      // direction; the camera stops a second after the last one anyway.
      if (dir != _scrollDir ||
          now.difference(_lastScroll) > const Duration(milliseconds: 300)) {
        _scrollDir = dir;
        _lastScroll = now;
        widget.source!
            .ptzMove(widget.cameraId, zoom: 0.6 * dir)
            .catchError((Object err) => _say(errorText(err), error: true));
      }
      _scrollStop?.cancel();
      _scrollStop = Timer(PtzVideo.scrollHold, () {
        _scrollDir = 0;
        widget.source!.ptzStop(widget.cameraId).ignore();
      });
    });
  }

  Widget _modeButton() => Material(
    color: Colors.black54,
    shape: const StadiumBorder(),
    clipBehavior: Clip.antiAlias,
    child: TextButton.icon(
      style: TextButton.styleFrom(foregroundColor: Colors.white),
      onPressed: () => setState(() {
        _pointing = !_pointing;
        _from = _to = null;
        _note = null;
      }),
      icon: Icon(_pointing ? Icons.zoom_in_map : Icons.control_camera),
      label: Text(_pointing ? 'Digital zoom' : 'Point camera'),
    ),
  );

  @override
  Widget build(BuildContext context) {
    if (!_supported || widget.source == null) {
      return ZoomableVideo(child: widget.child);
    }
    if (!_pointing) {
      return Stack(
        fit: StackFit.expand,
        children: [
          ZoomableVideo(child: widget.child),
          Positioned(left: 8, bottom: 8, child: _modeButton()),
        ],
      );
    }
    return LayoutBuilder(
      builder: (context, box) {
        final pic = _picture(box.biggest);
        Offset toPx(Offset f) =>
            Offset(pic.left + f.dx * pic.width, pic.top + f.dy * pic.height);
        final from = _from, to = _to, mark = _mark;
        return Stack(
          fit: StackFit.expand,
          children: [
            SizedBox.fromSize(size: box.biggest, child: widget.child),
            Semantics(
              label:
                  'Camera picture. Click a spot to turn the camera to it, '
                  'drag a box to zoom in on it, scroll to zoom.',
              child: MouseRegion(
                cursor: SystemMouseCursors.precise,
                child: Listener(
                  onPointerSignal: _scroll,
                  child: GestureDetector(
                    key: const ValueKey('ptz-point-area'),
                    behavior: HitTestBehavior.opaque,
                    // The box starts where the finger went down, not
                    // where the drag was recognised.
                    dragStartBehavior: DragStartBehavior.down,
                    onTapUp: (d) => _tap(pic, d.localPosition),
                    onPanStart: (d) {
                      if (!pic.contains(d.localPosition)) return;
                      final f = _frac(pic, d.localPosition);
                      setState(() => _from = _to = f);
                    },
                    onPanUpdate: (d) {
                      if (_from == null) return;
                      setState(() => _to = _frac(pic, d.localPosition));
                    },
                    onPanEnd: (_) => _dragEnd(),
                    onPanCancel: () => setState(() => _from = _to = null),
                  ),
                ),
              ),
            ),
            if (from != null && to != null)
              Positioned.fromRect(
                rect: Rect.fromPoints(toPx(from), toPx(to)),
                child: IgnorePointer(
                  child: DecoratedBox(
                    decoration: BoxDecoration(
                      color: Colors.white.withValues(alpha: 0.12),
                      border: Border.all(
                        color: to.dx < from.dx
                            ? const Color(0xFF8AB4F8)
                            : const Color(0xFFD4AF37),
                        width: 2,
                      ),
                    ),
                    child: Center(
                      child: Icon(
                        to.dx < from.dx ? Icons.zoom_out : Icons.zoom_in,
                        color: Colors.white,
                      ),
                    ),
                  ),
                ),
              ),
            if (mark != null)
              Positioned(
                left: toPx(mark).dx - 18,
                top: toPx(mark).dy - 18,
                width: 36,
                height: 36,
                child: const IgnorePointer(
                  child: DecoratedBox(
                    decoration: BoxDecoration(
                      shape: BoxShape.circle,
                      border: Border.fromBorderSide(
                        BorderSide(color: Color(0xFFD4AF37), width: 2),
                      ),
                    ),
                  ),
                ),
              ),
            Positioned(
              left: 8,
              top: 8,
              right: 8,
              child: IgnorePointer(
                child: Align(
                  alignment: Alignment.topLeft,
                  child: DecoratedBox(
                    decoration: BoxDecoration(
                      color: Colors.black54,
                      borderRadius: BorderRadius.circular(6),
                    ),
                    child: Padding(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 10,
                        vertical: 6,
                      ),
                      child: Text(
                        _note ??
                            'Click to centre · drag a box to zoom in '
                                '(right to left zooms out) · scroll to zoom',
                        style: TextStyle(
                          color: _noteIsError && _note != null
                              ? const Color(0xFFFFB4AB)
                              : Colors.white,
                          fontSize: 12,
                        ),
                      ),
                    ),
                  ),
                ),
              ),
            ),
            Positioned(left: 8, bottom: 8, child: _modeButton()),
          ],
        );
      },
    );
  }
}
