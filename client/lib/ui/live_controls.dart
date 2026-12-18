import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../state/board.dart';
import '../state/live_audio.dart';
import '../state/live_boxes.dart';
import '../state/live_talk.dart';
import '../state/overlays.dart';
import 'camera_caps.dart';
import 'ptz.dart';
import 'ptz_point.dart';
import 'theme.dart';
import 'relays.dart';
import 'turned_picture.dart';
import 'widgets.dart';

/// Live video of one camera with the controls that sit on the picture:
/// the mouse wheel zooms into the picture; buttons turn on the PTZ pad
/// (and pointing by clicking), trigger an output, play the camera's sound
/// with its volume, talk through the camera's speaker, and show or hide
/// the analytics outlines. Each button
/// only shows when the camera has that ability. Used by live tiles and
/// the camera page.
class LiveCameraVideo extends StatefulWidget {
  const LiveCameraVideo({
    super.key,
    required this.board,
    required this.cameraId,
    required this.video,
    this.controls,
    this.compact = false,
    this.cover = false,
    this.onReplay,
    this.soundMark = false,
    this.zoomKey,
  });

  /// Keeps the picture's digital zoom by this key, such as the tile's
  /// place in a view, so it is still zoomed after another page.
  final Object? zoomKey;

  /// Plays the last 30 seconds; null hides the button.
  final VoidCallback? onReplay;

  /// Marks a camera that sends sound with a microphone at the bottom
  /// right, as live tiles do (see [SoundMark]).
  final bool soundMark;

  final Board board;
  final int cameraId;
  final Widget video;

  /// PTZ and outputs, for users who may use them; null for viewers.
  final PtzSource? controls;

  /// A live tile: smaller buttons, no hint line.
  final bool compact;

  /// True when the video fills the space, cropping the picture.
  final bool cover;

  @override
  State<LiveCameraVideo> createState() => _LiveCameraVideoState();
}

class _LiveCameraVideoState extends State<LiveCameraVideo> {
  bool _ptzOn = false;
  bool _ptz = false;
  bool _outputs = false;
  bool _talk = false;

  @override
  void initState() {
    super.initState();
    LiveTalk.instance.shown(widget.cameraId);
    _load();
  }

  @override
  void dispose() {
    LiveTalk.instance.hidden(widget.cameraId);
    super.dispose();
  }

  @override
  void didUpdateWidget(LiveCameraVideo old) {
    super.didUpdateWidget(old);
    if (old.cameraId != widget.cameraId) {
      LiveTalk.instance.hidden(old.cameraId);
      LiveTalk.instance.shown(widget.cameraId);
    }
    if (old.cameraId != widget.cameraId || old.controls != widget.controls) {
      _ptzOn = _ptz = _outputs = _talk = false;
      _load();
    }
  }

  Future<void> _load() async {
    final src = widget.controls;
    if (src == null) return;
    final id = widget.cameraId;
    final (info, relays, talk) = await (
      CameraCaps.ptz(src, id),
      CameraCaps.relays(src, id),
      src is TalkSource
          ? CameraCaps.talk(src as TalkSource, id)
          : Future.value(const TalkInfo(supported: false)),
    ).wait;
    if (!mounted || id != widget.cameraId) return;
    setState(() {
      _ptz = info.supported;
      _outputs = relays.isNotEmpty;
      _talk = talk.supported;
    });
  }

  double get _aspect {
    final s = widget.board.media.fullStream(widget.cameraId);
    return s != null && s.width > 0 && s.height > 0
        ? s.width / s.height
        : 16 / 9;
  }

  String get _name =>
      widget.board.tile(widget.cameraId)?.name ?? 'Camera ${widget.cameraId}';

  @override
  Widget build(BuildContext context) {
    final src = widget.controls;
    final boxSource = widget.board.source is LiveBoxSource
        ? widget.board.source as LiveBoxSource
        : null;
    final audio = widget.board.hasAudio(widget.cameraId);
    final ptzOn = _ptzOn && _ptz && src != null;
    // The video turns a camera's picture as an admin set it; what is
    // drawn or clicked on it follows.
    final turn = widget.board.turnOf(widget.cameraId);
    return Stack(
      fit: StackFit.expand,
      children: [
        PtzVideo(
          cameraId: widget.cameraId,
          source: src,
          aspect: _aspect,
          pointing: ptzOn,
          compact: widget.compact,
          cover: widget.cover,
          turn: turn,
          zoomKey: widget.zoomKey,
          child: boxSource == null
              ? widget.video
              : Stack(
                  fit: StackFit.expand,
                  children: [
                    widget.video,
                    BoxesOverlay(
                      boxes: LiveBoxes.of(boxSource),
                      cameraId: widget.cameraId,
                      aspect: _aspect,
                      cover: widget.cover,
                      turn: turn,
                    ),
                  ],
                ),
        ),
        Positioned(
          left: 8,
          bottom: 8,
          // While the operator talks through this camera, its buttons
          // stay on the picture, so how to stop is always in sight.
          child: ListenableBuilder(
            listenable: LiveTalk.instance,
            builder: (context, bar) => LiveTalk.instance.on(widget.cameraId)
                ? bar!
                : HoverOnly(child: bar!),
            child: _ControlBar(
              compact: widget.compact,
              children: [
                if (widget.onReplay != null)
                  _BarButton(
                    tooltip: 'Instant replay · 30 seconds',
                    icon: Icons.replay_30,
                    compact: widget.compact,
                    onPressed: widget.onReplay!,
                  ),
                if (_ptz && src != null)
                  _BarButton(
                    tooltip: ptzOn ? 'Hide PTZ controls' : 'PTZ controls',
                    icon: Icons.control_camera,
                    label: 'PTZ',
                    on: ptzOn,
                    compact: widget.compact,
                    onPressed: () => setState(() => _ptzOn = !_ptzOn),
                  ),
                if (_outputs && src != null)
                  _BarButton(
                    tooltip: 'Outputs',
                    icon: Icons.power_settings_new,
                    compact: widget.compact,
                    onPressed: () => showOutputs(
                      context,
                      source: src,
                      cameraId: widget.cameraId,
                      cameraName: _name,
                    ),
                  ),
                if (audio)
                  _AudioButton(
                    cameraId: widget.cameraId,
                    compact: widget.compact,
                  ),
                if (_talk && src is TalkSource)
                  TalkButton(
                    source: src as TalkSource,
                    cameraId: widget.cameraId,
                    compact: widget.compact,
                  ),
                if (boxSource != null)
                  ListenableBuilder(
                    listenable: OverlayPrefs.instance,
                    builder: (context, _) {
                      final on = OverlayPrefs.instance.showsBoxes(
                        widget.cameraId,
                      );
                      return _BarButton(
                        tooltip: on
                            ? 'Hide analytics outlines'
                            : 'Show analytics outlines',
                        icon: on
                            ? Icons.center_focus_strong
                            : Icons.center_focus_weak,
                        on: on,
                        compact: widget.compact,
                        onPressed: () =>
                            OverlayPrefs.instance.toggleBoxes(widget.cameraId),
                      );
                    },
                  ),
              ],
            ),
          ),
        ),
        // The PTZ pad takes the corner while it is on.
        if (audio && widget.soundMark && !ptzOn)
          const Positioned(right: 8, bottom: 8, child: SoundMark()),
        if (ptzOn)
          Positioned(
            right: 8,
            bottom: widget.compact ? 8 : 64,
            child: HoverOnly(
              child: PtzPanel(
                source: src,
                cameraId: widget.cameraId,
                compact: true,
                turn: turn,
              ),
            ),
          ),
      ],
    );
  }
}

/// A small microphone on a live tile whose camera sends sound, so it is
/// clear which cameras can be listened to before hovering over them.
class SoundMark extends StatelessWidget {
  const SoundMark({super.key});

  static const text = 'This camera has sound';

  @override
  Widget build(BuildContext context) => Tooltip(
    message: text,
    // Said once, as its own item, rather than run into the tile's name.
    excludeFromSemantics: true,
    child: Semantics(
      container: true,
      label: text,
      child: const DecoratedBox(
        key: ValueKey('sound-mark'),
        decoration: BoxDecoration(
          color: Color(0x99000000),
          borderRadius: BorderRadius.all(Radius.circular(4)),
        ),
        child: Padding(
          padding: EdgeInsets.all(3),
          child: Icon(Icons.mic, size: 16, color: VideoColors.text),
        ),
      ),
    ),
  );
}

/// The see-through strip of buttons on the picture.
class _ControlBar extends StatelessWidget {
  const _ControlBar({required this.children, required this.compact});

  final List<Widget> children;
  final bool compact;

  @override
  Widget build(BuildContext context) {
    if (children.isEmpty) return const SizedBox.shrink();
    return Material(
      color: Colors.black54,
      shape: const StadiumBorder(),
      clipBehavior: Clip.antiAlias,
      child: Padding(
        padding: EdgeInsets.symmetric(horizontal: compact ? 2 : 4),
        child: Row(mainAxisSize: MainAxisSize.min, children: children),
      ),
    );
  }
}

class _BarButton extends StatelessWidget {
  const _BarButton({
    required this.tooltip,
    required this.icon,
    required this.onPressed,
    required this.compact,
    this.label,
    this.on = false,
  });

  final String tooltip;
  final IconData icon;
  final String? label;
  final bool on, compact;
  final VoidCallback onPressed;

  @override
  Widget build(BuildContext context) {
    final color = on ? VideoColors.on : VideoColors.text;
    if (label != null && !compact) {
      return Semantics(
        toggled: on,
        child: TextButton.icon(
          style: TextButton.styleFrom(
            foregroundColor: color,
            backgroundColor: on ? Colors.white12 : null,
            minimumSize: Size(0, onVideoButtonSize(context, compact: false)),
          ).merge(onVideoButtonStyle),
          onPressed: onPressed,
          icon: Icon(icon, size: 20),
          label: Text(label!),
        ),
      );
    }
    final side = onVideoButtonSize(context, compact: compact);
    return IconButton(
      tooltip: tooltip,
      isSelected: on,
      color: color,
      selectedIcon: Icon(icon, color: color),
      style: onVideoButtonStyle,
      padding: EdgeInsets.zero,
      constraints: BoxConstraints.tightFor(width: side, height: side),
      iconSize: compact ? 20 : 24,
      onPressed: onPressed,
      icon: Icon(icon),
    );
  }
}

/// Plays or mutes the camera's sound; while it plays, a volume slider.
class _AudioButton extends StatelessWidget {
  const _AudioButton({required this.cameraId, required this.compact});

  final int cameraId;
  final bool compact;

  @override
  Widget build(BuildContext context) {
    final audio = LiveAudio.instance;
    return ListenableBuilder(
      listenable: audio,
      builder: (context, _) {
        final on = audio.listening(cameraId);
        return Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            _BarButton(
              tooltip: on ? 'Mute the camera\'s sound' : 'Listen to the camera',
              icon: on ? Icons.volume_up : Icons.volume_off,
              on: on,
              compact: compact,
              onPressed: () => audio.toggle(cameraId),
            ),
            if (on)
              SizedBox(
                width: compact ? 80 : 120,
                child: SliderTheme(
                  data: SliderTheme.of(context).copyWith(
                    activeTrackColor: VideoColors.on,
                    inactiveTrackColor: Colors.white24,
                    thumbColor: Colors.white,
                    overlayShape: SliderComponentShape.noOverlay,
                    trackHeight: 3,
                  ),
                  child: Slider(
                    value: audio.volume,
                    semanticFormatterCallback: (v) =>
                        'Volume ${(v * 100).round()}%',
                    onChanged: (v) => audio.volume = v,
                  ),
                ),
              ),
          ],
        );
      },
    );
  }
}

/// Talks through the camera's speaker, or stops. While talking it is red,
/// with the microphone on; a reason shows if the camera ends it.
class TalkButton extends StatelessWidget {
  const TalkButton({
    super.key,
    required this.source,
    required this.cameraId,
    required this.compact,
  });

  final TalkSource source;
  final int cameraId;
  final bool compact;

  static const startText = 'Talk through the camera\'s speaker';
  static const stopText = 'Stop talking';

  @override
  Widget build(BuildContext context) {
    final talk = LiveTalk.instance;
    return ListenableBuilder(
      listenable: talk,
      builder: (context, _) {
        final on = talk.on(cameraId);
        final live = talk.talking(cameraId);
        final side = onVideoButtonSize(context, compact: compact);
        final button = IconButton(
          tooltip: on ? stopText : startText,
          isSelected: on,
          style: onVideoButtonStyle.merge(
            IconButton.styleFrom(
              backgroundColor: live ? VideoColors.talking : null,
            ),
          ),
          color: VideoColors.text,
          padding: EdgeInsets.zero,
          constraints: BoxConstraints.tightFor(width: side, height: side),
          iconSize: compact ? 20 : 24,
          icon: const Icon(Icons.mic_none),
          selectedIcon: on && !live
              ? SizedBox(
                  width: compact ? 14 : 18,
                  height: compact ? 14 : 18,
                  child: const CircularProgressIndicator(
                    strokeWidth: 2,
                    color: VideoColors.text,
                  ),
                )
              : const Icon(Icons.mic, color: VideoColors.text),
          onPressed: () {
            final messenger = ScaffoldMessenger.maybeOf(context);
            talk.toggle(
              source,
              cameraId,
              onError: (why) => messenger?.showSnackBar(
                SnackBar(content: Text('Talking stopped: $why')),
              ),
            );
          },
        );
        if (!live || compact) return button;
        return Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            button,
            const Padding(
              padding: EdgeInsets.symmetric(horizontal: 6),
              child: Text(
                'Talking',
                style: TextStyle(
                  color: VideoColors.text,
                  fontWeight: FontWeight.w600,
                ),
              ),
            ),
          ],
        );
      },
    );
  }
}

/// Draws the analytics' outlines over the picture: people, vehicles and
/// other analytics objects (never plain motion), each labelled. Follows the app's setting and the camera's
/// own toggle.
class BoxesOverlay extends StatefulWidget {
  const BoxesOverlay({
    super.key,
    required this.boxes,
    required this.cameraId,
    required this.aspect,
    this.cover = false,
    this.turn = 0,
  });

  final LiveBoxes boxes;
  final int cameraId;
  final double aspect;
  final bool cover;

  /// How far the app turns the picture, clockwise (see TurnedPicture).
  final int turn;

  @override
  State<BoxesOverlay> createState() => _BoxesOverlayState();
}

class _BoxesOverlayState extends State<BoxesOverlay> {
  bool _watching = false;

  /// Whether the page shows: a hidden page, such as a tab kept behind
  /// Live, asks for no outlines.
  bool _shown = true;

  @override
  void initState() {
    super.initState();
    OverlayPrefs.instance.addListener(_sync);
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _shown = TickerMode.valuesOf(context).enabled;
    _follow();
  }

  @override
  void didUpdateWidget(BoxesOverlay old) {
    super.didUpdateWidget(old);
    if (old.boxes != widget.boxes) {
      if (_watching) old.boxes.unwatch();
      _watching = false;
    }
    _follow();
  }

  /// Watches the outlines while they are wanted and the page shows.
  void _follow() {
    final want = _shown && OverlayPrefs.instance.showsBoxes(widget.cameraId);
    if (want == _watching) return;
    _watching = want;
    want ? widget.boxes.watch() : widget.boxes.unwatch();
  }

  void _sync() {
    _follow();
    if (mounted) setState(() {});
  }

  @override
  void dispose() {
    OverlayPrefs.instance.removeListener(_sync);
    if (_watching) widget.boxes.unwatch();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    if (!_watching) return const SizedBox.shrink();
    return IgnorePointer(
      child: ListenableBuilder(
        listenable: widget.boxes,
        builder: (context, _) {
          final list = widget.boxes.boxesFor(widget.cameraId);
          if (list.isEmpty) return const SizedBox.shrink();
          return CustomPaint(
            painter: BoxesPainter(
              boxes: list,
              aspect: widget.aspect,
              cover: widget.cover,
              turn: widget.turn,
              font: DefaultTextStyle.of(context).style.fontFamily,
            ),
            size: Size.infinite,
          );
        },
      ),
    );
  }
}

/// Paints outlines, placed on the picture as the video fits it. On a
/// picture the app turns, the outlines turn with it and their labels stay
/// upright.
class BoxesPainter extends CustomPainter {
  BoxesPainter({
    required this.boxes,
    required this.aspect,
    this.cover = false,
    this.turn = 0,
    this.font,
  });

  final List<LiveBox> boxes;

  /// The picture's width over its height as the camera sends it.
  final double aspect;
  final bool cover;

  /// How far the app turns the picture, clockwise (see TurnedPicture).
  final int turn;

  /// The app's font, for the labels.
  final String? font;

  static Color colorOf(String kind) => switch (kind) {
    'person' => VideoColors.person,
    'vehicle' => VideoColors.vehicle,
    'motion' => VideoColors.motion,
    _ => VideoColors.other,
  };

  /// The picture's rectangle in a space of [size], as shown.
  Rect picture(Size size) =>
      TurnedPicture.pictureRect(size, aspect: aspect, turn: turn, cover: cover);

  /// Where [box] (on the picture the camera sends) is in a space of
  /// [size].
  Rect place(Rect box, Size size) {
    final pic = picture(size);
    final b = TurnedPicture.rectToShown(box, turn);
    return Rect.fromLTRB(
      pic.left + b.left * pic.width,
      pic.top + b.top * pic.height,
      pic.left + b.right * pic.width,
      pic.top + b.bottom * pic.height,
    );
  }

  @override
  void paint(Canvas canvas, Size size) {
    canvas.save();
    canvas.clipRect(Offset.zero & size);
    for (final b in boxes) {
      final r = place(b.box, size);
      final color = colorOf(b.kind);
      canvas.drawRect(
        r,
        Paint()
          ..color = color
          ..style = PaintingStyle.stroke
          ..strokeWidth = b.kind == 'motion' ? 1.5 : 2,
      );
      final text = TextPainter(
        text: TextSpan(
          text: b.score > 0
              ? '${b.label} ${(b.score * 100).round()}%'
              : b.label,
          style: TextStyle(
            fontFamily: font,
            color: Colors.black,
            fontSize: 11,
            fontWeight: FontWeight.w600,
          ),
        ),
        textDirection: TextDirection.ltr,
      )..layout();
      final top = r.top - text.height - 2 < 0 ? r.top : r.top - text.height - 2;
      final label = Rect.fromLTWH(r.left, top, text.width + 6, text.height + 2);
      canvas.drawRect(label, Paint()..color = color);
      text.paint(canvas, label.topLeft + const Offset(3, 1));
    }
    canvas.restore();
  }

  @override
  bool shouldRepaint(BoxesPainter old) =>
      old.boxes != boxes ||
      old.aspect != aspect ||
      old.cover != cover ||
      old.turn != turn;
}
