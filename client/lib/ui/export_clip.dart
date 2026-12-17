import 'package:material_ui/material_ui.dart';

/// What Export a clip asks for: a camera and a stretch of its recording.
typedef ClipChoice = ({int cameraId, DateTime from, DateTime to});

/// How long an exported clip can be, in minutes, as the menu offers it.
const clipLengths = [1, 5, 10, 15, 30, 60, 120];

/// Export a clip from the main menu: pick a camera, a day, a start time
/// and a length. Pops a [ClipChoice]; the clip is then saved as from
/// Recordings, with its progress and SHA-256.
class ExportClipDialog extends StatefulWidget {
  const ExportClipDialog({
    super.key,
    required this.cameras,
    this.cameraId,
    this.now = DateTime.now,
  });

  /// The cameras whose recordings may be exported: (id, name).
  final List<(int, String)> cameras;

  /// The camera picked to begin with, such as the selected tile's.
  final int? cameraId;

  /// The time now, so the clip can't start in the future.
  final DateTime Function() now;

  @override
  State<ExportClipDialog> createState() => _ExportClipDialogState();
}

class _ExportClipDialogState extends State<ExportClipDialog> {
  late int? _camera = widget.cameras.any((c) => c.$1 == widget.cameraId)
      ? widget.cameraId
      : widget.cameras.firstOrNull?.$1;
  late DateTime _start = () {
    // Ten minutes ago, on the minute.
    final t = widget.now().subtract(const Duration(minutes: 10));
    return DateTime(t.year, t.month, t.day, t.hour, t.minute);
  }();
  int _minutes = 5;

  Future<void> _pickDay() async {
    final now = widget.now();
    final day = await showDatePicker(
      context: context,
      initialDate: _start,
      firstDate: now.subtract(const Duration(days: 3650)),
      lastDate: now,
      helpText: 'Day of the clip',
    );
    if (day == null) return;
    setState(
      () => _start = DateTime(
        day.year,
        day.month,
        day.day,
        _start.hour,
        _start.minute,
      ),
    );
  }

  Future<void> _pickTime() async {
    final time = await showTimePicker(
      context: context,
      initialTime: TimeOfDay.fromDateTime(_start),
      helpText: 'Start of the clip',
    );
    if (time == null) return;
    setState(
      () => _start = DateTime(
        _start.year,
        _start.month,
        _start.day,
        time.hour,
        time.minute,
      ),
    );
  }

  String _length(int m) => switch (m) {
    1 => '1 minute',
    60 => '1 hour',
    120 => '2 hours',
    _ => '$m minutes',
  };

  @override
  Widget build(BuildContext context) {
    final loc = MaterialLocalizations.of(context);
    final future = _start.isAfter(widget.now());
    final error = Theme.of(context).colorScheme.error;
    return AlertDialog(
      title: const Text('Export a clip'),
      content: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 420),
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              DropdownButtonFormField<int>(
                initialValue: _camera,
                isExpanded: true,
                decoration: const InputDecoration(labelText: 'Camera'),
                items: [
                  for (final (id, name) in widget.cameras)
                    DropdownMenuItem(
                      value: id,
                      child: Text(name, overflow: TextOverflow.ellipsis),
                    ),
                ],
                onChanged: (v) => setState(() => _camera = v),
              ),
              const SizedBox(height: 12),
              Wrap(
                spacing: 8,
                runSpacing: 8,
                children: [
                  OutlinedButton.icon(
                    onPressed: _pickDay,
                    icon: const Icon(Icons.calendar_today_outlined),
                    label: Text('Day: ${loc.formatMediumDate(_start)}'),
                  ),
                  OutlinedButton.icon(
                    onPressed: _pickTime,
                    icon: const Icon(Icons.schedule),
                    label: Text(
                      'Starts at '
                      '${loc.formatTimeOfDay(TimeOfDay.fromDateTime(_start), alwaysUse24HourFormat: MediaQuery.alwaysUse24HourFormatOf(context))}',
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 12),
              DropdownButtonFormField<int>(
                initialValue: _minutes,
                isExpanded: true,
                decoration: const InputDecoration(labelText: 'Length'),
                items: [
                  for (final m in clipLengths)
                    DropdownMenuItem(value: m, child: Text(_length(m))),
                ],
                onChanged: (v) => setState(() => _minutes = v ?? _minutes),
              ),
              if (future) ...[
                const SizedBox(height: 12),
                Row(
                  children: [
                    Icon(Icons.error_outline, color: error, size: 20),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Text(
                        'The start is in the future. Pick an earlier time.',
                        style: TextStyle(color: error),
                      ),
                    ),
                  ],
                ),
              ],
              const SizedBox(height: 12),
              const Text(
                'The clip is saved as a file with its SHA-256, so it can be '
                'checked later. Its timeline can also be picked in '
                'Recordings.',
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
        FilledButton.icon(
          onPressed: _camera == null || future
              ? null
              : () => Navigator.pop<ClipChoice>(context, (
                  cameraId: _camera!,
                  from: _start,
                  to: _start.add(Duration(minutes: _minutes)),
                )),
          icon: const Icon(Icons.download),
          label: const Text('Export'),
        ),
      ],
    );
  }
}
