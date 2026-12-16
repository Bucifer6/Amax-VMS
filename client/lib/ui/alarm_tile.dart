import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../state/board.dart';
import '../state/views.dart';
import 'priority.dart';
import 'theme.dart';
import 'widgets.dart';

/// What an alarm is, in a few words: its kind and, when useful, its source.
String alarmTitle(Alarm? a) {
  if (a == null) return 'Alarm';
  final source = alarmSourceLabel(a.source);
  return [alarmKindLabel(a.kind), if (source.isNotEmpty) source].join(' · ');
}

/// Acknowledges an alarm shown on a tile or in a pop-up, saying how it went.
Future<void> acknowledgeTileAlarm(
  BuildContext context,
  Board board,
  TileAlarm t,
) async {
  final messenger = ScaffoldMessenger.of(context);
  final a =
      board.alarmById(t.alarmId) ??
      Alarm(id: t.alarmId, cameraId: t.cameraId, kind: '', started: t.at);
  try {
    await board.acknowledge(a);
    messenger.showSnackBar(
      SnackBar(content: Text('Acknowledged: ${alarmTitle(a)}')),
    );
  } catch (e) {
    messenger.showSnackBar(SnackBar(content: Text(errorText(e))));
  }
}

/// The small "Armed" sign on a tile that alarms go to.
class ArmedBadge extends StatelessWidget {
  const ArmedBadge({super.key, this.onDisarm});

  /// Disarms the tile; null shows the sign alone.
  final VoidCallback? onDisarm;

  @override
  Widget build(BuildContext context) => Tooltip(
    message: 'Armed: alarms come up on this tile',
    child: Material(
      color: Colors.black.withValues(alpha: 0.78),
      borderRadius: BorderRadius.circular(12),
      child: InkWell(
        borderRadius: BorderRadius.circular(12),
        onTap: onDisarm,
        child: const Padding(
          padding: EdgeInsets.symmetric(horizontal: 8, vertical: 3),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              Icon(
                Icons.notifications_active,
                size: 14,
                color: VideoColors.armed,
              ),
              SizedBox(width: 4),
              Text(
                'Armed',
                style: TextStyle(
                  color: Colors.white,
                  fontSize: 11,
                  fontWeight: FontWeight.w700,
                ),
              ),
            ],
          ),
        ),
      ),
    ),
  );
}

/// Laid over a tile showing an alarm: a red frame and a bar with what
/// happened, when, and an Acknowledge button.
class TileAlarmOverlay extends StatelessWidget {
  const TileAlarmOverlay({
    super.key,
    required this.board,
    required this.alarm,
    required this.canAcknowledge,
  });

  final Board board;
  final TileAlarm alarm;
  final bool canAcknowledge;

  @override
  Widget build(BuildContext context) {
    final red = StateColors.read(context).alarm;
    final a = board.alarmById(alarm.alarmId);
    return LayoutBuilder(
      builder: (context, box) {
        final roomy = box.maxWidth >= 260;
        return Stack(
          fit: StackFit.expand,
          children: [
            IgnorePointer(
              child: DecoratedBox(
                decoration: BoxDecoration(
                  border: Border.all(color: red, width: 4),
                  borderRadius: BorderRadius.circular(4),
                ),
              ),
            ),
            Positioned(
              left: 4,
              right: 4,
              bottom: 4,
              child: Material(
                color: red.withValues(alpha: 0.92),
                borderRadius: BorderRadius.circular(4),
                child: Padding(
                  padding: const EdgeInsets.fromLTRB(8, 4, 4, 4),
                  child: Row(
                    children: [
                      if (a != null && roomy) ...[
                        PriorityBadge(a.priority, dense: true),
                        const SizedBox(width: 6),
                      ] else ...[
                        const Icon(
                          Icons.warning,
                          color: Colors.white,
                          size: 18,
                        ),
                        const SizedBox(width: 6),
                      ],
                      Expanded(
                        child: Text(
                          roomy
                              ? '${alarmTitle(a)} · '
                                    '${formatWhen(context, a?.started ?? alarm.at)}'
                              : alarmTitle(a),
                          maxLines: 2,
                          overflow: TextOverflow.ellipsis,
                          style: const TextStyle(
                            color: Colors.white,
                            fontWeight: FontWeight.w700,
                            fontSize: 12,
                          ),
                        ),
                      ),
                      if (canAcknowledge)
                        roomy
                            ? FilledButton.icon(
                                style: FilledButton.styleFrom(
                                  backgroundColor: Colors.white,
                                  foregroundColor: red,
                                  visualDensity: compactDensity(context),
                                ),
                                onPressed: () =>
                                    acknowledgeTileAlarm(context, board, alarm),
                                icon: const Icon(Icons.check, size: 16),
                                label: const Text('Acknowledge'),
                              )
                            : IconButton(
                                tooltip: 'Acknowledge',
                                visualDensity: compactDensity(context),
                                color: Colors.white,
                                onPressed: () =>
                                    acknowledgeTileAlarm(context, board, alarm),
                                icon: const Icon(Icons.check_circle),
                              ),
                    ],
                  ),
                ),
              ),
            ),
          ],
        );
      },
    );
  }
}

/// The window a rule's alarm brings up: its message, the camera live
/// when [video] is given, and Acknowledge. While it shows, the board
/// counts the alarm as open, so its escalations don't sound again.
class AlarmPopupDialog extends StatefulWidget {
  const AlarmPopupDialog({
    super.key,
    required this.board,
    required this.popup,
    required this.canAcknowledge,
    this.video,
    this.onView,
  });

  final Board board;
  final AlarmPopup popup;
  final bool canAcknowledge;

  /// Live video of the alarm's camera; null leaves it out.
  final Widget? video;

  /// Opens the camera full size; null hides the button.
  final VoidCallback? onView;

  @override
  State<AlarmPopupDialog> createState() => _AlarmPopupDialogState();
}

class _AlarmPopupDialogState extends State<AlarmPopupDialog> {
  @override
  void initState() {
    super.initState();
    widget.board.openedAlarm(widget.popup.alarm.id);
  }

  @override
  void didUpdateWidget(AlarmPopupDialog old) {
    super.didUpdateWidget(old);
    if (old.board != widget.board ||
        old.popup.alarm.id != widget.popup.alarm.id) {
      old.board.closedAlarm(old.popup.alarm.id);
      widget.board.openedAlarm(widget.popup.alarm.id);
    }
  }

  @override
  void dispose() {
    widget.board.closedAlarm(widget.popup.alarm.id);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final board = widget.board;
    final popup = widget.popup;
    final canAcknowledge = widget.canAcknowledge;
    final video = widget.video;
    final onView = widget.onView;
    final red = StateColors.read(context).alarm;
    return ListenableBuilder(
      listenable: board,
      builder: (context, _) {
        final a = board.alarmById(popup.alarm.id) ?? popup.alarm;
        final camera = a.cameraId == 0
            ? ''
            : board.tile(a.cameraId)?.name ?? 'Camera ${a.cameraId}';
        final acked = a.acked != null;
        return AlertDialog(
          icon: Icon(Icons.warning_amber, color: red, size: 36),
          title: Text(
            [alarmTitle(a), if (camera.isNotEmpty) camera].join(' · '),
          ),
          content: SizedBox(
            width: 520,
            child: SingleChildScrollView(
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Align(
                    alignment: Alignment.centerLeft,
                    child: PriorityBadge(a.priority),
                  ),
                  const SizedBox(height: 8),
                  if (popup.message.isNotEmpty)
                    Text(
                      popup.message,
                      style: Theme.of(context).textTheme.titleLarge,
                    ),
                  const SizedBox(height: 8),
                  Text(
                    [
                      formatWhen(context, a.started),
                      if (popup.rule.isNotEmpty) 'Rule: ${popup.rule}',
                    ].join(' · '),
                    style: Theme.of(context).textTheme.bodySmall,
                  ),
                  if (video != null) ...[
                    const SizedBox(height: 12),
                    ClipRRect(
                      borderRadius: BorderRadius.circular(4),
                      child: AspectRatio(
                        aspectRatio: 16 / 9,
                        child: ColoredBox(color: Colors.black, child: video),
                      ),
                    ),
                  ],
                  if (acked) ...[
                    const SizedBox(height: 12),
                    Text(
                      a.autoAcknowledged
                          ? 'Acknowledged automatically'
                          : 'Acknowledged'
                                '${a.ackedBy.isEmpty ? '' : ' by ${a.ackedBy}'}',
                      style: TextStyle(
                        color: StateColors.read(context).normal,
                        fontWeight: FontWeight.w700,
                      ),
                    ),
                  ],
                ],
              ),
            ),
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(context),
              child: const Text('Close'),
            ),
            if (onView != null)
              TextButton(
                onPressed: () {
                  Navigator.pop(context);
                  onView();
                },
                child: const Text('View camera'),
              ),
            if (canAcknowledge && !acked)
              FilledButton.icon(
                style: FilledButton.styleFrom(
                  backgroundColor: red,
                  foregroundColor: Colors.white,
                ),
                onPressed: () async {
                  final nav = Navigator.of(context);
                  await acknowledgeTileAlarm(
                    context,
                    board,
                    TileAlarm(
                      alarmId: a.id,
                      cameraId: a.cameraId,
                      at: a.started,
                    ),
                  );
                  if (nav.canPop()) nav.pop();
                },
                icon: const Icon(Icons.check),
                label: const Text('Acknowledge'),
              ),
          ],
        );
      },
    );
  }
}
