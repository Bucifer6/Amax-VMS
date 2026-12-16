import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart' show errorText, olderServer;
import '../api/models.dart';
import '../ui/line_editor.dart';
import '../ui/theme.dart';
import '../ui/turned_picture.dart';
import '../ui/zones.dart';
import 'camera_fields.dart' show LevelSlider;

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

/// The list of a camera's enhanced analytics rules: each with a small
/// picture showing its line or area, its name and settings, an on or off
/// switch, and a menu to change, duplicate or remove it.
class AnalyticsRulesList extends StatelessWidget {
  const AnalyticsRulesList({
    super.key,
    required this.rules,
    required this.cameraTargets,
    required this.onChanged,
    this.picture,
    this.preview,
    this.turned = false,
    this.settings = true,
    this.otherNames = const [],
  });

  final List<AnalyticsRule> rules;
  final List<String> cameraTargets;
  final ValueChanged<List<AnalyticsRule>> onChanged;

  /// Takes a new picture from the camera, for the line and area editors.
  final Future<Uint8List> Function()? picture;

  /// The camera's picture for the small pictures in the list, kept so
  /// they don't each ask the camera; [picture] when null.
  final Future<Uint8List> Function()? preview;

  /// False when the server is too old for a rule's on or off switch,
  /// timeout, sensitivity and objects in area's number and time (see
  /// [AnalyticsRuleDialog.settings]).
  final bool settings;

  /// Rule names on other cameras, offered as a name is typed.
  final List<String> otherNames;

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
        settings: settings,
        nameSuggestions: _suggestions(at),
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

  /// Names on other cameras that no other rule here has, once each.
  List<String> _suggestions(int? at) {
    final here = {
      for (final (i, r) in rules.indexed)
        if (i != at) r.name.toLowerCase(),
    };
    final seen = <String>{};
    return [
      for (final n in otherNames)
        if (n.trim().isNotEmpty &&
            !here.contains(n.toLowerCase()) &&
            seen.add(n.toLowerCase()))
          n,
    ]..sort((a, b) => a.toLowerCase().compareTo(b.toLowerCase()));
  }

  /// A name for a copy of [name] that no rule here has: "Gate (copy)",
  /// then "Gate (copy 2)", within the 50 characters a name may have.
  String copyName(String name) {
    final taken = {for (final r in rules) r.name.toLowerCase()};
    for (var n = 1; ; n++) {
      final tail = n == 1 ? ' (copy)' : ' (copy $n)';
      final base = name.length + tail.length > 50
          ? name.substring(0, 50 - tail.length).trimRight()
          : name;
      final candidate = '$base$tail';
      if (!taken.contains(candidate.toLowerCase())) return candidate;
    }
  }

  void _duplicate(int i) {
    final r = rules[i];
    onChanged([
      ...rules.take(i + 1),
      r.copyWith(name: copyName(r.name.isEmpty ? r.typeLabel : r.name)),
      ...rules.skip(i + 1),
    ]);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        for (final (i, r) in rules.indexed)
          _RuleRow(
            key: ValueKey('analytics-rule-$i'),
            index: i,
            rule: r,
            detail: r.detail(cameraTargets, settings: settings),
            picture: preview ?? picture,
            settings: settings,
            onEdit: () => _edit(context, r, i),
            onDuplicate: () => _duplicate(i),
            onRemove: () => onChanged([...rules]..removeAt(i)),
            onSwitch: (on) => onChanged([...rules]..[i] = r.copyWith(off: !on)),
          ),
        if (rules.isEmpty)
          Padding(
            key: const ValueKey('analytics-rules-empty'),
            padding: const EdgeInsets.only(bottom: 8),
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Icon(
                  Icons.rule_outlined,
                  size: 20,
                  color: theme.colorScheme.onSurfaceVariant,
                ),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    'No analytics events yet. Add one to raise an event when '
                    'a person or vehicle enters an area, crosses a line or '
                    'stays too long.',
                    style: theme.textTheme.bodySmall,
                  ),
                ),
              ],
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
                  child: Text(AnalyticsRule(type: e.key).activity),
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

/// One rule in [AnalyticsRulesList]. The switch and menu sit at the end
/// of the row when there is room, and under the text when there isn't,
/// as on a phone or with large text.
class _RuleRow extends StatelessWidget {
  const _RuleRow({
    super.key,
    required this.index,
    required this.rule,
    required this.detail,
    required this.picture,
    required this.settings,
    required this.onEdit,
    required this.onDuplicate,
    required this.onRemove,
    required this.onSwitch,
  });

  final int index;
  final AnalyticsRule rule;
  final String detail;
  final Future<Uint8List> Function()? picture;
  final bool settings;
  final VoidCallback onEdit, onDuplicate, onRemove;
  final ValueChanged<bool> onSwitch;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final name = rule.name.isEmpty ? rule.typeLabel : rule.name;
    final on = !rule.off;
    final toggle = settings
        ? MergeSemantics(
            child: Semantics(
              label: '“$name”',
              // The switch goes under the word when a narrow phone with
              // large text has no room beside it.
              child: Wrap(
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Icon(
                        on
                            ? Icons.play_circle_outline
                            : Icons.pause_circle_outline,
                        size: 20,
                        color: on
                            ? theme.colorScheme.primary
                            : theme.colorScheme.onSurfaceVariant,
                      ),
                      const SizedBox(width: 4),
                      Text(on ? 'On' : 'Off'),
                    ],
                  ),
                  Switch(
                    key: ValueKey('rule-switch-$index'),
                    value: on,
                    onChanged: onSwitch,
                  ),
                ],
              ),
            ),
          )
        : null;
    final menu = MenuAnchor(
      menuChildren: [
        MenuItemButton(
          key: ValueKey('rule-edit-$index'),
          leadingIcon: const Icon(Icons.edit_outlined),
          onPressed: onEdit,
          child: const Text('Edit'),
        ),
        MenuItemButton(
          key: ValueKey('rule-duplicate-$index'),
          leadingIcon: const Icon(Icons.copy_outlined),
          onPressed: onDuplicate,
          child: const Text('Duplicate'),
        ),
        MenuItemButton(
          key: ValueKey('rule-remove-$index'),
          leadingIcon: const Icon(Icons.delete_outline),
          onPressed: onRemove,
          child: const Text('Remove'),
        ),
      ],
      builder: (context, ctl, _) => IconButton(
        key: ValueKey('rule-menu-$index'),
        tooltip: 'More for “$name”',
        icon: const Icon(Icons.more_vert),
        onPressed: () => ctl.isOpen ? ctl.close() : ctl.open(),
      ),
    );
    final text = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(name, style: theme.textTheme.titleSmall),
        Text(
          detail,
          style: theme.textTheme.bodySmall?.copyWith(
            color: theme.colorScheme.onSurfaceVariant,
          ),
        ),
      ],
    );
    return InkWell(
      onTap: onEdit,
      child: Padding(
        padding: const EdgeInsets.symmetric(vertical: 6),
        child: LayoutBuilder(
          builder: (context, box) {
            // Room for the picture, some text, the switch and the menu
            // side by side.
            final wide =
                box.maxWidth >= 460 &&
                MediaQuery.textScalerOf(context).scale(14) <= 14 * 1.3;
            return Row(
              crossAxisAlignment: wide
                  ? CrossAxisAlignment.center
                  : CrossAxisAlignment.start,
              children: [
                RulePicture(rule: rule, picture: picture),
                const SizedBox(width: 12),
                Expanded(
                  child: wide
                      ? text
                      : Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          mainAxisSize: MainAxisSize.min,
                          children: [text, ?toggle],
                        ),
                ),
                if (wide && toggle != null) toggle,
                menu,
              ],
            );
          },
        ),
      ),
    );
  }
}

/// A 96 by 54 picture of the camera with a rule's line or area drawn on
/// it; the whole picture outlined for a rule with no area.
class RulePicture extends StatefulWidget {
  const RulePicture({super.key, required this.rule, this.picture});

  final AnalyticsRule rule;

  /// Loads the camera's picture; null or a failure shows a plain area.
  final Future<Uint8List> Function()? picture;

  @override
  State<RulePicture> createState() => _RulePictureState();
}

class _RulePictureState extends State<RulePicture> {
  late Future<Uint8List>? _picture = widget.picture?.call();

  @override
  void didUpdateWidget(RulePicture old) {
    super.didUpdateWidget(old);
    if ((old.picture == null) != (widget.picture == null)) {
      _picture = widget.picture?.call();
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final r = widget.rule;
    final label = r.type == 'line_crossing'
        ? 'Camera picture with the line'
        : r.area.length >= 3
        ? 'Camera picture with the area'
        : 'Camera picture. The whole picture counts.';
    return Semantics(
      image: true,
      label: label,
      excludeSemantics: true,
      child: ClipRRect(
        borderRadius: BorderRadius.circular(4),
        child: SizedBox(
          width: 96,
          height: 54,
          child: Stack(
            fit: StackFit.expand,
            children: [
              ColoredBox(color: theme.colorScheme.surfaceContainerHighest),
              FutureBuilder<Uint8List>(
                future: _picture,
                builder: (context, snap) => snap.hasData
                    ? Image.memory(
                        snap.data!,
                        fit: BoxFit.fill,
                        gaplessPlayback: true,
                        errorBuilder: (_, _, _) => const SizedBox.shrink(),
                      )
                    : const SizedBox.shrink(),
              ),
              CustomPaint(
                painter: RuleShapePainter(
                  rule: r,
                  color: theme.colorScheme.primary,
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// Paints a rule's line, with arrows for the ways that count, or its
/// area, small enough for [RulePicture]. A rule with no area outlines
/// the whole picture.
class RuleShapePainter extends CustomPainter {
  RuleShapePainter({required this.rule, required this.color});

  final AnalyticsRule rule;
  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    Offset px(Offset p) => Offset(p.dx * size.width, p.dy * size.height);
    final shadow = Paint()
      ..color = Colors.black54
      ..strokeWidth = 3.5
      ..strokeCap = StrokeCap.round
      ..style = PaintingStyle.stroke;
    final stroke = Paint()
      ..color = color
      ..strokeWidth = 2
      ..strokeCap = StrokeCap.round
      ..style = PaintingStyle.stroke;
    if (rule.type == 'line_crossing') {
      if (rule.line.length != 2) return;
      final a = px(rule.line[0]), b = px(rule.line[1]);
      canvas.drawLine(a, b, shadow);
      canvas.drawLine(a, b, stroke);
      final ab = b - a;
      if (ab.distance < 1) return;
      // Forward is to the right of A to B, with y pointing down.
      final n = Offset(-ab.dy, ab.dx) / ab.distance;
      final mid = (a + b) / 2;
      void arrow(Offset dir) {
        final tip = mid + dir * 10;
        canvas.drawLine(mid, tip, shadow);
        canvas.drawLine(mid, tip, stroke);
        final side = Offset(-dir.dy, dir.dx);
        final head = Path()
          ..moveTo(tip.dx + dir.dx * 3, tip.dy + dir.dy * 3)
          ..lineTo((tip - dir * 2 + side * 3).dx, (tip - dir * 2 + side * 3).dy)
          ..lineTo((tip - dir * 2 - side * 3).dx, (tip - dir * 2 - side * 3).dy)
          ..close();
        canvas.drawPath(head, Paint()..color = color);
      }

      if (rule.direction != 'back') arrow(n);
      if (rule.direction != 'forward') arrow(-n);
      return;
    }
    final pts = rule.area.length >= 3
        ? [for (final p in rule.area) px(p)]
        : [
            const Offset(1.5, 1.5),
            Offset(size.width - 1.5, 1.5),
            Offset(size.width - 1.5, size.height - 1.5),
            Offset(1.5, size.height - 1.5),
          ];
    final path = Path()..addPolygon(pts, true);
    if (rule.area.length >= 3) {
      canvas.drawPath(path, Paint()..color = color.withValues(alpha: 0.3));
      canvas.drawPath(path, shadow);
    }
    canvas.drawPath(path, stroke);
  }

  @override
  bool shouldRepaint(RuleShapePainter old) =>
      old.color != color ||
      old.rule.type != rule.type ||
      old.rule.line != rule.line ||
      old.rule.area != rule.area ||
      old.rule.direction != rule.direction;
}

/// What the camera itself detects and sends, from the last 30 days: each
/// source with its icon and count, such as the camera's own "Day
/// activity" rule. They are set up on the camera, not here.
class CameraOwnEvents extends StatefulWidget {
  const CameraOwnEvents({super.key, required this.load});

  /// The camera's alarm names from the last 30 days.
  final Future<List<AlarmName>> Function() load;

  @override
  State<CameraOwnEvents> createState() => _CameraOwnEventsState();
}

class _CameraOwnEventsState extends State<CameraOwnEvents> {
  late Future<List<AlarmName>> _names = widget.load();

  /// What the camera itself sent, not the server's own analytics, its
  /// rules, doors or integration points linked to the camera.
  static List<AlarmName> own(List<AlarmName> all) => [
    for (final n in all)
      if (n.fromCamera) n,
  ];

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final small = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    Widget note(IconData icon, String text) => Padding(
      padding: const EdgeInsets.symmetric(vertical: 4),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Icon(icon, size: 16, color: theme.colorScheme.onSurfaceVariant),
          const SizedBox(width: 6),
          Expanded(child: Text(text, style: small)),
        ],
      ),
    );
    return Column(
      key: const ValueKey('camera-own-events'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Semantics(
          header: true,
          child: Text(
            'Events from the camera itself',
            style: theme.textTheme.titleSmall,
          ),
        ),
        const SizedBox(height: 4),
        FutureBuilder<List<AlarmName>>(
          future: _names,
          builder: (context, snap) {
            if (snap.connectionState != ConnectionState.done) {
              return Semantics(
                label: 'Loading the camera’s events',
                child: const Padding(
                  padding: EdgeInsets.symmetric(vertical: 8),
                  child: Align(
                    alignment: Alignment.centerLeft,
                    child: SizedBox.square(
                      dimension: 20,
                      child: CircularProgressIndicator(strokeWidth: 2),
                    ),
                  ),
                ),
              );
            }
            if (snap.hasError) {
              if (olderServer(snap.error!)) {
                return note(
                  Icons.info_outline,
                  'This server is older. Update it to see the events this '
                  'camera sends.',
                );
              }
              return Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: [
                  note(
                    Icons.error_outline,
                    'Can’t load the camera’s events. ${errorText(snap.error!)}',
                  ),
                  TextButton.icon(
                    onPressed: () => setState(() {
                      _names = widget.load();
                    }),
                    icon: const Icon(Icons.refresh),
                    label: const Text('Try again'),
                  ),
                ],
              );
            }
            final list = own(snap.data ?? const []);
            return Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              mainAxisSize: MainAxisSize.min,
              children: [
                if (list.isEmpty)
                  note(Icons.event_busy_outlined, 'None in the last 30 days.'),
                for (final n in list)
                  MergeSemantics(
                    child: ListTile(
                      key: ValueKey('own-event-${n.kind}-${n.source}'),
                      dense: true,
                      contentPadding: EdgeInsets.zero,
                      leading: Icon(alarmKindIcon(n.kind)),
                      title: Text(
                        n.source.isEmpty ? alarmKindLabel(n.kind) : n.source,
                      ),
                      subtitle: Text(
                        [
                          if (n.source.isNotEmpty) alarmKindLabel(n.kind),
                          '${n.count == 1 ? '1 event' : '${n.count} events'} '
                              'in 30 days',
                        ].join(' · '),
                      ),
                    ),
                  ),
                note(
                  Icons.settings_remote_outlined,
                  'Set up on the camera. Amax receives these events.',
                ),
              ],
            );
          },
        ),
      ],
    );
  }
}

/// Sets up one enhanced analytics rule: on or off, its name, the
/// activity, the line or area on the camera's picture, what it applies
/// to, its numbers and times, its sensitivity, and when its event ends.
/// A sentence under it says what the rule does as it is set.
class AnalyticsRuleDialog extends StatefulWidget {
  const AnalyticsRuleDialog({
    super.key,
    required this.rule,
    required this.cameraTargets,
    this.picture,
    this.turned = false,
    this.isNew = false,
    this.settings = true,
    this.nameSuggestions = const [],
  });

  final AnalyticsRule rule;
  final List<String> cameraTargets;
  final Future<Uint8List> Function()? picture;

  /// True when the apps show the camera's picture turned: lines and areas
  /// are drawn on it as the camera sends it, and the dialog says so.
  final bool turned;
  final bool isNew;

  /// False when the server is too old for the on or off switch, the
  /// timeout, the sensitivity and objects in area's number and time:
  /// they are not shown, and a note says to update the server.
  final bool settings;

  /// Names offered as the name is typed, such as rule names on other
  /// cameras.
  final List<String> nameSuggestions;

  @override
  State<AnalyticsRuleDialog> createState() => _AnalyticsRuleDialogState();
}

class _AnalyticsRuleDialogState extends State<AnalyticsRuleDialog> {
  late AnalyticsRule _r = widget.rule;
  late String _name = widget.rule.name;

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

  void _set(AnalyticsRule r) => setState(() => _r = r);

  static const _waits = [5, 10, 15, 30, 45, 60, 90, 120, 180, 300, 600];
  static const _loiterWaits = [1, 2, 3, ..._waits];
  static const _dwells = [0, 1, 2, 3, 5, 10, 30, 60];
  static const _objects = [1, 2, 3, 5, 10];
  static const _timeouts = [0, 30, 60, 120, 300, 600, 3600];

  /// What the camera itself looks for.
  List<String> get _cameraTargets =>
      widget.cameraTargets.isEmpty ? defaultTargets : widget.cameraTargets;

  static bool _same(List<String> a, List<String> b) =>
      a.length == b.length && a.toSet().containsAll(b);

  String get _nameOrType => _name.trim().isEmpty ? _r.typeLabel : _name.trim();

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final small = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    final r = _r;
    final line = r.type == 'line_crossing';
    final bag = r.type == 'left_object';
    final settings = widget.settings;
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
            if (settings)
              SwitchListTile(
                key: const ValueKey('rule-on'),
                contentPadding: EdgeInsets.zero,
                secondary: Icon(
                  r.off
                      ? Icons.pause_circle_outline
                      : Icons.play_circle_outline,
                ),
                title: const Text('On'),
                subtitle: Text(
                  r.off
                      ? 'Off. It raises nothing until you switch it on.'
                      : 'On. It raises events.',
                ),
                value: !r.off,
                onChanged: (v) => _set(r.copyWith(off: !v)),
              ),
            Autocomplete<String>(
              initialValue: TextEditingValue(text: widget.rule.name),
              optionsBuilder: (v) {
                final q = v.text.trim().toLowerCase();
                return widget.nameSuggestions.where(
                  (n) => n.toLowerCase().contains(q) && n != v.text,
                );
              },
              onSelected: (n) => setState(() => _name = n),
              fieldViewBuilder: (context, ctl, focus, onSubmit) => TextField(
                key: const ValueKey('rule-name'),
                controller: ctl,
                focusNode: focus,
                maxLength: 50,
                onChanged: (v) => setState(() => _name = v),
                decoration: InputDecoration(
                  labelText: 'Name',
                  helperText: widget.nameSuggestions.isEmpty
                      ? 'Shown with the events it raises'
                      : 'Shown with the events it raises. Names used on '
                            'other cameras are offered as you type.',
                  helperMaxLines: 3,
                  counterText: '',
                ),
              ),
            ),
            ListTile(
              contentPadding: EdgeInsets.zero,
              leading: Icon(alarmKindIcon(r.type)),
              title: const Text('Activity'),
              subtitle: Text(r.activity),
            ),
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
                onChanged: (l) => _set(_r.copyWith(line: l)),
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
                    _set(_r.copyWith(direction: v.first)),
              ),
            ] else
              // The area, then its buttons, beside it when there is room
              // and under it on a narrow phone with large text.
              Padding(
                padding: const EdgeInsets.symmetric(vertical: 8),
                child: Wrap(
                  spacing: 16,
                  runSpacing: 8,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  alignment: WrapAlignment.spaceBetween,
                  children: [
                    Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Icon(
                          Icons.crop_free,
                          color: theme.colorScheme.onSurfaceVariant,
                        ),
                        const SizedBox(width: 16),
                        Flexible(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Text('Area', style: theme.textTheme.bodyLarge),
                              Text(
                                r.area.length >= 3
                                    ? 'An area of ${r.area.length} corners'
                                    : 'The whole picture',
                                style: theme.textTheme.bodyMedium?.copyWith(
                                  color: theme.colorScheme.onSurfaceVariant,
                                ),
                              ),
                            ],
                          ),
                        ),
                      ],
                    ),
                    Wrap(
                      spacing: 8,
                      runSpacing: 4,
                      children: [
                        if (r.area.length >= 3)
                          TextButton(
                            onPressed: () => _set(_r.copyWith(area: const [])),
                            child: const Text('Whole picture'),
                          ),
                        OutlinedButton(
                          key: const ValueKey('rule-area'),
                          onPressed: _drawArea,
                          child: Text(r.area.length >= 3 ? 'Change' : 'Draw'),
                        ),
                      ],
                    ),
                  ],
                ),
              ),
            if (!bag) ...[
              const SizedBox(height: 12),
              Text('What', style: theme.textTheme.titleSmall),
              const SizedBox(height: 4),
              TargetChips(
                value: r.targets.isEmpty ? _cameraTargets : r.targets,
                onChanged: (t) {
                  final picked = t.isEmpty ? defaultTargets : t;
                  // The camera's own set is stored as none, so the rule
                  // follows the camera when that changes.
                  _set(
                    _r.copyWith(
                      targets: _same(picked, _cameraTargets)
                          ? const <String>[]
                          : [...picked],
                    ),
                  );
                },
              ),
              const SizedBox(height: 4),
              Row(
                children: [
                  Expanded(
                    child: Text(
                      r.targets.isEmpty
                          ? 'The same as the camera.'
                          : 'Only these, whatever the camera looks for.',
                      style: small,
                    ),
                  ),
                  if (r.targets.isNotEmpty)
                    TextButton(
                      key: const ValueKey('rule-camera-targets'),
                      onPressed: () =>
                          _set(_r.copyWith(targets: const <String>[])),
                      child: const Text('Use the camera\'s'),
                    ),
                ],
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
                onChanged: (v) => _set(_r.copyWith(colour: v ?? '')),
              ),
            ],
            if (r.type == 'intrusion' && settings) ...[
              const SizedBox(height: 16),
              DropdownButtonFormField<int>(
                key: const ValueKey('rule-objects'),
                initialValue: r.objects,
                isExpanded: true,
                decoration: const InputDecoration(
                  labelText: 'Number of objects',
                  helperText: 'How many must be in the area at once',
                ),
                items: [
                  for (final n in {..._objects, r.objects}.toList()..sort())
                    DropdownMenuItem(value: n, child: Text('$n or more')),
                ],
                // 1 is stored as 0, the default.
                onChanged: (v) =>
                    _set(_r.copyWith(count: (v ?? 1) <= 1 ? 0 : v)),
              ),
              const SizedBox(height: 16),
              DropdownButtonFormField<int>(
                key: const ValueKey('rule-dwell'),
                initialValue: r.seconds,
                isExpanded: true,
                decoration: const InputDecoration(
                  labelText: 'Must be in the area for',
                  helperText: 'Longer ignores people just passing',
                ),
                items: [
                  for (final s in {..._dwells, r.seconds}.toList()..sort())
                    DropdownMenuItem(
                      value: s,
                      child: Text(s == 0 ? 'At once' : secondsText(s)),
                    ),
                ],
                onChanged: (v) => _set(_r.copyWith(seconds: v ?? 0)),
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
                  for (final s in {
                    ...(bag ? _waits : _loiterWaits),
                    r.wait,
                  }.toList()..sort())
                    DropdownMenuItem(value: s, child: Text(secondsText(s))),
                ],
                onChanged: (v) => _set(_r.copyWith(seconds: v ?? 0)),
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
                onChanged: (v) => _set(_r.copyWith(count: v ?? 0)),
              ),
            ],
            if (settings) ...[
              const SizedBox(height: 16),
              Text('Sensitivity', style: theme.textTheme.titleSmall),
              SwitchListTile(
                key: const ValueKey('rule-camera-sensitivity'),
                contentPadding: EdgeInsets.zero,
                title: const Text('Use the camera\'s setting'),
                subtitle: Text(
                  r.sensitivity == 0
                      ? 'The camera\'s detection sensitivity.'
                      : 'This rule\'s own, below.',
                ),
                value: r.sensitivity == 0,
                onChanged: (v) => _set(_r.copyWith(sensitivity: v ? 0 : 5)),
              ),
              if (r.sensitivity != 0)
                LevelSlider(
                  key: const ValueKey('rule-sensitivity'),
                  label: 'Sensitivity',
                  value: r.sensitivity,
                  help:
                      'Higher finds more people and vehicles, and more '
                      'false events.',
                  onChanged: (v) => _set(_r.copyWith(sensitivity: v)),
                ),
            ],
            if (settings && r.lasts) ...[
              const SizedBox(height: 16),
              DropdownButtonFormField<int>(
                key: const ValueKey('rule-timeout'),
                initialValue: r.timeoutSeconds,
                isExpanded: true,
                decoration: InputDecoration(
                  labelText: 'End the event after',
                  helperText: 'It starts again only once ${r.stopsWhen}',
                  helperMaxLines: 2,
                ),
                items: [
                  for (final s in {
                    ..._timeouts,
                    r.timeoutSeconds,
                  }.toList()..sort())
                    DropdownMenuItem(
                      value: s,
                      child: Text(
                        s > 0 ? secondsText(s) : 'When ${r.stopsWhen}',
                      ),
                    ),
                ],
                onChanged: (v) => _set(_r.copyWith(timeoutSeconds: v ?? 0)),
              ),
            ],
            if (!settings) ...[
              const SizedBox(height: 16),
              Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  const Icon(Icons.info_outline, size: 18),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      'This server is older. Update it to switch rules off, '
                      'count objects in an area, set a sensitivity or end '
                      'events after a time.',
                      style: small,
                    ),
                  ),
                ],
              ),
            ],
            const SizedBox(height: 16),
            Semantics(
              liveRegion: true,
              container: true,
              child: Text(
                r
                    .copyWith(name: _nameOrType)
                    .summary(widget.cameraTargets, settings: settings),
                key: const ValueKey('rule-summary'),
                style: theme.textTheme.bodyMedium?.copyWith(
                  color: theme.colorScheme.onSurfaceVariant,
                ),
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
          onPressed: () =>
              Navigator.pop(context, _r.copyWith(name: _nameOrType)),
          child: const Text('Done'),
        ),
      ],
    );
  }
}
