import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/event_prefs.dart';
import '../api/models.dart';
import '../state/board.dart';
import '../state/groups.dart';
import '../ui/priority.dart';
import '../ui/theme.dart';

IconData eventLevelIcon(EventLevel l) => switch (l) {
  EventLevel.log => Icons.history,
  EventLevel.show => Icons.visibility_outlined,
  EventLevel.sound => Icons.volume_up_outlined,
  EventLevel.popup => Icons.open_in_new,
};

String eventKindName(String kind) =>
    kind == 'offline' ? 'Camera offline' : alarmKindLabel(kind);

IconData eventKindIcon(String kind) =>
    kind == 'offline' ? Icons.videocam_off_outlined : alarmKindIcon(kind);

/// Opens the page where the signed-in user picks the events they see.
/// With [show], that kind starts set to Show, ready to save.
Future<void> openEventPrefs(
  BuildContext context,
  Board board, {
  String? show,
}) => Navigator.of(context).push(
  MaterialPageRoute<void>(
    builder: (_) => MyEventPrefsPage(board: board, show: show),
  ),
);

/// The signed-in user's own choices of which events reach them.
class MyEventPrefsPage extends StatefulWidget {
  const MyEventPrefsPage({super.key, required this.board, this.show});
  final Board board;

  /// A kind to start at Show (if it is only logged now), as when the
  /// Focus page's Show motion opens this page.
  final String? show;

  @override
  State<MyEventPrefsPage> createState() => _MyEventPrefsPageState();
}

class _MyEventPrefsPageState extends State<MyEventPrefsPage> {
  late EventPrefs draft = _start();
  bool saving = false;

  /// The kind this page was opened to show, while it is set to Show here
  /// but not yet saved.
  String? _shown() {
    final k = widget.show;
    if (k == null) return null;
    return draft.levelFor(k).visible && !widget.board.prefs.levelFor(k).visible
        ? k
        : null;
  }

  EventPrefs _start() {
    final p = widget.board.prefs, kind = widget.show;
    if (kind == null ||
        widget.board.eventPrefsSource == null ||
        p.levelFor(kind).visible) {
      return p;
    }
    return p.withKind(kind, EventLevel.show);
  }

  bool get changed => draft != widget.board.prefs;

  Future<void> _run(Future<void> Function() job, String done) async {
    setState(() => saving = true);
    final messenger = ScaffoldMessenger.of(context);
    try {
      await job();
      if (!mounted) return;
      setState(() => draft = widget.board.prefs);
      messenger.showSnackBar(SnackBar(content: Text(done)));
    } catch (e) {
      messenger.showSnackBar(
        SnackBar(content: Text('Not saved: ${errorText(e)}')),
      );
    } finally {
      if (mounted) setState(() => saving = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final board = widget.board;
    final canSave = board.eventPrefsSource != null;
    final shown = _shown();
    return Scaffold(
      appBar: AppBar(
        title: const Text('Events I see'),
        actions: [
          if (canSave && board.prefsOrigin == PrefsOrigin.mine)
            TextButton(
              onPressed: saving
                  ? null
                  : () => _run(board.resetPrefs, 'Back to the default.'),
              child: const Text('Reset to default'),
            ),
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: 12),
            child: FilledButton(
              onPressed: !canSave || saving || !changed
                  ? null
                  : () => _run(
                      () => board.savePrefs(draft),
                      'Saved. These choices follow you to every device.',
                    ),
              child: const Text('Save'),
            ),
          ),
        ],
      ),
      body: EventPrefsEditor(
        value: draft,
        cameras: board.cameras,
        extraKinds: {for (final a in board.alarms) a.kind},
        priorityOf: board.priorityOf,
        intro: canSave
            ? 'Using: ${board.prefsOrigin.label}. Every event is still '
                  'recorded and can be found in Search and Alarms.'
                  '${shown == null ? '' : ' ${eventKindName(shown)} is set to '
                            'Show here: save to keep it.'}'
            : 'This server keeps no choices yet, so the standard default '
                  'applies. Update the server to change it.',
        onChanged: canSave ? (v) => setState(() => draft = v) : null,
      ),
    );
  }
}

/// Picks levels per event kind, a minimum priority and which cameras to
/// hear from.
class EventPrefsEditor extends StatelessWidget {
  const EventPrefsEditor({
    super.key,
    required this.value,
    required this.cameras,
    required this.onChanged,
    this.extraKinds = const {},
    this.intro = '',
    this.header,
    this.priorityOf = eventPriority,
  });

  final EventPrefs value;

  /// Each kind's priority on the server, as its alarm settings set it.
  final int Function(String kind) priorityOf;
  final List<Camera> cameras;

  /// Null makes the editor read-only.
  final ValueChanged<EventPrefs>? onChanged;

  /// Kinds seen on this site that the standard groups don't list.
  final Set<String> extraKinds;
  final String intro;
  final Widget? header;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final listed = {for (final g in eventKindGroups) ...g.$2};
    final others = (extraKinds.difference(listed)..remove('')).toList()..sort();
    final groups = [
      ...eventKindGroups,
      if (others.isNotEmpty) ('Other events on this site', others),
    ];
    final edit = onChanged;
    Widget section(String title, [String? about]) => Padding(
      padding: const EdgeInsets.fromLTRB(0, 24, 0, 8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(title, style: theme.textTheme.titleMedium),
          if (about != null)
            Text(
              about,
              style: theme.textTheme.bodySmall?.copyWith(
                color: theme.colorScheme.onSurfaceVariant,
              ),
            ),
        ],
      ),
    );
    return Align(
      alignment: Alignment.topCenter,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 860),
        child: ListView(
          padding: const EdgeInsets.fromLTRB(16, 8, 16, 32),
          children: [
            ?header,
            if (intro.isNotEmpty)
              Text(
                intro,
                style: theme.textTheme.bodyMedium?.copyWith(
                  color: theme.colorScheme.onSurfaceVariant,
                ),
              ),
            section('Start from', 'Pick one, then fine-tune below.'),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                for (final (name, about, p) in eventPresets)
                  Tooltip(
                    message: about,
                    child: ChoiceChip(
                      label: Text(name),
                      selected: _sameKinds(p, value),
                      onSelected: edit == null
                          ? null
                          : (_) => edit(
                              value.copyWith(kinds: p.kinds, other: p.other),
                            ),
                    ),
                  ),
              ],
            ),
            section('Show at least'),
            DropdownButtonFormField<int>(
              isExpanded: true,
              initialValue:
                  minPriorityChoices.any((c) => c.$1 == value.minPriority)
                  ? value.minPriority
                  : 0,
              items: [
                for (final (v, label) in minPriorityChoices)
                  DropdownMenuItem(value: v, child: Text(label)),
              ],
              onChanged: edit == null
                  ? null
                  : (v) => edit(value.copyWith(minPriority: v ?? 0)),
              decoration: const InputDecoration(
                border: OutlineInputBorder(),
                isDense: true,
              ),
            ),
            section(
              'Cameras',
              'Doors and alarm panel points are not limited by this.',
            ),
            _CameraScope(value: value, cameras: cameras, onChanged: edit),
            section('Each kind of event'),
            const _LevelKey(),
            for (final (title, kinds) in groups) ...[
              Padding(
                padding: const EdgeInsets.only(top: 16, bottom: 4),
                child: Text(
                  title.toUpperCase(),
                  style: theme.textTheme.labelSmall?.copyWith(
                    letterSpacing: 1.1,
                    color: theme.colorScheme.primary,
                  ),
                ),
              ),
              for (final k in kinds)
                _KindRow(
                  kind: k,
                  level: value.levelFor(k),
                  priority: priorityOf(k),
                  muted: priorityOf(k) < value.minPriority,
                  onChanged: edit == null
                      ? null
                      : (l) => edit(value.withKind(k, l)),
                ),
            ],
          ],
        ),
      ),
    );
  }
}

bool _sameKinds(EventPrefs a, EventPrefs b) =>
    a.other == b.other &&
    {
      ...a.kinds.keys,
      ...b.kinds.keys,
    }.every((k) => a.levelFor(k) == b.levelFor(k));

class _LevelKey extends StatelessWidget {
  const _LevelKey();

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Wrap(
      spacing: 16,
      runSpacing: 4,
      children: [
        for (final l in EventLevel.values)
          Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              Icon(eventLevelIcon(l), size: 16),
              const SizedBox(width: 4),
              // Wraps on a narrow screen rather than running off it.
              Flexible(
                child: Text(
                  '${l.label}: ${l.about}',
                  style: theme.textTheme.bodySmall,
                ),
              ),
            ],
          ),
      ],
    );
  }
}

class _KindRow extends StatelessWidget {
  const _KindRow({
    required this.kind,
    required this.level,
    required this.onChanged,
    required this.priority,
    this.muted = false,
  });

  final String kind;
  final int priority;
  final EventLevel level;
  final ValueChanged<EventLevel>? onChanged;

  /// Below the minimum priority, so only logged whatever its level.
  final bool muted;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final p = priority;
    return LayoutBuilder(
      builder: (context, box) {
        final narrow = box.maxWidth < 560;
        final picker = SegmentedButton<EventLevel>(
          showSelectedIcon: false,
          style: ButtonStyle(visualDensity: compactDensity(context)),
          segments: [
            for (final l in EventLevel.values)
              ButtonSegment(
                value: l,
                icon: Icon(eventLevelIcon(l), size: 18),
                label: narrow ? null : Text(l.label),
                tooltip: '${l.label}: ${l.about}',
              ),
          ],
          selected: {level},
          onSelectionChanged: onChanged == null
              ? null
              : (s) => onChanged!(s.first),
        );
        return Padding(
          padding: const EdgeInsets.symmetric(vertical: 4),
          child: Row(
            children: [
              Icon(eventKindIcon(kind), size: 20),
              const SizedBox(width: 12),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(eventKindName(kind), style: theme.textTheme.bodyLarge),
                    Text(
                      muted
                          ? '${priorityLabels[p]} priority: hidden by "Show at least"'
                          : '${priorityLabels[p]} priority',
                      style: theme.textTheme.bodySmall?.copyWith(
                        color: muted
                            ? faultColor(context)
                            : theme.colorScheme.onSurfaceVariant,
                      ),
                    ),
                  ],
                ),
              ),
              const SizedBox(width: 8),
              picker,
            ],
          ),
        );
      },
    );
  }
}

/// What the camera scope's search finds: the groups whose path, and the
/// cameras whose name or group, hold [query], whatever its case. A
/// group's cameras are found with it.
({List<String> groups, List<Camera> cameras}) findInScope(
  List<Camera> cameras,
  String query,
) {
  final q = query.trim().toLowerCase();
  bool has(String s) => s.toLowerCase().contains(q);
  bool groupFound(String g) => has(g) || has(CameraGroup(g, const []).label);
  final groups = {
    for (final c in cameras)
      if (c.group.isNotEmpty) c.group,
  }.toList()..sort((a, b) => a.toLowerCase().compareTo(b.toLowerCase()));
  if (q.isEmpty) return (groups: groups, cameras: cameras);
  return (
    groups: groups.where(groupFound).toList(),
    cameras: [
      for (final c in cameras)
        if (has(scopeCameraName(c)) ||
            (c.group.isNotEmpty && groupFound(c.group)))
          c,
    ],
  );
}

String scopeCameraName(Camera c) => c.name.isEmpty ? 'Camera ${c.id}' : c.name;

/// [value] with every group and camera in [groups] and [cameras] picked.
EventPrefs pickInScope(
  EventPrefs value,
  List<String> groups,
  List<Camera> cameras,
) {
  final picked = {...value.groups, ...groups};
  return value.copyWith(
    groups: picked,
    cameras: {
      ...value.cameras,
      for (final c in cameras)
        if (!picked.contains(c.group)) c.id,
    },
  );
}

/// [value] with every group and camera in [groups] and [cameras] left
/// out, and the rest as they were. A camera found whose group is picked
/// takes its group out with it; that group's other cameras stay picked
/// one by one.
EventPrefs clearInScope(
  EventPrefs value,
  List<Camera> all,
  List<String> groups,
  List<Camera> cameras,
) {
  final ids = {for (final c in cameras) c.id};
  final kept = {...value.groups}..removeAll(groups);
  final picked = {...value.cameras}..removeAll(ids);
  for (final g in {
    for (final c in cameras)
      if (kept.contains(c.group)) c.group,
  }) {
    kept.remove(g);
    picked.addAll([
      for (final c in all)
        if (c.group == g && !ids.contains(c.id)) c.id,
    ]);
  }
  return value.copyWith(groups: kept, cameras: picked);
}

/// Which cameras' events reach the user: every camera, or the groups and
/// cameras picked, with a search that narrows the chips, and Select all
/// and Clear for what it finds.
class _CameraScope extends StatefulWidget {
  const _CameraScope({
    required this.value,
    required this.cameras,
    required this.onChanged,
  });

  final EventPrefs value;
  final List<Camera> cameras;
  final ValueChanged<EventPrefs>? onChanged;

  @override
  State<_CameraScope> createState() => _CameraScopeState();
}

class _CameraScopeState extends State<_CameraScope> {
  final _search = TextEditingController();

  @override
  void dispose() {
    _search.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final value = widget.value, cameras = widget.cameras;
    final edit = widget.onChanged;
    final theme = Theme.of(context);
    final all = value.allCameras;
    final found = findInScope(cameras, _search.text);
    // Clearing everything would mean every camera, as no pick does: the
    // switch above says that, so Clear doesn't.
    final cleared = clearInScope(value, cameras, found.groups, found.cameras);
    final canClear = !cleared.allCameras && cleared != value;
    final picked = pickInScope(value, found.groups, found.cameras);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        SwitchListTile(
          contentPadding: EdgeInsets.zero,
          title: const Text('Every camera'),
          subtitle: Text(
            all
                ? 'Events from all cameras you can see'
                : 'Only the groups and cameras picked below',
          ),
          value: all,
          onChanged: edit == null || cameras.isEmpty
              ? null
              : (on) => edit(
                  on
                      ? value.copyWith(cameras: {}, groups: {})
                      : value.copyWith(
                          cameras: {for (final c in cameras) c.id},
                        ),
                ),
        ),
        if (!all) ...[
          const SizedBox(height: 8),
          TextField(
            controller: _search,
            onChanged: (_) => setState(() {}),
            decoration: InputDecoration(
              labelText: 'Find a camera or group',
              prefixIcon: const Icon(Icons.search),
              border: const OutlineInputBorder(),
              isDense: true,
              suffixIcon: _search.text.isEmpty
                  ? null
                  : IconButton(
                      tooltip: 'Clear search',
                      icon: const Icon(Icons.close),
                      onPressed: () => setState(_search.clear),
                    ),
            ),
          ),
          const SizedBox(height: 4),
          Wrap(
            spacing: 8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              TextButton.icon(
                onPressed: edit == null || picked == value
                    ? null
                    : () => edit(picked),
                icon: const Icon(Icons.done_all, size: 18),
                label: const Text('Select all'),
              ),
              Tooltip(
                message: canClear || cleared == value
                    ? ''
                    : 'Keep one picked. With none, you hear from every '
                          'camera.',
                child: TextButton.icon(
                  onPressed: edit == null || !canClear
                      ? null
                      : () => edit(cleared),
                  icon: const Icon(Icons.remove_done, size: 18),
                  label: const Text('Clear'),
                ),
              ),
              if (_search.text.trim().isNotEmpty)
                Text(
                  'Acts on the ${found.cameras.length} '
                  '${found.cameras.length == 1 ? 'camera' : 'cameras'} found',
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: theme.colorScheme.onSurfaceVariant,
                  ),
                ),
            ],
          ),
          if (found.groups.isEmpty && found.cameras.isEmpty)
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 8),
              child: Text(
                'No camera or group matches “${_search.text.trim()}”.',
                style: theme.textTheme.bodyMedium,
              ),
            ),
          if (found.groups.isNotEmpty) ...[
            const SizedBox(height: 8),
            Text('Groups', style: theme.textTheme.labelLarge),
            const SizedBox(height: 4),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                for (final g in found.groups) _groupChip(g, value, edit),
              ],
            ),
          ],
          if (found.cameras.isNotEmpty) ...[
            const SizedBox(height: 12),
            Text('Cameras', style: theme.textTheme.labelLarge),
            const SizedBox(height: 4),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                for (final c in found.cameras)
                  FilterChip(
                    label: Text(scopeCameraName(c)),
                    tooltip: c.group.isEmpty
                        ? null
                        : '${CameraGroup(c.group, const []).label} '
                              '\u203A ${scopeCameraName(c)}',
                    selected:
                        value.cameras.contains(c.id) ||
                        value.groups.contains(c.group),
                    onSelected: edit == null || value.groups.contains(c.group)
                        ? null
                        : (on) => edit(
                            value.copyWith(
                              cameras: on
                                  ? {...value.cameras, c.id}
                                  : ({...value.cameras}..remove(c.id)),
                            ),
                          ),
                  ),
              ],
            ),
          ],
        ],
      ],
    );
  }

  /// A group's chip, with how many of its cameras are picked: all of
  /// them when the group is.
  Widget _groupChip(
    String g,
    EventPrefs value,
    ValueChanged<EventPrefs>? edit,
  ) {
    final inGroup = widget.cameras.where((c) => c.group == g).toList();
    final on = value.groups.contains(g);
    final n = on
        ? inGroup.length
        : inGroup.where((c) => value.cameras.contains(c.id)).length;
    final name = CameraGroup(g, const []).label;
    return FilterChip(
      label: Text(
        '$name ($n of ${inGroup.length})',
        semanticsLabel: '$name, $n of ${inGroup.length} cameras picked',
      ),
      selected: on,
      onSelected: edit == null
          ? null
          : (pick) => edit(
              value.copyWith(
                groups: pick
                    ? {...value.groups, g}
                    : ({...value.groups}..remove(g)),
              ),
            ),
    );
  }
}

/// The colour that marks an event's priority: the alarm red for
/// critical, amber for high, Amax navy for normal and grey for low.
Color priorityColor(BuildContext context, int priority) =>
    PriorityColors.read(context).of(priority);

/// Admins' defaults per role: what a viewer, operator or admin sees until
/// they choose for themselves.
class EventDefaultsTab extends StatefulWidget {
  const EventDefaultsTab({
    super.key,
    required this.source,
    required this.cameras,
  });

  final EventPrefsSource source;
  final List<Camera> cameras;

  @override
  State<EventDefaultsTab> createState() => _EventDefaultsTabState();
}

class _EventDefaultsTabState extends State<EventDefaultsTab> {
  static const roles = [
    ('operator', 'Operators'),
    ('viewer', 'Viewers'),
    ('admin', 'Admins'),
  ];

  Map<String, RoleEventDefault>? saved;
  final Map<String, EventPrefs> draft = {};
  String role = 'operator';
  bool resetUsers = false;
  bool busy = false;
  String? error;

  @override
  void initState() {
    super.initState();
    _load();
  }

  void _take(Map<String, RoleEventDefault> d) {
    saved = d;
    draft
      ..clear()
      ..addAll({for (final e in d.entries) e.key: e.value.prefs});
  }

  Future<void> _load() async {
    try {
      final d = await widget.source.eventDefaults();
      if (mounted) setState(() => _take(d));
    } catch (e) {
      if (mounted) setState(() => error = errorText(e));
    }
  }

  Future<void> _save() async {
    setState(() => busy = true);
    final messenger = ScaffoldMessenger.of(context);
    try {
      final d = await widget.source.saveEventDefaults({
        role: draft[role] ?? builtInEventPrefs,
      }, resetUsers: resetUsers);
      if (!mounted) return;
      setState(() {
        _take(d);
        resetUsers = false;
      });
      messenger.showSnackBar(const SnackBar(content: Text('Default saved.')));
    } catch (e) {
      messenger.showSnackBar(
        SnackBar(content: Text('Not saved: ${errorText(e)}')),
      );
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = saved;
    if (error != null) return Center(child: Text(error!));
    if (s == null) return const Center(child: CircularProgressIndicator());
    final current = draft[role] ?? builtInEventPrefs;
    final changed = current != (s[role]?.prefs ?? builtInEventPrefs);
    final theme = Theme.of(context);
    return EventPrefsEditor(
      value: current,
      cameras: widget.cameras,
      onChanged: busy ? null : (v) => setState(() => draft[role] = v),
      header: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            'What each role sees until a person chooses for themselves in '
            'Account > Events I see. Every event is still recorded.',
            style: theme.textTheme.bodyMedium,
          ),
          const SizedBox(height: 12),
          SegmentedButton<String>(
            showSelectedIcon: false,
            segments: [
              for (final (r, label) in roles)
                ButtonSegment(value: r, label: Text(label)),
            ],
            selected: {role},
            onSelectionChanged: (v) => setState(() => role = v.first),
          ),
          const SizedBox(height: 8),
          Text(
            s[role]?.custom ?? false
                ? 'Set by an admin.'
                : 'The standard default: raw motion logged only.',
            style: theme.textTheme.bodySmall,
          ),
          CheckboxListTile(
            contentPadding: EdgeInsets.zero,
            controlAffinity: ListTileControlAffinity.leading,
            value: resetUsers,
            onChanged: busy ? null : (v) => setState(() => resetUsers = v!),
            title: const Text(
              'Also replace the choices people with this role made',
            ),
          ),
          Row(
            children: [
              FilledButton(
                onPressed: busy || (!changed && !resetUsers) ? null : _save,
                child: const Text('Save default'),
              ),
              const SizedBox(width: 8),
              TextButton(
                onPressed: busy
                    ? null
                    : () => setState(() => draft[role] = builtInEventPrefs),
                child: const Text('Use the standard default'),
              ),
            ],
          ),
        ],
      ),
    );
  }
}
