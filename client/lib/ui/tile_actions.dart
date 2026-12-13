import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../state/board.dart';
import 'theme.dart';
import 'widgets.dart';

/// How long a tile's Record button can record for, in minutes.
const recordChoices = [5, 15, 30, 60, 240];

String recordChoiceLabel(int minutes) => minutes < 60
    ? '$minutes minutes'
    : minutes == 60
    ? '1 hour'
    : '${minutes ~/ 60} hours';

String _clock(DateTime t) =>
    '${t.hour.toString().padLeft(2, '0')}:${t.minute.toString().padLeft(2, '0')}';

Future<void> _run(
  BuildContext context,
  Future<void> Function() job,
  String done,
) async {
  final messenger = ScaffoldMessenger.of(context);
  try {
    await job();
    messenger.showSnackBar(SnackBar(content: Text(done)));
  } catch (e) {
    messenger.showSnackBar(SnackBar(content: Text(errorText(e))));
  }
}

/// Starts recording a camera for a chosen time, or stops it if it is
/// already recording on demand.
Future<void> toggleRecordNow(
  BuildContext context,
  Board board,
  CameraTile tile, {
  int? minutes,
}) async {
  if (tile.recordingUntil != null) {
    return _run(
      context,
      () => board.stopRecordNow(tile.camera.id),
      'Stopped recording ${tile.name}',
    );
  }
  final m = minutes ?? await _pickMinutes(context, tile);
  if (m == null || !context.mounted) return;
  return _run(
    context,
    () => board.recordNow(tile.camera.id, m),
    'Recording ${tile.name} for ${recordChoiceLabel(m)}',
  );
}

Future<int?> _pickMinutes(BuildContext context, CameraTile tile) =>
    showDialog<int>(
      context: context,
      builder: (context) => SimpleDialog(
        title: Text('Record ${tile.name}'),
        children: [
          const Padding(
            padding: EdgeInsets.fromLTRB(24, 0, 24, 8),
            child: Text(
              'Records whatever the camera\'s schedule says, then goes back '
              'to normal.',
            ),
          ),
          for (final m in recordChoices)
            SimpleDialogOption(
              onPressed: () => Navigator.pop(context, m),
              child: Text('For ${recordChoiceLabel(m)}'),
            ),
        ],
      ),
    );

/// The buttons on a live tile: record now and trigger an action. A double
/// click opens the camera full size.
class TileQuickActions extends StatelessWidget {
  const TileQuickActions({
    super.key,
    required this.board,
    required this.tile,
    required this.onOpen,
    this.onTrigger,
  });

  final Board board;
  final CameraTile tile;
  final VoidCallback onOpen;

  /// Lists the action buttons for this camera to run one; null hides it.
  final VoidCallback? onTrigger;

  @override
  Widget build(BuildContext context) {
    final until = tile.recordingUntil;
    final alarm = StateColors.read(context).alarm;
    Widget button(
      String tip,
      IconData icon,
      VoidCallback onTap, {
      Color? color,
    }) {
      final side = onVideoButtonSize(context, compact: true);
      return IconButton(
        tooltip: tip,
        style: onVideoButtonStyle,
        padding: EdgeInsets.zero,
        constraints: BoxConstraints.tightFor(width: side, height: side),
        iconSize: 20,
        color: color ?? Colors.white,
        onPressed: onTap,
        icon: Icon(icon),
      );
    }

    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        if (until != null)
          Padding(
            padding: const EdgeInsets.only(right: 2),
            child: Text(
              'REC till ${_clock(until)}',
              style: TextStyle(
                color: alarm,
                fontSize: 11,
                fontWeight: FontWeight.w700,
              ),
            ),
          ),
        button(
          until == null
              ? 'Record now'
              : 'Stop recording (until ${_clock(until)})',
          until == null
              ? Icons.fiber_manual_record_outlined
              : Icons.stop_circle,
          () => toggleRecordNow(context, board, tile),
          color: until == null ? Colors.white : alarm,
        ),
        if (onTrigger != null)
          button('Trigger action', Icons.touch_app_outlined, onTrigger!),
      ],
    );
  }
}
