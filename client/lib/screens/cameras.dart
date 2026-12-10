import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../state/board.dart';
import '../ui/theme.dart';
import '../ui/ptz.dart';
import '../ui/widgets.dart';

/// Every camera as a card, for phones and narrow windows.
class CameraWall extends StatelessWidget {
  const CameraWall({
    super.key,
    required this.board,
    required this.user,
    required this.actions,
  });

  final Board board;
  final User user;
  final VmsActions actions;

  @override
  Widget build(BuildContext context) {
    final tiles = board.tiles;
    return GridView.builder(
      padding: const EdgeInsets.all(16),
      gridDelegate: const SliverGridDelegateWithMaxCrossAxisExtent(
        maxCrossAxisExtent: 420,
        childAspectRatio: 4 / 3.3,
        mainAxisSpacing: 16,
        crossAxisSpacing: 16,
      ),
      itemCount: tiles.length,
      itemBuilder: (context, i) {
        final t = tiles[i];
        final stream = board.media.tileStream(t.camera.id);
        return _Card(
          t,
          video: stream == null || actions.video == null
              ? null
              : actions.video!(context, stream, false),
          onOpen: () => openCamera(context, board, user, actions, t.camera.id),
        );
      },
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
                  onSelected: (_) => _confirmRemove(context, tile),
                  itemBuilder: (_) => const [
                    PopupMenuItem(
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
                          : actions.video!(context, live, true),
                    ),
                    if (user.canAcknowledge && actions.ptz != null)
                      PtzPanel(source: actions.ptz!, cameraId: cameraId),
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
