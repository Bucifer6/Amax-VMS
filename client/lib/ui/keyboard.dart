import 'package:flutter/foundation.dart' show defaultTargetPlatform;
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../state/views.dart' show TileRect;

/// Keyboard operation: the keys the app acts on, the rules for when they
/// work, and the sheet that lists them.
///
/// The shell maps keys to the intents here, and acts on them for the page
/// that is open. A key never works while a text box has the keyboard,
/// except Esc and Ctrl+K (Cmd+K on a Mac), so typing a name is never taken
/// as a command. Space, Enter and the arrow keys ("plain" keys) stay with
/// the focused button, tick box or menu, and only reach the app's
/// shortcuts while the page itself, a video tile or an alarm row has the
/// keyboard.

/// True on a Mac, iPad or iPhone, where the keys read Cmd and Option.
bool get isApple =>
    defaultTargetPlatform == TargetPlatform.macOS ||
    defaultTargetPlatform == TargetPlatform.iOS;

/// The command key: Cmd on a Mac, Ctrl elsewhere.
String get commandKey => isApple ? 'Cmd' : 'Ctrl';

/// The page key: Option on a Mac, Alt elsewhere.
String get pageKey => isApple ? 'Option' : 'Alt';

/// Whether a text box has the keyboard, so keys are left to it.
bool isTyping() {
  final context = FocusManager.instance.primaryFocus?.context;
  if (context == null) return false;
  return context.widget is EditableText ||
      context.findAncestorWidgetOfExactType<EditableText>() != null;
}

/// A focus node the app's plain keys act on: the shell itself, a video
/// tile or an alarm row. Any other focused control keeps Space, Enter and
/// the arrow keys for itself.
class KeyFocusNode extends FocusNode {
  KeyFocusNode({super.debugLabel, super.skipTraversal});
}

/// Whether the keyboard is on the page, a tile or an alarm row, rather
/// than on a button, tick box, menu or text box.
bool keysOnTarget() => FocusManager.instance.primaryFocus is KeyFocusNode;

/// A key the app acts on.
abstract class AppKeyIntent extends Intent {
  const AppKeyIntent({this.plain = false});

  /// Space, Enter or an arrow key: see [keysOnTarget].
  final bool plain;

  /// Whether it still works while a text box has the keyboard.
  bool get whileTyping => false;
}

/// Ctrl+K: opens the command palette.
class PaletteIntent extends AppKeyIntent {
  const PaletteIntent();

  @override
  bool get whileTyping => true;
}

/// ?: shows the keyboard shortcuts.
class ShortcutsIntent extends AppKeyIntent {
  const ShortcutsIntent();
}

/// Ctrl+W (Cmd+W on a Mac): closes the open tab, such as System health.
/// It works from a text box too, as in a browser.
class CloseTabIntent extends AppKeyIntent {
  const CloseTabIntent();

  @override
  bool get whileTyping => true;
}

/// Alt+1 to Alt+7: goes to a page, counted from 0 in the page bar's order.
class PageIntent extends AppKeyIntent {
  const PageIntent(this.index);

  final int index;
}

/// Esc in a text box on a page: leaves the box, so the keys work again.
/// On Live, it also puts an enlarged tile back in its place.
class LeaveFieldIntent extends AppKeyIntent {
  const LeaveFieldIntent();

  @override
  bool get whileTyping => true;
}

/// An arrow key on Live: selects the next tile that way.
class MoveTileIntent extends AppKeyIntent {
  const MoveTileIntent(this.direction) : super(plain: true);

  final TraversalDirection direction;
}

/// 1 to 9 on Live: selects that tile, counted from 0.
class SelectTileIntent extends AppKeyIntent {
  const SelectTileIntent(this.index);

  final int index;
}

/// Enter on Live: opens the selected tile's camera page.
class OpenTileIntent extends AppKeyIntent {
  const OpenTileIntent() : super(plain: true);
}

/// Z on Live: enlarges the selected tile over the whole grid, or puts it
/// back.
class EnlargeTileIntent extends AppKeyIntent {
  const EnlargeTileIntent();
}

/// Delete (or Backspace, the Mac's delete key) on Live: takes the
/// selected tile off the view, with Undo.
class ClearTileIntent extends AppKeyIntent {
  const ClearTileIntent();
}

/// Ctrl+Shift and an arrow on Live: swaps the selected tile with the next
/// one that way.
class SwapTileIntent extends AppKeyIntent {
  const SwapTileIntent(this.direction);

  final TraversalDirection direction;
}

/// F11: leaves the window's full screen (as "Start in full screen" opens
/// it) on any page; otherwise, on Live, the full-screen video wall.
class FullScreenIntent extends AppKeyIntent {
  const FullScreenIntent();
}

/// Ctrl+1 to Ctrl+4 on Live: a square layout of [side] by [side] tiles.
class LayoutIntent extends AppKeyIntent {
  const LayoutIntent(this.side);

  final int side;
}

/// R on Live: the recordings of the selected tile's camera.
class TileRecordingsIntent extends AppKeyIntent {
  const TileRecordingsIntent();
}

/// / on Live: the camera search.
class FindCameraIntent extends AppKeyIntent {
  const FindCameraIntent();
}

/// J, K, Down or Up on Alarms: the next ([step] 1) or previous (-1) alarm.
class MoveAlarmIntent extends AppKeyIntent {
  const MoveAlarmIntent(this.step, {super.plain});

  final int step;
}

/// What a key does to the open alarm, as its button would.
enum AlarmCommand {
  acknowledge('A'),
  resolve('R'),
  snooze('S'),
  claim('C'),
  play('P');

  const AlarmCommand(this.key);

  /// The letter that runs it.
  final String key;
}

/// A, R, S, C or P on Alarms: a step on the open alarm.
class AlarmIntent extends AppKeyIntent {
  const AlarmIntent(this.command);

  final AlarmCommand command;
}

/// Space on Alarms: ticks or unticks the selected alarm.
class TickAlarmIntent extends AppKeyIntent {
  const TickAlarmIntent() : super(plain: true);
}

/// Enter on Alarms in a narrow window: opens the selected alarm on its
/// own page.
class OpenAlarmIntent extends AppKeyIntent {
  const OpenAlarmIntent() : super(plain: true);
}

/// Runs [onInvoke] for its key, unless a text box has the keyboard (for
/// most keys), a control has it (for plain keys), or [enabled] says no.
/// A key that does nothing here passes on to the rest of the app.
class KeyAction<T extends AppKeyIntent> extends Action<T> {
  KeyAction(this.onInvoke, {this.enabled});

  final void Function(T intent) onInvoke;
  final bool Function(T intent)? enabled;

  @override
  bool isEnabled(T intent) =>
      (intent.whileTyping || !isTyping()) &&
      (!intent.plain || keysOnTarget()) &&
      (enabled?.call(intent) ?? true);

  @override
  Object? invoke(T intent) {
    onInvoke(intent);
    return null;
  }
}

/// Maps keys to intents for a focus node of the app's own, in place of a
/// [Shortcuts] widget: that widget's focus shows to screen readers as one
/// node holding everything under it, which would hide the app's own.
class KeyMap extends ShortcutManager {
  KeyMap({super.shortcuts});

  /// For [Focus.onKeyEvent]: acts on a key from [node] or below.
  KeyEventResult onKeyEvent(FocusNode node, KeyEvent event) {
    final context = node.context;
    if (context == null) return KeyEventResult.ignored;
    return handleKeypress(context, event);
  }
}

/// Runs a callback for its key, from the focused widget or below, like
/// [CallbackShortcuts] but kept out of what screen readers see.
class KeyBindings extends StatelessWidget {
  const KeyBindings({super.key, required this.bindings, required this.child});

  final Map<ShortcutActivator, VoidCallback> bindings;
  final Widget child;

  @override
  Widget build(BuildContext context) => Focus(
    canRequestFocus: false,
    skipTraversal: true,
    includeSemantics: false,
    onKeyEvent: (node, event) {
      for (final MapEntry(key: activator, value: run) in bindings.entries) {
        if (activator.accepts(event, HardwareKeyboard.instance)) {
          run();
          return KeyEventResult.handled;
        }
      }
      return KeyEventResult.ignored;
    },
    child: child,
  );
}

const _digits = [
  LogicalKeyboardKey.digit1,
  LogicalKeyboardKey.digit2,
  LogicalKeyboardKey.digit3,
  LogicalKeyboardKey.digit4,
  LogicalKeyboardKey.digit5,
  LogicalKeyboardKey.digit6,
  LogicalKeyboardKey.digit7,
  LogicalKeyboardKey.digit8,
  LogicalKeyboardKey.digit9,
];

const _numpad = [
  LogicalKeyboardKey.numpad1,
  LogicalKeyboardKey.numpad2,
  LogicalKeyboardKey.numpad3,
  LogicalKeyboardKey.numpad4,
  LogicalKeyboardKey.numpad5,
  LogicalKeyboardKey.numpad6,
  LogicalKeyboardKey.numpad7,
  LogicalKeyboardKey.numpad8,
  LogicalKeyboardKey.numpad9,
];

/// How many pages Alt and a digit reach.
const pageKeyCount = 7;

/// Keys that work on every page. Pages use Alt (Option) and a digit on
/// every system: Ctrl and a digit belong to the Live layouts.
final Map<ShortcutActivator, Intent> globalShortcuts = {
  const SingleActivator(LogicalKeyboardKey.keyK, control: true):
      const PaletteIntent(),
  const SingleActivator(LogicalKeyboardKey.keyK, meta: true):
      const PaletteIntent(),
  for (var i = 0; i < pageKeyCount; i++)
    SingleActivator(_digits[i], alt: true): PageIntent(i),
  const CharacterActivator('?'): const ShortcutsIntent(),
  const SingleActivator(LogicalKeyboardKey.escape): const LeaveFieldIntent(),
  const SingleActivator(LogicalKeyboardKey.f11): const FullScreenIntent(),
};

/// Keys while a tab that closes is open: System health, Reports or
/// Server settings.
final Map<ShortcutActivator, Intent> tabShortcuts = {
  const SingleActivator(LogicalKeyboardKey.keyW, control: true):
      const CloseTabIntent(),
  const SingleActivator(LogicalKeyboardKey.keyW, meta: true):
      const CloseTabIntent(),
};

/// Keys on the Live page.
final Map<ShortcutActivator, Intent> liveShortcuts = {
  const SingleActivator(LogicalKeyboardKey.arrowUp): const MoveTileIntent(
    TraversalDirection.up,
  ),
  const SingleActivator(LogicalKeyboardKey.arrowDown): const MoveTileIntent(
    TraversalDirection.down,
  ),
  const SingleActivator(LogicalKeyboardKey.arrowLeft): const MoveTileIntent(
    TraversalDirection.left,
  ),
  const SingleActivator(LogicalKeyboardKey.arrowRight): const MoveTileIntent(
    TraversalDirection.right,
  ),
  for (var i = 0; i < 9; i++) ...{
    SingleActivator(_digits[i]): SelectTileIntent(i),
    SingleActivator(_numpad[i]): SelectTileIntent(i),
  },
  const SingleActivator(LogicalKeyboardKey.enter): const OpenTileIntent(),
  const SingleActivator(LogicalKeyboardKey.numpadEnter): const OpenTileIntent(),
  for (var side = 1; side <= 4; side++) ...{
    SingleActivator(_digits[side - 1], control: true): LayoutIntent(side),
    SingleActivator(_digits[side - 1], meta: true): LayoutIntent(side),
  },
  const SingleActivator(LogicalKeyboardKey.keyR): const TileRecordingsIntent(),
  const CharacterActivator('/'): const FindCameraIntent(),
  const SingleActivator(LogicalKeyboardKey.keyZ): const EnlargeTileIntent(),
  const SingleActivator(LogicalKeyboardKey.delete): const ClearTileIntent(),
  const SingleActivator(LogicalKeyboardKey.backspace): const ClearTileIntent(),
  for (final (key, way) in const [
    (LogicalKeyboardKey.arrowUp, TraversalDirection.up),
    (LogicalKeyboardKey.arrowDown, TraversalDirection.down),
    (LogicalKeyboardKey.arrowLeft, TraversalDirection.left),
    (LogicalKeyboardKey.arrowRight, TraversalDirection.right),
  ]) ...{
    SingleActivator(key, control: true, shift: true): SwapTileIntent(way),
    SingleActivator(key, meta: true, shift: true): SwapTileIntent(way),
  },
};

/// The letters that work on an open alarm, wherever it is open.
final Map<ShortcutActivator, Intent> alarmCommandShortcuts = {
  const SingleActivator(LogicalKeyboardKey.keyA): const AlarmIntent(
    AlarmCommand.acknowledge,
  ),
  const SingleActivator(LogicalKeyboardKey.keyR): const AlarmIntent(
    AlarmCommand.resolve,
  ),
  const SingleActivator(LogicalKeyboardKey.keyS): const AlarmIntent(
    AlarmCommand.snooze,
  ),
  const SingleActivator(LogicalKeyboardKey.keyC): const AlarmIntent(
    AlarmCommand.claim,
  ),
  const SingleActivator(LogicalKeyboardKey.keyP): const AlarmIntent(
    AlarmCommand.play,
  ),
};

/// Keys on the Alarms page.
final Map<ShortcutActivator, Intent> alarmShortcuts = {
  const SingleActivator(LogicalKeyboardKey.keyJ): const MoveAlarmIntent(1),
  const SingleActivator(LogicalKeyboardKey.keyK): const MoveAlarmIntent(-1),
  const SingleActivator(LogicalKeyboardKey.arrowDown): const MoveAlarmIntent(
    1,
    plain: true,
  ),
  const SingleActivator(LogicalKeyboardKey.arrowUp): const MoveAlarmIntent(
    -1,
    plain: true,
  ),
  const SingleActivator(LogicalKeyboardKey.space): const TickAlarmIntent(),
  const SingleActivator(LogicalKeyboardKey.enter): const OpenAlarmIntent(),
  ...alarmCommandShortcuts,
};

/// One line of the shortcuts sheet: the keys and what they do. Each
/// entry of [keys] is one key combination, such as ['Ctrl', 'K']; several
/// are alternatives ("J or Down"), or a range when [range] is set
/// ("1 to 9").
class ShortcutHelp {
  const ShortcutHelp(this.keys, this.text, {this.range = false});

  final List<List<String>> keys;
  final String text;
  final bool range;

  /// The keys in words, as a screen reader says them.
  String get spoken =>
      keys.map((k) => k.map(spokenKey).join(' ')).join(range ? ' to ' : ' or ');
}

/// A heading of the shortcuts sheet with its lines.
class ShortcutArea {
  const ShortcutArea(this.title, this.shortcuts);

  final String title;
  final List<ShortcutHelp> shortcuts;
}

/// A key's name in words, for screen readers.
String spokenKey(String key) => switch (key) {
  '↑' => 'Up arrow',
  '↓' => 'Down arrow',
  '←' => 'Left arrow',
  '→' => 'Right arrow',
  '?' => 'Question mark',
  '/' => 'Slash',
  '+' => 'Plus',
  '−' => 'Minus',
  '[' => 'Left bracket',
  ']' => 'Right bracket',
  _ => key,
};

/// Every shortcut by area, with the page keys named after [pages], the
/// pages in the order of the page bar.
List<ShortcutArea> shortcutAreas({List<String> pages = const []}) {
  final cmd = commandKey;
  return [
    ShortcutArea('Anywhere', [
      ShortcutHelp([
        [cmd, 'K'],
      ], 'Open the command palette: find a page, camera, view or action'),
      for (final (i, page) in pages.take(pageKeyCount).indexed)
        ShortcutHelp([
          [pageKey, '${i + 1}'],
        ], 'Go to $page'),
      ShortcutHelp([
        [cmd, 'W'],
      ], 'Close the open tab: System health, Reports or Server settings'),
      const ShortcutHelp([
        ['?'],
      ], 'Show these keyboard shortcuts'),
      const ShortcutHelp([
        ['Esc'],
      ], 'Leave a text box, or close a window'),
      const ShortcutHelp([
        ['F11'],
      ], 'Leave full screen, when the app opened in it'),
      const ShortcutHelp([
        ['Tab'],
        ['Shift', 'Tab'],
      ], 'Move between tiles, alarms, buttons and boxes'),
    ]),
    ShortcutArea('Live', [
      const ShortcutHelp([
        ['↑'],
        ['↓'],
        ['←'],
        ['→'],
      ], 'Select the next tile that way'),
      const ShortcutHelp(
        [
          ['1'],
          ['9'],
        ],
        'Select tile 1 to 9',
        range: true,
      ),
      const ShortcutHelp([
        ['Enter'],
      ], 'Open the selected tile\'s camera page'),
      const ShortcutHelp([
        ['Z'],
      ], 'Enlarge the selected tile, or put it back'),
      const ShortcutHelp([
        ['Esc'],
      ], 'Put an enlarged tile back'),
      const ShortcutHelp([
        ['Delete'],
      ], 'Take the selected tile off the view'),
      ShortcutHelp([
        [cmd, 'Shift', '↑'],
        [cmd, 'Shift', '↓'],
        [cmd, 'Shift', '←'],
        [cmd, 'Shift', '→'],
      ], 'Swap the selected tile with the next one that way'),
      const ShortcutHelp([
        ['F11'],
      ], 'Full-screen video wall (Esc to leave)'),
      ShortcutHelp(
        [
          [cmd, '1'],
          [cmd, '4'],
        ],
        'Layout 1×1, 2×2, 3×3 or 4×4',
        range: true,
      ),
      const ShortcutHelp([
        ['R'],
      ], 'Recordings of the selected tile'),
      const ShortcutHelp([
        ['/'],
      ], 'Find a camera'),
    ]),
    ShortcutArea('Recordings', [
      const ShortcutHelp([
        ['Space'],
      ], 'Play or pause'),
      const ShortcutHelp([
        ['←'],
        ['→'],
      ], 'Back or forward 5 seconds'),
      const ShortcutHelp([
        ['Shift', '←'],
        ['Shift', '→'],
      ], 'Previous or next frame, while paused'),
      ShortcutHelp(
        [
          [cmd, '←'],
          [pageKey, '←'],
        ],
        'Previous event: the start or end of motion, a detection or an '
        'alarm',
      ),
      ShortcutHelp([
        [cmd, '→'],
        [pageKey, '→'],
      ], 'Next event'),
      const ShortcutHelp([
        ['↑'],
        ['↓'],
      ], 'Faster or slower, from a quarter to 16 times'),
      const ShortcutHelp([
        ['Page Up'],
        ['Page Down'],
      ], 'Later or earlier by one mark of the timeline'),
      const ShortcutHelp([
        ['+'],
        ['−'],
      ], 'Zoom the timeline in or out'),
      const ShortcutHelp([
        ['['],
        [']'],
      ], 'Set the clip\'s start or end at the playhead'),
    ]),
    ShortcutArea('Alarms', [
      const ShortcutHelp([
        ['J'],
        ['↓'],
      ], 'Next alarm'),
      const ShortcutHelp([
        ['K'],
        ['↑'],
      ], 'Previous alarm'),
      const ShortcutHelp([
        ['A'],
      ], 'Acknowledge the alarm, or the ticked alarms when some are ticked'),
      const ShortcutHelp([
        ['R'],
      ], 'Resolve the alarm'),
      const ShortcutHelp([
        ['S'],
      ], 'Snooze the alarm, or bring a snoozed one back'),
      const ShortcutHelp([
        ['C'],
      ], 'Take the alarm (I\'m on it), or let it go when it\'s yours'),
      const ShortcutHelp([
        ['P'],
      ], 'Play the alarm\'s recording'),
      const ShortcutHelp([
        ['Space'],
      ], 'Tick or untick the alarm, to acknowledge it with others'),
      const ShortcutHelp([
        ['Enter'],
      ], 'Open the alarm on its own page, in a narrow window'),
      ShortcutHelp([
        [cmd, 'Enter'],
      ], 'Confirm, from the note box of an alarm\'s window'),
    ]),
  ];
}

/// Opens the sheet of keyboard shortcuts.
Future<void> showShortcutsSheet(
  BuildContext context, {
  List<String> pages = const [],
}) => showDialog<void>(
  context: context,
  builder: (_) => ShortcutsSheet(pages: pages),
);

/// Every keyboard shortcut, by area.
class ShortcutsSheet extends StatelessWidget {
  const ShortcutsSheet({super.key, this.pages = const []});

  /// The pages in the order of the page bar, for their keys.
  final List<String> pages;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final muted = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    return AlertDialog(
      title: const Text('Keyboard shortcuts'),
      content: SizedBox(
        width: 600,
        child: SingleChildScrollView(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              for (final area in shortcutAreas(pages: pages)) ...[
                Padding(
                  padding: const EdgeInsets.only(top: 12, bottom: 6),
                  child: Semantics(
                    header: true,
                    child: Text(
                      area.title,
                      style: theme.textTheme.titleSmall?.copyWith(
                        fontWeight: FontWeight.w700,
                      ),
                    ),
                  ),
                ),
                for (final s in area.shortcuts)
                  Semantics(
                    label: '${s.spoken}: ${s.text}',
                    excludeSemantics: true,
                    child: Padding(
                      padding: const EdgeInsets.symmetric(vertical: 4),
                      child: Row(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          SizedBox(width: 200, child: KeyHint.help(s)),
                          const SizedBox(width: 12),
                          Expanded(child: Text(s.text)),
                        ],
                      ),
                    ),
                  ),
              ],
              const SizedBox(height: 12),
              Text(
                'Keys don\'t work while you type in a box, except Esc and '
                '$commandKey+K.',
                style: muted,
              ),
            ],
          ),
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Close'),
        ),
      ],
    );
  }
}

/// Keys drawn as key caps: one combination, alternatives ("or") or a
/// range ("to").
class KeyHint extends StatelessWidget {
  const KeyHint(this.keys, {super.key, this.range = false});

  KeyHint.help(ShortcutHelp help, {Key? key})
    : this(help.keys, key: key, range: help.range);

  /// One key combination, such as ['Ctrl', 'K'].
  KeyHint.of(List<String> combination, {Key? key})
    : this([combination], key: key);

  final List<List<String>> keys;
  final bool range;

  @override
  Widget build(BuildContext context) {
    final muted = Theme.of(context).textTheme.labelSmall
        ?.copyWith(color: Theme.of(context).colorScheme.onSurfaceVariant);
    return Wrap(
      spacing: 4,
      runSpacing: 4,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: [
        for (final (i, combo) in keys.indexed) ...[
          if (i > 0) Text(range ? 'to' : 'or', style: muted),
          for (final (j, k) in combo.indexed) ...[
            if (j > 0) Text('+', style: muted),
            KeyCap(k),
          ],
        ],
      ],
    );
  }
}

/// One key, drawn as a small key cap.
class KeyCap extends StatelessWidget {
  const KeyCap(this.label, {super.key});

  final String label;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Semantics(
      label: spokenKey(label),
      excludeSemantics: true,
      child: Container(
        constraints: const BoxConstraints(minWidth: 24),
        padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
        decoration: BoxDecoration(
          color: theme.colorScheme.surfaceContainerHighest,
          borderRadius: BorderRadius.circular(5),
          border: Border.all(color: theme.colorScheme.outlineVariant),
          // A deeper lower edge, as on a key.
          boxShadow: [
            BoxShadow(color: theme.colorScheme.outline, offset: Offset(0, 1.5)),
          ],
        ),
        child: Text(
          label,
          textAlign: TextAlign.center,
          style: theme.textTheme.labelMedium?.copyWith(
            fontWeight: FontWeight.w600,
          ),
        ),
      ),
    );
  }
}

/// The tile [from] the arrow keys move to in [direction]: the nearest tile
/// whose side touches [from]'s on that side, preferring the one most in
/// line with it. Stays put at the edge of the grid.
int nextTile(List<TileRect> tiles, int from, TraversalDirection direction) {
  if (from < 0 || from >= tiles.length) return 0;
  final a = tiles[from];
  int? best;
  var bestOverlap = -1, bestDistance = 1 << 30;
  for (final (i, b) in tiles.indexed) {
    if (i == from) continue;
    final (touches, overlap, distance) = switch (direction) {
      TraversalDirection.right => (
        b.col == a.col + a.cols,
        _overlap(a.row, a.rows, b.row, b.rows),
        (b.row - a.row).abs(),
      ),
      TraversalDirection.left => (
        b.col + b.cols == a.col,
        _overlap(a.row, a.rows, b.row, b.rows),
        (b.row - a.row).abs(),
      ),
      TraversalDirection.down => (
        b.row == a.row + a.rows,
        _overlap(a.col, a.cols, b.col, b.cols),
        (b.col - a.col).abs(),
      ),
      TraversalDirection.up => (
        b.row + b.rows == a.row,
        _overlap(a.col, a.cols, b.col, b.cols),
        (b.col - a.col).abs(),
      ),
    };
    if (!touches || overlap <= 0) continue;
    if (overlap > bestOverlap ||
        overlap == bestOverlap && distance < bestDistance) {
      best = i;
      bestOverlap = overlap;
      bestDistance = distance;
    }
  }
  return best ?? from;
}

int _overlap(int start, int length, int otherStart, int otherLength) {
  final s = start > otherStart ? start : otherStart;
  final e = start + length < otherStart + otherLength
      ? start + length
      : otherStart + otherLength;
  return e - s;
}
