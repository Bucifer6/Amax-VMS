import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/event_prefs.dart';
import '../api/models.dart';
import '../ui/priority.dart';
import '../ui/widgets.dart';
import 'event_prefs.dart';

/// A code for a new outcome, made from its name: lower-case letters,
/// digits and _, up to 32, and not one of [taken].
String dispositionCodeFor(String label, Iterable<String> taken) {
  final used = taken.toSet();
  var base = label
      .toLowerCase()
      .replaceAll(RegExp(r'[^a-z0-9]+'), '_')
      .replaceAll(RegExp(r'^_+|_+$'), '');
  if (base.isEmpty) base = 'outcome';
  if (base.length > 32) base = base.substring(0, 32);
  var code = base;
  for (var n = 2; used.contains(code); n++) {
    final tail = '_$n';
    code = '${base.substring(0, base.length.clamp(0, 32 - tail.length))}$tail';
  }
  return code;
}

/// Server settings, Alarm handling (admins): each kind's priority, the
/// outcomes operators resolve alarms with, whether they must pick one,
/// how soon unattended alarms escalate, and which kinds the server
/// acknowledges as soon as they start.
class AlarmSettingsTab extends StatefulWidget {
  const AlarmSettingsTab({super.key, required this.source});

  final AlarmLifecycleSource source;

  @override
  State<AlarmSettingsTab> createState() => _AlarmSettingsTabState();
}

class _AlarmSettingsTabState extends State<AlarmSettingsTab> {
  AlarmSettings? _saved;
  AlarmSettings? _draft;
  String? _error;
  bool _busy = false;

  /// The minutes typed for each priority, kept as typed until valid.
  final Map<int, TextEditingController> _minutes = {
    for (final p in const [4, 3, 2, 1]) p: TextEditingController(),
  };

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void dispose() {
    for (final c in _minutes.values) {
      c.dispose();
    }
    super.dispose();
  }

  void _take(AlarmSettings s) {
    _saved = s;
    _draft = s;
    for (final e in _minutes.entries) {
      e.value.text = '${s.escalation[e.key] ?? 0}';
    }
  }

  Future<void> _load() async {
    setState(() => _error = null);
    try {
      final s = await widget.source.alarmSettings();
      if (mounted) setState(() => _take(s));
    } catch (e) {
      if (mounted) setState(() => _error = errorText(e));
    }
  }

  /// Minutes typed that the server would refuse, by priority.
  Map<int, String> get _badMinutes => {
    for (final e in _minutes.entries)
      if (int.tryParse(e.value.text.trim()) case final m
          when m == null || m < 0 || m > AlarmSettings.maxEscalationMinutes)
        e.key:
            'Enter 0 to ${AlarmSettings.maxEscalationMinutes} minutes '
            '(0 never escalates).',
  };

  void _edit(AlarmSettings Function(AlarmSettings d) change) =>
      setState(() => _draft = change(_draft!));

  Future<void> _save() async {
    final d = _draft!;
    setState(() => _busy = true);
    final messenger = ScaffoldMessenger.of(context);
    try {
      final s = await widget.source.saveAlarmSettings(d);
      if (!mounted) return;
      setState(() => _take(s));
      messenger.showSnackBar(
        const SnackBar(content: Text('Alarm handling saved.')),
      );
    } catch (e) {
      messenger.showSnackBar(
        SnackBar(content: Text('Not saved: ${errorText(e)}')),
      );
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _addOutcome() async {
    final d = _draft!;
    final label = await showDialog<String>(
      context: context,
      builder: (_) => const _OutcomeDialog(),
    );
    if (label == null || !mounted) return;
    final code = dispositionCodeFor(label, d.dispositions.map((o) => o.code));
    _edit(
      (d) => d.copyWith(
        dispositions: [...d.dispositions, Disposition(code, label)],
      ),
    );
  }

  Future<void> _rename(int i) async {
    final old = _draft!.dispositions[i];
    final label = await showDialog<String>(
      context: context,
      builder: (_) => _OutcomeDialog(label: old.label),
    );
    if (label == null || !mounted) return;
    _edit(
      (d) => d.copyWith(
        dispositions: [...d.dispositions]..[i] = Disposition(old.code, label),
      ),
    );
  }

  void _move(int i, int by) => _edit((d) {
    final list = [...d.dispositions];
    list.insert(i + by, list.removeAt(i));
    return d.copyWith(dispositions: list);
  });

  void _remove(int i) => _edit((d) {
    final list = [...d.dispositions]..removeAt(i);
    return d.copyWith(
      dispositions: list,
      requireDisposition: list.isEmpty ? false : d.requireDisposition,
    );
  });

  void _setPriority(String kind, int p) => _edit((d) {
    final own = {...d.priorities};
    if (p == d.builtInPriorityOf(kind)) {
      own.remove(kind);
    } else {
      own[kind] = p;
    }
    return d.copyWith(priorities: own);
  });

  /// The minutes each priority had before escalation was switched off,
  /// to bring back when it is switched on again.
  Map<int, int>? _escalationWas;

  /// Switches escalation off for every priority (all 0, never), or back
  /// on with the minutes it had, or the standard ones.
  void _setEscalating(bool on) {
    final d = _draft!;
    final Map<int, int> next;
    if (on) {
      final was = _escalationWas;
      next = was != null && was.values.any((m) => m > 0)
          ? was
          : AlarmSettings.defaultEscalation;
    } else {
      _escalationWas = {...d.escalation};
      next = {for (final p in d.escalation.keys) p: 0};
    }
    setState(() {
      _draft = d.copyWith(escalation: next);
      for (final e in _minutes.entries) {
        e.value.text = '${next[e.key] ?? 0}';
      }
    });
  }

  void _setMinutes(int p, String text) {
    final m = int.tryParse(text.trim());
    setState(() {
      if (m != null && m >= 0 && m <= AlarmSettings.maxEscalationMinutes) {
        _draft = _draft!.copyWith(escalation: {..._draft!.escalation, p: m});
      }
    });
  }

  @override
  Widget build(BuildContext context) {
    final d = _draft, saved = _saved;
    if (d == null || saved == null) {
      if (_error != null) {
        return EmptyState(
          icon: Icons.cloud_off,
          title: 'Cannot load alarm handling',
          message: _error,
          action: OutlinedButton(
            onPressed: _load,
            child: const Text('Try again'),
          ),
        );
      }
      return const Center(child: CircularProgressIndicator());
    }
    final theme = Theme.of(context);
    final bad = _badMinutes;
    final problem = bad.isNotEmpty ? bad.values.first : d.problem;
    final changed = d != saved || bad.isNotEmpty;
    final escalating = d.escalation.values.any((m) => m > 0);
    final muted = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    Widget heading(String text) => Padding(
      padding: const EdgeInsets.only(top: 24, bottom: 4),
      child: Text(
        text.toUpperCase(),
        style: theme.textTheme.labelMedium?.copyWith(
          letterSpacing: 1.1,
          fontWeight: FontWeight.w700,
          color: theme.colorScheme.primary,
        ),
      ),
    );
    final listed = {
      for (final g in eventKindGroups) ...g.$2.where((k) => k != 'offline'),
    };
    final others = d.priorities.keys.where((k) => !listed.contains(k)).toList()
      ..sort();
    final groups = [
      for (final (title, kinds) in eventKindGroups)
        (title, kinds.where((k) => k != 'offline').toList()),
      if (others.isNotEmpty) ('Other kinds', others),
    ];
    // Activity needs no acknowledging, so only alarm kinds can be
    // acknowledged automatically.
    final autoOthers = {
      ...others,
      ...d.autoAcknowledge.where((k) => !listed.contains(k)),
    }.toList()..sort();
    final autoGroups = [
      for (final (title, kinds) in eventKindGroups)
        if (kinds.where((k) => k != 'offline' && !isActivityKind(k)).toList()
            case final ks when ks.isNotEmpty)
          (title, ks),
      if (autoOthers.isNotEmpty) ('Other kinds', autoOthers),
    ];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Expanded(
          child: ListView(
            padding: const EdgeInsets.fromLTRB(24, 16, 24, 24),
            children: [
              Text(
                'How the server handles alarms. A new alarm takes its '
                'kind\'s priority; changing a priority does not change '
                'alarms already raised.',
                style: theme.textTheme.bodyMedium,
              ),
              heading('Outcomes when resolving'),
              Text(
                'Operators pick one of these when they resolve an alarm. '
                'Reports count alarms by outcome.',
                style: muted,
              ),
              const SizedBox(height: 8),
              if (d.dispositions.isEmpty)
                Padding(
                  padding: const EdgeInsets.symmetric(vertical: 8),
                  child: Text(
                    'No outcomes. Alarms are resolved without one.',
                    style: muted,
                  ),
                ),
              for (final (i, o) in d.dispositions.indexed)
                ListTile(
                  key: ValueKey('outcome-${o.code}'),
                  contentPadding: EdgeInsets.zero,
                  title: Text(o.label),
                  subtitle: Text('Code: ${o.code}'),
                  trailing: Wrap(
                    children: [
                      IconButton(
                        tooltip: 'Move up',
                        onPressed: _busy || i == 0 ? null : () => _move(i, -1),
                        icon: const Icon(Icons.arrow_upward),
                      ),
                      IconButton(
                        tooltip: 'Move down',
                        onPressed: _busy || i == d.dispositions.length - 1
                            ? null
                            : () => _move(i, 1),
                        icon: const Icon(Icons.arrow_downward),
                      ),
                      IconButton(
                        tooltip: 'Rename',
                        onPressed: _busy ? null : () => _rename(i),
                        icon: const Icon(Icons.edit_outlined),
                      ),
                      IconButton(
                        tooltip: 'Remove',
                        onPressed: _busy ? null : () => _remove(i),
                        icon: const Icon(Icons.delete_outline),
                      ),
                    ],
                  ),
                ),
              Align(
                alignment: Alignment.centerLeft,
                child: OutlinedButton.icon(
                  onPressed:
                      _busy ||
                          d.dispositions.length >= AlarmSettings.maxDispositions
                      ? null
                      : _addOutcome,
                  icon: const Icon(Icons.add),
                  label: const Text('Add outcome'),
                ),
              ),
              const SizedBox(height: 8),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                value: d.requireDisposition,
                onChanged: _busy || d.dispositions.isEmpty
                    ? null
                    : (v) => _edit((d) => d.copyWith(requireDisposition: v)),
                title: const Text('Ask for an outcome when resolving'),
                subtitle: Text(
                  d.dispositions.isEmpty
                      ? 'Add an outcome first.'
                      : 'Operators can\'t resolve an alarm without picking '
                            'one.',
                ),
              ),
              heading('Escalate unattended alarms'),
              SwitchListTile(
                key: const ValueKey('escalation-on'),
                contentPadding: EdgeInsets.zero,
                value: escalating,
                onChanged: _busy ? null : _setEscalating,
                title: const Text('Remind about unacknowledged alarms'),
                subtitle: Text(
                  escalating
                      ? 'An alarm nobody acknowledges escalates after the '
                            'minutes below, and again each time they pass, '
                            'up to 10 times: it sounds and shows "not '
                            'acknowledged after ..." again, and rules can '
                            'email or message people. Snoozed alarms don\'t '
                            'escalate. 0 never escalates.'
                      : 'Off for everyone: alarms wait in the queue until '
                            'someone acknowledges them, with no reminders. '
                            'Each operator can also turn reminders off for '
                            'themselves in App settings > Notifications.',
                ),
              ),
              const SizedBox(height: 8),
              if (escalating)
                for (final p in const [4, 3, 2, 1])
                  Padding(
                    padding: const EdgeInsets.symmetric(vertical: 6),
                    child: Row(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        ConstrainedBox(
                          constraints: const BoxConstraints(minWidth: 140),
                          child: Padding(
                            padding: const EdgeInsets.only(top: 12, right: 12),
                            child: Align(
                              alignment: Alignment.centerLeft,
                              child: PriorityBadge(p),
                            ),
                          ),
                        ),
                        SizedBox(
                          width: 220,
                          child: TextField(
                            key: ValueKey('escalation-$p'),
                            controller: _minutes[p],
                            enabled: !_busy,
                            keyboardType: TextInputType.number,
                            inputFormatters: [
                              FilteringTextInputFormatter.digitsOnly,
                            ],
                            decoration: InputDecoration(
                              labelText: 'Minutes',
                              errorText: bad[p],
                              errorMaxLines: 2,
                            ),
                            onChanged: (t) => _setMinutes(p, t),
                          ),
                        ),
                      ],
                    ),
                  ),
              if (d.canAutoAcknowledge) ...[
                heading('Acknowledge as soon as it starts'),
                Text(
                  'The server acknowledges alarms of the kinds picked here '
                  'the moment they start. They are still logged and listed, '
                  'but never wait in the queue or escalate. Pick only kinds '
                  'nobody needs to respond to.',
                  style: muted,
                ),
                for (final (title, kinds) in autoGroups) ...[
                  Padding(
                    padding: const EdgeInsets.only(top: 12, bottom: 6),
                    child: Text(title, style: theme.textTheme.titleSmall),
                  ),
                  Wrap(
                    spacing: 8,
                    runSpacing: 6,
                    children: [
                      for (final k in kinds)
                        FilterChip(
                          key: ValueKey('auto-ack-$k'),
                          avatar: Icon(eventKindIcon(k), size: 16),
                          label: Text(eventKindName(k)),
                          tooltip:
                              'Acknowledge ${eventKindName(k)} as soon as it '
                              'starts',
                          selected: d.autoAcknowledge.contains(k),
                          onSelected: _busy
                              ? null
                              : (on) => _edit(
                                  (d) => d.copyWith(
                                    autoAcknowledge: on
                                        ? {...d.autoAcknowledge, k}
                                        : ({...d.autoAcknowledge}..remove(k)),
                                  ),
                                ),
                        ),
                    ],
                  ),
                ],
              ],
              heading('Priority of each kind'),
              Text(
                'Critical alarms come first in the queue and escalate '
                'soonest. Each operator can hide lower priorities for '
                'themselves in Events I see.',
                style: muted,
              ),
              for (final (title, kinds) in groups) ...[
                Padding(
                  padding: const EdgeInsets.only(top: 16, bottom: 4),
                  child: Text(title, style: theme.textTheme.titleSmall),
                ),
                for (final k in kinds)
                  _KindPriority(
                    kind: k,
                    value: d.priorityOf(k),
                    standard: d.builtInPriorityOf(k),
                    onChanged: _busy ? null : (p) => _setPriority(k, p),
                  ),
              ],
            ],
          ),
        ),
        const Divider(height: 1),
        Padding(
          padding: const EdgeInsets.fromLTRB(24, 10, 24, 10),
          child: Row(
            children: [
              Expanded(
                child: Text(
                  problem ?? (changed ? 'Not saved yet.' : 'All saved.'),
                  style: problem != null
                      ? theme.textTheme.bodySmall?.copyWith(
                          color: theme.colorScheme.error,
                        )
                      : muted,
                ),
              ),
              TextButton(
                onPressed: _busy || !changed
                    ? null
                    : () => setState(() => _take(saved)),
                child: const Text('Undo changes'),
              ),
              const SizedBox(width: 8),
              FilledButton(
                onPressed: _busy || !changed || problem != null ? null : _save,
                child: Text(_busy ? 'Saving...' : 'Save'),
              ),
            ],
          ),
        ),
      ],
    );
  }
}

/// One kind of alarm with its priority to choose.
class _KindPriority extends StatelessWidget {
  const _KindPriority({
    required this.kind,
    required this.value,
    required this.standard,
    required this.onChanged,
  });

  final String kind;
  final int value, standard;
  final ValueChanged<int>? onChanged;

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.symmetric(vertical: 2),
    child: Row(
      children: [
        Icon(eventKindIcon(kind), size: 20),
        const SizedBox(width: 12),
        Expanded(child: Text(eventKindName(kind))),
        DropdownButton<int>(
          key: ValueKey('priority-$kind'),
          value: value,
          onChanged: onChanged == null ? null : (p) => onChanged!(p ?? value),
          items: [
            for (final p in const [4, 3, 2, 1])
              DropdownMenuItem(
                value: p,
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Icon(
                      priorityIcon(p),
                      size: 16,
                      color: PriorityColors.read(context).of(p),
                    ),
                    const SizedBox(width: 6),
                    Text(
                      p == standard
                          ? '${priorityLabels[p]} (standard)'
                          : priorityLabels[p]!,
                    ),
                  ],
                ),
              ),
          ],
        ),
      ],
    ),
  );
}

/// Asks for the name of an outcome; returns it, or null on cancel.
class _OutcomeDialog extends StatefulWidget {
  const _OutcomeDialog({this.label});

  /// The current name, when renaming.
  final String? label;

  @override
  State<_OutcomeDialog> createState() => _OutcomeDialogState();
}

class _OutcomeDialogState extends State<_OutcomeDialog> {
  late final _text = TextEditingController(text: widget.label ?? '');
  String? _error;

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  void _done() {
    final label = _text.text.trim().replaceAll(RegExp(r'\s+'), ' ');
    if (label.isEmpty || label.length > 100) {
      setState(() => _error = 'Give it a name of 1 to 100 characters.');
      return;
    }
    Navigator.pop(context, label);
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: Text(widget.label == null ? 'Add an outcome' : 'Rename outcome'),
    content: SizedBox(
      width: 420,
      child: TextField(
        controller: _text,
        autofocus: true,
        maxLength: 100,
        decoration: InputDecoration(
          labelText: 'Name',
          hintText: 'Such as: False alarm: wildlife',
          errorText: _error,
        ),
        onSubmitted: (_) => _done(),
      ),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(
        onPressed: _done,
        child: Text(widget.label == null ? 'Add' : 'Rename'),
      ),
    ],
  );
}
