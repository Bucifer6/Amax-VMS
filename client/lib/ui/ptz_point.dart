import 'dart:async';

import 'package:flutter/gestures.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import 'camera_caps.dart';
import 'theme.dart';
import 'turned_picture.dart';
import 'zoom.dart';

/// Live video with digital zoom: the mouse wheel (or a pinch) zooms into
/// the picture. While [pointing] is on, on a PTZ camera, it also points the
/// camera: click to centre the camera on that spot, and drag a box to zoom
/// the camera in on it (drag right to left to zoom out). The PTZ switch
/// that turns [pointing] on lives with the PTZ controls, outside.
class PtzVideo extends StatefulWidget {
  const PtzVideo({
    super.key,
    required this.child,
    required this.cameraId,
    this.source,
    this.aspect = 16 / 9,
    this.pointing = false,
    this.compact = false,
    this.cover = false,
    this.turn = 0,
    this.zoomKey,
  });

  /// Keeps the digital zoom by this key (see [ZoomableVideo.memoryKey]).
  final Object? zoomKey;

  /// True when the video fills the space and crops the picture, as tiles
  /// do; false when the whole picture fits inside it.
  final bool cover;

  /// How far the app turns the picture, clockwise (see TurnedPicture): a
  /// click lands where it shows, and the camera is told the spot on its
  /// own picture.
  final int turn;

  /// True while the PTZ controls are on.
  final bool pointing;

  /// A small live tile: no hint line, and zoom buttons only once zoomed.
  final bool compact;

  /// The video, filling the space with its picture fitted inside.
  final Widget child;
  final int cameraId;

  /// Null for users who can't move cameras.
  final PtzSource? source;

  /// The picture's width over its height as the camera sends it, to find
  /// it inside the space.
  final double aspect;

  /// A box smaller than this, as a fraction of the picture, is a click.
  static const minBox = 0.03;

  @override
  State<PtzVideo> createState() => _PtzVideoState();
}

class _PtzVideoState extends State<PtzVideo> {
  bool _supported = false;

  // Picture-relative (0..1) drag corners while a box is drawn.
  Offset? _from, _to;
  // Where the last click landed, shown as a ring for a moment.
  Offset? _mark;
  Timer? _markTimer;
  String? _note;
  bool _noteIsError = false;
  bool _toldApproximate = false;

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
    super.dispose();
  }

  Future<void> _load() async {
    final src = widget.source;
    if (src == null) return;
    // A camera that can't be reached reports no PTZ.
    final info = await CameraCaps.ptz(src, widget.cameraId);
    if (mounted) setState(() => _supported = info.supported);
  }

  /// The picture's rectangle inside a box of [size], as the video fits it.
  Rect _picture(Size size) => TurnedPicture.pictureRect(
    size,
    aspect: widget.aspect,
    turn: widget.turn,
    cover: widget.cover,
  );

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

  /// Points the camera at [x], [y] on the picture as shown, with a box
  /// [w] by [h] of it to zoom to.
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
    // The camera counts on its own picture, which the app may show turned.
    final at = TurnedPicture.toCamera(Offset(x, y), widget.turn);
    final side = TurnedPicture.sideways(widget.turn);
    try {
      final r = await widget.source!.ptzPoint(
        widget.cameraId,
        x: at.dx,
        y: at.dy,
        w: side ? h : w,
        h: side ? w : h,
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

  @override
  Widget build(BuildContext context) {
    final point = widget.pointing && _supported && widget.source != null;
    return Stack(
      fit: StackFit.expand,
      children: [
        ZoomableVideo(
          memoryKey: widget.zoomKey,
          compact: widget.compact,
          pan: !point,
          // Pointing happens inside the zoomed picture, so a click lands on
          // the right spot of the whole picture however far it is zoomed.
          child: point ? _pointArea() : widget.child,
        ),
        if (point && (!widget.compact || (_note != null && _noteIsError)))
          Positioned(
            left: 8,
            top: widget.compact ? 36 : 8,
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
                          'Click to centre · drag a box to zoom the camera '
                              '(right to left zooms out) · wheel zooms the '
                              'picture',
                      style: TextStyle(
                        color: _noteIsError && _note != null
                            ? VideoColors.error
                            : Colors.white,
                        fontSize: 12,
                      ),
                    ),
                  ),
                ),
              ),
            ),
          ),
      ],
    );
  }

  Widget _pointArea() => LayoutBuilder(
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
                'drag a box to zoom in on it.',
            child: MouseRegion(
              cursor: SystemMouseCursors.precise,
              child: GestureDetector(
                key: const ValueKey('ptz-point-area'),
                behavior: HitTestBehavior.opaque,
                // The box starts where the finger went down, not where the
                // drag was recognised.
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
          if (from != null && to != null)
            Positioned.fromRect(
              rect: Rect.fromPoints(toPx(from), toPx(to)),
              child: IgnorePointer(
                child: DecoratedBox(
                  decoration: BoxDecoration(
                    color: Colors.white.withValues(alpha: 0.12),
                    border: Border.all(
                      color: to.dx < from.dx
                          ? VideoColors.on
                          : VideoColors.mark,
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
                      BorderSide(color: VideoColors.mark, width: 2),
                    ),
                  ),
                ),
              ),
            ),
        ],
      );
    },
  );
}
