import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/clocks.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';

void _snack(BuildContext context, String text) =>
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));

/// How far out a clock is, in words: "In time", "3 s fast", "2 min 5 s slow".
String driftText(int offsetMs) {
  final ms = offsetMs.abs();
  if (ms < 1000) return 'In time';
  final secs = (ms / 1000).round();
  final way = offsetMs > 0 ? 'fast' : 'slow';
  if (secs < 60) return '$secs s $way';
  final mins = secs ~/ 60, rest = secs % 60;
  if (mins < 60) return rest == 0 ? '$mins min $way' : '$mins min $rest s $way';
  final hours = mins ~/ 60;
  if (hours < 48) return '${hours}h ${mins % 60} min $way';
  return '${hours ~/ 24} days $way';
}

String _ago(DateTime? t) {
  if (t == null) return 'never';
  final d = DateTime.now().difference(t);
  if (d.inSeconds < 60) return 'just now';
  if (d.inMinutes < 60) return '${d.inMinutes} min ago';
  if (d.inHours < 24) return '${d.inHours} h ago';
  return '${d.inDays} days ago';
}

/// Camera clocks: the server keeps every camera on its own time, so
/// recordings, events and the time printed on the picture agree. Admins
/// choose how, see how far each camera was out, and leave any camera
/// alone.
class CameraClocksTab extends StatefulWidget {
  const CameraClocksTab({super.key, required this.source});
  final ClockSource source;

  @override
  State<CameraClocksTab> createState() => _CameraClocksTabState();
}

class _CameraClocksTabState extends State<CameraClocksTab> {
  ClockOverview? _data;
  String? _error;
  bool _syncing = false;
  final Set<int> _changing = {};

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    try {
      final d = await widget.source.clocks();
      if (mounted) {
        setState(() {
          _data = d;
          _error = null;
        });
      }
    } catch (e) {
      if (mounted) setState(() => _error = errorText(e));
    }
  }

  Future<void> _save(TimeSyncSettings s) async {
    try {
      final d = await widget.source.setTimeSync(s);
      if (mounted) setState(() => _data = d);
    } catch (e) {
      if (mounted) _snack(context, errorText(e));
    }
  }

  Future<void> _syncAll() async {
    setState(() => _syncing = true);
    try {
      final d = await widget.source.syncClocks();
      if (!mounted) return;
      setState(() => _data = d);
      final bad = d.cameras.where((c) => c.error.isNotEmpty).length;
      _snack(
        context,
        bad == 0
            ? 'Checked ${d.cameras.length} cameras.'
            : 'Checked ${d.cameras.length} cameras; $bad could not be read or set.',
      );
    } catch (e) {
      if (mounted) _snack(context, errorText(e));
    } finally {
      if (mounted) setState(() => _syncing = false);
    }
  }

  Future<void> _setCamera(CameraClock c, bool on) async {
    setState(() => _changing.add(c.cameraId));
    try {
      final k = await widget.source.setCameraClockSync(c.cameraId, on);
      final d = _data;
      if (mounted && d != null) {
        setState(() {
          _data = ClockOverview(
            settings: d.settings,
            serverTime: d.serverTime,
            zone: d.zone,
            ntp: d.ntp,
            cameras: [
              for (final x in d.cameras) x.cameraId == k.cameraId ? k : x,
            ],
          );
        });
      }
    } catch (e) {
      if (mounted) _snack(context, errorText(e));
    } finally {
      if (mounted) setState(() => _changing.remove(c.cameraId));
    }
  }

  String _ntpText(ClockOverview d) {
    final s = d.settings;
    if (s.mode == 'off') {
      return 'The server only measures camera clocks; it does not change them.';
    }
    if (s.mode == 'direct') {
      return 'The server sets each camera\'s clock itself whenever it is '
          'more than ${s.maxDriftSeconds} s out.';
    }
    if (d.ntp.serving && d.ntp.by == 'system') {
      return 'Cameras take their time from this computer\'s own time service '
          '(NTP). Cameras that can\'t are set by the server directly.';
    }
    if (d.ntp.serving) {
      return 'Cameras take their time from this server (NTP, UDP port '
          '${d.ntp.port}). Cameras that can\'t are set by the server '
          'directly.';
    }
    return 'The server sets each camera\'s clock directly, as nothing on '
        'this computer answers NTP'
        '${d.ntp.error.isEmpty ? '' : ' (${d.ntp.error})'}.';
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final d = _data;
    if (d == null) {
      if (_error != null) {
        return EmptyState(
          icon: Icons.cloud_off,
          title: 'Cannot load camera clocks',
          message: _error,
          action: OutlinedButton(
            onPressed: _load,
            child: const Text('Try again'),
          ),
        );
      }
      return const Center(child: CircularProgressIndicator());
    }
    final s = d.settings;
    final t = d.serverTime;
    String two(int n) => n.toString().padLeft(2, '0');
    final label = theme.textTheme.labelMedium?.copyWith(
      color: theme.colorScheme.primary,
      letterSpacing: 1.2,
    );
    return RefreshIndicator(
      onRefresh: _load,
      child: ListView(
        padding: const EdgeInsets.all(16),
        children: [
          Card(
            margin: EdgeInsets.zero,
            child: Padding(
              padding: const EdgeInsets.all(16),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    children: [
                      Icon(Icons.schedule, color: theme.colorScheme.primary),
                      const SizedBox(width: 12),
                      Expanded(
                        child: Text(
                          'Server time ${two(t.hour)}:${two(t.minute)}:${two(t.second)}'
                          '${d.zone.isEmpty ? '' : '  ·  ${d.zone}'}',
                          style: theme.textTheme.titleMedium,
                        ),
                      ),
                    ],
                  ),
                  const SizedBox(height: 8),
                  Text(_ntpText(d), style: theme.textTheme.bodyMedium),
                  const SizedBox(height: 4),
                  Text(
                    'Keep the server computer\'s own clock set from the internet '
                    '(Windows and macOS do this by default).',
                    style: theme.textTheme.bodySmall?.copyWith(
                      color: theme.colorScheme.onSurfaceVariant,
                    ),
                  ),
                ],
              ),
            ),
          ),
          const SizedBox(height: 20),
          Text('HOW CAMERA CLOCKS ARE KEPT', style: label),
          const SizedBox(height: 8),
          SegmentedButton<String>(
            key: const ValueKey('clock-mode'),
            segments: const [
              ButtonSegment(
                value: 'auto',
                icon: Icon(Icons.sync),
                label: Text('Automatic'),
              ),
              ButtonSegment(
                value: 'direct',
                icon: Icon(Icons.edit_calendar_outlined),
                label: Text('Set directly'),
              ),
              ButtonSegment(
                value: 'off',
                icon: Icon(Icons.visibility_outlined),
                label: Text('Measure only'),
              ),
            ],
            selected: {s.mode},
            onSelectionChanged: (v) => _save(s.copyWith(mode: v.first)),
          ),
          const SizedBox(height: 12),
          Wrap(
            spacing: 24,
            runSpacing: 8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              _Choice(
                label: 'Check every',
                value: s.intervalMinutes,
                options: const {
                  15: '15 minutes',
                  30: '30 minutes',
                  60: 'hour',
                  360: '6 hours',
                  1440: 'day',
                },
                onChanged: (v) => _save(s.copyWith(intervalMinutes: v)),
              ),
              _Choice(
                label: 'Correct when out by',
                value: s.maxDriftSeconds,
                options: const {
                  1: '1 second',
                  2: '2 seconds',
                  5: '5 seconds',
                  10: '10 seconds',
                  30: '30 seconds',
                },
                onChanged: (v) => _save(s.copyWith(maxDriftSeconds: v)),
              ),
            ],
          ),
          SwitchListTile(
            contentPadding: EdgeInsets.zero,
            value: s.setTimeZone,
            onChanged: s.mode == 'off'
                ? null
                : (v) => _save(s.copyWith(setTimeZone: v)),
            title: const Text('Give cameras the server\'s time zone'),
            subtitle: const Text(
              'So the time printed on the picture is the server\'s local '
              'time, summer time included.',
            ),
          ),
          const SizedBox(height: 8),
          Row(
            children: [
              Expanded(
                child: Text('CAMERAS (${d.cameras.length})', style: label),
              ),
              FilledButton.icon(
                key: const ValueKey('clock-sync-all'),
                onPressed: _syncing ? null : _syncAll,
                icon: _syncing
                    ? const SizedBox.square(
                        dimension: 16,
                        child: CircularProgressIndicator(strokeWidth: 2),
                      )
                    : const Icon(Icons.sync),
                label: const Text('Check all now'),
              ),
            ],
          ),
          const SizedBox(height: 8),
          if (d.cameras.isEmpty) const Text('No cameras yet.'),
          for (final c in d.cameras)
            _ClockRow(
              clock: c,
              maxDriftSeconds: s.maxDriftSeconds,
              off: s.mode == 'off',
              changing: _changing.contains(c.cameraId),
              onSync: (v) => _setCamera(c, v),
            ),
        ],
      ),
    );
  }
}

class _Choice extends StatelessWidget {
  const _Choice({
    required this.label,
    required this.value,
    required this.options,
    required this.onChanged,
  });

  final String label;
  final int value;
  final Map<int, String> options;
  final ValueChanged<int> onChanged;

  @override
  Widget build(BuildContext context) {
    final all = {...options, if (!options.containsKey(value)) value: '$value'};
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(label),
        const SizedBox(width: 8),
        DropdownButton<int>(
          value: value,
          items: [
            for (final e in all.entries)
              DropdownMenuItem(value: e.key, child: Text(e.value)),
          ],
          onChanged: (v) {
            if (v != null && v != value) onChanged(v);
          },
        ),
      ],
    );
  }
}

class _ClockRow extends StatelessWidget {
  const _ClockRow({
    required this.clock,
    required this.maxDriftSeconds,
    required this.off,
    required this.changing,
    required this.onSync,
  });

  final CameraClock clock;
  final int maxDriftSeconds;
  final bool off, changing;
  final ValueChanged<bool> onSync;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final c = clock;
    final colors = StateColors.read(context);
    final off0 = c.offsetMs;
    final (icon, color, status) = switch (off0) {
      null when c.error.isNotEmpty => (
        Icons.error_outline,
        theme.colorScheme.error,
        'Not read',
      ),
      null => (
        Icons.help_outline,
        theme.colorScheme.outline,
        'Not checked yet',
      ),
      final ms when ms.abs() >= maxDriftSeconds * 1000 => (
        Icons.warning_amber,
        theme.colorScheme.error,
        driftText(ms),
      ),
      final ms => (Icons.check_circle, colors.normal, driftText(ms)),
    };
    final how = !c.sync
        ? 'Left alone: the server only measures it'
        : off
        ? 'Measured only'
        : switch (c.method) {
            'ntp' => 'Takes its time from the server (NTP)',
            'direct' => 'Set by the server when it drifts',
            _ => 'Not changed yet',
          };
    return Card(
      key: ValueKey('clock-${c.cameraId}'),
      margin: const EdgeInsets.only(bottom: 8),
      child: ListTile(
        leading: Icon(icon, color: color, semanticLabel: status),
        title: Row(
          children: [
            Flexible(child: Text(c.name, overflow: TextOverflow.ellipsis)),
            const SizedBox(width: 8),
            Text(
              status,
              style: theme.textTheme.labelLarge?.copyWith(color: color),
            ),
          ],
        ),
        subtitle: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('$how · checked ${_ago(c.checkedAt)}'),
            if (c.error.isNotEmpty)
              Text(c.error, style: TextStyle(color: theme.colorScheme.error)),
          ],
        ),
        isThreeLine: c.error.isNotEmpty,
        trailing: changing
            ? const SizedBox.square(
                dimension: 20,
                child: CircularProgressIndicator(strokeWidth: 2),
              )
            : Tooltip(
                message: 'Keep this camera on the server\'s time',
                child: Switch(value: c.sync, onChanged: onSync),
              ),
      ),
    );
  }
}
