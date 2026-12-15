import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import 'camera_caps.dart';
import 'theme.dart';
import 'turned_picture.dart';

/// Pan, tilt and zoom controls for one camera. Shows nothing for a camera
/// that can't move. Hold a button to keep moving; a tap, Enter or Space
/// moves a short step.
class PtzPanel extends StatefulWidget {
  const PtzPanel({
    super.key,
    required this.source,
    required this.cameraId,
    this.compact = false,
    this.turn = 0,
  });

  final PtzSource source;
  final int cameraId;

  /// A small see-through pad laid over live video, for a tile.
  final bool compact;

  /// How far the app turns the camera's picture, clockwise (see
  /// TurnedPicture): the arrows move the picture the way they point as it
  /// is shown.
  final int turn;

  /// How often a held button repeats its move. The server tells the camera
  /// to stop a second after the last one.
  static const repeat = Duration(milliseconds: 400);

  @override
  State<PtzPanel> createState() => _PtzPanelState();
}

class _PtzPanelState extends State<PtzPanel> {
  PtzInfo? _info;
  String? _error;
  Timer? _timer;
  double _speed = 0.5;

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void didUpdateWidget(PtzPanel old) {
    super.didUpdateWidget(old);
    if (old.cameraId != widget.cameraId) {
      _halt();
      _info = null;
      _load();
    }
  }

  @override
  void dispose() {
    _halt();
    super.dispose();
  }

  Future<void> _load() async {
    try {
      final info = await CameraCaps.ptz(widget.source, widget.cameraId);
      if (mounted) setState(() => _info = info);
    } catch (e) {
      // A camera that can't be reached shows no controls, not an error:
      // the video already says it is offline.
      if (mounted) setState(() => _info = const PtzInfo(supported: false));
    }
  }

  void _fail(Object e) {
    if (!mounted) return;
    _timer?.cancel();
    _timer = null;
    setState(() => _error = errorText(e));
  }

  void _send(double pan, double tilt, double zoom) {
    final (p, t) = TurnedPicture.panTilt(widget.turn, pan, tilt);
    widget.source
        .ptzMove(
          widget.cameraId,
          pan: p * _speed,
          tilt: t * _speed,
          zoom: zoom * _speed,
        )
        .then((_) {
          if (mounted && _error != null) setState(() => _error = null);
        }, onError: _fail);
  }

  void _start(double pan, double tilt, double zoom) {
    _timer?.cancel();
    _send(pan, tilt, zoom);
    _timer = Timer.periodic(PtzPanel.repeat, (_) => _send(pan, tilt, zoom));
  }

  void _halt() {
    if (_timer == null) return;
    _timer!.cancel();
    _timer = null;
    widget.source.ptzStop(widget.cameraId).catchError(_fail);
  }

  void _nudge(double pan, double tilt, double zoom) {
    _start(pan, tilt, zoom);
    Timer(PtzPanel.repeat, _halt);
  }

  Future<void> _preset(PtzPreset p) async {
    try {
      await widget.source.ptzPreset(widget.cameraId, p.token);
      if (mounted) setState(() => _error = null);
    } catch (e) {
      _fail(e);
    }
  }

  Widget _button(String label, IconData icon, double p, double t, double z) =>
      _HoldButton(
        label: label,
        icon: icon,
        size: widget.compact ? 30 : 44,
        onStart: () => _start(p, t, z),
        onEnd: _halt,
        onNudge: () => _nudge(p, t, z),
      );

  @override
  Widget build(BuildContext context) {
    final info = _info;
    if (info == null || !info.supported) return const SizedBox.shrink();
    final d = widget.compact ? 30.0 : 44.0;
    final gap = SizedBox(width: d, height: d);
    final pad = Column(
      mainAxisSize: MainAxisSize.min,
      children: [
        Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            gap,
            _button('Tilt up', Icons.keyboard_arrow_up, 0, 1, 0),
            gap,
          ],
        ),
        Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            _button('Pan left', Icons.keyboard_arrow_left, -1, 0, 0),
            gap,
            _button('Pan right', Icons.keyboard_arrow_right, 1, 0, 0),
          ],
        ),
        Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            gap,
            _button('Tilt down', Icons.keyboard_arrow_down, 0, -1, 0),
            gap,
          ],
        ),
      ],
    );
    final zoom = Column(
      mainAxisSize: MainAxisSize.min,
      children: [
        _button('Zoom in', Icons.zoom_in, 0, 0, 1),
        SizedBox(height: widget.compact ? 4 : 8),
        _button('Zoom out', Icons.zoom_out, 0, 0, -1),
      ],
    );
    final theme = Theme.of(context);
    if (widget.compact) {
      return Material(
        color: Colors.black54,
        borderRadius: BorderRadius.circular(12),
        child: Padding(
          padding: const EdgeInsets.all(6),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              pad,
              const SizedBox(width: 6),
              zoom,
              if (info.presets.isNotEmpty)
                PopupMenuButton<PtzPreset>(
                  tooltip: 'Go to preset',
                  iconColor: Colors.white,
                  icon: const Icon(Icons.bookmark_outline, size: 20),
                  onSelected: _preset,
                  itemBuilder: (_) => [
                    for (final p in info.presets)
                      PopupMenuItem(value: p, child: Text(p.name)),
                  ],
                ),
              if (_error != null)
                Tooltip(
                  message: _error!,
                  child: const Padding(
                    padding: EdgeInsets.only(left: 4),
                    child: Icon(
                      Icons.error_outline,
                      color: VideoColors.error,
                      size: 20,
                    ),
                  ),
                ),
            ],
          ),
        ),
      );
    }
    return Material(
      color: VideoColors.panel,
      child: Theme(
        data: theme.copyWith(
          colorScheme: theme.colorScheme.copyWith(
            primary: Colors.white,
            onSurface: Colors.white,
            onSurfaceVariant: Colors.white70,
            outline: Colors.white54,
          ),
          textTheme: theme.textTheme.apply(
            bodyColor: Colors.white,
            displayColor: Colors.white,
          ),
          iconTheme: const IconThemeData(color: Colors.white),
        ),
        child: Padding(
          padding: const EdgeInsets.fromLTRB(16, 8, 16, 8),
          child: Wrap(
            spacing: 24,
            runSpacing: 8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              pad,
              zoom,
              Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    'Speed',
                    style: theme.textTheme.labelLarge?.copyWith(
                      color: Colors.white,
                    ),
                  ),
                  SizedBox(
                    width: 180,
                    child: Slider(
                      value: _speed,
                      min: 0.1,
                      max: 1,
                      divisions: 9,
                      label: '${(_speed * 100).round()}%',
                      onChanged: (v) => setState(() => _speed = v),
                    ),
                  ),
                  if (info.presets.isNotEmpty)
                    MenuAnchor(
                      menuChildren: [
                        for (final p in info.presets)
                          MenuItemButton(
                            onPressed: () => _preset(p),
                            child: Text(p.name),
                          ),
                      ],
                      builder: (context, ctl, _) => OutlinedButton.icon(
                        onPressed: () => ctl.isOpen ? ctl.close() : ctl.open(),
                        icon: const Icon(Icons.bookmark_outline),
                        label: const Text('Go to preset'),
                      ),
                    ),
                ],
              ),
              if (_error != null)
                ConstrainedBox(
                  constraints: const BoxConstraints(maxWidth: 320),
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      const Icon(Icons.error_outline, color: VideoColors.error),
                      const SizedBox(width: 8),
                      Flexible(
                        child: Text(
                          _error!,
                          style: const TextStyle(color: VideoColors.error),
                        ),
                      ),
                    ],
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }
}

/// A 44px round button that acts while held. Screen readers and keyboards
/// get a short step instead, as they can't hold.
class _HoldButton extends StatefulWidget {
  const _HoldButton({
    required this.label,
    required this.icon,
    required this.onStart,
    required this.onEnd,
    required this.onNudge,
    this.size = 44,
  });

  final String label;
  final IconData icon;
  final double size;
  final VoidCallback onStart, onEnd, onNudge;

  @override
  State<_HoldButton> createState() => _HoldButtonState();
}

class _HoldButtonState extends State<_HoldButton> {
  bool _held = false;
  bool _focused = false;

  void _down() {
    setState(() => _held = true);
    widget.onStart();
  }

  void _up() {
    if (!_held) return;
    setState(() => _held = false);
    widget.onEnd();
  }

  @override
  Widget build(BuildContext context) {
    final fg = Colors.white;
    return Tooltip(
      message: widget.label,
      child: Semantics(
        button: true,
        label: widget.label,
        onTap: widget.onNudge,
        excludeSemantics: true,
        child: FocusableActionDetector(
          onShowFocusHighlight: (v) => setState(() => _focused = v),
          shortcuts: const {
            SingleActivator(LogicalKeyboardKey.enter): ActivateIntent(),
            SingleActivator(LogicalKeyboardKey.space): ActivateIntent(),
          },
          actions: {
            ActivateIntent: CallbackAction<ActivateIntent>(
              onInvoke: (_) {
                widget.onNudge();
                return null;
              },
            ),
          },
          child: Listener(
            onPointerDown: (_) => _down(),
            onPointerUp: (_) => _up(),
            onPointerCancel: (_) => _up(),
            child: AnimatedContainer(
              duration: const Duration(milliseconds: 100),
              width: widget.size,
              height: widget.size,
              decoration: BoxDecoration(
                shape: BoxShape.circle,
                color: _held ? Colors.white24 : Colors.white10,
                border: Border.all(
                  color: _focused ? fg : Colors.white38,
                  width: _focused ? 2 : 1,
                ),
              ),
              child: Icon(widget.icon, color: fg, size: widget.size * 0.64),
            ),
          ),
        ),
      ),
    );
  }
}
