import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import 'keyboard.dart';

/// One thing the command palette can do: go to a page, open a camera,
/// switch view, act on an alarm, and so on.
class PaletteCommand {
  const PaletteCommand({
    required this.group,
    required this.label,
    required this.icon,
    required this.run,
    this.detail = '',
    this.keys = const [],
    this.keywords = '',
  });

  /// The heading it is listed under, such as "Pages" or "Cameras".
  final String group;
  final String label;

  /// A second line, such as a camera's group or an alarm's state.
  final String detail;
  final IconData icon;

  /// The key combination that does the same, such as ['Alt', '1'].
  final List<String> keys;

  /// More words it is found by, not shown.
  final String keywords;
  final VoidCallback run;
}

/// How well [query] matches [text]: higher is better, null when it
/// doesn't. Each word of the query must start a word of the text ("ack"
/// in "Acknowledge"), appear in it, or match its letters in order from
/// the start of a word ("frdr" in "Front door"). Case doesn't matter.
int? matchScore(String query, String text) {
  final t = text.toLowerCase();
  var total = 0;
  for (final word in query.toLowerCase().split(RegExp(r'\s+'))) {
    if (word.isEmpty) continue;
    final s = _wordScore(word, t);
    if (s == null) return null;
    total += s;
  }
  return total;
}

bool _startsWord(String t, int i) =>
    i == 0 || !RegExp(r'[a-z0-9]').hasMatch(t[i - 1]);

int? _wordScore(String w, String t) {
  int? best;
  for (var i = t.indexOf(w); i >= 0; i = t.indexOf(w, i + 1)) {
    final s = _startsWord(t, i) ? (i == 0 ? 120 : 100) : 50;
    if (best == null || s > best) best = s;
  }
  if (best != null) return best + w.length;
  // Letters in order, from the start of a word, with few gaps.
  for (var i = 0; i < t.length; i++) {
    if (t[i] != w[0] || !_startsWord(t, i)) continue;
    var at = i, gaps = 0;
    var ok = true;
    for (var k = 1; k < w.length; k++) {
      final next = t.indexOf(w[k], at + 1);
      if (next < 0) {
        ok = false;
        break;
      }
      gaps += next - at - 1;
      at = next;
    }
    if (!ok) continue;
    final s = 40 - (gaps > 30 ? 30 : gaps);
    if (best == null || s > best) best = s;
  }
  return best;
}

/// The commands under one heading, best first, and how many more match
/// than are shown.
class PaletteGroup {
  const PaletteGroup(this.name, this.commands, {this.more = 0});

  final String name;
  final List<PaletteCommand> commands;
  final int more;
}

/// The most commands shown under one heading.
const paletteGroupLimit = 10;

/// The commands that match [query], grouped. With no query, every
/// command in the order given, groups in the order they first appear.
/// With one, the best matches first, and the group with the best match
/// first.
List<PaletteGroup> paletteResults(
  List<PaletteCommand> commands,
  String query, {
  int limit = paletteGroupLimit,
}) {
  final q = query.trim();
  final scored = <String, List<(int, int, PaletteCommand)>>{};
  for (final (i, c) in commands.indexed) {
    final s = q.isEmpty
        ? 0
        : matchScore(q, '${c.label} ${c.detail} ${c.keywords}');
    if (s == null) continue;
    // The label counts more than the detail and keywords.
    final bonus = q.isEmpty ? 0 : (matchScore(q, c.label) ?? 0) ~/ 2;
    (scored[c.group] ??= []).add((s + bonus, i, c));
  }
  final groups = [
    for (final MapEntry(key: name, value: list) in scored.entries)
      (
        name,
        list..sort((a, b) {
          final s = b.$1.compareTo(a.$1);
          return s != 0 ? s : a.$2.compareTo(b.$2);
        }),
      ),
  ];
  if (q.isNotEmpty) {
    groups.sort((a, b) => b.$2.first.$1.compareTo(a.$2.first.$1));
  }
  return [
    for (final (name, list) in groups)
      PaletteGroup(name, [
        for (final e in list.take(limit)) e.$3,
      ], more: list.length > limit ? list.length - limit : 0),
  ];
}

/// Opens the command palette over [commands] and runs the one picked,
/// once the palette has closed.
Future<void> showCommandPalette(
  BuildContext context,
  List<PaletteCommand> commands, {
  String emptyNote = '',
}) async {
  final picked = await showDialog<PaletteCommand>(
    context: context,
    builder: (_) => CommandPalette(commands: commands, emptyNote: emptyNote),
  );
  picked?.run();
}

/// A search box over every command, with the results grouped under
/// their headings. Up and Down move through the results, Enter runs the
/// highlighted one and Esc closes the palette. Returns the command picked.
class CommandPalette extends StatefulWidget {
  const CommandPalette({
    super.key,
    required this.commands,
    this.emptyNote = '',
  });

  final List<PaletteCommand> commands;

  /// Said when nothing matches, such as that cameras are still loading.
  final String emptyNote;

  @override
  State<CommandPalette> createState() => _CommandPaletteState();
}

class _CommandPaletteState extends State<CommandPalette> {
  final _query = TextEditingController();
  final _highlighted = GlobalKey(debugLabel: 'Highlighted command');
  int _at = 0;
  bool _done = false;

  @override
  void dispose() {
    _query.dispose();
    super.dispose();
  }

  void _run(PaletteCommand? c) {
    if (c == null || _done) return;
    _done = true;
    Navigator.pop(context, c);
  }

  void _move(int step, int count) {
    if (count == 0) return;
    setState(() => _at = (_at + step).clamp(0, count - 1));
    WidgetsBinding.instance.addPostFrameCallback((_) {
      final row = _highlighted.currentContext;
      if (row == null || !row.mounted) return;
      Scrollable.ensureVisible(
        row,
        alignmentPolicy: step > 0
            ? ScrollPositionAlignmentPolicy.keepVisibleAtEnd
            : ScrollPositionAlignmentPolicy.keepVisibleAtStart,
      );
    });
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final groups = paletteResults(widget.commands, _query.text);
    final shown = [for (final g in groups) ...g.commands];
    final at = shown.isEmpty ? 0 : _at.clamp(0, shown.length - 1);
    final current = shown.isEmpty ? null : shown[at];
    void close() => Navigator.pop(context);
    return Dialog(
      alignment: Alignment.topCenter,
      insetPadding: const EdgeInsets.fromLTRB(24, 72, 24, 24),
      clipBehavior: Clip.antiAlias,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 620, maxHeight: 560),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            KeyBindings(
              bindings: {
                const SingleActivator(LogicalKeyboardKey.arrowDown): () =>
                    _move(1, shown.length),
                const SingleActivator(LogicalKeyboardKey.arrowUp): () =>
                    _move(-1, shown.length),
                const SingleActivator(LogicalKeyboardKey.pageDown): () =>
                    _move(8, shown.length),
                const SingleActivator(LogicalKeyboardKey.pageUp): () =>
                    _move(-8, shown.length),
                const SingleActivator(LogicalKeyboardKey.enter): () =>
                    _run(current),
                const SingleActivator(LogicalKeyboardKey.numpadEnter): () =>
                    _run(current),
                const SingleActivator(LogicalKeyboardKey.keyK, control: true):
                    close,
                const SingleActivator(LogicalKeyboardKey.keyK, meta: true):
                    close,
              },
              child: Padding(
                padding: const EdgeInsets.fromLTRB(16, 8, 16, 4),
                child: TextField(
                  controller: _query,
                  autofocus: true,
                  style: const TextStyle(fontSize: 17),
                  textInputAction: TextInputAction.go,
                  decoration: const InputDecoration(
                    prefixIcon: Icon(Icons.search),
                    hintText: 'Find a page, camera, view or action',
                    border: InputBorder.none,
                    filled: false,
                  ),
                  onChanged: (_) => setState(() => _at = 0),
                  onSubmitted: (_) => _run(current),
                ),
              ),
            ),
            const Divider(height: 1),
            Flexible(
              child: shown.isEmpty
                  ? _nothing(theme)
                  // The rows aren't in the Tab order: the search box keeps
                  // the keyboard, and the arrow keys move the highlight.
                  : ExcludeFocus(
                      child: ListView(
                        shrinkWrap: true,
                        padding: const EdgeInsets.symmetric(vertical: 6),
                        children: _rows(theme, groups, current),
                      ),
                    ),
            ),
            const Divider(height: 1),
            _footer(theme),
          ],
        ),
      ),
    );
  }

  List<Widget> _rows(
    ThemeData theme,
    List<PaletteGroup> groups,
    PaletteCommand? current,
  ) {
    final muted = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    return [
      for (final g in groups) ...[
        Padding(
          padding: const EdgeInsets.fromLTRB(20, 10, 20, 4),
          child: Semantics(
            header: true,
            child: Text(
              g.name.toUpperCase(),
              style: theme.textTheme.labelSmall?.copyWith(
                letterSpacing: 1.1,
                fontWeight: FontWeight.w700,
                color: theme.colorScheme.onSurfaceVariant,
              ),
            ),
          ),
        ),
        for (final c in g.commands) _row(theme, c, identical(c, current)),
        if (g.more > 0)
          Padding(
            padding: const EdgeInsets.fromLTRB(20, 2, 20, 6),
            child: Text(
              '${g.more} more. Type more of the name to find them.',
              style: muted,
            ),
          ),
      ],
    ];
  }

  Widget _row(ThemeData theme, PaletteCommand c, bool on) {
    return Padding(
      key: on ? _highlighted : null,
      padding: const EdgeInsets.symmetric(horizontal: 8),
      child: Material(
        color: on ? theme.colorScheme.secondaryContainer : Colors.transparent,
        borderRadius: BorderRadius.circular(8),
        child: ListTile(
          dense: true,
          selected: on,
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(8)),
          leading: Icon(c.icon, size: 20),
          title: Text(c.label, maxLines: 1, overflow: TextOverflow.ellipsis),
          subtitle: c.detail.isEmpty
              ? null
              : Text(c.detail, maxLines: 1, overflow: TextOverflow.ellipsis),
          trailing: c.keys.isEmpty ? null : KeyHint.of(c.keys),
          onTap: () => _run(c),
          visualDensity: VisualDensity.compact,
          contentPadding: const EdgeInsets.symmetric(horizontal: 12),
        ),
      ),
    );
  }

  Widget _nothing(ThemeData theme) => Padding(
    padding: const EdgeInsets.fromLTRB(24, 20, 24, 24),
    child: Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          _query.text.trim().isEmpty
              ? 'Nothing to do here yet.'
              : 'Nothing matches “${_query.text.trim()}”.',
          style: theme.textTheme.titleSmall,
        ),
        const SizedBox(height: 4),
        Text(
          widget.emptyNote.isNotEmpty
              ? widget.emptyNote
              : 'Try the name of a page, camera or view, or a word such as '
                    'theme or full screen.',
          style: theme.textTheme.bodySmall?.copyWith(
            color: theme.colorScheme.onSurfaceVariant,
          ),
        ),
      ],
    ),
  );

  Widget _footer(ThemeData theme) {
    final muted = theme.textTheme.labelSmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    Widget hint(List<List<String>> keys, String text) => Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        KeyHint(keys),
        const SizedBox(width: 6),
        Text(text, style: muted),
      ],
    );
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 8, 16, 10),
      child: Wrap(
        spacing: 16,
        runSpacing: 6,
        children: [
          hint(const [
            ['↑'],
            ['↓'],
          ], 'to move'),
          hint(const [
            ['Enter'],
          ], 'to run'),
          hint(const [
            ['Esc'],
          ], 'to close'),
        ],
      ),
    );
  }
}
