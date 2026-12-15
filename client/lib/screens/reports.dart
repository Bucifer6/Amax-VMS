import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart' show ReportSource, errorText, olderServer;
import '../api/models.dart';
import '../api/reports.dart';
import '../state/board.dart';
import '../ui/charts.dart';
import '../ui/csv_files.dart';
import '../ui/priority.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import 'alarms.dart' show alarmCount;

/// The ranges a report covers.
enum ReportRange {
  day('24 h'),
  week('7 days'),
  month('30 days'),
  custom('Custom');

  const ReportRange(this.label);
  final String label;
}

/// What a report counts: every camera the user sees, one camera or a
/// group of cameras.
class ReportScope {
  const ReportScope.all() : cameraId = null, group = '';
  const ReportScope.camera(int this.cameraId) : group = '';
  const ReportScope.group(this.group) : cameraId = null;

  final int? cameraId;
  final String group;

  @override
  bool operator ==(Object other) =>
      other is ReportScope &&
      other.cameraId == cameraId &&
      other.group == group;

  @override
  int get hashCode => Object.hash(cameraId, group);
}

/// The range a report covers, from [range] (and [custom] days, for a
/// custom range) at [now]: the last 24 hours, 7 days or 30 days, or from
/// the start of the first chosen day to the start of the day after the
/// last.
({DateTime? after, DateTime? before}) reportRange(
  ReportRange range,
  DateTime now, {
  DateTimeRange? custom,
}) => switch (range) {
  ReportRange.day => (
    after: now.subtract(const Duration(hours: 24)),
    before: null,
  ),
  ReportRange.week => (
    after: now.subtract(const Duration(days: 7)),
    before: null,
  ),
  ReportRange.month => (
    after: now.subtract(const Duration(days: 30)),
    before: null,
  ),
  ReportRange.custom when custom != null => (
    after: DateTime(custom.start.year, custom.start.month, custom.start.day),
    before: DateTime(custom.end.year, custom.end.month, custom.end.day + 1),
  ),
  ReportRange.custom => (after: null, before: null),
};

/// Alarm reports for supervisors: how many alarms came in, how many were
/// false, how fast people acknowledged and resolved them, and who did the
/// work, over 24 hours, 7 or 30 days or chosen days, for every camera the
/// user sees, one camera or a group. The alarms behind it download as a
/// CSV file. Servers from 0.19 make reports.
class ReportsPage extends StatefulWidget {
  const ReportsPage({
    super.key,
    required this.source,
    this.cameras = const [],
    this.board,
    this.saveCsv = saveCsvFile,
    this.now = DateTime.now,
  });

  final ReportSource source;

  /// The server's cameras the user sees, to pick one or a group.
  final List<Camera> cameras;

  /// Live alarms, to say when new ones came in after the report was made;
  /// null leaves that out.
  final Board? board;

  /// Where CSV files are saved; the platform's save dialog in the app.
  final CsvSaver saveCsv;

  /// The time now; tests fix it.
  final DateTime Function() now;

  @override
  State<ReportsPage> createState() => _ReportsPageState();
}

class _ReportsPageState extends State<ReportsPage> {
  ReportRange _range = ReportRange.week;
  DateTimeRange? _custom;
  ReportScope _scope = const ReportScope.all();

  AlarmReport? _report;
  String? _error;

  /// Whether the server is older than reports.
  bool _missing = false;
  bool _loading = false;
  bool _downloading = false;
  int _run = 0;

  @override
  void initState() {
    super.initState();
    _load();
  }

  ReportQuery get _query {
    final r = reportRange(_range, widget.now(), custom: _custom);
    return ReportQuery(
      after: r.after,
      before: r.before,
      cameraId: _scope.cameraId,
      group: _scope.group,
    );
  }

  /// The report as shown, to download the same alarms.
  ReportQuery? get _shown {
    final r = _report;
    if (r == null) return null;
    return ReportQuery(
      after: r.after,
      before: r.before,
      cameraId: r.cameraId ?? _scope.cameraId,
      group: r.group.isNotEmpty ? r.group : _scope.group,
    );
  }

  Future<void> _load() async {
    final run = ++_run;
    final query = _query;
    final problem = query.problem;
    if (problem != null) {
      setState(() => _error = problem);
      return;
    }
    setState(() => _loading = true);
    try {
      final got = await widget.source.alarmReport(query);
      if (!mounted || run != _run) return;
      setState(() {
        _report = got;
        _error = null;
        _missing = false;
        _loading = false;
      });
    } catch (e) {
      if (!mounted || run != _run) return;
      setState(() {
        _missing = olderServer(e);
        _error = errorText(e);
        _loading = false;
        // A report for other filters would mislead; an older one for the
        // same filters is still worth seeing.
      });
    }
  }

  /// Changes the filters and makes the report again; the report for the
  /// old filters goes, so it can't be taken for the new one.
  void _change(VoidCallback f) {
    setState(() {
      f();
      _report = null;
      _error = null;
    });
    _load();
  }

  Future<void> _pickRange(ReportRange r) async {
    if (r != ReportRange.custom) {
      _change(() => _range = r);
      return;
    }
    final now = widget.now();
    final today = DateTime(now.year, now.month, now.day);
    final picked = await showDateRangePicker(
      context: context,
      firstDate: DateTime(today.year - 5, today.month, today.day),
      lastDate: today,
      initialDateRange:
          _custom ??
          DateTimeRange(
            start: today.subtract(const Duration(days: 6)),
            end: today,
          ),
      helpText: 'Days to report on',
      saveText: 'Show report',
    );
    if (picked == null || !mounted) return;
    final days = DateTime(picked.end.year, picked.end.month, picked.end.day)
        .difference(
          DateTime(picked.start.year, picked.start.month, picked.start.day),
        )
        .inDays;
    if (days >= 366) {
      _say('A report covers at most 366 days. Pick fewer days.');
      return;
    }
    _change(() {
      _range = ReportRange.custom;
      _custom = picked;
    });
  }

  void _say(String text) => ScaffoldMessenger.of(context)
    ..hideCurrentSnackBar()
    ..showSnackBar(SnackBar(content: Text(text)));

  Future<void> _download() async {
    final query = _shown ?? _query;
    setState(() => _downloading = true);
    try {
      final file = await widget.source.alarmReportCsv(query);
      final path = await widget.saveCsv(file);
      if (path != null && mounted) {
        _say(
          'Alarm list saved to $path.'
          '${file.truncated ? ' It holds only the newest 200,000 alarms: pick fewer days for the rest.' : ''}',
        );
      }
    } catch (e) {
      if (mounted) _say('Could not download the alarm list: ${errorText(e)}');
    }
    if (mounted) setState(() => _downloading = false);
  }

  String _customLabel(MaterialLocalizations loc) {
    final c = _custom;
    if (c == null) return ReportRange.custom.label;
    final start = loc.formatShortMonthDay(c.start);
    if (DateUtils.isSameDay(c.start, c.end)) return start;
    return '$start – ${loc.formatShortMonthDay(c.end)}';
  }

  List<String> get _groups {
    final set = <String>{};
    for (final c in widget.cameras) {
      final parts = c.group.split('/');
      for (var i = 1; i <= parts.length; i++) {
        final p = parts.take(i).join('/').trim();
        if (p.isNotEmpty) set.add(p);
      }
    }
    return set.toList()
      ..sort((a, b) => a.toLowerCase().compareTo(b.toLowerCase()));
  }

  String _cameraName(int id, [String name = '']) {
    if (name.isNotEmpty) return name;
    final c = widget.cameras.where((c) => c.id == id).firstOrNull;
    if (c != null && c.name.isNotEmpty) return c.name;
    return c == null ? 'Camera $id (removed)' : 'Camera $id';
  }

  Widget _filters(BuildContext context) {
    final loc = MaterialLocalizations.of(context);
    final cameras = [...widget.cameras]
      ..sort((a, b) => a.name.toLowerCase().compareTo(b.name.toLowerCase()));
    final scopes = <ReportScope>[
      const ReportScope.all(),
      for (final g in _groups) ReportScope.group(g),
      for (final c in cameras) ReportScope.camera(c.id),
    ];
    if (!scopes.contains(_scope)) scopes.add(_scope);
    String scopeLabel(ReportScope s) {
      if (s.cameraId != null) return _cameraName(s.cameraId!);
      if (s.group.isNotEmpty) {
        return 'Group: ${s.group.split('/').join(' › ')}';
      }
      return 'All my cameras';
    }

    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 8),
      child: Wrap(
        spacing: 12,
        runSpacing: 12,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: [
          SegmentedButton<ReportRange>(
            showSelectedIcon: false,
            segments: [
              for (final r in ReportRange.values)
                ButtonSegment(value: r, label: Text(r.label)),
            ],
            selected: {_range},
            // Choosing Custom opens the calendar; Change days opens it
            // again.
            onSelectionChanged: (s) => _pickRange(s.first),
          ),
          if (_range == ReportRange.custom)
            Tooltip(
              message: 'Change days',
              child: OutlinedButton.icon(
                onPressed: () => _pickRange(ReportRange.custom),
                icon: const Icon(Icons.edit_calendar_outlined, size: 18),
                label: Text(_customLabel(loc)),
              ),
            ),
          ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 300),
            child: DropdownButtonFormField<ReportScope>(
              key: ValueKey((_scope, scopes.length)),
              initialValue: _scope,
              isExpanded: true,
              decoration: const InputDecoration(
                labelText: 'Cameras',
                prefixIcon: Icon(Icons.videocam_outlined),
              ),
              items: [
                for (final s in scopes)
                  DropdownMenuItem(
                    value: s,
                    child: Text(scopeLabel(s), overflow: TextOverflow.ellipsis),
                  ),
              ],
              onChanged: (s) {
                if (s != null && s != _scope) _change(() => _scope = s);
              },
            ),
          ),
        ],
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final report = _report;
    final download = _downloading || _missing || _query.problem != null
        ? null
        : _download;
    final downloadIcon = _downloading
        ? const SizedBox(
            width: 18,
            height: 18,
            child: CircularProgressIndicator(strokeWidth: 2),
          )
        : const Icon(Icons.download);
    return Scaffold(
      appBar: AppBar(
        title: const Text('Reports'),
        actions: [
          IconButton(
            tooltip: 'Make the report again',
            onPressed: _loading ? null : _load,
            icon: const Icon(Icons.refresh),
          ),
          // With large words on a phone the label leaves no room for the
          // title, so the button keeps only its icon and tooltip.
          if (largeText(context) && MediaQuery.sizeOf(context).width < 600)
            IconButton(
              tooltip: _downloading ? 'Downloading…' : 'Download CSV',
              onPressed: download,
              icon: downloadIcon,
            )
          else
            Padding(
              padding: const EdgeInsets.only(right: 8),
              child: TextButton.icon(
                onPressed: download,
                icon: downloadIcon,
                label: Text(_downloading ? 'Downloading…' : 'Download CSV'),
              ),
            ),
        ],
      ),
      body: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (!_missing) _filters(context),
          if (_loading && report != null)
            const LinearProgressIndicator()
          else
            const Divider(height: 4),
          Expanded(child: _body(context, report)),
        ],
      ),
    );
  }

  Widget _body(BuildContext context, AlarmReport? report) {
    if (_missing) {
      return const EmptyState(
        icon: Icons.update,
        title: 'Reports need a newer server',
        message:
            'This server is older than version 0.19. Update it to see alarm '
            'reports.',
      );
    }
    if (report == null) {
      if (_error != null) {
        return EmptyState(
          icon: Icons.cloud_off,
          title: 'Cannot make the report',
          message: _error,
          action: Wrap(
            spacing: 8,
            children: [
              OutlinedButton(onPressed: _load, child: const Text('Try again')),
              if (_scope != const ReportScope.all())
                TextButton(
                  onPressed: () =>
                      _change(() => _scope = const ReportScope.all()),
                  child: const Text('Show all my cameras'),
                ),
            ],
          ),
        );
      }
      return const Center(child: CircularProgressIndicator());
    }
    final board = widget.board;
    return LayoutBuilder(
      builder: (context, box) {
        final content = ListView(
          padding: EdgeInsets.symmetric(
            horizontal: box.maxWidth > 1232 ? (box.maxWidth - 1200) / 2 : 16,
            vertical: 12,
          ),
          children: [
            _Heading(report: report),
            if (_error != null)
              _Note(
                icon: Icons.error_outline,
                text: 'Could not make it again: $_error',
                color: Theme.of(context).colorScheme.error,
              ),
            if (report.truncated)
              _Note(
                icon: Icons.warning_amber,
                color: faultColor(context),
                text:
                    'More than 200,000 alarms started in this range, so the '
                    'report counts only the newest 200,000. Pick fewer days '
                    'to see the rest.',
              ),
            if (board != null)
              ListenableBuilder(
                listenable: board,
                builder: (context, _) {
                  final n = _newSince(report, board);
                  if (n == 0) return const SizedBox.shrink();
                  return _Note(
                    icon: Icons.notification_add_outlined,
                    text: '${alarmCount(n)} since this report was made.',
                    action: TextButton(
                      onPressed: _loading ? null : _load,
                      child: const Text('Make it again'),
                    ),
                  );
                },
              ),
            const SizedBox(height: 8),
            _Kpis(report: report),
            const SizedBox(height: 16),
            if (report.totals.alarms == 0)
              const Padding(
                padding: EdgeInsets.symmetric(vertical: 24),
                child: EmptyState(
                  icon: Icons.notifications_off_outlined,
                  title: 'No alarms in this range',
                  message: 'Pick more days, or other cameras.',
                ),
              )
            else
              ..._charts(context, report, box.maxWidth > 900),
          ],
        );
        return RefreshIndicator(onRefresh: _load, child: content);
      },
    );
  }

  /// How many alarms the board saw start after [report] was made, on the
  /// cameras it covers, while its range runs up to now.
  int _newSince(AlarmReport report, Board board) {
    if (!report.runsToNow) return 0;
    final ids = widget.cameras.map((c) => c.id).toSet();
    bool covers(Alarm a) {
      if (_scope.cameraId != null) return a.cameraId == _scope.cameraId;
      if (_scope.group.isNotEmpty) {
        final c = widget.cameras.where((c) => c.id == a.cameraId).firstOrNull;
        return c != null &&
            (c.group == _scope.group || c.group.startsWith('${_scope.group}/'));
      }
      return a.cameraId == 0 || ids.contains(a.cameraId);
    }

    return board.alarms
        .where((a) => a.started.isAfter(report.generatedAt) && covers(a))
        .length;
  }

  List<Widget> _charts(BuildContext context, AlarmReport r, bool wide) {
    final loc = MaterialLocalizations.of(context);
    final zone = r.timeZone.isEmpty ? '' : ' (${r.timeZone})';
    String priorities(Map<int, int> by) => [
      for (var p = 4; p >= 1; p--)
        '${priorityLabel(p).toLowerCase()} ${by[p] ?? 0}',
    ].join(', ');
    final days = [
      for (final (i, d) in r.byDay.indexed)
        StackedBar(
          label: switch (d.date) {
            final date? when i == 0 || date.day == 1 => loc.formatShortMonthDay(
              date,
            ),
            final date? => '${date.day}',
            null => d.day,
          },
          tooltip:
              '${d.date == null ? d.day : loc.formatMediumDate(d.date!)}: '
              '${alarmCount(d.count)}. ${_capital(priorities(d.byPriority))}.',
          byPriority: d.byPriority,
        ),
    ];
    String two(int h) => h.toString().padLeft(2, '0');
    final hours = [
      for (var h = 0; h < 24; h++)
        ChartBar(
          label: two(h),
          value: r.byHour[h],
          tooltip:
              '${two(h)}:00 to ${two((h + 1) % 24)}:00: '
              '${alarmCount(r.byHour[h])}',
        ),
    ];
    final total = r.totals.alarms;
    String pct(int n) => total == 0 ? '' : ' (${formatShare(n / total)})';
    final kinds = BarList(
      bars: [
        for (final k in r.byKind)
          ChartBar(
            label: alarmKindLabel(k.kind),
            icon: alarmKindIcon(k.kind),
            value: k.count,
            tooltip:
                '${alarmKindLabel(k.kind)}: ${alarmCount(k.count)}'
                '${pct(k.count)}',
          ),
      ],
    );
    final resolved = r.totals.resolved;
    final outcomes = r.byDisposition.isEmpty
        ? const _Muted('No alarms were resolved.')
        : BarList(
            bars: [
              for (final d in r.byDisposition)
                ChartBar(
                  label: d.label.isEmpty ? d.code : d.label,
                  icon: d.code.isEmpty
                      ? Icons.help_outline
                      : d.isFalse
                      ? Icons.block
                      : Icons.check_circle_outline,
                  color: d.isFalse ? faultColor(context) : null,
                  value: d.count,
                  tooltip:
                      '${d.label.isEmpty ? d.code : d.label}: '
                      '${alarmCount(d.count)}'
                      '${resolved == 0 ? '' : ' (${formatShare(d.count / resolved)} of resolved alarms)'}',
                ),
            ],
          );
    Widget pair(Widget a, Widget b) => wide
        ? Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Expanded(child: a),
              const SizedBox(width: 16),
              Expanded(child: b),
            ],
          )
        : Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [a, const SizedBox(height: 16), b],
          );
    return [
      _Section(
        title: 'Alarms by day',
        subtitle: 'Days in server time$zone, by priority',
        child: StackedBarChart(bars: days),
      ),
      _Section(
        title: 'Alarms by hour of day',
        subtitle: 'When alarms started, in server time$zone',
        child: BarChart(bars: hours),
      ),
      pair(
        _Section(title: 'By kind', child: kinds),
        _Section(
          title: 'By outcome',
          subtitle: 'Resolved alarms only',
          child: outcomes,
        ),
      ),
      _Section(
        title: 'Response times',
        subtitle:
            'Measured from when each alarm started. 9 in 10 alarms were '
            'answered within the 90% time.',
        child: _ResponseTable(report: r),
      ),
      pair(
        _Section(
          title: 'Top cameras',
          child: r.topCameras.isEmpty
              ? const _Muted('No camera had an alarm.')
              : _Table(
                  columns: const ['Camera', 'Alarms', 'False alarms'],
                  rows: [
                    for (final c in r.topCameras)
                      [
                        _cameraName(c.cameraId, c.name),
                        loc.formatDecimal(c.count),
                        loc.formatDecimal(c.falseAlarms),
                      ],
                  ],
                ),
        ),
        _Section(
          title: 'Operators',
          child: r.operators.isEmpty
              ? const _Muted('Nobody acknowledged or resolved an alarm.')
              : _Table(
                  columns: const [
                    'Name',
                    'Acknowledged',
                    'Resolved',
                    'Median to acknowledge',
                  ],
                  rows: [
                    for (final o in r.operators)
                      [
                        o.username,
                        loc.formatDecimal(o.acknowledged),
                        loc.formatDecimal(o.resolved),
                        formatSeconds(o.medianAck),
                      ],
                  ],
                ),
        ),
      ),
    ];
  }
}

String _capital(String s) =>
    s.isEmpty ? s : s[0].toUpperCase() + s.substring(1);

/// What the report covers and when it was made.
class _Heading extends StatelessWidget {
  const _Heading({required this.report});

  final AlarmReport report;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final loc = MaterialLocalizations.of(context);
    String when(DateTime t) =>
        '${loc.formatMediumDate(t)} ${loc.formatTimeOfDay(TimeOfDay.fromDateTime(t), alwaysUse24HourFormat: true)}';
    final end = report.runsToNow ? 'now' : when(report.before);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          'Alarms from ${when(report.after)} to $end',
          style: theme.textTheme.titleMedium,
        ),
        Text(
          'Made at ${formatWhen(context, report.generatedAt)}. Days and hours '
          'are in server time${report.timeZone.isEmpty ? '' : ' (${report.timeZone})'}.',
          style: theme.textTheme.bodySmall?.copyWith(
            color: theme.colorScheme.onSurfaceVariant,
          ),
        ),
      ],
    );
  }
}

/// A line that warns or tells something about the report.
class _Note extends StatelessWidget {
  const _Note({
    required this.icon,
    required this.text,
    this.color,
    this.action,
  });

  final IconData icon;
  final String text;
  final Color? color;
  final Widget? action;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final c = color ?? theme.colorScheme.onSurfaceVariant;
    return Padding(
      padding: const EdgeInsets.only(top: 8),
      child: Row(
        children: [
          Icon(icon, size: 18, color: c),
          const SizedBox(width: 8),
          Expanded(child: Text(text)),
          ?action,
        ],
      ),
    );
  }
}

class _Muted extends StatelessWidget {
  const _Muted(this.text);
  final String text;

  @override
  Widget build(BuildContext context) => Text(
    text,
    style: Theme.of(context).textTheme.bodyMedium
        ?.copyWith(color: Theme.of(context).colorScheme.onSurfaceVariant),
  );
}

/// A titled part of the report.
class _Section extends StatelessWidget {
  const _Section({required this.title, required this.child, this.subtitle});

  final String title;
  final String? subtitle;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Padding(
      padding: const EdgeInsets.only(bottom: 16),
      child: DecoratedBox(
        decoration: BoxDecoration(
          color: theme.colorScheme.surfaceContainerLow,
          borderRadius: BorderRadius.circular(10),
          border: Border.all(color: theme.colorScheme.outlineVariant),
        ),
        child: Padding(
          padding: const EdgeInsets.fromLTRB(16, 12, 16, 16),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                title,
                style: theme.textTheme.titleSmall?.copyWith(
                  fontWeight: FontWeight.w700,
                ),
              ),
              if (subtitle != null)
                Text(
                  subtitle!,
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: theme.colorScheme.onSurfaceVariant,
                  ),
                ),
              const SizedBox(height: 12),
              child,
            ],
          ),
        ),
      ),
    );
  }
}

/// The headline numbers.
class _Kpis extends StatelessWidget {
  const _Kpis({required this.report});

  final AlarmReport report;

  @override
  Widget build(BuildContext context) {
    final loc = MaterialLocalizations.of(context);
    final colors = StateColors.read(context);
    final t = report.totals;
    final rate = report.alarmRate;
    final ack = report.timeToAck.all;
    final flood = rate.peak > 10;
    final busy = rate.average > 1;
    String n(int v) => loc.formatDecimal(v);
    final tiles = [
      _Kpi(
        icon: Icons.notifications_outlined,
        label: 'Alarms',
        value: n(t.alarms),
        detail:
            '${n(t.acknowledged)} acknowledged, ${n(t.resolved)} resolved, '
            '${n(t.waiting)} still waiting',
      ),
      _Kpi(
        icon: Icons.block,
        label: 'False-alarm rate',
        value: formatShare(report.falseAlarmRate),
        detail: report.falseAlarmRate == null
            ? 'No resolved alarms'
            : '${n(t.falseAlarms)} of ${n(t.resolved)} resolved alarms',
      ),
      _Kpi(
        icon: Icons.timer_outlined,
        label: 'Median time to acknowledge',
        value: formatSeconds(ack.median),
        detail: ack.count == 0
            ? 'None acknowledged'
            : '90% within ${formatSeconds(ack.p90)}',
      ),
      _Kpi(
        icon: Icons.trending_up,
        label: 'Escalated',
        value: n(t.escalated),
        detail: t.alarms == 0
            ? 'No alarms'
            : '${formatShare(t.escalated / t.alarms)} of alarms',
      ),
      _Kpi(
        icon: flood ? Icons.warning_amber : Icons.speed,
        label: 'Peak alarms per 10 min',
        value: n(rate.peak),
        color: flood ? colors.alarm : null,
        detail:
            '${flood ? 'Alarm flood. ' : ''}'
            'Average ${rate.average.toStringAsFixed(2)}'
            '${busy ? ', above the target of 1' : ''}'
            '${rate.peakAt == null ? '' : '. Busiest from ${formatWhen(context, rate.peakAt!)}'}',
        help:
            'EEMUA 191 and ISA-18.2: an average of up to about 1 alarm in 10 '
            'minutes is very likely acceptable. More than 10 in 10 minutes is '
            'an alarm flood, too many for one operator to handle well.',
      ),
    ];
    return LayoutBuilder(
      builder: (context, box) {
        final per = box.maxWidth >= 1000
            ? 5
            : box.maxWidth >= 600
            ? 3
            : 2;
        final width = (box.maxWidth - 10 * (per - 1)) / per;
        return Wrap(
          spacing: 10,
          runSpacing: 10,
          children: [for (final t in tiles) SizedBox(width: width, child: t)],
        );
      },
    );
  }
}

/// One headline number with what it means.
class _Kpi extends StatelessWidget {
  _Kpi({
    required this.icon,
    required this.label,
    required this.value,
    required this.detail,
    this.color,
    this.help,
  }) : super(key: ValueKey('kpi $label'));

  final IconData icon;
  final String label, value, detail;

  /// Draws attention to the number; the detail says why in words.
  final Color? color;

  /// What the number is measured against.
  final String? help;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final c = color;
    return Semantics(
      container: true,
      label: '$label: $value. $detail',
      excludeSemantics: true,
      child: Container(
        padding: const EdgeInsets.fromLTRB(12, 10, 12, 12),
        decoration: BoxDecoration(
          color: c == null
              ? theme.colorScheme.surfaceContainerHigh
              : statusTint(c),
          borderRadius: BorderRadius.circular(10),
          border: Border.all(color: c ?? theme.colorScheme.outlineVariant),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Icon(
                  icon,
                  size: 18,
                  color: c ?? theme.colorScheme.onSurfaceVariant,
                ),
                const SizedBox(width: 6),
                Expanded(
                  child: Text(
                    label,
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: theme.textTheme.labelMedium?.copyWith(
                      color: theme.colorScheme.onSurfaceVariant,
                    ),
                  ),
                ),
                if (help != null)
                  Tooltip(
                    message: help!,
                    child: Icon(
                      Icons.info_outline,
                      size: 16,
                      color: theme.colorScheme.onSurfaceVariant,
                    ),
                  ),
              ],
            ),
            const SizedBox(height: 4),
            Text(
              value,
              style: theme.textTheme.headlineSmall?.copyWith(
                fontWeight: FontWeight.w700,
                fontFeatures: const [FontFeature.tabularFigures()],
                color: c,
              ),
            ),
            Text(
              detail,
              style: theme.textTheme.bodySmall?.copyWith(
                color: theme.colorScheme.onSurfaceVariant,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// A plain table that scrolls sideways when it doesn't fit; numbers line
/// up on the right.
class _Table extends StatelessWidget {
  const _Table({required this.columns, required this.rows});

  final List<String> columns;
  final List<List<String>> rows;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final head = theme.textTheme.labelMedium?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
      fontWeight: FontWeight.w700,
    );
    final numbers = theme.textTheme.bodyMedium?.copyWith(
      fontFeatures: const [FontFeature.tabularFigures()],
    );
    Widget cell(String text, int col, TextStyle? style, {int lines = 1}) =>
        Padding(
          padding: const EdgeInsets.symmetric(vertical: 6, horizontal: 6),
          child: Text(
            text,
            textAlign: col == 0 ? TextAlign.start : TextAlign.end,
            style: style,
            maxLines: lines,
            overflow: TextOverflow.ellipsis,
          ),
        );
    return Table(
      columnWidths: {
        0: const FlexColumnWidth(2),
        for (var i = 1; i < columns.length; i++) i: const FlexColumnWidth(),
      },
      defaultVerticalAlignment: TableCellVerticalAlignment.middle,
      children: [
        TableRow(
          decoration: BoxDecoration(
            border: Border(
              bottom: BorderSide(color: theme.colorScheme.outlineVariant),
            ),
          ),
          children: [
            for (final (i, c) in columns.indexed) cell(c, i, head, lines: 2),
          ],
        ),
        for (final r in rows)
          TableRow(
            children: [
              for (final (i, c) in r.indexed)
                cell(c, i, i == 0 ? null : numbers),
            ],
          ),
      ],
    );
  }
}

/// Times to acknowledge and resolve, overall and by priority.
class _ResponseTable extends StatelessWidget {
  const _ResponseTable({required this.report});

  final AlarmReport report;

  @override
  Widget build(BuildContext context) {
    final loc = MaterialLocalizations.of(context);
    final ack = report.timeToAck, res = report.timeToResolve;
    List<String> row(String name, ResponseStats a, ResponseStats r) => [
      name,
      formatSeconds(a.median),
      formatSeconds(a.p90),
      loc.formatDecimal(a.count),
      formatSeconds(r.median),
      formatSeconds(r.p90),
      loc.formatDecimal(r.count),
    ];
    return LayoutBuilder(
      builder: (context, box) => SingleChildScrollView(
        scrollDirection: Axis.horizontal,
        child: SizedBox(
          width: box.maxWidth < 760 ? 760 : box.maxWidth,
          child: _Table(
            columns: const [
              'Priority',
              'Median to acknowledge',
              '90% acknowledged within',
              'Acknowledged',
              'Median to resolve',
              '90% resolved within',
              'Resolved',
            ],
            rows: [
              for (var p = 4; p >= 1; p--)
                row(priorityLabel(p), ack.of(p), res.of(p)),
              row('All', ack.all, res.all),
            ],
          ),
        ),
      ),
    );
  }
}
