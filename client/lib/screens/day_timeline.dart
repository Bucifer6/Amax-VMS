import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/foundation.dart' show listEquals;
import 'package:flutter/gestures.dart'
    show GestureBinding, PointerScrollEvent, PointerSignalEvent;
import 'package:flutter/rendering.dart' show RenderStack;
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../api/activity.dart';
import '../api/client.dart' show ApiException, olderServer;
import '../api/models.dart';
import '../state/timeline.dart';
import '../state/timeline.dart' as tl show clock;
import '../ui/keyboard.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';

/// Loads what a camera's timeline shows from [from] to [to]: from the
/// server's activity list ([activity]) when it has one, else from its
/// alarm list ([alarms]), as servers up to 0.19.1 have only that. Never
/// fails, so the timeline still shows the recordings. A server without
/// the activity list gives an answer marked [CameraActivity.fromAlarms],
/// so the key says some activity may be missing. When a list couldn't
/// be read for another reason (the connection dropped, or the server
/// failed), the answer is marked [CameraActivity.failed] instead, so the
/// key offers to try again rather than suggesting an update.
/// [recordMode] is the camera's, for the key.
Future<CameraActivity> loadTimelineActivity(
  DateTime from,
  DateTime to, {
  Future<CameraActivity> Function(DateTime from, DateTime to)? activity,
  Future<List<Alarm>> Function(DateTime from, DateTime to)? alarms,
  String recordMode = '',
}) async {
  if (activity != null) {
    try {
      return await activity(from, to);
    } catch (e) {
      if (!_noActivityList(e)) {
        return CameraActivity(recordMode: recordMode, failed: true);
      }
    }
  }
  if (alarms != null) {
    try {
      return CameraActivity.fromAlarms(
        await alarms(from, to),
        recordMode: recordMode,
      );
    } catch (_) {
      // Recordings still play without the markers.
      return CameraActivity(
        recordMode: recordMode,
        fromAlarms: true,
        failed: true,
      );
    }
  }
  return CameraActivity(recordMode: recordMode, fromAlarms: true);
}

/// The longest stretch the server sends activity for in one answer.
const activityPiece = Duration(days: 7);

/// [loadTimelineActivity] for any stretch: one longer than
/// [activityPiece] is read in pieces of at most that, together, and
/// joined.
Future<CameraActivity> loadActivityInPieces(
  DateTime from,
  DateTime to, {
  Future<CameraActivity> Function(DateTime from, DateTime to)? activity,
  Future<List<Alarm>> Function(DateTime from, DateTime to)? alarms,
  String recordMode = '',
}) async {
  final pieces = <(DateTime, DateTime)>[];
  for (var a = from; a.isBefore(to); a = a.add(activityPiece)) {
    final b = a.add(activityPiece);
    pieces.add((a, b.isBefore(to) ? b : to));
  }
  if (pieces.length <= 1) {
    return loadTimelineActivity(
      from,
      to,
      activity: activity,
      alarms: alarms,
      recordMode: recordMode,
    );
  }
  final parts = await Future.wait([
    for (final (a, b) in pieces)
      loadTimelineActivity(
        a,
        b,
        activity: activity,
        alarms: alarms,
        recordMode: recordMode,
      ),
  ]);
  return joinActivity(parts);
}

/// The answers for stretches one after another, as one: their activity
/// and alarms together (periods cut where the stretches meet join again
/// on the timeline, see [mergeActivity]), the camera's settings from the
/// last, and each mark ([CameraActivity.truncated], [CameraActivity.failed]
/// and [CameraActivity.fromAlarms]) if any had it.
CameraActivity joinActivity(List<CameraActivity> parts) {
  if (parts.length == 1) return parts.single;
  final last = parts.last;
  final seen = <int>{};
  return CameraActivity(
    activity: [for (final p in parts) ...p.activity]
      ..sort((a, b) => a.start.compareTo(b.start)),
    alarms: [
      for (final p in parts)
        for (final a in p.alarms)
          // An alarm going on where two stretches meet is in both.
          if (a.id == 0 || seen.add(a.id)) a,
    ]..sort((a, b) => b.start.compareTo(a.start)),
    recordMode: last.recordMode,
    preEventSeconds: last.preEventSeconds,
    postEventSeconds: last.postEventSeconds,
    motionSource: last.motionSource,
    historyFrom: last.historyFrom,
    historyDays: last.historyDays,
    truncated: parts.any((p) => p.truncated),
    fromAlarms: parts.any((p) => p.fromAlarms),
    failed: parts.any((p) => p.failed),
  );
}

/// Whether [e] says the server has no activity list: it is 0.19.1 or
/// older ([olderServer]), or, in a fleet, a server's link has no such
/// call (501).
bool _noActivityList(Object e) =>
    olderServer(e) || e is ApiException && e.statusCode == 501;

/// The colour a band of activity is drawn in.
Color bandColour(StateColors c, ActivityBand band) => switch (band) {
  ActivityBand.motion => c.motionVideo,
  ActivityBand.analytics => c.analyticsVideo,
  ActivityBand.vehicle => c.vehicleVideo,
  ActivityBand.person => c.personVideo,
};

/// The playhead's colours: a [line] edged each side in [edge]. Every
/// colour the bar draws is far from one of the two, so it shows over
/// the grey track, blue video and each activity colour alike (red
/// motion among them, so it can't be red).
({Color line, Color edge}) playheadColours(ColorScheme scheme) =>
    (line: scheme.onSurface, edge: scheme.surface);

/// A band of activity in words, as the key names it.
String bandLabel(ActivityBand band) => switch (band) {
  ActivityBand.motion => 'Motion',
  ActivityBand.analytics => 'Other analytics',
  ActivityBand.vehicle => 'Vehicle',
  ActivityBand.person => 'Person',
};

IconData bandIcon(ActivityBand band) => switch (band) {
  ActivityBand.motion => alarmKindIcon('motion'),
  ActivityBand.analytics => alarmKindIcon('object'),
  ActivityBand.vehicle => alarmKindIcon('vehicle'),
  ActivityBand.person => alarmKindIcon('person'),
};

const _months = [
  'January',
  'February',
  'March',
  'April',
  'May',
  'June',
  'July',
  'August',
  'September',
  'October',
  'November',
  'December',
];

/// [day] as "15 December", on [zone]'s clock.
String dayName(DateTime day, {ClockZone zone = ClockZone.local}) {
  final l = zone.wall(day);
  return '${l.day} ${_months[l.month - 1]}';
}

/// [t] as 14:02, or 14:02:10 when it isn't on the minute. The [end] of a
/// day reads 24:00.
String shortClock(
  DateTime t, {
  bool end = false,
  ClockZone zone = ClockZone.local,
}) {
  final l = zone.wall(t);
  String two(int n) => '$n'.padLeft(2, '0');
  if (end && l.hour == 0 && l.minute == 0 && l.second == 0) return '24:00';
  final hm = '${two(l.hour)}:${two(l.minute)}';
  return l.second == 0 ? hm : '$hm:${two(l.second)}';
}

String _count(int n, String one, String many) => '$n ${n == 1 ? one : many}';

/// The timeline of [day] in words, for screen readers: "Recordings
/// timeline, 15 December: 42 motion periods, 3 people, 1 vehicle,
/// 3 alarms, 6 h 12 min recorded".
String timelineSummary(
  TimelineModel m,
  DateTime day, {
  int bookmarks = 0,
  ClockZone zone = ClockZone.local,
}) {
  final parts = <String>[
    if (m.count(ActivityBand.motion) case final n when n > 0)
      _count(n, 'motion period', 'motion periods'),
    if (m.count(ActivityBand.person) case final n when n > 0)
      _count(n, 'person', 'people'),
    if (m.count(ActivityBand.vehicle) case final n when n > 0)
      _count(n, 'vehicle', 'vehicles'),
    if (m.count(ActivityBand.analytics) case final n when n > 0)
      _count(n, 'other detection', 'other detections'),
  ];
  if (parts.isEmpty) parts.add('no activity');
  parts.add(
    m.alarms.isEmpty ? 'no alarms' : _count(m.alarms.length, 'alarm', 'alarms'),
  );
  final recorded = m.recordedLength;
  parts.add(
    recorded == Duration.zero
        ? 'nothing recorded'
        : '${formatLength(recorded)} recorded',
  );
  if (bookmarks > 0) parts.add(_count(bookmarks, 'bookmark', 'bookmarks'));
  // A model of several days names its first and last.
  final last = m.to.subtract(const Duration(milliseconds: 1));
  final days = m.to.difference(m.from) > const Duration(hours: 25)
      ? '${dayName(m.from, zone: zone)} to ${dayName(last, zone: zone)}'
      : dayName(day, zone: zone);
  return 'Recordings timeline, $days: ${parts.join(', ')}.';
}

/// What the timeline shows at [t], for the bubble on hover or a long
/// press: "Person 14:02:10 to 14:02:45 (35 s)", "Recorded, no events
/// 14:01 to 14:02", "Not recorded 03:00 to 07:15" or "Alarm: Tampering
/// at 12:00:00". [pixel] is the time one pixel covers, so short periods
/// and markers can be pointed at; [underBar] reads the alarm markers
/// first. Null where there is nothing to say, such as later today.
String? timelineTip(
  TimelineModel m,
  DateTime t, {
  Duration pixel = Duration.zero,
  bool underBar = false,
  ClockZone zone = ClockZone.local,
}) {
  if (t.isBefore(m.from) || !t.isBefore(m.to) || t.isAfter(m.now)) {
    return null;
  }
  String short(DateTime t, {bool end = false}) =>
      shortClock(t, end: end, zone: zone);
  if (underBar) {
    final a = m.alarmNear(t, pixel * 7);
    if (a != null) {
      return 'Alarm: ${alarmKindLabel(a.kind)} at ${clock(a.start, zone: zone)}';
    }
  }
  final piece = m.pieceAt(t, slack: pixel * 3);
  if (piece != null) {
    final at = piece.contains(t) ? t : piece.start;
    final span =
        m.spanAt(at, piece.band) ?? m.spanAt(t, piece.band, slack: pixel * 3);
    if (span != null) {
      return _activityTip(span, recorded: piece.recorded, zone: zone);
    }
  }
  final quiet = m.quietAround(t);
  if (quiet != null) {
    final (a, b) = quiet;
    final range = '${short(a)} to ${short(b, end: true)}';
    final history = m.info.historyFrom;
    if (history != null && t.isBefore(history)) {
      return 'Recorded $range. Activity this old isn\'t kept.';
    }
    return '${recordedLabel(m.info)} $range';
  }
  final gap = m.gapAround(t);
  if (gap != null) {
    return 'Not recorded ${short(gap.$1)} to ${short(gap.$2, end: true)}';
  }
  return null;
}

/// The bubble at [t] inside [unavailable] time with no recording in
/// [spans]: "Disk not connected 10:00 to 12:00". Null elsewhere.
String? unavailableTip(
  List<(DateTime, DateTime)> unavailable,
  List<RecordingSpan> spans,
  DateTime t, {
  ClockZone zone = ClockZone.local,
}) {
  if (spans.any((s) => s.contains(t))) return null;
  for (final (a, b) in unavailable) {
    if (!t.isBefore(a) && t.isBefore(b)) {
      return 'Disk not connected ${shortClock(a, zone: zone)} to '
          '${shortClock(b, end: true, zone: zone)}';
    }
  }
  return null;
}

/// The key's word for recorded video without activity: cameras that keep
/// only the video around events record a little before and after them.
String recordedLabel(CameraActivity info) =>
    info.onEvents ? 'Recorded before and after events' : 'Recorded, no events';

String _activityTip(
  ActivitySpan s, {
  required bool recorded,
  ClockZone zone = ClockZone.local,
}) {
  String clock(DateTime t) => tl.clock(t, zone: zone);
  final band = bandOf(s.kind);
  final name = band == ActivityBand.analytics
      ? alarmKindLabel(s.kind)
      : bandLabel(band);
  final length = s.end.difference(s.start);
  final String when;
  if (s.open) {
    when = '$name ${clock(s.start)} to now (${formatLength(length)})';
  } else if (length < momentLength) {
    when = '$name at ${clock(s.start)}';
  } else {
    when =
        '$name ${clock(s.start)} to ${clock(s.end)} (${formatLength(length)})';
  }
  if (recorded) return when;
  return s.kind == 'motion' && !s.kept
      ? '$when, not recorded: this camera keeps video only around detections'
      : '$when, not recorded';
}

/// A camera's timeline: grey where nothing was recorded, blue where video
/// was, and motion and detections in their colours over it (an outline
/// where no video was kept). Alarms are marked under the bar and
/// bookmarks flagged over it. Tap to pick a time; hover or long-press to
/// read what happened then.
///
/// It shows [view] when given, and asks for a new one through [onView]
/// as the wheel, a drag or a pinch zooms and pans it (from a month to ten
/// seconds); without one it shows [day] and zooms within it. Time still
/// to come, and time before [keptFrom] (the oldest recording kept), are
/// hatched.
class DayTimeline extends StatefulWidget {
  const DayTimeline({
    super.key,
    required this.day,
    required this.spans,
    required this.onPick,
    this.activity,
    this.alarms = const [],
    this.live,
    this.cache,
    this.bookmarks = const [],
    this.playhead,
    this.loaded,
    this.view,
    this.onView,
    this.zone = ClockZone.local,
    this.keptFrom,
    this.selection = (null, null),
    this.onSelection,
    this.highlight,
    this.pins = const [],
    this.unavailable = const [],
    this.onStep,
  });

  final DateTime day;

  /// The recorded video of [day] (of [loaded] when given).
  final List<RecordingSpan> spans;

  /// Motion, detections and alarms from the server; when null, [alarms]
  /// stand in for them.
  final CameraActivity? activity;

  /// The camera's alarms, for when there is no [activity].
  final List<Alarm> alarms;

  /// The camera's alarms as the app hears of them, so activity after the
  /// server answered shows too. See [TimelineModel.build].
  final List<Alarm>? live;

  /// Shared with the page that also shows the key and Previous and Next
  /// event, so the day is worked out once.
  final TimelineCache? cache;

  final List<Bookmark> bookmarks;
  final DateTime? playhead;

  /// The stretch [spans] and [activity] cover; [day]'s day when null.
  final TimelineView? loaded;

  /// What the timeline shows; null shows [loaded] (or the day), zoomed
  /// within it by the wheel, a drag or a pinch.
  final TimelineView? view;

  /// Asked for a new [view] as the user zooms or pans.
  final ValueChanged<TimelineView>? onView;

  /// The clock times are read in: the server's.
  final ClockZone zone;

  /// When the oldest recording kept starts; earlier time is hatched.
  final DateTime? keptFrom;

  /// The start and end of a clip being chosen; either may be null.
  final (DateTime?, DateTime?) selection;

  /// When given, the clip's start and end are flags that can be dragged,
  /// or moved with the arrow keys, and the timeline dims outside a clip.
  final ValueChanged<(DateTime?, DateTime?)>? onSelection;

  /// A bookmark to draw larger, with a ring, as one picked from the list.
  final int? highlight;

  /// Lettered pins, such as a thumbnail search's results.
  final List<TimelinePin> pins;

  /// Time a recording disk that is not connected may hold video of this
  /// camera: shaded "Disk not connected" where nothing recorded shows.
  final List<(DateTime, DateTime)> unavailable;

  /// Told the step between the ruler's marks each time it is laid out,
  /// for Page Up and Page Down. It is called while laying out, so it
  /// keeps the step and does not rebuild.
  final ValueChanged<Duration>? onStep;

  final ValueChanged<DateTime> onPick;

  @override
  State<DayTimeline> createState() => _DayTimelineState();
}

/// Where things sit on the timeline, from its top.
abstract final class _Rows {
  /// Bookmark flags sit above the bar.
  static const barTop = 12.0, barHeight = 16.0;
  static const barBottom = barTop + barHeight;

  /// How much shorter recorded video is than the bar, at top and bottom.
  static const recordedInset = 3.0;

  /// Alarm markers sit under the bar.
  static const markTop = barBottom + 2, markHeight = 10.0;
  static const labelTop = markTop + markHeight + 2;
}

/// How wide a clip handle is to grab.
const _handleWidth = 24.0;

class _DayTimelineState extends State<DayTimeline> {
  final _ownCache = TimelineCache();
  final _portal = OverlayPortalController();
  List<Alarm>? _alarmsOf;
  CameraActivity? _fromAlarms;

  /// Redraws while activity is going on, so its period grows.
  Timer? _ticker;
  Timer? _hide;

  /// Where the bubble points, across the bar, and what it says.
  double? _tipX;
  String? _tip;

  /// The view of a timeline that keeps its own (see [DayTimeline.view]).
  TimelineView? _ownView;

  /// The view and width when a pan or pinch started.
  TimelineView? _scaleFrom;
  double _width = 0;

  TimelineCache get _cache => widget.cache ?? _ownCache;

  CameraActivity get _activity {
    final a = widget.activity;
    if (a != null) return a;
    if (!identical(widget.alarms, _alarmsOf)) {
      _alarmsOf = widget.alarms;
      _fromAlarms = CameraActivity.fromAlarms(widget.alarms);
    }
    return _fromAlarms!;
  }

  /// What the data covers.
  TimelineView get _range =>
      widget.loaded ?? TimelineView.day(widget.day, zone: widget.zone);

  TimelineView get _view => widget.view ?? _ownView ?? _range;

  TimelineModel _model() {
    final r = _range;
    return _cache.model(
      from: r.from,
      to: r.to,
      recordings: widget.spans,
      activity: _activity,
      live: widget.live,
    );
  }

  void _keepGoing(TimelineModel m) {
    final want = m.going && DateTime.now().isBefore(m.to);
    if (want && _ticker == null) {
      _ticker = Timer.periodic(_cache.every, (_) {
        if (mounted) setState(() {});
      });
    } else if (!want) {
      _ticker?.cancel();
      _ticker = null;
    }
  }

  @override
  void didUpdateWidget(DayTimeline old) {
    super.didUpdateWidget(old);
    if (old.day != widget.day || old.loaded != widget.loaded) _ownView = null;
    final h = widget.highlight;
    if (h != null && h != old.highlight) {
      WidgetsBinding.instance.addPostFrameCallback((_) => _showBookmark(h));
    }
  }

  @override
  void dispose() {
    _ticker?.cancel();
    _hide?.cancel();
    super.dispose();
  }

  DateTime _timeAt(double dx, double width) {
    final f = width <= 0 ? 0.0 : (dx / width).clamp(0.0, 1.0);
    return _view.timeAt(f);
  }

  /// Moves or zooms the view, kept from showing only time still to come,
  /// or within the day for a timeline that keeps its own.
  void _setView(TimelineView v) {
    final onView = widget.onView;
    if (widget.view != null && onView != null) {
      // Not held to the oldest recording kept: bookmarked video and
      // incidents keep video for longer.
      final limited = v.limited(now: DateTime.now());
      if (limited != widget.view) onView(limited);
      return;
    }
    final r = _range;
    setState(() => _ownView = v.within(r.from, r.to));
  }

  void _wheel(PointerSignalEvent e) {
    if (e is! PointerScrollEvent) return;
    GestureBinding.instance.pointerSignalResolver.register(e, (e) {
      final s = e as PointerScrollEvent;
      final width = _width;
      if (width <= 0) return;
      final v = _view;
      final perPixel = v.span.inMicroseconds / width;
      final keys = HardwareKeyboard.instance;
      final dx = s.scrollDelta.dx, dy = s.scrollDelta.dy;
      if (keys.isControlPressed || keys.isMetaPressed || dx.abs() > dy.abs()) {
        // Ctrl+wheel, or a sideways scroll, pans.
        final px = dx.abs() > dy.abs() ? dx : dy;
        _setView(v.panned(Duration(microseconds: (perPixel * px).round())));
      } else if (dy != 0) {
        // The wheel zooms around the time under the pointer: towards you
        // zooms out, away zooms in.
        _setView(
          v.zoomed(
            math.pow(2, dy / 300).toDouble(),
            around: _timeAt(s.localPosition.dx, width),
          ),
        );
      }
    });
  }

  void _scaleStart(ScaleStartDetails d) {
    _scaleFrom = _view;
    _origin = d.localFocalPoint.dx;
  }

  /// Where the pan or pinch started, across the timeline.
  double _origin = 0;

  void _scaleUpdate(ScaleUpdateDetails d) {
    final start = _scaleFrom;
    final width = _width;
    if (start == null || width <= 0) return;
    var v = start;
    if (d.scale != 1 && d.scale > 0) {
      // A pinch zooms around the point between the fingers.
      final at = start.timeAt((_origin / width).clamp(0.0, 1.0));
      v = v.zoomed(1 / d.scale, around: at);
    }
    // A drag pans: the time under the finger stays under it.
    final moved = d.localFocalPoint.dx - _origin;
    final perPixel = v.span.inMicroseconds / width;
    v = v.panned(Duration(microseconds: (-moved * perPixel).round()));
    _setView(v);
  }

  void _scaleEnd(ScaleEndDetails d) => _scaleFrom = null;

  void _point(Offset at, double width) {
    final v = _view;
    final pixel = Duration(
      microseconds: (v.span.inMicroseconds / math.max(1.0, width)).round(),
    );
    final t = _timeAt(at.dx, width);
    final zone = widget.zone;
    String? tip;
    final (a, b) = widget.selection;
    if (widget.onSelection != null) {
      for (final (name, h) in [('Clip start', a), ('Clip end', b)]) {
        if (h != null &&
            (v.fraction(h) * width - at.dx).abs() <= _handleWidth / 2) {
          tip = '$name, ${clock(h, zone: zone)}. Drag to move it.';
        }
      }
    }
    if (tip == null && at.dy < _Rows.barTop) tip = _flagTip(t, pixel * 6);
    final now = DateTime.now();
    final kept = widget.keptFrom;
    tip ??= t.isAfter(now)
        ? 'Not recorded yet'
        // Bookmarked video, and an incident's, is kept for longer.
        : kept != null &&
              t.isBefore(kept) &&
              !widget.spans.any((s) => s.contains(t))
        ? 'Before the oldest recording kept'
        : unavailableTip(widget.unavailable, widget.spans, t, zone: zone) ??
              timelineTip(
                _model(),
                t,
                pixel: pixel,
                underBar: at.dy > _Rows.barBottom,
                zone: zone,
              );
    _hide?.cancel();
    setState(() {
      _tip = tip;
      _tipX = at.dx.clamp(0.0, width);
    });
    if (tip == null) {
      _portal.hide();
    } else {
      _portal.show();
    }
  }

  /// What a bookmark or pin near [t] is, for the bubble.
  String? _flagTip(DateTime t, Duration slack) {
    final zone = widget.zone;
    Bookmark? mark;
    var best = slack;
    for (final b in widget.bookmarks) {
      final gap = b.start.difference(t).abs();
      if (gap <= best) {
        mark = b;
        best = gap;
      }
    }
    if (mark != null) return bookmarkTip(mark, zone: zone);
    for (final p in widget.pins) {
      if (p.at.difference(t).abs() <= slack) {
        final what = p.note.isEmpty ? '' : ' ${p.note}';
        return '${p.letter}:$what at ${clock(p.at, zone: zone)}';
      }
    }
    return null;
  }

  /// Shows the bubble over bookmark [id] for a few seconds, as one picked
  /// from the list.
  void _showBookmark(int id) {
    if (!mounted || _width <= 0) return;
    final b = widget.bookmarks.where((b) => b.id == id).firstOrNull;
    if (b == null || !_view.contains(b.start)) return;
    setState(() {
      _tip = bookmarkTip(b, zone: widget.zone);
      _tipX = _view.fraction(b.start) * _width;
    });
    _portal.show();
    _away(after: const Duration(seconds: 4));
  }

  void _away({Duration after = Duration.zero}) {
    _hide?.cancel();
    void go() {
      if (!mounted) return;
      _portal.hide();
      setState(() => _tip = null);
    }

    if (after == Duration.zero) {
      go();
    } else {
      _hide = Timer(after, go);
    }
  }

  @override
  Widget build(BuildContext context) {
    final view = _view;
    final model = _model();
    _keepGoing(model);
    final colors = StateColors.read(context);
    final scheme = Theme.of(context).colorScheme;
    final head = playheadColours(scheme);
    final scaler = MediaQuery.textScalerOf(context);
    final zone = widget.zone;
    final labels = TextPainter(
      text: const TextSpan(text: 'Wed 30', style: TextStyle(fontSize: 10)),
      textDirection: TextDirection.ltr,
      textScaler: scaler,
    )..layout();
    final height = _Rows.labelTop + labels.height + 2;
    // Labels need room for the longest ("Wed 30", ":30" or "15:12").
    final gap = labels.width + 16;
    labels.dispose();
    final (a, b) = widget.selection;
    final playhead = widget.playhead;
    final now = DateTime.now();
    return LayoutBuilder(
      builder: (context, box) {
        final width = box.maxWidth;
        _width = width;
        double x(DateTime t) => view.fraction(t) * width;
        final handles = widget.onSelection != null;
        final step = tickStep(view.span, width, gap: gap);
        widget.onStep?.call(step);
        return OverlayPortal(
          controller: _portal,
          overlayChildBuilder: (overlay) => _bubble(overlay, context),
          child: Listener(
            onPointerSignal: _wheel,
            child: MouseRegion(
              onHover: (e) => _point(e.localPosition, width),
              onExit: (_) => _away(),
              child: GestureDetector(
                behavior: HitTestBehavior.opaque,
                onTapUp: (d) =>
                    widget.onPick(_timeAt(d.localPosition.dx, width)),
                onLongPressStart: (d) => _point(d.localPosition, width),
                onLongPressMoveUpdate: (d) => _point(d.localPosition, width),
                onLongPressEnd: (_) => _away(after: const Duration(seconds: 4)),
                onScaleStart: _scaleStart,
                onScaleUpdate: _scaleUpdate,
                onScaleEnd: _scaleEnd,
                child: Semantics(
                  container: true,
                  label: timelineSummary(
                    model,
                    widget.day,
                    bookmarks: widget.bookmarks.length,
                    zone: zone,
                  ),
                  hint: 'Tap a time to play from it',
                  child: SizedBox(
                    width: width,
                    height: height,
                    child: Stack(
                      clipBehavior: Clip.none,
                      children: [
                        CustomPaint(
                          size: Size(width, height),
                          painter: _TimelinePainter(
                            view: view,
                            model: model,
                            bookmarks: widget.bookmarks,
                            selection: widget.selection,
                            edges: !handles,
                            playhead: playhead,
                            ticks: timelineTicks(
                              view,
                              width,
                              gap: gap,
                              zone: zone,
                            ),
                            now: now,
                            keptFrom: widget.keptFrom,
                            highlight: widget.highlight,
                            pins: widget.pins,
                            unavailable: widget.unavailable,
                            scaler: scaler,
                            colours: (
                              track: scheme.surfaceContainerHighest,
                              recorded: colors.recordedVideo,
                              motion: colors.motionVideo,
                              analytics: colors.analyticsVideo,
                              vehicle: colors.vehicleVideo,
                              person: colors.personVideo,
                              alarm: colors.alarm,
                              mark: scheme.surface,
                              bookmark: scheme.tertiary,
                              head: head.line,
                              headEdge: head.edge,
                              text: scheme.onSurfaceVariant,
                              dim: scheme.surface.withValues(alpha: 0.5),
                              pin: scheme.secondary,
                              onPin: scheme.onSecondary,
                            ),
                          ),
                        ),
                        if (playhead != null)
                          Positioned.fill(
                            child: _PositionSlider(
                              at: playhead,
                              step: step,
                              zone: zone,
                              onMove: widget.onPick,
                            ),
                          ),
                        if (handles)
                          for (final (end, t) in [(false, a), (true, b)])
                            if (t != null && view.contains(t))
                              Positioned(
                                left: x(t) - _handleWidth / 2,
                                top: 0,
                                bottom: height - _Rows.markTop,
                                width: _handleWidth,
                                child: _ClipHandle(
                                  end: end,
                                  at: t,
                                  zone: zone,
                                  colour: scheme.primary,
                                  ring: scheme.onSurface,
                                  onMove: (to) => _moveClip(end, to),
                                  timeAt: (dx) => _timeAt(dx, width),
                                ),
                              ),
                      ],
                    ),
                  ),
                ),
              ),
            ),
          ),
        );
      },
    );
  }

  /// Moves the clip's start ([end] false) or end to [t], keeping it at
  /// least a second long.
  void _moveClip(bool end, DateTime t) {
    final (a, b) = widget.selection;
    const least = Duration(seconds: 1);
    if (end) {
      if (a != null && t.isBefore(a.add(least))) t = a.add(least);
      widget.onSelection?.call((a, t));
    } else {
      if (b != null && t.isAfter(b.subtract(least))) t = b.subtract(least);
      widget.onSelection?.call((t, b));
    }
  }

  Widget _bubble(BuildContext overlay, BuildContext anchor) {
    final tip = _tip, x = _tipX;
    final box = anchor.findRenderObject() as RenderBox?;
    final over = Overlay.of(anchor).context.findRenderObject() as RenderBox?;
    if (tip == null || x == null || box == null || over == null) {
      return const SizedBox.shrink();
    }
    if (!box.attached || !over.attached) return const SizedBox.shrink();
    final at = box.localToGlobal(Offset(x, _Rows.barTop), ancestor: over);
    final below = box.localToGlobal(Offset(x, box.size.height), ancestor: over);
    final theme = Theme.of(overlay);
    return Positioned.fill(
      child: IgnorePointer(
        child: CustomSingleChildLayout(
          delegate: _BubbleLayout(at, below),
          child: Material(
            color: theme.colorScheme.inverseSurface,
            borderRadius: BorderRadius.circular(4),
            elevation: 2,
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
              child: Text(
                tip,
                style: theme.textTheme.bodySmall?.copyWith(
                  color: theme.colorScheme.onInverseSurface,
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// What a bookmark's flag says: "Bookmark: Van at the gate, 14:02:10".
String bookmarkTip(Bookmark b, {ClockZone zone = ClockZone.local}) {
  final when = clock(b.start, zone: zone);
  return b.note.isEmpty ? 'Bookmark at $when' : 'Bookmark: ${b.note}, $when';
}

/// The playhead, for screen readers: a slider ("Playback position,
/// 15:11:52, Thursday 10 December 2026") that moves a step of the ruler.
class _PositionSlider extends StatelessWidget {
  const _PositionSlider({
    required this.at,
    required this.step,
    required this.zone,
    required this.onMove,
  });

  final DateTime at;
  final Duration step;
  final ClockZone zone;
  final ValueChanged<DateTime> onMove;

  String _value(DateTime t) =>
      '${clock(t, zone: zone)}, ${longDate(t, zone: zone)}';

  @override
  Widget build(BuildContext context) => Semantics(
    container: true,
    slider: true,
    label: 'Playback position',
    value: _value(at),
    increasedValue: _value(at.add(step)),
    decreasedValue: _value(at.subtract(step)),
    onIncrease: () => onMove(at.add(step)),
    onDecrease: () => onMove(at.subtract(step)),
    child: const SizedBox.expand(),
  );
}

/// The flag at a clip's start or [end]: drag it, or give it the keyboard
/// and use the arrow keys (a second at a time, ten with Shift). Screen
/// readers hear a slider: "Clip start, 14:02:31".
class _ClipHandle extends StatefulWidget {
  const _ClipHandle({
    required this.end,
    required this.at,
    required this.zone,
    required this.colour,
    required this.ring,
    required this.onMove,
    required this.timeAt,
  });

  final bool end;
  final DateTime at;
  final ClockZone zone;
  final Color colour, ring;
  final ValueChanged<DateTime> onMove;

  /// The time at a point across the timeline.
  final DateTime Function(double dx) timeAt;

  @override
  State<_ClipHandle> createState() => _ClipHandleState();
}

class _ClipHandleState extends State<_ClipHandle> {
  final _focus = FocusNode(debugLabel: 'Clip handle');
  bool _focused = false;

  @override
  void dispose() {
    _focus.dispose();
    super.dispose();
  }

  String get _name => widget.end ? 'Clip end' : 'Clip start';

  KeyEventResult _key(FocusNode node, KeyEvent e) {
    if (e is! KeyDownEvent && e is! KeyRepeatEvent) {
      return KeyEventResult.ignored;
    }
    // Ctrl, Cmd or Alt with an arrow is Previous or Next event (see
    // [EventSteps]), which moves the playhead, not the flag.
    final k = HardwareKeyboard.instance;
    if (k.isControlPressed || k.isMetaPressed || k.isAltPressed) {
      return KeyEventResult.ignored;
    }
    final by = k.isShiftPressed
        ? const Duration(seconds: 10)
        : const Duration(seconds: 1);
    if (e.logicalKey == LogicalKeyboardKey.arrowLeft) {
      widget.onMove(widget.at.subtract(by));
      return KeyEventResult.handled;
    }
    if (e.logicalKey == LogicalKeyboardKey.arrowRight) {
      widget.onMove(widget.at.add(by));
      return KeyEventResult.handled;
    }
    return KeyEventResult.ignored;
  }

  @override
  Widget build(BuildContext context) {
    const second = Duration(seconds: 1);
    final at = widget.at;
    final zone = widget.zone;
    return Semantics(
      container: true,
      slider: true,
      label: _name,
      value: clock(at, zone: zone),
      increasedValue: clock(at.add(second), zone: zone),
      decreasedValue: clock(at.subtract(second), zone: zone),
      onIncrease: () => widget.onMove(at.add(second)),
      onDecrease: () => widget.onMove(at.subtract(second)),
      child: Focus(
        focusNode: _focus,
        onKeyEvent: _key,
        onFocusChange: (f) => setState(() => _focused = f),
        child: MouseRegion(
          cursor: SystemMouseCursors.resizeLeftRight,
          child: GestureDetector(
            behavior: HitTestBehavior.opaque,
            onTapDown: (_) => _focus.requestFocus(),
            onHorizontalDragStart: (_) => _focus.requestFocus(),
            onHorizontalDragUpdate: (d) {
              final box = context.findAncestorRenderObjectOfType<RenderStack>();
              if (box == null) return;
              final local = box.globalToLocal(d.globalPosition);
              widget.onMove(widget.timeAt(local.dx));
            },
            child: CustomPaint(
              painter: _HandlePainter(
                end: widget.end,
                colour: widget.colour,
                ring: _focused ? widget.ring : null,
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// A clip handle: a line down the bar with a flag at the top pointing
/// into the clip, like "[" at the start and "]" at the end.
class _HandlePainter extends CustomPainter {
  _HandlePainter({required this.end, required this.colour, this.ring});

  final bool end;
  final Color colour;

  /// The focus ring, when the handle has the keyboard.
  final Color? ring;

  @override
  void paint(Canvas canvas, Size size) {
    final x = size.width / 2;
    final p = Paint()..color = colour;
    canvas.drawRect(Rect.fromLTRB(x - 1.5, 0, x + 1.5, size.height), p);
    final dir = end ? -1.0 : 1.0;
    canvas.drawPath(
      Path()
        ..moveTo(x, 0)
        ..lineTo(x + dir * 9, 0)
        ..lineTo(x + dir * 9, 4)
        ..lineTo(x + dir * 3, 10)
        ..lineTo(x, 10)
        ..close(),
      p,
    );
    // A bracket foot at the bottom, as at the top.
    canvas.drawRect(
      Rect.fromLTRB(
        math.min(x, x + dir * 6),
        size.height - 3,
        math.max(x, x + dir * 6),
        size.height,
      ),
      p,
    );
    final r = ring;
    if (r != null) {
      canvas.drawRRect(
        RRect.fromRectAndRadius(
          (Offset.zero & size).deflate(1),
          const Radius.circular(3),
        ),
        Paint()
          ..color = r
          ..style = PaintingStyle.stroke
          ..strokeWidth = 2,
      );
    }
  }

  @override
  bool shouldRepaint(_HandlePainter old) =>
      old.end != end || old.colour != colour || old.ring != ring;
}

/// Puts the bubble above the point it is about, or under the timeline
/// when there is no room, inside the window.
class _BubbleLayout extends SingleChildLayoutDelegate {
  _BubbleLayout(this.above, this.below);

  final Offset above, below;

  @override
  BoxConstraints getConstraintsForChild(BoxConstraints constraints) =>
      BoxConstraints(
        maxWidth: math.max(0, math.min(360, constraints.maxWidth - 16)),
      );

  @override
  Offset getPositionForChild(Size size, Size child) {
    final x = (above.dx - child.width / 2)
        .clamp(8.0, math.max(8.0, size.width - child.width - 8))
        .toDouble();
    var y = above.dy - child.height - 6;
    if (y < 8) y = below.dy + 6;
    return Offset(x, y);
  }

  @override
  bool shouldRelayout(_BubbleLayout old) =>
      old.above != above || old.below != below;
}

typedef _Colours = ({
  Color track,
  Color recorded,
  Color motion,
  Color analytics,
  Color vehicle,
  Color person,
  Color alarm,
  Color mark,
  Color bookmark,
  Color head,
  Color headEdge,
  Color text,
  Color dim,
  Color pin,
  Color onPin,
});

Color _bandColour(_Colours c, ActivityBand band) => switch (band) {
  ActivityBand.motion => c.motion,
  ActivityBand.analytics => c.analytics,
  ActivityBand.vehicle => c.vehicle,
  ActivityBand.person => c.person,
};

/// An alarm marker: a warning triangle with "!" cut out, its point at
/// [x] and its top at [top].
void _paintAlarm(Canvas canvas, double x, double top, Color fill, Color mark) {
  const h = _Rows.markHeight, w = 6.0;
  canvas.drawPath(
    Path()
      ..moveTo(x, top)
      ..lineTo(x + w, top + h)
      ..lineTo(x - w, top + h)
      ..close(),
    Paint()..color = fill,
  );
  final p = Paint()..color = mark;
  canvas.drawRect(Rect.fromLTRB(x - 0.75, top + 3.2, x + 0.75, top + 7), p);
  canvas.drawRect(Rect.fromLTRB(x - 0.75, top + 8, x + 0.75, top + 9.3), p);
}

/// A bookmark: a flag pointing down at [x], [scale] times its size.
void _paintFlag(
  Canvas canvas,
  double x,
  double top,
  Color colour, {
  double scale = 1,
}) {
  canvas.drawPath(
    Path()
      ..moveTo(x - 5 * scale, top)
      ..lineTo(x + 5 * scale, top)
      ..lineTo(x, top + 10 * scale)
      ..close(),
    Paint()..color = colour,
  );
}

/// Diagonal hatching over [r], for time that can't have video: still to
/// come, or before the oldest recording kept.
void _paintHatch(Canvas canvas, Rect r, Color colour) {
  if (r.width <= 0) return;
  canvas.save();
  canvas.clipRect(r);
  final p = Paint()
    ..color = colour
    ..strokeWidth = 1;
  for (var x = r.left - r.height; x < r.right; x += 5) {
    canvas.drawLine(Offset(x, r.bottom), Offset(x + r.height, r.top), p);
  }
  canvas.restore();
}

class _TimelinePainter extends CustomPainter {
  _TimelinePainter({
    required this.view,
    required this.model,
    required this.bookmarks,
    required this.selection,
    required this.edges,
    required this.playhead,
    required this.ticks,
    required this.now,
    required this.keptFrom,
    required this.highlight,
    required this.pins,
    this.unavailable = const [],
    required this.scaler,
    required this.colours,
  });

  final TimelineView view;
  final TimelineModel model;
  final List<Bookmark> bookmarks;
  final (DateTime?, DateTime?) selection;

  /// Whether to paint the clip's edges, when there are no handles.
  final bool edges;
  final DateTime? playhead;
  final List<TimelineTick> ticks;
  final DateTime now;
  final DateTime? keptFrom;
  final int? highlight;
  final List<TimelinePin> pins;
  final List<(DateTime, DateTime)> unavailable;
  final TextScaler scaler;
  final _Colours colours;

  @override
  void paint(Canvas canvas, Size size) {
    final start = view.from, end = view.to;
    double x(DateTime t) => view.fraction(t) * size.width;
    bool shows(DateTime a, DateTime b) => b.isAfter(start) && a.isBefore(end);
    const top = _Rows.barTop, bottom = _Rows.barBottom;
    final bar = RRect.fromRectAndRadius(
      Rect.fromLTWH(0, top, size.width, _Rows.barHeight),
      const Radius.circular(4),
    );
    canvas.drawRRect(bar, Paint()..color = colours.track);
    canvas.save();
    canvas.clipRRect(bar);
    // Time that can't have video: hatched.
    final hatch = colours.text.withValues(alpha: 0.45);
    if (now.isBefore(end)) {
      final a = math.max(0.0, x(now));
      _paintHatch(canvas, Rect.fromLTRB(a, top, size.width, bottom), hatch);
    }
    final kept = keptFrom;
    if (kept != null && kept.isAfter(start)) {
      final b = math.min(size.width, x(kept));
      _paintHatch(canvas, Rect.fromLTRB(0, top, b, bottom), hatch);
    }
    // Time on a disk that is not connected: hatched in the alarm colour,
    // under any recorded video drawn next.
    final away = colours.alarm.withValues(alpha: 0.55);
    for (final (a, b) in unavailable) {
      if (!shows(a, b)) continue;
      _paintHatch(
        canvas,
        Rect.fromLTRB(
          math.max(0.0, x(a)),
          top,
          math.min(size.width, x(b)),
          bottom,
        ),
        away,
      );
    }
    // Recorded video: a little shorter than the bar, so activity over it
    // stands out.
    final recorded = Paint()..color = colours.recorded;
    for (final r in model.recordings) {
      if (!shows(r.start, r.end)) continue;
      final a = math.max(-1.0, x(r.start)),
          b = math.min(size.width + 1, x(r.end));
      canvas.drawRect(
        Rect.fromLTRB(
          a,
          top + _Rows.recordedInset,
          b < a + 1 ? a + 1 : b,
          bottom - _Rows.recordedInset,
        ),
        recorded,
      );
    }
    // Activity the whole height of the bar, filled over recorded video
    // and outlined where none was kept. Higher bands are drawn last, so
    // a short person stays on top of the motion around it.
    for (final band in ActivityBand.values) {
      final fill = Paint()..color = _bandColour(colours, band);
      final line = Paint()
        ..color = fill.color
        ..style = PaintingStyle.stroke
        ..strokeWidth = 1.5;
      for (final p in model.pieces) {
        if (p.band != band || !shows(p.start, p.end)) continue;
        final a = math.max(-2.0, x(p.start));
        var b = math.min(size.width + 2, x(p.end));
        if (b < a + 2) b = a + 2;
        if (p.recorded) {
          canvas.drawRect(Rect.fromLTRB(a, top, b, bottom), fill);
        } else {
          canvas.drawRect(
            Rect.fromLTRB(a + 0.75, top + 0.75, b - 0.75, bottom - 0.75),
            line,
          );
        }
      }
    }
    canvas.restore();
    // Alarms that need acknowledging: markers under the bar.
    for (final a in model.alarms) {
      if (a.start.isBefore(start) || !a.start.isBefore(end)) continue;
      _paintAlarm(
        canvas,
        x(a.start).clamp(6.0, math.max(6.0, size.width - 6)),
        _Rows.markTop,
        colours.alarm,
        colours.mark,
      );
    }
    // Bookmarks: a flag pointing down at the start, and a line along a
    // range, so they differ from alarms by shape as well as colour. The
    // one picked from the list is larger, in a ring.
    final flag = Paint()..color = colours.bookmark;
    for (final b in bookmarks) {
      if (b.start.isBefore(start) || !b.start.isBefore(end)) continue;
      final bx = x(b.start);
      final e = b.end;
      if (e != null) {
        final x1 = x(e.isBefore(end) ? e : end);
        canvas.drawRect(
          Rect.fromLTRB(bx, 7, x1 < bx + 2 ? bx + 2 : x1, 10),
          flag,
        );
      }
      if (b.id == highlight) {
        canvas.drawCircle(
          Offset(bx, 6),
          8.5,
          Paint()
            ..color = colours.head
            ..style = PaintingStyle.stroke
            ..strokeWidth = 2,
        );
        _paintFlag(canvas, bx, -1, colours.bookmark, scale: 1.4);
      } else {
        _paintFlag(canvas, bx, 0, colours.bookmark);
      }
    }
    // Lettered pins, such as a thumbnail search's results.
    for (final p in pins) {
      if (!view.contains(p.at)) continue;
      final px = x(p.at);
      canvas.drawCircle(Offset(px, 6), 6, Paint()..color = colours.pin);
      final tp = TextPainter(
        text: TextSpan(
          text: p.letter,
          style: TextStyle(
            color: colours.onPin,
            fontSize: 8,
            fontWeight: FontWeight.w700,
          ),
        ),
        textDirection: TextDirection.ltr,
      )..layout();
      tp.paint(canvas, Offset(px - tp.width / 2, 6 - tp.height / 2));
      tp.dispose();
    }
    // The ruler: small marks, and labels on the larger ones.
    final mark = Paint()..color = colours.text.withValues(alpha: 0.6);
    for (final t in ticks) {
      final lx = x(t.at);
      final h = t.major ? 4.0 : 2.0;
      canvas.drawRect(
        Rect.fromLTWH(lx - 0.5, _Rows.labelTop - h - 1, 1, h),
        mark,
      );
      if (!t.major) continue;
      final tp = TextPainter(
        text: TextSpan(
          text: t.label,
          style: TextStyle(color: colours.text, fontSize: 10),
        ),
        textDirection: TextDirection.ltr,
        textScaler: scaler,
      )..layout();
      final dx = (lx - tp.width / 2)
          .clamp(0.0, math.max(0.0, size.width - tp.width))
          .toDouble();
      tp.paint(canvas, Offset(dx, _Rows.labelTop));
      tp.dispose();
    }
    // The clip being chosen: outside it the timeline dims to half.
    final (a, b) = selection;
    final xa = a == null ? null : x(a);
    final xb = b == null ? null : x(b);
    if (xa != null && xb != null) {
      final dim = Paint()..color = colours.dim;
      if (xa > 0) {
        canvas.drawRect(Rect.fromLTRB(0, 0, xa, _Rows.labelTop), dim);
      }
      if (xb < size.width) {
        canvas.drawRect(Rect.fromLTRB(xb, 0, size.width, _Rows.labelTop), dim);
      }
    }
    if (edges) {
      final edge = Paint()..color = colours.text;
      for (final ex in [xa, xb]) {
        if (ex != null && ex >= -2 && ex <= size.width + 2) {
          canvas.drawRect(
            Rect.fromLTWH(ex - 1.5, top, 3, _Rows.barHeight),
            edge,
          );
        }
      }
    }
    // The playhead: a line edged each side, so it shows over any colour
    // (see playheadColours).
    final p = playhead;
    if (p != null && !p.isBefore(start) && p.isBefore(end)) {
      final px = x(p);
      canvas.drawRect(
        Rect.fromLTWH(px - 2, 0, 4, bottom + 2),
        Paint()..color = colours.headEdge,
      );
      canvas.drawRect(
        Rect.fromLTWH(px - 1, 0, 2, bottom + 2),
        Paint()..color = colours.head,
      );
    }
  }

  @override
  bool shouldRepaint(_TimelinePainter old) =>
      !identical(old.model, model) ||
      old.bookmarks != bookmarks ||
      old.playhead != playhead ||
      old.view != view ||
      old.selection != selection ||
      old.edges != edges ||
      !listEquals(old.ticks, ticks) ||
      old.now != now ||
      old.keptFrom != keptFrom ||
      old.highlight != highlight ||
      old.pins != pins ||
      !listEquals(old.unavailable, unavailable) ||
      old.scaler != scaler ||
      old.colours != colours;
}

/// How an entry of the key draws its sample.
enum _Sample { fill, recorded, empty, hatched, outline, alarm, flag }

class _SamplePainter extends CustomPainter {
  _SamplePainter(this.sample, this.colour, this.track, this.edge, this.mark);

  final _Sample sample;
  final Color colour, track, edge, mark;

  @override
  void paint(Canvas canvas, Size size) {
    final r = Offset.zero & size;
    switch (sample) {
      case _Sample.fill:
        canvas.drawRect(r, Paint()..color = colour);
      case _Sample.recorded:
        canvas.drawRect(r, Paint()..color = track);
        canvas.drawRect(
          Rect.fromLTRB(0, 2.5, size.width, size.height - 2.5),
          Paint()..color = colour,
        );
      case _Sample.hatched:
        canvas.drawRect(r, Paint()..color = track);
        _paintHatch(canvas, r, edge.withValues(alpha: 0.45));
      case _Sample.empty:
        canvas.drawRect(r, Paint()..color = track);
        canvas.drawRect(
          r.deflate(0.5),
          Paint()
            ..color = edge
            ..style = PaintingStyle.stroke,
        );
      case _Sample.outline:
        canvas.drawRect(r, Paint()..color = track);
        canvas.drawRect(
          r.deflate(0.75),
          Paint()
            ..color = colour
            ..style = PaintingStyle.stroke
            ..strokeWidth = 1.5,
        );
      case _Sample.alarm:
        _paintAlarm(canvas, size.width / 2, 1, colour, mark);
      case _Sample.flag:
        _paintFlag(canvas, size.width / 2, 1, colour);
    }
  }

  @override
  bool shouldRepaint(_SamplePainter old) =>
      old.sample != sample ||
      old.colour != colour ||
      old.track != track ||
      old.edge != edge ||
      old.mark != mark;
}

/// One entry of the key: an icon, a sample of how the timeline draws it,
/// and its name. Colour is never the only sign.
class _Entry extends StatelessWidget {
  const _Entry(this.icon, this.sample, this.colour, this.label);

  final IconData icon;
  final _Sample sample;
  final Color colour;
  final String label;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Icon(icon, size: 16, color: scheme.onSurfaceVariant),
        const SizedBox(width: 4),
        CustomPaint(
          size: const Size(16, 12),
          painter: _SamplePainter(
            sample,
            colour,
            scheme.surfaceContainerHighest,
            scheme.onSurfaceVariant,
            scheme.surface,
          ),
        ),
        const SizedBox(width: 6),
        Flexible(
          child: Text(label, style: Theme.of(context).textTheme.labelSmall),
        ),
      ],
    );
  }
}

/// What the timeline's colours and marks mean, with notes on what it
/// can't show: activity that couldn't be loaded, a camera that reports
/// no motion, activity older than the history kept, and an older server.
class TimelineKey extends StatelessWidget {
  const TimelineKey({
    super.key,
    required this.model,
    this.bookmarks = false,
    this.onRetry,
    this.future = false,
    this.beforeKept = false,
  });

  final TimelineModel model;

  /// Whether the timeline shows bookmarks.
  final bool bookmarks;

  /// Whether the timeline shows time still to come, or time before the
  /// oldest recording kept: both hatched.
  final bool future, beforeKept;

  /// Loads the activity again; offered as Try again when it couldn't be
  /// loaded ([CameraActivity.failed]).
  final VoidCallback? onRetry;

  /// The notes under the key, for [model].
  static List<String> notes(TimelineModel model) {
    final info = model.info;
    final history = info.historyFrom;
    return [
      if (info.failed)
        'Activity couldn\'t be loaded. Motion, detections and alarms may be '
            'missing.',
      if (info.motionSource == MotionSource.none)
        'This camera reports no motion. To show motion here, turn on '
            'Motion detection on the server in the camera\'s settings, '
            'under Motion and AI.',
      if (history != null && model.from.isBefore(history))
        info.historyDays > 0
            ? 'Activity is kept for ${_count(info.historyDays, 'day', 'days')}, '
                  'so older video shows as recorded only.'
            : 'Older activity isn\'t kept, so older video shows as recorded '
                  'only.',
      if (info.truncated)
        'This day had more activity than the timeline can show, so some is '
            'left out.',
      if (info.fromAlarms)
        'This server sends only its alarm list, so some activity may be '
            'missing. Updating the server shows it all.',
    ];
  }

  @override
  Widget build(BuildContext context) {
    final colors = StateColors.read(context);
    final scheme = Theme.of(context).colorScheme;
    final small = Theme.of(context).textTheme.bodySmall
        ?.copyWith(color: scheme.onSurfaceVariant);
    final unrecorded = model.pieces.any((p) => !p.recorded);
    final notes = TimelineKey.notes(model);
    return Semantics(
      container: true,
      label: 'Timeline key',
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: [
          Wrap(
            spacing: 16,
            runSpacing: 6,
            children: [
              for (final band in ActivityBand.values)
                _Entry(
                  bandIcon(band),
                  _Sample.fill,
                  bandColour(colors, band),
                  bandLabel(band),
                ),
              _Entry(
                Icons.videocam_outlined,
                _Sample.recorded,
                colors.recordedVideo,
                recordedLabel(model.info),
              ),
              _Entry(
                Icons.videocam_off_outlined,
                _Sample.empty,
                scheme.surfaceContainerHighest,
                'Not recorded',
              ),
              if (future)
                _Entry(
                  Icons.schedule,
                  _Sample.hatched,
                  scheme.onSurfaceVariant,
                  'Not recorded yet',
                ),
              if (beforeKept)
                _Entry(
                  Icons.history_toggle_off,
                  _Sample.hatched,
                  scheme.onSurfaceVariant,
                  'Before the oldest recording kept',
                ),
              _Entry(Icons.warning_amber, _Sample.alarm, colors.alarm, 'Alarm'),
              if (bookmarks)
                _Entry(
                  Icons.bookmark_outline,
                  _Sample.flag,
                  scheme.tertiary,
                  'Bookmark',
                ),
            ],
          ),
          if (unrecorded)
            Padding(
              padding: const EdgeInsets.only(top: 6),
              child: _Entry(
                Icons.videocam_off_outlined,
                _Sample.outline,
                colors.motionVideo,
                'An outline marks activity with no video kept',
              ),
            ),
          for (final note in notes)
            Padding(
              padding: const EdgeInsets.only(top: 6),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Icon(
                    Icons.info_outline,
                    size: 16,
                    color: scheme.onSurfaceVariant,
                  ),
                  const SizedBox(width: 6),
                  Expanded(child: Text(note, style: small)),
                ],
              ),
            ),
          if (model.info.failed && onRetry != null)
            Padding(
              padding: const EdgeInsets.only(top: 2),
              child: TextButton.icon(
                onPressed: onRetry,
                icon: const Icon(Icons.refresh),
                label: const Text('Try again'),
              ),
            ),
        ],
      ),
    );
  }
}

/// Shows [TimelineKey] in a window, for timelines with no room for it.
/// [onRetry] is offered as the key's Try again, which closes the window.
Future<void> showTimelineKey(
  BuildContext context,
  TimelineModel model, {
  bool bookmarks = false,
  VoidCallback? onRetry,
}) => showDialog<void>(
  context: context,
  builder: (context) => AlertDialog(
    title: const Text('Timeline key'),
    content: SizedBox(
      width: 420,
      child: SingleChildScrollView(
        child: TimelineKey(
          model: model,
          bookmarks: bookmarks,
          onRetry: onRetry == null
              ? null
              : () {
                  Navigator.pop(context);
                  onRetry();
                },
        ),
      ),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Close'),
      ),
    ],
  ),
);

/// Previous event and Next event: jump to the start or end of the
/// activity before or after the playhead, or an alarm. Where nothing was
/// recorded, playing starts at the next recording, so an edge that would
/// play from where the player already is, or from nowhere, is passed
/// over (see [TimelineModel.previousEvent]). Alt+Left and Alt+Right
/// (Option on a Mac), and Ctrl+Left and Ctrl+Right (Cmd on a Mac) as in
/// the site's old system, do the same while the page shows and no text
/// box has the keyboard.
class EventSteps extends StatefulWidget {
  const EventSteps({
    super.key,
    required this.model,
    required this.position,
    required this.onJump,
  });

  /// The day's timeline, as now.
  final TimelineModel Function() model;

  /// Where the playhead is; null when nothing is playing.
  final DateTime? Function() position;

  final ValueChanged<DateTime> onJump;

  @override
  State<EventSteps> createState() => _EventStepsState();
}

class _EventStepsState extends State<EventSteps> {
  ModalRoute<Object?>? _route;
  bool _shown = true;

  @override
  void initState() {
    super.initState();
    HardwareKeyboard.instance.addHandler(_key);
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _route = ModalRoute.of(context);
    // Pages kept in the background have their tickers off.
    _shown = TickerMode.valuesOf(context).enabled;
  }

  @override
  void dispose() {
    HardwareKeyboard.instance.removeHandler(_key);
    super.dispose();
  }

  bool _key(KeyEvent e) {
    if (e is! KeyDownEvent && e is! KeyRepeatEvent) return false;
    final k = HardwareKeyboard.instance;
    final command = k.isControlPressed || k.isMetaPressed;
    if (k.isAltPressed == command || k.isShiftPressed) return false;
    final forward = e.logicalKey == LogicalKeyboardKey.arrowRight;
    if (!forward && e.logicalKey != LogicalKeyboardKey.arrowLeft) return false;
    if (!mounted || !_shown || isTyping()) return false;
    if (!(_route?.isCurrent ?? true)) return false;
    _step(forward);
    return true;
  }

  void _step(bool forward) {
    final m = widget.model();
    final now = DateTime.now();
    final at =
        widget.position() ??
        (forward ? m.from : (now.isBefore(m.to) ? now : m.to));
    final to = forward ? m.nextEvent(at) : m.previousEvent(at);
    if (to != null) {
      widget.onJump(to);
      return;
    }
    // Events that way, but none with video to play.
    final unrecorded = forward
        ? nextEdge(m.edges, at) != null
        : previousEdge(m.edges, at) != null;
    final which = forward ? 'later' : 'earlier';
    final where = m.to.difference(m.from) > const Duration(hours: 25)
        ? 'on these days'
        : 'on this day';
    ScaffoldMessenger.maybeOf(context)?.showSnackBar(
      SnackBar(
        content: Text(
          unrecorded
              ? 'No $which recorded events $where.'
              : 'No $which events $where.',
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final any = widget.model().edges.isNotEmpty;
    return Wrap(
      spacing: 4,
      runSpacing: 4,
      children: [
        Tooltip(
          message: 'Previous event ($pageKey+Left arrow)',
          child: TextButton.icon(
            onPressed: any ? () => _step(false) : null,
            icon: const Icon(Icons.skip_previous),
            label: const Text('Previous event'),
          ),
        ),
        Tooltip(
          message: 'Next event ($pageKey+Right arrow)',
          child: TextButton.icon(
            onPressed: any ? () => _step(true) : null,
            icon: const Icon(Icons.skip_next),
            label: const Text('Next event'),
          ),
        ),
      ],
    );
  }
}
