import 'dart:async';

import 'package:flutter/gestures.dart' show PointerDeviceKind;
import 'package:flutter/rendering.dart' show BoxHitTestResult, RenderProxyBox;
import 'package:flutter/services.dart' show FilteringTextInputFormatter;

import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../state/board.dart';
import 'theme.dart';

/// Builds the video for a camera stream; the app uses a WebRTC player.
/// [full] is true where the whole picture shows rather than fill the
/// space: on the camera page, and in a live tile enlarged over its view.
typedef VideoBuilder = Widget Function(
  BuildContext context,
  StreamPath stream,
  bool full,
);

/// Opens a camera's recordings, at [at] if given, else the latest.
typedef RecordingsOpener = void Function(
  BuildContext context,
  Camera camera,
  StreamPath stream, {
  DateTime? at,
});

/// What screens can ask the app to do. A null entry hides that action.
class VmsActions {
  const VmsActions({
    this.video,
    this.recordings,
    this.reviewPlayer,
    this.recordedSpans,
    this.addCamera,
    this.removeCamera,
    this.editCamera,
    this.ptz,
    this.snapshot,
    this.buttons,
    this.recordTemplates,
    this.webPage,
    this.missingText,
    this.clipPlayer,
    this.exportClip,
  });

  /// Plays a camera's recording from [from] for [length], once, turned
  /// and with privacy zones covered as its live video is; null shows a
  /// placeholder, as in tests.
  final Widget Function(
    Camera camera,
    StreamPath stream,
    DateTime from,
    Duration length,
  )?
  clipPlayer;

  /// Saves a camera's recording from [from] to [to] as a file, showing how
  /// far it has got and its SHA-256, as Export clip in recordings does.
  /// Offered to operators and admins.
  final Future<void> Function(
    BuildContext context,
    Camera camera,
    StreamPath stream,
    DateTime from,
    DateTime to,
  )?
  exportClip;

  /// Why a tile's camera can't be shown, when the app knows, such as its
  /// server not being signed in to; null says only that it isn't there.
  final String? Function(int cameraId)? missingText;

  /// Shows a web page inside a live tile; null shows its address with an
  /// Open in browser button, as in tests.
  final Widget Function(BuildContext context, String url)? webPage;

  /// Names of the server's recording schedules, for the camera dialog;
  /// offered to admins only.
  final Future<List<String>> Function()? recordTemplates;

  /// Action buttons that run rules; offered to operators and admins.
  final ActionSource? buttons;

  /// Takes a still picture from a camera, for drawing analytics zones.
  final Future<Uint8List> Function(Camera camera)? snapshot;

  /// Null shows a placeholder instead of video, as in tests.
  final VideoBuilder? video;
  final Future<List<RecordingSpan>> Function(
    StreamPath stream,
    DateTime from,
    DateTime to,
  )?
  recordedSpans;
  final RecordingsOpener? recordings;
  final Widget Function(
    Camera camera,
    StreamPath stream,
    DateTime? at,
    ValueChanged<DateTime> onPosition,
  )?
  reviewPlayer;

  /// Opens the add-camera page; offered to admins only.
  final void Function(BuildContext context)? addCamera;

  /// Removes a camera; offered to admins only. Servers after 0.19.0 may
  /// want the admin's [password] again, and [code] with two-factor
  /// sign-in (see withIdentity).
  final Future<void> Function(Camera camera, {String password, String code})?
  removeCamera;

  /// Saves a camera's name, group and recording settings; offered to
  /// admins only. Servers after 0.19.0 may want the admin's [password]
  /// again for a change that keeps less video, and [code] with two-factor
  /// sign-in (see withIdentity).
  final Future<void> Function(
    Camera camera,
    CameraEdit edit, {
    String password,
    String code,
  })?
  editCamera;

  /// Moves cameras that can pan, tilt or zoom; offered to operators and
  /// admins.
  final PtzSource? ptz;
}

/// What an admin changed in a camera's settings.
typedef CameraEdit = ({
  String name,
  String group,

  /// Where the camera is; null leaves it as it is.
  String? location,
  bool recordingOff,

  /// Records only the main stream, not the low one.
  bool mainStreamOnly,

  /// What video it keeps: "" all, "motion" or "detections".
  String recordMode,

  /// Video kept before and after events; 0 uses the default.
  int preEventSeconds,
  int postEventSeconds,
  int retentionDays,
  int keepAllDays,

  /// Records only in this window; null records all the time.
  RuleSchedule? recordSchedule,

  /// The server's own analytics; null turns them off.
  Analytics? analytics,

  /// The recording schedule it records by; empty uses [recordSchedule].
  String recordTemplate,

  /// New privacy zones; null leaves them as they are.
  List<Zone>? privacy,

  /// Other cameras to give the same recording and analytics settings;
  /// each keeps its own name, group and zones.
  List<int> copyTo,
});

/// A state shown as a coloured icon with its name, never colour alone.
class StateLabel extends StatelessWidget {
  const StateLabel(this.attention, {super.key, this.count = 0});

  final Attention attention;

  /// For alarms, how many are waiting.
  final int count;

  @override
  Widget build(BuildContext context) {
    final color = StateColors.read(context).of(attention);
    final label = attention == Attention.alarm && count > 1
        ? '$count alarms'
        : attentionLabel(attention);
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Icon(attentionIcon(attention), size: 16, color: color),
        const SizedBox(width: 4),
        Text(label, style: Theme.of(context).textTheme.labelMedium),
      ],
    );
  }
}

/// The small "Rec" mark shown while a camera records.
class RecordingMark extends StatelessWidget {
  const RecordingMark({super.key, this.onVideo = false});

  /// True when drawn over video, so it uses light text.
  final bool onVideo;

  /// The word beside the dot.
  static const word = 'Rec';

  @override
  Widget build(BuildContext context) => Semantics(
    label: 'Recording',
    child: Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Icon(
          Icons.fiber_manual_record,
          size: 12,
          color: StateColors.read(context).recording,
        ),
        const SizedBox(width: 4),
        ExcludeSemantics(
          child: Text(
            word,
            style: Theme.of(context).textTheme.labelSmall
                ?.copyWith(color: onVideo ? Colors.white : null),
          ),
        ),
      ],
    ),
  );
}

/// Whether a tile's buttons show: while the pointer is over the tile, or
/// for a few seconds after a finger touches it. Video below a tile reads
/// it to show its own buttons at the same times; without one, they show.
class ChromeVisible extends InheritedWidget {
  const ChromeVisible({super.key, required this.visible, required super.child});

  final bool visible;

  static bool of(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<ChromeVisible>()?.visible ??
      true;

  @override
  bool updateShouldNotify(ChromeVisible old) => old.visible != visible;
}

/// Shows its child only while [ChromeVisible] says so, fading. Hidden,
/// it takes no clicks or taps, but a screen reader still finds and uses
/// its buttons, and while one is running they always show.
class HoverOnly extends StatelessWidget {
  const HoverOnly({super.key, required this.child});

  final Widget child;

  @override
  Widget build(BuildContext context) {
    final on =
        ChromeVisible.of(context) ||
        (MediaQuery.maybeAccessibleNavigationOf(context) ?? false);
    return _NoHits(
      ignoring: !on,
      child: AnimatedOpacity(
        opacity: on ? 1 : 0,
        duration: const Duration(milliseconds: 150),
        alwaysIncludeSemantics: true,
        child: child,
      ),
    );
  }
}

/// Lets clicks and taps through while [ignoring], unlike [IgnorePointer]
/// leaving screen reader actions alone.
class _NoHits extends SingleChildRenderObjectWidget {
  const _NoHits({required this.ignoring, super.child});

  final bool ignoring;

  @override
  RenderObject createRenderObject(BuildContext context) =>
      _RenderNoHits(ignoring);

  @override
  void updateRenderObject(BuildContext context, _RenderNoHits renderObject) {
    renderObject.ignoring = ignoring;
  }
}

class _RenderNoHits extends RenderProxyBox {
  _RenderNoHits(this.ignoring);

  bool ignoring;

  @override
  bool hitTest(BoxHitTestResult result, {required Offset position}) =>
      !ignoring && super.hitTest(result, position: position);
}

/// The side of a button on the picture: room for a finger on phones and
/// tablets (48), smaller for a mouse so a crowded wall keeps its picture.
double onVideoButtonSize(BuildContext context, {required bool compact}) =>
    touchFirst(context) ? Targets.touch : (compact ? 36 : 40);

/// Buttons on the picture draw a white ring while the keyboard is on
/// them, so it shows over any video.
final ButtonStyle onVideoButtonStyle = ButtonStyle(
  side: WidgetStateProperty.resolveWith(
    (states) => states.contains(WidgetState.focused)
        ? const BorderSide(color: Colors.white, width: 2)
        : null,
  ),
);

/// Live video of one camera with its name and state over the picture.
/// Used by the view grid and the preview panel. Its buttons show only
/// while the pointer is over it, just after a touch, or while the
/// keyboard is on one of them.
class VideoTile extends StatefulWidget {
  const VideoTile({
    super.key,
    required this.tile,
    this.video,
    this.selected = false,
    this.menu,
    this.labels = true,
  });

  final CameraTile tile;
  final Widget? video;
  final bool selected;

  /// False hides the name and state over the video, where the page
  /// already shows them.
  final bool labels;

  /// Actions for this tile, shown while the pointer is over it.
  final Widget? menu;

  /// How wide the bar over [tile]'s picture is without its name and
  /// [menu], at the text size in use: the margin before the name, Rec
  /// while the camera records, and its state while it needs attention.
  /// Lets a tile leave a button out of [menu] where the bar has no room.
  static double barWithoutName(BuildContext context, CameraTile tile) {
    var style = DefaultTextStyle.of(context).style
        .merge(Theme.of(context).textTheme.labelSmall);
    if (MediaQuery.boldTextOf(context)) {
      style = style.merge(const TextStyle(fontWeight: FontWeight.bold));
    }
    final scaler = MediaQuery.textScalerOf(context);
    double words(String text) {
      final p = TextPainter(
        text: TextSpan(text: text, style: style),
        textDirection: TextDirection.ltr,
        textScaler: scaler,
        maxLines: 1,
      )..layout();
      final width = p.width;
      p.dispose();
      return width;
    }

    var width = 8.0;
    // A dot, a gap, the word and a gap, as RecordingMark draws them.
    if (tile.recording) width += 12 + 4 + words(RecordingMark.word) + 8;
    // An icon, a gap, the words and a gap, as _OverlayState draws them.
    if (tile.attention != Attention.normal) {
      width += 16 + 4 + words(_OverlayState.label(tile)) + 8;
    }
    return width;
  }

  @override
  State<VideoTile> createState() => _VideoTileState();
}

class _VideoTileState extends State<VideoTile> {
  bool _hover = false;
  bool _touched = false;
  bool _focused = false;
  Timer? _touchTimer;

  @override
  void dispose() {
    _touchTimer?.cancel();
    super.dispose();
  }

  void _touch(PointerDownEvent e) {
    if (e.kind != PointerDeviceKind.touch) return;
    setState(() => _touched = true);
    _touchTimer?.cancel();
    _touchTimer = Timer(const Duration(seconds: 5), () {
      if (mounted) setState(() => _touched = false);
    });
  }

  @override
  Widget build(BuildContext context) {
    final tile = widget.tile;
    final video = widget.video;
    final selected = widget.selected;
    final labels = widget.labels;
    final menu = widget.menu;
    return MouseRegion(
      onEnter: (_) => setState(() => _hover = true),
      onExit: (_) => setState(() => _hover = false),
      child: Listener(
        onPointerDown: _touch,
        child: Focus(
          canRequestFocus: false,
          skipTraversal: true,
          onFocusChange: (f) => setState(() => _focused = f),
          child: ChromeVisible(
            visible: _hover || _touched || _focused,
            child: _build(context, tile, video, selected, labels, menu),
          ),
        ),
      ),
    );
  }

  Widget _build(
    BuildContext context,
    CameraTile tile,
    Widget? video,
    bool selected,
    bool labels,
    Widget? menu,
  ) {
    final colors = StateColors.read(context);
    final a = tile.attention;
    final edge = switch (a) {
      Attention.alarm => colors.alarm,
      Attention.motion => colors.motion,
      _ => selected ? colors.selected : Colors.transparent,
    };
    return DecoratedBox(
      position: DecorationPosition.foreground,
      decoration: BoxDecoration(
        borderRadius: BorderRadius.circular(Corners.tile),
        border: Border.all(
          color: edge,
          width: a == Attention.alarm || a == Attention.motion || selected
              ? 3
              : 0,
        ),
      ),
      child: ClipRRect(
        borderRadius: BorderRadius.circular(Corners.tile),
        child: ColoredBox(
          color: Colors.black,
          child: Stack(
            fit: StackFit.expand,
            children: [
              if (tile.mediaStopped)
                const MediaStoppedNote()
              else if (tile.online != false && video != null)
                video
              else
                Center(
                  child: Icon(
                    tile.online == false ? Icons.videocam_off : Icons.videocam,
                    color: Colors.white38,
                    size: 40,
                  ),
                ),
              if (labels)
                Positioned(
                  left: 0,
                  right: 0,
                  top: 0,
                  child: DecoratedBox(
                    decoration: const BoxDecoration(
                      gradient: LinearGradient(
                        begin: Alignment.topCenter,
                        end: Alignment.bottomCenter,
                        colors: [VideoColors.scrim, Colors.transparent],
                      ),
                    ),
                    child: Padding(
                      padding: const EdgeInsets.fromLTRB(8, 4, 0, 16),
                      child: Row(
                        children: [
                          Expanded(
                            child: Text(
                              tile.name,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              style: Theme.of(context).textTheme.labelLarge
                                  ?.copyWith(color: Colors.white),
                            ),
                          ),
                          if (tile.recording) ...[
                            const RecordingMark(onVideo: true),
                            const SizedBox(width: 8),
                          ],
                          if (a != Attention.normal) _OverlayState(tile),
                          if (menu != null) HoverOnly(child: menu),
                        ],
                      ),
                    ),
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }
}

/// What a camera's tile shows while the media server that carries its
/// video has stopped, in place of a black picture.
class MediaStoppedNote extends StatelessWidget {
  const MediaStoppedNote({super.key, this.detail = false});

  /// Also say what happens next, where there is room.
  final bool detail;

  static const text = 'The video server has stopped';

  @override
  Widget build(BuildContext context) {
    final style = Theme.of(context).textTheme;
    // Words wrap to the tile's width; a tile too low for them shrinks
    // them to fit rather than cut them off.
    return LayoutBuilder(
      builder: (context, box) => Padding(
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 28),
        child: Center(
          child: FittedBox(
            fit: BoxFit.scaleDown,
            child: SizedBox(
              width: (box.maxWidth - 24).clamp(120, 480).toDouble(),
              child: Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  const Icon(
                    Icons.videocam_off,
                    color: Colors.white54,
                    size: 32,
                  ),
                  const SizedBox(height: 8),
                  Text(
                    text,
                    textAlign: TextAlign.center,
                    style: (detail ? style.titleMedium : style.labelLarge)
                        ?.copyWith(color: Colors.white),
                  ),
                  if (detail) ...[
                    const SizedBox(height: 4),
                    Text(
                      'Live video and recording come back when it starts again.',
                      textAlign: TextAlign.center,
                      style: style.bodyMedium?.copyWith(color: Colors.white70),
                    ),
                  ],
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}

class _OverlayState extends StatelessWidget {
  const _OverlayState(this.tile);

  final CameraTile tile;

  /// The words for [tile]'s state, such as "Offline" or "3 alarms".
  static String label(CameraTile tile) =>
      tile.attention == Attention.alarm && tile.alarms > 1
      ? '${tile.alarms} alarms'
      : attentionLabel(tile.attention);

  @override
  Widget build(BuildContext context) {
    final color = StateColors.video.of(tile.attention);
    return Padding(
      padding: const EdgeInsets.only(right: 8),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Icon(attentionIcon(tile.attention), size: 16, color: color),
          const SizedBox(width: 4),
          Text(
            label(tile),
            style: Theme.of(context).textTheme.labelSmall
                ?.copyWith(color: Colors.white),
          ),
        ],
      ),
    );
  }
}

/// A clear message with an optional action, for empty and error states.
class EmptyState extends StatelessWidget {
  const EmptyState({
    super.key,
    required this.icon,
    required this.title,
    this.message,
    this.action,
  });

  final IconData icon;
  final String title;
  final String? message;
  final Widget? action;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Center(
      child: Padding(
        padding: const EdgeInsets.all(24),
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 420),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Icon(icon, size: 48, color: theme.colorScheme.onSurfaceVariant),
              const SizedBox(height: 16),
              Text(
                title,
                style: theme.textTheme.titleMedium,
                textAlign: TextAlign.center,
              ),
              if (message != null) ...[
                const SizedBox(height: 8),
                Text(
                  message!,
                  style: theme.textTheme.bodyMedium?.copyWith(
                    color: theme.colorScheme.onSurfaceVariant,
                  ),
                  textAlign: TextAlign.center,
                ),
              ],
              if (action != null) ...[const SizedBox(height: 16), action!],
            ],
          ),
        ),
      ),
    );
  }
}

String formatWhen(BuildContext context, DateTime t) {
  final loc = MaterialLocalizations.of(context);
  final now = DateTime.now();
  final time = loc.formatTimeOfDay(
    TimeOfDay.fromDateTime(t),
    alwaysUse24HourFormat: true,
  );
  final sameDay =
      t.year == now.year && t.month == now.month && t.day == now.day;
  return sameDay ? time : '${loc.formatShortMonthDay(t)}, $time';
}

/// How long before [now] [t] was, in words: "just now", "5 min ago",
/// "3 h ago", "2 days ago".
String formatAgo(DateTime t, DateTime now) {
  final d = now.difference(t);
  if (d.inMinutes < 1) return 'just now';
  if (d.inMinutes < 60) return '${d.inMinutes} min ago';
  if (d.inHours < 48) return '${d.inHours} h ago';
  return '${d.inDays} days ago';
}

/// A size in bytes as people read it: "820 MB", "1.4 GB", "2.1 TB".
String formatBytes(int bytes) {
  const units = ['bytes', 'KB', 'MB', 'GB', 'TB', 'PB'];
  var v = bytes.toDouble();
  var u = 0;
  while (v >= 1000 && u < units.length - 1) {
    v /= 1000;
    u++;
  }
  if (u == 0) return '$bytes bytes';
  return '${v < 10 ? v.toStringAsFixed(1) : v.round()} ${units[u]}';
}

/// A number of minutes after "every", as people say it: "minute",
/// "15 minutes", "hour", "2 hours", "day", "7 days".
String formatEvery(int minutes) {
  final m = minutes;
  if (m % (24 * 60) == 0) {
    final d = m ~/ (24 * 60);
    return d == 1 ? 'day' : '$d days';
  }
  if (m % 60 == 0) {
    final h = m ~/ 60;
    return h == 1 ? 'hour' : '$h hours';
  }
  return m == 1 ? 'minute' : '$m minutes';
}

/// The longest wait a [silentMinutesField] takes: a week.
const maxSilentMinutes = 7 * 24 * 60;

/// What a [silentMinutesField] says when its minutes are out of range.
const silentMinutesProblem =
    'Expect a message every 1 to 10080 minutes (a week), or leave it '
    'empty for no check.';

/// The minutes typed in a [silentMinutesField]: empty is 0, for no
/// check; null when out of range.
int? parseSilentMinutes(String text) {
  final t = text.trim();
  if (t.isEmpty) return 0;
  final n = int.tryParse(t);
  return n == null || n < 0 || n > maxSilentMinutes ? null : n;
}

/// How often an integration or access system must send something before
/// System health says it has gone quiet, in minutes; empty for no check.
/// It says when the minutes are out of range; [onChanged] lets the form
/// check again as they are typed.
Widget silentMinutesField({
  Key? key,
  required TextEditingController controller,
  required VoidCallback onChanged,
  InputBorder? border,
  bool isDense = false,
}) => TextField(
  key: key,
  controller: controller,
  keyboardType: TextInputType.number,
  inputFormatters: [FilteringTextInputFormatter.digitsOnly],
  decoration: InputDecoration(
    labelText: 'Expect a message every (minutes)',
    hintText: 'No check',
    helperText:
        'Quiet for longer, it shows as silent in System health. Leave it '
        'empty for no check.',
    helperMaxLines: 2,
    errorText: parseSilentMinutes(controller.text) == null
        ? silentMinutesProblem
        : null,
    errorMaxLines: 2,
    border: border,
    isDense: isDense,
  ),
  onChanged: (_) => onChanged(),
);

String formatLength(Duration d) {
  if (d.inSeconds < 60) return '${d.inSeconds} s';
  if (d.inMinutes < 60) return '${d.inMinutes} min';
  final m = d.inMinutes % 60;
  return m == 0 ? '${d.inHours} h' : '${d.inHours} h $m min';
}

/// Acknowledges an alarm, showing progress and any failure.
class AckButton extends StatefulWidget {
  const AckButton({super.key, required this.onAck, this.filled = true});

  final Future<void> Function() onAck;

  /// Filled where it is the main action, outlined in lists.
  final bool filled;

  @override
  State<AckButton> createState() => _AckButtonState();
}

class _AckButtonState extends State<AckButton> {
  bool _busy = false;

  Future<void> _go() async {
    setState(() => _busy = true);
    try {
      await widget.onAck();
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('Could not acknowledge it: ${errorText(e)}')),
        );
      }
    }
    if (mounted) setState(() => _busy = false);
  }

  @override
  Widget build(BuildContext context) {
    final label = Text(_busy ? 'Acknowledging...' : 'Acknowledge');
    return widget.filled
        ? FilledButton(onPressed: _busy ? null : _go, child: label)
        : OutlinedButton(onPressed: _busy ? null : _go, child: label);
  }
}

/// A short line saying where a related setting is, with a button that
/// opens that settings [tab].
class OtherTabLine extends StatelessWidget {
  const OtherTabLine({
    super.key,
    required this.icon,
    required this.text,
    required this.action,
    required this.tab,
    this.indent = false,
  });

  final IconData icon;
  final String text;

  /// The button's words, naming the tab.
  final String action;
  final int tab;

  /// Lines up with a list tile's words rather than its icon.
  final bool indent;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final muted = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    return Padding(
      padding: EdgeInsetsDirectional.only(start: indent ? 40 : 0),
      child: Row(
        children: [
          Icon(icon, size: 16, color: theme.colorScheme.onSurfaceVariant),
          const SizedBox(width: 6),
          Expanded(child: Text(text, style: muted)),
          TextButton(
            onPressed: () =>
                DefaultTabController.maybeOf(context)?.animateTo(tab),
            child: Text(action),
          ),
        ],
      ),
    );
  }
}
