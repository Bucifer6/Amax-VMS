import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../api/audit.dart';
import '../api/client.dart'
    show AuditSource, PasswordRequired, errorText, olderServer;
import '../api/models.dart';
import '../state/board.dart';
import '../ui/csv_files.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';

/// The icon of an action's family: the part of its name before the first
/// dot ("user" for "user.add").
IconData auditIcon(String action) => switch (auditFamily(action)) {
  'login' => Icons.login,
  'logout' => Icons.logout,
  'sessions' => Icons.devices,
  'password' => Icons.password,
  'user' => Icons.person_outline,
  'camera' => Icons.videocam_outlined,
  'video' => Icons.visibility_outlined,
  'export' => Icons.file_download_outlined,
  'alarm' => Icons.notifications_outlined,
  'incident' => Icons.folder_shared_outlined,
  'report' => Icons.insights_outlined,
  'ptz' => Icons.control_camera,
  'bookmark' => Icons.bookmark_outline,
  'door' => Icons.door_front_door_outlined,
  'access' => Icons.badge_outlined,
  'integration' || 'point' => Icons.hub_outlined,
  'map' => Icons.map_outlined,
  'rule' => Icons.rule,
  'button' => Icons.smart_button,
  'webhook' => Icons.webhook,
  'settings' => Icons.settings_outlined,
  'audit' => Icons.receipt_long_outlined,
  'clocks' => Icons.schedule,
  'mail' || 'email_groups' => Icons.mail_outline,
  'recording' || 'recording_templates' => Icons.event_repeat,
  'relay' => Icons.toggle_on_outlined,
  'remote' => Icons.cloud_outlined,
  'ai' => Icons.auto_awesome_outlined,
  'setup' => Icons.rocket_launch_outlined,
  _ => Icons.history,
};

/// The audit log, for admins: who did what, when and from where,
/// including who watched which camera. Filter it by who, the kind of
/// action, any text and the days; scroll down for older entries; save
/// what matches as a CSV file. Admins also choose how long entries are
/// kept. Servers older than 0.19 send only their newest entries, which
/// are filtered here.
class AuditLogTab extends StatefulWidget {
  const AuditLogTab({
    super.key,
    required this.source,
    this.board,
    this.saveCsv = saveCsvFile,
    this.pageSize = 200,
  });

  final AuditSource source;

  /// Live events, to show another admin's change to how long entries are
  /// kept; null leaves that out.
  final Board? board;

  /// Where CSV files are saved; the platform's save dialog in the app.
  final CsvSaver saveCsv;

  /// How many entries each request asks for.
  final int pageSize;

  @override
  State<AuditLogTab> createState() => _AuditLogTabState();
}

class _AuditLogTabState extends State<AuditLogTab> {
  final _actor = TextEditingController();
  final _actorFocus = FocusNode();
  final _text = TextEditingController();
  String _action = '';
  DateTimeRange? _days;
  Timer? _typing;

  /// The filters of the entries shown.
  AuditQuery _query = const AuditQuery();
  List<AuditEntry>? _entries;
  int? _next;
  String? _error, _moreError;
  bool _loadingMore = false;
  int _run = 0;

  /// The server is older than 0.19: it ignores the filters and sends its
  /// newest entries only.
  bool _older = false;
  AuditSettings? _settings;
  List<String> _names = const ['system', 'server', 'server computer'];
  bool _downloading = false;
  int _seenSettings = 0;

  @override
  void initState() {
    super.initState();
    _seenSettings = widget.board?.auditSettingsVersion ?? 0;
    widget.board?.addListener(_boardChanged);
    _reload();
    _loadSettings(probe: true);
    _loadNames();
  }

  @override
  void didUpdateWidget(AuditLogTab old) {
    super.didUpdateWidget(old);
    if (old.board != widget.board) {
      old.board?.removeListener(_boardChanged);
      widget.board?.addListener(_boardChanged);
    }
  }

  @override
  void dispose() {
    widget.board?.removeListener(_boardChanged);
    _typing?.cancel();
    _actor.dispose();
    _actorFocus.dispose();
    _text.dispose();
    super.dispose();
  }

  void _boardChanged() {
    final v = widget.board!.auditSettingsVersion;
    if (v == _seenSettings) return;
    _seenSettings = v;
    _loadSettings();
  }

  Future<void> _loadSettings({bool probe = false}) async {
    try {
      final s = await widget.source.auditSettings();
      if (mounted) setState(() => _settings = s);
    } catch (e) {
      // Servers older than 0.19 have no audit settings, and filter
      // nothing: from now on the app picks out the matching entries.
      if (probe && olderServer(e) && mounted) {
        setState(() => _older = true);
        _reload();
      }
    }
  }

  Future<void> _loadNames() async {
    try {
      final users = await widget.source.users();
      if (!mounted) return;
      setState(
        () => _names = {
          for (final u in users) u.username,
          'system',
          'server',
          'server computer',
        }.toList(),
      );
    } catch (_) {
      // Names can still be typed.
    }
  }

  AuditQuery get _asked {
    final d = _days;
    return AuditQuery(
      actor: _actor.text,
      action: _action,
      text: _text.text,
      after: d == null ? null : DateUtils.dateOnly(d.start),
      before: d == null
          ? null
          : DateTime(d.end.year, d.end.month, d.end.day + 1),
    );
  }

  /// Waits for typing to pause before asking the server.
  void _typed() {
    _typing?.cancel();
    _typing = Timer(const Duration(milliseconds: 500), () {
      if (mounted && _asked != _query) _reload();
    });
  }

  /// Loads the first page for the filters as they are now.
  Future<void> _reload() async {
    _typing?.cancel();
    final q = _asked;
    final run = ++_run;
    final problem = q.problem;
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
      final page = await widget.source.auditPage(
        q,
        limit: _older ? 1000 : widget.pageSize,
      );
      if (!mounted || run != _run) return;
      setState(() {
        _entries = _older
            ? page.entries.where(q.matches).toList()
            : page.entries;
        _next = _older ? null : page.nextBeforeId;
      });
    } catch (e) {
      if (!mounted || run != _run) return;
      setState(() => _error = errorText(e));
    }
  }

  /// Loads the next, older page, for the same filters.
  Future<void> _loadMore() async {
    final next = _next, shown = _entries;
    if (next == null || shown == null || _loadingMore || _moreError != null) {
      return;
    }
    final run = _run;
    setState(() => _loadingMore = true);
    try {
      final page = await widget.source.auditPage(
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
            if (e.id == 0 || !seen.contains(e.id)) e,
        ];
        // Each page starts further back; one that doesn't would never end.
        final n = page.nextBeforeId;
        _next = n != null && n < next ? n : null;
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

  void _retryMore() {
    setState(() => _moreError = null);
    _loadMore();
  }

  Future<void> _pickDays() async {
    final today = DateUtils.dateOnly(DateTime.now());
    final picked = await showDateRangePicker(
      context: context,
      firstDate: DateTime(today.year - 10),
      lastDate: today,
      initialDateRange: _days ?? DateTimeRange(start: today, end: today),
      helpText: 'Days to show',
      saveText: 'Show',
    );
    if (picked == null || !mounted) return;
    _days = picked;
    _reload();
  }

  void _clear() {
    _actor.clear();
    _text.clear();
    _action = '';
    _days = null;
    _reload();
  }

  void _say(String text) => ScaffoldMessenger.of(context)
    ..hideCurrentSnackBar()
    ..showSnackBar(SnackBar(content: Text(text)));

  Future<void> _download() async {
    final q = _asked;
    final problem = q.problem;
    if (problem != null) {
      _say(problem);
      return;
    }
    setState(() => _downloading = true);
    try {
      final file = await widget.source.auditCsv(q);
      final path = await widget.saveCsv(file);
      if (path != null && mounted) {
        _say(
          'Audit log saved to $path.'
          '${file.truncated ? ' It holds only the newest 100,000 entries: narrow the filters for the rest.' : ''}',
        );
      }
    } catch (e) {
      if (mounted) _say('Could not download the audit log: ${errorText(e)}');
    }
    if (mounted) setState(() => _downloading = false);
  }

  Future<void> _changeRetention() async {
    final s = _settings;
    if (s == null) return;
    final saved = await showDialog<AuditSettings>(
      context: context,
      builder: (_) => RetentionDialog(source: widget.source, settings: s),
    );
    if (saved == null || !mounted) return;
    setState(() => _settings = saved);
    _say(
      saved.forever
          ? 'The audit log is now kept forever.'
          : 'The audit log is now kept for ${saved.retentionDays} days.',
    );
  }

  String _daysLabel(MaterialLocalizations loc) {
    final d = _days;
    if (d == null) return 'Any day';
    final start = loc.formatShortMonthDay(d.start);
    if (DateUtils.isSameDay(d.start, d.end)) return start;
    return '$start – ${loc.formatShortMonthDay(d.end)}';
  }

  Widget _filters(BuildContext context) {
    final loc = MaterialLocalizations.of(context);
    final filtered = !_asked.isEmpty;
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 8),
      child: Wrap(
        spacing: 12,
        runSpacing: 12,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: [
          SizedBox(
            width: 220,
            child: Autocomplete<String>(
              textEditingController: _actor,
              focusNode: _actorFocus,
              optionsBuilder: (v) {
                final t = v.text.trim().toLowerCase();
                return _names.where(
                  (n) => t.isEmpty || n.toLowerCase().contains(t),
                );
              },
              onSelected: (_) => _reload(),
              fieldViewBuilder: (context, controller, focus, submit) =>
                  TextField(
                    controller: controller,
                    focusNode: focus,
                    maxLength: AuditQuery.maxText,
                    onChanged: (_) => _typed(),
                    onSubmitted: (_) {
                      submit();
                      _reload();
                    },
                    decoration: const InputDecoration(
                      labelText: 'Who',
                      hintText: 'A user name',
                      helperText: 'The whole name, any case',
                      counterText: '',
                      prefixIcon: Icon(Icons.person_search_outlined),
                    ),
                  ),
            ),
          ),
          SizedBox(
            width: 220,
            child: DropdownButtonFormField<String>(
              key: ValueKey('action $_action'),
              initialValue: _action,
              isExpanded: true,
              decoration: InputDecoration(
                labelText: 'Action',
                helperText: ' ',
                prefixIcon: Icon(
                  _action.isEmpty
                      ? Icons.category_outlined
                      : auditIcon(_action),
                ),
              ),
              items: [
                const DropdownMenuItem(value: '', child: Text('Any action')),
                for (final (prefix, label) in auditActionKinds)
                  DropdownMenuItem(
                    value: prefix,
                    child: Text(label, overflow: TextOverflow.ellipsis),
                  ),
              ],
              onChanged: (v) {
                _action = v ?? '';
                _reload();
              },
            ),
          ),
          SizedBox(
            width: 260,
            child: TextField(
              controller: _text,
              maxLength: AuditQuery.maxText,
              onChanged: (_) => _typed(),
              onSubmitted: (_) => _reload(),
              decoration: const InputDecoration(
                labelText: 'Text',
                hintText: 'A camera, detail or address',
                helperText: 'In the action, details or address',
                counterText: '',
                prefixIcon: Icon(Icons.search),
              ),
            ),
          ),
          Padding(
            padding: const EdgeInsets.only(bottom: 20),
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                OutlinedButton.icon(
                  onPressed: _pickDays,
                  icon: const Icon(Icons.date_range, size: 18),
                  label: Text(_daysLabel(loc)),
                ),
                if (_days != null)
                  IconButton(
                    tooltip: 'Any day',
                    onPressed: () {
                      _days = null;
                      _reload();
                    },
                    icon: const Icon(Icons.close),
                  ),
              ],
            ),
          ),
          Padding(
            padding: const EdgeInsets.only(bottom: 20),
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                if (filtered)
                  TextButton(
                    onPressed: _clear,
                    child: const Text('Clear filters'),
                  ),
                IconButton(
                  tooltip: 'Load newest',
                  onPressed: _reload,
                  icon: const Icon(Icons.refresh),
                ),
                const SizedBox(width: 4),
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
            ),
          ),
        ],
      ),
    );
  }

  Widget _notes(BuildContext context) {
    final theme = Theme.of(context);
    final muted = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    Widget line(IconData icon, String text, [Widget? action]) => Padding(
      padding: const EdgeInsets.fromLTRB(16, 0, 16, 4),
      child: Row(
        children: [
          Icon(icon, size: 16, color: theme.colorScheme.onSurfaceVariant),
          const SizedBox(width: 6),
          Expanded(child: Text(text, style: muted)),
          ?action,
        ],
      ),
    );
    final s = _settings;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (_older)
          line(
            Icons.update,
            'This server is older than version 0.19: only its newest 1,000 '
            'entries are searched, video watched isn\'t recorded and the log '
            'can\'t be downloaded.',
          ),
        if (s != null)
          line(
            Icons.auto_delete_outlined,
            s.forever
                ? 'Entries are kept forever.'
                : 'Entries are kept for ${s.retentionDays} days, then deleted.',
            TextButton(
              onPressed: _changeRetention,
              child: const Text('Change'),
            ),
          ),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _filters(context),
        _notes(context),
        const Divider(height: 1),
        Expanded(child: _list(context)),
      ],
    );
  }

  Widget _list(BuildContext context) {
    final entries = _entries;
    if (entries == null) {
      final error = _error;
      if (error == null) {
        return const Center(child: CircularProgressIndicator());
      }
      final filters = _query.problem != null;
      return EmptyState(
        icon: filters ? Icons.filter_alt_off_outlined : Icons.cloud_off,
        title: filters ? 'Check the filters' : 'Cannot load the audit log',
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
      return EmptyState(
        icon: Icons.receipt_long_outlined,
        title: _query.isEmpty ? 'The audit log is empty' : 'Nothing matches',
        message: _query.isEmpty ? null : 'Try other filters, or more days.',
        action: _query.isEmpty
            ? null
            : OutlinedButton(
                onPressed: _clear,
                child: const Text('Clear filters'),
              ),
      );
    }
    return ListView.builder(
      itemCount: entries.length + 1,
      itemBuilder: (context, i) {
        if (i < entries.length) return _AuditRow(entry: entries[i]);
        return _footer(context, entries.length);
      },
    );
  }

  /// The end of the list: loads the next page once it comes into view.
  Widget _footer(BuildContext context, int shown) {
    final theme = Theme.of(context);
    final count = MaterialLocalizations.of(context).formatDecimal(shown);
    if (_moreError != null) {
      return ListTile(
        leading: Icon(Icons.error_outline, color: theme.colorScheme.error),
        title: Text('Could not load older entries: $_moreError'),
        trailing: OutlinedButton(
          onPressed: _retryMore,
          child: const Text('Try again'),
        ),
      );
    }
    if (_next != null) {
      if (!_loadingMore) {
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (mounted) _loadMore();
        });
      }
      return const Padding(
        padding: EdgeInsets.all(16),
        child: Center(
          child: SizedBox(
            width: 24,
            height: 24,
            child: CircularProgressIndicator(
              strokeWidth: 2,
              semanticsLabel: 'Loading older entries',
            ),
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

class _AuditRow extends StatelessWidget {
  const _AuditRow({required this.entry});

  final AuditEntry entry;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final e = entry;
    final failed = auditFailed(e.action);
    final loc = MaterialLocalizations.of(context);
    final when =
        '${loc.formatMediumDate(e.at)} '
        '${loc.formatTimeOfDay(TimeOfDay.fromDateTime(e.at), alwaysUse24HourFormat: true)}'
        ':${e.at.second.toString().padLeft(2, '0')}';
    final who = e.actor.isEmpty ? 'system' : e.actor;
    return ListTile(
      leading: Icon(
        failed ? Icons.gpp_maybe_outlined : auditIcon(e.action),
        color: failed
            ? faultColor(context)
            : theme.colorScheme.onSurfaceVariant,
      ),
      title: Text(
        '$who: ${e.action}${e.target.isEmpty ? '' : ', ${e.target}'}',
      ),
      subtitle: Text('$when${e.ip.isEmpty ? '' : ' from ${e.ip}'}'),
    );
  }
}

/// Changes how long the audit log is kept. Keeping it for less time can
/// need the admin's password again, and their code with two-factor
/// sign-in, so a stolen session can't quietly shorten the trail.
class RetentionDialog extends StatefulWidget {
  const RetentionDialog({
    super.key,
    required this.source,
    required this.settings,
  });

  final AuditSource source;
  final AuditSettings settings;

  @override
  State<RetentionDialog> createState() => _RetentionDialogState();
}

class _RetentionDialogState extends State<RetentionDialog> {
  late bool _forever = widget.settings.forever;
  late final _days = TextEditingController(
    text:
        '${widget.settings.forever ? widget.settings.defaultRetentionDays : widget.settings.retentionDays}',
  );
  final _password = TextEditingController();
  final _code = TextEditingController();
  String? _daysError, _error;

  /// The server asked for the password, and the code with [_twoFactor].
  bool _needPassword = false, _twoFactor = false;
  bool _busy = false;

  @override
  void dispose() {
    _days.dispose();
    _password.dispose();
    _code.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    final s = widget.settings;
    final days = _forever ? 0 : int.tryParse(_days.text.trim());
    final problem = days == null
        ? 'Enter a number of days.'
        : _forever
        ? null
        : s.problem(days);
    setState(() => _daysError = problem);
    if (problem != null || days == null) return;
    if (_needPassword && _password.text.isEmpty) {
      setState(() => _error = 'Enter your password.');
      return;
    }
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final saved = await widget.source.setAuditSettings(
        days,
        password: _password.text,
        code: _code.text,
      );
      if (mounted) Navigator.pop(context, saved);
    } on PasswordRequired catch (e) {
      if (!mounted) return;
      setState(() {
        _needPassword = true;
        _twoFactor = e.twoFactor;
        _error = _sentence(e.message);
        _busy = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = _sentence(errorText(e));
        _busy = false;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = widget.settings;
    return AlertDialog(
      title: const Text('Keep the audit log'),
      content: SizedBox(
        width: 420,
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              const Text(
                'Older entries are deleted once a day. Evidence and '
                'compliance rules often ask for a year or more.',
              ),
              RadioGroup<bool>(
                groupValue: _forever,
                onChanged: (v) => setState(() => _forever = v ?? _forever),
                child: const Column(
                  children: [
                    RadioListTile<bool>(
                      value: false,
                      contentPadding: EdgeInsets.zero,
                      title: Text('For a number of days'),
                    ),
                    RadioListTile<bool>(
                      value: true,
                      contentPadding: EdgeInsets.zero,
                      title: Text('Forever'),
                    ),
                  ],
                ),
              ),
              if (!_forever)
                TextField(
                  controller: _days,
                  keyboardType: TextInputType.number,
                  decoration: InputDecoration(
                    labelText: 'Days',
                    helperText:
                        '${s.minRetentionDays} to ${s.maxRetentionDays} days. '
                        'The default is ${s.defaultRetentionDays}.',
                    errorText: _daysError,
                  ),
                ),
              if (_needPassword) ...[
                const SizedBox(height: 12),
                TextField(
                  controller: _password,
                  obscureText: true,
                  autofocus: true,
                  autofillHints: const [AutofillHints.password],
                  decoration: const InputDecoration(labelText: 'Your password'),
                ),
                if (_twoFactor)
                  TextField(
                    controller: _code,
                    keyboardType: TextInputType.number,
                    autofillHints: const [AutofillHints.oneTimeCode],
                    decoration: const InputDecoration(
                      labelText: 'Code from your authenticator app',
                    ),
                  ),
              ],
              if (_error != null) ...[
                const SizedBox(height: 12),
                Text(
                  _error!,
                  style: TextStyle(color: Theme.of(context).colorScheme.error),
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
          onPressed: _busy ? null : _save,
          child: const Text('Save'),
        ),
      ],
    );
  }
}

/// A server message as a sentence: a capital first, a full stop last.
String _sentence(String s) {
  final t = s.trim();
  if (t.isEmpty) return t;
  final c = t[0].toUpperCase() + t.substring(1);
  return RegExp(r'[.!?]$').hasMatch(c) ? c : '$c.';
}
