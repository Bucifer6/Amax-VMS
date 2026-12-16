import 'dart:typed_data';

import 'package:flutter/foundation.dart' show SynchronousFuture;
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../api/alarm_pictures.dart';
import '../api/client.dart';
import '../api/models.dart';
import 'theme.dart';
import 'turned_picture.dart';

/// The pictures of alarms kept in memory, so lists that build again
/// don't fetch them again: the most recently used [maxPictures], and
/// which alarms the server has none for. One for each source (a server,
/// or the fleet of servers, whose alarm ids are the app's own).
class AlarmPictureCache {
  AlarmPictureCache._(this.source);

  final AlarmPictureSource source;

  static final _caches = Expando<AlarmPictureCache>('alarm pictures');

  /// The cache for [source]; null when it keeps no pictures.
  static AlarmPictureCache? of(Object source) => source is AlarmPictureSource
      ? _caches[source] ??= AlarmPictureCache._(source)
      : null;

  /// About 20 to 40 KB each.
  static const maxPictures = 300;
  static const maxMissing = 2000;

  // Both in the order last used, oldest first.
  final _pictures = <int, Uint8List>{};
  final _missing = <int>{};
  final _loading = <int, Future<Uint8List?>>{};

  /// The picture of alarm [id] if it has been read, else null.
  Uint8List? peek(int id) {
    final p = _pictures.remove(id);
    if (p != null) _pictures[id] = p;
    return p;
  }

  /// Whether the server said alarm [id] has no picture.
  bool missing(int id) => _missing.contains(id);

  /// The picture of alarm [id], read once however often it is asked for;
  /// null when it has none, the server keeps none, or it can't be read
  /// now (asked again, it tries again).
  Future<Uint8List?> load(int id) {
    final have = peek(id);
    if (have != null) return SynchronousFuture(have);
    if (_missing.contains(id)) return SynchronousFuture(null);
    return _loading[id] ??= _read(id);
  }

  Future<Uint8List?> _read(int id) async {
    try {
      final p = await source.alarmPicture(id);
      _pictures[id] = p;
      while (_pictures.length > maxPictures) {
        _pictures.remove(_pictures.keys.first);
      }
      return p;
    } on ApiException catch (e) {
      // None kept, the alarm is gone, or the server keeps no pictures (in
      // a fleet, a server the app can't ask for them answers 501).
      if (e.statusCode == 404 || e.statusCode == 501 || olderServer(e)) {
        _missing.add(id);
        while (_missing.length > maxMissing) {
          _missing.remove(_missing.first);
        }
      }
      return null;
    } catch (_) {
      // Not reachable now: the next look tries again.
      return null;
    } finally {
      _loading.remove(id);
    }
  }
}

/// The picture of the camera's view from when an alarm or event started,
/// in a 16:9 box on black: whole (never cut), turned as the camera's live
/// video is, with a spinner while it loads. Without one (older servers,
/// alarms not from a camera, or [show] off), the box shows the kind's
/// icon instead. With [onPlay], selecting it (or Enter on it) plays the
/// event's 30 second replay.
class EventPicture extends StatefulWidget {
  const EventPicture({
    super.key,
    required this.alarm,
    required this.source,
    this.turn = 0,
    this.show = true,
    this.onPlay,
    this.label = '',
    this.iconSize = 32,
    this.badge = true,
  });

  final Alarm alarm;

  /// Where alarm pictures come from: the board's source.
  final Object source;

  /// How far the app turns the camera's picture (see [Camera.turn]).
  final int turn;

  /// False shows only the kind's icon, as when pictures are switched off.
  final bool show;
  final VoidCallback? onPlay;

  /// What the event is, for screen readers: "Person, Gate, 14:02:10".
  final String label;
  final double iconSize;

  /// Marks a picture that plays with a replay sign in its corner; off for
  /// pictures too small to fit one.
  final bool badge;

  static const replayLabel = 'Replay 30 seconds';

  @override
  State<EventPicture> createState() => _EventPictureState();
}

class _EventPictureState extends State<EventPicture> {
  Uint8List? _bytes;
  bool _loading = false;

  /// Counts loads, so an answer for an alarm no longer shown is dropped.
  int _run = 0;

  AlarmPictureCache? get _cache => AlarmPictureCache.of(widget.source);

  bool get _wanted => widget.show && widget.alarm.hasPicture;

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void didUpdateWidget(EventPicture old) {
    super.didUpdateWidget(old);
    if (old.alarm.id != widget.alarm.id ||
        old.alarm.hasPicture != widget.alarm.hasPicture ||
        old.show != widget.show ||
        !identical(old.source, widget.source)) {
      _bytes = null;
      _loading = false;
      _load();
    }
  }

  void _load() {
    final cache = _cache;
    final run = ++_run;
    if (!_wanted || cache == null) return;
    final have = cache.peek(widget.alarm.id);
    if (have != null) {
      _bytes = have;
      return;
    }
    if (cache.missing(widget.alarm.id)) return;
    _loading = true;
    cache.load(widget.alarm.id).then((p) {
      if (!mounted || run != _run) return;
      setState(() {
        _bytes = p;
        _loading = false;
      });
    });
  }

  Widget _icon(BuildContext context) => Center(
    child: Icon(
      alarmKindIcon(widget.alarm.kind),
      size: widget.iconSize,
      color: VideoColors.text.withValues(alpha: 0.75),
    ),
  );

  @override
  Widget build(BuildContext context) {
    final bytes = _wanted ? _bytes : null;
    final Widget picture;
    if (bytes != null) {
      picture = TurnedPicture(
        turn: widget.turn,
        child: Image.memory(
          bytes,
          fit: BoxFit.contain,
          gaplessPlayback: true,
          errorBuilder: (context, _, _) => _icon(context),
        ),
      );
    } else if (_wanted && _loading) {
      picture = const Center(
        child: SizedBox.square(
          dimension: 20,
          child: CircularProgressIndicator(
            strokeWidth: 2,
            color: VideoColors.text,
          ),
        ),
      );
    } else {
      picture = _icon(context);
    }
    final play = widget.onPlay;
    final box = AspectRatio(
      aspectRatio: 16 / 9,
      child: ClipRRect(
        borderRadius: BorderRadius.circular(Corners.small),
        child: ColoredBox(
          color: Colors.black,
          child: Stack(
            fit: StackFit.expand,
            children: [
              picture,
              if (play != null && widget.badge)
                const Positioned(
                  right: Space.xs,
                  bottom: Space.xs,
                  child: DecoratedBox(
                    decoration: BoxDecoration(
                      color: VideoColors.shade,
                      shape: BoxShape.circle,
                    ),
                    child: Padding(
                      padding: EdgeInsets.all(Space.xxs),
                      child: Icon(
                        Icons.replay_30,
                        size: 18,
                        color: VideoColors.text,
                      ),
                    ),
                  ),
                ),
            ],
          ),
        ),
      ),
    );
    final what = widget.label.isEmpty ? '' : '${widget.label}. ';
    if (play == null) {
      return Semantics(
        image: bytes != null,
        label: bytes != null
            ? '${what}Picture from when it started'
            : '${what}No picture',
        excludeSemantics: true,
        child: box,
      );
    }
    return Semantics(
      button: true,
      label: '$what${EventPicture.replayLabel}',
      onTap: play,
      excludeSemantics: true,
      child: Tooltip(
        message: EventPicture.replayLabel,
        child: Material(
          type: MaterialType.transparency,
          child: InkWell(
            onTap: play,
            borderRadius: BorderRadius.circular(Corners.small),
            child: box,
          ),
        ),
      ),
    );
  }
}

/// Whether the Event monitor shows event pictures, kept on this device.
/// They are always off while "Save data" is on.
class EventPicturesChoice extends ValueNotifier<bool> {
  EventPicturesChoice() : super(true);

  static const _key = 'events.pictures';
  bool _loaded = false;

  /// Reads the choice once; on a device that can't keep it, pictures stay
  /// on.
  Future<void> load() async {
    if (_loaded) return;
    _loaded = true;
    try {
      final p = await SharedPreferences.getInstance();
      value = p.getBool(_key) ?? true;
    } catch (_) {}
  }

  Future<void> set(bool on) async {
    value = on;
    try {
      final p = await SharedPreferences.getInstance();
      await p.setBool(_key, on);
    } catch (_) {}
  }
}

/// The app's one choice of pictures in the Event monitor.
final eventPictures = EventPicturesChoice();
