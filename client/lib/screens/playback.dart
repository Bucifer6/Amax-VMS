import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:media_kit/media_kit.dart';
import 'package:media_kit_video/media_kit_video.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../state/timeline.dart';
import '../ui/theme.dart';
import '../video/playback_proxy.dart';

/// Recorded video for one camera: pick a day, see what was recorded, and
/// play from any moment.
class PlaybackPage extends StatefulWidget {
  const PlaybackPage({
    super.key,
    required this.client,
    required this.media,
    required this.stream,
    required this.title,
    this.startAt,
    this.loadAlarms,
  });

  final ApiClient client;
  final MediaInfo media;
  final StreamPath stream;
  final String title;

  /// Where to start playing, such as an alarm; null plays the latest.
  final DateTime? startAt;

  /// Loads this camera's alarms in a time range, to mark them on the
  /// timeline; null shows none.
  final Future<List<Alarm>> Function(DateTime from, DateTime to)? loadAlarms;

  @override
  State<PlaybackPage> createState() => _PlaybackPageState();
}

class _PlaybackPageState extends State<PlaybackPage> {
  late final Player _player = Player();
  late final VideoController _video = VideoController(_player);
  PlaybackProxy? _proxy;
  final _subs = <StreamSubscription<Object?>>[];

  late DateTime _day = widget.startAt ?? DateTime.now();
  late DateTime? _seek = widget.startAt;
  List<RecordingSpan> _spans = const [];
  List<Alarm> _alarms = const [];
  TimelineZoom _zoom = TimelineZoom.day;
  bool _loading = true;
  String? _error;

  /// The moment the current clip starts; the player's position adds to it.
  DateTime? _clipStart;
  Duration _clipLength = Duration.zero;
  Duration _position = Duration.zero;
  bool _playing = false;

  DateTime? get _now => _clipStart?.add(_position);

  @override
  void initState() {
    super.initState();
    _subs.add(
      _player.stream.position.listen((p) => setState(() => _position = p)),
    );
    _subs.add(
      _player.stream.playing.listen((p) => setState(() => _playing = p)),
    );
    _subs.add(
      _player.stream.completed.listen((done) {
        final start = _clipStart;
        if (done && start != null) _play(start.add(_clipLength));
      }),
    );
    PlaybackProxy.start(widget.client, widget.media.playbackPort).then((p) {
      if (!mounted) {
        p.close();
        return;
      }
      _proxy = p;
      _loadDay();
    });
  }

  @override
  void dispose() {
    for (final s in _subs) {
      s.cancel();
    }
    _player.dispose();
    _proxy?.close();
    super.dispose();
  }

  Future<void> _loadDay() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    final (from, to) = dayBounds(_day);
    try {
      final spans = await widget.client.recordings(
        widget.media.playbackPort,
        widget.stream.path,
        from,
        to,
      );
      var alarms = const <Alarm>[];
      try {
        alarms = await widget.loadAlarms?.call(from, to) ?? const [];
      } catch (_) {
        // Markers are a help; recordings still play without them.
      }
      if (!mounted) return;
      setState(() {
        _spans = spans;
        _alarms = alarms;
        _loading = false;
      });
      final seek = _seek;
      _seek = null;
      if (seek != null && spans.isNotEmpty) {
        // A little before the moment asked for, to see what led up to it.
        _play(seek.subtract(const Duration(seconds: 10)));
      } else if (spans.isNotEmpty) {
        // Start at the most recent recording of the day, a minute before its end.
        final last = spans.last;
        final t = last.end.subtract(const Duration(minutes: 1));
        _play(t.isBefore(last.start) ? last.start : t);
      } else {
        await _player.stop();
        setState(() => _clipStart = null);
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _loading = false;
          _error = e.toString();
        });
      }
    }
  }

  Future<void> _play(DateTime t) async {
    final proxy = _proxy;
    final from = playableFrom(_spans, t);
    if (proxy == null || from == null) {
      if (_spans.isNotEmpty && from == null) {
        _snack('Nothing was recorded after that time on this day.');
      }
      return;
    }
    final length = clipLength(_spans, from);
    if (length < const Duration(seconds: 1)) return;
    setState(() {
      _clipStart = from;
      _clipLength = length;
      _position = Duration.zero;
    });
    final url = widget.client.clipUrl(
      widget.media.playbackPort,
      widget.stream.path,
      from,
      length,
    );
    await _player.open(Media(proxy.local(url).toString()));
  }

  void _snack(String text) =>
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));

  Future<void> _pickDay() async {
    final today = DateTime.now();
    final keep = widget.media.retentionDays > 0
        ? widget.media.retentionDays
        : 365;
    final picked = await showDatePicker(
      context: context,
      initialDate: _day,
      firstDate: today.subtract(Duration(days: keep)),
      lastDate: today,
    );
    if (picked != null) {
      setState(() => _day = picked);
      _loadDay();
    }
  }

  void _shiftDay(int days) {
    final next = DateTime(_day.year, _day.month, _day.day + days);
    if (next.isAfter(DateTime.now())) return;
    setState(() => _day = next);
    _loadDay();
  }

  @override
  Widget build(BuildContext context) {
    final now = _now;
    final loc = MaterialLocalizations.of(context);
    return Scaffold(
      backgroundColor: Colors.black,
      appBar: AppBar(title: Text('${widget.title}: recordings')),
      body: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Expanded(
            child: Stack(
              fit: StackFit.expand,
              children: [
                Video(controller: _video, controls: NoVideoControls),
                if (_loading)
                  const Center(child: CircularProgressIndicator())
                else if (_error != null)
                  _Message(_error!)
                else if (_spans.isEmpty)
                  const _Message('Nothing was recorded on this day.'),
              ],
            ),
          ),
          Material(
            color: Theme.of(context).colorScheme.surface,
            child: Padding(
              padding: const EdgeInsets.fromLTRB(12, 8, 12, 12),
              child: Column(
                children: [
                  Row(
                    children: [
                      IconButton(
                        tooltip: 'Previous day',
                        icon: const Icon(Icons.chevron_left),
                        onPressed: () => _shiftDay(-1),
                      ),
                      TextButton(
                        onPressed: _pickDay,
                        child: Text(loc.formatMediumDate(_day)),
                      ),
                      IconButton(
                        tooltip: 'Next day',
                        icon: const Icon(Icons.chevron_right),
                        onPressed: () => _shiftDay(1),
                      ),
                      const Spacer(),
                      IconButton(
                        tooltip: 'Back 30 seconds',
                        icon: const Icon(Icons.replay_30),
                        onPressed: now == null
                            ? null
                            : () => _play(
                                now.subtract(const Duration(seconds: 30)),
                              ),
                      ),
                      IconButton.filled(
                        tooltip: _playing ? 'Pause' : 'Play',
                        icon: Icon(_playing ? Icons.pause : Icons.play_arrow),
                        onPressed: _clipStart == null
                            ? null
                            : _player.playOrPause,
                      ),
                      IconButton(
                        tooltip: 'Forward 30 seconds',
                        icon: const Icon(Icons.forward_30),
                        onPressed: now == null
                            ? null
                            : () => _play(now.add(const Duration(seconds: 30))),
                      ),
                      const Spacer(),
                      SizedBox(
                        width: 90,
                        child: Text(
                          now == null ? '--:--:--' : clock(now),
                          textAlign: TextAlign.end,
                          style: const TextStyle(
                            fontFeatures: [FontFeature.tabularFigures()],
                          ),
                        ),
                      ),
                    ],
                  ),
                  DayTimeline(
                    day: _day,
                    spans: _spans,
                    alarms: _alarms,
                    playhead: now,
                    zoom: _zoom,
                    onPick: _play,
                  ),
                  const SizedBox(height: 8),
                  SizedBox(
                    width: double.infinity,
                    child: Wrap(
                      alignment: WrapAlignment.spaceBetween,
                      crossAxisAlignment: WrapCrossAlignment.center,
                      runSpacing: 8,
                      children: [
                        Row(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            _Key(
                              color: Theme.of(context).colorScheme.primary,
                              label: 'Recorded',
                            ),
                            const SizedBox(width: 16),
                            _Key(
                              color: StateColors.read(context).alarm,
                              label: 'Alarm',
                            ),
                            const SizedBox(width: 16),
                            _Key(
                              color: StateColors.read(context).motion,
                              label: 'Motion',
                            ),
                          ],
                        ),
                        SegmentedButton<TimelineZoom>(
                          showSelectedIcon: false,
                          segments: [
                            for (final z in TimelineZoom.values)
                              ButtonSegment(value: z, label: Text(z.label)),
                          ],
                          selected: {_zoom},
                          onSelectionChanged: (s) =>
                              setState(() => _zoom = s.first),
                        ),
                      ],
                    ),
                  ),
                ],
              ),
            ),
          ),
        ],
      ),
    );
  }
}

class _Key extends StatelessWidget {
  const _Key({required this.color, required this.label});

  final Color color;
  final String label;

  @override
  Widget build(BuildContext context) => Row(
    mainAxisSize: MainAxisSize.min,
    children: [
      Container(
        width: 12,
        height: 12,
        decoration: BoxDecoration(
          color: color,
          borderRadius: BorderRadius.circular(2),
        ),
      ),
      const SizedBox(width: 4),
      Text(label, style: Theme.of(context).textTheme.labelSmall),
    ],
  );
}

class _Message extends StatelessWidget {
  const _Message(this.text);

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

/// A 24-hour bar showing recorded spans and the playhead. Tap or drag to
/// pick a time.
class DayTimeline extends StatelessWidget {
  const DayTimeline({
    super.key,
    required this.day,
    required this.spans,
    required this.onPick,
    this.alarms = const [],
    this.playhead,
    this.zoom = TimelineZoom.day,
  });

  final DateTime day;
  final List<RecordingSpan> spans;
  final List<Alarm> alarms;
  final DateTime? playhead;
  final TimelineZoom zoom;
  final ValueChanged<DateTime> onPick;

  @override
  Widget build(BuildContext context) {
    final (start, end) = timelineWindow(day, zoom.span, playhead);
    final colors = StateColors.read(context);
    final scheme = Theme.of(context).colorScheme;
    return LayoutBuilder(
      builder: (context, box) {
        void pick(double dx) {
          final f = (dx / box.maxWidth).clamp(0.0, 1.0);
          onPick(
            start.add(
              Duration(
                milliseconds: (end.difference(start).inMilliseconds * f)
                    .round(),
              ),
            ),
          );
        }

        return GestureDetector(
          behavior: HitTestBehavior.opaque,
          onTapUp: (d) => pick(d.localPosition.dx),
          child: Semantics(
            label:
                'Recordings timeline. ${spans.length} recorded periods, '
                '${alarms.length} alarms.',
            child: CustomPaint(
              size: Size(box.maxWidth, 46),
              painter: _TimelinePainter(
                start: start,
                end: end,
                spans: spans,
                alarms: alarms,
                playhead: playhead,
                labelEvery: zoom.labelEvery,
                alarm: colors.alarm,
                motion: colors.motion,
                track: scheme.surfaceContainerHighest,
                recorded: scheme.primary,
                head: scheme.error,
                text: scheme.onSurfaceVariant,
              ),
            ),
          ),
        );
      },
    );
  }
}

class _TimelinePainter extends CustomPainter {
  _TimelinePainter({
    required this.start,
    required this.end,
    required this.spans,
    required this.alarms,
    required this.playhead,
    required this.labelEvery,
    required this.alarm,
    required this.motion,
    required this.track,
    required this.recorded,
    required this.head,
    required this.text,
  });

  final DateTime start, end;
  final List<RecordingSpan> spans;
  final List<Alarm> alarms;
  final DateTime? playhead;
  final Duration labelEvery;
  final Color track, recorded, head, text, alarm, motion;

  @override
  void paint(Canvas canvas, Size size) {
    const barTop = 4.0, barHeight = 16.0;
    const laneTop = barTop + barHeight + 2, laneHeight = 6.0;
    final bar = RRect.fromRectAndRadius(
      Rect.fromLTWH(0, barTop, size.width, barHeight),
      const Radius.circular(4),
    );
    canvas.drawRRect(bar, Paint()..color = track);
    final fill = Paint()..color = recorded;
    canvas.save();
    canvas.clipRRect(bar);
    for (final s in spans) {
      final a = dayFraction(start, end, s.start) * size.width;
      final b = dayFraction(start, end, s.end) * size.width;
      canvas.drawRect(
        Rect.fromLTRB(a, barTop, b < a + 1 ? a + 1 : b, barTop + barHeight),
        fill,
      );
    }
    canvas.restore();
    // Alarms in a lane under the bar: motion first, so alarms that need
    // attention are drawn on top.
    for (final kind in const ['motion', 'other']) {
      final paint = Paint()..color = kind == 'motion' ? motion : alarm;
      for (final a in alarms) {
        if ((a.kind == 'motion') != (kind == 'motion')) continue;
        final from = a.started;
        final to = a.ended ?? DateTime.now();
        if (!to.isAfter(start) || !from.isBefore(end)) continue;
        final x0 = dayFraction(start, end, from) * size.width;
        final x1 = dayFraction(start, end, to) * size.width;
        canvas.drawRect(
          Rect.fromLTRB(
            x0,
            laneTop,
            x1 < x0 + 3 ? x0 + 3 : x1,
            laneTop + laneHeight,
          ),
          paint,
        );
      }
    }
    // Time labels.
    for (final t in timelineLabels(start, end, labelEvery)) {
      final x = dayFraction(start, end, t) * size.width;
      String two(int n) => '$n'.padLeft(2, '0');
      final label = labelEvery >= const Duration(hours: 1)
          ? two(t.hour == 0 && t.isAtSameMomentAs(end) ? 24 : t.hour)
          : '${two(t.hour)}:${two(t.minute)}';
      final tp = TextPainter(
        text: TextSpan(
          text: label,
          style: TextStyle(color: text, fontSize: 10),
        ),
        textDirection: TextDirection.ltr,
      )..layout();
      final dx = (x - tp.width / 2).clamp(0.0, size.width - tp.width);
      tp.paint(canvas, Offset(dx, laneTop + laneHeight + 2));
    }
    final p = playhead;
    if (p != null && !p.isBefore(start) && p.isBefore(end)) {
      final x = dayFraction(start, end, p) * size.width;
      canvas.drawRect(
        Rect.fromLTWH(x - 1, 0, 2, laneTop + laneHeight),
        Paint()..color = head,
      );
    }
  }

  @override
  bool shouldRepaint(_TimelinePainter old) =>
      old.spans != spans ||
      old.alarms != alarms ||
      old.playhead != playhead ||
      old.start != start ||
      old.end != end;
}
