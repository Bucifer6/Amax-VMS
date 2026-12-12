import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import 'camera_device.dart';
import '../state/board.dart';
import '../state/groups.dart';
import '../ui/theme.dart';
import '../ui/ptz.dart';
import '../ui/ptz_point.dart';
import '../ui/relays.dart';
import '../ui/schedule_editor.dart';
import '../ui/widgets.dart';
import '../ui/zones.dart';

/// Every camera as a card, for phones and narrow windows.
class CameraWall extends StatelessWidget {
  const CameraWall({
    super.key,
    required this.board,
    required this.user,
    required this.actions,
    this.query = '',
  });

  final Board board;
  final String query;
  final User user;
  final VmsActions actions;

  @override
  Widget build(BuildContext context) {
    final filter = query.trim().toLowerCase();
    final groups = groupTiles(
      board.tiles.where((tile) => tile.matchesSearch(filter)),
    );
    if (groups.isEmpty && filter.isNotEmpty) {
      return const EmptyState(icon: Icons.search, title: 'No cameras match');
    }
    final headed =
        groups.length > 1 ||
        (groups.isNotEmpty && groups.first.path.isNotEmpty);
    const grid = SliverGridDelegateWithMaxCrossAxisExtent(
      maxCrossAxisExtent: 420,
      childAspectRatio: 4 / 3.3,
      mainAxisSpacing: 16,
      crossAxisSpacing: 16,
    );
    Widget card(BuildContext context, CameraTile t) {
      final stream = board.media.tileStream(t.camera.id);
      return _Card(
        t,
        video: stream == null || actions.video == null
            ? null
            : actions.video!(context, stream, false),
        onOpen: () => openCamera(context, board, user, actions, t.camera.id),
      );
    }

    return CustomScrollView(
      slivers: [
        for (final g in groups) ...[
          if (headed)
            SliverPadding(
              padding: const EdgeInsets.fromLTRB(16, 16, 16, 0),
              sliver: SliverToBoxAdapter(
                child: Semantics(
                  header: true,
                  child: Text(
                    g.label,
                    style: Theme.of(context).textTheme.titleMedium,
                  ),
                ),
              ),
            ),
          SliverPadding(
            padding: const EdgeInsets.all(16),
            sliver: SliverGrid.builder(
              gridDelegate: grid,
              itemCount: g.tiles.length,
              itemBuilder: (context, i) => card(context, g.tiles[i]),
            ),
          ),
        ],
      ],
    );
  }
}

/// Opens one camera full size.
void openCamera(
  BuildContext context,
  Board board,
  User user,
  VmsActions actions,
  int cameraId,
) => Navigator.of(context).push(
  MaterialPageRoute<void>(
    builder: (context) => CameraPage(
      board: board,
      user: user,
      cameraId: cameraId,
      actions: actions,
    ),
  ),
);

class _Card extends StatelessWidget {
  const _Card(this.tile, {this.video, required this.onOpen});

  final CameraTile tile;
  final Widget? video;
  final VoidCallback onOpen;

  @override
  Widget build(BuildContext context) {
    final cam = tile.camera;
    final theme = Theme.of(context);
    final best = cam.streams.isEmpty ? null : cam.streams.first;
    return Card(
      clipBehavior: Clip.antiAlias,
      margin: EdgeInsets.zero,
      child: InkWell(
        onTap: onOpen,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Expanded(
              child: VideoTile(tile: tile, video: video, labels: false),
            ),
            Padding(
              padding: const EdgeInsets.all(16),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    tile.name,
                    style: theme.textTheme.titleMedium,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                  const SizedBox(height: 4),
                  Text(
                    [
                      '${cam.manufacturer} ${cam.model}'.trim(),
                      if (best != null) best.summary,
                    ].where((s) => s.isNotEmpty).join(' · '),
                    style: theme.textTheme.bodySmall?.copyWith(
                      color: theme.colorScheme.onSurfaceVariant,
                    ),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                  const SizedBox(height: 8),
                  StateRow(tile),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// A camera's state in words: alarm or motion, online or offline, recording.
class StateRow extends StatelessWidget {
  const StateRow(this.tile, {super.key});

  final CameraTile tile;

  @override
  Widget build(BuildContext context) => Wrap(
    spacing: 16,
    runSpacing: 4,
    crossAxisAlignment: WrapCrossAlignment.center,
    children: [
      StateLabel(tile.attention, count: tile.alarms),
      // Show online or offline too when an alarm or motion hides it.
      if (tile.attention == Attention.alarm ||
          tile.attention == Attention.motion)
        StateLabel(switch (tile.online) {
          true => Attention.normal,
          false => Attention.offline,
          null => Attention.unknown,
        }),
      if (tile.recording) const RecordingMark(),
    ],
  );
}

/// One camera, full size, at its best quality, with its alarms.
class CameraPage extends StatelessWidget {
  const CameraPage({
    super.key,
    required this.board,
    required this.user,
    required this.cameraId,
    this.actions = const VmsActions(),
  });

  final Board board;
  final User user;
  final int cameraId;
  final VmsActions actions;

  Future<void> _confirmRemove(BuildContext context, CameraTile tile) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Remove ${tile.name}?'),
        content: const Text(
          'The server stops recording this camera. Its recordings are kept '
          'until the retention period ends, then deleted.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Keep camera'),
          ),
          FilledButton(
            style: FilledButton.styleFrom(
              backgroundColor: Theme.of(context).colorScheme.error,
              foregroundColor: Theme.of(context).colorScheme.onError,
            ),
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Remove camera'),
          ),
        ],
      ),
    );
    if (ok != true || !context.mounted) return;
    try {
      await actions.removeCamera!(tile.camera);
      if (context.mounted) Navigator.of(context).pop();
    } catch (e) {
      if (context.mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text('Could not remove it: $e')));
      }
    }
  }

  Future<void> _edit(BuildContext context, CameraTile tile) async {
    var templates = const <String>[];
    try {
      templates = await actions.recordTemplates?.call() ?? const [];
    } catch (_) {
      // The dialog still works without schedules to pick.
    }
    if (!context.mounted) return;
    final saved = await showDialog<CameraEdit>(
      context: context,
      builder: (_) => EditCameraDialog(
        name: tile.camera.name,
        group: tile.camera.group,
        groups: groupPaths(board.tiles),
        recordingOff: tile.camera.recordingOff,
        mainStreamOnly: tile.camera.mainStreamOnly,
        retentionDays: tile.camera.retentionDays,
        keepAllDays: tile.camera.keepAllDays,
        recordSchedule: tile.camera.recordSchedule,
        analytics: tile.camera.analytics,
        objectDetection: board.media.objectDetection,
        picture: actions.snapshot == null
            ? null
            : () => actions.snapshot!(tile.camera),
        defaultRetentionDays: board.media.retentionDays,
        others: [
          for (final c in board.cameras)
            if (c.id != tile.camera.id) c,
        ],
        templates: templates,
        recordTemplate: tile.camera.recordTemplate,
        privacy: tile.camera.privacy,
      ),
    );
    if (saved == null || !context.mounted) return;
    try {
      await actions.editCamera!(tile.camera, saved);
    } catch (e) {
      if (context.mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text('Could not save it: $e')));
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: board,
      builder: (context, _) {
        final tile = board.tile(cameraId);
        final stream = board.media.fullStream(cameraId);
        final live = board.media.liveFull(cameraId);
        final waiting = board.unacknowledged
            .where((a) => a.cameraId == cameraId)
            .toList();
        final canRemove = user.isAdmin && actions.removeCamera != null;
        return Scaffold(
          backgroundColor: Colors.black,
          appBar: AppBar(
            title: Text(tile?.name ?? 'Camera removed'),
            actions: [
              if (tile != null)
                Padding(
                  padding: const EdgeInsets.only(right: 16),
                  child: StateRow(tile),
                ),
              if (tile != null && stream != null && actions.recordings != null)
                TextButton.icon(
                  onPressed: () =>
                      actions.recordings!(context, tile.camera, stream),
                  icon: const Icon(Icons.history),
                  label: const Text('Recordings'),
                ),
              if (tile != null && canRemove)
                PopupMenuButton<String>(
                  tooltip: 'More',
                  onSelected: (v) => switch (v) {
                    'edit' => _edit(context, tile),
                    'device' => showDialog<void>(
                      context: context,
                      builder: (_) => CameraDeviceDialog(
                        source: board.source as CameraDeviceSource,
                        camera: tile.camera,
                      ),
                    ),
                    _ => _confirmRemove(context, tile),
                  },
                  itemBuilder: (_) => [
                    if (actions.editCamera != null)
                      const PopupMenuItem(
                        value: 'edit',
                        child: Text('Camera settings'),
                      ),
                    if (board.source is CameraDeviceSource)
                      const PopupMenuItem(
                        value: 'device',
                        child: Text('Picture and streams'),
                      ),
                    const PopupMenuItem(
                      value: 'remove',
                      child: Text('Remove camera'),
                    ),
                  ],
                ),
            ],
          ),
          body: tile == null
              ? const _Dark('This camera was removed.')
              : Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    for (final a in waiting)
                      _AlarmBanner(
                        alarm: a,
                        canAck: user.canAcknowledge,
                        onAck: () => board.acknowledge(a),
                        onReplay: stream == null || actions.recordings == null
                            ? null
                            : () => actions.recordings!(
                                context,
                                tile.camera,
                                stream,
                                at: a.started,
                              ),
                      ),
                    Expanded(
                      child: live == null || actions.video == null
                          ? const _Dark(
                              'Video is not available: the server has no '
                              'media service running, or this camera has no '
                              'streams.',
                            )
                          : PtzVideo(
                              cameraId: cameraId,
                              source: user.canAcknowledge ? actions.ptz : null,
                              aspect: live.width > 0 && live.height > 0
                                  ? live.width / live.height
                                  : 16 / 9,
                              child: actions.video!(context, live, true),
                            ),
                    ),
                    if (user.canAcknowledge && actions.ptz != null)
                      PtzPanel(source: actions.ptz!, cameraId: cameraId),
                    if (user.canAcknowledge && actions.ptz != null)
                      RelayPanel(source: actions.ptz!, cameraId: cameraId),
                    if (live != null)
                      Padding(
                        padding: const EdgeInsets.all(8),
                        child: Text(
                          _streamLabel(live, stream),
                          style: const TextStyle(
                            color: Colors.white70,
                            fontSize: 12,
                          ),
                        ),
                      ),
                  ],
                ),
        );
      },
    );
  }
}

/// Asks for a camera's name and group; returns (name, group) on save.
class EditCameraDialog extends StatefulWidget {
  const EditCameraDialog({
    super.key,
    required this.name,
    required this.group,
    required this.groups,
    this.recordingOff = false,
    this.mainStreamOnly = false,
    this.retentionDays = 0,
    this.keepAllDays = 0,
    this.recordSchedule,
    this.analytics,
    this.picture,
    this.objectDetection = false,
    this.defaultRetentionDays = 0,
    this.others = const [],
    this.templates = const [],
    this.recordTemplate = '',
    this.privacy,
  });

  /// The camera's privacy zones; null when none.
  final Privacy? privacy;

  /// Names of the server's recording schedules.
  final List<String> templates;

  /// The schedule the camera records by; empty for its own setting.
  final String recordTemplate;

  /// Other cameras the settings can also be applied to.
  final List<Camera> others;

  /// Offers looking for people and vehicles, when the server can.
  final bool objectDetection;

  /// Records only in this window; null records all the time.
  final RuleSchedule? recordSchedule;

  /// The server's own analytics; null when off.
  final Analytics? analytics;

  /// Loads a still picture, for drawing zones.
  final Future<Uint8List> Function()? picture;

  final String name, group;
  final bool recordingOff;

  /// Records only the main stream, not the low one too.
  final bool mainStreamOnly;

  /// The camera's own retention; 0 uses [defaultRetentionDays], the
  /// server's.
  final int retentionDays, defaultRetentionDays;

  /// Days all video is kept before only events are; 0 keeps all of it.
  final int keepAllDays;

  /// Groups already in use, offered as the user types.
  final List<String> groups;

  @override
  State<EditCameraDialog> createState() => _EditCameraDialogState();
}

class _EditCameraDialogState extends State<EditCameraDialog> {
  late final _name = TextEditingController(text: widget.name);
  late String _group = widget.group;
  late bool _recording = !widget.recordingOff;
  late bool _mainOnly = widget.mainStreamOnly;
  late int _days = widget.retentionDays;
  late int _keepAll = widget.keepAllDays;
  late bool _scheduled = widget.recordSchedule != null;
  late String _template = widget.templates.contains(widget.recordTemplate)
      ? widget.recordTemplate
      : '';
  late RuleSchedule _schedule =
      widget.recordSchedule ??
      const RuleSchedule(days: [1, 2, 3, 4, 5], from: '18:00', to: '07:00');
  late bool _motion = widget.analytics?.motion ?? false;
  late bool _objects = widget.analytics?.objects ?? false;
  late int _sensitivity = widget.analytics?.sensitivity ?? 5;
  late List<Zone> _zones = widget.analytics?.zones ?? const [];
  Set<int> _copyTo = {};
  String? _error;

  Future<void> _pickOthers() async {
    final got = await showDialog<Set<int>>(
      context: context,
      builder: (_) =>
          ApplyToCamerasDialog(cameras: widget.others, chosen: _copyTo),
    );
    if (got != null) setState(() => _copyTo = got);
  }

  late List<Zone> _privacy = widget.privacy?.zones ?? const [];
  bool _privacyChanged = false;

  Future<void> _drawPrivacy() async {
    final got = await showDialog<List<Zone>>(
      context: context,
      builder: (_) =>
          ZoneEditorDialog(zones: _privacy, picture: widget.picture),
    );
    if (got != null) {
      setState(() {
        _privacy = got;
        _privacyChanged = true;
      });
    }
  }

  Future<void> _drawZones() async {
    final got = await showDialog<List<Zone>>(
      context: context,
      builder: (_) => ZoneEditorDialog(zones: _zones, picture: widget.picture),
    );
    if (got != null) setState(() => _zones = got);
  }

  static const _choices = [1, 3, 7, 14, 30, 60, 90, 180, 365];
  static const _keepAllChoices = [1, 2, 3, 7, 14, 30];

  @override
  void dispose() {
    _name.dispose();
    super.dispose();
  }

  void _save() {
    final name = _name.text.trim();
    final group = _group.split('/').map((p) => p.trim()).join('/').trim();
    if (name.isEmpty) {
      setState(() => _error = 'Give the camera a name.');
      return;
    }
    if (group.isNotEmpty && group.split('/').any((p) => p.isEmpty)) {
      setState(() => _error = 'Each part of the group needs a name.');
      return;
    }
    Navigator.pop(context, (
      name: name,
      group: group,
      recordingOff: !_recording,
      mainStreamOnly: _mainOnly,
      retentionDays: _days,
      keepAllDays: _keepAll,
      recordSchedule: _recording && _scheduled ? _schedule : null,
      recordTemplate: _recording ? _template : '',
      analytics: _motion || _objects
          ? Analytics(
              motion: _motion,
              sensitivity: _sensitivity,
              zones: _zones,
              objects: _objects,
            )
          : null,
      privacy: _privacyChanged ? _privacy : null,
      copyTo: _copyTo.isEmpty ? const <int>[] : (_copyTo.toList()..sort()),
    ));
  }

  String _privacyText() {
    final n = _privacy.length;
    if (n == 0) return 'Nothing hidden';
    final areas = n == 1 ? '1 area hidden' : '$n areas hidden';
    if (_privacyChanged) {
      return '$areas. Saving asks the camera to hide them in its video';
    }
    final p = widget.privacy;
    if (p != null && p.onCamera) {
      return '$areas by the camera: in live video, recordings and exports';
    }
    final why = p == null || p.error.isEmpty ? '' : ' (${p.error})';
    return '$areas in the app only: recordings and exports still show '
        'them$why';
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: const Text('Camera settings'),
    // Scrolls on short screens, such as a phone on its side.
    scrollable: true,
    content: SizedBox(
      width: 400,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          TextField(
            controller: _name,
            autofocus: true,
            style: const TextStyle(fontSize: 16),
            decoration: InputDecoration(labelText: 'Name', errorText: _error),
          ),
          const SizedBox(height: 16),
          Autocomplete<String>(
            initialValue: TextEditingValue(text: widget.group),
            optionsBuilder: (v) {
              final q = v.text.toLowerCase();
              return widget.groups.where(
                (g) => g.toLowerCase().contains(q) && g != v.text,
              );
            },
            onSelected: (g) => _group = g,
            fieldViewBuilder: (context, ctl, focus, onSubmit) => TextField(
              controller: ctl,
              focusNode: focus,
              onChanged: (v) => _group = v,
              style: const TextStyle(fontSize: 16),
              decoration: const InputDecoration(
                labelText: 'Group (optional)',
                helperText:
                    'Use / for areas within a site: Head office/Car park',
              ),
            ),
          ),
          const SizedBox(height: 8),
          SwitchListTile(
            contentPadding: EdgeInsets.zero,
            title: const Text('Record'),
            subtitle: Text(
              !_recording
                  ? 'Not recording; live video still works'
                  : _template.isNotEmpty
                  ? 'Recording by the schedule “$_template”'
                  : _scheduled
                  ? 'Recording ${describeSchedule(_schedule)}'
                  : 'Recording all the time',
            ),
            value: _recording,
            onChanged: (v) => setState(() => _recording = v),
          ),
          if (_recording && widget.templates.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(bottom: 8),
              child: DropdownButtonFormField<String>(
                key: const ValueKey('record-template'),
                initialValue: _template,
                isExpanded: true,
                decoration: const InputDecoration(
                  labelText: 'Recording schedule',
                ),
                items: [
                  const DropdownMenuItem(
                    value: '',
                    child: Text('Its own setting'),
                  ),
                  for (final t in widget.templates)
                    DropdownMenuItem(value: t, child: Text(t)),
                ],
                onChanged: (v) => setState(() => _template = v ?? ''),
              ),
            ),
          if (_recording)
            CheckboxListTile(
              key: const ValueKey('main-stream-only'),
              contentPadding: EdgeInsets.zero,
              controlAffinity: ListTileControlAffinity.leading,
              title: const Text('Record the main stream only'),
              subtitle: const Text(
                'Recordings stay at full resolution; the low stream for '
                'small live tiles is not kept too. Saves some disk',
              ),
              value: _mainOnly,
              onChanged: (v) => setState(() => _mainOnly = v ?? false),
            ),
          if (_recording && _template.isEmpty) ...[
            CheckboxListTile(
              contentPadding: EdgeInsets.zero,
              controlAffinity: ListTileControlAffinity.leading,
              title: const Text('Only at set times'),
              subtitle: const Text(
                'Outside them the camera does not record; live video still '
                'works',
              ),
              value: _scheduled,
              onChanged: (v) => setState(() => _scheduled = v ?? false),
            ),
            if (_scheduled)
              Padding(
                padding: const EdgeInsets.only(bottom: 16),
                child: ScheduleEditor(
                  schedule: _schedule,
                  onChanged: (v) => setState(() => _schedule = v),
                ),
              ),
          ],
          DropdownButtonFormField<int>(
            initialValue: _days,
            isExpanded: true,
            decoration: const InputDecoration(
              labelText: 'Keep recordings for',
              helperText: 'Bookmarked recordings are kept until the bookmark is removed',
              helperMaxLines: 2,
            ),
            items: [
              DropdownMenuItem(
                value: 0,
                child: Text(
                  widget.defaultRetentionDays > 0
                      ? 'Server default (${_daysText(widget.defaultRetentionDays)})'
                      : 'Server default',
                ),
              ),
              for (final d in {
                ..._choices,
                if (_days > 0) _days,
              }.toList()..sort())
                DropdownMenuItem(value: d, child: Text(_daysText(d))),
            ],
            onChanged: (v) => setState(() => _days = v ?? 0),
          ),
          const SizedBox(height: 16),
          DropdownButtonFormField<int>(
            key: const Key('keep-all'),
            initialValue: _keepAll,
            isExpanded: true,
            decoration: const InputDecoration(
              labelText: 'Keep all video',
              helperText:
                  'After this, only the minutes around alarms, motion, '
                  'detections and bookmarks are kept, which saves disk space',
              helperMaxLines: 3,
            ),
            items: [
              const DropdownMenuItem(
                value: 0,
                child: Text('For the whole time'),
              ),
              for (final d in {
                ..._keepAllChoices,
                if (_keepAll > 0) _keepAll,
              }.toList()..sort())
                DropdownMenuItem(
                  value: d,
                  child: Text('For ${_daysText(d)}, then only events'),
                ),
            ],
            onChanged: (v) => setState(() => _keepAll = v ?? 0),
          ),
          const SizedBox(height: 8),
          SwitchListTile(
            contentPadding: EdgeInsets.zero,
            title: const Text('Motion detection on the server'),
            subtitle: Text(
              _motion
                  ? 'Movement ${_zones.isEmpty ? 'anywhere in the picture' : 'in ${_zones.length == 1 ? '1 zone' : '${_zones.length} zones'}'} is a motion event'
                  : 'For cameras whose own motion detection is missing or '
                        'not good enough',
            ),
            value: _motion,
            onChanged: (v) => setState(() => _motion = v),
          ),
          if (widget.objectDetection || _objects)
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              title: const Text('Look for people and vehicles'),
              subtitle: const Text(
                'The server checks moving things with its own model and '
                'reports a person or vehicle event',
              ),
              value: _objects,
              onChanged: (v) => setState(() => _objects = v),
            ),
          if (_motion || _objects) ...[
            Row(
              children: [
                const Text('Sensitivity'),
                Expanded(
                  child: Slider(
                    value: _sensitivity.toDouble(),
                    min: 1,
                    max: 10,
                    divisions: 9,
                    label: '$_sensitivity',
                    semanticFormatterCallback: (v) =>
                        'Sensitivity ${v.round()} of 10',
                    onChanged: (v) => setState(() => _sensitivity = v.round()),
                  ),
                ),
                SizedBox(width: 24, child: Text('$_sensitivity')),
              ],
            ),
            Align(
              alignment: Alignment.centerLeft,
              child: OutlinedButton.icon(
                onPressed: _drawZones,
                icon: const Icon(Icons.pentagon_outlined),
                label: Text(_zones.isEmpty ? 'Draw zones' : 'Change zones'),
              ),
            ),
          ],
          const SizedBox(height: 8),
          ListTile(
            contentPadding: EdgeInsets.zero,
            leading: const Icon(Icons.visibility_off_outlined),
            title: const Text('Privacy zones'),
            subtitle: Text(_privacyText()),
            trailing: OutlinedButton(
              key: const ValueKey('privacy-zones'),
              onPressed: _drawPrivacy,
              child: Text(_privacy.isEmpty ? 'Hide areas' : 'Change'),
            ),
          ),
        ],
      ),
    ),
    actions: [
      if (widget.others.isNotEmpty)
        TextButton.icon(
          key: const ValueKey('apply-to-others'),
          onPressed: _pickOthers,
          icon: const Icon(Icons.copy_all_outlined),
          label: Text(
            _copyTo.isEmpty
                ? 'Also apply to…'
                : 'Also apply to ${_copyTo.length} '
                      '${_copyTo.length == 1 ? 'camera' : 'cameras'}',
          ),
        ),
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(onPressed: _save, child: const Text('Save camera')),
    ],
  );
}

/// Picks other cameras to copy a camera's recording and analytics
/// settings to.
class ApplyToCamerasDialog extends StatefulWidget {
  const ApplyToCamerasDialog({
    super.key,
    required this.cameras,
    this.chosen = const {},
  });

  final List<Camera> cameras;
  final Set<int> chosen;

  @override
  State<ApplyToCamerasDialog> createState() => _ApplyToCamerasDialogState();
}

class _ApplyToCamerasDialogState extends State<ApplyToCamerasDialog> {
  late final Set<int> _chosen = {...widget.chosen};
  String _q = '';

  String _label(Camera c) => c.name.isEmpty ? 'Camera ${c.id}' : c.name;

  @override
  Widget build(BuildContext context) {
    final q = _q.toLowerCase();
    final shown =
        [
          for (final c in widget.cameras)
            if (q.isEmpty ||
                _label(c).toLowerCase().contains(q) ||
                c.group.toLowerCase().contains(q))
              c,
        ]..sort(
          (a, b) => _label(a).toLowerCase().compareTo(_label(b).toLowerCase()),
        );
    final all = shown.isNotEmpty && shown.every((c) => _chosen.contains(c.id));
    return AlertDialog(
      title: const Text('Apply to other cameras'),
      content: SizedBox(
        width: 400,
        height: 420,
        child: Column(
          children: [
            const Text(
              'They get the same recording, retention, schedule and '
              'analytics settings. Each keeps its own name, group and zones.',
            ),
            const SizedBox(height: 12),
            TextField(
              decoration: const InputDecoration(
                prefixIcon: Icon(Icons.search),
                hintText: 'Find a camera',
              ),
              onChanged: (v) => setState(() => _q = v.trim()),
            ),
            CheckboxListTile(
              value: all,
              title: const Text('All shown'),
              controlAffinity: ListTileControlAffinity.leading,
              onChanged: shown.isEmpty
                  ? null
                  : (v) => setState(() {
                      for (final c in shown) {
                        v == true ? _chosen.add(c.id) : _chosen.remove(c.id);
                      }
                    }),
            ),
            const Divider(height: 1),
            Expanded(
              child: ListView(
                children: [
                  for (final c in shown)
                    CheckboxListTile(
                      key: ValueKey('apply-${c.id}'),
                      value: _chosen.contains(c.id),
                      title: Text(_label(c)),
                      subtitle: c.group.isEmpty ? null : Text(c.group),
                      controlAffinity: ListTileControlAffinity.leading,
                      onChanged: (v) => setState(
                        () => v == true
                            ? _chosen.add(c.id)
                            : _chosen.remove(c.id),
                      ),
                    ),
                ],
              ),
            ),
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          onPressed: () => Navigator.pop(context, _chosen),
          child: Text('Choose ${_chosen.length}'),
        ),
      ],
    );
  }
}

String _daysText(int d) => switch (d) {
  1 => '1 day',
  7 => '1 week',
  14 => '2 weeks',
  365 => '1 year',
  _ => '$d days',
};

/// "H264 2048x1536", or both streams when live video uses a different one
/// from the recording (an H.265 camera's H.264 copy, say).
String _streamLabel(StreamPath live, StreamPath? recorded) {
  String d(StreamPath s) => '${s.encoding} ${s.width}x${s.height}';
  if (recorded == null || recorded.path == live.path) return d(live);
  return 'Live ${d(live)}, recording ${d(recorded)}';
}

class _AlarmBanner extends StatelessWidget {
  const _AlarmBanner({
    required this.alarm,
    required this.canAck,
    required this.onAck,
    this.onReplay,
  });

  final Alarm alarm;
  final bool canAck;
  final Future<void> Function() onAck;
  final VoidCallback? onReplay;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final source = alarm.source.isEmpty ? '' : ' (${alarm.source})';
    return Material(
      color: scheme.errorContainer,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
        child: Row(
          children: [
            Icon(alarmKindIcon(alarm.kind), color: scheme.onErrorContainer),
            const SizedBox(width: 8),
            Expanded(
              child: Text(
                '${alarmKindLabel(alarm.kind)}$source at '
                '${formatWhen(context, alarm.started)}'
                '${alarm.active ? ', still active' : ''}',
                style: TextStyle(color: scheme.onErrorContainer),
              ),
            ),
            if (onReplay != null)
              TextButton(
                style: TextButton.styleFrom(
                  foregroundColor: scheme.onErrorContainer,
                ),
                onPressed: onReplay,
                child: const Text('Play recording'),
              ),
            if (canAck) ...[const SizedBox(width: 8), AckButton(onAck: onAck)],
          ],
        ),
      ),
    );
  }
}

class _Dark extends StatelessWidget {
  const _Dark(this.text);

  final String text;

  @override
  Widget build(BuildContext context) => Center(
    child: Padding(
      padding: const EdgeInsets.all(24),
      child: Text(
        text,
        textAlign: TextAlign.center,
        style: const TextStyle(color: Colors.white70),
      ),
    ),
  );
}
