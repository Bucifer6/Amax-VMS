import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart' show errorText, olderServer;
import '../api/logs.dart';
import '../api/models.dart';
import '../ui/csv_files.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';

/// A severity's icon: each has its own shape, so it reads without colour.
IconData logSeverityIcon(LogSeverity s) => switch (s) {
  LogSeverity.info => Icons.info_outline,
  LogSeverity.warning => Icons.warning_amber_rounded,
  LogSeverity.error => Icons.error,
};

/// A severity's colour, always shown with its icon and word.
Color logSeverityColor(BuildContext context, LogSeverity s) => switch (s) {
  LogSeverity.info => Theme.of(context).colorScheme.onSurfaceVariant,
  LogSeverity.warning => faultColor(context),
  LogSeverity.error => StateColors.read(context).alarm,
};

/// What a type is called.
String logTypeLabel(String type) {
  for (final (code, label) in logTypes) {
    if (code == type) return label;
  }
  return type.isEmpty ? 'Other' : type;
}

/// A source kind's icon.
IconData logSourceIcon(String kind) => switch (kind) {
  'server' => Icons.dns_outlined,
  'disk' => Icons.storage,
  'integration' => Icons.hub_outlined,
  'camera' => Icons.videocam_outlined,
  'access_system' => Icons.door_front_door_outlined,
  'user' => Icons.person_outline,
  _ => Icons.help_outline,
};

/// Settings, Logs: the site logs and, under them, the audit log, one at
/// a time. Both keep their place while the other is shown.
class LogsTab extends StatefulWidget {
  const LogsTab({
    super.key,
    required this.siteLogs,
    required this.auditLog,
    this.startWithAudit = false,
    this.part,
  });

  final Widget siteLogs, auditLog;

  /// Opens on the audit log rather than the site logs.
  final bool startWithAudit;

  /// Which part shows, 0 the site logs and 1 the audit log, so another
  /// tab can open the audit log (the Event history tile on the System
  /// tab does). It follows the part picked here; null leaves that out.
  final ValueNotifier<int>? part;

  @override
  State<LogsTab> createState() => _LogsTabState();
}

class _LogsTabState extends State<LogsTab> {
  late int _shown =
      widget.part?.value ??
      (widget.startWithAudit
          ? 1
          : PageStorage.maybeOf(context)?.readState(context) as int? ?? 0);

  @override
  void initState() {
    super.initState();
    widget.part?.addListener(_follow);
  }

  @override
  void didUpdateWidget(LogsTab old) {
    super.didUpdateWidget(old);
    if (old.part == widget.part) return;
    old.part?.removeListener(_follow);
    // A new one starts at what shows, so asking for the other part
    // still changes it.
    widget.part?.value = _shown;
    widget.part?.addListener(_follow);
  }

  @override
  void dispose() {
    widget.part?.removeListener(_follow);
    super.dispose();
  }

  void _follow() {
    final want = widget.part!.value;
    if (want != _shown && (want == 0 || want == 1)) {
      PageStorage.maybeOf(context)?.writeState(context, want);
      setState(() => _shown = want);
    }
  }

  void _show(int i) {
    PageStorage.maybeOf(context)?.writeState(context, i);
    setState(() => _shown = i);
    widget.part?.value = i;
  }

  @override
  Widget build(BuildContext context) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 12, 16, 0),
          child: Align(
            alignment: AlignmentDirectional.centerStart,
            child: SegmentedButton<int>(
              segments: const [
                ButtonSegment(
                  value: 0,
                  icon: Icon(Icons.list_alt),
                  label: Text('Site logs'),
                  tooltip: 'What happened to cameras, the server and doors',
                ),
                ButtonSegment(
                  value: 1,
                  icon: Icon(Icons.receipt_long_outlined),
                  label: Text('Audit log'),
                  tooltip: 'Who did what, and what they watched',
                ),
              ],
              selected: {_shown},
              showSelectedIcon: false,
              onSelectionChanged: (s) => _show(s.first),
            ),
          ),
        ),
        Expanded(
          child: IndexedStack(
            index: _shown,
            children: [widget.siteLogs, widget.auditLog],
          ),
        ),
      ],
    );
  }
}

/// What "When" shows.
enum LogWhen {
  any('Any time'),
  lastHour('Last hour'),
  today('Today'),
  week('Last 7 days'),
  custom('Custom');

  const LogWhen(this.label);
  final String label;
}

/// A source the logs can be narrowed to, as a branch or leaf of the
/// Sources tree.
class LogSourceNode {
  const LogSourceNode(
    this.label,
    this.icon, {
    this.pick,
    this.children = const [],
  });

  final String label;
  final IconData icon;

  /// What ticking it asks for: a whole kind for a top branch, one source
  /// for a leaf; null for a branch that only gathers (a camera group).
  final LogSourcePick? pick;
  final List<LogSourceNode> children;

  /// Every leaf under it, or itself.
  Iterable<LogSourceNode> get leaves sync* {
    if (children.isEmpty) {
      yield this;
      return;
    }
    for (final c in children) {
      yield* c.leaves;
    }
  }

  /// It with only the branches and leaves whose name holds [text]; null
  /// when none does.
  LogSourceNode? matching(String text) {
    final t = text.trim().toLowerCase();
    if (t.isEmpty || label.toLowerCase().contains(t)) return this;
    final kept = [for (final c in children) ?c.matching(t)];
    if (kept.isEmpty) return null;
    return LogSourceNode(label, icon, pick: pick, children: kept);
  }
}

/// The site logs, for admins: what happened to the server, cameras,
/// access control and users, newest first. Narrow it by type, severity,
/// source, time and text; load older entries; save what matches as CSV;
/// open a camera's recording at an entry's time. A server older than
/// 0.22 has none, and says so.
class SiteLogsView extends StatefulWidget {
  const SiteLogsView({
    super.key,
    required this.source,
    this.cameras = const [],
    this.accessSystems,
    this.integrations,
    this.users,
    this.openRecording,
    this.saveCsv = saveCsvFile,
    this.pageSize = 200,
    this.now = DateTime.now,
  });

  final SiteLogSource source;

  /// The server's cameras, for the Sources tree and to open recordings.
  final List<Camera> cameras;

  /// Access systems and integrations, by id and name, for the Sources
  /// tree; null leaves them out (each can still be picked as a whole).
  final Future<List<(int, String)>> Function()? accessSystems, integrations;

  /// User names, for the Sources tree.
  final Future<List<String>> Function()? users;

  /// Opens a camera's recording at a time; null hides "Open recording at
  /// this time".
  final void Function(BuildContext context, Camera camera, DateTime at)?
  openRecording;

  final CsvSaver saveCsv;
  final int pageSize;
  final DateTime Function() now;

  @override
  State<SiteLogsView> createState() => _SiteLogsViewState();
}

class _SiteLogsViewState extends State<SiteLogsView> {
  final _text = TextEditingController();
  final _sourceSearch = TextEditingController();
  Timer? _typing;

  final _types = {for (final (t, _) in logTypes) t};
  final _severities = {...LogSeverity.values};
  final _sources = <LogSourcePick>{};
  LogWhen _when = LogWhen.any;
  DateTime? _customFrom, _customTo;

  List<(int, String)> _access = const [], _integrations = const [];
  List<String> _users = const [];
  final _open = <String>{'Server', 'Cameras'};

  LogQuery _query = const LogQuery();
  List<LogEntry>? _entries;
  String? _next;
  String? _error, _moreError;
  bool _loadingMore = false, _downloading = false;

  /// The server keeps no site logs: it is older than 0.22.
  bool _older = false;
  int _run = 0;

  @override
  void initState() {
    super.initState();
    _reload();
    _loadSources();
  }

  @override
  void dispose() {
    _typing?.cancel();
    _text.dispose();
    _sourceSearch.dispose();
    super.dispose();
  }

  Future<void> _loadSources() async {
    Future<T?> read<T>(Future<T> Function()? f) async {
      if (f == null) return null;
      try {
        return await f();
      } catch (_) {
        return null; // the whole kind can still be picked
      }
    }

    final results = await Future.wait([
      read(widget.accessSystems),
      read(widget.integrations),
      read(widget.users),
    ]);
    if (!mounted) return;
    setState(() {
      _access = (results[0] as List<(int, String)>?) ?? const [];
      _integrations = (results[1] as List<(int, String)>?) ?? const [];
      _users = (results[2] as List<String>?) ?? const [];
    });
  }

  /// The times "When" picks, as of now.
  (DateTime?, DateTime?) get _range {
    final now = widget.now();
    return switch (_when) {
      LogWhen.any => (null, null),
      LogWhen.lastHour => (now.subtract(const Duration(hours: 1)), null),
      LogWhen.today => (DateUtils.dateOnly(now), null),
      LogWhen.week => (now.subtract(const Duration(days: 7)), null),
      LogWhen.custom => (_customFrom, _customTo),
    };
  }

  LogQuery get _asked {
    final (from, to) = _range;
    return LogQuery(
      types: _types.length == logTypes.length ? const {} : {..._types},
      severities: _severities.length == LogSeverity.values.length
          ? const {}
          : {..._severities},
      sources: {..._sources},
      text: _text.text,
      from: from,
      to: to,
    );
  }

  /// What is wrong with the filters, beyond what the server checks.
  String? get _problem {
    if (_types.isEmpty) return 'Pick at least one thing to show.';
    if (_severities.isEmpty) return 'Pick at least one severity.';
    return _asked.problem;
  }

  /// Whether any filter narrows what is shown.
  bool get _filtered =>
      _types.length != logTypes.length ||
      _severities.length != LogSeverity.values.length ||
      _sources.isNotEmpty ||
      _text.text.trim().isNotEmpty ||
      _when != LogWhen.any;

  void _typed() {
    _typing?.cancel();
    _typing = Timer(const Duration(milliseconds: 500), () {
      if (mounted && _asked != _query) _reload();
    });
  }

  /// Loads the newest page for the filters as they are now.
  Future<void> _reload() async {
    _typing?.cancel();
    final q = _asked;
    final run = ++_run;
    final problem = _problem;
    setState(() {
      _query = q;
      _entries = null;
      _next = null;
      _error = problem;
      _moreError = null;
      _loadingMore = false;
    });
    if (problem != null) return;
    try {
      final page = await widget.source.logsPage(q, limit: widget.pageSize);
      if (!mounted || run != _run) return;
      setState(() {
        _entries = page.entries;
        _next = page.nextBeforeId;
      });
    } catch (e) {
      if (!mounted || run != _run) return;
      setState(() {
        _older = olderServer(e);
        _error = errorText(e);
      });
    }
  }

  /// Loads the next, older page, for the same filters.
  Future<void> _loadOlder() async {
    final next = _next, shown = _entries;
    if (next == null || shown == null || _loadingMore) return;
    final run = _run;
    setState(() {
      _loadingMore = true;
      _moreError = null;
    });
    try {
      final page = await widget.source.logsPage(
        _query,
        beforeId: next,
        limit: widget.pageSize,
      );
      if (!mounted || run != _run) return;
      final seen = {for (final e in shown) e.id};
      setState(() {
        _entries = [
          ...shown,
          for (final e in page.entries)
            if (!seen.contains(e.id)) e,
        ];
        // A page that doesn't move on would never end.
        _next = page.nextBeforeId == next ? null : page.nextBeforeId;
        _loadingMore = false;
      });
    } catch (e) {
      if (!mounted || run != _run) return;
      setState(() {
        _moreError = errorText(e);
        _loadingMore = false;
      });
    }
  }

  void _clear() {
    _text.clear();
    _types.addAll([for (final (t, _) in logTypes) t]);
    _severities.addAll(LogSeverity.values);
    _sources.clear();
    _when = LogWhen.any;
    _reload();
  }

  void _say(String text) => ScaffoldMessenger.of(context)
    ..hideCurrentSnackBar()
    ..showSnackBar(SnackBar(content: Text(text)));

  Future<void> _download() async {
    final problem = _problem;
    if (problem != null) {
      _say(problem);
      return;
    }
    setState(() => _downloading = true);
    try {
      final file = await widget.source.logsCsv(_asked);
      final path = await widget.saveCsv(file);
      if (path != null && mounted) {
        _say(
          'Logs saved to $path.'
          '${file.truncated ? ' It holds only the newest 100,000 entries: narrow the filters for the rest.' : ''}',
        );
      }
    } catch (e) {
      if (mounted) _say('Could not download the logs: ${errorText(e)}');
    }
    if (mounted) setState(() => _downloading = false);
  }

  Future<void> _pickWhen(LogWhen w) async {
    if (w == LogWhen.custom) {
      final now = widget.now();
      final picked = await showDialog<(DateTime, DateTime)>(
        context: context,
        builder: (_) => CustomTimeDialog(
          from: _customFrom ?? now.subtract(const Duration(hours: 1)),
          to: _customTo ?? now,
        ),
      );
      if (picked == null || !mounted) return;
      final (from, to) = picked;
      _customFrom = from;
      _customTo = to;
    }
    _when = w;
    _reload();
  }

  // The Sources tree.

  List<LogSourceNode> get _tree {
    final groups = <String, List<Camera>>{};
    for (final c in widget.cameras) {
      (groups[c.group] ??= []).add(c);
    }
    LogSourceNode cam(Camera c) => LogSourceNode(
      c.name,
      Icons.videocam_outlined,
      pick: LogSourcePick('camera', id: c.id),
    );
    final keys = groups.keys.toList()..sort();
    return [
      LogSourceNode(
        'Server',
        Icons.dns_outlined,
        children: [
          const LogSourceNode(
            'This server',
            Icons.dns_outlined,
            pick: LogSourcePick('server'),
          ),
          const LogSourceNode(
            'Recording disks',
            Icons.storage,
            pick: LogSourcePick('disk'),
          ),
          LogSourceNode(
            'Integrations',
            Icons.hub_outlined,
            pick: const LogSourcePick('integration'),
            children: [
              for (final (id, name) in _integrations)
                LogSourceNode(
                  name,
                  Icons.hub_outlined,
                  pick: LogSourcePick('integration', id: id),
                ),
            ],
          ),
        ],
      ),
      LogSourceNode(
        'Cameras',
        Icons.videocam_outlined,
        pick: const LogSourcePick('camera'),
        children: [
          // Cameras with no group come first, then each group.
          for (final c in groups[''] ?? const <Camera>[]) cam(c),
          for (final g in keys)
            if (g.isNotEmpty)
              LogSourceNode(
                g,
                Icons.folder_outlined,
                children: [for (final c in groups[g]!) cam(c)],
              ),
        ],
      ),
      LogSourceNode(
        'Access control',
        Icons.door_front_door_outlined,
        pick: const LogSourcePick('access_system'),
        children: [
          for (final (id, name) in _access)
            LogSourceNode(
              name,
              Icons.door_front_door_outlined,
              pick: LogSourcePick('access_system', id: id),
            ),
        ],
      ),
      LogSourceNode(
        'Users',
        Icons.people_outline,
        pick: const LogSourcePick('user'),
        children: [
          for (final u in _users)
            LogSourceNode(
              u,
              Icons.person_outline,
              pick: LogSourcePick('user', name: u),
            ),
        ],
      ),
    ];
  }

  /// Whether [n] is ticked: true, false, or null for some of it.
  bool? _ticked(LogSourceNode n) {
    final p = n.pick;
    if (p != null) {
      if (_sources.contains(LogSourcePick(p.kind))) return true;
      if (!p.wholeKind) return _sources.contains(p);
    }
    final kids = n.children;
    if (kids.isEmpty) return false;
    final states = kids.map(_ticked).toSet();
    if (states.length == 1) return states.first;
    return null;
  }

  void _toggle(LogSourceNode n) {
    final on = _ticked(n) != true;
    _set(n, on);
    _reload();
  }

  void _set(LogSourceNode n, bool on) {
    final p = n.pick;
    if (p != null && p.wholeKind) {
      _sources.removeWhere((s) => s.kind == p.kind);
      if (on) _sources.add(p);
      return;
    }
    if (p != null) {
      final whole = LogSourcePick(p.kind);
      if (!on && _sources.remove(whole)) {
        // The rest of its kind stay picked.
        for (final leaf in _tree.expand((r) => r.leaves)) {
          final lp = leaf.pick;
          if (lp != null && lp.kind == p.kind && !lp.wholeKind) {
            _sources.add(lp);
          }
        }
      }
      on ? _sources.add(p) : _sources.remove(p);
      return;
    }
    for (final c in n.children) {
      _set(c, on);
    }
  }

  Widget _sourceTree(BuildContext context) {
    final search = _sourceSearch.text;
    final roots = [for (final r in _tree) ?r.matching(search)];
    final theme = Theme.of(context);
    final rows = <Widget>[];
    void add(LogSourceNode n, int depth) {
      final branch = n.children.isNotEmpty;
      final open = search.trim().isNotEmpty || _open.contains(n.label);
      rows.add(
        Padding(
          padding: EdgeInsetsDirectional.only(start: depth * 20.0),
          child: Row(
            children: [
              SizedBox(
                width: 40,
                child: branch
                    ? IconButton(
                        tooltip: open
                            ? 'Hide what is in ${n.label}'
                            : 'Show what is in ${n.label}',
                        onPressed: () => setState(
                          () =>
                              open ? _open.remove(n.label) : _open.add(n.label),
                        ),
                        icon: Icon(
                          open ? Icons.expand_more : Icons.chevron_right,
                        ),
                      )
                    : null,
              ),
              Expanded(
                child: CheckboxListTile(
                  dense: true,
                  tristate: true,
                  value: _ticked(n),
                  onChanged: (_) => _toggle(n),
                  controlAffinity: ListTileControlAffinity.leading,
                  contentPadding: EdgeInsets.zero,
                  secondary: Icon(
                    n.icon,
                    size: 18,
                    color: theme.colorScheme.onSurfaceVariant,
                  ),
                  title: Text(n.label),
                ),
              ),
            ],
          ),
        ),
      );
      if (branch && open) {
        for (final c in n.children) {
          add(c, depth + 1);
        }
      }
    }

    for (final r in roots) {
      add(r, 0);
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        TextField(
          controller: _sourceSearch,
          onChanged: (_) => setState(() {}),
          decoration: const InputDecoration(
            labelText: 'Find a source',
            hintText: 'A camera, system or user',
            prefixIcon: Icon(Icons.search),
            isDense: true,
          ),
        ),
        const SizedBox(height: 4),
        if (rows.isEmpty)
          const Padding(
            padding: EdgeInsets.all(8),
            child: Text('No source has that name.'),
          )
        else
          ...rows,
      ],
    );
  }

  Widget _heading(BuildContext context, String text) => Padding(
    padding: const EdgeInsets.only(top: 16, bottom: 4),
    child: Semantics(
      header: true,
      child: Text(text, style: Theme.of(context).textTheme.titleSmall),
    ),
  );

  String _rangeText(BuildContext context) {
    final from = _customFrom, to = _customTo;
    if (from == null || to == null) return '';
    return '${_stamp(context, from)} to ${_stamp(context, to)}';
  }

  Widget _filters(BuildContext context) {
    final theme = Theme.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        TextField(
          controller: _text,
          maxLength: LogQuery.maxText,
          onChanged: (_) => _typed(),
          onSubmitted: (_) => _reload(),
          decoration: const InputDecoration(
            labelText: 'Search',
            hintText: 'A camera, message or user',
            counterText: '',
            prefixIcon: Icon(Icons.search),
          ),
        ),
        _heading(context, 'Show'),
        for (final (type, label) in logTypes)
          CheckboxListTile(
            dense: true,
            contentPadding: EdgeInsets.zero,
            controlAffinity: ListTileControlAffinity.leading,
            value: _types.contains(type),
            title: Text(label),
            onChanged: (v) {
              v == true ? _types.add(type) : _types.remove(type);
              _reload();
            },
          ),
        _heading(context, 'Severity'),
        Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            for (final s in LogSeverity.values)
              FilterChip(
                avatar: Icon(
                  logSeverityIcon(s),
                  color: logSeverityColor(context, s),
                ),
                showCheckmark: false,
                label: Text(s.label),
                selected: _severities.contains(s),
                onSelected: (v) {
                  v ? _severities.add(s) : _severities.remove(s);
                  _reload();
                },
              ),
          ],
        ),
        _heading(context, 'When'),
        RadioGroup<LogWhen>(
          groupValue: _when,
          onChanged: (w) {
            if (w != null) _pickWhen(w);
          },
          child: Column(
            children: [
              for (final w in LogWhen.values)
                RadioListTile<LogWhen>(
                  dense: true,
                  contentPadding: EdgeInsets.zero,
                  value: w,
                  title: Text(w == LogWhen.custom ? 'Custom…' : w.label),
                  subtitle: w == LogWhen.custom && _when == LogWhen.custom
                      ? Text(_rangeText(context))
                      : null,
                ),
            ],
          ),
        ),
        if (_when == LogWhen.custom)
          Align(
            alignment: AlignmentDirectional.centerStart,
            child: TextButton.icon(
              onPressed: () => _pickWhen(LogWhen.custom),
              icon: const Icon(Icons.edit_calendar_outlined),
              label: const Text('Change the time'),
            ),
          ),
        _heading(context, 'Sources'),
        Text(
          _sources.isEmpty
              ? 'All sources'
              : _sources.length == 1
              ? '1 source picked'
              : '${_sources.length} sources picked',
          style: theme.textTheme.bodySmall?.copyWith(
            color: theme.colorScheme.onSurfaceVariant,
          ),
        ),
        _sourceTree(context),
        if (_sources.isNotEmpty)
          Align(
            alignment: AlignmentDirectional.centerStart,
            child: TextButton(
              onPressed: () {
                _sources.clear();
                _reload();
              },
              child: const Text('All sources'),
            ),
          ),
      ],
    );
  }

  Widget _actions(BuildContext context) {
    return Wrap(
      spacing: 8,
      runSpacing: 4,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: [
        if (_filtered)
          TextButton(onPressed: _clear, child: const Text('Clear filters')),
        IconButton(
          tooltip: 'Load newest',
          onPressed: _reload,
          icon: const Icon(Icons.refresh),
        ),
        FilledButton.tonalIcon(
          onPressed: _downloading || _older ? null : _download,
          icon: _downloading
              ? const SizedBox(
                  width: 18,
                  height: 18,
                  child: CircularProgressIndicator(strokeWidth: 2),
                )
              : const Icon(Icons.download),
          label: Text(_downloading ? 'Downloading…' : 'Download CSV'),
        ),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    return LayoutBuilder(
      builder: (context, box) {
        final wide = box.maxWidth >= 900;
        final results = Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 8, 16, 8),
              child: _actions(context),
            ),
            const Divider(height: 1),
            Expanded(child: _list(context, wide)),
          ],
        );
        if (wide) {
          return Row(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              SizedBox(
                width: 320,
                child: SingleChildScrollView(
                  padding: const EdgeInsets.all(16),
                  child: _filters(context),
                ),
              ),
              const VerticalDivider(width: 1),
              Expanded(child: results),
            ],
          );
        }
        // On a narrow screen the filters fold away above the results,
        // and never take more than half the height.
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            ConstrainedBox(
              constraints: BoxConstraints(maxHeight: box.maxHeight * 0.5),
              child: SingleChildScrollView(
                child: _NarrowFilters(child: _filters(context)),
              ),
            ),
            const Divider(height: 1),
            Expanded(child: results),
          ],
        );
      },
    );
  }

  Widget _list(BuildContext context, bool wide) {
    final entries = _entries;
    if (entries == null) {
      final error = _error;
      if (error == null) {
        return const Center(child: CircularProgressIndicator());
      }
      if (_older) {
        return const EmptyState(
          icon: Icons.update,
          title: 'This server keeps no site logs',
          message:
              'Update the server to version 0.22 or later to see camera, '
              'server and access control events here. Who did what is '
              'still in the Audit log.',
        );
      }
      final filters = _problem != null;
      return EmptyState(
        icon: filters ? Icons.filter_alt_off_outlined : Icons.cloud_off,
        title: filters ? 'Check the filters' : 'Cannot load the logs',
        message: error,
        action: filters
            ? OutlinedButton(
                onPressed: _clear,
                child: const Text('Clear filters'),
              )
            : OutlinedButton(
                onPressed: _reload,
                child: const Text('Try again'),
              ),
      );
    }
    if (entries.isEmpty) {
      final filtered = !_query.isEmpty;
      return EmptyState(
        icon: Icons.list_alt,
        title: filtered ? 'Nothing matches' : 'The logs are empty',
        message: filtered ? 'Try other filters, or a longer time.' : null,
        action: filtered
            ? OutlinedButton(
                onPressed: _clear,
                child: const Text('Clear filters'),
              )
            : null,
      );
    }
    final cams = {for (final c in widget.cameras) c.id: c};
    final open = widget.openRecording;
    VoidCallback? opener(LogEntry e) {
      final cam = cams[e.cameraId];
      if (open == null || cam == null) return null;
      return () => open(context, cam, e.at);
    }

    return ListView.builder(
      itemCount: entries.length + (wide ? 2 : 1),
      itemBuilder: (context, i) {
        if (wide) {
          if (i == 0) return const _HeaderRow();
          i--;
        }
        if (i < entries.length) {
          final e = entries[i];
          return wide
              ? _TableRow(entry: e, onOpen: opener(e))
              : _NarrowRow(entry: e, onOpen: opener(e));
        }
        return _footer(context, entries.length);
      },
    );
  }

  Widget _footer(BuildContext context, int shown) {
    final theme = Theme.of(context);
    final count = MaterialLocalizations.of(context).formatDecimal(shown);
    if (_moreError != null) {
      return ListTile(
        leading: Icon(Icons.error_outline, color: theme.colorScheme.error),
        title: Text('Could not load older entries: $_moreError'),
        trailing: OutlinedButton(
          onPressed: _loadOlder,
          child: const Text('Try again'),
        ),
      );
    }
    if (_next != null) {
      return Padding(
        padding: const EdgeInsets.all(16),
        child: Center(
          child: OutlinedButton.icon(
            onPressed: _loadingMore ? null : _loadOlder,
            icon: _loadingMore
                ? const SizedBox(
                    width: 18,
                    height: 18,
                    child: CircularProgressIndicator(
                      strokeWidth: 2,
                      semanticsLabel: 'Loading older entries',
                    ),
                  )
                : const Icon(Icons.expand_more),
            label: const Text('Load older'),
          ),
        ),
      );
    }
    return Padding(
      padding: const EdgeInsets.all(16),
      child: Text(
        shown == 1
            ? '1 entry, the end of the list'
            : '$count entries, the end of the list',
        textAlign: TextAlign.center,
        style: theme.textTheme.bodySmall?.copyWith(
          color: theme.colorScheme.onSurfaceVariant,
        ),
      ),
    );
  }
}

/// The filters folded under a "Filters" heading on narrow screens.
class _NarrowFilters extends StatefulWidget {
  const _NarrowFilters({required this.child});

  final Widget child;

  @override
  State<_NarrowFilters> createState() => _NarrowFiltersState();
}

class _NarrowFiltersState extends State<_NarrowFilters> {
  bool _open = false;

  @override
  Widget build(BuildContext context) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        // Screen readers hear whether the filters are open, on the same
        // node as the button.
        MergeSemantics(
          child: Semantics(
            button: true,
            expanded: _open,
            hint: _open ? 'Hides the filters' : 'Shows the filters',
            child: ListTile(
              leading: const Icon(Icons.filter_list),
              title: const Text('Filters'),
              trailing: Icon(_open ? Icons.expand_less : Icons.expand_more),
              onTap: () => setState(() => _open = !_open),
            ),
          ),
        ),
        if (_open)
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 0, 16, 16),
            child: widget.child,
          ),
      ],
    );
  }
}

/// A time with its date and seconds: "13 Dec 2026 09:58:07".
String _stamp(BuildContext context, DateTime t) {
  final loc = MaterialLocalizations.of(context);
  return '${loc.formatMediumDate(t)} '
      '${loc.formatTimeOfDay(TimeOfDay.fromDateTime(t), alwaysUse24HourFormat: true)}'
      ':${t.second.toString().padLeft(2, '0')}';
}

/// What an entry says: a user's entries say what they did and to what.
String logMessage(LogEntry e) {
  if (e.type != 'user') return e.message;
  return e.message.isEmpty ? e.code : '${e.code}, ${e.message}';
}

/// A severity as an icon and a word, in its colour.
class LogSeverityLabel extends StatelessWidget {
  const LogSeverityLabel(this.severity, {super.key});

  final LogSeverity severity;

  @override
  Widget build(BuildContext context) {
    final color = logSeverityColor(context, severity);
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Icon(logSeverityIcon(severity), size: 18, color: color),
        const SizedBox(width: 6),
        Flexible(
          child: Text(
            severity.label,
            style: TextStyle(
              color: color,
              fontWeight: severity == LogSeverity.info ? null : FontWeight.bold,
            ),
          ),
        ),
      ],
    );
  }
}

const _flex = (time: 3, severity: 2, type: 3, source: 3, message: 7);

class _HeaderRow extends StatelessWidget {
  const _HeaderRow();

  @override
  Widget build(BuildContext context) {
    final style = Theme.of(context).textTheme.labelLarge;
    Widget cell(String text, int flex) => Expanded(
      flex: flex,
      child: Semantics(header: true, child: Text(text, style: style)),
    );
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 8, 16, 8),
      child: Row(
        children: [
          cell('Time', _flex.time),
          cell('Severity', _flex.severity),
          cell('Type', _flex.type),
          cell('Source', _flex.source),
          cell('Message', _flex.message),
          const SizedBox(width: 48),
        ],
      ),
    );
  }
}

class _Source extends StatelessWidget {
  const _Source(this.entry);

  final LogEntry entry;

  @override
  Widget build(BuildContext context) {
    final e = entry;
    final name = e.sourceName.isNotEmpty
        ? e.sourceName
        : e.sourceKind == 'server'
        ? 'Server'
        : '${e.sourceKind} ${e.sourceId}';
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Icon(
          logSourceIcon(e.sourceKind),
          size: 16,
          color: Theme.of(context).colorScheme.onSurfaceVariant,
        ),
        const SizedBox(width: 6),
        Flexible(child: Text(name)),
      ],
    );
  }
}

class _OpenButton extends StatelessWidget {
  const _OpenButton(this.onOpen);

  final VoidCallback? onOpen;

  @override
  Widget build(BuildContext context) => SizedBox(
    width: 48,
    child: onOpen == null
        ? null
        : IconButton(
            tooltip: 'Open recording at this time',
            onPressed: onOpen,
            icon: const Icon(Icons.play_circle_outline),
          ),
  );
}

class _TableRow extends StatelessWidget {
  const _TableRow({required this.entry, this.onOpen});

  final LogEntry entry;
  final VoidCallback? onOpen;

  @override
  Widget build(BuildContext context) {
    final e = entry;
    final theme = Theme.of(context);
    return DecoratedBox(
      decoration: BoxDecoration(
        border: Border(top: BorderSide(color: theme.dividerColor)),
      ),
      child: Padding(
        padding: const EdgeInsets.fromLTRB(16, 6, 16, 6),
        child: Row(
          children: [
            Expanded(flex: _flex.time, child: Text(_stamp(context, e.at))),
            Expanded(
              flex: _flex.severity,
              child: Align(
                alignment: AlignmentDirectional.centerStart,
                child: LogSeverityLabel(e.severity),
              ),
            ),
            Expanded(flex: _flex.type, child: Text(logTypeLabel(e.type))),
            Expanded(
              flex: _flex.source,
              child: Align(
                alignment: AlignmentDirectional.centerStart,
                child: _Source(e),
              ),
            ),
            Expanded(flex: _flex.message, child: Text(logMessage(e))),
            _OpenButton(onOpen),
          ],
        ),
      ),
    );
  }
}

class _NarrowRow extends StatelessWidget {
  const _NarrowRow({required this.entry, this.onOpen});

  final LogEntry entry;
  final VoidCallback? onOpen;

  @override
  Widget build(BuildContext context) {
    final e = entry;
    final theme = Theme.of(context);
    final muted = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    return ListTile(
      title: Text(logMessage(e)),
      subtitle: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const SizedBox(height: 4),
          Wrap(
            spacing: 12,
            runSpacing: 4,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              LogSeverityLabel(e.severity),
              _Source(e),
              Text(logTypeLabel(e.type), style: muted),
            ],
          ),
          Text(_stamp(context, e.at), style: muted),
        ],
      ),
      trailing: onOpen == null ? null : _OpenButton(onOpen),
    );
  }
}

/// Picks a custom time: From, and To or a Duration from it. Pops the two
/// times.
class CustomTimeDialog extends StatefulWidget {
  const CustomTimeDialog({super.key, required this.from, required this.to});

  final DateTime from, to;

  @override
  State<CustomTimeDialog> createState() => _CustomTimeDialogState();
}

class _CustomTimeDialogState extends State<CustomTimeDialog> {
  late DateTime _from = widget.from, _to = widget.to;

  static const _durations = <(Duration, String)>[
    (Duration(minutes: 15), '15 minutes'),
    (Duration(hours: 1), '1 hour'),
    (Duration(hours: 6), '6 hours'),
    (Duration(hours: 12), '12 hours'),
    (Duration(days: 1), '1 day'),
    (Duration(days: 7), '7 days'),
    (Duration(days: 30), '30 days'),
  ];

  Future<DateTime?> _pick(DateTime t) async {
    final day = await showDatePicker(
      context: context,
      initialDate: t,
      firstDate: DateTime(t.year - 10),
      lastDate: DateTime(DateTime.now().year + 1),
    );
    if (day == null || !mounted) return null;
    final time = await showTimePicker(
      context: context,
      initialTime: TimeOfDay.fromDateTime(t),
    );
    if (time == null) return null;
    return DateTime(day.year, day.month, day.day, time.hour, time.minute);
  }

  @override
  Widget build(BuildContext context) {
    final length = _to.difference(_from);
    final preset = _durations.where((d) => d.$1 == length).firstOrNull;
    final wrong = !_from.isBefore(_to);
    Widget field(String label, DateTime t, ValueChanged<DateTime> set) =>
        Padding(
          padding: const EdgeInsets.only(bottom: 12),
          child: OutlinedButton.icon(
            onPressed: () async {
              final picked = await _pick(t);
              if (picked != null && mounted) setState(() => set(picked));
            },
            icon: const Icon(Icons.event),
            label: Align(
              alignment: AlignmentDirectional.centerStart,
              child: Text('$label: ${_stamp(context, t)}'),
            ),
          ),
        );
    return AlertDialog(
      title: const Text('Custom time'),
      content: SizedBox(
        width: 420,
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              // Moving the start keeps the duration.
              field('From', _from, (t) {
                _to = t.add(length.isNegative ? Duration.zero : length);
                _from = t;
              }),
              field('To', _to, (t) => _to = t),
              DropdownButtonFormField<Duration>(
                key: ValueKey('duration $length'),
                initialValue: preset?.$1,
                isExpanded: true,
                hint: Text(
                  wrong ? 'Pick a duration' : 'Other: ${formatLength(length)}',
                ),
                decoration: const InputDecoration(
                  labelText: 'Duration',
                  prefixIcon: Icon(Icons.timelapse),
                ),
                items: [
                  for (final (d, label) in _durations)
                    DropdownMenuItem(value: d, child: Text(label)),
                ],
                onChanged: (d) {
                  if (d != null) setState(() => _to = _from.add(d));
                },
              ),
              if (wrong) ...[
                const SizedBox(height: 12),
                Row(
                  children: [
                    Icon(
                      Icons.error_outline,
                      color: Theme.of(context).colorScheme.error,
                    ),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Text(
                        'The start must be before the end.',
                        style: TextStyle(
                          color: Theme.of(context).colorScheme.error,
                        ),
                      ),
                    ),
                  ],
                ),
              ],
            ],
          ),
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          onPressed: wrong ? null : () => Navigator.pop(context, (_from, _to)),
          child: const Text('Show'),
        ),
      ],
    );
  }
}
