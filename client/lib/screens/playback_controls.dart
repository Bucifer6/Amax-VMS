import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../state/timeline.dart';
import '../ui/keyboard.dart';

/// How a playback page opened by someone else starts: what its timeline
/// shows. Open in tile shows a minute around the moment; a search result
/// fits the timeline to the stretch it covers. A page reads the nearest
/// one above it as it opens; openers pass the one above the button that
/// asked on to the page they open (see [pass]).
class PlaybackStart extends InheritedWidget {
  const PlaybackStart({
    super.key,
    this.span,
    this.from,
    this.to,
    required super.child,
  });

  /// How much the timeline shows around the moment to start at.
  final Duration? span;

  /// A stretch to fit the timeline to, such as an alarm's from its start
  /// to its end.
  final DateTime? from, to;

  /// The least a fitted timeline shows.
  static const fitAtLeast = Duration(minutes: 1);

  /// What the timeline first shows for a page that starts at [at]; null
  /// shows the whole day, as a page opened from elsewhere does.
  TimelineView? viewFor(DateTime? at) {
    final a = from, b = to;
    if (a != null && b != null && !b.isBefore(a)) {
      // A quarter of the stretch's length either side, to see what led
      // up to it and what followed.
      var span = b.difference(a) * 1.5;
      if (span < fitAtLeast) span = fitAtLeast;
      final v = TimelineView.around(a.add(b.difference(a) ~/ 2), span);
      return at == null || v.contains(at) ? v : v.following(at);
    }
    final s = span;
    if (s != null && at != null) return TimelineView.around(at, s);
    return null;
  }

  /// The start asked for above [context], without rebuilding when it
  /// changes: a page reads it as it opens.
  static PlaybackStart? of(BuildContext context) =>
      context.getInheritedWidgetOfExactType<PlaybackStart>();

  /// [child] with the same start as [start]; [child] itself when null.
  /// Openers use it to carry the start asked for to the page they open.
  static Widget pass(PlaybackStart? start, Widget child) => start == null
      ? child
      : PlaybackStart(
          span: start.span,
          from: start.from,
          to: start.to,
          child: child,
        );

  @override
  bool updateShouldNotify(PlaybackStart old) => false;
}

/// What a playback page says while it loads the moment it opens at, such
/// as "Security Office · Loading 02:51:56…".
String loadingText(
  String title,
  DateTime at, {
  ClockZone zone = ClockZone.local,
}) => '$title · Loading ${clock(at, zone: zone)}…';

/// The playback clock: "15:11:52.052" over "Thursday 10 December 2026",
/// in tabular figures, on [zone]'s clock (the server's). When that reads
/// differently from this device's, the zone's short name follows the
/// date, such as "GMT".
class PlaybackClock extends StatelessWidget {
  const PlaybackClock({super.key, required this.at, required this.zone});

  /// Where the playhead is; null when nothing is playing.
  final DateTime? at;
  final ClockZone zone;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    const tabular = [FontFeature.tabularFigures()];
    final t = at;
    final other = t != null && zone.differsHere(t);
    final date = t == null
        ? ''
        : other
        ? '${longDate(t, zone: zone)} · ${zone.abbreviation(t)}'
        : longDate(t, zone: zone);
    final clockText = Column(
      crossAxisAlignment: CrossAxisAlignment.end,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(
          t == null ? '--:--:--.---' : clockMs(t, zone: zone),
          style: theme.textTheme.titleMedium?.copyWith(fontFeatures: tabular),
        ),
        if (date.isNotEmpty)
          Text(
            date,
            textAlign: TextAlign.end,
            style: theme.textTheme.bodySmall?.copyWith(
              fontFeatures: tabular,
              color: theme.colorScheme.onSurfaceVariant,
            ),
          ),
      ],
    );
    return Semantics(
      label: t == null
          ? 'Playback time: nothing playing'
          : 'Playback time ${clock(t, zone: zone)}, ${longDate(t, zone: zone)}'
                '${other ? ', server time' : ''}',
      excludeSemantics: true,
      child: other
          ? Tooltip(
              message: zone.name.isEmpty
                  ? 'The server\'s time'
                  : 'The server\'s time (${zone.name})',
              child: clockText,
            )
          : clockText,
    );
  }
}

/// Play and pause, stepping and jumping, and the speed: the row under
/// the recording. Frame steps work only while paused.
class PlaybackControls extends StatelessWidget {
  const PlaybackControls({
    super.key,
    required this.playing,
    required this.ready,
    required this.speed,
    required this.onPlayPause,
    required this.onSkip,
    required this.onFrame,
    required this.onSpeed,
    this.onPreviousRecording,
    this.onNextRecording,
  });

  final bool playing;

  /// Whether a recording is loaded, so there is something to control.
  final bool ready;
  final double speed;
  final VoidCallback onPlayPause;

  /// Back (negative) or forward by a time.
  final ValueChanged<Duration> onSkip;

  /// A frame forward (true) or back.
  final ValueChanged<bool> onFrame;
  final ValueChanged<double> onSpeed;

  /// Jump over a gap to the recording before or after; null when there
  /// is none.
  final VoidCallback? onPreviousRecording, onNextRecording;

  @override
  Widget build(BuildContext context) {
    final paused = ready && !playing;
    const pauseFirst = 'Pause to step one frame at a time';
    return Wrap(
      crossAxisAlignment: WrapCrossAlignment.center,
      spacing: 2,
      runSpacing: 4,
      children: [
        IconButton(
          tooltip: 'Previous recording',
          icon: const Icon(Icons.keyboard_double_arrow_left),
          onPressed: ready ? onPreviousRecording : null,
        ),
        IconButton(
          tooltip: 'Back 30 seconds',
          icon: const Icon(Icons.replay_30),
          onPressed: ready ? () => onSkip(const Duration(seconds: -30)) : null,
        ),
        IconButton(
          tooltip: paused ? 'Previous frame (Shift+Left arrow)' : pauseFirst,
          icon: const Icon(Icons.arrow_left),
          onPressed: paused ? () => onFrame(false) : null,
        ),
        IconButton.filled(
          tooltip: playing ? 'Pause (Space)' : 'Play (Space)',
          icon: Icon(playing ? Icons.pause : Icons.play_arrow),
          onPressed: ready ? onPlayPause : null,
        ),
        IconButton(
          tooltip: paused ? 'Next frame (Shift+Right arrow)' : pauseFirst,
          icon: const Icon(Icons.arrow_right),
          onPressed: paused ? () => onFrame(true) : null,
        ),
        IconButton(
          tooltip: 'Forward 30 seconds',
          icon: const Icon(Icons.forward_30),
          onPressed: ready ? () => onSkip(const Duration(seconds: 30)) : null,
        ),
        IconButton(
          tooltip: 'Next recording',
          icon: const Icon(Icons.keyboard_double_arrow_right),
          onPressed: ready ? onNextRecording : null,
        ),
        const SizedBox(width: 4),
        SpeedMenu(speed: speed, onSpeed: onSpeed, enabled: ready),
      ],
    );
  }
}

/// The Speed menu: ¼× to 16×, with the speed playing ticked.
class SpeedMenu extends StatelessWidget {
  const SpeedMenu({
    super.key,
    required this.speed,
    required this.onSpeed,
    this.enabled = true,
  });

  final double speed;
  final ValueChanged<double> onSpeed;
  final bool enabled;

  @override
  Widget build(BuildContext context) {
    return Semantics(
      button: true,
      label: 'Speed, ${speedWords(speed)}',
      excludeSemantics: true,
      child: PopupMenuButton<double>(
        tooltip: 'Speed (Up and Down arrows)',
        enabled: enabled,
        // No initialValue: its highlight hides the tick's list tile.
        onSelected: onSpeed,
        itemBuilder: (context) => [
          for (final s in playbackSpeeds)
            CheckedPopupMenuItem(
              value: s,
              checked: s == speed,
              child: Semantics(
                label: speedWords(s),
                excludeSemantics: true,
                child: Text(speedLabel(s)),
              ),
            ),
        ],
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 10),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              const Icon(Icons.speed, size: 20),
              const SizedBox(width: 4),
              Text(
                speedLabel(speed),
                style: const TextStyle(
                  fontFeatures: [FontFeature.tabularFigures()],
                ),
              ),
              const Icon(Icons.arrow_drop_down, size: 20),
            ],
          ),
        ),
      ),
    );
  }
}

/// Zoom out and in, and the spans from 24 hours to a minute. The span
/// shown is ticked when it is one of them.
class ZoomControls extends StatelessWidget {
  const ZoomControls({
    super.key,
    required this.view,
    required this.onSpan,
    required this.onZoom,
  });

  final TimelineView view;
  final ValueChanged<Duration> onSpan;

  /// Zoom in (1) or out (-1).
  final ValueChanged<int> onZoom;

  @override
  Widget build(BuildContext context) {
    final span = view.span;
    return Wrap(
      crossAxisAlignment: WrapCrossAlignment.center,
      spacing: 4,
      runSpacing: 4,
      children: [
        IconButton(
          tooltip: 'Zoom out (−)',
          icon: const Icon(Icons.zoom_out),
          onPressed: span >= TimelineView.longest ? null : () => onZoom(-1),
        ),
        for (final z in zoomSpans)
          Semantics(
            label: 'Show ${z.words}',
            selected: span == z.span,
            button: true,
            excludeSemantics: true,
            child: ChoiceChip(
              label: Text(z.label),
              selected: span == z.span,
              showCheckmark: false,
              onSelected: (_) => onSpan(z.span),
            ),
          ),
        IconButton(
          tooltip: 'Zoom in (+)',
          icon: const Icon(Icons.zoom_in),
          onPressed: span <= TimelineView.shortest ? null : () => onZoom(1),
        ),
      ],
    );
  }
}

/// The playback keys. Space plays or pauses; Left and Right move 5
/// seconds; Shift+Left and Shift+Right a frame; Up and Down change the
/// speed; Page Up and Page Down move a step of the ruler. Those work while
/// the player ([player]) has the keyboard, so they stay with a focused
/// button, tick box or menu. + and − zoom, and [ and ] set the clip's
/// start and end, from anywhere in [child]. None work while a text box
/// has the keyboard.
class PlaybackKeys extends StatelessWidget {
  const PlaybackKeys({
    super.key,
    required this.player,
    required this.child,
    this.onPlayPause,
    this.onSkip,
    this.onFrame,
    this.onSpeed,
    this.onPage,
    this.onZoom,
    this.onClipStart,
    this.onClipEnd,
  });

  /// The player's own focus node, somewhere in [child].
  final FocusNode player;
  final Widget child;
  final VoidCallback? onPlayPause;
  final ValueChanged<Duration>? onSkip;
  final ValueChanged<bool>? onFrame;

  /// Faster (1) or slower (-1).
  final ValueChanged<int>? onSpeed;

  /// A step of the ruler later (1) or earlier (-1).
  final ValueChanged<int>? onPage;

  /// Zoom in (1) or out (-1).
  final ValueChanged<int>? onZoom;
  final VoidCallback? onClipStart, onClipEnd;

  /// How far Left and Right move.
  static const skip = Duration(seconds: 5);

  KeyEventResult _key(FocusNode node, KeyEvent e) {
    if (e is! KeyDownEvent && e is! KeyRepeatEvent) {
      return KeyEventResult.ignored;
    }
    if (isTyping()) return KeyEventResult.ignored;
    final k = HardwareKeyboard.instance;
    if (k.isControlPressed || k.isMetaPressed || k.isAltPressed) {
      return KeyEventResult.ignored;
    }
    final key = e.logicalKey;
    KeyEventResult run(VoidCallback? f) {
      if (f == null) return KeyEventResult.ignored;
      f();
      return KeyEventResult.handled;
    }

    // Typed characters: zoom and the clip.
    final c = e.character;
    final zoom = onZoom;
    if (c == '+' || c == '=' || key == LogicalKeyboardKey.numpadAdd) {
      return run(zoom == null ? null : () => zoom(1));
    }
    if (c == '-' || c == '−' || key == LogicalKeyboardKey.numpadSubtract) {
      return run(zoom == null ? null : () => zoom(-1));
    }
    if (c == '[') return run(onClipStart);
    if (c == ']') return run(onClipEnd);
    // Plain keys, while the player has the keyboard.
    if (FocusManager.instance.primaryFocus != player) {
      return KeyEventResult.ignored;
    }
    final shift = k.isShiftPressed;
    final frame = onFrame, skip = onSkip, speed = onSpeed, page = onPage;
    if (key == LogicalKeyboardKey.arrowLeft ||
        key == LogicalKeyboardKey.arrowRight) {
      final forward = key == LogicalKeyboardKey.arrowRight;
      if (shift) return run(frame == null ? null : () => frame(forward));
      return run(
        skip == null
            ? null
            : () => skip(forward ? PlaybackKeys.skip : -PlaybackKeys.skip),
      );
    }
    if (shift) return KeyEventResult.ignored;
    if (key == LogicalKeyboardKey.space) return run(onPlayPause);
    if (key == LogicalKeyboardKey.arrowUp) {
      return run(speed == null ? null : () => speed(1));
    }
    if (key == LogicalKeyboardKey.arrowDown) {
      return run(speed == null ? null : () => speed(-1));
    }
    if (key == LogicalKeyboardKey.pageUp) {
      return run(page == null ? null : () => page(1));
    }
    if (key == LogicalKeyboardKey.pageDown) {
      return run(page == null ? null : () => page(-1));
    }
    return KeyEventResult.ignored;
  }

  @override
  Widget build(BuildContext context) => Focus(
    canRequestFocus: false,
    skipTraversal: true,
    includeSemantics: false,
    onKeyEvent: _key,
    child: child,
  );
}
