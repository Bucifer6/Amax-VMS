import 'package:flutter/services.dart' show LogicalKeyboardKey;
import 'package:material_ui/material_ui.dart';
import 'package:media_kit/media_kit.dart';
import 'package:media_kit_video/media_kit_video.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../state/board.dart';
import '../state/timeline.dart';
import '../ui/privacy.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import '../video/playback_proxy.dart';
import '../video/seen.dart' show PauseWhenHidden;

/// How much of the recording before an event its replay shows, and how
/// much after it starts: 30 seconds in all.
const replayBefore = Duration(seconds: 10);
const replayAfter = Duration(seconds: 20);

/// The part of the recording an event that started at [start] replays:
/// from [replayBefore] before it to [replayAfter] after, but never past
/// [now], for an event that has only just started.
(DateTime, DateTime) replayWindow(DateTime start, DateTime now) {
  final from = start.subtract(replayBefore);
  var to = start.add(replayAfter);
  if (to.isAfter(now)) to = now;
  if (to.isBefore(from)) to = from;
  return (from, to);
}

/// What of [from] to [to] the recorded [spans] can play in one go: from
/// the first moment recorded to the end of that recording or [to],
/// whichever is first. Recordings less than a second apart play as one.
/// Null when less than a second of it was recorded.
(DateTime, Duration)? replayClip(
  List<RecordingSpan> spans,
  DateTime from,
  DateTime to,
) {
  final joined = <RecordingSpan>[];
  for (final s in [...spans]..sort((a, b) => a.start.compareTo(b.start))) {
    final last = joined.lastOrNull;
    if (last != null &&
        !s.start.isAfter(last.end.add(const Duration(seconds: 1)))) {
      final end = s.end.isAfter(last.end) ? s.end : last.end;
      joined[joined.length - 1] = RecordingSpan(
        last.start,
        end.difference(last.start),
      );
    } else {
      joined.add(s);
    }
  }
  final start = playableFrom(joined, from);
  if (start == null || !start.isBefore(to)) return null;
  final length = clipLength(joined, start, max: to.difference(start));
  if (length < const Duration(seconds: 1)) return null;
  return (start, length);
}

/// Words for an event, for headings and screen readers: "Person, Gate,
/// 14:02:10".
String eventWords(Board board, Alarm a) => [
  alarmKindLabel(a.kind),
  eventPlace(board, a),
  eventTime(a.started),
].where((s) => s.isNotEmpty).join(', ');

/// Where an event happened: its camera's name, or for one not from a
/// camera, its source.
String eventPlace(Board board, Alarm a) => a.cameraId == 0
    ? alarmSourceLabel(a.source)
    : board.tile(a.cameraId)?.name ?? 'Camera ${a.cameraId}';

/// When an event started, with seconds: "14:02:10" today, else
/// "14 Dec, 14:02:10".
String eventTime(DateTime t, {DateTime? now}) {
  final l = t.toLocal();
  final n = (now ?? DateTime.now()).toLocal();
  final today = l.year == n.year && l.month == n.month && l.day == n.day;
  if (today) return clock(l);
  const months = [
    'Jan',
    'Feb',
    'Mar',
    'Apr',
    'May',
    'Jun',
    'Jul',
    'Aug',
    'Sep',
    'Oct',
    'Nov',
    'Dec',
  ];
  return '${l.day} ${months[l.month - 1]}, ${clock(l)}';
}

/// Whether [a] has a recording to replay: it is from a camera the board
/// knows, with a stream that records.
bool canReplay(Board board, Alarm a) =>
    a.cameraId != 0 &&
    board.tile(a.cameraId) != null &&
    board.media.fullStream(a.cameraId) != null;

/// Opens the 30 second replay of [alarm]: its recording from 10 seconds
/// before it started to 20 seconds after, with Replay, Open in playback
/// and Export clip. Close or Esc closes it.
Future<void> showEventReplay(
  BuildContext context, {
  required Board board,
  required VmsActions actions,
  required Alarm alarm,
  DateTime Function() now = DateTime.now,
}) async {
  final tile = board.tile(alarm.cameraId);
  final stream = board.media.fullStream(alarm.cameraId);
  if (tile == null || stream == null) return;
  // Open in playback goes from the page the replay was opened on, so on
  // a wide screen it opens in the Live page's review, as elsewhere.
  final opener = actions.recordings;
  final open = await showDialog<bool>(
    context: context,
    builder: (_) => EventReplayDialog(
      board: board,
      actions: actions,
      alarm: alarm,
      camera: tile.camera,
      stream: stream,
      now: now,
    ),
  );
  if (open == true && opener != null && context.mounted) {
    opener(context, tile.camera, stream, at: alarm.started);
  }
}

/// The replay itself. Pops true to open the recording in playback.
class EventReplayDialog extends StatefulWidget {
  const EventReplayDialog({
    super.key,
    required this.board,
    required this.actions,
    required this.alarm,
    required this.camera,
    required this.stream,
    this.now = DateTime.now,
  });

  final Board board;
  final VmsActions actions;
  final Alarm alarm;
  final Camera camera;
  final StreamPath stream;
  final DateTime Function() now;

  @override
  State<EventReplayDialog> createState() => _EventReplayDialogState();
}

class _EventReplayDialogState extends State<EventReplayDialog> {
  late (DateTime, DateTime) _window;

  /// What of the window plays; null when nothing in it was recorded.
  (DateTime, Duration)? _clip;
  bool _loading = true;
  String? _error;

  /// Goes up with each replay, so the player starts again.
  int _plays = 0;
  int _run = 0;

  @override
  void initState() {
    super.initState();
    _window = replayWindow(widget.alarm.started, widget.now());
    _load();
  }

  /// Plays it again from the start, up to now for an event that has only
  /// just started.
  void _replay() {
    setState(() {
      _window = replayWindow(widget.alarm.started, widget.now());
      _loading = true;
      _error = null;
    });
    _load();
  }

  Future<void> _load() async {
    final run = ++_run;
    final (from, to) = _window;
    final spans = widget.actions.recordedSpans;
    (DateTime, Duration)? clip;
    String? error;
    try {
      // Without a way to list recordings (as in tests), the whole window
      // is played.
      clip = spans == null
          ? (to.difference(from) < const Duration(seconds: 1)
                ? null
                : (from, to.difference(from)))
          : replayClip(await spans(widget.stream, from, to), from, to);
    } catch (e) {
      error = errorText(e);
    }
    if (!mounted || run != _run) return;
    setState(() {
      _clip = clip;
      _error = error;
      _loading = false;
      _plays++;
    });
  }

  Widget _video(BuildContext context) {
    if (_loading) {
      return const Center(
        child: CircularProgressIndicator(color: VideoColors.text),
      );
    }
    final (from, to) = _window;
    final error = _error;
    final clip = _clip;
    if (error != null || clip == null) {
      return Center(
        child: Padding(
          padding: const EdgeInsets.all(Space.lg),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Icon(
                error != null ? Icons.cloud_off : Icons.videocam_off_outlined,
                color: VideoColors.text,
              ),
              const SizedBox(height: Space.sm),
              Text(
                error != null
                    ? 'Could not find the recording: $error'
                    : 'Nothing was recorded from ${clock(from)} to '
                          '${clock(to)}.',
                textAlign: TextAlign.center,
                style: const TextStyle(color: VideoColors.text),
              ),
            ],
          ),
        ),
      );
    }
    final (start, length) = clip;
    final player = widget.actions.clipPlayer;
    return KeyedSubtree(
      key: ValueKey('replay-$_plays'),
      child: player == null
          ? Center(
              child: Text(
                'Playing ${clock(start)} to ${clock(start.add(length))}',
                style: const TextStyle(color: VideoColors.text),
              ),
            )
          : player(widget.camera, widget.stream, start, length),
    );
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final a = widget.alarm;
    final (from, to) = _window;
    final clipped = to.isBefore(a.started.add(replayAfter));
    final export = widget.actions.exportClip;
    final recorded = !_loading && _clip != null;
    final muted = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    return CallbackShortcuts(
      bindings: {
        const SingleActivator(LogicalKeyboardKey.escape): () =>
            Navigator.of(context).pop(),
      },
      child: AlertDialog(
        title: Row(
          children: [
            Icon(alarmKindIcon(a.kind)),
            const SizedBox(width: Space.iconGap),
            Expanded(
              child: Text(
                '${alarmKindLabel(a.kind)}: ${eventPlace(widget.board, a)}',
              ),
            ),
          ],
        ),
        content: SizedBox(
          width: 640,
          child: SingleChildScrollView(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Semantics(
                  label: recorded
                      ? 'Replay of ${eventWords(widget.board, a)}'
                      : null,
                  child: ClipRRect(
                    borderRadius: BorderRadius.circular(Corners.tile),
                    child: AspectRatio(
                      aspectRatio: 16 / 9,
                      child: ColoredBox(
                        color: Colors.black,
                        child: _video(context),
                      ),
                    ),
                  ),
                ),
                const SizedBox(height: Space.sm),
                Text(
                  'Started ${eventTime(a.started, now: widget.now())}. Plays '
                  '${clock(from)} to ${clock(to)}, from 10 seconds before '
                  '${clipped ? 'until now' : 'to 20 seconds after'}.',
                  style: muted,
                ),
              ],
            ),
          ),
        ),
        actions: [
          TextButton.icon(
            onPressed: _loading ? null : _replay,
            icon: const Icon(Icons.replay),
            label: const Text('Replay'),
          ),
          if (widget.actions.recordings != null)
            TextButton.icon(
              onPressed: () => Navigator.of(context).pop(true),
              icon: const Icon(Icons.history),
              label: const Text('Open in playback'),
            ),
          if (export != null)
            TextButton.icon(
              onPressed: recorded
                  ? () =>
                        export(context, widget.camera, widget.stream, from, to)
                  : null,
              icon: const Icon(Icons.download),
              label: const Text('Export clip'),
            ),
          FilledButton(
            onPressed: () => Navigator.of(context).pop(),
            child: const Text('Close'),
          ),
        ],
      ),
    );
  }
}

/// Plays a camera's recording from [from] for [length], once, turned and
/// with privacy zones covered as its live video is. No controls: the
/// replay around it has them.
class ClipPlayer extends StatefulWidget {
  const ClipPlayer({
    super.key,
    required this.client,
    required this.playbackPort,
    required this.stream,
    required this.from,
    required this.length,
    this.turn = 0,
    this.privacy = const [],
  });

  final ApiClient client;
  final int playbackPort;
  final StreamPath stream;
  final DateTime from;
  final Duration length;
  final int turn;
  final List<Zone> privacy;

  @override
  State<ClipPlayer> createState() => _ClipPlayerState();
}

class _ClipPlayerState extends State<ClipPlayer> {
  late final Player _player = Player();
  late final VideoController _video = VideoController(_player);
  PlaybackProxy? _proxy;

  /// Pauses the clip while its page is hidden, and plays on when it
  /// shows again.
  late final _seen = PauseWhenHidden(
    pause: () => _player.pause(),
    play: () => _player.play(),
  );

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _seen.onScreen(
      TickerMode.valuesOf(context).enabled,
      playing: _player.state.playing,
    );
  }

  @override
  void initState() {
    super.initState();
    PlaybackProxy.start(widget.client, widget.playbackPort).then((p) {
      if (!mounted) {
        p.close();
        return;
      }
      _proxy = p;
      final url = widget.client.clipUrl(
        widget.playbackPort,
        widget.stream.path,
        widget.from,
        widget.length,
      );
      final play = _seen.shown;
      _player.open(Media(p.local(url).toString()), play: play);
      if (!play) _seen.held();
    });
  }

  @override
  void dispose() {
    _player.dispose();
    _proxy?.close();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => TurnedVideo(
    turn: widget.turn,
    width: widget.stream.width,
    height: widget.stream.height,
    zones: widget.privacy,
    video: Video(controller: _video, controls: NoVideoControls),
  );
}
