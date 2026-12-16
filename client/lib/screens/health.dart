import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart' show errorText;
import '../api/health.dart';
import '../state/health.dart';
import '../state/poll.dart';
import '../ui/confirm_identity.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import 'integrations.dart' show integrationTypes;

/// The colour of a health level: green when working, amber at risk, red
/// when something has stopped. Always shown with [healthIcon] and a word.
Color healthColor(BuildContext context, HealthLevel level) => switch (level) {
  HealthLevel.ok => StateColors.read(context).normal,
  HealthLevel.warning => faultColor(context),
  HealthLevel.critical => StateColors.read(context).alarm,
};

/// A health level's icon; each has its own shape, so it reads without
/// colour too.
IconData healthIcon(HealthLevel level) => switch (level) {
  HealthLevel.ok => Icons.check_circle,
  HealthLevel.warning => Icons.warning_amber_rounded,
  HealthLevel.critical => Icons.error,
};

/// What a problem's area is called, and its icon.
(String, IconData) healthArea(String area) => switch (area) {
  'server' => ('Server', Icons.dns_outlined),
  'cameras' => ('Cameras', Icons.videocam_off_outlined),
  'recording' => ('Recording', Icons.radio_button_checked),
  'storage' => ('Storage', Icons.storage),
  'integrations' => ('Integrations', Icons.hub_outlined),
  'access' => ('Access control', Icons.door_front_door_outlined),
  'time' => ('Camera clocks', Icons.schedule),
  'certificate' => ('Certificate', Icons.verified_user_outlined),
  'backup' => ('Backup', Icons.settings_backup_restore),
  _ => (area.isEmpty ? 'Other' : area, Icons.report_problem_outlined),
};

/// The top bar's health light: an icon and a word, "All working",
/// "2 warnings" or "1 critical", in the level's colour. Tapping it opens
/// System health. Hidden on servers older than 0.19, which can't tell.
class HealthIndicator extends StatelessWidget {
  const HealthIndicator({
    super.key,
    required this.watch,
    required this.onTap,
    this.compact = false,
  });

  final HealthWatch watch;
  final VoidCallback onTap;

  /// Only the icon and a count, for narrow top bars; the word stays in
  /// the tooltip and for screen readers.
  final bool compact;

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: watch,
    builder: (context, _) {
      if (watch.missing) return const SizedBox.shrink();
      final o = watch.overview;
      final Color color;
      final IconData icon;
      final String word, tip;
      if (o == null) {
        color = StateColors.read(context).offline;
        icon = watch.error == null ? Icons.monitor_heart_outlined : Icons.help;
        word = watch.error == null ? 'Checking' : 'Health unknown';
        tip = watch.error == null
            ? 'Checking system health'
            : 'Could not check system health: ${watch.error}';
      } else {
        color = healthColor(context, o.level);
        icon = healthIcon(o.level);
        word = healthBadgeText(o);
        tip = 'System health: ${healthSentence(o)}';
      }
      final count = o == null ? 0 : o.problems.length;
      return Tooltip(
        message: tip,
        child: Semantics(
          button: true,
          label: 'System health: $word',
          excludeSemantics: true,
          child: InkWell(
            key: const ValueKey('health indicator'),
            borderRadius: BorderRadius.circular(20),
            onTap: onTap,
            child: Container(
              margin: const EdgeInsets.symmetric(horizontal: 6),
              padding: EdgeInsets.symmetric(
                horizontal: compact ? 8 : 12,
                vertical: 6,
              ),
              decoration: BoxDecoration(
                color: statusTint(color),
                borderRadius: BorderRadius.circular(Corners.pill),
              ),
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Icon(icon, size: 16, color: color),
                  if (!compact || count > 0) ...[
                    const SizedBox(width: 6),
                    Text(
                      compact ? '$count' : word,
                      style: Theme.of(context).textTheme.labelLarge
                          ?.copyWith(color: color, fontWeight: FontWeight.bold),
                    ),
                  ],
                ],
              ),
            ),
          ),
        ),
      );
    },
  );
}

/// System health: everything on the server that has stopped working or is
/// at risk, the most serious first, each with what to do and a way to it,
/// then how cameras, recording, storage, integrations, access systems and
/// the server are doing. It follows the server's health events and checks
/// again every [refreshEvery] while open and the app is in front. Restricted users see only their
/// cameras and the server's own problems.
class HealthPage extends StatefulWidget {
  const HealthPage({
    super.key,
    required this.watch,
    this.openCamera,
    this.openIntegrations,
    this.openAccessSystems,
    this.openBackup,
    this.openRecordingDisks,
    this.serverName,
    this.refreshEvery = const Duration(seconds: 30),
    this.now = DateTime.now,
  });

  final HealthWatch watch;

  /// Opens a camera this app shows; null hides Open camera.
  final void Function(BuildContext context, int cameraId)? openCamera;

  /// Opens integration settings, for admins; null hides it.
  final void Function(BuildContext context)? openIntegrations;

  /// Opens the access control systems, for admins; null hides it.
  final void Function(BuildContext context)? openAccessSystems;

  /// Opens backup settings, for admins; null hides it.
  final void Function(BuildContext context)? openBackup;

  /// Opens Server settings › Recording disks, for admins of servers that
  /// have them; null hides it.
  final void Function(BuildContext context)? openRecordingDisks;

  /// The server's name when the app shows several.
  final String? serverName;

  /// How often it checks again while open: the server looks every 30
  /// seconds.
  final Duration refreshEvery;
  final DateTime Function() now;

  @override
  State<HealthPage> createState() => _HealthPageState();
}

class _HealthPageState extends State<HealthPage> {
  late final PollWhileSeen _poll;

  /// True while "The new time is right" is being sent.
  bool _accepting = false;

  @override
  void initState() {
    super.initState();
    // Fresh on opening; after the first frame, as checking tells the
    // indicator under it, which can't change while this page builds.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) widget.watch.refresh();
    });
    _poll = PollWhileSeen(widget.refreshEvery, () => widget.watch.refresh());
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _poll.onScreen(TickerMode.valuesOf(context).enabled);
  }

  @override
  void dispose() {
    _poll.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final watch = widget.watch;
    final name = widget.serverName;
    return Scaffold(
      appBar: AppBar(
        title: Text(name == null ? 'System health' : 'System health: $name'),
        actions: [
          ListenableBuilder(
            listenable: watch,
            builder: (context, _) => IconButton(
              tooltip: 'Check again',
              icon: const Icon(Icons.refresh),
              onPressed: watch.loading ? null : watch.refresh,
            ),
          ),
          const SizedBox(width: 8),
        ],
      ),
      body: ListenableBuilder(listenable: watch, builder: _body),
    );
  }

  Widget _body(BuildContext context, Widget? _) {
    final watch = widget.watch;
    if (watch.missing) {
      return const EmptyState(
        icon: Icons.update,
        title: 'System health needs a newer server',
        message:
            'This server is older than version 0.19. Update it to see system '
            'health.',
      );
    }
    final o = watch.overview;
    if (o == null) {
      if (watch.error != null) {
        return EmptyState(
          icon: Icons.cloud_off,
          title: 'Cannot check system health',
          message: watch.error,
          action: OutlinedButton(
            onPressed: watch.refresh,
            child: const Text('Try again'),
          ),
        );
      }
      return const Center(child: CircularProgressIndicator());
    }
    final now = widget.now();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (watch.loading)
          const LinearProgressIndicator()
        else
          const SizedBox(height: 4),
        Expanded(
          child: LayoutBuilder(
            builder: (context, box) => RefreshIndicator(
              onRefresh: watch.refresh,
              child: ListView(
                padding: EdgeInsets.symmetric(
                  horizontal: box.maxWidth > 1132
                      ? (box.maxWidth - 1100) / 2
                      : 16,
                  vertical: 12,
                ),
                children: [
                  _Overall(overview: o),
                  if (watch.error != null)
                    _Note(
                      icon: Icons.error_outline,
                      color: Theme.of(context).colorScheme.error,
                      text: 'Could not check again: ${watch.error}',
                    ),
                  const _Heading('Problems'),
                  if (o.problems.isEmpty)
                    const _Note(
                      icon: Icons.check_circle_outline,
                      text: 'Nothing needs attention.',
                    )
                  else
                    for (final p in o.problems)
                      _ProblemCard(
                        problem: p,
                        now: now,
                        actions: _actions(context, p),
                      ),
                  const _Heading('Summary'),
                  _Summary(
                    overview: o,
                    now: now,
                    wide: box.maxWidth > 760,
                    openIntegrations: widget.openIntegrations,
                    openAccessSystems: widget.openAccessSystems,
                    openRecordingDisks: widget.openRecordingDisks,
                  ),
                ],
              ),
            ),
          ),
        ),
      ],
    );
  }

  /// An admin says the server's clock is right after it jumped ahead:
  /// asked first, as recordings past their retention by the new time are
  /// deleted, then with their password if the server wants it. Sent to
  /// the server this health is from, which is then checked again.
  Future<void> _acceptClock(BuildContext context) async {
    final sure = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Is the server\'s new time right?'),
        content: const Text(
          'Deleting old recordings starts again. Recordings older than '
          'their retention period by the new time will be deleted. If the '
          'clock is wrong, set it right instead.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('The new time is right'),
          ),
        ],
      ),
    );
    if (sure != true || !context.mounted) return;
    setState(() => _accepting = true);
    final messenger = ScaffoldMessenger.of(context);
    try {
      final done = await withIdentity(context, (password, code) async {
        await widget.watch.source.acceptClock(password: password, code: code);
        return true;
      }, action: 'The new time is right');
      if (done == true) {
        messenger.showSnackBar(
          const SnackBar(
            content: Text('Deleting old recordings starts again.'),
          ),
        );
      }
    } catch (e) {
      // Such as deleting no longer being paused: the server says why.
      messenger.showSnackBar(SnackBar(content: Text(sentence(errorText(e)))));
    }
    if (mounted) setState(() => _accepting = false);
    await widget.watch.refresh();
  }

  /// The ways to a problem's fix: its camera, integration settings,
  /// access systems or backup settings, where this user may go, and what
  /// the server lets this user do about it, such as saying the server's
  /// new time is right.
  List<Widget> _actions(BuildContext context, HealthProblem p) {
    final camera = widget.openCamera;
    final integrations = widget.openIntegrations;
    final access = widget.openAccessSystems;
    final backup = widget.openBackup;
    final disks = widget.openRecordingDisks;
    return [
      if (p.actions.contains(acceptClockAction))
        OutlinedButton.icon(
          onPressed: _accepting ? null : () => _acceptClock(context),
          icon: const Icon(Icons.schedule, size: 18),
          label: const Text('The new time is right'),
        ),
      if (p.cameraId != 0 &&
          camera != null &&
          widget.watch.board?.tile(p.cameraId) != null)
        OutlinedButton.icon(
          onPressed: () => camera(context, p.cameraId),
          icon: const Icon(Icons.videocam_outlined, size: 18),
          label: const Text('Open camera'),
        ),
      if (p.integrationId != 0 && integrations != null)
        OutlinedButton.icon(
          onPressed: () => integrations(context),
          icon: const Icon(Icons.hub_outlined, size: 18),
          label: const Text('Open integration settings'),
        ),
      if (p.accessSystemId != 0 && access != null)
        OutlinedButton.icon(
          onPressed: () => access(context),
          icon: const Icon(Icons.settings_input_component, size: 18),
          label: const Text('Open access systems'),
        ),
      if (p.area == 'backup' && backup != null)
        OutlinedButton.icon(
          onPressed: () => backup(context),
          icon: const Icon(Icons.settings_backup_restore, size: 18),
          label: const Text('Open backup settings'),
        ),
      // Every storage problem but the clock's, which has its own button.
      if (p.area == 'storage' &&
          !p.actions.contains(acceptClockAction) &&
          disks != null)
        OutlinedButton.icon(
          onPressed: () => disks(context),
          icon: const Icon(Icons.storage, size: 18),
          label: const Text('Open recording disks'),
        ),
    ];
  }
}

/// How the server is doing overall, and when it was checked.
class _Overall extends StatelessWidget {
  const _Overall({required this.overview});

  final HealthOverview overview;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final o = overview;
    final level = o.level;
    final color = healthColor(context, level);
    final count = healthProblemCount(o);
    final (title, message) = switch (level) {
      HealthLevel.ok => ('All working', 'No problems found.'),
      HealthLevel.warning => (
        count.isEmpty ? 'Needs attention' : count,
        'Something is at risk. Look at the warnings below.',
      ),
      HealthLevel.critical => (
        count.isEmpty ? 'Something has stopped working' : count,
        'Video or evidence may be lost now. Deal with critical problems '
            'first.',
      ),
    };
    final checked = o.checkedAt;
    return Card(
      key: const ValueKey('health overall'),
      color: color.withValues(alpha: 0.08),
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Row(
          children: [
            Icon(healthIcon(level), size: 36, color: color),
            const SizedBox(width: 16),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    title,
                    style: theme.textTheme.titleLarge?.copyWith(color: color),
                  ),
                  const SizedBox(height: 4),
                  Text(message),
                  if (checked != null)
                    Text(
                      'Checked at ${formatWhen(context, checked)}',
                      style: theme.textTheme.bodySmall?.copyWith(
                        color: theme.colorScheme.onSurfaceVariant,
                      ),
                    ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _Heading extends StatelessWidget {
  const _Heading(this.text);
  final String text;

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.only(top: 20, bottom: 8),
    child: Text(text, style: Theme.of(context).textTheme.titleMedium),
  );
}

class _Note extends StatelessWidget {
  const _Note({required this.icon, required this.text, this.color});

  final IconData icon;
  final String text;
  final Color? color;

  @override
  Widget build(BuildContext context) {
    final c = color ?? Theme.of(context).colorScheme.onSurfaceVariant;
    return Padding(
      padding: const EdgeInsets.only(top: 8),
      child: Row(
        children: [
          Icon(icon, size: 18, color: c),
          const SizedBox(width: 8),
          Expanded(child: Text(text)),
        ],
      ),
    );
  }
}

/// A level in its colour, with its icon and a word; a null level is grey,
/// for something switched off or not known.
class _LevelLabel extends StatelessWidget {
  const _LevelLabel(this.level, this.word);

  final HealthLevel? level;
  final String word;

  @override
  Widget build(BuildContext context) {
    final l = level;
    final color = l == null
        ? StateColors.read(context).offline
        : healthColor(context, l);
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Icon(
          l == null ? Icons.do_not_disturb_on_outlined : healthIcon(l),
          size: 16,
          color: color,
        ),
        const SizedBox(width: 4),
        Text(
          word,
          style: Theme.of(context).textTheme.labelMedium
              ?.copyWith(color: color),
        ),
      ],
    );
  }
}

/// One problem: how serious it is, what it means and what to do, since
/// when, and a way to it.
class _ProblemCard extends StatelessWidget {
  const _ProblemCard({
    required this.problem,
    required this.now,
    required this.actions,
  });

  final HealthProblem problem;
  final DateTime now;
  final List<Widget> actions;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final p = problem;
    final level = p.level;
    final color = healthColor(context, level);
    final (area, areaIcon) = healthArea(p.area);
    final since = p.since;
    return Card(
      key: ValueKey('problem ${p.key}'),
      margin: const EdgeInsets.only(bottom: 8),
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Icon(healthIcon(level), color: color),
            const SizedBox(width: 12),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  // Wraps, so large text puts the area under the level.
                  Wrap(
                    spacing: 12,
                    runSpacing: 2,
                    crossAxisAlignment: WrapCrossAlignment.center,
                    children: [
                      Text(
                        p.critical ? 'Critical' : 'Warning',
                        style: theme.textTheme.labelMedium?.copyWith(
                          color: color,
                          fontWeight: FontWeight.bold,
                        ),
                      ),
                      Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Icon(
                            areaIcon,
                            size: 14,
                            color: theme.colorScheme.onSurfaceVariant,
                          ),
                          const SizedBox(width: 4),
                          Flexible(
                            child: Text(
                              area,
                              style: theme.textTheme.labelMedium?.copyWith(
                                color: theme.colorScheme.onSurfaceVariant,
                              ),
                            ),
                          ),
                        ],
                      ),
                    ],
                  ),
                  const SizedBox(height: 4),
                  Text(
                    p.title.isEmpty ? '$area problem' : p.title,
                    style: theme.textTheme.titleSmall,
                  ),
                  if (p.detail.isNotEmpty) ...[
                    const SizedBox(height: 4),
                    Text(p.detail),
                  ],
                  if (since != null) ...[
                    const SizedBox(height: 4),
                    Text(
                      'Since ${formatWhen(context, since)} '
                      '(${formatAgo(since, now)})',
                      style: theme.textTheme.bodySmall?.copyWith(
                        color: theme.colorScheme.onSurfaceVariant,
                      ),
                    ),
                  ],
                  if (actions.isNotEmpty) ...[
                    const SizedBox(height: 8),
                    Wrap(spacing: 8, runSpacing: 8, children: actions),
                  ],
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// One recording disk on the Storage card: "Disk 1 — 52 GB free of 4 TB",
/// with its state.
_Item _diskItem(HealthDisk d) {
  final (HealthLevel level, String word) = switch (d.state) {
    'ok' => (HealthLevel.ok, 'Working'),
    'draining' => (HealthLevel.ok, 'Not taking new recordings'),
    'full' => (HealthLevel.warning, 'Full'),
    'no_access' => (HealthLevel.warning, 'Waiting for access'),
    'offline' when d.reason == 'wrong_disk' => (
      HealthLevel.critical,
      'Different disk',
    ),
    'offline' => (HealthLevel.critical, 'Not connected'),
    'error' => (
      HealthLevel.critical,
      switch (d.reason) {
        'read_only' => 'Read-only',
        'io_error' => 'Disk errors',
        'not_answering' => 'Not answering',
        'write_errors' => 'Recording failed',
        _ => 'Disk error',
      },
    ),
    _ => (HealthLevel.warning, d.state),
  };
  final name = d.label.isEmpty ? 'Disk ${d.id}' : d.label;
  final total = d.total, free = d.free;
  return _Item(
    name: total == null || free == null
        ? name
        : '$name — ${formatBytes(free)} free of ${formatBytes(total)}',
    state: (level, word),
    detail: d.path,
  );
}

/// Cards for each part: cameras, recording, storage, integrations, access
/// systems and the server, each headed by the worst of its problems.
class _Summary extends StatelessWidget {
  const _Summary({
    required this.overview,
    required this.now,
    required this.wide,
    this.openIntegrations,
    this.openAccessSystems,
    this.openRecordingDisks,
  });

  final HealthOverview overview;
  final DateTime now;
  final bool wide;
  final void Function(BuildContext context)? openIntegrations;
  final void Function(BuildContext context)? openAccessSystems;
  final void Function(BuildContext context)? openRecordingDisks;

  /// The worst problem in [areas], with how many there are, as a level
  /// and a word: "Working", "2 warnings", "1 critical".
  (HealthLevel, String) _state(Set<String> areas) {
    final ps = [
      for (final p in overview.problems)
        if (areas.contains(p.area)) p,
    ];
    final critical = ps.where((p) => p.critical).length;
    final warnings = ps.length - critical;
    if (critical > 0) return (HealthLevel.critical, '$critical critical');
    if (warnings > 0) {
      return (
        HealthLevel.warning,
        warnings == 1 ? '1 warning' : '$warnings warnings',
      );
    }
    return (HealthLevel.ok, 'Working');
  }

  /// A count that is wrong now, such as cameras offline, as a word with
  /// the level of the problems in [areas]: at least a warning while the
  /// server waits a minute before calling it a problem.
  (HealthLevel, String) _count(int n, String word, Set<String> areas) {
    final (level, _) = _state(areas);
    return (level.worst(HealthLevel.warning), '$n $word');
  }

  @override
  Widget build(BuildContext context) {
    final o = overview;
    final cards = <Widget>[
      if (o.cameras case final c?) ...[
        _Card(
          title: 'Cameras',
          icon: Icons.videocam_outlined,
          state: c.offline > 0
              ? _count(c.offline, 'offline', {'cameras', 'time'})
              : _state({'cameras', 'time'}),
          rows: [
            ('Cameras', '${c.total}'),
            ('Online', '${c.online}'),
            ('Offline', '${c.offline}'),
          ],
        ),
        _Card(
          title: 'Recording',
          icon: Icons.radio_button_checked,
          state: c.notRecording > 0
              ? _count(c.notRecording, 'not recording', {'recording'})
              : _state({'recording'}),
          rows: [
            ('Recording now', '${c.recording}'),
            ('Should record but aren\'t', '${c.notRecording}'),
            ('Not meant to record now', '${c.recordingOff}'),
          ],
        ),
      ],
      if (o.storage case final s?)
        _Card(
          title: 'Storage',
          icon: Icons.storage,
          state: _state({'storage'}),
          rows: s.available
              ? [
                  ('Free', '${formatBytes(s.free)} of ${formatBytes(s.total)}'),
                  ('Recordings', formatBytes(s.recordingsBytes)),
                  (
                    'Holds at today\'s rate',
                    switch (s.daysHeld) {
                      null => 'Not known yet',
                      1 => 'About 1 day',
                      final d => 'About $d days',
                    },
                  ),
                  (
                    'Longest retention set',
                    s.retentionTargetDays == 1
                        ? '1 day'
                        : '${s.retentionTargetDays} days',
                  ),
                ]
              : [('Recordings disk', 'Not available')],
          notes: [
            if (s.available)
              s.retentionMet
                  ? 'It holds every camera\'s recordings for as long as set.'
                  : 'It can\'t hold every camera\'s recordings for as long '
                        'as set.',
            if (s.error.isNotEmpty) s.error,
          ],
          items: s.disks == null
              ? null
              : [for (final d in s.disks!) _diskItem(d)],
          action: s.disks == null || openRecordingDisks == null
              ? null
              : TextButton(
                  onPressed: () => openRecordingDisks!(context),
                  child: const Text('Open recording disks'),
                ),
        ),
      _Card(
        title: 'Integrations',
        icon: Icons.hub_outlined,
        state: _state({'integrations'}),
        items: [
          for (final i in o.integrations)
            _Item(
              name: i.name.isEmpty ? 'Integration ${i.id}' : i.name,
              state: _linkState(i.state),
              detail: [
                integrationTypes[i.kind]?.$1 ?? i.kind,
                i.lastMessageAt == null
                    ? 'no message yet'
                    : 'last message ${formatAgo(i.lastMessageAt!, now)}',
                if (i.silentMinutes > 0)
                  'expects one every ${formatEvery(i.silentMinutes)}',
                if (i.error.isNotEmpty) i.error,
              ].where((s) => s.isNotEmpty).join(' · '),
            ),
        ],
        empty: 'No integrations.',
        action: openIntegrations == null
            ? null
            : TextButton(
                onPressed: () => openIntegrations!(context),
                child: const Text('Open integration settings'),
              ),
      ),
      _Card(
        title: 'Access systems',
        icon: Icons.door_front_door_outlined,
        state: _state({'access'}),
        items: [
          for (final a in o.accessSystems)
            _Item(
              name: a.name.isEmpty ? 'Access system ${a.id}' : a.name,
              state: _linkState(a.state),
              detail: [
                _accessKinds[a.kind] ?? a.kind,
                a.lastEventAt == null
                    ? 'no door event yet'
                    : 'last door event ${formatAgo(a.lastEventAt!, now)}',
                // A system that sends its events may also send just to
                // say it is there; that is what keeps it from going quiet.
                if (a.silentMinutes > 0) ...[
                  a.lastContactAt == null
                      ? 'no message yet'
                      : 'last message ${formatAgo(a.lastContactAt!, now)}',
                  'expects a message every ${formatEvery(a.silentMinutes)}',
                ],
                if (a.error.isNotEmpty) a.error,
              ].where((s) => s.isNotEmpty).join(' · '),
            ),
        ],
        empty: 'No access systems.',
        action: openAccessSystems == null
            ? null
            : TextButton(
                onPressed: () => openAccessSystems!(context),
                child: const Text('Open access systems'),
              ),
      ),
      _Card(
        title: 'Server',
        icon: Icons.dns_outlined,
        state: _state({'server', 'certificate', 'backup'}),
        rows: [
          if (o.version.isNotEmpty) ('Version', o.version),
          if (o.startedAt case final t?)
            ('Running since', formatWhen(context, t)),
          if (o.mediaServer case final m?)
            ('Media server', _mediaText(context, m)),
          (
            'Certificate',
            switch (o.certificateExpiresAt) {
              null => 'End date not known',
              final t when t.isBefore(now) => 'Ended ${_day(context, t)}',
              final t => 'Ends ${_day(context, t)}',
            },
          ),
          (
            'Settings backup',
            switch (o.lastBackupAt) {
              null => 'Never',
              final t => formatWhen(context, t),
            },
          ),
          if (o.ai case final ai?) ('AI runs on', ai.label),
        ],
      ),
    ];
    if (!wide) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: cards,
      );
    }
    return LayoutBuilder(
      builder: (context, box) {
        final width = (box.maxWidth - 12) / 2;
        return Wrap(
          spacing: 12,
          children: [for (final c in cards) SizedBox(width: width, child: c)],
        );
      },
    );
  }

  static const _accessKinds = {
    'push': 'Sends events to the server',
    '2n': '2N',
    'net2': 'Paxton Net2',
    'acm': 'Avigilon ACM',
  };

  static String _day(BuildContext context, DateTime t) =>
      MaterialLocalizations.of(context).formatShortDate(t);

  /// An integration's or access system's state in a word, with its
  /// level; null level for off. Silent: it sent nothing for longer than
  /// it should.
  static (HealthLevel?, String) _linkState(String state) => switch (state) {
    'connected' => (HealthLevel.ok, 'Connected'),
    'disconnected' => (HealthLevel.warning, 'Not connected'),
    'silent' => (HealthLevel.warning, 'Silent'),
    'off' => (null, 'Off'),
    '' => (null, 'Not known'),
    _ => (null, state),
  };

  String _mediaText(BuildContext context, HealthMediaServer m) {
    if (!m.installed) return 'Not installed';
    if (!m.running) {
      final down = m.downSince;
      return down == null
          ? 'Stopped'
          : 'Stopped since ${formatWhen(context, down)}';
    }
    if (m.restarts > 0) {
      return 'Running, stopped ${m.restarts == 1 ? 'once' : '${m.restarts} times'} '
          'in 10 minutes';
    }
    return 'Running';
  }
}

/// An integration or access system in a summary card.
class _Item {
  const _Item({required this.name, required this.state, this.detail = ''});

  final String name;
  final (HealthLevel?, String) state;
  final String detail;
}

class _Card extends StatelessWidget {
  const _Card({
    required this.title,
    required this.icon,
    required this.state,
    this.rows = const [],
    this.items,
    this.notes = const [],
    this.empty = '',
    this.action,
  });

  final String title;
  final IconData icon;
  final (HealthLevel, String) state;
  final List<(String, String)> rows;

  /// Integrations or access systems; null for a card of [rows].
  final List<_Item>? items;
  final List<String> notes;

  /// Said when [items] is empty.
  final String empty;
  final Widget? action;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final muted = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    final list = items;
    return Card(
      key: ValueKey('health card $title'),
      margin: const EdgeInsets.only(bottom: 12),
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Row(
              children: [
                Icon(icon, size: 20),
                const SizedBox(width: 8),
                Expanded(child: Text(title, style: theme.textTheme.titleSmall)),
                _LevelLabel(state.$1, state.$2),
              ],
            ),
            const SizedBox(height: 8),
            for (final (label, value) in rows)
              Padding(
                padding: const EdgeInsets.symmetric(vertical: 2),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Expanded(flex: 2, child: Text(label, style: muted)),
                    const SizedBox(width: 12),
                    Expanded(
                      flex: 3,
                      child: Text(value, textAlign: TextAlign.end),
                    ),
                  ],
                ),
              ),
            if (list != null && list.isEmpty) Text(empty, style: muted),
            if (list != null)
              for (final i in list)
                Padding(
                  padding: const EdgeInsets.symmetric(vertical: 4),
                  child: Row(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(i.name),
                            if (i.detail.isNotEmpty)
                              Text(i.detail, style: muted),
                          ],
                        ),
                      ),
                      const SizedBox(width: 12),
                      _LevelLabel(i.state.$1, i.state.$2),
                    ],
                  ),
                ),
            for (final n in notes)
              Padding(
                padding: const EdgeInsets.only(top: 6),
                child: Text(n, style: muted),
              ),
            if (action != null)
              Align(alignment: Alignment.centerLeft, child: action),
          ],
        ),
      ),
    );
  }
}
