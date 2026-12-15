import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../ui/confirm_identity.dart';
import '../ui/theme.dart';

const _dayLetters = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];

/// Days in the order the grid shows them: Monday first.
const _gridDays = [1, 2, 3, 4, 5, 6, 0];

/// Named weekly recording plans, such as "Office hours", that cameras
/// pick in their settings. Changing one changes every camera using it.
class RecordingTemplatesTab extends StatefulWidget {
  const RecordingTemplatesTab({
    super.key,
    required this.setup,
    this.cameras = const [],
  });
  final SetupSource setup;

  /// The server's cameras, to show which schedule each records by.
  final List<Camera> cameras;

  @override
  State<RecordingTemplatesTab> createState() => _RecordingTemplatesTabState();
}

class _RecordingTemplatesTabState extends State<RecordingTemplatesTab> {
  List<RecordingTemplate>? _items;
  String? _error;

  /// The schedule of each camera the server moved since the tab opened,
  /// by camera id: "" for its own.
  final _moved = <int, String>{};

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    try {
      final t = await widget.setup.recordingTemplates();
      if (mounted) setState(() => _items = t);
    } catch (e) {
      if (mounted) setState(() => _error = errorText(e));
    }
  }

  void _snack(String text) =>
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));

  /// Saves the schedules; true when the server took them. A refusal shows
  /// the server's message, unless [rethrowInUse] passes a 409 on. A change
  /// that keeps less video may need the password again; cancelling it
  /// saves nothing.
  Future<bool> _save(
    List<RecordingTemplate> next, {
    Map<String, String> reassign = const {},
    bool rethrowInUse = false,
  }) async {
    try {
      final saved = await withIdentity(
        context,
        (password, code) => widget.setup.setRecordingTemplates(
          next,
          reassign: reassign,
          confirmPassword: password,
          confirmCode: code,
        ),
        action: 'Save',
      );
      if (saved == null) return false;
      if (!mounted) return true;
      setState(() {
        _items = saved.templates;
        for (final m in saved.moved) {
          _moved[m.cameraId] = m.to;
        }
      });
      return true;
    } on ApiException catch (e) {
      if (rethrowInUse && e.statusCode == 409) rethrow;
      if (mounted) _snack(sentence(e.message));
    } catch (e) {
      if (mounted) _snack(errorText(e));
    }
    return false;
  }

  /// The schedule a camera records by now: "" for its own.
  String _templateOf(Camera c) => _moved[c.id] ?? c.recordTemplate;

  List<Camera> _camerasOn(String name) => [
    for (final c in widget.cameras)
      if (_templateOf(c).toLowerCase() == name.toLowerCase()) c,
  ];

  /// Removes a schedule. Cameras that use it move where the admin says:
  /// to another schedule or to each one's own.
  Future<void> _remove(RecordingTemplate t) async {
    final items = _items ?? const <RecordingTemplate>[];
    final rest = [...items.where((x) => !identical(x, t))];
    final cams = _camerasOn(t.name);
    String? to;
    if (cams.isEmpty) {
      final ok = await showDialog<bool>(
        context: context,
        builder: (context) => AlertDialog(
          title: Text('Remove “${t.name}”?'),
          content: const Text('No camera records by it.'),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(context, false),
              child: const Text('Cancel'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(context, true),
              child: const Text('Remove schedule'),
            ),
          ],
        ),
      );
      if (ok != true || !mounted) return;
      try {
        if (await _save(rest, rethrowInUse: true) && mounted) {
          _snack('Removed “${t.name}”.');
        }
        return;
      } on ApiException catch (e) {
        // Cameras this page didn't know of use it: the server names them.
        if (!mounted) return;
        to = await _whereTo(t, rest, sentence(e.message));
      }
    } else {
      to = await _whereTo(
        t,
        rest,
        'Used by ${cams.map((c) => c.name).join(', ')}.',
      );
    }
    if (to == null || !mounted) return;
    if (await _save(rest, reassign: {t.name: to}) && mounted) {
      _snack(
        'Removed “${t.name}”. Its cameras now record '
        '${to.isEmpty ? 'by their own schedule' : 'by “$to”'}.',
      );
    }
  }

  /// Asks where the cameras of a schedule being removed go: the name of
  /// another schedule, "" for each camera's own, or null to keep it.
  Future<String?> _whereTo(
    RecordingTemplate t,
    List<RecordingTemplate> rest,
    String usedBy,
  ) => showDialog<String>(
    context: context,
    builder: (_) => MoveCamerasDialog(
      schedule: t.name,
      usedBy: usedBy,
      others: [for (final x in rest) x.name],
    ),
  );

  Future<void> _applyDefaults(List<Camera> cams) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Record on motion?'),
        content: Text(
          '${cams.length == 1 ? '1 camera' : '${cams.length} cameras'} will '
          'record on motion and keep only the main (full resolution) '
          'stream, with the server\'s motion detection on. From now on '
          'only the video around motion, detections and alarms is kept '
          '(10 seconds before, 30 after). Video already recorded is not '
          'touched. Each camera can be changed back in its settings.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            key: const ValueKey('apply-recording-defaults'),
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Record on motion'),
          ),
        ],
      ),
    );
    if (ok != true || !mounted) return;
    try {
      final done = await withIdentity(
        context,
        (password, code) => widget.setup.applyRecordingDefaults(
          cameras: [for (final c in cams) c.id],
          confirmPassword: password,
          confirmCode: code,
        ),
        action: 'Record on motion',
      );
      if (done != null && mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text(
              '${done.length == 1 ? '1 camera now records' : '${done.length} cameras now record'} '
              'on motion',
            ),
          ),
        );
      }
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text(errorText(e))));
      }
    }
  }

  Future<void> _edit([RecordingTemplate? t]) async {
    final out = await showDialog<RecordingTemplate>(
      context: context,
      builder: (_) => RecordingTemplateDialog(template: t),
    );
    if (out == null) return;
    final list = [...?_items];
    final i = t == null ? -1 : list.indexWhere((x) => identical(x, t));
    if (i >= 0) {
      list[i] = out;
    } else {
      list.add(out);
    }
    await _save(list);
  }

  Widget _usedBy(String name) {
    final cams = _camerasOn(name);
    if (cams.isEmpty) return const SizedBox.shrink();
    return Padding(
      padding: const EdgeInsets.only(top: 4),
      child: Text(
        'Used by ${cams.map((c) => '${c.name} (${RecordMode.label(c.recordMode).toLowerCase()})').join(', ')}',
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final items = _items;
    if (items == null) {
      return Center(
        child: _error == null
            ? const CircularProgressIndicator()
            : Text(_error!),
      );
    }
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        Text(
          'Recording schedules are weekly plans cameras pick in their '
          'settings, such as “Office hours” or “Nights and weekends”. Change '
          'one here and every camera using it follows. Outside its hours a '
          'camera does not record; live video still works, and rules can '
          'still make it record.',
          style: theme.textTheme.bodyMedium?.copyWith(
            color: theme.colorScheme.onSurfaceVariant,
          ),
        ),
        const SizedBox(height: 12),
        _DefaultScheduleCard(cameras: widget.cameras, onApply: _applyDefaults),
        for (final t in items)
          Card(
            child: ListTile(
              leading: const Icon(Icons.event_repeat),
              title: Text(t.name),
              subtitle: Padding(
                padding: const EdgeInsets.only(top: 6),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    WeekStrip(grid: t.grid),
                    _usedBy(t.name),
                  ],
                ),
              ),
              onTap: () => _edit(t),
              trailing: IconButton(
                key: ValueKey('remove-template-${t.name}'),
                tooltip: 'Remove the schedule',
                icon: const Icon(Icons.delete_outline),
                onPressed: () => _remove(t),
              ),
            ),
          ),
        const SizedBox(height: 8),
        Align(
          alignment: Alignment.centerLeft,
          child: FilledButton.tonalIcon(
            key: const ValueKey('add-template'),
            onPressed: () => _edit(),
            icon: const Icon(Icons.add),
            label: const Text('Add schedule'),
          ),
        ),
      ],
    );
  }
}

/// Where the cameras of a recording schedule being removed go: another
/// schedule, or each camera's own. Pops with the schedule's name, "" for
/// their own, or null to keep the schedule.
class MoveCamerasDialog extends StatefulWidget {
  const MoveCamerasDialog({
    super.key,
    required this.schedule,
    required this.usedBy,
    this.others = const [],
  });

  /// The schedule being removed.
  final String schedule;

  /// Which cameras use it, in words.
  final String usedBy;

  /// The schedules they can move to.
  final List<String> others;

  @override
  State<MoveCamerasDialog> createState() => _MoveCamerasDialogState();
}

class _MoveCamerasDialogState extends State<MoveCamerasDialog> {
  String _to = '';

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: Text('Remove “${widget.schedule}”?'),
    content: SizedBox(
      width: 420,
      child: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(widget.usedBy),
            const SizedBox(height: 12),
            const Text('Move its cameras to:'),
            RadioGroup<String>(
              groupValue: _to,
              onChanged: (v) => setState(() => _to = v ?? _to),
              child: Column(
                children: [
                  const RadioListTile<String>(
                    value: '',
                    contentPadding: EdgeInsets.zero,
                    title: Text('Each camera’s own schedule'),
                    subtitle: Text(
                      'The hours in each camera’s settings, or all week '
                      'when it has none.',
                    ),
                  ),
                  for (final o in widget.others)
                    RadioListTile<String>(
                      value: o,
                      contentPadding: EdgeInsets.zero,
                      title: Text(o),
                    ),
                ],
              ),
            ),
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
        key: const ValueKey('move-and-remove'),
        onPressed: () => Navigator.pop(context, _to),
        child: const Text('Move cameras and remove'),
      ),
    ],
  );
}

/// A small read-only view of a week's recording hours.
class WeekStrip extends StatelessWidget {
  const WeekStrip({super.key, required this.grid});
  final List<List<bool>> grid;

  @override
  Widget build(BuildContext context) {
    final on = StateColors.read(context).recording;
    final off = Theme.of(context).colorScheme.surfaceContainerHighest;
    final hours = grid.fold(0, (n, d) => n + d.where((h) => h).length);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        for (final d in _gridDays)
          Padding(
            padding: const EdgeInsets.only(bottom: 1),
            child: Row(
              children: [
                SizedBox(
                  width: 30,
                  child: Text(
                    _dayLetters[d],
                    style: Theme.of(context).textTheme.labelSmall,
                  ),
                ),
                for (var h = 0; h < 24; h++)
                  Expanded(
                    child: Container(
                      height: 6,
                      margin: const EdgeInsets.only(right: 1),
                      color: grid[d][h] ? on : off,
                    ),
                  ),
              ],
            ),
          ),
        const SizedBox(height: 4),
        Text(
          hours == 168
              ? 'All the time'
              : hours == 0
              ? 'Never records'
              : '$hours hours a week',
        ),
      ],
    );
  }
}

/// Names a recording schedule and paints its hours on a week grid.
class RecordingTemplateDialog extends StatefulWidget {
  const RecordingTemplateDialog({super.key, this.template});
  final RecordingTemplate? template;

  @override
  State<RecordingTemplateDialog> createState() =>
      _RecordingTemplateDialogState();
}

class _RecordingTemplateDialogState extends State<RecordingTemplateDialog> {
  late final _name = TextEditingController(text: widget.template?.name ?? '');
  late List<List<bool>> _grid =
      widget.template?.grid ??
      _preset((d, h) => d >= 1 && d <= 5 && h >= 8 && h < 18);
  bool? _painting;
  String? _error;

  static List<List<bool>> _preset(bool Function(int day, int hour) f) => [
    for (var d = 0; d < 7; d++) [for (var h = 0; h < 24; h++) f(d, h)],
  ];

  @override
  void dispose() {
    _name.dispose();
    super.dispose();
  }

  void _set(int d, int h, bool v) {
    if (_grid[d][h] == v) return;
    setState(() => _grid[d][h] = v);
  }

  /// The day and hour under a point in the painting area, or null.
  (int, int)? _cell(Offset p, Size size) {
    if (p.dx < 0 || p.dy < 0 || p.dx >= size.width || p.dy >= size.height) {
      return null;
    }
    final row = (p.dy / (size.height / 7)).floor().clamp(0, 6);
    final h = (p.dx / (size.width / 24)).floor().clamp(0, 23);
    return (_gridDays[row], h);
  }

  void _done() {
    final name = _name.text.trim();
    if (name.isEmpty) {
      setState(() => _error = 'Give the schedule a name.');
      return;
    }
    Navigator.pop(
      context,
      RecordingTemplate(
        // Kept, so a renamed schedule keeps its cameras.
        id: widget.template?.id ?? '',
        name: name,
        windows: RecordingTemplate.windowsFor(_grid),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final on = StateColors.read(context).recording;
    final off = theme.colorScheme.surfaceContainerHighest;
    final hours = _grid.fold(0, (n, d) => n + d.where((h) => h).length);
    return AlertDialog(
      title: Text(
        widget.template == null ? 'Add recording schedule' : 'Change schedule',
      ),
      scrollable: true,
      content: SizedBox(
        width: 640,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            TextField(
              key: const ValueKey('template-name'),
              controller: _name,
              decoration: InputDecoration(
                labelText: 'Name',
                hintText: 'Office hours',
                errorText: _error,
              ),
            ),
            const SizedBox(height: 12),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                ActionChip(
                  label: const Text('All the time'),
                  onPressed: () =>
                      setState(() => _grid = _preset((_, _) => true)),
                ),
                ActionChip(
                  label: const Text('Office hours'),
                  onPressed: () => setState(
                    () => _grid = _preset(
                      (d, h) => d >= 1 && d <= 5 && h >= 8 && h < 18,
                    ),
                  ),
                ),
                ActionChip(
                  label: const Text('Nights and weekends'),
                  onPressed: () => setState(
                    () => _grid = _preset(
                      (d, h) => d == 0 || d == 6 || h < 8 || h >= 18,
                    ),
                  ),
                ),
                ActionChip(
                  label: const Text('Clear'),
                  onPressed: () =>
                      setState(() => _grid = _preset((_, _) => false)),
                ),
              ],
            ),
            const SizedBox(height: 12),
            Text(
              'Click or drag over the hours to record. Click a day to '
              'switch all of it.',
              style: theme.textTheme.bodySmall,
            ),
            const SizedBox(height: 8),
            Row(
              children: [
                const SizedBox(width: 44),
                Expanded(
                  child: Row(
                    children: [
                      for (final h in [0, 6, 12, 18])
                        Expanded(
                          child: Text(
                            '${h.toString().padLeft(2, '0')}:00',
                            style: theme.textTheme.labelSmall,
                          ),
                        ),
                    ],
                  ),
                ),
              ],
            ),
            SizedBox(
              height: 7 * 26,
              child: Row(
                children: [
                  SizedBox(
                    width: 44,
                    child: Column(
                      children: [
                        for (final d in _gridDays)
                          Expanded(
                            child: InkWell(
                              key: ValueKey('template-day-$d'),
                              onTap: () => setState(() {
                                final all = _grid[d].every((h) => h);
                                _grid[d] = List.filled(24, !all);
                              }),
                              child: Align(
                                alignment: Alignment.centerLeft,
                                child: Text(_dayLetters[d]),
                              ),
                            ),
                          ),
                      ],
                    ),
                  ),
                  Expanded(
                    child: LayoutBuilder(
                      builder: (context, box) {
                        final size = Size(box.maxWidth, box.maxHeight);
                        void start(Offset p) {
                          final c = _cell(p, size);
                          if (c == null) return;
                          _painting = !_grid[c.$1][c.$2];
                          _set(c.$1, c.$2, _painting!);
                        }

                        void move(Offset p) {
                          final c = _cell(p, size);
                          if (c == null || _painting == null) return;
                          _set(c.$1, c.$2, _painting!);
                        }

                        return GestureDetector(
                          key: const ValueKey('template-grid'),
                          behavior: HitTestBehavior.opaque,
                          onTapDown: (d) => start(d.localPosition),
                          onTapUp: (_) => _painting = null,
                          onPanStart: (d) => start(d.localPosition),
                          onPanUpdate: (d) => move(d.localPosition),
                          onPanEnd: (_) => _painting = null,
                          child: Column(
                            children: [
                              for (final d in _gridDays)
                                Expanded(
                                  child: Row(
                                    children: [
                                      for (var h = 0; h < 24; h++)
                                        Expanded(
                                          child: Container(
                                            margin: const EdgeInsets.all(1),
                                            decoration: BoxDecoration(
                                              color: _grid[d][h] ? on : off,
                                              borderRadius:
                                                  BorderRadius.circular(2),
                                            ),
                                          ),
                                        ),
                                    ],
                                  ),
                                ),
                            ],
                          ),
                        );
                      },
                    ),
                  ),
                ],
              ),
            ),
            const SizedBox(height: 8),
            Text(
              hours == 168
                  ? 'Records all the time'
                  : hours == 0
                  ? 'Never records'
                  : 'Records $hours hours a week',
              style: theme.textTheme.bodyMedium,
            ),
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(onPressed: _done, child: const Text('Done')),
      ],
    );
  }
}

/// The schedule every camera follows unless it picks another: record on
/// motion, all week. Lists the cameras on it and what each keeps, and
/// offers to put cameras that record all the time on motion recording.
class _DefaultScheduleCard extends StatelessWidget {
  const _DefaultScheduleCard({required this.cameras, required this.onApply});

  final List<Camera> cameras;
  final void Function(List<Camera> cameras) onApply;

  static final _allWeek = [for (var d = 0; d < 7; d++) List.filled(24, true)];

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final onDefault = [
      for (final c in cameras)
        if (c.recordTemplate.isEmpty && c.recordSchedule == null) c,
    ];
    final notOnMotion = [
      for (final c in cameras)
        if (!c.recordingOff &&
            (c.recordMode == RecordMode.continuous || !c.mainStreamOnly))
          c,
    ];
    return Card(
      key: const ValueKey('default-schedule'),
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Row(
              children: [
                const Icon(Icons.directions_run),
                const SizedBox(width: 12),
                Expanded(
                  child: Text(
                    'Default: record on motion, all week',
                    style: theme.textTheme.titleMedium,
                  ),
                ),
              ],
            ),
            const SizedBox(height: 8),
            Text(
              'Cameras record on motion unless they pick another schedule '
              'or mode in their settings. Only the main (full resolution) '
              'stream is kept, with ${RecordMode.defaultPre} seconds before '
              'and ${RecordMode.defaultPost} seconds after each motion, '
              'detection or alarm.',
              style: theme.textTheme.bodyMedium?.copyWith(
                color: theme.colorScheme.onSurfaceVariant,
              ),
            ),
            const SizedBox(height: 8),
            WeekStrip(grid: _allWeek),
            const SizedBox(height: 8),
            if (cameras.isEmpty)
              const Text('No cameras yet.')
            else ...[
              Text(
                onDefault.isEmpty
                    ? 'No camera uses it: each follows another schedule.'
                    : 'Cameras on it:',
                style: theme.textTheme.titleSmall,
              ),
              const SizedBox(height: 4),
              Wrap(
                spacing: 8,
                runSpacing: 4,
                children: [
                  for (final c in onDefault)
                    Chip(
                      key: ValueKey('default-camera-${c.id}'),
                      avatar: Icon(
                        c.recordingOff
                            ? Icons.videocam_off_outlined
                            : c.recordMode == RecordMode.continuous
                            ? Icons.fiber_manual_record
                            : Icons.directions_run,
                        size: 18,
                      ),
                      label: Text(
                        '${c.name}: ${c.recordingOff ? 'not recording' : RecordMode.label(c.recordMode).toLowerCase()}',
                      ),
                    ),
                ],
              ),
            ],
            if (notOnMotion.isNotEmpty) ...[
              const SizedBox(height: 12),
              Text(
                '${notOnMotion.length == 1 ? '1 camera records' : '${notOnMotion.length} cameras record'} '
                'all the time or both streams (added before motion '
                'recording was the default).',
                style: theme.textTheme.bodySmall,
              ),
              const SizedBox(height: 8),
              Align(
                alignment: Alignment.centerLeft,
                child: FilledButton.tonalIcon(
                  key: const ValueKey('record-all-on-motion'),
                  onPressed: () => onApply(notOnMotion),
                  icon: const Icon(Icons.directions_run),
                  label: Text(
                    notOnMotion.length == 1
                        ? 'Record it on motion'
                        : 'Record all ${notOnMotion.length} on motion',
                  ),
                ),
              ),
            ],
          ],
        ),
      ),
    );
  }
}
