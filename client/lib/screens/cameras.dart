import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../state/board.dart';

/// The camera wall: one tile per camera with its live state.
class CamerasScreen extends StatelessWidget {
  const CamerasScreen({
    super.key,
    required this.board,
    required this.user,
    required this.onLogout,
  });

  final Board board;
  final User user;
  final VoidCallback onLogout;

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
      itemBuilder: (context, i) => _Tile(tiles[i]),
    );
  }
}

class _Tile extends StatelessWidget {
  const _Tile(this.tile);

  final CameraTile tile;

  @override
  Widget build(BuildContext context) {
    final cam = tile.camera;
    final theme = Theme.of(context);
    final best = cam.streams.isEmpty ? null : cam.streams.first;
    return Card(
      clipBehavior: Clip.antiAlias,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Expanded(
            child: ColoredBox(
              color: Colors.black,
              child: Center(
                child: Icon(
                  tile.online == false ? Icons.videocam_off : Icons.videocam,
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
                Wrap(
                  spacing: 8,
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
                    if (tile.recording)
                      const _Badge(label: 'Recording', color: Colors.red),
                  ],
                ),
              ],
            ),
          ),
        ],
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
