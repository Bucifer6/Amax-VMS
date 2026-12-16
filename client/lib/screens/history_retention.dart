import 'package:material_ui/material_ui.dart';

import '../api/client.dart' show HistorySource, errorText, olderServer;
import '../api/models.dart';
import '../state/board.dart';
import '../ui/confirm_identity.dart';
import '../ui/widgets.dart' show OtherTabLine;

/// How long event history is kept, on the System tab, with a button to
/// change it. Left out for servers before 0.19, which have no setting.
class HistoryRetentionTile extends StatefulWidget {
  const HistoryRetentionTile({
    super.key,
    required this.source,
    this.board,
    this.auditTab,
    this.openAudit,
  });

  final HistorySource source;

  /// Shows the audit log on the Logs tab, under the site logs, before
  /// the line under the tile opens it; null opens the tab as it is.
  final VoidCallback? openAudit;

  /// The settings tab of the audit log, which has its own setting for
  /// how long it is kept: a line under the tile points to it. Null leaves
  /// that out.
  final int? auditTab;

  /// Live events, so a change another admin makes shows; null leaves
  /// that out.
  final Board? board;

  @override
  State<HistoryRetentionTile> createState() => _HistoryRetentionTileState();
}

class _HistoryRetentionTileState extends State<HistoryRetentionTile> {
  HistorySettings? _settings;
  bool _older = false;
  String? _error;
  int _seen = 0;

  /// Counts reads, so one that comes back after a later one is dropped.
  int _run = 0;

  @override
  void initState() {
    super.initState();
    _seen = widget.board?.historySettingsVersion ?? 0;
    widget.board?.addListener(_onBoard);
    _load();
  }

  @override
  void didUpdateWidget(HistoryRetentionTile old) {
    super.didUpdateWidget(old);
    if (old.board != widget.board) {
      old.board?.removeListener(_onBoard);
      widget.board?.addListener(_onBoard);
    }
  }

  @override
  void dispose() {
    widget.board?.removeListener(_onBoard);
    super.dispose();
  }

  /// Another admin changed the setting: read it again.
  void _onBoard() {
    final v = widget.board!.historySettingsVersion;
    if (v == _seen) return;
    _seen = v;
    if (!_older) _load();
  }

  Future<void> _load() async {
    final run = ++_run;
    try {
      final s = await widget.source.historySettings();
      if (mounted && run == _run) {
        setState(() {
          _settings = s;
          _error = null;
        });
      }
    } catch (e) {
      if (!mounted || run != _run) return;
      setState(() {
        _older = olderServer(e);
        _error = errorText(e);
      });
    }
  }

  Future<void> _change(HistorySettings s) async {
    final saved = await showDialog<HistorySettings>(
      context: context,
      builder: (_) =>
          HistoryRetentionDialog(source: widget.source, settings: s),
    );
    if (saved == null || !mounted) return;
    _run++; // a read still on its way is older than this
    setState(() => _settings = saved);
    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(
        content: Text(
          saved.followsVideo
              ? 'Event history is now kept as long as the video.'
              : 'Event history is now kept for ${saved.retentionDays} days.',
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    if (_older) return const SizedBox.shrink();
    final s = _settings;
    final tile = ListTile(
      key: const ValueKey('history-retention'),
      contentPadding: EdgeInsets.zero,
      leading: const Icon(Icons.history),
      title: const Text('Event history'),
      subtitle: Text(
        s == null ? (_error ?? 'Loading…') : historyRetentionText(s),
      ),
      trailing: s == null
          ? null
          : TextButton(
              onPressed: () => _change(s),
              child: const Text('Change'),
            ),
    );
    final audit = widget.auditTab;
    if (s == null || audit == null) return tile;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        tile,
        OtherTabLine(
          icon: Icons.receipt_long_outlined,
          text: 'The audit log has its own setting, under Logs.',
          action: 'Open Audit log',
          tab: audit,
          onOpen: widget.openAudit,
          indent: true,
        ),
      ],
    );
  }
}

/// How long history is kept, in words.
String historyRetentionText(HistorySettings s) {
  final what = s.siteLogs
      ? 'Alarms, door events, external data, site log entries and the '
            'search index'
      : 'Alarms, door events, external data and the search index';
  final now = s.keptDays == 0
      ? 'while a camera keeps its events’ video until the disk is full'
      : '${s.keptDays} days now';
  if (s.followsVideo) return '$what are kept as long as the video: $now.';
  if (s.keptDays == s.retentionDays) {
    return '$what are kept for ${s.retentionDays} days, then deleted.';
  }
  return '$what are kept for ${s.retentionDays} days, or longer for a '
      'camera that keeps its events’ video longer: $now.';
}

/// Changes how long event history is kept. Keeping it for less time can
/// need the admin's password again, and their code with two-factor
/// sign-in, as older history is deleted at the next daily clean-up.
class HistoryRetentionDialog extends StatefulWidget {
  const HistoryRetentionDialog({
    super.key,
    required this.source,
    required this.settings,
  });

  final HistorySource source;
  final HistorySettings settings;

  @override
  State<HistoryRetentionDialog> createState() => _HistoryRetentionDialogState();
}

class _HistoryRetentionDialogState extends State<HistoryRetentionDialog> {
  late bool _followVideo = widget.settings.followsVideo;
  late final _days = TextEditingController(
    text:
        '${widget.settings.followsVideo ? widget.settings.defaultRetentionDays : widget.settings.retentionDays}',
  );
  String? _daysError, _error;
  bool _busy = false;

  @override
  void dispose() {
    _days.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    final s = widget.settings;
    final days = _followVideo ? 0 : int.tryParse(_days.text.trim());
    final problem = days == null
        ? 'Enter a number of days.'
        : _followVideo
        ? null
        : s.problem(days);
    setState(() => _daysError = problem);
    if (problem != null || days == null) return;
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final saved = await withIdentity(
        context,
        (password, code) => widget.source.setHistorySettings(
          days,
          password: password,
          code: code,
        ),
        action: 'Save',
      );
      if (!mounted) return;
      if (saved != null) {
        Navigator.pop(context, saved);
      } else {
        setState(() => _busy = false);
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = sentence(errorText(e));
        _busy = false;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = widget.settings;
    return AlertDialog(
      title: const Text('Keep event history'),
      content: SizedBox(
        width: 420,
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                s.siteLogs
                    ? 'Alarms with their notes, door events, external data, '
                          'the footage search index and the site logs’ '
                          'camera and server entries. Older history is '
                          'deleted once a day. Alarms in an incident stay as '
                          'long as the incident.'
                    : 'Alarms with their notes, door events, external data '
                          'and the footage search index. Older history is '
                          'deleted once a day. Alarms in an incident stay as '
                          'long as the incident.',
              ),
              RadioGroup<bool>(
                groupValue: _followVideo,
                onChanged: (v) =>
                    setState(() => _followVideo = v ?? _followVideo),
                child: Column(
                  children: [
                    RadioListTile<bool>(
                      value: true,
                      contentPadding: EdgeInsets.zero,
                      title: const Text('As long as the video'),
                      subtitle: Text(
                        '${s.defaultRetentionDays} days when video is kept '
                        'until the disk needs the space.',
                      ),
                    ),
                    const RadioListTile<bool>(
                      value: false,
                      contentPadding: EdgeInsets.zero,
                      title: Text('For a number of days'),
                    ),
                  ],
                ),
              ),
              if (!_followVideo)
                TextField(
                  key: const ValueKey('history-days'),
                  controller: _days,
                  keyboardType: TextInputType.number,
                  decoration: InputDecoration(
                    labelText: 'Days',
                    helperText:
                        '${s.minRetentionDays} to ${s.maxRetentionDays} days.',
                    errorText: _daysError,
                  ),
                ),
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
          onPressed: _busy ? null : () => Navigator.pop(context),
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
