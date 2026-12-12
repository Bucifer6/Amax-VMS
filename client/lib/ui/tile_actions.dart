import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../state/board.dart';
import 'theme.dart';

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

/// Asks for an optional note and raises an alarm on the camera.
Future<void> raiseAlarmOn(
  BuildContext context,
  Board board,
  CameraTile tile,
) async {
  final note = await showDialog<String>(
    context: context,
    builder: (_) => _RaiseAlarmDialog(name: tile.name),
  );
  if (note == null || !context.mounted) return;
  await _run(
    context,
    () => board.raiseAlarm(tile.camera.id, note: note),
    'Alarm raised on ${tile.name}',
  );
}

class _RaiseAlarmDialog extends StatefulWidget {
  const _RaiseAlarmDialog({required this.name});

  final String name;

  @override
  State<_RaiseAlarmDialog> createState() => _RaiseAlarmDialogState();
}

class _RaiseAlarmDialogState extends State<_RaiseAlarmDialog> {
  final _note = TextEditingController();

  @override
  void dispose() {
    _note.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    icon: const Icon(Icons.campaign),
    title: Text('Raise an alarm on ${widget.name}'),
    content: SizedBox(
      width: 380,
      child: TextField(
        controller: _note,
        autofocus: true,
        maxLength: 160,
        decoration: const InputDecoration(
          labelText: 'What is happening? (optional)',
        ),
        onSubmitted: (_) => Navigator.pop(context, _note.text),
      ),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton.icon(
        style: FilledButton.styleFrom(
          backgroundColor: StateColors.read(context).alarm,
          foregroundColor: Colors.white,
        ),
        onPressed: () => Navigator.pop(context, _note.text),
        icon: const Icon(Icons.campaign),
        label: const Text('Raise alarm'),
      ),
    ],
  );
}

/// The always-visible buttons on a live tile: record now, raise an alarm
/// and open full size.
class TileQuickActions extends StatelessWidget {
  const TileQuickActions({
    super.key,
    required this.board,
    required this.tile,
    required this.onOpen,
  });

  final Board board;
  final CameraTile tile;
  final VoidCallback onOpen;

  @override
  Widget build(BuildContext context) {
    final until = tile.recordingUntil;
    final alarm = StateColors.read(context).alarm;
    Widget button(
      String tip,
      IconData icon,
      VoidCallback onTap, {
      Color? color,
    }) => IconButton(
      tooltip: tip,
      visualDensity: VisualDensity.compact,
      padding: EdgeInsets.zero,
      constraints: const BoxConstraints.tightFor(width: 30, height: 30),
      iconSize: 18,
      color: color ?? Colors.white,
      onPressed: onTap,
      icon: Icon(icon),
    );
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
        button(
          'Raise an alarm',
          Icons.campaign_outlined,
          () => raiseAlarmOn(context, board, tile),
          color: AmaxBrand.gold,
        ),
        button('Open full size', Icons.open_in_full, onOpen),
      ],
    );
  }
}
