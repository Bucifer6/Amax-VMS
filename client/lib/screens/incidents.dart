import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../state/board.dart';
import '../state/timeline.dart' show clock;
import '../ui/confirm_identity.dart';
import '../ui/incident_dialogs.dart';
import '../ui/priority.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';

/// The shell's way into the Incidents page: to show one incident, or to
/// open a new one, from anywhere in the app.
class IncidentCommands {
  _IncidentsPageState? _page;

  /// An incident asked for before the page was built.
  int? _pending;
  bool _create = false;

  /// Shows an incident: beside the list in a wide window, on its own
  /// page in a narrow one.
  void show(int id) {
    final page = _page;
    if (page != null && page.mounted) {
      page._open(id);
    } else {
      _pending = id;
    }
  }

  /// Asks for a new incident's title and opens it.
  void create() {
    final page = _page;
    if (page != null && page.mounted) {
      page._create();
    } else {
      _create = true;
    }
  }
}

/// Incidents: investigations that gather the alarms, video, exports and
/// notes about one event, with an owner, a status and, once closed, how
/// they ended. Open and closed ones are listed apart, the most recently
/// changed first.
class IncidentsPage extends StatefulWidget {
  const IncidentsPage({
    super.key,
    required this.board,
    required this.user,
    required this.source,
    required this.actions,
    required this.wide,
    this.commands,
    this.saveReport = saveIncidentReport,
  });

  final Board board;
  final User user;
  final IncidentSource source;
  final VmsActions actions;
  final bool wide;
  final IncidentCommands? commands;

  /// Where reports are saved; the platform's save dialog in the app.
  final ReportSaver saveReport;

  @override
  State<IncidentsPage> createState() => _IncidentsPageState();
}

class _IncidentsPageState extends State<IncidentsPage> {
  String _status = 'open';
  final _query = TextEditingController();

  /// The search the list shows, as it was sent.
  String _searched = '';
  List<Incident>? _list;
  String? _error;

  /// Whether the server is older than incidents.
  bool _missing = false;
  int? _selected;
  int _seen = 0;
  int _run = 0;

  @override
  void initState() {
    super.initState();
    _seen = widget.board.incidentsVersion;
    widget.board.addListener(_onBoard);
    final commands = widget.commands;
    if (commands != null) {
      commands._page = this;
      final pending = commands._pending;
      final create = commands._create;
      commands
        .._pending = null
        .._create = false;
      if (pending != null || create) {
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (!mounted) return;
          if (pending != null) _open(pending);
          if (create) _create();
        });
      }
    }
    _load();
  }

  @override
  void didUpdateWidget(IncidentsPage old) {
    super.didUpdateWidget(old);
    if (old.commands != widget.commands) {
      if (old.commands?._page == this) old.commands!._page = null;
      widget.commands?._page = this;
    }
  }

  @override
  void dispose() {
    widget.board.removeListener(_onBoard);
    if (widget.commands?._page == this) widget.commands!._page = null;
    _query.dispose();
    super.dispose();
  }

  void _onBoard() {
    final board = widget.board;
    if (board.incidentsVersion == _seen) return;
    _seen = board.incidentsVersion;
    final n = board.incident;
    if (n != null && n.deleted && n.incidentId == _selected) {
      setState(() => _selected = null);
    }
    _load();
  }

  Future<void> _load() async {
    final run = ++_run;
    final query = _query.text.trim();
    try {
      final list = await widget.source.incidents(status: _status, query: query);
      if (!mounted || run != _run) return;
      setState(() {
        _list = list;
        _searched = query;
        _error = null;
        _missing = false;
      });
    } catch (e) {
      if (!mounted || run != _run) return;
      setState(() {
        _list = null;
        _missing = incidentsMissing(e);
        _error = errorText(e);
      });
    }
  }

  void _setStatus(String status) {
    if (status == _status) return;
    setState(() {
      _status = status;
      _list = null;
      _error = null;
    });
    _load();
  }

  void _search() {
    setState(() {
      _list = null;
      _error = null;
    });
    _load();
  }

  /// Shows an incident: beside the list, or on its own page.
  void _open(int id) {
    if (widget.wide) {
      setState(() => _selected = id);
      return;
    }
    Navigator.of(context).push(
      MaterialPageRoute<void>(
        builder: (context) => Scaffold(
          appBar: AppBar(title: Text('Incident #$id')),
          body: IncidentPanel(
            key: ValueKey(id),
            incidentId: id,
            board: widget.board,
            user: widget.user,
            source: widget.source,
            actions: widget.actions,
            saveReport: widget.saveReport,
            onChanged: _load,
            onDeleted: () {
              Navigator.of(context).pop();
              _load();
            },
          ),
        ),
      ),
    );
  }

  Future<void> _create() async {
    if (!widget.user.canAcknowledge) return;
    final made = await newIncident(context, widget.source);
    if (made == null || !mounted) return;
    if (_status != 'open' || _query.text.isNotEmpty) {
      _query.clear();
      _status = 'open';
    }
    await _load();
    if (mounted) _open(made.id);
  }

  Widget _controls(BuildContext context) {
    final canEdit = widget.user.canAcknowledge;
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 4),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Wrap(
            alignment: WrapAlignment.spaceBetween,
            crossAxisAlignment: WrapCrossAlignment.center,
            spacing: 8,
            runSpacing: 8,
            children: [
              SegmentedButton<String>(
                showSelectedIcon: false,
                segments: const [
                  ButtonSegment(
                    value: 'open',
                    icon: Icon(Icons.folder_open),
                    label: Text('Open'),
                  ),
                  ButtonSegment(
                    value: 'closed',
                    icon: Icon(Icons.task_alt),
                    label: Text('Closed'),
                  ),
                ],
                selected: {_status},
                onSelectionChanged: (s) => _setStatus(s.first),
              ),
              if (canEdit)
                FilledButton.tonalIcon(
                  onPressed: _create,
                  icon: const Icon(Icons.create_new_folder_outlined),
                  label: const Text('New incident'),
                ),
            ],
          ),
          const SizedBox(height: 8),
          TextField(
            controller: _query,
            textInputAction: TextInputAction.search,
            decoration: InputDecoration(
              prefixIcon: const Icon(Icons.search),
              labelText: 'Find an incident',
              hintText: 'Words from its title, summary or outcome, or #12',
              suffixIcon: _query.text.isEmpty
                  ? null
                  : IconButton(
                      tooltip: 'Clear search',
                      icon: const Icon(Icons.clear),
                      onPressed: () {
                        _query.clear();
                        _search();
                      },
                    ),
            ),
            onChanged: (_) => setState(() {}),
            onSubmitted: (_) => _search(),
          ),
        ],
      ),
    );
  }

  Widget _body(BuildContext context) {
    final list = _list;
    final canEdit = widget.user.canAcknowledge;
    if (list == null) {
      if (_error == null) {
        return const Center(child: CircularProgressIndicator());
      }
      if (_missing) {
        return const EmptyState(
          icon: Icons.folder_off_outlined,
          title: 'This server has no incidents',
          message:
              'Incidents need ${AppBrand.name} server 0.19 or later. Update the '
              'server to use them.',
        );
      }
      return EmptyState(
        icon: Icons.cloud_off,
        title: 'Cannot load incidents',
        message: _error,
        action: OutlinedButton(
          onPressed: _search,
          child: const Text('Try again'),
        ),
      );
    }
    if (list.isEmpty) {
      if (_searched.isNotEmpty) {
        return EmptyState(
          icon: Icons.search_off,
          title: 'Nothing found',
          message:
              'No ${_status == 'open' ? 'open' : 'closed'} incident matches '
              '"$_searched". Try other words or the incident number.',
        );
      }
      if (_status == 'closed') {
        return const EmptyState(
          icon: Icons.task_alt,
          title: 'No closed incidents',
          message: 'Incidents show here once they are closed with an outcome.',
        );
      }
      return EmptyState(
        icon: Icons.folder_shared_outlined,
        title: 'No open incidents',
        message: canEdit
            ? 'Open an incident to gather the alarms, video, exports and '
                  'notes about one event. You can also add an alarm to an '
                  'incident from the Alarms page.'
            : 'Operators open incidents to gather the alarms, video and '
                  'notes about one event. They show here.',
        action: canEdit
            ? FilledButton.icon(
                onPressed: _create,
                icon: const Icon(Icons.create_new_folder_outlined),
                label: const Text('New incident'),
              )
            : null,
      );
    }
    return RefreshIndicator(
      onRefresh: _load,
      child: ListView.separated(
        itemCount: list.length,
        separatorBuilder: (_, _) => const Divider(height: 1),
        itemBuilder: (context, i) => _IncidentTile(
          incident: list[i],
          selected: widget.wide && list[i].id == _selected,
          onTap: () => _open(list[i].id),
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final pane = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _controls(context),
        Expanded(child: _body(context)),
      ],
    );
    if (!widget.wide) return pane;
    final id = _selected;
    // Tab goes through the list before the incident open beside it.
    return Row(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        SizedBox(width: 440, child: FocusTraversalGroup(child: pane)),
        const VerticalDivider(width: 1),
        Expanded(
          child: FocusTraversalGroup(
            child: id == null
                ? const EmptyState(
                    icon: Icons.folder_shared_outlined,
                    title: 'Pick an incident',
                    message:
                        'Its alarms, video, exports and notes show here, '
                        'oldest first.',
                  )
                : IncidentPanel(
                    key: ValueKey(id),
                    incidentId: id,
                    board: widget.board,
                    user: widget.user,
                    source: widget.source,
                    actions: widget.actions,
                    saveReport: widget.saveReport,
                    onChanged: _load,
                    onDeleted: () {
                      setState(() => _selected = null);
                      _load();
                    },
                  ),
          ),
        ),
      ],
    );
  }
}

class _IncidentTile extends StatelessWidget {
  const _IncidentTile({
    required this.incident,
    required this.selected,
    required this.onTap,
  });

  final Incident incident;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final i = incident;
    final (icon, status) = incidentStatus(i);
    return ListTile(
      selected: selected,
      onTap: onTap,
      leading: Icon(icon, semanticLabel: status),
      title: Text(
        incidentName(i),
        maxLines: 2,
        overflow: TextOverflow.ellipsis,
      ),
      subtitle: Padding(
        padding: const EdgeInsets.only(top: 4),
        child: Wrap(
          spacing: 8,
          runSpacing: 4,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            PriorityBadge(i.priority, dense: true),
            Text(
              [
                if (i.owner.isNotEmpty) i.owner,
                incidentItemCount(i.itemCount),
                'changed ${formatWhen(context, i.updated)}',
              ].join(' · '),
            ),
          ],
        ),
      ),
    );
  }
}

/// One incident: what it is about, who owns it, its timeline of alarms,
/// video, exports and notes, and the buttons that change it.
class IncidentPanel extends StatefulWidget {
  const IncidentPanel({
    super.key,
    required this.incidentId,
    required this.board,
    required this.user,
    required this.source,
    required this.actions,
    this.saveReport = saveIncidentReport,
    this.onChanged,
    this.onDeleted,
  });

  final int incidentId;
  final Board board;
  final User user;
  final IncidentSource source;
  final VmsActions actions;
  final ReportSaver saveReport;

  /// After a change made here, so the list reloads.
  final VoidCallback? onChanged;

  /// After an admin deleted it here.
  final VoidCallback? onDeleted;

  @override
  State<IncidentPanel> createState() => _IncidentPanelState();
}

class _IncidentPanelState extends State<IncidentPanel> {
  Incident? _incident;
  String? _error;

  /// Whether it is no longer there for this user.
  bool _gone = false;
  bool _busy = false;
  bool _reporting = false;
  int _seen = 0;
  int _run = 0;

  @override
  void initState() {
    super.initState();
    _seen = widget.board.incidentsVersion;
    widget.board.addListener(_onBoard);
    _load();
  }

  @override
  void dispose() {
    widget.board.removeListener(_onBoard);
    super.dispose();
  }

  void _onBoard() {
    final board = widget.board;
    if (board.incidentsVersion == _seen) return;
    _seen = board.incidentsVersion;
    final n = board.incident;
    // Null after live events came back: anything may have changed.
    if (n != null && n.incidentId != widget.incidentId) return;
    if (n != null && n.deleted) {
      setState(() => _gone = true);
      return;
    }
    _load();
  }

  Future<void> _load() async {
    final run = ++_run;
    try {
      final i = await widget.source.incident(widget.incidentId);
      if (!mounted || run != _run) return;
      setState(() {
        _incident = i;
        _error = null;
        _gone = false;
      });
    } catch (e) {
      if (!mounted || run != _run) return;
      setState(() {
        if (e is ApiException && e.statusCode == 404) {
          _gone = true;
        } else {
          _error = errorText(e);
        }
      });
    }
  }

  void _say(String text) => ScaffoldMessenger.of(context)
    ..hideCurrentSnackBar()
    ..showSnackBar(SnackBar(content: Text(text)));

  /// Shows a change the server answered with, and tells the list.
  void _changed(Incident i, [String said = '']) {
    if (!mounted) return;
    setState(() => _incident = i);
    if (said.isNotEmpty) _say(said);
    widget.onChanged?.call();
  }

  /// Runs a change, saying what went wrong if it fails.
  Future<void> _attempt(String failed, Future<void> Function() change) async {
    setState(() => _busy = true);
    try {
      await change();
    } catch (e) {
      if (mounted) _say('$failed: ${errorText(e)}');
    }
    if (mounted) setState(() => _busy = false);
  }

  Future<void> _edit(Incident i) async {
    final saved = await showDialog<Incident>(
      context: context,
      builder: (_) => IncidentDialog(
        incident: i,
        onSave: (d) async {
          final owner = d.owner.toLowerCase() == i.owner.toLowerCase()
              ? null
              : d.owner;
          if (d.title == i.title &&
              d.priority == i.priority &&
              d.summary == i.summary &&
              owner == null) {
            return i;
          }
          return widget.source.updateIncident(
            i.id,
            title: d.title == i.title ? null : d.title,
            priority: d.priority == i.priority ? null : d.priority,
            summary: d.summary == i.summary ? null : d.summary,
            owner: owner,
          );
        },
      ),
    );
    if (saved != null && !identical(saved, i)) _changed(saved, 'Saved.');
  }

  Future<void> _note(Incident i) async {
    final added = await addIncidentNote(context, widget.source, i);
    if (added == null || !mounted) return;
    await _load();
    widget.onChanged?.call();
  }

  Future<void> _close(Incident i) async {
    final closed = await closeIncident(context, widget.source, i);
    if (closed != null) _changed(closed, '${incidentName(closed)} closed.');
  }

  Future<void> _reopen(Incident i) =>
      _attempt('Could not open it again', () async {
        final open = await widget.source.updateIncident(i.id, status: 'open');
        _changed(open, '${incidentName(open)} is open again.');
      });

  Future<void> _report(Incident i) async {
    setState(() => _reporting = true);
    try {
      final report = await widget.source.incidentReport(i.id);
      final path = await widget.saveReport(report);
      if (path != null && mounted) {
        _say(
          'Report saved to $path. Open it in a web browser to read or print it.',
        );
      }
    } catch (e) {
      if (mounted) _say('Could not save the report: ${errorText(e)}');
    }
    if (mounted) setState(() => _reporting = false);
  }

  Future<void> _delete(Incident i) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Delete ${incidentName(i)}?'),
        content: const Text(
          'Its timeline and notes go for good, and so do the bookmarks it '
          'made to keep its video. Alarms, other bookmarks and exported '
          'files stay.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Keep incident'),
          ),
          FilledButton(
            style: FilledButton.styleFrom(
              backgroundColor: Theme.of(context).colorScheme.error,
              foregroundColor: Theme.of(context).colorScheme.onError,
            ),
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Delete incident'),
          ),
        ],
      ),
    );
    if (ok != true || !mounted) return;
    await _attempt('Could not delete it', () async {
      final done = await withIdentity(context, (password, code) async {
        await widget.source.deleteIncident(
          i.id,
          confirmPassword: password,
          confirmCode: code,
        );
        return true;
      }, action: 'Delete incident');
      if (done == null || !mounted) return;
      _say('${incidentName(i)} deleted.');
      widget.onDeleted?.call();
    });
  }

  Future<void> _remove(Incident i, IncidentItem item) async {
    final keeps =
        item.type == IncidentItemType.alarm ||
        item.type == IncidentItemType.clip;
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Remove this ${item.type.label.toLowerCase()}?'),
        content: Text(
          keeps
              ? 'It leaves the incident, with the bookmark the incident made '
                    'to keep its video, unless another incident holds it too.'
              : 'It leaves the incident.${item.type == IncidentItemType.note ? ' The note goes for good.' : ''}',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Keep it'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Remove'),
          ),
        ],
      ),
    );
    if (ok != true || !mounted) return;
    await _attempt('Could not remove it', () async {
      final done = await withIdentity(context, (password, code) async {
        await widget.source.removeIncidentItem(
          i.id,
          item.id,
          confirmPassword: password,
          confirmCode: code,
        );
        return true;
      }, action: 'Remove');
      if (done == null || !mounted) return;
      await _load();
      widget.onChanged?.call();
    });
  }

  /// Whoever added an item, or an admin, may take it out, as servers after
  /// 0.19.0 insist.
  bool _canRemove(Incident i, IncidentItem item) {
    final user = widget.user;
    if (!user.canAcknowledge || !i.isOpen) return false;
    return user.isAdmin || _isMe(item.addedBy);
  }

  bool _isMe(String name) =>
      name.toLowerCase() == widget.user.username.toLowerCase();

  /// Plays an item's video, or null when this app can't.
  VoidCallback? _player(IncidentItem item) {
    final v = item.video;
    final open = widget.actions.recordings;
    if (v == null || open == null) return null;
    final tile = widget.board.tile(v.cameraId);
    final stream = widget.board.media.fullStream(v.cameraId);
    if (tile == null || stream == null) return null;
    return () => open(
      context,
      tile.camera,
      stream,
      at: v.start.subtract(const Duration(seconds: 5)),
    );
  }

  @override
  Widget build(BuildContext context) {
    final i = _incident;
    if (_gone) {
      return const EmptyState(
        icon: Icons.folder_off_outlined,
        title: 'This incident is gone',
        message:
            'An admin deleted it, or it no longer holds anything about '
            'your cameras.',
      );
    }
    if (i == null) {
      if (_error == null) {
        return const Center(child: CircularProgressIndicator());
      }
      return EmptyState(
        icon: Icons.cloud_off,
        title: 'Cannot show this incident',
        message: _error,
        action: OutlinedButton(
          onPressed: () {
            setState(() => _error = null);
            _load();
          },
          child: const Text('Try again'),
        ),
      );
    }
    final theme = Theme.of(context);
    final user = widget.user;
    final canEdit = user.canAcknowledge;
    // Servers after 0.19.0 let only the owner or an admin open a closed
    // incident again.
    final canReopen = user.isAdmin || _isMe(i.owner);
    final (statusIcon, status) = incidentStatus(i);
    final colors = StateColors.read(context);
    final muted = theme.textTheme.bodyMedium?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        SelectableText(incidentName(i), style: theme.textTheme.headlineSmall),
        const SizedBox(height: 8),
        Wrap(
          spacing: 12,
          runSpacing: 8,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            PriorityBadge(i.priority),
            Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                Icon(
                  statusIcon,
                  size: 18,
                  color: i.isOpen ? colors.alarm : colors.normal,
                ),
                const SizedBox(width: 4),
                Text(status, style: theme.textTheme.labelLarge),
              ],
            ),
            Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                const Icon(Icons.person_outline, size: 18),
                const SizedBox(width: 4),
                Text(
                  i.owner.isEmpty ? 'No owner' : 'Owner: ${i.owner}',
                  style: theme.textTheme.labelLarge,
                ),
              ],
            ),
          ],
        ),
        const SizedBox(height: 8),
        Text(
          [
            'Opened${i.createdBy.isEmpty ? '' : ' by ${i.createdBy}'} '
                '${formatWhen(context, i.created)}',
            'changed ${formatWhen(context, i.updated)}',
            if (!i.isOpen && i.closed != null)
              'closed${i.closedBy.isEmpty ? '' : ' by ${i.closedBy}'} '
                  '${formatWhen(context, i.closed!)}',
          ].join(' · '),
          style: muted,
        ),
        const SizedBox(height: 12),
        Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            if (canEdit && i.isOpen) ...[
              OutlinedButton.icon(
                onPressed: _busy ? null : () => _edit(i),
                icon: const Icon(Icons.edit_outlined),
                label: const Text('Edit'),
              ),
              OutlinedButton.icon(
                onPressed: _busy ? null : () => _note(i),
                icon: const Icon(Icons.post_add),
                label: const Text('Add note'),
              ),
              FilledButton.tonalIcon(
                onPressed: _busy ? null : () => _close(i),
                icon: const Icon(Icons.task_alt),
                label: const Text('Close incident'),
              ),
            ],
            if (canEdit && !i.isOpen)
              FilledButton.tonalIcon(
                onPressed: _busy || !canReopen ? null : () => _reopen(i),
                icon: const Icon(Icons.restart_alt),
                label: const Text('Reopen'),
              ),
            if (canEdit)
              OutlinedButton.icon(
                onPressed: _reporting ? null : () => _report(i),
                icon: const Icon(Icons.summarize_outlined),
                label: Text(_reporting ? 'Preparing report...' : 'Open report'),
              ),
            if (user.isAdmin)
              TextButton.icon(
                onPressed: _busy ? null : () => _delete(i),
                style: TextButton.styleFrom(
                  foregroundColor: theme.colorScheme.error,
                ),
                icon: const Icon(Icons.delete_outline),
                label: const Text('Delete'),
              ),
          ],
        ),
        if (canEdit && !i.isOpen && !canReopen) ...[
          const SizedBox(height: 8),
          Row(
            children: [
              Icon(
                Icons.lock_outline,
                size: 18,
                color: theme.colorScheme.onSurfaceVariant,
              ),
              const SizedBox(width: 4),
              Expanded(
                child: Text(
                  i.owner.isEmpty
                      ? 'Only an admin can reopen it.'
                      : 'Only ${i.owner} or an admin can reopen it.',
                  style: muted,
                ),
              ),
            ],
          ),
        ],
        const SizedBox(height: 20),
        Text('Summary', style: theme.textTheme.titleSmall),
        const SizedBox(height: 4),
        i.summary.isEmpty
            ? Text('No summary yet.', style: muted)
            : SelectableText(i.summary),
        if (i.outcome.isNotEmpty) ...[
          const SizedBox(height: 16),
          Text(
            i.isOpen ? 'Outcome when it was last closed' : 'Outcome',
            style: theme.textTheme.titleSmall,
          ),
          const SizedBox(height: 4),
          SelectableText(i.outcome),
        ],
        const SizedBox(height: 20),
        Text(
          'Timeline (${incidentItemCount(i.items.length).toLowerCase()})',
          style: theme.textTheme.titleSmall,
        ),
        const SizedBox(height: 4),
        if (i.items.isEmpty)
          Padding(
            padding: const EdgeInsets.symmetric(vertical: 8),
            child: Text(
              'Nothing in it yet. Add alarms from the Alarms page, clips '
              'and bookmarks from playback, and results from Search'
              '${canEdit && i.isOpen ? ', or write a note' : ''}.',
              style: muted,
            ),
          ),
        for (final item in i.items)
          IncidentItemTile(
            item: item,
            board: widget.board,
            onPlay: _player(item),
            onRemove: _canRemove(i, item) && !_busy
                ? () => _remove(i, item)
                : null,
          ),
      ],
    );
  }
}

/// "13 Dec, 09:58 to 09:59:30 (1 min)", or the start alone.
String _span(BuildContext context, DateTime at, DateTime? end) {
  final start = formatWhen(context, at);
  if (end == null || !end.isAfter(at)) return start;
  return '$start to ${clock(end)} (${formatLength(end.difference(at))})';
}

/// One thing in an incident's timeline: an alarm with its handling and
/// notes, a bookmark, a clip, an export with its SHA-256, or a note.
class IncidentItemTile extends StatelessWidget {
  const IncidentItemTile({
    super.key,
    required this.item,
    required this.board,
    this.onPlay,
    this.onRemove,
  });

  final IncidentItem item;
  final Board board;
  final VoidCallback? onPlay, onRemove;

  String _camera(int id) {
    if (item.cameraName.isNotEmpty) return item.cameraName;
    return board.tile(id)?.name ?? 'camera $id';
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final colors = StateColors.read(context);
    final muted = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    final a = item.alarm;
    final b = item.bookmark;
    final e = item.export;
    final camera = item.cameraId == 0 ? '' : _camera(item.cameraId);
    final (IconData icon, Color? color, String title) = switch (item.type) {
      IncidentItemType.alarm => (
        alarmKindIcon(a?.kind ?? ''),
        colors.alarm,
        [
          a == null ? 'Alarm' : alarmKindLabel(a.kind),
          if (a != null && alarmSourceLabel(a.source).isNotEmpty)
            ' (${alarmSourceLabel(a.source)})',
          if (camera.isNotEmpty) ' on $camera',
        ].join(),
      ),
      IncidentItemType.bookmark => (
        Icons.bookmark,
        theme.colorScheme.tertiary,
        b == null || b.note.isEmpty
            ? 'Bookmark${camera.isEmpty ? '' : ' on $camera'}'
            : 'Bookmark: ${b.note}',
      ),
      IncidentItemType.clip => (
        Icons.movie_outlined,
        theme.colorScheme.primary,
        'Clip${camera.isEmpty ? '' : ' of $camera'}',
      ),
      IncidentItemType.export => (
        Icons.verified_user_outlined,
        theme.colorScheme.primary,
        'Exported clip${camera.isEmpty ? '' : ' of $camera'}',
      ),
      IncidentItemType.note => (
        Icons.sticky_note_2_outlined,
        null,
        item.addedBy.isEmpty ? 'Note' : 'Note by ${item.addedBy}',
      ),
    };
    final settings = board.alarmSettings;
    final sha = e?.sha256 ?? '';
    final lines = <Widget>[
      if (item.type != IncidentItemType.note)
        Text(_span(context, item.at, item.end)),
      if (item.type == IncidentItemType.bookmark && b != null)
        Text(
          [
            if (camera.isNotEmpty && b.note.isNotEmpty) camera,
            if (b.by.isNotEmpty) 'bookmarked by ${b.by}',
          ].join(' · '),
        ),
      if (a != null)
        Wrap(
          spacing: 8,
          runSpacing: 4,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            PriorityBadge(a.priority, dense: true),
            Text(
              [
                a.state.label,
                if (a.disposition.isNotEmpty)
                  settings?.labelOf(a.disposition) ?? a.disposition,
                if (a.resolvedBy.isNotEmpty) 'by ${a.resolvedBy}',
              ].join(' · '),
            ),
          ],
        ),
      if (a != null)
        for (final n in a.notes)
          if (n.text.isNotEmpty)
            Text('${n.by.isEmpty ? 'Server' : n.by}: ${n.text}'),
      if (item.type == IncidentItemType.note)
        SelectableText(item.text, style: theme.textTheme.bodyMedium)
      else if (item.text.isNotEmpty)
        Text(
          '"${item.text}"',
          style: const TextStyle(fontStyle: FontStyle.italic),
        ),
      if (item.type == IncidentItemType.export) ...[
        if (e != null && (e.bytes > 0 || e.by.isNotEmpty))
          Text(
            [
              if (e.bytes > 0) formatBytes(e.bytes),
              if (e.by.isNotEmpty) 'exported by ${e.by}',
            ].join(' · '),
          ),
        if (sha.isNotEmpty)
          SelectableText(
            'SHA-256 $sha',
            style: theme.textTheme.bodySmall?.copyWith(fontFamily: 'monospace'),
          ),
      ],
      Text(
        'Added${item.addedBy.isEmpty ? '' : ' by ${item.addedBy}'} '
        '${formatWhen(context, item.added)}',
        style: muted,
      ),
    ];
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 6),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Padding(
            padding: const EdgeInsets.only(top: 2, right: 12),
            child: Icon(icon, color: color, semanticLabel: item.type.label),
          ),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(title, style: theme.textTheme.titleSmall),
                const SizedBox(height: 2),
                for (final l in lines)
                  Padding(padding: const EdgeInsets.only(top: 2), child: l),
              ],
            ),
          ),
          if (onPlay != null)
            TextButton.icon(
              onPressed: onPlay,
              icon: const Icon(Icons.play_arrow),
              label: const Text('Play'),
            ),
          if (onRemove != null)
            IconButton(
              tooltip: 'Remove from incident',
              icon: const Icon(Icons.remove_circle_outline),
              onPressed: onRemove,
            ),
        ],
      ),
    );
  }
}
