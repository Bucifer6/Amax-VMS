import 'package:material_ui/material_ui.dart';

import 'theme.dart';

/// The words for each priority, most urgent last.
String priorityLabel(int priority) => switch (priority) {
  >= 4 => 'Critical',
  3 => 'High',
  2 => 'Normal',
  _ => 'Low',
};

/// A different shape for each priority, so it reads without colour.
IconData priorityIcon(int priority) => switch (priority) {
  >= 4 => Icons.crisis_alert,
  3 => Icons.priority_high,
  2 => Icons.info_outline,
  _ => Icons.low_priority,
};

/// The colour of each priority, light and dark. Critical is the alarm red
/// and high the fault amber.
/// Critical and high fill their badge, with white or near-black words on
/// it; normal and low are outlined in their colour on the surface. Either
/// way the words reach WCAG AA contrast (4.5:1).
class PriorityColors extends ThemeExtension<PriorityColors> {
  const PriorityColors({
    required this.critical,
    required this.high,
    required this.normal,
    required this.low,
  });

  final Color critical, high, normal, low;

  static final light = PriorityColors(
    critical: StateColors.light.alarm,
    high: StateColors.light.fault,
    normal: AmaxBrand.navy,
    low: const Color(0xFF556071),
  );

  static final dark = PriorityColors(
    critical: StateColors.dark.alarm,
    high: StateColors.dark.fault,
    normal: AmaxBrand.accentLight,
    low: const Color(0xFFA3ADBA),
  );

  /// Muted blue and grey for normal and low, so the red and amber of
  /// critical and high stand out in a dimmed room.
  static final controlRoom = PriorityColors(
    critical: StateColors.controlRoom.alarm,
    high: StateColors.controlRoom.fault,
    normal: StateColors.controlRoom.motion,
    low: StateColors.controlRoom.normal,
  );

  Color of(int priority) => switch (priority) {
    >= 4 => critical,
    3 => high,
    2 => normal,
    _ => low,
  };

  static PriorityColors read(BuildContext context) {
    final theme = Theme.of(context);
    return theme.extension<PriorityColors>() ??
        (theme.brightness == Brightness.dark ? dark : light);
  }

  @override
  PriorityColors copyWith({
    Color? critical,
    Color? high,
    Color? normal,
    Color? low,
  }) => PriorityColors(
    critical: critical ?? this.critical,
    high: high ?? this.high,
    normal: normal ?? this.normal,
    low: low ?? this.low,
  );

  @override
  PriorityColors lerp(PriorityColors? other, double t) => other == null
      ? this
      : PriorityColors(
          critical: Color.lerp(critical, other.critical, t)!,
          high: Color.lerp(high, other.high, t)!,
          normal: Color.lerp(normal, other.normal, t)!,
          low: Color.lerp(low, other.low, t)!,
        );
}

/// Whether a priority's badge is filled with its colour (critical and
/// high) rather than outlined in it.
bool priorityFilled(int priority) => priority >= 3;

/// The colours a priority's badge is drawn in: its background and its
/// words and icon.
({Color fill, Color text, Color border}) priorityBadgeColors(
  BuildContext context,
  int priority,
) {
  final color = PriorityColors.read(context).of(priority);
  if (priorityFilled(priority)) {
    return (fill: color, text: readableOn(color), border: color);
  }
  return (
    fill: Theme.of(context).colorScheme.surfaceContainerLowest,
    text: color,
    border: color,
  );
}

/// How urgent an alarm is: its priority's colour, icon and word together,
/// so it reads without colour too.
class PriorityBadge extends StatelessWidget {
  const PriorityBadge(this.priority, {super.key, this.dense = false});

  /// 1 (low) to 4 (critical).
  final int priority;

  /// Smaller, for event lists and video tiles.
  final bool dense;

  @override
  Widget build(BuildContext context) {
    final c = priorityBadgeColors(context, priority);
    final label = priorityLabel(priority);
    final style =
        (dense
                ? Theme.of(context).textTheme.labelSmall
                : Theme.of(context).textTheme.labelMedium)
            ?.copyWith(color: c.text, fontWeight: FontWeight.w700, height: 1.2);
    return Semantics(
      label: '$label priority',
      excludeSemantics: true,
      child: Container(
        padding: EdgeInsets.symmetric(
          horizontal: dense ? 5 : 7,
          vertical: dense ? 1 : 2,
        ),
        decoration: BoxDecoration(
          color: c.fill,
          border: Border.all(color: c.border),
          borderRadius: BorderRadius.circular(Corners.small),
        ),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Icon(priorityIcon(priority), size: dense ? 12 : 14, color: c.text),
            SizedBox(width: dense ? 3 : Space.xs),
            // In a narrow place with large text the word is cut short
            // rather than spilling out; the icon, colour and screen
            // reader label still say it.
            Flexible(
              child: Text(
                label,
                style: style,
                maxLines: 1,
                softWrap: false,
                overflow: TextOverflow.ellipsis,
              ),
            ),
          ],
        ),
      ),
    );
  }
}
