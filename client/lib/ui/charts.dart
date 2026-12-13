/// Simple bar charts for reports, drawn without a chart package. Every bar
/// has its number on it and a tooltip that says it in words, and the
/// priorities differ in pattern as well as colour, so the charts read
/// without colour too.
library;

import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';

import 'priority.dart';

/// One bar of a [StackedBarChart]: its label under it, the words of its
/// tooltip, and how many of each priority (1 low to 4 critical) it holds.
class StackedBar {
  const StackedBar({
    required this.label,
    required this.tooltip,
    required this.byPriority,
  });

  final String label, tooltip;
  final Map<int, int> byPriority;

  int get total => byPriority.values.fold(0, (a, b) => a + b);
}

/// Paints one priority's part of a bar: critical solid, high striped,
/// normal dotted and low outlined, each in the priority's colour.
void paintPriorityPattern(Canvas canvas, Rect r, int priority, Color color) {
  if (r.isEmpty) return;
  canvas.save();
  canvas.clipRect(r);
  final line = Paint()
    ..color = color
    ..strokeWidth = 1.5
    ..style = PaintingStyle.stroke;
  switch (priority) {
    case >= 4:
      canvas.drawRect(r, Paint()..color = color);
    case 3:
      canvas.drawRect(r, Paint()..color = color.withValues(alpha: 0.35));
      for (var x = r.left - r.height; x < r.right; x += 5) {
        canvas.drawLine(Offset(x, r.bottom), Offset(x + r.height, r.top), line);
      }
    case 2:
      canvas.drawRect(r, Paint()..color = color.withValues(alpha: 0.25));
      final dot = Paint()..color = color;
      for (var y = r.top + 2.5; y < r.bottom; y += 5) {
        for (var x = r.left + 2.5; x < r.right; x += 5) {
          canvas.drawCircle(Offset(x, y), 1.2, dot);
        }
      }
    default:
      canvas.drawRect(r, Paint()..color = color.withValues(alpha: 0.12));
      canvas.drawRect(r.deflate(0.75), line);
  }
  canvas.restore();
}

class _SegmentsPainter extends CustomPainter {
  _SegmentsPainter(this.byPriority, this.max, this.colors);

  final Map<int, int> byPriority;
  final int max;
  final PriorityColors colors;

  @override
  void paint(Canvas canvas, Size size) {
    if (max <= 0) return;
    var bottom = size.height;
    // Most urgent at the foot of the bar, where it is easiest to compare.
    for (var p = 4; p >= 1; p--) {
      final n = byPriority[p] ?? 0;
      if (n <= 0) continue;
      final h = size.height * n / max;
      paintPriorityPattern(
        canvas,
        Rect.fromLTWH(0, bottom - h, size.width, h),
        p,
        colors.of(p),
      );
      bottom -= h;
    }
  }

  @override
  bool shouldRepaint(_SegmentsPainter old) =>
      old.max != max || old.byPriority != byPriority || old.colors != colors;
}

/// A swatch of a priority's pattern, its icon and its word, for chart
/// legends.
class PriorityLegend extends StatelessWidget {
  const PriorityLegend({super.key});

  @override
  Widget build(BuildContext context) {
    final colors = PriorityColors.read(context);
    final style = Theme.of(context).textTheme.labelMedium;
    return Wrap(
      spacing: 16,
      runSpacing: 6,
      children: [
        for (var p = 4; p >= 1; p--)
          Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              SizedBox(
                width: 16,
                height: 16,
                child: CustomPaint(
                  painter: _SegmentsPainter({p: 1}, 1, colors),
                ),
              ),
              const SizedBox(width: 4),
              Icon(priorityIcon(p), size: 14, color: colors.of(p)),
              const SizedBox(width: 2),
              Text(priorityLabel(p), style: style),
            ],
          ),
      ],
    );
  }
}

/// Columns of bars side by side, with the number above each bar and its
/// label below. When there are too many to fit, the chart scrolls
/// sideways.
class _Columns extends StatelessWidget {
  const _Columns({
    required this.count,
    required this.bar,
    required this.value,
    required this.label,
    required this.tooltip,
    required this.semantics,
    this.height = 160,
  });

  final int count;
  final Widget Function(int i) bar;
  final String Function(int i) value, label, tooltip, semantics;
  final double height;

  /// The narrowest a bar gets before the chart scrolls, and the widest
  /// it gets when there are few.
  static const minWidth = 14.0, maxWidth = 64.0;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final small = theme.textTheme.labelSmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
      fontFeatures: const [FontFeature.tabularFigures()],
    );
    return LayoutBuilder(
      builder: (context, box) {
        final fit = box.maxWidth.isFinite ? box.maxWidth / count : minWidth;
        final width = fit.clamp(minWidth, maxWidth).toDouble();
        final row = Row(
          crossAxisAlignment: CrossAxisAlignment.end,
          children: [
            for (var i = 0; i < count; i++)
              SizedBox(
                width: width,
                child: Tooltip(
                  message: tooltip(i),
                  child: Semantics(
                    label: semantics(i),
                    excludeSemantics: true,
                    child: Padding(
                      padding: EdgeInsets.symmetric(
                        horizontal: width > 24 ? 3 : 1,
                      ),
                      child: Column(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          SizedBox(
                            height: 14,
                            child: FittedBox(
                              fit: BoxFit.scaleDown,
                              child: Text(value(i), style: small),
                            ),
                          ),
                          SizedBox(height: height, child: bar(i)),
                          const SizedBox(height: 2),
                          SizedBox(
                            height: 14,
                            child: FittedBox(
                              fit: BoxFit.scaleDown,
                              child: Text(label(i), style: small),
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ),
          ],
        );
        if (width * count <= box.maxWidth + 0.5) return row;
        return SingleChildScrollView(
          scrollDirection: Axis.horizontal,
          child: row,
        );
      },
    );
  }
}

/// Bars stacked by priority, such as alarms by day.
class StackedBarChart extends StatelessWidget {
  const StackedBarChart({super.key, required this.bars, this.height = 160});

  final List<StackedBar> bars;
  final double height;

  @override
  Widget build(BuildContext context) {
    final colors = PriorityColors.read(context);
    final line = Theme.of(context).colorScheme.outlineVariant;
    final max = bars.fold(0, (m, b) => math.max(m, b.total));
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _Columns(
          count: bars.length,
          height: height,
          value: (i) => bars[i].total == 0 ? '' : '${bars[i].total}',
          label: (i) => bars[i].label,
          tooltip: (i) => bars[i].tooltip,
          semantics: (i) => bars[i].tooltip,
          bar: (i) => DecoratedBox(
            decoration: BoxDecoration(
              border: Border(bottom: BorderSide(color: line)),
            ),
            child: CustomPaint(
              painter: _SegmentsPainter(bars[i].byPriority, max, colors),
              size: Size.infinite,
            ),
          ),
        ),
        const SizedBox(height: 8),
        const PriorityLegend(),
      ],
    );
  }
}

/// One bar of a [BarChart] or [BarList].
class ChartBar {
  const ChartBar({
    required this.label,
    required this.value,
    required this.tooltip,
    this.icon,
    this.color,
  });

  final String label, tooltip;
  final int value;
  final IconData? icon;

  /// The bar's colour; the theme's primary colour when null.
  final Color? color;
}

/// Upright bars of one colour, such as alarms by hour of day.
class BarChart extends StatelessWidget {
  const BarChart({super.key, required this.bars, this.height = 120});

  final List<ChartBar> bars;
  final double height;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final max = bars.fold(0, (m, b) => math.max(m, b.value));
    return _Columns(
      count: bars.length,
      height: height,
      value: (i) => bars[i].value == 0 ? '' : '${bars[i].value}',
      label: (i) => bars[i].label,
      tooltip: (i) => bars[i].tooltip,
      semantics: (i) => bars[i].tooltip,
      bar: (i) => DecoratedBox(
        decoration: BoxDecoration(
          border: Border(bottom: BorderSide(color: scheme.outlineVariant)),
        ),
        child: Align(
          alignment: Alignment.bottomCenter,
          child: FractionallySizedBox(
            heightFactor: max == 0 ? 0 : bars[i].value / max,
            widthFactor: 1,
            child: ColoredBox(color: bars[i].color ?? scheme.primary),
          ),
        ),
      ),
    );
  }
}

/// Bars lying down, one a line with its label in front and its number
/// after it, such as alarms by kind.
class BarList extends StatelessWidget {
  const BarList({super.key, required this.bars});

  final List<ChartBar> bars;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final max = bars.fold(0, (m, b) => math.max(m, b.value));
    final numbers = theme.textTheme.bodyMedium?.copyWith(
      fontFeatures: const [FontFeature.tabularFigures()],
    );
    return LayoutBuilder(
      builder: (context, box) {
        // On narrow screens each label goes above its bar, so it can be
        // read whole.
        final stacked = box.maxWidth < 420;
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (final b in bars)
              Tooltip(
                message: b.tooltip,
                child: Semantics(
                  label: b.tooltip,
                  excludeSemantics: true,
                  child: Padding(
                    padding: EdgeInsets.symmetric(vertical: stacked ? 5 : 3),
                    child: _row(context, b, max, numbers, stacked),
                  ),
                ),
              ),
          ],
        );
      },
    );
  }

  Widget _row(
    BuildContext context,
    ChartBar b,
    int max,
    TextStyle? numbers,
    bool stacked,
  ) {
    final theme = Theme.of(context);
    final label = Row(
      children: [
        if (b.icon != null) ...[
          Icon(b.icon, size: 16, color: theme.colorScheme.onSurfaceVariant),
          const SizedBox(width: 6),
        ],
        Expanded(
          child: Text(
            b.label,
            maxLines: stacked ? 2 : 1,
            overflow: TextOverflow.ellipsis,
          ),
        ),
      ],
    );
    final bar = Row(
      children: [
        Expanded(
          child: Align(
            alignment: Alignment.centerLeft,
            child: FractionallySizedBox(
              widthFactor: max == 0 ? 0 : math.max(b.value / max, 0.01),
              child: Container(
                height: 14,
                decoration: BoxDecoration(
                  color: b.color ?? theme.colorScheme.primary,
                  borderRadius: BorderRadius.circular(3),
                ),
              ),
            ),
          ),
        ),
        SizedBox(
          width: 56,
          child: Text('${b.value}', textAlign: TextAlign.end, style: numbers),
        ),
      ],
    );
    if (stacked) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [label, const SizedBox(height: 2), bar],
      );
    }
    return Row(
      children: [
        Expanded(flex: 4, child: label),
        const SizedBox(width: 8),
        Expanded(flex: 3, child: bar),
      ],
    );
  }
}
