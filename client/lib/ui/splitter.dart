import 'package:flutter/gestures.dart' show DragStartBehavior;
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import 'theme.dart';

/// An upright bar between two panes that changes the width of the one on
/// its left. Drag it with a mouse or finger; with the keyboard, the left
/// and right arrows move it by [step], Home and End to either end. A
/// double-click puts it back with [onReset]. Screen readers hear it as a
/// slider: "[label], 256 pixels".
class PaneSplitter extends StatefulWidget {
  const PaneSplitter({
    super.key,
    required this.value,
    required this.min,
    required this.max,
    required this.onChanged,
    required this.onReset,
    this.onChangeEnd,
    this.step = 16,
    this.label = 'Camera list width',
    this.tooltip = 'Drag to resize the camera list',
  });

  /// How wide the pane on the left is now.
  final double value;
  final double min;
  final double max;

  /// How far one arrow key press moves it.
  final double step;

  /// Each new width, as the splitter moves.
  final ValueChanged<double> onChanged;

  /// The splitter stopped: the drag ended, or a key moved it.
  final VoidCallback? onChangeEnd;

  /// A double-click: back to the usual width.
  final VoidCallback onReset;

  final String label;
  final String tooltip;

  /// How wide the splitter is.
  static const thickness = 8.0;

  @override
  State<PaneSplitter> createState() => _PaneSplitterState();
}

class _PaneSplitterState extends State<PaneSplitter> {
  bool _hover = false;
  bool _focused = false;
  bool _dragging = false;

  /// The width when the drag started, and how far it has gone since.
  double _start = 0;
  double _moved = 0;

  /// The width last asked for. Keys can come faster than frames, so each
  /// press moves on from here rather than from [PaneSplitter.value].
  late double _now = widget.value;

  @override
  void didUpdateWidget(PaneSplitter old) {
    super.didUpdateWidget(old);
    _now = widget.value;
  }

  double _fit(double w) => w.clamp(widget.min, widget.max).toDouble();

  String _px(double w) => '${w.round()} pixels';

  void _moveTo(double w) {
    final to = _fit(w);
    if (to == _now) return;
    _now = to;
    widget.onChanged(to);
    widget.onChangeEnd?.call();
  }

  KeyEventResult _key(FocusNode _, KeyEvent event) {
    if (event is! KeyDownEvent && event is! KeyRepeatEvent) {
      return KeyEventResult.ignored;
    }
    final rtl = Directionality.of(context) == TextDirection.rtl;
    final key = event.logicalKey;
    final double? to;
    if (key == LogicalKeyboardKey.arrowLeft) {
      to = _now + (rtl ? widget.step : -widget.step);
    } else if (key == LogicalKeyboardKey.arrowRight) {
      to = _now + (rtl ? -widget.step : widget.step);
    } else if (key == LogicalKeyboardKey.home) {
      to = widget.min;
    } else if (key == LogicalKeyboardKey.end) {
      to = widget.max;
    } else {
      to = null;
    }
    if (to == null) return KeyEventResult.ignored;
    _moveTo(to);
    return KeyEventResult.handled;
  }

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final rtl = Directionality.of(context) == TextDirection.rtl;
    final active = _focused || _dragging;
    final up = _fit(widget.value + widget.step);
    final down = _fit(widget.value - widget.step);
    // The line thickens under the mouse, and turns the focus colour while
    // it has the keyboard or is being dragged.
    final line = Center(
      child: Container(
        width: active ? 3 : (_hover ? 2 : 1),
        color: active
            ? scheme.primary
            : (_hover ? scheme.outline : Theme.of(context).dividerColor),
      ),
    );
    // For screen readers, a slider and nothing else: the tooltip is for
    // the mouse.
    return Semantics(
      container: true,
      slider: true,
      focusable: true,
      focused: _focused,
      excludeSemantics: true,
      label: widget.label,
      value: _px(widget.value),
      increasedValue: up == widget.value ? null : _px(up),
      decreasedValue: down == widget.value ? null : _px(down),
      onIncrease: up == widget.value ? null : () => _moveTo(up),
      onDecrease: down == widget.value ? null : () => _moveTo(down),
      child: Focus(
        onKeyEvent: _key,
        onFocusChange: (f) => setState(() => _focused = f),
        child: Tooltip(
          message: widget.tooltip,
          waitDuration: const Duration(milliseconds: 500),
          child: MouseRegion(
            cursor: SystemMouseCursors.resizeColumn,
            onEnter: (_) => setState(() => _hover = true),
            onExit: (_) => setState(() => _hover = false),
            child: GestureDetector(
              behavior: HitTestBehavior.opaque,
              // The list follows the pointer from where it went down.
              dragStartBehavior: DragStartBehavior.down,
              onDoubleTap: widget.onReset,
              onHorizontalDragStart: (_) => setState(() {
                _dragging = true;
                _start = _now;
                _moved = 0;
              }),
              onHorizontalDragUpdate: (d) {
                _moved += rtl ? -d.delta.dx : d.delta.dx;
                final to = _fit(_start + _moved);
                if (to == _now) return;
                _now = to;
                widget.onChanged(to);
              },
              onHorizontalDragEnd: (_) => _endDrag(),
              onHorizontalDragCancel: _endDrag,
              child: SizedBox(width: PaneSplitter.thickness, child: line),
            ),
          ),
        ),
      ),
    );
  }

  void _endDrag() {
    if (!_dragging) return;
    setState(() => _dragging = false);
    widget.onChangeEnd?.call();
  }
}

/// What stays at the edge when a side pane is hidden: a narrow strip, the
/// whole of it a button ([tooltip], "Show camera list"), with an arrow and
/// [label] written upwards. At least 28 pixels wide; wider with large
/// text, so the word still fits.
class FoldedPaneStrip extends StatelessWidget {
  const FoldedPaneStrip({
    super.key,
    required this.onOpen,
    this.focusNode,
    this.label = 'Cameras',
    this.tooltip = 'Show camera list',
  });

  final VoidCallback onOpen;

  /// The strip's focus, so the keyboard can be handed to it when the
  /// pane is hidden.
  final FocusNode? focusNode;
  final String label;
  final String tooltip;

  /// The strip's width at the usual text size.
  static const width = 28.0;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    // One button for screen readers, "Show camera list"; the tooltip and
    // the word inside aren't read out as well.
    return Semantics(
      container: true,
      button: true,
      label: tooltip,
      onTap: onOpen,
      excludeSemantics: true,
      child: Tooltip(
        message: tooltip,
        child: Material(
          color: theme.colorScheme.surfaceContainerLow,
          child: InkWell(
            focusNode: focusNode,
            onTap: onOpen,
            child: ConstrainedBox(
              constraints: const BoxConstraints(minWidth: width),
              child: Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: Space.xs,
                  vertical: Space.sm,
                ),
                child: Column(
                  children: [
                    const Icon(Icons.chevron_right, size: 20),
                    const SizedBox(height: Space.sm),
                    Flexible(
                      child: RotatedBox(
                        quarterTurns: 3,
                        child: Text(
                          label,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: theme.textTheme.labelMedium,
                        ),
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}
