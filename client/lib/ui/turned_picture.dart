import 'package:material_ui/material_ui.dart';

import 'theme.dart';

/// A camera's picture turned clockwise by [turn] degrees (0, 90, 180 or
/// 270), as an admin set it for a camera that can't turn its own picture
/// (see Camera.turn).
///
/// [child] draws the picture as the camera sends it, filling the space it
/// is given; anything drawn with it in the picture's own coordinates,
/// such as privacy zones, turns with it. Turned 90° or 270°, the picture
/// keeps its shape and fits inside the space: a 16:9 picture shows 9:16,
/// with bars beside it, never stretched or cut. Turned 180°, it fills the
/// space as the child does unturned.
///
/// The child stays in place when the turn changes, so live video carries
/// on without starting again.
class TurnedPicture extends StatelessWidget {
  const TurnedPicture({
    super.key,
    required this.turn,
    required this.child,
    this.aspect = 0,
  });

  /// Clockwise degrees: 0, 90, 180 or 270. Any other value is 0.
  final int turn;

  /// The picture's width over its height as the camera sends it; 0 when
  /// not known, when the child fits itself into the turned space.
  final double aspect;
  final Widget child;

  /// Quarter turns clockwise for [turn], 0 to 3.
  static int quarters(int turn) => switch (turn) {
    90 => 1,
    180 => 2,
    270 => 3,
    _ => 0,
  };

  /// Whether [turn] swaps the picture's width and height.
  static bool sideways(int turn) => quarters(turn).isOdd;

  /// The picture's width over its height as shown, turned by [turn].
  static double shownAspect(double aspect, int turn) =>
      sideways(turn) && aspect > 0 ? 1 / aspect : aspect;

  /// Where a picture of [aspect] (as the camera sends it; 16:9 when not
  /// known) shows in a space of [size] once turned by [turn]: filling the
  /// space with [cover], else fitted inside it. A sideways picture always
  /// fits inside, as [TurnedPicture] shows it.
  static Rect pictureRect(
    Size size, {
    required double aspect,
    int turn = 0,
    bool cover = false,
  }) {
    final a = shownAspect(aspect > 0 ? aspect : 16 / 9, turn);
    final fill = cover && !sideways(turn);
    var w = size.width, h = size.width / a;
    if (fill ? h < size.height : h > size.height) {
      h = size.height;
      w = h * a;
    }
    return Rect.fromLTWH((size.width - w) / 2, (size.height - h) / 2, w, h);
  }

  /// A point on the picture as shown, from 0,0 (top left) to 1,1, as the
  /// same point on the picture the camera sends.
  static Offset toCamera(Offset p, int turn) => switch (quarters(turn)) {
    1 => Offset(p.dy, 1 - p.dx),
    2 => Offset(1 - p.dx, 1 - p.dy),
    3 => Offset(1 - p.dy, p.dx),
    _ => p,
  };

  /// A point on the picture the camera sends as the same point on the
  /// picture as shown.
  static Offset toShown(Offset p, int turn) => switch (quarters(turn)) {
    1 => Offset(1 - p.dy, p.dx),
    2 => Offset(1 - p.dx, 1 - p.dy),
    3 => Offset(p.dy, 1 - p.dx),
    _ => p,
  };

  /// A box on the picture the camera sends as the same box as shown.
  static Rect rectToShown(Rect r, int turn) =>
      Rect.fromPoints(toShown(r.topLeft, turn), toShown(r.bottomRight, turn));

  /// The camera's own pan (right) and tilt (up) for a move the user sees
  /// on the picture as shown, so an arrow moves the way it points.
  static (double, double) panTilt(int turn, double pan, double tilt) {
    // 0 - x rather than -x: no "-0.0" for an axis that doesn't move.
    return switch (quarters(turn)) {
      1 => (0 - tilt, pan),
      2 => (0 - pan, 0 - tilt),
      3 => (tilt, 0 - pan),
      _ => (pan, tilt),
    };
  }

  @override
  Widget build(BuildContext context) {
    final q = quarters(turn);
    return LayoutBuilder(
      builder: (context, box) {
        final bounded = box.hasBoundedWidth && box.hasBoundedHeight;
        Size? size;
        if (bounded) {
          size = q.isOdd && aspect > 0
              ? pictureRect(box.biggest, aspect: aspect, turn: turn).size
              : box.biggest;
        }
        return Center(
          child: SizedBox(
            width: size?.width,
            height: size?.height,
            child: RotatedBox(quarterTurns: q, child: child),
          ),
        );
      },
    );
  }
}

/// Says a picture is shown as the camera sends it, where the apps show it
/// turned: in the editors that draw on the camera's own picture.
class UnturnedNote extends StatelessWidget {
  const UnturnedNote({super.key});

  static const text = 'Shown as the camera sends it.';

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final color = theme.colorScheme.onSurfaceVariant;
    return Row(
      key: const ValueKey('unturned-note'),
      children: [
        Icon(Icons.screen_rotation_alt, size: 16, color: color),
        const SizedBox(width: Space.iconGap),
        Expanded(
          child: Text(
            text,
            style: theme.textTheme.bodySmall?.copyWith(color: color),
          ),
        ),
      ],
    );
  }
}
