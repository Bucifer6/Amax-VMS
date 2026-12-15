import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import 'turned_picture.dart';

/// A camera's video as the app shows it: [video] turned clockwise by
/// [turn] (see [Camera.turn]), with the privacy [zones] the app covers
/// drawn on the camera's own picture inside the turn, so they turn with
/// it. The video is [width] by [height] as the camera sends it; [cover]
/// is true when [video] fills its space rather than fitting inside it.
/// Live video and playback both show a camera through it.
class TurnedVideo extends StatelessWidget {
  const TurnedVideo({
    super.key,
    required this.turn,
    required this.width,
    required this.height,
    required this.video,
    this.zones = const [],
    this.cover = false,
  });

  final int turn;
  final int width, height;
  final Widget video;
  final List<Zone> zones;
  final bool cover;

  @override
  Widget build(BuildContext context) => TurnedPicture(
    turn: turn,
    aspect: width > 0 && height > 0 ? width / height : 0,
    child: zones.isEmpty
        ? video
        : Stack(
            fit: StackFit.expand,
            children: [
              video,
              PrivacyOverlay(
                zones: zones,
                videoWidth: width,
                videoHeight: height,
                cover: cover,
              ),
            ],
          ),
  );
}

/// Covers a camera's privacy zones on its video, for cameras that can't
/// hide them themselves. The video is [videoWidth] by [videoHeight],
/// shown filling the box ([cover]) or fitting inside it.
class PrivacyOverlay extends StatelessWidget {
  const PrivacyOverlay({
    super.key,
    required this.zones,
    required this.videoWidth,
    required this.videoHeight,
    this.cover = false,
  });

  final List<Zone> zones;
  final int videoWidth, videoHeight;
  final bool cover;

  @override
  Widget build(BuildContext context) => IgnorePointer(
    child: CustomPaint(
      key: const ValueKey('privacy-overlay'),
      size: Size.infinite,
      painter: _PrivacyPainter(zones, videoWidth, videoHeight, cover),
    ),
  );
}

/// The zones the app must cover for a camera: none when the camera hides
/// them itself.
List<Zone> appPrivacyZones(Camera? c) {
  final p = c?.privacy;
  if (p == null || p.onCamera) return const [];
  return p.zones;
}

class _PrivacyPainter extends CustomPainter {
  _PrivacyPainter(this.zones, this.w, this.h, this.cover);
  final List<Zone> zones;
  final int w, h;
  final bool cover;

  @override
  void paint(Canvas canvas, Size size) {
    if (zones.isEmpty || size.isEmpty) return;
    // Where the picture sits in the box, as the video view draws it.
    final vw = w > 0 ? w.toDouble() : 16, vh = h > 0 ? h.toDouble() : 9;
    final sx = size.width / vw, sy = size.height / vh;
    final s = cover ? (sx > sy ? sx : sy) : (sx < sy ? sx : sy);
    final dw = vw * s, dh = vh * s;
    final left = (size.width - dw) / 2, top = (size.height - dh) / 2;
    canvas.save();
    canvas.clipRect(Offset.zero & size);
    final paint = Paint()..color = const Color(0xFF000000);
    for (final z in zones) {
      if (z.points.length < 3) continue;
      final path = Path()
        ..addPolygon([
          for (final p in z.points) Offset(left + p.dx * dw, top + p.dy * dh),
        ], true);
      canvas.drawPath(path, paint);
    }
    canvas.restore();
  }

  @override
  bool shouldRepaint(_PrivacyPainter old) =>
      old.zones != zones || old.w != w || old.h != h || old.cover != cover;
}
