import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../ui/line_editor.dart';
import '../ui/theme.dart';
import '../ui/turned_picture.dart';
import '../ui/zones.dart';

/// What the camera's analytics look for when none are picked.
const defaultTargets = ['person', 'vehicle', 'site'];

/// Chips to pick what detection looks for: people, any vehicle or a kind
/// of vehicle, and objects a site-trained model finds. At least one stays
/// picked. An empty [value] stands for [defaultTargets].
class TargetChips extends StatelessWidget {
  const TargetChips({
    super.key,
    required this.value,
    required this.onChanged,
    this.showSite = true,
  });

  final List<String> value;
  final ValueChanged<List<String>> onChanged;

  /// Offers site-trained objects (when the server has a site model, or
  /// they are already picked).
  final bool showSite;

  static bool _same(List<String> a, List<String> b) =>
      a.length == b.length && a.toSet().containsAll(b);

  @override
  Widget build(BuildContext context) {
    final picked = value.isEmpty ? defaultTargets : value;
    final kinds = ['car', 'truck', 'bus', 'motorcycle', 'bicycle'];
    void toggle(String t, bool on) {
      var next = [...picked];
      if (on) {
        next.add(t);
        // Any vehicle covers each kind, and a kind narrows "any".
        if (t == 'vehicle') next.removeWhere(kinds.contains);
        if (kinds.contains(t)) next.remove('vehicle');
      } else {
        next.remove(t);
      }
      if (next.isEmpty) return;
      onChanged(_same(next, defaultTargets) ? const [] : next);
    }

    return Wrap(
      spacing: 8,
      runSpacing: 4,
      children: [
        for (final e in analyticsTargets.entries)
          if (e.key != 'site' || showSite || picked.contains('site'))
            FilterChip(
              key: ValueKey('target-${e.key}'),
              label: Text(e.value),
              selected: picked.contains(e.key),
              onSelected: (on) => toggle(e.key, on),
            ),
      ],
    );
  }
}

/// The list of a camera's enhanced analytics rules, with adding,
/// changing and removing them.
class AnalyticsRulesList extends StatelessWidget {
  const AnalyticsRulesList({
    super.key,
    required this.rules,
    required this.cameraTargets,
    required this.onChanged,
    this.picture,
    this.turned = false,
  });

  final List<AnalyticsRule> rules;
  final List<String> cameraTargets;
  final ValueChanged<List<AnalyticsRule>> onChanged;
  final Future<Uint8List> Function()? picture;

  /// True when the apps show the camera's picture turned (see
  /// [AnalyticsRuleDialog.turned]).
  final bool turned;

  Future<void> _edit(BuildContext context, AnalyticsRule rule, int? at) async {
    final got = await showDialog<AnalyticsRule>(
      context: context,
      builder: (_) => AnalyticsRuleDialog(
        rule: rule,
        picture: picture,
        turned: turned,
        cameraTargets: cameraTargets,
        isNew: at == null,
      ),
    );
    if (got == null) return;
    final next = [...rules];
    if (at == null) {
      next.add(got);
    } else {
      next[at] = got;
    }
    onChanged(next);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        for (final (i, r) in rules.indexed)
          ListTile(
            key: ValueKey('analytics-rule-$i'),
            contentPadding: EdgeInsets.zero,
            leading: Icon(alarmKindIcon(r.type)),
            title: Text(r.name.isEmpty ? r.typeLabel : r.name),
            subtitle: Text(r.describe(cameraTargets)),
            onTap: () => _edit(context, r, i),
            trailing: IconButton(
              tooltip: 'Remove the rule',
              icon: const Icon(Icons.delete_outline),
              onPressed: () => onChanged([...rules]..removeAt(i)),
            ),
          ),
        if (rules.isEmpty)
          Padding(
            padding: const EdgeInsets.only(bottom: 8),
            child: Text(
              'Add rules to raise an event when someone crosses a line, '
              'enters an area, hangs about, when a crowd gathers or a bag '
              'is left behind.',
              style: theme.textTheme.bodySmall,
            ),
          ),
        Align(
          alignment: Alignment.centerLeft,
          child: MenuAnchor(
            menuChildren: [
              for (final e in AnalyticsRule.types.entries)
                MenuItemButton(
                  key: ValueKey('add-rule-${e.key}'),
                  leadingIcon: Icon(alarmKindIcon(e.key)),
                  onPressed: () => _edit(
                    context,
                    AnalyticsRule(type: e.key, name: e.value),
                    null,
                  ),
                  child: Text(e.value),
                ),
            ],
            builder: (context, menu, _) => OutlinedButton.icon(
              key: const ValueKey('add-analytics-rule'),
              onPressed: () => menu.isOpen ? menu.close() : menu.open(),
              icon: const Icon(Icons.add),
              label: const Text('Add rule'),
            ),
          ),
        ),
      ],
    );
  }
}

/// Sets up one enhanced analytics rule: its name, what it applies to,
/// the line or area on the camera's picture, and its numbers.
class AnalyticsRuleDialog extends StatefulWidget {
  const AnalyticsRuleDialog({
    super.key,
    required this.rule,
    required this.cameraTargets,
    this.picture,
    this.turned = false,
    this.isNew = false,
  });

  final AnalyticsRule rule;
  final List<String> cameraTargets;
  final Future<Uint8List> Function()? picture;

  /// True when the apps show the camera's picture turned: lines and areas
  /// are drawn on it as the camera sends it, and the dialog says so.
  final bool turned;
  final bool isNew;

  @override
  State<AnalyticsRuleDialog> createState() => _AnalyticsRuleDialogState();
}

class _AnalyticsRuleDialogState extends State<AnalyticsRuleDialog> {
  late AnalyticsRule _r = widget.rule;
  late final _name = TextEditingController(text: widget.rule.name);
  late bool _ownTargets = widget.rule.targets.isNotEmpty;

  @override
  void dispose() {
    _name.dispose();
    super.dispose();
  }

  Future<void> _drawArea() async {
    final got = await showDialog<List<Zone>>(
      context: context,
      builder: (_) => ZoneEditorDialog(
        zones: [
          if (_r.area.length >= 3) Zone(name: _r.typeLabel, points: _r.area),
        ],
        picture: widget.picture,
        turned: widget.turned,
      ),
    );
    if (got == null) return;
    setState(
      () => _r = _r.copyWith(area: got.isEmpty ? const [] : got.first.points),
    );
  }

  static const _waits = [5, 10, 15, 30, 45, 60, 90, 120, 180, 300, 600];

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final r = _r;
    final line = r.type == 'line_crossing';
    final bag = r.type == 'left_object';
    return AlertDialog(
      title: Text(
        widget.isNew ? 'Add ${r.typeLabel.toLowerCase()}' : r.typeLabel,
      ),
      scrollable: true,
      content: SizedBox(
        width: 640,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            TextField(
              key: const ValueKey('rule-name'),
              controller: _name,
              maxLength: 50,
              decoration: const InputDecoration(
                labelText: 'Name',
                helperText: 'Shown with the events it raises',
                counterText: '',
              ),
            ),
            const SizedBox(height: 16),
            if (line) ...[
              Text(
                'Drag the ends of the line into place. Drag anywhere else to '
                'draw it again.',
                style: theme.textTheme.bodySmall,
              ),
              if (widget.turned) ...[
                const SizedBox(height: 4),
                const UnturnedNote(),
              ],
              const SizedBox(height: 8),
              LineEditor(
                line: r.line,
                direction: r.direction,
                picture: widget.picture,
                onChanged: (l) => setState(() => _r = _r.copyWith(line: l)),
              ),
              const SizedBox(height: 12),
              SegmentedButton<String>(
                segments: const [
                  ButtonSegment(value: 'both', label: Text('Either way')),
                  ButtonSegment(
                    value: 'forward',
                    label: Text('Way of the arrow'),
                  ),
                  ButtonSegment(value: 'back', label: Text('Against it')),
                ],
                selected: {r.direction},
                onSelectionChanged: (v) =>
                    setState(() => _r = _r.copyWith(direction: v.first)),
              ),
            ] else
              ListTile(
                contentPadding: EdgeInsets.zero,
                leading: const Icon(Icons.crop_free),
                title: const Text('Area'),
                subtitle: Text(
                  r.area.length >= 3
                      ? 'An area of ${r.area.length} corners'
                      : 'The whole picture',
                ),
                trailing: Wrap(
                  spacing: 8,
                  children: [
                    if (r.area.length >= 3)
                      TextButton(
                        onPressed: () =>
                            setState(() => _r = _r.copyWith(area: const [])),
                        child: const Text('Whole picture'),
                      ),
                    OutlinedButton(
                      key: const ValueKey('rule-area'),
                      onPressed: _drawArea,
                      child: Text(r.area.length >= 3 ? 'Change' : 'Draw'),
                    ),
                  ],
                ),
              ),
            if (!bag) ...[
              const SizedBox(height: 8),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('Only for some objects'),
                subtitle: Text(
                  _ownTargets
                      ? 'Pick below'
                      : 'The camera\'s targets: '
                            '${targetsText(widget.cameraTargets)}',
                ),
                value: _ownTargets,
                onChanged: (v) => setState(() {
                  _ownTargets = v;
                  _r = _r.copyWith(
                    targets: v ? const ['person'] : const <String>[],
                  );
                }),
              ),
              if (_ownTargets)
                TargetChips(
                  value: r.targets,
                  onChanged: (t) => setState(
                    () => _r = _r.copyWith(
                      targets: t.isEmpty ? [...defaultTargets] : t,
                    ),
                  ),
                ),
              const SizedBox(height: 12),
              DropdownButtonFormField<String>(
                key: const ValueKey('rule-colour'),
                initialValue: r.colour,
                isExpanded: true,
                decoration: const InputDecoration(
                  labelText: 'Colour',
                  helperText: 'A vehicle\'s body, or a person\'s top or bottom',
                ),
                items: [
                  const DropdownMenuItem(value: '', child: Text('Any colour')),
                  for (final c in AnalyticsRule.colours)
                    DropdownMenuItem(
                      value: c,
                      child: Text(c[0].toUpperCase() + c.substring(1)),
                    ),
                ],
                onChanged: (v) =>
                    setState(() => _r = _r.copyWith(colour: v ?? '')),
              ),
            ],
            if (r.type == 'loitering' || bag) ...[
              const SizedBox(height: 16),
              DropdownButtonFormField<int>(
                key: const ValueKey('rule-wait'),
                initialValue: r.wait,
                isExpanded: true,
                decoration: InputDecoration(
                  labelText: bag ? 'Left alone for' : 'Staying in the area for',
                ),
                items: [
                  for (final s in {..._waits, r.wait}.toList()..sort())
                    DropdownMenuItem(value: s, child: Text(secondsText(s))),
                ],
                onChanged: (v) =>
                    setState(() => _r = _r.copyWith(seconds: v ?? 0)),
              ),
            ],
            if (r.type == 'crowd') ...[
              const SizedBox(height: 16),
              DropdownButtonFormField<int>(
                key: const ValueKey('rule-count'),
                initialValue: r.crowd,
                isExpanded: true,
                decoration: const InputDecoration(labelText: 'A crowd is'),
                items: [
                  for (final n in {
                    2,
                    3,
                    4,
                    5,
                    8,
                    10,
                    15,
                    20,
                    30,
                    50,
                    r.crowd,
                  }.toList()..sort())
                    DropdownMenuItem(value: n, child: Text('$n or more')),
                ],
                onChanged: (v) =>
                    setState(() => _r = _r.copyWith(count: v ?? 0)),
              ),
            ],
            const SizedBox(height: 16),
            Text(
              r.copyWith(name: _name.text).describe(widget.cameraTargets),
              style: theme.textTheme.bodyMedium?.copyWith(
                color: theme.colorScheme.onSurfaceVariant,
              ),
            ),
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          key: const ValueKey('rule-done'),
          onPressed: () {
            final name = _name.text.trim();
            Navigator.pop(
              context,
              _r.copyWith(name: name.isEmpty ? _r.typeLabel : name),
            );
          },
          child: const Text('Done'),
        ),
      ],
    );
  }
}

/// "30 seconds", "2 minutes".
String secondsText(int s) {
  if (s < 60) return '$s seconds';
  if (s % 60 == 0) return s == 60 ? '1 minute' : '${s ~/ 60} minutes';
  return '${s ~/ 60} min ${s % 60} s';
}
