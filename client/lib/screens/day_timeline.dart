import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../api/activity.dart';
import '../api/client.dart' show ApiException, olderServer;
import '../api/models.dart';
import '../state/timeline.dart';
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

/// [day] as "15 December".
String dayName(DateTime day) {
  final l = day.toLocal();
  return '${l.day} ${_months[l.month - 1]}';
}

/// [t] as 14:02, or 14:02:10 when it isn't on the minute. The [end] of a
/// day reads 24:00.
String shortClock(DateTime t, {bool end = false}) {
  final l = t.toLocal();
  String two(int n) => '$n'.padLeft(2, '0');
  if (end && l.hour == 0 && l.minute == 0 && l.second == 0) return '24:00';
  final hm = '${two(l.hour)}:${two(l.minute)}';
  return l.second == 0 ? hm : '$hm:${two(l.second)}';
}

String _count(int n, String one, String many) => '$n ${n == 1 ? one : many}';

/// The timeline of [day] in words, for screen readers: "Recordings
/// timeline, 15 December: 42 motion periods, 3 people, 1 vehicle,
/// 3 alarms, 6 h 12 min recorded".
String timelineSummary(TimelineModel m, DateTime day, {int bookmarks = 0}) {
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
  return 'Recordings timeline, ${dayName(day)}: ${parts.join(', ')}.';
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
}) {
  if (t.isBefore(m.from) || !t.isBefore(m.to) || t.isAfter(m.now)) {
    return null;
  }
  if (underBar) {
    final a = m.alarmNear(t, pixel * 7);
    if (a != null) {
      return 'Alarm: ${alarmKindLabel(a.kind)} at ${clock(a.start)}';
    }
  }
  final piece = m.pieceAt(t, slack: pixel * 3);
  if (piece != null) {
    final at = piece.contains(t) ? t : piece.start;
    final span =
        m.spanAt(at, piece.band) ?? m.spanAt(t, piece.band, slack: pixel * 3);
    if (span != null) return _activityTip(span, recorded: piece.recorded);
  }
  final quiet = m.quietAround(t);
  if (quiet != null) {
    final (a, b) = quiet;
    final range = '${shortClock(a)} to ${shortClock(b, end: true)}';
    final history = m.info.historyFrom;
    if (history != null && t.isBefore(history)) {
      return 'Recorded $range. Activity this old isn\'t kept.';
    }
    return '${recordedLabel(m.info)} $range';
  }
  final gap = m.gapAround(t);
  if (gap != null) {
    return 'Not recorded ${shortClock(gap.$1)} to '
        '${shortClock(gap.$2, end: true)}';
  }
  return null;
}

/// The key's word for recorded video without activity: cameras that keep
/// only the video around events record a little before and after them.
String recordedLabel(CameraActivity info) =>
    info.onEvents ? 'Recorded before and after events' : 'Recorded, no events';

String _activityTip(ActivitySpan s, {required bool recorded}) {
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

/// A day's bar: grey where nothing was recorded, blue where video was,
/// and motion and detections in their colours over it (an outline where
/// no video was kept). Alarms are marked under the bar and bookmarks
/// flagged over it. Tap to pick a time; hover or long-press to read what
/// happened then.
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
    this.zoom = TimelineZoom.day,
    this.selection = (null, null),
  });

  final DateTime day;

  /// The recorded video of [day].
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
  final TimelineZoom zoom;

  /// The start and end of a clip being chosen; either may be null.
  final (DateTime?, DateTime?) selection;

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

  TimelineModel _model() {
    final (from, to) = dayBounds(widget.day);
    return _cache.model(
      from: from,
      to: to,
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
  void dispose() {
    _ticker?.cancel();
    _hide?.cancel();
    super.dispose();
  }

  (DateTime, DateTime) get _window =>
      timelineWindow(widget.day, widget.zoom.span, widget.playhead);

  DateTime _timeAt(double dx, double width) {
    final (start, end) = _window;
    final f = (dx / width).clamp(0.0, 1.0);
    return start.add(
      Duration(
        milliseconds: (end.difference(start).inMilliseconds * f).round(),
      ),
    );
  }

  void _point(Offset at, double width) {
    final (start, end) = _window;
    final pixel = Duration(
      microseconds: (end.difference(start).inMicroseconds / width).round(),
    );
    final tip = timelineTip(
      _model(),
      _timeAt(at.dx, width),
      pixel: pixel,
      underBar: at.dy > _Rows.barBottom,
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
    final (start, end) = _window;
    final model = _model();
    _keepGoing(model);
    final colors = StateColors.read(context);
    final scheme = Theme.of(context).colorScheme;
    final head = playheadColours(scheme);
    final scaler = MediaQuery.textScalerOf(context);
    final labels = TextPainter(
      text: const TextSpan(text: '00', style: TextStyle(fontSize: 10)),
      textDirection: TextDirection.ltr,
      textScaler: scaler,
    )..layout();
    final height = _Rows.labelTop + labels.height + 2;
    labels.dispose();
    return LayoutBuilder(
      builder: (context, box) {
        final width = box.maxWidth;
        return OverlayPortal(
          controller: _portal,
          overlayChildBuilder: (overlay) => _bubble(overlay, context),
          child: MouseRegion(
            onHover: (e) => _point(e.localPosition, width),
            onExit: (_) => _away(),
            child: GestureDetector(
              behavior: HitTestBehavior.opaque,
              onTapUp: (d) => widget.onPick(_timeAt(d.localPosition.dx, width)),
              onLongPressStart: (d) => _point(d.localPosition, width),
              onLongPressMoveUpdate: (d) => _point(d.localPosition, width),
              onLongPressEnd: (_) => _away(after: const Duration(seconds: 4)),
              child: Semantics(
                label: timelineSummary(
                  model,
                  widget.day,
                  bookmarks: widget.bookmarks.length,
                ),
                hint: 'Tap a time to play from it',
                child: CustomPaint(
                  size: Size(width, height),
                  painter: _TimelinePainter(
                    start: start,
                    end: end,
                    model: model,
                    bookmarks: widget.bookmarks,
                    selection: widget.selection,
                    playhead: widget.playhead,
                    labelEvery: widget.zoom.labelEvery,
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

/// A bookmark: a flag pointing down at [x].
void _paintFlag(Canvas canvas, double x, double top, Color colour) {
  canvas.drawPath(
    Path()
      ..moveTo(x - 5, top)
      ..lineTo(x + 5, top)
      ..lineTo(x, top + 10)
      ..close(),
    Paint()..color = colour,
  );
}

class _TimelinePainter extends CustomPainter {
  _TimelinePainter({
    required this.start,
    required this.end,
    required this.model,
    required this.bookmarks,
    required this.selection,
    required this.playhead,
    required this.labelEvery,
    required this.scaler,
    required this.colours,
  });

  final DateTime start, end;
  final TimelineModel model;
  final List<Bookmark> bookmarks;
  final (DateTime?, DateTime?) selection;
  final DateTime? playhead;
  final Duration labelEvery;
  final TextScaler scaler;
  final _Colours colours;

  @override
  void paint(Canvas canvas, Size size) {
    double x(DateTime t) => dayFraction(start, end, t) * size.width;
    bool shows(DateTime a, DateTime b) => b.isAfter(start) && a.isBefore(end);
    const top = _Rows.barTop, bottom = _Rows.barBottom;
    final bar = RRect.fromRectAndRadius(
      Rect.fromLTWH(0, top, size.width, _Rows.barHeight),
      const Radius.circular(4),
    );
    canvas.drawRRect(bar, Paint()..color = colours.track);
    canvas.save();
    canvas.clipRRect(bar);
    // Recorded video: a little shorter than the bar, so activity over it
    // stands out.
    final recorded = Paint()..color = colours.recorded;
    for (final r in model.recordings) {
      if (!shows(r.start, r.end)) continue;
      final a = x(r.start), b = x(r.end);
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
        final a = x(p.start);
        var b = x(p.end);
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
    // range, so they differ from alarms by shape as well as colour.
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
      _paintFlag(canvas, bx, 0, colours.bookmark);
    }
    // Time labels.
    for (final t in timelineLabels(start, end, labelEvery)) {
      final lx = x(t);
      String two(int n) => '$n'.padLeft(2, '0');
      final label = labelEvery >= const Duration(hours: 1)
          ? two(t.hour == 0 && t.isAtSameMomentAs(end) ? 24 : t.hour)
          : '${two(t.hour)}:${two(t.minute)}';
      final tp = TextPainter(
        text: TextSpan(
          text: label,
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
    // The clip being chosen: a shaded band with solid edges.
    final (a, b) = selection;
    final edge = Paint()..color = colours.text;
    final xa = a == null ? null : x(a);
    final xb = b == null ? null : x(b);
    if (xa != null && xb != null) {
      canvas.drawRect(
        Rect.fromLTRB(xa, top, xb, bottom),
        Paint()..color = colours.text.withValues(alpha: 0.35),
      );
    }
    for (final ex in [xa, xb]) {
      if (ex != null) {
        canvas.drawRect(Rect.fromLTWH(ex - 1.5, top, 3, _Rows.barHeight), edge);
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
      old.start != start ||
      old.end != end ||
      old.selection != selection ||
      old.scaler != scaler ||
      old.colours != colours;
}

/// How an entry of the key draws its sample.
enum _Sample { fill, recorded, empty, outline, alarm, flag }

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
  });

  final TimelineModel model;

  /// Whether the timeline shows bookmarks.
  final bool bookmarks;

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
/// (Option on a Mac) do the same while the page shows and no text box
/// has the keyboard.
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
    if (!k.isAltPressed ||
        k.isControlPressed ||
        k.isMetaPressed ||
        k.isShiftPressed) {
      return false;
    }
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
    ScaffoldMessenger.maybeOf(context)?.showSnackBar(
      SnackBar(
        content: Text(
          unrecorded
              ? 'No $which recorded events on this day.'
              : 'No $which events on this day.',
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
