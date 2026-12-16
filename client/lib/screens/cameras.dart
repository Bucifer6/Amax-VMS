import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import 'camera_settings.dart';
import 'camera_fields.dart';
import '../state/board.dart';
import '../state/groups.dart';
import '../ui/confirm_identity.dart';
import '../ui/theme.dart';
import '../ui/live_controls.dart';
import '../ui/widgets.dart';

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
  const StateRow(this.tile, {super.key, this.dotWord = true});

  final CameraTile tile;

  /// False leaves the recording dot's word to its tooltip, where room is
  /// short.
  final bool dotWord;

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
      // The recording dot; "Motion" is said once.
      if (tile.videoState != null)
        RecordingDot(
          tile,
          sayName: false,
          word:
              dotWord &&
              (tile.attention != Attention.motion ||
                  tile.videoState != VideoState.motion),
        ),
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
      final done = await withIdentity(context, (password, code) async {
        await actions.removeCamera!(
          tile.camera,
          password: password,
          code: code,
        );
        return true;
      }, action: 'Remove camera');
      if (done != null && context.mounted) Navigator.of(context).pop();
    } catch (e) {
      if (context.mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('Could not remove it: ${errorText(e)}')),
        );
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
                  // A phone's bar has room for the dot alone.
                  child: StateRow(
                    tile,
                    dotWord: MediaQuery.sizeOf(context).width >= 600,
                  ),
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
                    'edit' => openCameraSettings(
                      context,
                      board: board,
                      actions: actions,
                      cameraId: tile.camera.id,
                    ),
                    'device' => openCameraSettings(
                      context,
                      board: board,
                      actions: actions,
                      cameraId: tile.camera.id,
                      tab: CameraSettingsTab.image,
                    ),
                    _ => _confirmRemove(context, tile),
                  },
                  itemBuilder: (_) => [
                    const PopupMenuItem(
                      value: 'edit',
                      child: Text('Camera settings'),
                    ),
                    if (board.source is CameraDeviceSource)
                      const PopupMenuItem(
                        value: 'device',
                        child: Text('Image, rotation and streams'),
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
                      child: tile.mediaStopped
                          ? const MediaStoppedNote(detail: true)
                          : live == null || actions.video == null
                          ? const _Dark(
                              'Video is not available: the server has no '
                              'media service running, or this camera has no '
                              'streams.',
                            )
                          : LiveCameraVideo(
                              board: board,
                              cameraId: cameraId,
                              controls: user.canAcknowledge
                                  ? actions.ptz
                                  : null,
                              video: actions.video!(context, live, true),
                            ),
                    ),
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
  late final CameraDraft _draft = CameraDraft(
    name: widget.name,
    group: widget.group,
    groups: widget.groups,
    recordingOff: widget.recordingOff,
    mainStreamOnly: widget.mainStreamOnly,
    retentionDays: widget.retentionDays,
    keepAllDays: widget.keepAllDays,
    recordSchedule: widget.recordSchedule,
    analytics: widget.analytics,
    picture: widget.picture,
    objectDetection: widget.objectDetection,
    defaultRetentionDays: widget.defaultRetentionDays,
    others: widget.others,
    templates: widget.templates,
    recordTemplate: widget.recordTemplate,
    privacyBefore: widget.privacy,
  );

  @override
  void dispose() {
    _draft.dispose();
    super.dispose();
  }

  void _save() {
    final edit = _draft.toEdit();
    if (edit != null) Navigator.pop(context, edit);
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
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          CameraGeneralFields(
            draft: _draft,
            autofocus: true,
            showLocation: false,
          ),
          const SizedBox(height: 8),
          CameraRecordingFields(draft: _draft),
          const SizedBox(height: 8),
          CameraAnalyticsFields(draft: _draft),
          const SizedBox(height: 8),
          CameraPrivacyFields(draft: _draft),
        ],
      ),
    ),
    actions: [
      if (widget.others.isNotEmpty) ApplyToOthersButton(draft: _draft),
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
    this.title = 'Apply to other cameras',
    this.explain =
        'They get the same recording, retention, schedule and '
        'analytics settings. Each keeps its own name, group and zones.',
  });

  final List<Camera> cameras;
  final Set<int> chosen;
  final String title;

  /// What the other cameras get.
  final String explain;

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
      title: Text(widget.title),
      content: SizedBox(
        width: 400,
        height: 420,
        child: Column(
          children: [
            Text(widget.explain),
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
