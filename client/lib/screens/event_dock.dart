import 'package:material_ui/material_ui.dart';

import '../state/board.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';

/// The operator's event queue stays visible beside live and recorded video.
class EventDock extends StatefulWidget {
  const EventDock({
    super.key,
    required this.board,
    required this.actions,
    required this.openAlarms,
    required this.close,
  });
  final Board board;
  final VmsActions actions;
  final VoidCallback openAlarms;
  final VoidCallback close;

  @override
  State<EventDock> createState() => _EventDockState();
}

class _EventDockState extends State<EventDock> {
  bool waitingOnly = false;

  @override
  Widget build(BuildContext context) {
    final board = widget.board;
    final theme = Theme.of(context);
    final events = waitingOnly ? board.unacknowledged : board.alarms;
    return Material(
      color: theme.colorScheme.surfaceContainerLow,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(12, 4, 0, 0),
            child: Row(
              children: [
                const Icon(Icons.notifications_active_outlined, size: 18),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    'Event monitor',
                    style: theme.textTheme.titleSmall,
                  ),
                ),
                IconButton(
                  tooltip: 'Close event monitor',
                  icon: const Icon(Icons.close, size: 16),
                  onPressed: widget.close,
                ),
              ],
            ),
          ),
          Padding(
            padding: const EdgeInsets.fromLTRB(10, 4, 10, 8),
            child: SegmentedButton<bool>(
              showSelectedIcon: false,
              segments: const [
                ButtonSegment(value: false, label: Text('Recent')),
                ButtonSegment(value: true, label: Text('Waiting')),
              ],
              selected: {waitingOnly},
              onSelectionChanged: (v) => setState(() => waitingOnly = v.first),
            ),
          ),
          const Divider(height: 1),
          Expanded(
            child: events.isEmpty
                ? Center(
                    child: Text(
                      waitingOnly ? 'No waiting alarms' : 'No recent events',
                    ),
                  )
                : ListView.separated(
                    itemCount: events.length,
                    separatorBuilder: (_, _) => const Divider(height: 1),
                    itemBuilder: (context, index) {
                      final event = events[index];
                      final tile = board.tile(event.cameraId);
                      final stream = board.media.fullStream(event.cameraId);
                      final review = widget.actions.recordings;
                      final label = alarmKindLabel(event.kind);
                      return ListTile(
                        dense: true,
                        leading: Icon(
                          alarmKindIcon(event.kind),
                          size: 18,
                          color: event.needsAck
                              ? StateColors.read(context).alarm
                              : theme.colorScheme.onSurfaceVariant,
                        ),
                        title: Text(label, style: theme.textTheme.labelLarge),
                        subtitle: Text(
                          '${tile?.name ?? 'Camera ${event.cameraId}'}\n${formatWhen(context, event.started)}',
                        ),
                        isThreeLine: true,
                        trailing: const Icon(Icons.play_arrow, size: 16),
                        enabled:
                            tile != null && stream != null && review != null,
                        onTap: tile == null || stream == null || review == null
                            ? null
                            : () => review(
                                context,
                                tile.camera,
                                stream,
                                at: event.started,
                              ),
                      );
                    },
                  ),
          ),
          const Divider(height: 1),
          TextButton.icon(
            onPressed: widget.openAlarms,
            icon: const Icon(Icons.open_in_new, size: 16),
            label: const Text('Open alarm queue'),
          ),
        ],
      ),
    );
  }
}
