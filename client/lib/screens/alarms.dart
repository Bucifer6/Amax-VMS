import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart' show IncidentSource, errorText;
import '../api/fleet.dart' show isHomeId;
import '../api/models.dart';
import '../state/board.dart';
import '../ui/incident_dialogs.dart';
import '../ui/keyboard.dart';
import '../ui/page_shown.dart';
import '../ui/priority.dart';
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
    this.commands,
    this.incidents,
    this.openIncident,
    this.openReports,
  });

  final Board board;
  final User user;
  final VmsActions actions;

  /// The keyboard's and command palette's way in; null leaves them out.
  final AlarmCommands? commands;

  /// Where alarms are added to incidents; null leaves out Add to
  /// incident.
  final IncidentSource? incidents;

  /// Shows an incident, after an alarm was added to it.
  final ValueChanged<int>? openIncident;

  /// Opens the alarm reports; null leaves the button out.
  final VoidCallback? openReports;

  @override
  State<AlarmsPage> createState() => _AlarmsPageState();
}

/// The keyboard's and the command palette's way into the Alarms page and
/// the alarm open on it. The page and its alarm panel answer while they
/// are built; the keys run the panel's own buttons, so they do just what
/// the buttons do and no more.
class AlarmCommands {
  _AlarmsPageState? _page;
  _AlarmResponsePanelState? _panel;

  /// An alarm asked for before the page was built.
  int? _pending;

  /// Set when Acknowledge all was asked for before the page was built.
  bool _pendingAll = false;

  /// Asks to acknowledge every alarm waiting in the queue, with one note.
  void acknowledgeAll() {
    final page = _page;
    if (page != null && page.mounted) {
      page._showQueue();
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (page.mounted) page._acknowledgeAll();
      });
    } else {
      _pendingAll = true;
    }
  }

  /// Shows an alarm: beside the queue in a wide window, on its own page
  /// in a narrow one.
  void show(int alarmId) {
    final page = _page;
    if (page != null && page.mounted) {
      page._reveal(alarmId);
    } else {
      _pending = alarmId;
    }
  }

  /// Selects the next ([step] 1) or previous (-1) alarm in the list.
  bool move(int step) => _page?._move(step) ?? false;

  /// Whether Space can tick the selected alarm now.
  bool get canTick => _page?._canTick ?? false;

  /// Ticks or unticks the selected alarm.
  void tick() => _page?._tickSelected();

  /// Whether Enter opens the selected alarm on its own page: only in a
  /// narrow window, where it isn't open beside the queue.
  bool get canOpen => _page?._canOpen ?? false;

  /// Opens the selected alarm on its own page.
  void open() => _page?._openSelected();

  /// How many alarms are ticked in the queue.
  int get ticked => _page?._tickedNow ?? 0;

  /// Acknowledges the ticked alarms together, asking for a note.
  void acknowledgeTicked() {
    final page = _page;
    if (page != null && page._tickedNow > 0) {
      page._acknowledgeChecked(page._checked.toList());
    }
  }

  /// The alarm open in the panel, if any.
  Alarm? get openAlarm => _panel?._shown;

  /// What the command palette calls [c] for the open alarm, or null when
  /// its button isn't there now.
  String? title(AlarmCommand c) => _panel?._title(c);

  /// Runs a key: A acknowledges the ticked alarms when some are ticked,
  /// and otherwise each letter presses its button on the open alarm.
  /// Returns null when it ran, or why it can't.
  String? press(AlarmCommand c) {
    if (c == AlarmCommand.acknowledge && ticked > 0) {
      acknowledgeTicked();
      return null;
    }
    final panel = _panel;
    if (panel == null || !panel.mounted) {
      return 'Pick an alarm first. J and K move through the queue.';
    }
    return panel._press(c);
  }
}

/// Runs an alarm key through [commands], or says why it can't.
void pressAlarmKey(
  BuildContext context,
  AlarmCommands commands,
  AlarmCommand c,
) {
  final why = commands.press(c);
  if (why == null) return;
  ScaffoldMessenger.of(context)
    ..hideCurrentSnackBar()
    ..showSnackBar(SnackBar(content: Text(why)));
}

/// The Alarms page's keys ([alarmShortcuts]: J, K and the arrows move,
/// Space ticks, Enter opens, and A, R, S, C and P act on the alarm open)
/// for an Alarms page on its own, such as in a window of its own. In the
/// main window the shell gives them.
class AlarmKeys extends StatefulWidget {
  const AlarmKeys({super.key, required this.commands, required this.child});

  /// The Alarms page under it.
  final AlarmCommands commands;
  final Widget child;

  @override
  State<AlarmKeys> createState() => _AlarmKeysState();
}

class _AlarmKeysState extends State<AlarmKeys> {
  final _keys = KeyFocusNode(debugLabel: 'Alarms keys');
  final _map = KeyMap(shortcuts: alarmShortcuts);

  AlarmCommands get _alarms => widget.commands;

  @override
  void initState() {
    super.initState();
    // The keys work at once, also under the window's own keys, unless a
    // button or text box in the page already has the keyboard.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      final had = FocusManager.instance.primaryFocus;
      if (!mounted) return;
      if (had == null ||
          had is FocusScopeNode ||
          _keys.ancestors.contains(had)) {
        _keys.requestFocus();
      }
    });
  }

  late final Map<Type, Action<Intent>> _actions = {
    MoveAlarmIntent: KeyAction<MoveAlarmIntent>((i) => _alarms.move(i.step)),
    AlarmIntent: KeyAction<AlarmIntent>(
      (i) => pressAlarmKey(context, _alarms, i.command),
    ),
    TickAlarmIntent: KeyAction<TickAlarmIntent>(
      (_) => _alarms.tick(),
      enabled: (_) => _alarms.canTick,
    ),
    OpenAlarmIntent: KeyAction<OpenAlarmIntent>(
      (_) => _alarms.open(),
      enabled: (_) => _alarms.canOpen,
    ),
  };

  @override
  void dispose() {
    _keys.dispose();
    _map.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => Actions(
    actions: _actions,
    // It only holds the keyboard for the keys: screen readers see the
    // page, not it.
    child: Focus(
      focusNode: _keys,
      autofocus: true,
      includeSemantics: false,
      onKeyEvent: _map.onKeyEvent,
      child: widget.child,
    ),
  );
}

enum _Show { waiting, all }

/// The queue's order: the most urgent first, then the newest, as the
/// server sorts it.
List<Alarm> queueOrder(Iterable<Alarm> alarms) => alarms.toList()
  ..sort((a, b) {
    final p = b.priority.compareTo(a.priority);
    return p != 0 ? p : b.started.compareTo(a.started);
  });

/// How long something has waited, in words: "under 1 min", "4 min",
/// "2 h 5 min", "3 days".
String formatWait(Duration d) {
  if (d.inMinutes < 1) return 'under 1 min';
  if (d.inHours >= 24) {
    final days = d.inDays;
    return days == 1 ? '1 day' : '$days days';
  }
  return formatLength(d);
}

/// "1 alarm", "3 alarms".
String alarmCount(int n) => n == 1 ? '1 alarm' : '$n alarms';

/// The "Show at least" choices of the Alarms page: value, label.
const priorityFilters = [
  (0, 'Any priority'),
  (2, 'Normal and above'),
  (3, 'High and above'),
  (4, 'Critical only'),
];

/// Opens one alarm on its own page, as on a phone.
Future<void> openAlarm(
  BuildContext context, {
  required Board board,
  required User user,
  required VmsActions actions,
  required int alarmId,
  IncidentSource? incidents,
  ValueChanged<int>? openIncident,
}) {
  return Navigator.of(context).push(
    MaterialPageRoute<void>(
      builder: (_) => _AlarmPage(
        alarmId: alarmId,
        board: board,
        user: user,
        actions: actions,
        incidents: incidents,
        openIncident: openIncident,
      ),
    ),
  );
}

/// One alarm on its own page, where its letter keys work as on the
/// Alarms page.
class _AlarmPage extends StatefulWidget {
  const _AlarmPage({
    required this.alarmId,
    required this.board,
    required this.user,
    required this.actions,
    this.incidents,
    this.openIncident,
  });

  final int alarmId;
  final Board board;
  final User user;
  final VmsActions actions;
  final IncidentSource? incidents;
  final ValueChanged<int>? openIncident;

  @override
  State<_AlarmPage> createState() => _AlarmPageState();
}

class _AlarmPageState extends State<_AlarmPage> {
  final _commands = AlarmCommands();
  final _keys = KeyFocusNode(
    debugLabel: 'Alarm page keys',
    skipTraversal: true,
  );
  final _keyMap = KeyMap(shortcuts: alarmCommandShortcuts);
  late final _keyActions = <Type, Action<Intent>>{
    AlarmIntent: KeyAction<AlarmIntent>(
      (i) => pressAlarmKey(context, _commands, i.command),
    ),
  };

  @override
  void dispose() {
    _keys.dispose();
    _keyMap.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final a = widget.board.alarm(widget.alarmId);
    final open = widget.openIncident;
    return Actions(
      actions: _keyActions,
      child: Focus(
        focusNode: _keys,
        autofocus: true,
        includeSemantics: false,
        onKeyEvent: _keyMap.onKeyEvent,
        child: Scaffold(
          appBar: AppBar(
            title: Text(a == null ? 'Alarm' : alarmTitle(widget.board, a)),
          ),
          body: AlarmResponsePanel(
            alarmId: widget.alarmId,
            board: widget.board,
            user: widget.user,
            actions: widget.actions,
            commands: _commands,
            incidents: widget.incidents,
            openIncident: open == null
                ? null
                : (id) {
                    // The message with Open stays when the operator goes
                    // back to the list, so this page may be gone already.
                    if (context.mounted) Navigator.of(context).pop();
                    open(id);
                  },
          ),
        ),
      ),
    );
  }
}

class _AlarmsPageState extends State<AlarmsPage> {
  _Show _show = _Show.waiting;

  /// The queue lists only what the user chose to see, unless they ask
  /// for everything. History always lists everything.
  bool _everything = false;
  int _hiddenWaiting = 0;

  /// The filters: kinds shown, the lowest priority shown, and (in the
  /// history) one state.
  final Set<String> _kinds = {...alarmKinds};
  int _minPriority = 0;
  AlarmState? _state;

  /// Who has the alarms the queue lists (null lists them all), and
  /// whether the history lists only the user's own.
  AlarmClaim? _claim;
  bool _historyMine = false;
  int? _selected;

  /// Alarms ticked in the queue, to acknowledge together.
  final Set<int> _checked = {};
  bool _showSnoozed = false;

  /// Counts the waiting time up while the page is open.
  Timer? _tick;

  /// Older alarms loaded on request, beyond what the board keeps, and
  /// where the board's own run of alarms started when they were: once it
  /// starts elsewhere (after a reload), they no longer follow on from it.
  final List<Alarm> _older = [];
  AlarmCursor? _olderFrom;
  int _olderResync = 0;
  bool _loadingOlder = false;
  bool _noMore = false;
  String? _olderError;

  /// The alarms as listed, top to bottom, for the keys that move through
  /// them; and whether the window is wide enough for the panel.
  List<int> _order = const [];
  bool _wide = true;

  /// Set while the keyboard moves the selection, so the selected alarm
  /// shows in a narrow window too and scrolls into view.
  bool _cursor = false;

  /// An alarm to bring into view, and open in a narrow window, once laid
  /// out.
  bool _revealing = false;

  @override
  void initState() {
    super.initState();
    _tick = Timer.periodic(const Duration(seconds: 30), (_) {
      if (mounted) setState(() {});
    });
    final commands = widget.commands;
    if (commands != null) {
      commands._page = this;
      final pending = commands._pending;
      commands._pending = null;
      if (pending != null) _revealNow(pending);
      if (commands._pendingAll) {
        commands._pendingAll = false;
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (mounted) _acknowledgeAll();
        });
      }
    }
  }

  /// The alarms waiting in the queue as last shown, filters applied.
  List<int> _waitingNow = const [];

  /// Shows the queue of waiting alarms, not the history.
  void _showQueue() {
    if (_show != _Show.waiting) setState(() => _show = _Show.waiting);
  }

  /// Acknowledges every alarm waiting in the queue, as shown, together.
  void _acknowledgeAll() {
    final ids = _waitingNow;
    if (ids.isEmpty) {
      ScaffoldMessenger.of(
        context,
      ).showSnackBar(const SnackBar(content: Text('No alarms are waiting.')));
      return;
    }
    _acknowledgeChecked(ids.toList());
  }

  @override
  void didUpdateWidget(AlarmsPage old) {
    super.didUpdateWidget(old);
    if (old.commands != widget.commands) {
      if (old.commands?._page == this) old.commands!._page = null;
      widget.commands?._page = this;
    }
  }

  @override
  void dispose() {
    _tick?.cancel();
    if (widget.commands?._page == this) widget.commands!._page = null;
    super.dispose();
  }

  /// Selects an alarm and shows it where it is listed: in the history if
  /// it no longer waits, under Snoozed if it is snoozed.
  void _revealNow(int id) {
    final a = widget.board.alarm(id);
    _selected = id;
    _cursor = true;
    _revealing = true;
    if (a != null && !a.needsAck) _show = _Show.all;
    if (a != null && a.needsAck && a.snoozed) {
      _show = _Show.waiting;
      _showSnoozed = true;
    }
  }

  void _reveal(int id) => setState(() => _revealNow(id));

  /// The ticked alarms the queue shows now.
  int get _tickedNow => _show == _Show.waiting ? _checked.length : 0;

  bool _move(int step) {
    final order = _order;
    if (order.isEmpty) return false;
    final i = _selected == null ? -1 : order.indexOf(_selected!);
    final next = i < 0
        ? (step > 0 ? 0 : order.length - 1)
        : (i + step).clamp(0, order.length - 1);
    setState(() {
      _selected = order[next];
      _cursor = true;
    });
    return true;
  }

  bool get _canTick {
    final id = _selected;
    return id != null &&
        _show == _Show.waiting &&
        widget.user.canAcknowledge &&
        widget.board.lifecycle != null &&
        (widget.board.alarm(id)?.waiting ?? false) &&
        _order.contains(id);
  }

  void _tickSelected() {
    final id = _selected;
    if (id == null || !_canTick) return;
    setState(
      () => _checked.contains(id) ? _checked.remove(id) : _checked.add(id),
    );
  }

  bool get _canOpen =>
      !_wide && _selected != null && _order.contains(_selected);

  void _openSelected() {
    final id = _selected;
    if (id == null) return;
    openAlarm(
      context,
      board: widget.board,
      user: widget.user,
      actions: widget.actions,
      alarmId: id,
      incidents: widget.incidents,
      openIncident: widget.openIncident,
    );
  }

  bool get _filtered =>
      _minPriority > 0 || _state != null || _kinds.length != alarmKinds.length;

  /// Whether an alarm passes the filters. Kinds with no tick (points,
  /// rules) always pass the kind filter. The history's Mine keeps the
  /// user's own; the queue's chips of who has an alarm come after these.
  bool _passes(Alarm a, {bool history = false}) =>
      a.priority >= _minPriority &&
      (_kinds.contains(a.kind) || !alarmKinds.contains(a.kind)) &&
      (!history || _state == null || a.state == _state) &&
      (!history || !_historyMine || _claimOf(a) == AlarmClaim.mine);

  AlarmClaim _claimOf(Alarm a) => AlarmClaim.of(a, widget.user.username);

  /// Whether an alarm passes the queue's chip of who has it.
  bool _claimPasses(Alarm a) => _claim == null || _claimOf(a) == _claim;

  /// Changes a filter; the older alarms loaded for the old one go, and so
  /// do those still on their way.
  void _filter(VoidCallback change) => setState(() {
    change();
    _filters++;
    _older.clear();
    _noMore = false;
    _olderError = null;
  });

  /// Goes up with each change to the filters, so older alarms asked for
  /// under other filters are dropped when they come.
  int _filters = 0;

  void _clearFilters() => _filter(() {
    _minPriority = 0;
    _state = null;
    _kinds.addAll(alarmKinds);
    _claim = null;
    _historyMine = false;
  });

  /// Loads the alarms before the ones the page has without a break,
  /// whether the filters show them or not: past the oldest of the older
  /// ones loaded (with its id, so alarms that started at the same moment
  /// aren't lost), or else past where the board's run of alarms starts.
  /// Alarms still waiting can be far older than that, so they don't
  /// count.
  Future<void> _loadOlder() async {
    final board = widget.board;
    final from = board.historyFrom;
    final resync = board.resyncVersion;
    Alarm? oldest;
    for (final a in _older.isEmpty && from == null ? board.alarms : _older) {
      if (oldest == null || newestFirst(a, oldest) > 0) oldest = a;
    }
    final olderThan = oldest == null ? from : AlarmCursor.after(oldest);
    if (olderThan == null) return;
    final filters = _filters;
    setState(() {
      _loadingOlder = true;
      _olderError = null;
    });
    try {
      final more = await widget.board.source.alarms(
        olderThan: olderThan,
        limit: 100,
        minPriority: _minPriority,
        state: _state?.wire ?? '',
        // An older server sends everyone's: the page filters them too.
        claimed: _historyMine ? AlarmClaim.mine.wire : '',
      );
      // The operator may have left the page while the server answered.
      if (!mounted) return;
      // Or changed the filters: alarms that match the new ones may lie
      // between these, and the next page would go on past them.
      if (filters != _filters) {
        setState(() => _loadingOlder = false);
        return;
      }
      setState(() {
        if (_older.isEmpty) {
          _olderFrom = from;
          _olderResync = resync;
        }
        _older.addAll(more);
        _noMore = more.isEmpty;
      });
    } catch (e) {
      if (!mounted) return;
      if (filters == _filters) setState(() => _olderError = errorText(e));
    }
    if (mounted) setState(() => _loadingOlder = false);
  }

  void _open(BuildContext context, Alarm a, bool wide) {
    if (wide) {
      setState(() {
        _selected = a.id;
        _cursor = false;
      });
      return;
    }
    setState(() => _selected = a.id);
    openAlarm(
      context,
      board: widget.board,
      user: widget.user,
      actions: widget.actions,
      alarmId: a.id,
      incidents: widget.incidents,
      openIncident: widget.openIncident,
    );
  }

  /// Acknowledges the ticked alarms together, with one note.
  Future<void> _acknowledgeChecked(List<int> ids) async {
    final note = await showDialog<String>(
      context: context,
      builder: (_) => _AckDialog(count: ids.length),
    );
    if (note == null || !mounted) return;
    final messenger = ScaffoldMessenger.of(context);
    try {
      final r = await widget.board.acknowledgeAll(ids, note: note.trim());
      if (mounted) setState(() => _checked.removeAll(ids));
      final skipped = r.skipped.length;
      messenger.hideCurrentSnackBar();
      messenger.showSnackBar(
        SnackBar(
          content: Text(
            [
              'Acknowledged ${alarmCount(r.acknowledged.length)}.',
              if (skipped > 0)
                '${alarmCount(skipped)} left alone: already acknowledged, '
                    'gone, or not yours to see.',
            ].join(' '),
          ),
        ),
      );
    } catch (e) {
      messenger.showSnackBar(
        SnackBar(content: Text('Could not acknowledge them: ${errorText(e)}')),
      );
    }
  }

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: widget.board,
      builder: (context, _) {
        final board = widget.board;
        final queue = _everything ? board.unacknowledged : board.shownWaiting;
        // The filters, then the chip of who has them.
        final filtered = queue.where((a) => _passes(a)).toList();
        final waiting = queueOrder(filtered.where(_claimPasses));
        final snoozed = queueOrder(
          (_everything ? board.snoozed : board.shownSnoozed).where(
            (a) => _passes(a) && _claimPasses(a),
          ),
        );
        _hiddenWaiting =
            board.unacknowledged.length - board.shownWaiting.length;
        if (_older.isNotEmpty &&
            (_olderFrom != board.historyFrom ||
                _olderResync != board.resyncVersion)) {
          // The board reloaded: there may be a gap before the older ones,
          // and after missed events they may have changed.
          _older.clear();
          _noMore = false;
        }
        final seen = <int>{};
        final all = [
          for (final a in [...board.alarms, ..._older])
            if (seen.add(a.id) && _passes(a, history: true)) a,
        ];
        final list = _show == _Show.waiting ? [...waiting, ...snoozed] : all;
        // Ticks stay only on alarms still waiting in the queue.
        _checked.retainAll({for (final a in waiting) a.id});
        _waitingNow = [for (final a in waiting) a.id];
        return LayoutBuilder(
          builder: (context, box) {
            final wide = box.maxWidth >= 1000;
            _wide = wide;
            if (_revealing) {
              _revealing = false;
              final id = _selected;
              // A narrow window has no panel: the alarm opens on its own.
              if (!wide && id != null) {
                WidgetsBinding.instance.addPostFrameCallback((_) {
                  if (mounted) _openSelected();
                });
              }
            }
            if (wide &&
                (_selected == null ||
                    !list.any((a) => a.id == _selected) &&
                        board.alarm(_selected!) == null)) {
              _selected = list.isEmpty ? null : list.first.id;
            }
            final column = _queue(
              context,
              wide: wide,
              queue: queue,
              filtered: filtered,
              waiting: waiting,
              snoozed: snoozed,
              history: all,
            );
            if (!wide) return column;
            // Tab goes through the whole queue before the alarm being
            // worked, not across the two by height.
            return Row(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                SizedBox(width: 420, child: FocusTraversalGroup(child: column)),
                VerticalDivider(
                  width: 1,
                  color: Theme.of(context).colorScheme.outlineVariant,
                ),
                Expanded(
                  child: FocusTraversalGroup(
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
                            commands: widget.commands,
                            incidents: widget.incidents,
                            openIncident: widget.openIncident,
                          ),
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
    BuildContext context, {
    required bool wide,
    required List<Alarm> queue,
    required List<Alarm> filtered,
    required List<Alarm> waiting,
    required List<Alarm> snoozed,
    required List<Alarm> history,
  }) {
    final theme = Theme.of(context);
    final board = widget.board;
    final onQueue = _show == _Show.waiting;
    final canTick =
        onQueue && widget.user.canAcknowledge && board.lifecycle != null;
    // Who has an alarm only means something on servers where operators
    // take them; the chips say how many each has, so they hide nothing.
    final claims = board.response != null;
    final hiddenByFilters = onQueue ? queue.length - filtered.length : 0;
    final muted = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    Widget note(IconData icon, String text, String button, VoidCallback tap) =>
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
          child: Row(
            children: [
              Icon(icon, size: 16, color: theme.colorScheme.onSurfaceVariant),
              const SizedBox(width: 6),
              Expanded(child: Text(text, style: muted)),
              TextButton(onPressed: tap, child: Text(button)),
            ],
          ),
        );
    return ColoredBox(
      color: wide ? paneColor(context) : Colors.transparent,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 16, 16, 8),
            child: Row(
              children: [
                Expanded(
                  child: SegmentedButton<_Show>(
                    showSelectedIcon: false,
                    segments: [
                      ButtonSegment(
                        value: _Show.waiting,
                        label: Text('To acknowledge (${queue.length})'),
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
                if (widget.openReports != null) ...[
                  const SizedBox(width: 8),
                  IconButton(
                    tooltip: 'Reports',
                    onPressed: widget.openReports,
                    icon: const Icon(Icons.insights_outlined),
                  ),
                ],
              ],
            ),
          ),
          _WaitingSummary(alarms: queue),
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
            child: Wrap(
              spacing: 8,
              runSpacing: 8,
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                _ChoiceFilter<int>(
                  icon: Icons.filter_alt_outlined,
                  tooltip: 'Lowest priority shown',
                  value: _minPriority,
                  choices: priorityFilters,
                  onChanged: (p) => _filter(() => _minPriority = p),
                ),
                if (!onQueue)
                  _ChoiceFilter<AlarmState?>(
                    icon: Icons.rule,
                    tooltip: 'Where alarms are in their handling',
                    value: _state,
                    choices: [
                      (null, 'Any state'),
                      for (final s in AlarmState.values) (s, s.label),
                    ],
                    onChanged: (s) => _filter(() => _state = s),
                  ),
                _KindFilter(
                  kinds: _kinds,
                  onChanged: (k, on) =>
                      _filter(() => on ? _kinds.add(k) : _kinds.remove(k)),
                ),
                if (!onQueue && claims)
                  FilterChip(
                    avatar: const Icon(Icons.person_outline, size: 18),
                    label: const Text('Mine'),
                    tooltip:
                        'Only alarms you took or that were forwarded to you',
                    selected: _historyMine,
                    showCheckmark: false,
                    onSelected: (on) => _filter(() => _historyMine = on),
                  ),
              ],
            ),
          ),
          if (onQueue && claims)
            _ClaimChips(
              value: _claim,
              counts: {
                null: filtered.length,
                for (final c in AlarmClaim.values)
                  c: filtered.where((a) => _claimOf(a) == c).length,
              },
              onChanged: (c) => setState(() => _claim = c),
            ),
          if (onQueue && (_hiddenWaiting > 0 || _everything))
            note(
              _everything ? Icons.filter_alt_off_outlined : Icons.filter_alt,
              _everything
                  ? 'Showing every alarm, not just the ones you chose'
                  : '$_hiddenWaiting more hidden by the events you chose',
              // This changes which events show, not who has them.
              _everything ? 'Only events I chose' : 'Show all',
              () => setState(() => _everything = !_everything),
            ),
          if (hiddenByFilters > 0)
            note(
              Icons.filter_list,
              '${alarmCount(hiddenByFilters)} waiting hidden by the filters',
              'Clear filters',
              _clearFilters,
            ),
          if (canTick && waiting.isNotEmpty)
            _SelectionBar(
              checked: _checked.length,
              total: waiting.length,
              onAll: (on) => setState(
                () => on
                    ? _checked.addAll(waiting.map((a) => a.id))
                    : _checked.clear(),
              ),
              onAcknowledge: () => _acknowledgeChecked(_checked.toList()),
              onAcknowledgeAll: () =>
                  _acknowledgeChecked([for (final a in waiting) a.id]),
            ),
          Divider(height: 1, color: theme.colorScheme.outlineVariant),
          Expanded(
            child: board.loading && !board.alarmsLoaded
                ? _loading()
                : onQueue
                ? _waitingList(
                    context,
                    wide,
                    waiting,
                    snoozed,
                    canTick,
                    anyFiltered: filtered.isNotEmpty,
                  )
                : _historyList(context, wide, history),
          ),
        ],
      ),
    );
  }

  Widget _card(BuildContext context, Alarm a, bool wide, {bool? checked}) =>
      Padding(
        padding: const EdgeInsets.only(bottom: 8),
        child: AlarmCard(
          alarm: a,
          board: widget.board,
          selected: (wide || _cursor) && a.id == _selected,
          reveal: _cursor,
          onTap: () => _open(context, a, wide),
          onFocused: () {
            if (_selected == a.id) return;
            setState(() {
              _selected = a.id;
              _cursor = !wide;
            });
          },
          username: widget.user.username,
          checked: checked,
          onChecked: checked == null
              ? null
              : (on) => setState(
                  () => on ? _checked.add(a.id) : _checked.remove(a.id),
                ),
        ),
      );

  Widget _waitingList(
    BuildContext context,
    bool wide,
    List<Alarm> waiting,
    List<Alarm> snoozed,
    bool canTick, {
    required bool anyFiltered,
  }) {
    if (waiting.isEmpty && snoozed.isEmpty) {
      _order = const [];
      final claim = _claim;
      // Only when alarms wait that the chip hides; otherwise say there is
      // nothing, or that the filters hide it.
      if (claim != null && anyFiltered) {
        return _noneClaimed(claim, () => setState(() => _claim = null));
      }
      return _filtered
          ? _noMatch()
          : const EmptyState(
              icon: Icons.task_alt,
              title: 'Nothing to acknowledge',
              message:
                  'Tampering, input and rule alarms appear here until '
                  'someone acknowledges them, the most urgent first. '
                  'Motion shows on the cameras without needing it.',
            );
    }
    // One heading per priority, then the snoozed alarms, folded away.
    final rows = <Widget Function()>[];
    final order = <int>[];
    for (final p in const [4, 3, 2, 1]) {
      final these = waiting.where((a) => a.priority == p).toList();
      if (these.isEmpty) continue;
      rows.add(() => _PriorityHeading(priority: p, count: these.length));
      for (final a in these) {
        order.add(a.id);
        rows.add(
          () => _card(
            context,
            a,
            wide,
            checked: canTick ? _checked.contains(a.id) : null,
          ),
        );
      }
    }
    if (snoozed.isNotEmpty) {
      rows.add(
        () => _SnoozedHeading(
          count: snoozed.length,
          open: _showSnoozed,
          toggle: () => setState(() => _showSnoozed = !_showSnoozed),
        ),
      );
      if (_showSnoozed) {
        for (final a in snoozed) {
          order.add(a.id);
          rows.add(() => _card(context, a, wide));
        }
      }
    }
    _order = order;
    return ListView.builder(
      padding: const EdgeInsets.fromLTRB(12, 4, 12, 12),
      itemCount: rows.length,
      itemBuilder: (context, i) => rows[i](),
    );
  }

  Widget _historyList(BuildContext context, bool wide, List<Alarm> list) {
    _order = [for (final a in list) a.id];
    if (list.isEmpty && (_noMore || !(_filtered || _historyMine))) {
      if (_historyMine && !_filtered) {
        return _noneClaimed(
          AlarmClaim.mine,
          () => _filter(() => _historyMine = false),
        );
      }
      return _filtered
          ? _noMatch()
          : const EmptyState(
              icon: Icons.task_alt,
              title: 'No alarms yet',
              message:
                  'Alarms appear when cameras report motion, tampering or '
                  'an input. Turn these on in each camera\'s own settings.',
            );
    }
    return ListView.builder(
      padding: const EdgeInsets.fromLTRB(12, 12, 12, 12),
      itemCount: list.length + (_noMore ? 0 : 1),
      itemBuilder: (context, i) =>
          i == list.length ? _olderButton() : _card(context, list[i], wide),
    );
  }

  Widget _loading() {
    _order = const [];
    return const Center(child: CircularProgressIndicator());
  }

  /// Says nobody, or nobody else, has an alarm, with a way back to all.
  Widget _noneClaimed(AlarmClaim claim, VoidCallback all) {
    final (icon, title, message) = switch (claim) {
      AlarmClaim.mine => (
        Icons.person_outline,
        'None of yours',
        'Alarms you take with “I\'m on it”, or that are forwarded to you, '
            'appear here.',
      ),
      AlarmClaim.others => (
        Icons.people_outline,
        'Nobody else has an alarm',
        null,
      ),
      AlarmClaim.nobody => (
        Icons.task_alt,
        'Every alarm is in hand',
        'Someone has each alarm that waits.',
      ),
    };
    return EmptyState(
      icon: icon,
      title: title,
      message: message,
      action: OutlinedButton(onPressed: all, child: const Text('Show all')),
    );
  }

  Widget _noMatch() => EmptyState(
    icon: Icons.filter_alt_off_outlined,
    title: 'Nothing matches the filters',
    message: 'Other alarms are hidden by the priority, state or kinds chosen.',
    action: OutlinedButton(
      onPressed: _clearFilters,
      child: const Text('Clear filters'),
    ),
  );

  Widget _olderButton() => Padding(
    padding: const EdgeInsets.all(16),
    child: Column(
      children: [
        if (_olderError != null)
          Padding(
            padding: const EdgeInsets.only(bottom: 8),
            child: Text('Could not load older alarms: $_olderError'),
          ),
        OutlinedButton(
          onPressed: _loadingOlder ? null : _loadOlder,
          child: Text(_loadingOlder ? 'Loading...' : 'Load older alarms'),
        ),
      ],
    ),
  );
}

/// How many alarms of each priority are waiting, and how long the oldest
/// has waited.
class _WaitingSummary extends StatelessWidget {
  const _WaitingSummary({required this.alarms});

  final List<Alarm> alarms;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final muted = theme.textTheme.labelMedium?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    final counts = {
      for (final p in const [4, 3, 2, 1]) p: 0,
    };
    DateTime? oldest;
    for (final a in alarms) {
      counts[a.priority.clamp(1, 4)] = counts[a.priority.clamp(1, 4)]! + 1;
      if (oldest == null || a.started.isBefore(oldest)) oldest = a.started;
    }
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 0, 16, 10),
      child: Wrap(
        spacing: 10,
        runSpacing: 6,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: [
          for (final MapEntry(key: p, value: n) in counts.entries)
            Semantics(
              label: '${priorityLabel(p)}: $n waiting',
              excludeSemantics: true,
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  PriorityBadge(p, dense: true),
                  const SizedBox(width: 4),
                  Text(
                    '$n',
                    style: n == 0
                        ? muted
                        : theme.textTheme.labelLarge?.copyWith(
                            fontWeight: FontWeight.w700,
                          ),
                  ),
                ],
              ),
            ),
          Text(
            oldest == null
                ? 'Nothing waiting'
                : 'Oldest waiting ${formatWait(DateTime.now().difference(oldest))}',
            style: muted,
          ),
        ],
      ),
    );
  }
}

/// The heading over one priority's alarms in the queue.
class _PriorityHeading extends StatelessWidget {
  const _PriorityHeading({required this.priority, required this.count});

  final int priority, count;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final color = PriorityColors.read(context).of(priority);
    return Semantics(
      header: true,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(4, 8, 4, 6),
        child: Row(
          children: [
            Icon(priorityIcon(priority), size: 16, color: color),
            const SizedBox(width: 6),
            Expanded(
              child: Text(
                priorityLabel(priority).toUpperCase(),
                style: theme.textTheme.labelMedium?.copyWith(
                  letterSpacing: 1.1,
                  fontWeight: FontWeight.w700,
                  color: color,
                ),
              ),
            ),
            Text(
              '$count waiting',
              style: theme.textTheme.labelMedium?.copyWith(
                color: theme.colorScheme.onSurfaceVariant,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// The heading over the snoozed alarms, which opens and folds them.
class _SnoozedHeading extends StatelessWidget {
  const _SnoozedHeading({
    required this.count,
    required this.open,
    required this.toggle,
  });

  final int count;
  final bool open;
  final VoidCallback toggle;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Padding(
      padding: const EdgeInsets.only(top: 8, bottom: 6),
      child: InkWell(
        borderRadius: BorderRadius.circular(8),
        onTap: toggle,
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 6),
          child: Row(
            children: [
              Icon(
                Icons.snooze,
                size: 16,
                color: theme.colorScheme.onSurfaceVariant,
              ),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  'Snoozed ($count)',
                  style: theme.textTheme.labelLarge?.copyWith(
                    fontWeight: FontWeight.w700,
                  ),
                ),
              ),
              Text(
                open ? 'Hide' : 'Show',
                style: theme.textTheme.labelMedium?.copyWith(
                  color: theme.colorScheme.primary,
                  fontWeight: FontWeight.w600,
                ),
              ),
              Icon(
                open ? Icons.expand_less : Icons.expand_more,
                size: 18,
                color: theme.colorScheme.primary,
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// Ticks every waiting alarm, or none, and acknowledges the ticked ones,
/// or all of them at once.
class _SelectionBar extends StatelessWidget {
  const _SelectionBar({
    required this.checked,
    required this.total,
    required this.onAll,
    required this.onAcknowledge,
    required this.onAcknowledgeAll,
  });

  final int checked, total;
  final ValueChanged<bool> onAll;
  final VoidCallback onAcknowledge;

  /// Acknowledges every waiting alarm at once, without ticking each.
  final VoidCallback onAcknowledgeAll;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Padding(
      padding: const EdgeInsets.fromLTRB(8, 0, 16, 6),
      child: Row(
        children: [
          Checkbox(
            tristate: true,
            value: checked == 0 ? false : (checked == total ? true : null),
            semanticLabel: 'Select every waiting alarm',
            onChanged: (_) => onAll(checked < total),
          ),
          Expanded(
            child: Text(
              checked == 0 ? 'Select all' : '$checked selected',
              style: theme.textTheme.labelLarge,
            ),
          ),
          if (checked > 0)
            FilledButton.icon(
              onPressed: onAcknowledge,
              icon: const Icon(Icons.done_all, size: 18),
              label: const Text('Acknowledge selected'),
            )
          else if (total > 1)
            // With large text, an icon keeps the queue from being pushed
            // off the bottom; its tooltip names it.
            MediaQuery.textScalerOf(context).scale(10) > 15
                ? IconButton(
                    key: const ValueKey('acknowledge-all'),
                    tooltip: 'Acknowledge all $total',
                    onPressed: onAcknowledgeAll,
                    icon: const Icon(Icons.done_all),
                  )
                : Flexible(
                    flex: 2,
                    child: OutlinedButton.icon(
                      key: const ValueKey('acknowledge-all'),
                      onPressed: onAcknowledgeAll,
                      icon: const Icon(Icons.done_all, size: 18),
                      label: Text(
                        'Acknowledge all $total',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                      ),
                    ),
                  ),
        ],
      ),
    );
  }
}

/// The queue's chips of who has an alarm: All, Mine (taken by or
/// forwarded to the user), Others have and Nobody has, each with an
/// icon, a word and how many wait.
class _ClaimChips extends StatelessWidget {
  const _ClaimChips({
    required this.value,
    required this.counts,
    required this.onChanged,
  });

  final AlarmClaim? value;

  /// How many wait for each choice; null for All.
  final Map<AlarmClaim?, int> counts;
  final ValueChanged<AlarmClaim?> onChanged;

  static const _choices = <(AlarmClaim?, IconData, String)>[
    (null, Icons.inbox_outlined, 'All'),
    (AlarmClaim.mine, Icons.person_outline, 'Mine'),
    (AlarmClaim.others, Icons.people_outline, 'Others have'),
    (AlarmClaim.nobody, Icons.person_off_outlined, 'Nobody has'),
  ];

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
      child: Semantics(
        container: true,
        label: 'Who has them',
        child: Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            for (final (c, icon, word) in _choices)
              ChoiceChip(
                avatar: Icon(icon, size: 18),
                label: Text(
                  '$word (${counts[c] ?? 0})',
                  semanticsLabel: '$word, ${alarmCount(counts[c] ?? 0)}',
                ),
                selected: value == c,
                showCheckmark: false,
                onSelected: (_) => onChanged(c),
              ),
          ],
        ),
      ),
    );
  }
}

/// A menu button that picks one of a few choices, labelled with the one
/// picked.
class _ChoiceFilter<T> extends StatelessWidget {
  const _ChoiceFilter({
    required this.icon,
    required this.tooltip,
    required this.value,
    required this.choices,
    required this.onChanged,
  });

  final IconData icon;
  final String tooltip;
  final T value;
  final List<(T, String)> choices;
  final ValueChanged<T> onChanged;

  @override
  Widget build(BuildContext context) {
    final label = choices
        .firstWhere((c) => c.$1 == value, orElse: () => choices.first)
        .$2;
    return MenuAnchor(
      menuChildren: [
        for (final (v, text) in choices)
          MenuItemButton(
            leadingIcon: Icon(v == value ? Icons.check : null, size: 18),
            onPressed: () => onChanged(v),
            child: Text(text),
          ),
      ],
      builder: (context, menu, _) => Tooltip(
        message: tooltip,
        child: OutlinedButton.icon(
          style: OutlinedButton.styleFrom(
            visualDensity: compactDensity(context),
            padding: const EdgeInsets.symmetric(horizontal: 10),
          ),
          onPressed: () => menu.isOpen ? menu.close() : menu.open(),
          icon: Icon(icon, size: 16),
          label: Text(label),
        ),
      ),
    );
  }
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

/// "someone" for a step nobody is named for.
String _who(String by) => by.isEmpty ? 'someone' : by;

/// The pills that say where an alarm is in its handling: who has it or
/// dealt with it, how long it has waited, and whether it escalated, was
/// forwarded or is snoozed.
List<Widget> alarmStatePills(
  BuildContext context,
  Alarm a, {
  required String username,
  AlarmSettings? settings,
}) {
  final theme = Theme.of(context);
  final colors = StateColors.read(context);
  final gold = theme.colorScheme.primary;
  final time = MaterialLocalizations.of(context);
  String clock(DateTime t) => time.formatTimeOfDay(
    TimeOfDay.fromDateTime(t),
    alwaysUse24HourFormat: true,
  );
  final mine =
      a.claimedBy.isNotEmpty &&
      a.claimedBy.toLowerCase() == username.toLowerCase();
  return [
    if (a.resolved != null)
      _Pill(
        icon: Icons.verified_outlined,
        text: [
          'Resolved by ${_who(a.resolvedBy)}',
          if (a.disposition.isNotEmpty)
            settings?.labelOf(a.disposition) ?? a.disposition,
        ].join(': '),
        color: colors.normal,
      )
    else if (a.acked != null)
      _Pill(
        icon: Icons.check_circle,
        text: a.autoAcknowledged
            ? 'Acknowledged automatically'
            : 'Acknowledged by ${_who(a.ackedBy)}',
        color: colors.normal,
      )
    else if (a.snoozed)
      _Pill(
        icon: Icons.snooze,
        text: 'Snoozed until ${clock(a.snoozedUntil!)}',
        color: colors.offline,
      )
    else if (a.forwardedTo.isNotEmpty && a.forwardedTo == a.claimedBy)
      _Pill(
        icon: Icons.forward_to_inbox,
        text: mine ? 'Forwarded to you' : 'Forwarded to ${a.forwardedTo}',
        color: gold,
      )
    else if (a.claimedBy.isNotEmpty)
      _Pill(
        icon: Icons.person,
        text: mine ? 'You have it' : 'In hand: ${a.claimedBy}',
        color: gold,
      )
    else if (a.needsAck)
      _Pill(
        icon: Icons.schedule,
        text: 'Nobody has it yet',
        color: colors.alarm,
      ),
    if (a.needsAck && !a.snoozed)
      _Pill(
        icon: Icons.hourglass_bottom,
        text: 'Waiting ${formatWait(DateTime.now().difference(a.started))}',
        color: theme.colorScheme.onSurfaceVariant,
      ),
    if (a.escalations > 0)
      _Pill(
        icon: Icons.trending_up,
        text: a.escalations == 1
            ? 'Escalated'
            : 'Escalated ${a.escalations} times',
        color: colors.alarm,
      ),
  ];
}

/// One alarm in the queue: a coloured edge and badge for how urgent it
/// is, what and where, when, and where it is in its handling. With
/// [onChecked], a tick box picks it to acknowledge with others.
///
/// Tab reaches each card in turn, with a ring round the one that has the
/// keyboard. When the selection moves on from a card with the keyboard,
/// the keyboard follows it.
class AlarmCard extends StatefulWidget {
  const AlarmCard({
    super.key,
    required this.alarm,
    required this.board,
    required this.onTap,
    this.selected = false,
    this.checked,
    this.onChecked,
    this.username = '',
    this.onFocused,
    this.reveal = false,
  });

  final Alarm alarm;
  final Board board;
  final VoidCallback onTap;
  final bool selected;

  /// The signed-in user, so their own alarms say "You have it".
  final String username;
  final bool? checked;
  final ValueChanged<bool>? onChecked;

  /// Called when the card gets the keyboard.
  final VoidCallback? onFocused;

  /// Scrolls the card into view when it becomes the selected one.
  final bool reveal;

  @override
  State<AlarmCard> createState() => _AlarmCardState();
}

/// The keyboard on an alarm card.
class _AlarmRowNode extends KeyFocusNode {
  _AlarmRowNode() : super(debugLabel: 'Alarm card');
}

class _AlarmCardState extends State<AlarmCard> {
  final _node = _AlarmRowNode();
  bool _focused = false;

  @override
  void didUpdateWidget(AlarmCard old) {
    super.didUpdateWidget(old);
    if (widget.selected && !old.selected) {
      if (!_node.hasFocus &&
          FocusManager.instance.primaryFocus is _AlarmRowNode) {
        _node.requestFocus();
      }
      if (widget.reveal) {
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (!mounted) return;
          Scrollable.ensureVisible(
            context,
            alignmentPolicy: ScrollPositionAlignmentPolicy.keepVisibleAtEnd,
          );
          Scrollable.ensureVisible(
            context,
            alignmentPolicy: ScrollPositionAlignmentPolicy.keepVisibleAtStart,
          );
        });
      }
    }
  }

  @override
  void dispose() {
    _node.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final AlarmCard(
      :alarm,
      :board,
      :onTap,
      :selected,
      :username,
      :checked,
      :onChecked,
    ) = widget;
    final theme = Theme.of(context);
    final ring =
        _focused &&
        FocusManager.instance.highlightMode == FocusHighlightMode.traditional;
    final a = alarm;
    final edge = PriorityColors.read(context).of(a.priority);
    final when = a.active
        ? '${formatWhen(context, a.started)}, still active'
        : '${formatWhen(context, a.started)}, '
              '${formatLength(a.ended!.difference(a.started))}';
    final title = alarmTitle(board, a);
    final pills = alarmStatePills(
      context,
      a,
      username: username,
      settings: board.alarmSettings,
    );
    return Material(
      color: selected
          ? (theme.brightness == Brightness.dark
                ? statusTint(StateColors.read(context).selected)
                : theme.colorScheme.secondaryContainer.withValues(alpha: 0.6))
          : theme.colorScheme.surfaceContainerLowest,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(10),
        side: ring
            ? BorderSide(
                color: theme.colorScheme.primary,
                width: 3,
                strokeAlign: BorderSide.strokeAlignOutside,
              )
            : BorderSide(
                color: selected
                    ? StateColors.read(context).selected
                    : theme.colorScheme.outlineVariant,
              ),
      ),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: onTap,
        focusNode: _node,
        onFocusChange: (on) {
          setState(() => _focused = on);
          if (on) widget.onFocused?.call();
        },
        child: IntrinsicHeight(
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Container(width: 4, color: edge),
              if (onChecked != null)
                Padding(
                  padding: const EdgeInsets.only(left: 2, top: 4),
                  child: Align(
                    alignment: Alignment.topCenter,
                    child: Checkbox(
                      value: checked ?? false,
                      semanticLabel: 'Select $title',
                      onChanged: (on) => onChecked(on ?? false),
                    ),
                  ),
                )
              else
                Padding(
                  padding: const EdgeInsets.fromLTRB(12, 12, 12, 0),
                  child: Icon(alarmKindIcon(a.kind), color: edge),
                ),
              Expanded(
                child: Padding(
                  padding: EdgeInsets.fromLTRB(
                    onChecked != null ? 4 : 0,
                    10,
                    12,
                    10,
                  ),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Row(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Expanded(
                            child: Text(
                              title,
                              style: theme.textTheme.titleSmall?.copyWith(
                                fontWeight: FontWeight.w600,
                              ),
                            ),
                          ),
                          const SizedBox(width: 8),
                          PriorityBadge(a.priority, dense: true),
                        ],
                      ),
                      const SizedBox(height: 2),
                      Text(
                        when,
                        style: theme.textTheme.bodySmall?.copyWith(
                          color: theme.colorScheme.onSurfaceVariant,
                        ),
                      ),
                      if (pills.isNotEmpty) ...[
                        const SizedBox(height: 6),
                        Wrap(spacing: 6, runSpacing: 4, children: pills),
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
    padding: const EdgeInsets.symmetric(horizontal: Space.sm, vertical: 3),
    decoration: BoxDecoration(
      color: statusTint(color),
      borderRadius: BorderRadius.circular(Corners.pill),
    ),
    child: Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        if (icon != null) ...[
          Icon(icon, size: 14, color: color),
          const SizedBox(width: 4),
        ],
        Flexible(
          child: Text(
            text,
            style: Theme.of(context).textTheme.labelMedium
                ?.copyWith(color: color, fontWeight: FontWeight.w600),
          ),
        ),
      ],
    ),
  );
}

/// Ticks on response plan steps, kept while the app runs so switching
/// between alarms doesn't lose them.
final Map<int, Set<int>> _ticked = {};

/// The alarm being worked: live video, who has it, the response plan and
/// the history, with claim, acknowledge, resolve, snooze, forward and
/// recording buttons.
class AlarmResponsePanel extends StatefulWidget {
  const AlarmResponsePanel({
    super.key,
    required this.alarmId,
    required this.board,
    required this.user,
    required this.actions,
    this.commands,
    this.incidents,
    this.openIncident,
  });

  final int alarmId;
  final Board board;
  final User user;
  final VmsActions actions;

  /// The keys' way to the panel's buttons; null leaves them out.
  final AlarmCommands? commands;

  /// Where the alarm can be added to an incident; null leaves out Add to
  /// incident.
  final IncidentSource? incidents;

  /// Shows an incident the alarm was added to.
  final ValueChanged<int>? openIncident;

  @override
  State<AlarmResponsePanel> createState() => _AlarmResponsePanelState();
}

/// The quick snooze choices, in minutes.
const snoozeChoices = [(5, '5 minutes'), (15, '15 minutes'), (60, '1 hour')];

/// The longest snooze the server takes, in minutes.
const maxSnoozeMinutes = 480;

class _AlarmResponsePanelState extends State<AlarmResponsePanel> {
  /// The alarm as the server last gave it, with notes, history and plan.
  Alarm? _detail;
  String? _loadError;
  int _historySeen = -1;
  bool _busy = false;

  /// Counts reads of the detail, so a read that comes back after a later
  /// one is dropped rather than show an older history.
  int _loads = 0;
  final _note = TextEditingController();

  /// The alarm settings of the alarm's own server, loaded when first
  /// needed, for its outcomes.
  Future<AlarmSettings>? _settings;
  AlarmSettings? _knownSettings;

  /// Opens the snooze choices for the S key, with the first one focused.
  final _snoozeMenu = MenuController();
  final _firstSnooze = FocusNode(debugLabel: 'First snooze choice');

  @override
  void initState() {
    super.initState();
    widget.board.addListener(_onBoard);
    widget.commands?._panel = this;
    _load();
  }

  /// Whether the board counts the alarm as open: while it shows, not
  /// while Alarms is kept hidden behind another page, so an escalation
  /// is announced then.
  bool _counted = false;

  void _count(bool on) {
    if (on == _counted) return;
    _counted = on;
    if (on) {
      widget.board.openedAlarm(widget.alarmId);
    } else {
      widget.board.closedAlarm(widget.alarmId);
    }
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _count(PageShown.of(context));
  }

  @override
  void didUpdateWidget(AlarmResponsePanel old) {
    super.didUpdateWidget(old);
    if (old.commands != widget.commands) {
      if (old.commands?._panel == this) old.commands!._panel = null;
      widget.commands?._panel = this;
    }
    if (old.board != widget.board || old.alarmId != widget.alarmId) {
      old.board.removeListener(_onBoard);
      widget.board.addListener(_onBoard);
      if (_counted) {
        old.board.closedAlarm(old.alarmId);
        widget.board.openedAlarm(widget.alarmId);
      }
      _detail = null;
      _load();
    }
  }

  @override
  void dispose() {
    widget.board.removeListener(_onBoard);
    if (_counted) widget.board.closedAlarm(widget.alarmId);
    if (widget.commands?._panel == this) widget.commands!._panel = null;
    _note.dispose();
    _firstSnooze.dispose();
    super.dispose();
  }

  /// The alarm as shown: the board's live copy with the server's detail.
  Alarm? get _shown {
    final live = widget.board.alarm(widget.alarmId);
    final detail = _detail;
    return live == null
        ? detail
        : detail == null
        ? live
        : live.withDetail(detail);
  }

  /// Which of the panel's buttons show for [a], for this user and server.
  ({bool claim, bool mine, bool ack, bool resolve, bool setAside, bool play})
  _can(Alarm a) {
    final board = widget.board;
    final user = widget.user;
    final canWork = user.canAcknowledge && a.acked == null;
    // Resolving, snoozing and forwarding need a server from 0.19.
    final handles = user.canAcknowledge && board.lifecycle != null;
    return (
      claim: canWork && board.response != null,
      mine:
          a.claimedBy.isNotEmpty &&
          a.claimedBy.toLowerCase() == user.username.toLowerCase(),
      ack: canWork && a.needsAck,
      resolve:
          handles &&
          a.lifecycle &&
          a.resolved == null &&
          !isActivityKind(a.kind),
      setAside: handles && a.lifecycle && a.needsAck,
      play:
          board.tile(a.cameraId) != null &&
          board.media.fullStream(a.cameraId) != null &&
          widget.actions.recordings != null,
    );
  }

  /// What the command palette calls [c] for the open alarm, or null when
  /// its button isn't there now.
  String? _title(AlarmCommand c) {
    final a = _shown;
    if (a == null || _busy) return null;
    final can = _can(a);
    return switch (c) {
      AlarmCommand.acknowledge => can.ack ? 'Acknowledge selected alarm' : null,
      AlarmCommand.resolve => can.resolve ? 'Resolve selected alarm' : null,
      AlarmCommand.snooze =>
        !can.setAside
            ? null
            : a.snoozed
            ? 'Bring selected alarm back'
            : 'Snooze selected alarm',
      AlarmCommand.claim =>
        !can.claim
            ? null
            : can.mine
            ? 'Let selected alarm go'
            : a.claimedBy.isEmpty
            ? 'Take selected alarm (I\'m on it)'
            : 'Take over selected alarm',
      AlarmCommand.play => can.play ? 'Play selected alarm\'s recording' : null,
    };
  }

  /// Presses [c]'s button, as the keyboard asks. Returns null when it
  /// ran, or why it can't.
  String? _press(AlarmCommand c) {
    final a = _shown;
    if (a == null) return 'The alarm is still loading.';
    if (_busy) return 'Wait for the last step to finish.';
    if (c != AlarmCommand.play && !widget.user.canAcknowledge) {
      return 'Your account can see alarms but not handle them.';
    }
    final can = _can(a);
    final old = widget.board.lifecycle == null || !a.lifecycle
        ? 'This server is too old for that. It needs ${AppBrand.name} 0.19 or '
              'later.'
        : null;
    switch (c) {
      case AlarmCommand.acknowledge:
        if (!can.ack) {
          return a.acked != null
              ? 'This alarm is already acknowledged.'
              : 'This kind of alarm needs no acknowledging.';
        }
        _acknowledge(a);
      case AlarmCommand.resolve:
        if (!can.resolve) {
          return a.resolved != null
              ? 'This alarm is already resolved.'
              : old ?? 'This kind of alarm needs no resolving.';
        }
        _resolve(a);
      case AlarmCommand.snooze:
        if (!can.setAside) {
          return old ??
              'Only alarms waiting to be acknowledged can be snoozed.';
        }
        if (a.snoozed) {
          _snooze(a, 0);
        } else {
          _snoozeMenu.open();
          WidgetsBinding.instance.addPostFrameCallback((_) {
            if (mounted && _snoozeMenu.isOpen) _firstSnooze.requestFocus();
          });
        }
      case AlarmCommand.claim:
        if (!can.claim) {
          return a.acked != null
              ? 'This alarm is already acknowledged.'
              : 'This server can\'t say who has an alarm.';
        }
        _claim(a, release: can.mine);
      case AlarmCommand.play:
        if (!can.play) return 'There is no recording to play for this alarm.';
        _play(a);
    }
    return null;
  }

  void _claim(Alarm a, {required bool release}) => _run(
    release ? 'Could not let it go' : 'Could not take it',
    () => widget.board.claim(a, release: release),
  );

  void _play(Alarm a) {
    final tile = widget.board.tile(a.cameraId);
    final stream = widget.board.media.fullStream(a.cameraId);
    if (tile == null || stream == null) return;
    widget.actions.recordings?.call(
      context,
      tile.camera,
      stream,
      at: a.started,
    );
  }

  /// Open in tile: the alarm's camera in the selected Live tile, at the
  /// moment the alarm started.
  void _openInTile(Alarm a) {
    final tile = widget.board.tile(a.cameraId);
    if (tile == null) return;
    widget.actions.openInTile?.call(tile.camera, a.started);
  }

  void _onBoard() {
    if (widget.board.historyVersion(widget.alarmId) != _historySeen) _load();
  }

  Future<void> _load() async {
    _historySeen = widget.board.historyVersion(widget.alarmId);
    final r = widget.board.response;
    if (r == null) return;
    final load = ++_loads;
    try {
      final a = await r.alarm(widget.alarmId);
      if (!mounted || load != _loads) return;
      setState(() {
        _detail = a;
        _loadError = null;
      });
      if (widget.board.lifecycle != null &&
          a.lifecycle &&
          a.history.any((e) => e.action == 'resolved')) {
        _outcomes().ignore();
      }
    } catch (e) {
      // An older server, or the alarm was pruned: the board's copy shows.
      if (mounted && load == _loads) setState(() => _loadError = errorText(e));
    }
  }

  /// The outcomes of the alarm's server, asked for again after a failure.
  Future<AlarmSettings> _outcomes() => _settings ??= widget.board.lifecycle!
      .alarmSettings(alarmId: widget.alarmId)
      .then(
        (s) {
          if (mounted) setState(() => _knownSettings = s);
          return s;
        },
        onError: (Object e) {
          _settings = null;
          throw e;
        },
      );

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

  /// Says how a step went, in place of what was said before.
  void _said(String text) => ScaffoldMessenger.of(context)
    ..hideCurrentSnackBar()
    ..showSnackBar(SnackBar(content: Text(text)));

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

  Future<void> _resolve(Alarm a) async {
    final got = await showDialog<(String, String)>(
      context: context,
      builder: (_) => ResolveDialog(load: _outcomes),
    );
    if (got == null || !mounted) return;
    await _run('Could not resolve it', () async {
      await widget.board.resolve(a, disposition: got.$1, note: got.$2);
      if (mounted) _said('Resolved: ${alarmTitle(widget.board, a)}');
    });
  }

  Future<void> _snooze(Alarm a, int? minutes) async {
    var note = '';
    if (minutes == null) {
      final got = await showDialog<(int, String)>(
        context: context,
        builder: (_) => const SnoozeDialog(),
      );
      if (got == null || !mounted) return;
      (minutes, note) = got;
    }
    final m = minutes;
    await _run(
      m == 0 ? 'Could not bring it back' : 'Could not snooze it',
      () async {
        await widget.board.snooze(a, m, note: note);
        if (mounted) {
          _said(
            m == 0
                ? 'Back in the queue.'
                : 'Snoozed for ${formatLength(Duration(minutes: m))}. It '
                      'comes back by itself.',
          );
        }
      },
    );
  }

  /// Operators add alarms to the home server's incidents: alarms from
  /// other servers have ids the home server does not know.
  bool _canAddToIncident(Alarm a) =>
      widget.incidents != null &&
      widget.user.canAcknowledge &&
      a.id > 0 &&
      isHomeId(a.id);

  Future<void> _addToIncident(Alarm a) => addToIncident(
    context,
    source: widget.incidents!,
    item: NewIncidentItem.alarm(a.id),
    what: 'the alarm',
    title: alarmTitle(widget.board, a),
    priority: a.priority,
    onOpen: widget.openIncident,
  );

  Future<void> _forward(Alarm a) async {
    final got = await showDialog<(String, String)>(
      context: context,
      builder: (_) => ForwardDialog(
        load: () => widget.board.lifecycle!.forwardTargets(a.id),
      ),
    );
    if (got == null || !mounted) return;
    await _run('Could not forward it', () async {
      await widget.board.forward(a, got.$1, note: got.$2);
      if (mounted) _said('Forwarded to ${got.$1}.');
    });
  }

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: widget.board,
      builder: (context, _) {
        final board = widget.board;
        final a = _shown;
        if (a == null) {
          if (_loadError != null || board.response == null) {
            return EmptyState(
              icon: Icons.cloud_off,
              title: 'Cannot show this alarm',
              message:
                  _loadError ?? 'It is no longer on the server, or too old.',
              action: board.response == null
                  ? null
                  : OutlinedButton(
                      onPressed: _load,
                      child: const Text('Try again'),
                    ),
            );
          }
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
    final color = PriorityColors.read(context).of(a.priority);
    final can = _can(a);
    final mine = can.mine;
    final canResolve = can.resolve;
    final canSetAside = can.setAside;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            CircleAvatar(
              radius: 22,
              backgroundColor: statusTint(color),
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
                    crossAxisAlignment: WrapCrossAlignment.center,
                    children: [
                      PriorityBadge(a.priority),
                      _Pill(
                        icon: a.active ? Icons.circle : Icons.history,
                        text: a.active
                            ? 'Active since ${formatWhen(context, a.started)}'
                            : '${formatWhen(context, a.started)}, '
                                  '${formatLength(a.ended!.difference(a.started))}',
                        color: a.active ? color : colors.offline,
                      ),
                      ...alarmStatePills(
                        context,
                        a,
                        username: user.username,
                        settings: _knownSettings ?? board.alarmSettings,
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
            if (can.claim)
              mine
                  ? OutlinedButton.icon(
                      onPressed: _busy ? null : () => _claim(a, release: true),
                      icon: const Icon(Icons.person_remove_outlined),
                      label: const Text('Let it go'),
                    )
                  : FilledButton.tonalIcon(
                      onPressed: _busy ? null : () => _claim(a, release: false),
                      icon: const Icon(Icons.front_hand_outlined),
                      label: Text(
                        a.claimedBy.isEmpty ? "I'm on it" : 'Take it over',
                      ),
                    ),
            if (can.ack)
              FilledButton.icon(
                onPressed: _busy ? null : () => _acknowledge(a),
                icon: const Icon(Icons.done),
                label: const Text('Acknowledge'),
              ),
            if (canResolve)
              FilledButton.tonalIcon(
                onPressed: _busy ? null : () => _resolve(a),
                icon: const Icon(Icons.verified_outlined),
                label: const Text('Resolve'),
              ),
            if (canSetAside && a.snoozed)
              OutlinedButton.icon(
                onPressed: _busy ? null : () => _snooze(a, 0),
                icon: const Icon(Icons.alarm_on),
                label: const Text('Bring it back'),
              )
            else if (canSetAside)
              MenuAnchor(
                controller: _snoozeMenu,
                menuChildren: [
                  for (final (i, (m, label)) in snoozeChoices.indexed)
                    MenuItemButton(
                      focusNode: i == 0 ? _firstSnooze : null,
                      onPressed: () => _snooze(a, m),
                      child: Text(label),
                    ),
                  MenuItemButton(
                    onPressed: () => _snooze(a, null),
                    child: const Text('Other time...'),
                  ),
                ],
                builder: (context, menu, _) => OutlinedButton.icon(
                  onPressed: _busy
                      ? null
                      : () => menu.isOpen ? menu.close() : menu.open(),
                  icon: const Icon(Icons.snooze),
                  label: const Text('Snooze'),
                ),
              ),
            if (canSetAside)
              OutlinedButton.icon(
                onPressed: _busy ? null : () => _forward(a),
                icon: const Icon(Icons.forward_to_inbox),
                label: const Text('Forward'),
              ),
            if (_canAddToIncident(a))
              OutlinedButton.icon(
                onPressed: () => _addToIncident(a),
                icon: const Icon(Icons.create_new_folder_outlined),
                label: const Text('Add to incident'),
              ),
            if (can.play)
              OutlinedButton.icon(
                onPressed: () => _play(a),
                icon: const Icon(Icons.play_arrow),
                label: const Text('Play recording'),
              ),
            if (can.play && widget.actions.openInTile != null)
              OutlinedButton.icon(
                onPressed: () => _openInTile(a),
                icon: const Icon(Icons.grid_view),
                label: const Text('Open in tile'),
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

  /// The timeline's entries, oldest first: when, icon, what happened
  /// and who did it, and what they wrote.
  List<(DateTime, IconData, String, String)> _timeline(Alarm a) {
    final settings = _knownSettings ?? widget.board.alarmSettings;
    final start = (
      a.started,
      Icons.notifications_active_outlined,
      'Alarm started',
      '',
    );
    // Servers from 0.19 keep every step; older ones only notes, the
    // current holder and the acknowledgement.
    if (a.history.isEmpty) {
      return [
        start,
        if (a.claimed != null)
          (a.claimed!, Icons.person_outline, '${a.claimedBy} took it', ''),
        for (final n in a.notes)
          (n.at, Icons.chat_bubble_outline, n.by, n.text),
        if (a.acked != null)
          (
            a.acked!,
            Icons.task_alt,
            a.autoAcknowledged
                ? 'Acknowledged automatically'
                : 'Acknowledged by ${_who(a.ackedBy)}',
            '',
          ),
      ]..sort((x, y) => x.$1.compareTo(y.$1));
    }
    return [start, for (final e in a.history) historyEntry(e, settings)];
  }

  Widget _notes(BuildContext context, Alarm a) {
    final theme = Theme.of(context);
    final canWrite =
        widget.user.canAcknowledge && widget.board.response != null;
    final muted = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    final events = _timeline(a);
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
                labelText: 'Add a note',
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

/// One step of an alarm's history as the timeline shows it: when, its
/// icon, what happened and who did it, and what they wrote.
(DateTime, IconData, String, String) historyEntry(
  AlarmNote e, [
  AlarmSettings? settings,
]) {
  final who = e.by.isEmpty ? 'Someone' : e.by;
  final minutes = int.tryParse(e.detail) ?? 0;
  final (icon, what) = switch (e.action) {
    'claimed' => (Icons.front_hand_outlined, '$who took it'),
    'released' => (Icons.person_remove_outlined, '$who let it go'),
    // The server acknowledged it as it started (see Alarm.autoAcknowledged).
    'acknowledged' when e.detail == 'automatic' => (
      Icons.task_alt,
      'Acknowledged automatically',
    ),
    'acknowledged' => (Icons.task_alt, 'Acknowledged by ${_who(e.by)}'),
    'resolved' => (
      Icons.verified_outlined,
      [
        'Resolved by ${_who(e.by)}',
        if (e.detail.isNotEmpty) settings?.labelOf(e.detail) ?? e.detail,
      ].join(': '),
    ),
    'snoozed' when minutes == 0 => (Icons.alarm_on, '$who brought it back'),
    'snoozed' => (
      Icons.snooze,
      '$who snoozed it for ${formatLength(Duration(minutes: minutes))}',
    ),
    'forwarded' => (
      Icons.forward_to_inbox,
      e.detail.isEmpty
          ? '$who forwarded it'
          : '$who forwarded it to ${e.detail}',
    ),
    'escalated' => (
      Icons.trending_up,
      minutes > 1
          ? 'Escalated again: nobody has acknowledged it ($minutes times so far)'
          : 'Escalated: nobody has acknowledged it',
    ),
    'note' => (Icons.chat_bubble_outline, who),
    _ => (Icons.history, '$who: ${e.action}'),
  };
  return (e.at, icon, what, e.text);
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
                      color: theme.colorScheme.primary,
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

/// A note field for the lifecycle dialogs.
class _NoteField extends StatelessWidget {
  const _NoteField({
    required this.controller,
    this.label = 'Note (optional)',
    this.hint = '',
    this.autofocus = false,
  });

  final TextEditingController controller;
  final String label, hint;
  final bool autofocus;

  @override
  Widget build(BuildContext context) => TextField(
    controller: controller,
    autofocus: autofocus,
    minLines: 2,
    maxLines: 5,
    maxLength: 2000,
    decoration: InputDecoration(
      labelText: label,
      hintText: hint.isEmpty ? null : hint,
    ),
  );
}

/// Lets Ctrl+Enter (Cmd+Enter on a Mac) confirm a dialog from its note
/// box, where Enter starts a new line. Does nothing while [confirm] is
/// null, as while a choice is still needed.
Widget _confirmKeys(VoidCallback? confirm, Widget child) => KeyBindings(
  bindings: {
    if (confirm != null) ...{
      const SingleActivator(LogicalKeyboardKey.enter, control: true): confirm,
      const SingleActivator(LogicalKeyboardKey.enter, meta: true): confirm,
    },
  },
  child: child,
);

/// Asks for an optional note before acknowledging one alarm, or [count]
/// of them; returns null on cancel.
class _AckDialog extends StatefulWidget {
  const _AckDialog({this.count = 1});

  final int count;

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
  Widget build(BuildContext context) =>
      _confirmKeys(() => Navigator.pop(context, _text.text), _dialog(context));

  Widget _dialog(BuildContext context) => AlertDialog(
    title: Text(
      widget.count == 1
          ? 'Acknowledge this alarm?'
          : 'Acknowledge ${alarmCount(widget.count)}?',
    ),
    content: SizedBox(
      width: 420,
      child: _NoteField(
        controller: _text,
        autofocus: true,
        label: widget.count == 1
            ? 'What was it? (optional)'
            : 'What were they? (optional, kept with each)',
        hint: 'Such as: delivery driver, gate left open, all clear',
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

/// Asks how an alarm ended: one of the server's outcomes and a note.
/// Returns the outcome code (empty for none) and the note, or null on
/// cancel.
class ResolveDialog extends StatefulWidget {
  const ResolveDialog({super.key, required this.load});

  /// The alarm settings of the alarm's server, for its outcomes.
  final Future<AlarmSettings> Function() load;

  @override
  State<ResolveDialog> createState() => _ResolveDialogState();
}

class _ResolveDialogState extends State<ResolveDialog> {
  AlarmSettings? _settings;
  String? _error;
  String _choice = '';
  final _text = TextEditingController();

  @override
  void initState() {
    super.initState();
    _fetch();
  }

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  Future<void> _fetch() async {
    setState(() => _error = null);
    try {
      final s = await widget.load();
      if (mounted) setState(() => _settings = s);
    } catch (e) {
      if (mounted) setState(() => _error = errorText(e));
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final s = _settings;
    final needed = s?.requireDisposition ?? false;
    final ready = s != null && (!needed || _choice.isNotEmpty);
    final Widget body;
    if (_error != null) {
      body = Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text('Could not load the outcomes: $_error'),
          const SizedBox(height: 8),
          OutlinedButton(onPressed: _fetch, child: const Text('Try again')),
        ],
      );
    } else if (s == null) {
      body = const Padding(
        padding: EdgeInsets.symmetric(vertical: 24),
        child: Center(child: CircularProgressIndicator()),
      );
    } else {
      body = Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            'Resolving closes the alarm and acknowledges it if nobody has.',
            style: theme.textTheme.bodyMedium,
          ),
          if (s.dispositions.isNotEmpty) ...[
            const SizedBox(height: 12),
            Text(
              needed
                  ? 'What was the outcome?'
                  : 'What was the outcome? '
                        '(optional)',
              style: theme.textTheme.labelLarge,
            ),
            RadioGroup<String>(
              groupValue: _choice,
              onChanged: (v) => setState(() => _choice = v ?? ''),
              child: Column(
                children: [
                  for (final d in s.dispositions)
                    RadioListTile<String>(
                      value: d.code,
                      dense: true,
                      contentPadding: EdgeInsets.zero,
                      title: Text(d.label),
                    ),
                ],
              ),
            ),
            if (needed && _choice.isEmpty)
              Text(
                'Choose an outcome to resolve it.',
                style: theme.textTheme.bodySmall?.copyWith(
                  color: theme.colorScheme.error,
                ),
              ),
          ] else if (needed)
            Padding(
              padding: const EdgeInsets.only(top: 12),
              child: Text(
                'This server asks for an outcome but has none set. An '
                'admin can add them in Server settings, Alarm handling.',
                style: theme.textTheme.bodySmall?.copyWith(
                  color: theme.colorScheme.error,
                ),
              ),
            ),
          const SizedBox(height: 12),
          _NoteField(
            controller: _text,
            hint: 'Such as: fox on the fence, keyholder told',
          ),
        ],
      );
    }
    final done = ready
        ? () => Navigator.pop(context, (_choice, _text.text.trim()))
        : null;
    return _confirmKeys(done, _dialog(body, done));
  }

  Widget _dialog(Widget body, VoidCallback? done) {
    return AlertDialog(
      title: const Text('Resolve this alarm'),
      content: SizedBox(width: 440, child: SingleChildScrollView(child: body)),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(onPressed: done, child: const Text('Resolve')),
      ],
    );
  }
}

/// Asks for how long to snooze an alarm, 1 to 480 minutes, and a note.
/// Returns the minutes and the note, or null on cancel.
class SnoozeDialog extends StatefulWidget {
  const SnoozeDialog({super.key});

  @override
  State<SnoozeDialog> createState() => _SnoozeDialogState();
}

class _SnoozeDialogState extends State<SnoozeDialog> {
  final _minutes = TextEditingController(text: '30');
  final _text = TextEditingController();
  String? _error;

  @override
  void dispose() {
    _minutes.dispose();
    _text.dispose();
    super.dispose();
  }

  void _done() {
    final m = int.tryParse(_minutes.text.trim());
    if (m == null || m < 1 || m > maxSnoozeMinutes) {
      setState(() => _error = 'Snooze for 1 to $maxSnoozeMinutes minutes.');
      return;
    }
    Navigator.pop(context, (m, _text.text.trim()));
  }

  @override
  Widget build(BuildContext context) => _confirmKeys(_done, _dialog(context));

  Widget _dialog(BuildContext context) => AlertDialog(
    title: const Text('Snooze this alarm'),
    content: SizedBox(
      width: 420,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            'It leaves the queue and comes back by itself. It does not '
            'escalate while snoozed.',
            style: Theme.of(context).textTheme.bodyMedium,
          ),
          const SizedBox(height: 12),
          TextField(
            controller: _minutes,
            autofocus: true,
            keyboardType: TextInputType.number,
            inputFormatters: [FilteringTextInputFormatter.digitsOnly],
            decoration: InputDecoration(
              labelText: 'Minutes',
              helperText: 'Up to 8 hours ($maxSnoozeMinutes minutes)',
              errorText: _error,
            ),
            onSubmitted: (_) => _done(),
          ),
          const SizedBox(height: 8),
          _NoteField(controller: _text, hint: 'Such as: engineer on site'),
        ],
      ),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(onPressed: _done, child: const Text('Snooze')),
    ],
  );
}

/// Picks who to hand an alarm to: enabled operators and admins who can
/// see its camera. Returns their username and a note, or null on cancel.
class ForwardDialog extends StatefulWidget {
  const ForwardDialog({super.key, required this.load});

  final Future<List<ForwardTarget>> Function() load;

  @override
  State<ForwardDialog> createState() => _ForwardDialogState();
}

class _ForwardDialogState extends State<ForwardDialog> {
  List<ForwardTarget>? _people;
  String? _error;
  String _to = '';
  final _text = TextEditingController();

  @override
  void initState() {
    super.initState();
    _fetch();
  }

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  Future<void> _fetch() async {
    setState(() => _error = null);
    try {
      final p = await widget.load();
      if (mounted) setState(() => _people = p);
    } catch (e) {
      if (mounted) setState(() => _error = errorText(e));
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final people = _people;
    final Widget body;
    if (_error != null) {
      body = Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text('Could not load who can take it: $_error'),
          const SizedBox(height: 8),
          OutlinedButton(onPressed: _fetch, child: const Text('Try again')),
        ],
      );
    } else if (people == null) {
      body = const Padding(
        padding: EdgeInsets.symmetric(vertical: 24),
        child: Center(child: CircularProgressIndicator()),
      );
    } else if (people.isEmpty) {
      body = Text(
        'Nobody else can take this alarm. It can go to operators and '
        'admins whose account is on and who can see its camera.',
        style: theme.textTheme.bodyMedium,
      );
    } else {
      body = Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            'They have it straight away, and their app tells them.',
            style: theme.textTheme.bodyMedium,
          ),
          const SizedBox(height: 8),
          RadioGroup<String>(
            groupValue: _to,
            onChanged: (v) => setState(() => _to = v ?? ''),
            child: Column(
              children: [
                for (final p in people)
                  RadioListTile<String>(
                    value: p.username,
                    dense: true,
                    contentPadding: EdgeInsets.zero,
                    title: Text(p.username),
                    subtitle: Text(p.role == 'admin' ? 'Admin' : 'Operator'),
                  ),
              ],
            ),
          ),
          const SizedBox(height: 8),
          _NoteField(
            controller: _text,
            hint: 'Such as: please check the gate camera',
          ),
        ],
      );
    }
    final done = _to.isEmpty
        ? null
        : () => Navigator.pop(context, (_to, _text.text.trim()));
    return _confirmKeys(done, _dialog(body, done));
  }

  Widget _dialog(Widget body, VoidCallback? done) {
    return AlertDialog(
      title: const Text('Forward this alarm'),
      content: SizedBox(width: 420, child: SingleChildScrollView(child: body)),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(onPressed: done, child: const Text('Forward')),
      ],
    );
  }
}
