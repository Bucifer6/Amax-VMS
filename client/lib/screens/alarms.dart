import 'package:material_ui/material_ui.dart';

import '../api/client.dart' show errorText;
import '../api/models.dart';
import '../state/board.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import 'cameras.dart';

/// Alarms from every camera as a response desk: a queue of the alarms
/// waiting for someone, most urgent first, and beside it the one being
/// worked: its live video, who has it, the rule's response plan and the
/// operators' notes. The history lists every alarm, with a jump to the
/// recording of each.
class AlarmsPage extends StatefulWidget {
  const AlarmsPage({
    super.key,
    required this.board,
    required this.user,
    required this.actions,
  });

  final Board board;
  final User user;
  final VmsActions actions;

  @override
  State<AlarmsPage> createState() => _AlarmsPageState();
}

enum _Show { waiting, all }

/// The queue's order: alarms still going before ended ones, unclaimed
/// before claimed, then the newest first.
List<Alarm> queueOrder(Iterable<Alarm> alarms) {
  int rank(Alarm a) => (a.active ? 0 : 2) + (a.claimedBy.isEmpty ? 0 : 1);
  return alarms.toList()..sort((a, b) {
    final r = rank(a).compareTo(rank(b));
    return r != 0 ? r : b.started.compareTo(a.started);
  });
}

class _AlarmsPageState extends State<AlarmsPage> {
  _Show _show = _Show.waiting;

  /// The queue lists only what the user chose to see, unless they ask
  /// for everything. History always lists everything.
  bool _everything = false;
  int _hiddenWaiting = 0;
  final Set<String> _kinds = {...alarmKinds};
  int? _selected;

  /// Older alarms loaded on request, beyond what the board keeps.
  final List<Alarm> _older = [];
  bool _loadingOlder = false;
  bool _noMore = false;
  String? _olderError;

  Future<void> _loadOlder(List<Alarm> shown) async {
    if (shown.isEmpty) return;
    setState(() {
      _loadingOlder = true;
      _olderError = null;
    });
    try {
      final more = await widget.board.source.alarms(
        before: shown.last.started,
        limit: 100,
      );
      // The operator may have left the page while the server answered.
      if (!mounted) return;
      setState(() {
        _older.addAll(more);
        _noMore = more.isEmpty;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() => _olderError = errorText(e));
    }
    if (mounted) setState(() => _loadingOlder = false);
  }

  void _open(BuildContext context, Alarm a, bool wide) {
    if (wide) {
      setState(() => _selected = a.id);
      return;
    }
    Navigator.of(context).push(
      MaterialPageRoute<void>(
        builder: (_) => Scaffold(
          appBar: AppBar(title: Text(alarmTitle(widget.board, a))),
          body: AlarmResponsePanel(
            alarmId: a.id,
            board: widget.board,
            user: widget.user,
            actions: widget.actions,
          ),
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: widget.board,
      builder: (context, _) {
        final board = widget.board;
        final waiting = queueOrder(
          _everything ? board.unacknowledged : board.shownWaiting,
        );
        _hiddenWaiting =
            board.unacknowledged.length - board.shownWaiting.length;
        final seen = <int>{};
        final all = [
          for (final a in [...board.alarms, ..._older])
            // Kinds with no chip (points, rules) always show.
            if (seen.add(a.id) &&
                (_kinds.contains(a.kind) || !alarmKinds.contains(a.kind)))
              a,
        ];
        final list = _show == _Show.waiting ? waiting : all;
        return LayoutBuilder(
          builder: (context, box) {
            final wide = box.maxWidth >= 1000;
            if (wide &&
                (_selected == null ||
                    !list.any((a) => a.id == _selected) &&
                        board.alarm(_selected!) == null)) {
              _selected = list.isEmpty ? null : list.first.id;
            }
            final queue = _queue(context, list, waiting.length, wide);
            if (!wide) return queue;
            return Row(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                SizedBox(width: 420, child: queue),
                VerticalDivider(
                  width: 1,
                  color: Theme.of(context).colorScheme.outlineVariant,
                ),
                Expanded(
                  child: _selected == null
                      ? const EmptyState(
                          icon: Icons.task_alt,
                          title: 'All clear',
                          message:
                              'Alarms that need someone appear in the queue '
                              'on the left. Pick one to work it here.',
                        )
                      : AlarmResponsePanel(
                          key: ValueKey(_selected),
                          alarmId: _selected!,
                          board: board,
                          user: widget.user,
                          actions: widget.actions,
                        ),
                ),
              ],
            );
          },
        );
      },
    );
  }

  Widget _queue(
    BuildContext context,
    List<Alarm> list,
    int waiting,
    bool wide,
  ) {
    final theme = Theme.of(context);
    return ColoredBox(
      color: wide
          ? theme.colorScheme.surfaceContainerLow
          : theme.colorScheme.surface,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 16, 16, 12),
            child: Row(
              children: [
                Expanded(
                  child: SegmentedButton<_Show>(
                    showSelectedIcon: false,
                    segments: [
                      ButtonSegment(
                        value: _Show.waiting,
                        label: Text('To acknowledge ($waiting)'),
                      ),
                      const ButtonSegment(
                        value: _Show.all,
                        label: Text('History'),
                      ),
                    ],
                    selected: {_show},
                    onSelectionChanged: (s) => setState(() => _show = s.first),
                  ),
                ),
                if (_show == _Show.all) ...[
                  const SizedBox(width: 8),
                  _KindFilter(
                    kinds: _kinds,
                    onChanged: (k, on) =>
                        setState(() => on ? _kinds.add(k) : _kinds.remove(k)),
                  ),
                ],
              ],
            ),
          ),
          if (_show == _Show.waiting && (_hiddenWaiting > 0 || _everything))
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
              child: Row(
                children: [
                  Icon(
                    _everything
                        ? Icons.filter_alt_off_outlined
                        : Icons.filter_alt,
                    size: 16,
                    color: theme.colorScheme.onSurfaceVariant,
                  ),
                  const SizedBox(width: 6),
                  Expanded(
                    child: Text(
                      _everything
                          ? 'Showing every alarm, not just the ones you chose'
                          : '$_hiddenWaiting more hidden by the events you chose',
                      style: theme.textTheme.bodySmall?.copyWith(
                        color: theme.colorScheme.onSurfaceVariant,
                      ),
                    ),
                  ),
                  TextButton(
                    onPressed: () => setState(() => _everything = !_everything),
                    child: Text(_everything ? 'Only mine' : 'Show all'),
                  ),
                ],
              ),
            ),
          Divider(height: 1, color: theme.colorScheme.outlineVariant),
          Expanded(
            child: list.isEmpty
                ? EmptyState(
                    icon: Icons.task_alt,
                    title: _show == _Show.waiting
                        ? 'Nothing to acknowledge'
                        : 'No alarms yet',
                    message: _show == _Show.waiting
                        ? 'Tampering, input and rule alarms appear here '
                              'until someone acknowledges them. Motion shows '
                              'on the cameras without needing it.'
                        : 'Alarms appear when cameras report motion, '
                              'tampering or an input. Turn these on in '
                              'each camera\'s own settings.',
                  )
                : ListView.builder(
                    padding: const EdgeInsets.fromLTRB(12, 12, 12, 12),
                    itemCount:
                        list.length + (_show == _Show.all && !_noMore ? 1 : 0),
                    itemBuilder: (context, i) {
                      if (i == list.length) return _olderButton(list);
                      final a = list[i];
                      return Padding(
                        padding: const EdgeInsets.only(bottom: 8),
                        child: AlarmCard(
                          alarm: a,
                          board: widget.board,
                          selected: wide && a.id == _selected,
                          onTap: () => _open(context, a, wide),
                        ),
                      );
                    },
                  ),
          ),
        ],
      ),
    );
  }

  Widget _olderButton(List<Alarm> list) => Padding(
    padding: const EdgeInsets.all(16),
    child: Column(
      children: [
        if (_olderError != null)
          Padding(
            padding: const EdgeInsets.only(bottom: 8),
            child: Text('Could not load older alarms: $_olderError'),
          ),
        OutlinedButton(
          onPressed: _loadingOlder ? null : () => _loadOlder(list),
          child: Text(_loadingOlder ? 'Loading...' : 'Load older alarms'),
        ),
      ],
    ),
  );
}

/// Which kinds of alarm the history shows, as a menu of ticks.
class _KindFilter extends StatelessWidget {
  const _KindFilter({required this.kinds, required this.onChanged});

  final Set<String> kinds;
  final void Function(String kind, bool on) onChanged;

  @override
  Widget build(BuildContext context) {
    final hidden = alarmKinds.length - kinds.length;
    return MenuAnchor(
      menuChildren: [
        for (final k in alarmKinds)
          CheckboxMenuButton(
            value: kinds.contains(k),
            closeOnActivate: false,
            onChanged: (on) => onChanged(k, on ?? false),
            child: Text(alarmKindLabel(k)),
          ),
      ],
      builder: (context, menu, _) => Badge(
        isLabelVisible: hidden > 0,
        label: Text('$hidden'),
        child: IconButton.outlined(
          tooltip: 'Kinds of alarm shown',
          onPressed: () => menu.isOpen ? menu.close() : menu.open(),
          icon: const Icon(Icons.filter_list),
        ),
      ),
    );
  }
}

/// "Tampering on Perimeter east", or the kind alone for alarms with no
/// camera.
String alarmTitle(Board board, Alarm a) {
  final label = alarmSourceLabel(a.source);
  final source = label.isEmpty ? '' : ' ($label)';
  if (a.cameraId == 0) return '${alarmKindLabel(a.kind)}$source';
  final camera = board.tile(a.cameraId)?.name ?? 'Camera ${a.cameraId}';
  return '${alarmKindLabel(a.kind)}$source on $camera';
}

/// One alarm in the queue: a coloured edge for how urgent it is, what and
/// where, when, and who has it.
class AlarmCard extends StatelessWidget {
  const AlarmCard({
    super.key,
    required this.alarm,
    required this.board,
    required this.onTap,
    this.selected = false,
  });

  final Alarm alarm;
  final Board board;
  final VoidCallback onTap;
  final bool selected;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final colors = StateColors.read(context);
    final a = alarm;
    final urgent = !isActivityKind(a.kind);
    final edge = urgent ? colors.alarm : colors.motion;
    final when = a.active
        ? '${formatWhen(context, a.started)}, still active'
        : '${formatWhen(context, a.started)}, '
              '${formatLength(a.ended!.difference(a.started))}';
    final status = a.acked != null
        ? 'Acknowledged by ${a.ackedBy.isEmpty ? 'someone' : a.ackedBy}'
        : a.claimedBy.isNotEmpty
        ? 'In hand: ${a.claimedBy}'
        : a.needsAck
        ? 'Waiting for someone'
        : null;
    return Material(
      color: selected
          ? (theme.brightness == Brightness.dark
                ? AmaxBrand.gold.withValues(alpha: 0.14)
                : theme.colorScheme.secondaryContainer.withValues(alpha: 0.6))
          : theme.colorScheme.surfaceContainerLowest,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(10),
        side: BorderSide(
          color: selected ? AmaxBrand.gold : theme.colorScheme.outlineVariant,
        ),
      ),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: onTap,
        child: IntrinsicHeight(
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Container(width: 4, color: edge),
              Padding(
                padding: const EdgeInsets.fromLTRB(12, 12, 12, 0),
                child: Icon(alarmKindIcon(a.kind), color: edge),
              ),
              Expanded(
                child: Padding(
                  padding: const EdgeInsets.fromLTRB(0, 10, 12, 10),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        alarmTitle(board, a),
                        style: theme.textTheme.titleSmall?.copyWith(
                          fontWeight: FontWeight.w600,
                        ),
                      ),
                      const SizedBox(height: 2),
                      Text(
                        when,
                        style: theme.textTheme.bodySmall?.copyWith(
                          color: theme.colorScheme.onSurfaceVariant,
                        ),
                      ),
                      if (status != null) ...[
                        const SizedBox(height: 6),
                        _Pill(
                          text: status,
                          color: a.acked != null
                              ? colors.normal
                              : a.claimedBy.isNotEmpty
                              ? (theme.brightness == Brightness.dark
                                    ? AmaxBrand.goldLight
                                    : AmaxBrand.goldDeep)
                              : colors.alarm,
                        ),
                      ],
                    ],
                  ),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _Pill extends StatelessWidget {
  const _Pill({required this.text, required this.color, this.icon});

  final String text;
  final Color color;
  final IconData? icon;

  @override
  Widget build(BuildContext context) => Container(
    padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
    decoration: BoxDecoration(
      color: color.withValues(alpha: 0.13),
      borderRadius: BorderRadius.circular(20),
    ),
    child: Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        if (icon != null) ...[
          Icon(icon, size: 14, color: color),
          const SizedBox(width: 4),
        ],
        Text(
          text,
          style: Theme.of(context).textTheme.labelMedium
              ?.copyWith(color: color, fontWeight: FontWeight.w600),
        ),
      ],
    ),
  );
}

/// Ticks on response plan steps, kept while the app runs so switching
/// between alarms doesn't lose them.
final Map<int, Set<int>> _ticked = {};

/// The alarm being worked: live video, who has it, the response plan and
/// the notes, with claim, acknowledge and recording buttons.
class AlarmResponsePanel extends StatefulWidget {
  const AlarmResponsePanel({
    super.key,
    required this.alarmId,
    required this.board,
    required this.user,
    required this.actions,
  });

  final int alarmId;
  final Board board;
  final User user;
  final VmsActions actions;

  @override
  State<AlarmResponsePanel> createState() => _AlarmResponsePanelState();
}

class _AlarmResponsePanelState extends State<AlarmResponsePanel> {
  /// The alarm as the server last gave it, with notes and plan.
  Alarm? _detail;
  int _notesSeen = -1;
  bool _busy = false;
  final _note = TextEditingController();

  @override
  void initState() {
    super.initState();
    widget.board.addListener(_onBoard);
    _load();
  }

  @override
  void dispose() {
    widget.board.removeListener(_onBoard);
    _note.dispose();
    super.dispose();
  }

  void _onBoard() {
    if (widget.board.notesVersion != _notesSeen) _load();
  }

  Future<void> _load() async {
    _notesSeen = widget.board.notesVersion;
    final r = widget.board.response;
    if (r == null) return;
    try {
      final a = await r.alarm(widget.alarmId);
      if (mounted) setState(() => _detail = a);
    } catch (_) {
      // An older server, or the alarm was pruned: the board's copy shows.
    }
  }

  Future<void> _run(String failed, Future<void> Function() step) async {
    setState(() => _busy = true);
    try {
      await step();
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text('$failed: ${errorText(e)}')));
      }
    }
    if (mounted) setState(() => _busy = false);
  }

  Future<void> _addNote() async {
    final text = _note.text.trim();
    if (text.isEmpty) return;
    await _run('Could not add the note', () async {
      await widget.board.response!.addAlarmNote(widget.alarmId, text);
      _note.clear();
      await _load();
    });
  }

  Future<void> _acknowledge(Alarm a) async {
    final note = await showDialog<String>(
      context: context,
      builder: (_) => const _AckDialog(),
    );
    // The alarm may have left the queue while the dialog was open, taking
    // this panel with it.
    if (note == null || !mounted) return;
    await _run('Could not acknowledge it', () async {
      await widget.board.acknowledge(a, note: note);
      await _load();
    });
  }

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: widget.board,
      builder: (context, _) {
        final board = widget.board;
        final live = board.alarm(widget.alarmId);
        final a = live == null
            ? _detail
            : _detail == null
            ? live
            : Alarm(
                id: live.id,
                cameraId: live.cameraId,
                kind: live.kind,
                source: live.source,
                started: live.started,
                ended: live.ended,
                acked: live.acked,
                ackedBy: live.ackedBy,
                claimed: live.claimed,
                claimedBy: live.claimedBy,
                ruleId: _detail!.ruleId,
                notes: _detail!.notes,
                plan: _detail!.plan,
              );
        if (a == null) {
          return const Center(child: CircularProgressIndicator());
        }
        return LayoutBuilder(
          builder: (context, box) {
            final roomy = box.maxWidth >= 820;
            final video = _video(context, a);
            final side = [_plan(context, a), _notes(context, a)];
            return ListView(
              padding: const EdgeInsets.all(20),
              children: [
                _header(context, a),
                const SizedBox(height: 16),
                if (roomy)
                  Row(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Expanded(flex: 3, child: video),
                      const SizedBox(width: 16),
                      Expanded(
                        flex: 2,
                        child: Column(
                          children: [
                            side[0],
                            const SizedBox(height: 16),
                            side[1],
                          ],
                        ),
                      ),
                    ],
                  )
                else ...[
                  video,
                  const SizedBox(height: 16),
                  side[0],
                  const SizedBox(height: 16),
                  side[1],
                ],
              ],
            );
          },
        );
      },
    );
  }

  Widget _header(BuildContext context, Alarm a) {
    final theme = Theme.of(context);
    final colors = StateColors.read(context);
    final board = widget.board;
    final user = widget.user;
    final tile = board.tile(a.cameraId);
    final stream = board.media.fullStream(a.cameraId);
    final urgent = !isActivityKind(a.kind);
    final color = urgent ? colors.alarm : colors.motion;
    final canWork = user.canAcknowledge && a.acked == null;
    final mine = a.claimedBy.isNotEmpty && a.claimedBy == user.username;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            CircleAvatar(
              radius: 22,
              backgroundColor: color.withValues(alpha: 0.15),
              child: Icon(alarmKindIcon(a.kind), color: color),
            ),
            const SizedBox(width: 14),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    alarmTitle(board, a),
                    style: theme.textTheme.titleLarge?.copyWith(
                      fontWeight: FontWeight.w700,
                    ),
                  ),
                  const SizedBox(height: 6),
                  Wrap(
                    spacing: 8,
                    runSpacing: 6,
                    children: [
                      _Pill(
                        icon: a.active ? Icons.circle : Icons.history,
                        text: a.active
                            ? 'Active since ${formatWhen(context, a.started)}'
                            : '${formatWhen(context, a.started)}, '
                                  '${formatLength(a.ended!.difference(a.started))}',
                        color: a.active ? color : colors.offline,
                      ),
                      if (a.acked != null)
                        _Pill(
                          icon: Icons.check_circle,
                          text:
                              'Acknowledged by ${a.ackedBy.isEmpty ? 'someone' : a.ackedBy} '
                              'at ${formatWhen(context, a.acked!)}',
                          color: colors.normal,
                        )
                      else if (a.claimedBy.isNotEmpty)
                        _Pill(
                          icon: Icons.person,
                          text: mine
                              ? 'You are dealing with it'
                              : '${a.claimedBy} is dealing with it',
                          color: theme.brightness == Brightness.dark
                              ? AmaxBrand.goldLight
                              : AmaxBrand.goldDeep,
                        )
                      else if (a.needsAck)
                        _Pill(
                          icon: Icons.schedule,
                          text: 'Nobody has it yet',
                          color: colors.alarm,
                        ),
                    ],
                  ),
                ],
              ),
            ),
          ],
        ),
        const SizedBox(height: 16),
        Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            if (canWork && board.response != null)
              mine
                  ? OutlinedButton.icon(
                      onPressed: _busy
                          ? null
                          : () => _run(
                              'Could not let it go',
                              () => board.claim(a, release: true),
                            ),
                      icon: const Icon(Icons.person_remove_outlined),
                      label: const Text('Let it go'),
                    )
                  : FilledButton.tonalIcon(
                      onPressed: _busy
                          ? null
                          : () =>
                                _run('Could not take it', () => board.claim(a)),
                      icon: const Icon(Icons.front_hand_outlined),
                      label: Text(
                        a.claimedBy.isEmpty ? "I'm on it" : 'Take it over',
                      ),
                    ),
            if (canWork && a.needsAck)
              FilledButton.icon(
                onPressed: _busy ? null : () => _acknowledge(a),
                icon: const Icon(Icons.done),
                label: const Text('Acknowledge'),
              ),
            if (tile != null &&
                stream != null &&
                widget.actions.recordings != null)
              OutlinedButton.icon(
                onPressed: () => widget.actions.recordings!(
                  context,
                  tile.camera,
                  stream,
                  at: a.started,
                ),
                icon: const Icon(Icons.play_arrow),
                label: const Text('Play recording'),
              ),
            if (tile != null)
              OutlinedButton.icon(
                onPressed: () => Navigator.of(context).push(
                  MaterialPageRoute<void>(
                    builder: (_) => CameraPage(
                      board: board,
                      user: user,
                      cameraId: a.cameraId,
                      actions: widget.actions,
                    ),
                  ),
                ),
                icon: const Icon(Icons.open_in_full),
                label: const Text('Open camera'),
              ),
          ],
        ),
      ],
    );
  }

  Widget _video(BuildContext context, Alarm a) {
    final board = widget.board;
    final tile = board.tile(a.cameraId);
    if (tile == null) {
      return const _Panel(
        title: 'Camera',
        child: Padding(
          padding: EdgeInsets.symmetric(vertical: 24),
          child: Center(child: Text('This alarm has no camera.')),
        ),
      );
    }
    final stream = board.media.tileStream(a.cameraId);
    return AspectRatio(
      aspectRatio: 16 / 9,
      child: VideoTile(
        key: ValueKey(a.cameraId),
        tile: tile,
        video: stream == null || widget.actions.video == null
            ? null
            : widget.actions.video!(context, stream, false),
      ),
    );
  }

  Widget _plan(BuildContext context, Alarm a) {
    final theme = Theme.of(context);
    final ticks = _ticked.putIfAbsent(a.id, () => {});
    if (a.plan.isEmpty) {
      return _Panel(
        title: 'Response plan',
        child: Text(
          a.ruleId == 0
              ? 'No plan for this kind of alarm. An admin can add steps to '
                    'a rule in Server settings, Rules, and they show here '
                    'on the alarms it handles.'
              : 'The rule for this alarm has no steps.',
          style: theme.textTheme.bodyMedium?.copyWith(
            color: theme.colorScheme.onSurfaceVariant,
          ),
        ),
      );
    }
    return _Panel(
      title: 'Response plan',
      trailing: Text(
        '${ticks.length} of ${a.plan.length} done',
        style: theme.textTheme.labelMedium?.copyWith(
          color: theme.colorScheme.onSurfaceVariant,
        ),
      ),
      child: Column(
        children: [
          for (final (i, step) in a.plan.indexed)
            CheckboxListTile(
              dense: true,
              contentPadding: EdgeInsets.zero,
              controlAffinity: ListTileControlAffinity.leading,
              value: ticks.contains(i),
              onChanged: (on) =>
                  setState(() => on == true ? ticks.add(i) : ticks.remove(i)),
              title: Text(
                '${i + 1}. $step',
                style: ticks.contains(i)
                    ? theme.textTheme.bodyMedium?.copyWith(
                        decoration: TextDecoration.lineThrough,
                        color: theme.colorScheme.onSurfaceVariant,
                      )
                    : theme.textTheme.bodyMedium,
              ),
            ),
        ],
      ),
    );
  }

  Widget _notes(BuildContext context, Alarm a) {
    final theme = Theme.of(context);
    final canWrite =
        widget.user.canAcknowledge && widget.board.response != null;
    final muted = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    final events = <(DateTime, IconData, String, String)>[
      (a.started, Icons.notifications_active_outlined, 'Alarm started', ''),
      if (a.claimed != null)
        (a.claimed!, Icons.person_outline, '${a.claimedBy} took it', ''),
      for (final n in a.notes) (n.at, Icons.chat_bubble_outline, n.by, n.text),
      if (a.acked != null)
        (
          a.acked!,
          Icons.task_alt,
          'Acknowledged by ${a.ackedBy.isEmpty ? 'someone' : a.ackedBy}',
          '',
        ),
    ]..sort((x, y) => x.$1.compareTo(y.$1));
    final time = MaterialLocalizations.of(context);
    return _Panel(
      title: 'Notes and timeline',
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          for (final (i, (at, icon, who, text)) in events.indexed)
            IntrinsicHeight(
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  SizedBox(
                    width: 32,
                    child: Column(
                      children: [
                        Container(
                          width: 28,
                          height: 28,
                          decoration: BoxDecoration(
                            shape: BoxShape.circle,
                            color: theme.colorScheme.surfaceContainerHighest,
                            border: Border.all(
                              color: theme.colorScheme.outlineVariant,
                            ),
                          ),
                          child: Icon(
                            icon,
                            size: 15,
                            color: theme.colorScheme.onSurfaceVariant,
                          ),
                        ),
                        if (i < events.length - 1)
                          Expanded(
                            child: Container(
                              width: 1.5,
                              color: theme.colorScheme.outlineVariant,
                            ),
                          ),
                      ],
                    ),
                  ),
                  const SizedBox(width: 10),
                  Expanded(
                    child: Padding(
                      padding: const EdgeInsets.only(top: 4, bottom: 14),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text.rich(
                            TextSpan(
                              children: [
                                TextSpan(
                                  text: who,
                                  style: theme.textTheme.labelLarge?.copyWith(
                                    fontWeight: FontWeight.w600,
                                  ),
                                ),
                                TextSpan(
                                  text:
                                      '  ${time.formatTimeOfDay(TimeOfDay.fromDateTime(at), alwaysUse24HourFormat: true)}',
                                  style: muted,
                                ),
                              ],
                            ),
                          ),
                          if (text.isNotEmpty)
                            Padding(
                              padding: const EdgeInsets.only(top: 2),
                              child: Text(
                                text,
                                style: theme.textTheme.bodyMedium,
                              ),
                            ),
                        ],
                      ),
                    ),
                  ),
                ],
              ),
            ),
          if (canWrite) ...[
            const SizedBox(height: 4),
            TextField(
              controller: _note,
              minLines: 1,
              maxLines: 4,
              maxLength: 2000,
              buildCounter: (
                _, {
                required currentLength,
                required isFocused,
                maxLength,
              }) => null,
              decoration: InputDecoration(
                hintText: 'What did you see or do?',
                suffixIcon: IconButton(
                  tooltip: 'Add note',
                  onPressed: _busy ? null : _addNote,
                  icon: const Icon(Icons.send),
                ),
              ),
              onSubmitted: (_) => _addNote(),
            ),
          ],
        ],
      ),
    );
  }
}

/// A titled card on the response panel.
class _Panel extends StatelessWidget {
  const _Panel({required this.title, required this.child, this.trailing});

  final String title;
  final Widget child;
  final Widget? trailing;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Card(
      margin: EdgeInsets.zero,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(16, 14, 16, 12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Row(
              children: [
                Expanded(
                  child: Text(
                    title.toUpperCase(),
                    style: theme.textTheme.labelMedium?.copyWith(
                      letterSpacing: 1.2,
                      fontWeight: FontWeight.w700,
                      color: theme.brightness == Brightness.dark
                          ? AmaxBrand.goldLight
                          : AmaxBrand.goldDeep,
                    ),
                  ),
                ),
                ?trailing,
              ],
            ),
            const SizedBox(height: 10),
            child,
          ],
        ),
      ),
    );
  }
}

/// Asks for an optional note before acknowledging; returns null on cancel.
class _AckDialog extends StatefulWidget {
  const _AckDialog();

  @override
  State<_AckDialog> createState() => _AckDialogState();
}

class _AckDialogState extends State<_AckDialog> {
  final _text = TextEditingController();

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: const Text('Acknowledge this alarm?'),
    content: SizedBox(
      width: 420,
      child: TextField(
        controller: _text,
        autofocus: true,
        minLines: 2,
        maxLines: 5,
        maxLength: 2000,
        decoration: const InputDecoration(
          labelText: 'What was it? (optional)',
          hintText: 'Such as: delivery driver, gate left open, all clear',
        ),
      ),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(
        onPressed: () => Navigator.pop(context, _text.text),
        child: const Text('Acknowledge'),
      ),
    ],
  );
}
