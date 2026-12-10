import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../state/board.dart';

/// Builds the video for a camera stream; the app uses a WebRTC player.
/// [full] is true in the full-screen view.
typedef RecordingsOpener = void Function(
  BuildContext context,
  Camera camera,
  StreamPath stream,
);

typedef VideoBuilder = Widget Function(
  BuildContext context,
  StreamPath stream,
  bool full,
);

/// The camera wall: one tile per camera with its live state.
class CamerasScreen extends StatelessWidget {
  const CamerasScreen({
    super.key,
    required this.board,
    required this.user,
    required this.onLogout,
    this.videoBuilder,
    this.onRecordings,
    this.onAddCamera,
    this.onRemoveCamera,
  });

  final Board board;
  final User user;

  /// Opens a camera's recordings; null hides the button.
  final RecordingsOpener? onRecordings;

  /// Opens the add-camera page; shown to admins only.
  final void Function(BuildContext context)? onAddCamera;

  /// Removes a camera; offered to admins only.
  final Future<void> Function(Camera camera)? onRemoveCamera;
  final VoidCallback onLogout;

  /// Null shows a placeholder instead of video, as in tests.
  final VideoBuilder? videoBuilder;

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: board,
      builder: (context, _) => Scaffold(
        appBar: AppBar(
          title: const Text('Cameras'),
          actions: [
            Tooltip(
              message: board.live
                  ? 'Live updates on'
                  : 'Reconnecting for live updates',
              child: Icon(
                board.live ? Icons.sensors : Icons.sensors_off,
                size: 20,
              ),
            ),
            IconButton(
              tooltip: 'Refresh',
              icon: const Icon(Icons.refresh),
              onPressed: board.refresh,
            ),
            PopupMenuButton<String>(
              tooltip: user.username,
              icon: const Icon(Icons.account_circle),
              onSelected: (_) => onLogout(),
              itemBuilder: (_) => [
                PopupMenuItem(
                  enabled: false,
                  child: Text('${user.username} (${user.role})'),
                ),
                const PopupMenuItem(value: 'logout', child: Text('Log out')),
              ],
            ),
          ],
        ),
        body: _body(context),
        floatingActionButton: user.isAdmin && onAddCamera != null
            ? FloatingActionButton.extended(
                onPressed: () => onAddCamera!(context),
                icon: const Icon(Icons.add),
                label: const Text('Add camera'),
              )
            : null,
      ),
    );
  }

  Widget _body(BuildContext context) {
    if (board.loading) return const Center(child: CircularProgressIndicator());
    final tiles = board.tiles;
    if (board.error != null && tiles.isEmpty) {
      return Center(child: Text('Cannot load cameras: ${board.error}'));
    }
    if (tiles.isEmpty) {
      return const Center(
        child: Padding(
          padding: EdgeInsets.all(24),
          child: Text(
            'No cameras yet. An admin adds them on the server.',
            textAlign: TextAlign.center,
          ),
        ),
      );
    }
    return GridView.builder(
      padding: const EdgeInsets.all(12),
      gridDelegate: const SliverGridDelegateWithMaxCrossAxisExtent(
        maxCrossAxisExtent: 420,
        childAspectRatio: 4 / 3.3,
        mainAxisSpacing: 12,
        crossAxisSpacing: 12,
      ),
      itemCount: tiles.length,
      itemBuilder: (context, i) => _Tile(
        tiles[i],
        video: _video(
          context,
          board.media.tileStream(tiles[i].camera.id),
          false,
        ),
        onOpen: () => Navigator.of(context).push(
          MaterialPageRoute<void>(
            builder: (context) => CameraPage(
              board: board,
              cameraId: tiles[i].camera.id,
              videoBuilder: videoBuilder,
              onRecordings: onRecordings,
              onRemove: user.isAdmin ? onRemoveCamera : null,
            ),
          ),
        ),
      ),
    );
  }

  Widget? _video(BuildContext context, StreamPath? stream, bool full) =>
      stream == null || videoBuilder == null
      ? null
      : videoBuilder!(context, stream, full);
}

/// One camera, full size, at its best quality.
class CameraPage extends StatelessWidget {
  const CameraPage({
    super.key,
    required this.board,
    required this.cameraId,
    this.videoBuilder,
    this.onRecordings,
    this.onRemove,
  });

  final Board board;
  final int cameraId;
  final VideoBuilder? videoBuilder;
  final RecordingsOpener? onRecordings;
  final Future<void> Function(Camera camera)? onRemove;

  Future<void> _confirmRemove(BuildContext context, Camera cam) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Remove ${_name(cam)}?'),
        content: const Text(
          'The server stops recording this camera. Its recordings are kept '
          'until the retention period ends, then deleted.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Remove'),
          ),
        ],
      ),
    );
    if (ok != true || !context.mounted) return;
    try {
      await onRemove!(cam);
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
        final tile = board.tiles
            .where((t) => t.camera.id == cameraId)
            .firstOrNull;
        final stream = board.media.fullStream(cameraId);
        final cam = tile?.camera;
        return Scaffold(
          backgroundColor: Colors.black,
          appBar: AppBar(
            title: Text(cam == null ? 'Camera removed' : _name(cam)),
            actions: [
              if (cam != null && stream != null && onRecordings != null)
                TextButton.icon(
                  onPressed: () => onRecordings!(context, cam, stream),
                  icon: const Icon(Icons.history),
                  label: const Text('Recordings'),
                ),
              if (cam != null && onRemove != null)
                PopupMenuButton<String>(
                  tooltip: 'More',
                  onSelected: (_) => _confirmRemove(context, cam),
                  itemBuilder: (_) => const [
                    PopupMenuItem(
                      value: 'remove',
                      child: Text('Remove camera'),
                    ),
                  ],
                ),
              if (tile != null)
                Padding(
                  padding: const EdgeInsets.only(right: 16),
                  child: _StateBadges(tile),
                ),
            ],
          ),
          body: tile == null
              ? const Center(
                  child: Text(
                    'This camera was removed.',
                    style: TextStyle(color: Colors.white70),
                  ),
                )
              : stream == null || videoBuilder == null
              ? const _NoVideo()
              : Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Expanded(child: videoBuilder!(context, stream, true)),
                    Padding(
                      padding: const EdgeInsets.all(8),
                      child: Text(
                        '${stream.encoding} ${stream.width}x${stream.height}',
                        style: const TextStyle(
                          color: Colors.white54,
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

String _name(Camera cam) => cam.name.isEmpty ? 'Camera ${cam.id}' : cam.name;

class _NoVideo extends StatelessWidget {
  const _NoVideo();

  @override
  Widget build(BuildContext context) => const Center(
    child: Padding(
      padding: EdgeInsets.all(24),
      child: Text(
        'Video is not available: the server has no media service running, '
        'or this camera has no streams.',
        textAlign: TextAlign.center,
        style: TextStyle(color: Colors.white70),
      ),
    ),
  );
}

class _StateBadges extends StatelessWidget {
  const _StateBadges(this.tile);

  final CameraTile tile;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Wrap(
      spacing: 8,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: [
        _Badge(
          label: switch (tile.online) {
            true => 'Online',
            false => 'Offline',
            null => 'Status unknown',
          },
          color: switch (tile.online) {
            true => Colors.green,
            false => theme.colorScheme.error,
            null => Colors.grey,
          },
        ),
        if (tile.recording) const _Badge(label: 'Recording', color: Colors.red),
      ],
    );
  }
}

class _Tile extends StatelessWidget {
  const _Tile(this.tile, {this.video, required this.onOpen});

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
      child: InkWell(
        onTap: onOpen,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Expanded(
              child: ColoredBox(
                color: Colors.black,
                child: tile.online != false && video != null
                    ? video
                    : Center(
                        child: Icon(
                          tile.online == false
                              ? Icons.videocam_off
                              : Icons.videocam,
                          color: Colors.white38,
                          size: 40,
                        ),
                      ),
              ),
            ),
            Padding(
              padding: const EdgeInsets.fromLTRB(12, 10, 12, 12),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    cam.name.isEmpty ? 'Camera ${cam.id}' : cam.name,
                    style: theme.textTheme.titleMedium,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                  Text(
                    [
                      '${cam.manufacturer} ${cam.model}'.trim(),
                      if (best != null) best.summary,
                    ].where((s) => s.isNotEmpty).join(' · '),
                    style: theme.textTheme.bodySmall,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                  const SizedBox(height: 8),
                  _StateBadges(tile),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _Badge extends StatelessWidget {
  const _Badge({required this.label, required this.color});

  final String label;
  final Color color;

  @override
  Widget build(BuildContext context) => Row(
    mainAxisSize: MainAxisSize.min,
    children: [
      Icon(Icons.circle, size: 10, color: color),
      const SizedBox(width: 4),
      Text(label, style: Theme.of(context).textTheme.labelMedium),
    ],
  );
}
