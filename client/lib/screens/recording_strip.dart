import 'package:material_ui/material_ui.dart';

import '../api/activity.dart';
import '../api/client.dart';
import '../api/models.dart';
import '../state/timeline.dart';
import 'playback.dart';

/// Recording availability for the selected live tile, queried once per day or refresh.
class RecordingStrip extends StatefulWidget {
  const RecordingStrip({
    super.key,
    required this.stream,
    required this.load,
    required this.alarms,
    required this.onSeek,
    this.activity,
    this.recordMode = '',
  });
  final StreamPath stream;
  final Future<List<RecordingSpan>> Function(StreamPath, DateTime, DateTime)
  load;

  /// The camera's alarms as the app hears of them: today's activity
  /// grows with them, and they stand in for [activity] on older servers.
  final List<Alarm> alarms;
  final ValueChanged<DateTime> onSeek;

  /// Loads the motion, detections and alarms of a day; null, or a server
  /// without it, shows [alarms] only.
  final Future<CameraActivity> Function(DateTime from, DateTime to)? activity;

  /// The camera's recording mode ([Camera.recordMode]), for the key.
  final String recordMode;

  @override
  State<RecordingStrip> createState() => _RecordingStripState();
}

class _RecordingStripState extends State<RecordingStrip> {
  DateTime day = DateTime.now();
  late Future<List<RecordingSpan>> spans = _load();

  /// The day's activity, once loaded.
  CameraActivity _activity = const CameraActivity();
  int _run = 0;
  final _timeline = TimelineCache();

  Future<List<RecordingSpan>> _load() {
    final (from, to) = dayBounds(day);
    _loadActivity(from, to);
    return widget.load(widget.stream, from, to);
  }

  Future<void> _loadActivity(DateTime from, DateTime to) async {
    final run = ++_run;
    _activity = const CameraActivity();
    final activity = await loadTimelineActivity(
      from,
      to,
      activity: widget.activity,
      recordMode: widget.recordMode,
    );
    if (mounted && run == _run) setState(() => _activity = activity);
  }

  @override
  void didUpdateWidget(RecordingStrip old) {
    super.didUpdateWidget(old);
    // Another camera: two servers can both have a "cam1_hi", so the path
    // alone doesn't tell them apart.
    if (old.stream.cameraId != widget.stream.cameraId ||
        old.stream.path != widget.stream.path) {
      spans = _load();
    }
  }

  void _changeDay(DateTime date) => setState(() {
    day = date;
    spans = _load();
  });

  Future<void> _pickDay() async {
    final result = await showDatePicker(
      context: context,
      initialDate: day,
      firstDate: DateTime(2000),
      lastDate: DateTime.now(),
    );
    if (mounted && result != null) _changeDay(result);
  }

  @override
  Widget build(BuildContext context) {
    final label = MaterialLocalizations.of(context).formatMediumDate(day);
    final (from, to) = dayBounds(day);
    return Material(
      color: Theme.of(context).colorScheme.surfaceContainerLow,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(12, 0, 12, 6),
        child: FutureBuilder<List<RecordingSpan>>(
          future: spans,
          builder: (context, snapshot) {
            final ready = snapshot.connectionState == ConnectionState.done;
            final periods = ready
                ? snapshot.data ?? const <RecordingSpan>[]
                : const <RecordingSpan>[];
            TimelineModel model() => _timeline.model(
              from: from,
              to: to,
              recordings: periods,
              activity: _activity,
              live: widget.alarms,
            );
            return Column(
              children: [
                // Wraps onto two lines in a narrow window or with large
                // text.
                Wrap(
                  alignment: WrapAlignment.spaceBetween,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        const Icon(Icons.video_library_outlined, size: 15),
                        const SizedBox(width: 6),
                        Flexible(
                          child: ready && snapshot.hasError
                              // Why, for whoever points at it.
                              ? Tooltip(
                                  message: errorText(snapshot.error!),
                                  child: Text(
                                    'Recording history unavailable',
                                    style: Theme.of(context)
                                        .textTheme
                                        .labelMedium,
                                  ),
                                )
                              : Text(
                                  !ready
                                      ? 'Loading recordings…'
                                      : periods.isEmpty
                                      ? 'No recordings on this day'
                                      : 'Recorded footage',
                                  style: Theme.of(context)
                                      .textTheme
                                      .labelMedium,
                                ),
                        ),
                      ],
                    ),
                    Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Flexible(
                          child: TextButton.icon(
                            onPressed: _pickDay,
                            icon: const Icon(Icons.calendar_today, size: 15),
                            label: Text(label),
                          ),
                        ),
                        IconButton(
                          tooltip: 'What the timeline shows',
                          onPressed: () => showTimelineKey(
                            context,
                            model(),
                            onRetry: () => _changeDay(day),
                          ),
                          icon: const Icon(Icons.info_outline, size: 16),
                        ),
                        IconButton(
                          tooltip: 'Refresh recording history',
                          onPressed: () => _changeDay(day),
                          icon: const Icon(Icons.refresh, size: 16),
                        ),
                      ],
                    ),
                  ],
                ),
                DayTimeline(
                  day: day,
                  spans: periods,
                  activity: _activity,
                  live: widget.alarms,
                  cache: _timeline,
                  onPick: (at) {
                    if (!ready || snapshot.hasError) return;
                    final start = playableFrom(periods, at);
                    if (start != null) {
                      widget.onSeek(start);
                    } else {
                      ScaffoldMessenger.of(context).showSnackBar(
                        const SnackBar(
                          content: Text(
                            'No recorded footage after that time on this day.',
                          ),
                        ),
                      );
                    }
                  },
                ),
              ],
            );
          },
        ),
      ),
    );
  }
}
