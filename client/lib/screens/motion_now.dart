import 'dart:async';
import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../state/poll.dart';
import '../ui/theme.dart';

/// Tries a camera's pixel motion with draft settings on the server, for
/// "Motion now": start (or start again with new settings), read the
/// latest level, and stop.
typedef MotionPreviewer = ({
  Future<MotionLevel> Function(Analytics draft) start,
  Future<MotionLevel> Function() read,
  Future<void> Function() stop,
});

/// [s] as a sentence: a capital first letter and a full stop.
String _sentence(String s) {
  final t = s.trim();
  if (t.isEmpty) return t;
  final c = t[0].toUpperCase() + t.substring(1);
  return c.endsWith('.') ? c : '$c.';
}

/// A share of the picture as a percentage: "0.4%", "0.05%", "12%".
String percentText(double share) {
  final p = share * 100;
  if (p <= 0) return '0%';
  if (p < 0.1) return '${p.toStringAsFixed(2)}%';
  if (p < 10) return '${p.toStringAsFixed(1)}%';
  return '${p.round()}%';
}

/// The lowest share the meter shows; less is drawn at its start.
const _meterFloor = 1e-4;

/// Where [share] sits on the meter, 0 to 1: a log scale from 0.01% to
/// all of the picture, so the small shares motion turns on at fill a
/// fair part of it.
double meterPosition(double share) {
  final s = share.clamp(_meterFloor, 1.0);
  return (math.log(s) / math.ln10 + 4) / 4;
}

/// The size of the arrow under the meter's tick.
const _arrowSize = 18.0;

/// How much of the zones changed in the latest picture, on a log scale,
/// with a tick where enough has changed, and an icon and a word: "Motion"
/// while the server says the settings would call it motion (which waits
/// for "Movement must last" and holds a moment after), "Changing" while
/// enough changes but it isn't motion yet, else "Still".
class MotionMeter extends StatelessWidget {
  const MotionMeter({super.key, required this.level, this.wholePicture = true});

  final MotionLevel level;

  /// True when no zones are drawn, so the words say "the picture".
  final bool wholePicture;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final states = StateColors.read(context);
    final moving = level.active;
    final changing = !moving && level.moving;
    final word = moving
        ? 'Motion'
        : changing
        ? 'Changing'
        : 'Still';
    final where = wholePicture ? 'the picture' : 'the zones';
    final text =
        'Motion now: ${percentText(level.level)} of $where changed. Needs '
        '${percentText(level.need)}.';
    final need = meterPosition(level.need);
    return Semantics(
      key: const ValueKey('motion-meter'),
      container: true,
      label: '${changing ? 'Changing, not motion yet' : word}. $text',
      excludeSemantics: true,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          Wrap(
            spacing: Space.sm,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Icon(
                    moving
                        ? Icons.directions_run
                        : changing
                        ? Icons.hourglass_top
                        : Icons.pause_circle_outline,
                    size: 18,
                    color: moving ? states.motion : states.normal,
                  ),
                  const SizedBox(width: Space.iconGap),
                  Text(word, style: theme.textTheme.labelLarge),
                ],
              ),
              Text(text, style: theme.textTheme.bodySmall),
            ],
          ),
          const SizedBox(height: Space.xs),
          SizedBox(
            height: 14,
            child: CustomPaint(
              painter: _MeterPainter(
                level: meterPosition(level.level),
                need: need,
                fill: moving ? states.motion : theme.colorScheme.primary,
                track: theme.colorScheme.surfaceContainerHighest,
                tick: theme.colorScheme.onSurface,
              ),
            ),
          ),
          // The arrow sits under the tick, with the words beside it, on
          // the side with more room.
          LayoutBuilder(
            builder: (context, box) {
              final x = box.maxWidth * need;
              const half = _arrowSize / 2;
              final arrow = Icon(
                Icons.arrow_drop_up,
                key: const ValueKey('motion-meter-arrow'),
                size: _arrowSize,
                color: theme.colorScheme.onSurface,
              );
              final words = Flexible(
                child: Text(
                  'Enough change from here',
                  style: theme.textTheme.bodySmall,
                  textAlign: need > 0.5 ? TextAlign.end : TextAlign.start,
                ),
              );
              final right = need > 0.5;
              return Padding(
                padding: EdgeInsets.only(
                  left: right ? 0 : math.max(0, x - half),
                  right: right ? math.max(0, box.maxWidth - x - half) : 0,
                ),
                child: Row(
                  // As the bar, which fills from the left.
                  textDirection: TextDirection.ltr,
                  mainAxisAlignment: right
                      ? MainAxisAlignment.end
                      : MainAxisAlignment.start,
                  children: right ? [words, arrow] : [arrow, words],
                ),
              );
            },
          ),
        ],
      ),
    );
  }
}

class _MeterPainter extends CustomPainter {
  _MeterPainter({
    required this.level,
    required this.need,
    required this.fill,
    required this.track,
    required this.tick,
  });

  final double level, need;
  final Color fill, track, tick;

  @override
  void paint(Canvas canvas, Size size) {
    final r = Radius.circular(size.height / 2);
    canvas.drawRRect(
      RRect.fromRectAndRadius(Offset.zero & size, r),
      Paint()..color = track,
    );
    if (level > 0) {
      canvas.drawRRect(
        RRect.fromRectAndRadius(
          Rect.fromLTWH(0, 0, size.width * level, size.height),
          r,
        ),
        Paint()..color = fill,
      );
    }
    final x = size.width * need;
    canvas.drawRect(
      Rect.fromLTWH(x - 1.5, -2, 3, size.height + 4),
      Paint()..color = tick,
    );
  }

  @override
  bool shouldRepaint(_MeterPainter old) =>
      old.level != level ||
      old.need != need ||
      old.fill != fill ||
      old.track != track ||
      old.tick != tick;
}

/// "Motion now": runs a motion preview on the server with the draft's
/// settings while shown, and shows its level once a second. The preview
/// starts again, with the new settings, a moment after a motion setting
/// changes; it stops after 2 minutes, or when this goes away.
class MotionNow extends StatefulWidget {
  const MotionNow({
    super.key,
    required this.preview,
    required this.draft,
    required this.settingsKey,
    this.wholePicture = true,
    this.every = const Duration(seconds: 1),
    this.settle = const Duration(milliseconds: 600),
  });

  final MotionPreviewer preview;

  /// The settings to try, now.
  final Analytics Function() draft;

  /// Changes when a setting the preview uses changes.
  final String settingsKey;

  /// True when no zones are drawn.
  final bool wholePicture;

  /// How often the level is read, and how long after a change the
  /// preview starts again.
  final Duration every, settle;

  @override
  State<MotionNow> createState() => _MotionNowState();
}

class _MotionNowState extends State<MotionNow> {
  MotionLevel? _level;
  Timer? _restart;
  bool _older = false, _stopped = false, _busy = false, _started = false;
  String? _error;

  /// Reads the level while this can be seen.
  late final PollWhileSeen _poll;

  /// Whether this shows: not while the page it is on is hidden, such as
  /// a camera's settings in a Server settings tab while Live shows.
  bool _shown = true;

  /// Whether the preview was stopped because this was hidden, so it
  /// starts again when it shows.
  bool _paused = false;

  /// Why it stopped, once it has: its time ran out, or the server no
  /// longer has it (another admin stopped it, or the server restarted).
  String _stoppedText = _timeUp;
  static const _timeUp = 'Stopped after 2 minutes.';

  @override
  void initState() {
    super.initState();
    _start();
    _poll = PollWhileSeen(widget.every, _read);
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final shown = TickerMode.valuesOf(context).enabled;
    _poll.onScreen(shown);
    if (shown == _shown) return;
    _shown = shown;
    if (!shown) {
      // Hidden: stop the preview on the server rather than leave it
      // taking the camera's pictures for no one.
      _restart?.cancel();
      if (_started && !_stopped && !_older) {
        _paused = true;
        _started = false;
        widget.preview.stop().catchError((Object _) {});
      }
    } else if (_paused) {
      _paused = false;
      _start();
    }
  }

  @override
  void didUpdateWidget(MotionNow old) {
    super.didUpdateWidget(old);
    if (old.settingsKey != widget.settingsKey && !_older && _shown) {
      _restart?.cancel();
      _restart = Timer(widget.settle, _start);
    }
  }

  @override
  void dispose() {
    _poll.dispose();
    _restart?.cancel();
    if (_started && !_older) {
      // Not waited for: the server stops it after 2 minutes anyway.
      widget.preview.stop().catchError((Object _) {});
    }
    super.dispose();
  }

  Future<void> _start() async {
    try {
      final got = await widget.preview.start(widget.draft());
      if (!mounted || !_shown) {
        // Gone or hidden while it started: stop what was just started, so
        // it doesn't take the camera's pictures for 2 minutes. Hidden, it
        // starts again when it shows.
        widget.preview.stop().catchError((Object _) {});
        if (mounted) _paused = true;
        return;
      }
      setState(() {
        _started = true;
        _stopped = false;
        _error = null;
        _level = got;
      });
    } on NotOnServer {
      _poll.dispose();
      if (mounted) setState(() => _older = true);
    } catch (e) {
      if (mounted) setState(() => _error = errorText(e));
    }
  }

  Future<void> _read() async {
    if (_busy || _older || _stopped || !_started) return;
    _busy = true;
    try {
      final got = await widget.preview.read();
      if (!mounted) return;
      setState(() {
        _level = got;
        _stopped = !got.running;
        // The server keeps a preview that ran out of time; one stopped
        // another way is gone (404, below).
        _stoppedText = _timeUp;
        _error = null;
      });
    } on ApiException catch (e) {
      if (!mounted) return;
      // 404: the preview is gone, such as after the server restarted.
      setState(() {
        if (e.statusCode == 404) {
          _stopped = true;
          _stoppedText = 'Motion now stopped.';
        } else {
          _error = errorText(e);
        }
      });
    } catch (e) {
      if (mounted) setState(() => _error = errorText(e));
    } finally {
      _busy = false;
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final small = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    Widget note(IconData icon, String text) => Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Icon(icon, size: 16, color: theme.colorScheme.onSurfaceVariant),
        const SizedBox(width: Space.iconGap),
        Expanded(child: Text(text, style: small)),
      ],
    );
    final level = _level;
    final cameraError = level?.error;
    return Column(
      key: const ValueKey('motion-now'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Semantics(
          header: true,
          child: Text('Motion now', style: theme.textTheme.titleSmall),
        ),
        const SizedBox(height: Space.xs),
        if (_older)
          note(
            Icons.info_outline,
            'This server is older. Update it to see motion now while you '
            'change the settings.',
          )
        else ...[
          if (level != null && level.pictures > 1)
            MotionMeter(level: level, wholePicture: widget.wholePicture)
          else if (cameraError == null && _error == null)
            note(
              Icons.hourglass_empty,
              'Waiting for pictures from the camera.',
            ),
          if (cameraError != null || _error != null) ...[
            const SizedBox(height: Space.xs),
            note(
              Icons.warning_amber_outlined,
              'No motion now. ${_sentence(cameraError ?? _error!)}',
            ),
          ],
          const SizedBox(height: Space.xs),
          if (_stopped || (_error != null && !_started)) ...[
            if (_stopped) note(Icons.pause_outlined, _stoppedText),
            Align(
              alignment: AlignmentDirectional.centerStart,
              child: TextButton.icon(
                key: const ValueKey('motion-now-again'),
                onPressed: _start,
                icon: Icon(_stopped ? Icons.play_arrow : Icons.refresh),
                label: Text(_stopped ? 'Watch again' : 'Try again'),
              ),
            ),
          ] else
            Text(
              'Uses the settings on this page before they are saved. Runs '
              'for 2 minutes after each change.',
              style: small,
            ),
        ],
      ],
    );
  }
}
