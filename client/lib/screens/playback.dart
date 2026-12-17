import 'dart:async';
import 'dart:io';

import '../ui/file_dialogs.dart';

import 'package:flutter/foundation.dart'
    show TargetPlatform, ValueListenable, defaultTargetPlatform;
import 'package:material_ui/material_ui.dart';
import 'package:media_kit/media_kit.dart';
import 'package:media_kit_video/media_kit_video.dart';
import 'package:path_provider/path_provider.dart';

import '../api/activity.dart';
import '../api/client.dart';
import '../api/disks.dart';
import '../api/models.dart';
import '../state/timeline.dart';
import '../ui/bookmarks.dart';
import '../ui/confirm_identity.dart';
import '../ui/incident_dialogs.dart';
import '../ui/keyboard.dart' show KeyFocusNode;
import '../ui/widgets.dart';
import '../ui/zoom.dart';
import '../video/playback_proxy.dart';
import '../video/seen.dart' show PauseWhenHidden;
import '../ui/privacy.dart';
import 'day_timeline.dart';
import 'playback_controls.dart';

export 'day_timeline.dart';
export 'playback_controls.dart';

/// Recorded video for one camera: see what was recorded over any stretch
/// from a month to a few seconds, and play from any moment, at speeds
/// from a quarter to 16 times, a frame at a time while paused.
class PlaybackPage extends StatefulWidget {
  const PlaybackPage({
    super.key,
    required this.client,
    required this.media,
    required this.stream,
    required this.title,
    this.startAt,
    this.embedded = false,
    this.onPosition,
    this.loadAlarms,
    this.loadActivity,
    this.liveAlarms,
    this.liveChanges,
    this.recordMode = '',
    this.canExport = false,
    this.bookmarks,
    this.userName = '',
    this.isAdmin = false,
    this.privacy = const [],
    this.turn = 0,
    this.incidents,
    this.retentionDays = 0,
  });

  /// How many days this camera's recordings are kept, by its own setting
  /// ([Camera.retentionDays]); 0 goes by the server's
  /// ([MediaInfo.retentionDays]). Earlier time is hatched on the
  /// timeline.
  final int retentionDays;

  /// Where clips, bookmarks and exports of this camera are added to
  /// incidents; null leaves out Add to incident. Only for operators, and
  /// only for the home server's cameras.
  final IncidentSource? incidents;

  /// Areas to cover, for cameras that can't hide them themselves.
  final List<Zone> privacy;

  /// How far the app turns the picture, clockwise (see [Camera.turn]).
  /// Exported clips stay as the camera recorded them.
  final int turn;

  /// Bookmarks on this camera's recordings; null hides them. Operators
  /// (who can export) can add them, and remove their own; admins any.
  final BookmarkSource? bookmarks;
  final String userName;
  final bool isAdmin;

  /// Operators and admins can save clips.
  final bool canExport;

  final ApiClient client;
  final MediaInfo media;
  final StreamPath stream;
  final String title;
  final bool embedded;
  final ValueChanged<DateTime>? onPosition;

  /// Where to start playing, such as an alarm; null plays the latest.
  final DateTime? startAt;

  /// Loads this camera's alarms in a time range, to mark them on the
  /// timeline when [loadActivity] can't (servers up to 0.19.1); null
  /// shows none.
  final Future<List<Alarm>> Function(DateTime from, DateTime to)? loadAlarms;

  /// Loads the motion, detections and alarms the timeline shows for a
  /// time range; null, or a server without it, uses [loadAlarms].
  final Future<CameraActivity> Function(DateTime from, DateTime to)?
  loadActivity;

  /// This camera's alarms as the app hears of them, read again when
  /// [liveChanges] says they changed, so today's timeline grows with
  /// what happens while it is open.
  final List<Alarm> Function()? liveAlarms;
  final Listenable? liveChanges;

  /// The camera's recording mode ([Camera.recordMode]), for the key while
  /// the server doesn't say.
  final String recordMode;

  @override
  State<PlaybackPage> createState() => _PlaybackPageState();
}

class _PlaybackPageState extends State<PlaybackPage> {
  late final Player _player = Player();
  late final VideoController _video = VideoController(_player);
  PlaybackProxy? _proxy;
  final _subs = <StreamSubscription<Object?>>[];

  /// The player's own keyboard focus: the playback keys work while it has
  /// it (see [PlaybackKeys]). Clicking the video gives it the keyboard.
  final _keys = FocusNode(debugLabel: 'Recording player');

  /// Pauses the recording while its page is hidden, such as a tab kept
  /// behind Live, and plays on when it shows again.
  late final _seen = PauseWhenHidden(
    pause: () => _player.pause(),
    play: () => _player.play(),
  );

  /// The server's clock, which recorded times are read on: its time zone
  /// when it says (servers after 0.19.1), else this device's. A server
  /// that knows its zone only as "Local" gives no name to show.
  late final ClockZone _zone =
      ClockZone.parse(
        widget.media.posixTz,
        name: widget.media.timeZone == 'Local' ? '' : widget.media.timeZone,
      ) ??
      ClockZone.local;

  /// What the timeline shows: any stretch from 10 seconds to 31 days.
  late TimelineView _view;
  bool _started = false;

  /// The whole days the recordings, activity and bookmarks below cover
  /// (see [loadRange]); null until the first load.
  TimelineView? _loaded;
  List<RecordingSpan> _spans = const [];

  /// Recording disks that may hold more of what is loaded but are not
  /// connected (servers from 0.21 say), and their names, for admins.
  List<UnavailableDisk> _unavailable = const [];
  Map<int, String> _diskLabels = const {};
  CameraActivity _activity = const CameraActivity();

  /// The timeline, shared by the bar, the key and Previous and Next
  /// event.
  final _timeline = TimelineCache();
  List<Bookmark> _bookmarks = const [];

  /// The bookmark picked in the Bookmarks sheet, drawn larger.
  int? _highlight;

  /// The clip to export, set from the playhead or by dragging its flags.
  DateTime? _markIn, _markOut;

  /// A load the page waits on, such as the first: the video shows a
  /// spinner. [_fetching] is a load for a panned or zoomed timeline,
  /// while what plays goes on.
  bool _loading = true, _fetching = false;

  /// The moment a load the page waits on plays from, for "Loading
  /// 02:51:56…".
  late DateTime? _pending = _firstMoment;

  /// Where the page first plays from: a little before the moment asked
  /// for, to see what led up to it; a tile's recordings start at the
  /// moment itself. Null plays the latest recording.
  DateTime? get _firstMoment {
    final seek = widget.startAt;
    if (seek == null || widget.embedded) return seek;
    return seek.subtract(const Duration(seconds: 10));
  }

  String? _error;

  /// The moment the current clip starts; the player's position adds to it.
  DateTime? _clipStart;
  Duration _clipLength = Duration.zero;
  Duration _position = Duration.zero;
  bool _playing = false;
  double _speed = 1;

  DateTime? get _now => _clipStart?.add(_position);

  /// Counts loads, so an older answer that comes late is dropped instead
  /// of drawn over the time now shown.
  int _run = 0;

  /// The step between the marks on the ruler as drawn, which Page Up
  /// and Page Down move by; null until the timeline is laid out.
  Duration? _markStep;

  /// Waits for the user to stop panning or zooming before loading.
  Timer? _settle;
  static const _settleTime = Duration(milliseconds: 300);

  @override
  void initState() {
    super.initState();
    _subs.add(
      _player.stream.position.listen((p) {
        if (!mounted) return;
        final before = _now;
        setState(() => _position = p);
        final now = _now;
        if (now == null) return;
        widget.onPosition?.call(now);
        // The timeline turns the page as the playhead plays off its end,
        // but stays where the user moved it while it is out of sight.
        if (before != null &&
            _view.contains(before) &&
            !now.isBefore(_view.to)) {
          _show(_view.following(now));
        }
      }),
    );
    _subs.add(
      _player.stream.playing.listen((p) {
        if (mounted) setState(() => _playing = p);
      }),
    );
    _subs.add(
      _player.stream.completed.listen((done) {
        final start = _clipStart;
        if (done && start != null) _play(start.add(_clipLength));
      }),
    );
    // The playback keys work at once in a tile's recordings too, unless
    // a button or text box already has the keyboard.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      final had = FocusManager.instance.primaryFocus;
      if (mounted && (had == null || had is KeyFocusNode)) {
        _keys.requestFocus();
      }
    });
    PlaybackProxy.start(widget.client, widget.media.playbackPort).then((p) {
      if (!mounted) {
        p.close();
        return;
      }
      _proxy = p;
      final first = _firstMoment;
      _load(
        loadRange(_view, zone: _zone),
        play: first,
        latest: first == null,
      );
    });
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _seen.onScreen(
      TickerMode.valuesOf(context).enabled,
      playing: _player.state.playing,
    );
    if (_started) return;
    _started = true;
    // Open in tile asks for a minute around the moment; a search result
    // for the stretch it covers. Otherwise the whole day.
    final at = widget.startAt;
    _view =
        PlaybackStart.of(context)?.viewFor(at) ??
        TimelineView.day(at ?? DateTime.now(), zone: _zone);
  }

  @override
  void dispose() {
    _settle?.cancel();
    for (final s in _subs) {
      s.cancel();
    }
    _player.dispose();
    _proxy?.close();
    _keys.dispose();
    super.dispose();
  }

  /// When the oldest recording kept starts, by the camera's own setting
  /// or else the server's; null when recordings are kept until the disk
  /// is full.
  DateTime? get _keptFrom {
    final days = widget.retentionDays > 0
        ? widget.retentionDays
        : widget.media.retentionDays;
    return days > 0 ? DateTime.now().subtract(Duration(days: days)) : null;
  }

  /// Loads the recordings, activity and bookmarks of [range]. Then plays
  /// from [play], or with [latest] from the most recent recording in it,
  /// as a day picked does; without either, what plays goes on.
  Future<void> _load(
    TimelineView range, {
    DateTime? play,
    bool latest = false,
  }) async {
    final run = ++_run;
    _settle?.cancel();
    final waits = play != null || latest;
    setState(() {
      if (waits) {
        _loading = true;
        _pending = play;
      } else {
        _fetching = true;
      }
      _error = null;
    });
    try {
      final list = await widget.client.recordingList(
        widget.media.playbackPort,
        widget.stream.path,
        range.from,
        range.to,
      );
      final spans = list.spans;
      if (list.unavailable.isNotEmpty) unawaited(_loadDiskLabels());
      final activity = await loadActivityInPieces(
        range.from,
        range.to,
        activity: widget.loadActivity,
        alarms: widget.loadAlarms,
        recordMode: widget.recordMode,
      );
      final marks = await _bookmarksIn(range);
      if (!mounted || run != _run) return;
      setState(() {
        _spans = spans;
        _unavailable = list.unavailable;
        _activity = activity;
        _bookmarks = marks ?? const [];
        _loaded = range;
        _loading = _fetching = false;
        _pending = null;
      });
      if (play != null) {
        await _start(play);
      } else if (latest) {
        if (spans.isEmpty) {
          await _player.stop();
          if (mounted && run == _run) setState(() => _clipStart = null);
          return;
        }
        // The most recent recording, a minute before its end.
        final last = spans.last;
        final t = last.end.subtract(const Duration(minutes: 1));
        await _play(t.isBefore(last.start) ? last.start : t);
      }
    } catch (e) {
      if (mounted && run == _run) {
        setState(() {
          _loading = _fetching = false;
          _pending = null;
          _error = errorText(e);
        });
      }
    }
  }

  /// The recording disks' names, for admins, who may see them; others
  /// are told only that a disk is not connected.
  Future<void> _loadDiskLabels() async {
    if (!widget.isAdmin || _diskLabels.isNotEmpty) return;
    try {
      final d = await widget.client.recordingDisks();
      if (!mounted) return;
      setState(() => _diskLabels = {for (final x in d.disks) x.id: x.label});
    } catch (_) {
      // "Disk 2" then.
    }
  }

  /// This camera's bookmarks in [range]; null when they can't be read.
  Future<List<Bookmark>?> _bookmarksIn(TimelineView range) async {
    final src = widget.bookmarks;
    if (src == null) return const [];
    try {
      return await src.bookmarks(
        cameraId: widget.stream.cameraId,
        after: range.from,
        before: range.to,
        limit: 1000,
      );
    } catch (_) {
      return null;
    }
  }

  /// Loads again after a load failed.
  void _retry() {
    final now = _now;
    if (now != null) {
      _load(loadRange(_view, zone: _zone));
    } else {
      _load(loadRange(_view, zone: _zone), latest: true);
    }
  }

  /// Shows [v] on the timeline, and loads what it shows once the user
  /// stops moving it, unless that is loaded already.
  void _show(TimelineView v) {
    if (v != _view) setState(() => _view = v);
    _settle?.cancel();
    if (rangeCovers(_loaded, v)) return;
    _settle = Timer(_settleTime, _settled);
  }

  /// Loads what the timeline shows once it has stopped moving. While a
  /// load that will play is under way, such as the first or Open in
  /// tile's, it waits for that load to finish: a load in its place would
  /// drop what it was to play.
  void _settled() {
    if (!mounted) return;
    switch (settledLoad(_loaded, _view, waiting: _loading)) {
      case SettledLoad.none:
        break;
      case SettledLoad.later:
        _settle = Timer(_settleTime, _settled);
      case SettledLoad.now:
        _load(loadRange(_view, zone: _zone));
    }
  }

  /// Zooms in (1) or out (-1) around the playhead, or the middle when it
  /// is out of sight.
  void _zoom(int steps) =>
      _zoomTo(_view.zoomed(steps > 0 ? 0.5 : 2.0, around: _zoomAround()));

  void _zoomTo(TimelineView v) => _show(v.limited(now: DateTime.now()));

  DateTime? _zoomAround() {
    final now = _now;
    return now != null && _view.contains(now) ? now : null;
  }

  /// Loads the activity again after it couldn't be loaded, without
  /// stopping what plays.
  Future<void> _reloadActivity() async {
    final run = _run;
    final range = _loaded;
    if (range == null) return;
    final activity = await loadActivityInPieces(
      range.from,
      range.to,
      activity: widget.loadActivity,
      alarms: widget.loadAlarms,
      recordMode: widget.recordMode,
    );
    if (mounted && run == _run) setState(() => _activity = activity);
  }

  /// Plays from [t]: the timeline moves to show it, and the days around
  /// it are loaded first when they aren't.
  Future<void> _play(DateTime t) async {
    final shown = _view.contains(t) ? _view : _view.following(t);
    if (shown != _view) setState(() => _view = shown);
    final loaded = _loaded;
    if (loaded == null || !loaded.contains(t)) {
      await _load(loadRange(_view, zone: _zone), play: t);
      return;
    }
    _show(_view);
    await _start(t);
  }

  /// Opens the recording at [t], or the next one after it, from the
  /// days loaded.
  Future<void> _start(DateTime t) async {
    final proxy = _proxy;
    if (proxy == null) return;
    final from = playableFrom(_spans, t);
    if (from == null) {
      // Nothing more in the days loaded: the next recording after them.
      final next = await _later(t);
      if (!mounted) return;
      if (next == null) {
        if (_spans.isNotEmpty || _clipStart != null) {
          _snack('Nothing was recorded after that time.');
        }
        return;
      }
      await _play(next);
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
    // Out of sight, it waits to play until its page shows.
    final play = _seen.shown;
    await _player.open(Media(proxy.local(url).toString()), play: play);
    if (!play) _seen.held();
    if (_speed != 1) await _player.setRate(_speed);
  }

  /// The start of the first recording after [t], looking past the days
  /// loaded up to now; null when there is none.
  Future<DateTime?> _later(DateTime t) async {
    final loaded = _loaded;
    final now = DateTime.now();
    final from = loaded == null || loaded.to.isBefore(t) ? t : loaded.to;
    if (!from.isBefore(now)) return null;
    try {
      final spans = await widget.client.recordings(
        widget.media.playbackPort,
        widget.stream.path,
        from,
        now,
      );
      final all = [..._spans, ...spans]
        ..sort((a, b) => a.start.compareTo(b.start));
      return playableFrom(all, t.isBefore(from) ? from : t);
    } catch (_) {
      return null;
    }
  }

  /// Next recording: over the gap after the one playing, looking past
  /// the days loaded.
  Future<void> _nextRecording() async {
    final now = _now;
    if (now == null) return;
    var next = nextRecording(_spans, now);
    if (next == null) {
      final loaded = _loaded;
      final today = DateTime.now();
      if (loaded != null && loaded.to.isBefore(today)) {
        try {
          final more = await widget.client.recordings(
            widget.media.playbackPort,
            widget.stream.path,
            loaded.to,
            today,
          );
          next = nextRecording([..._spans, ...more], now);
        } catch (_) {}
      }
    }
    if (!mounted) return;
    if (next == null) return _snack('There is no later recording.');
    await _play(next);
  }

  /// Previous recording: the start of the one playing, or over the gap
  /// to the one before, looking before the days loaded.
  Future<void> _previousRecording() async {
    final now = _now;
    if (now == null) return;
    var back = previousRecording(_spans, now);
    final loaded = _loaded;
    final kept = _keptFrom;
    if (back == null &&
        loaded != null &&
        (kept == null || loaded.from.isAfter(kept))) {
      // A month before is as far as one press looks.
      var from = loaded.from.subtract(const Duration(days: 31));
      if (kept != null && from.isBefore(kept)) from = kept;
      try {
        final more = await widget.client.recordings(
          widget.media.playbackPort,
          widget.stream.path,
          from,
          loaded.from,
        );
        back = previousRecording([...more, ..._spans], now);
      } catch (_) {}
    }
    if (!mounted) return;
    if (back == null) return _snack('There is no earlier recording.');
    await _play(back);
  }

  void _skip(Duration by) {
    final now = _now;
    if (now != null) _play(now.add(by));
  }

  /// Steps one frame, only while paused: mpv's frame-step and
  /// frame-back-step.
  Future<void> _frame(bool forward) async {
    if (_clipStart == null) return;
    if (_playing) return _snack('Pause to step one frame at a time.');
    final p = _player.platform;
    if (p is NativePlayer) {
      await p.command([forward ? 'frame-step' : 'frame-back-step']);
    }
  }

  void _setSpeed(double speed) {
    if (speed == _speed) return;
    setState(() => _speed = speed);
    _player.setRate(speed);
  }

  void _setStart(DateTime now) => setState(() {
    _markIn = now;
    if (_markOut != null && !_markOut!.isAfter(now)) _markOut = null;
  });

  void _setEnd(DateTime now) => setState(() {
    _markOut = now;
    if (_markIn != null && !_markIn!.isBefore(now)) _markIn = null;
  });

  Widget _exportBar(BuildContext context, DateTime? now) {
    final a = _markIn, b = _markOut;
    final theme = Theme.of(context);
    String describe() {
      if (a == null && b == null) {
        return widget.incidents == null
            ? 'Set the start and end of a clip to export it.'
            : 'Set the start and end of a clip to export it or add it to an '
                  'incident.';
      }
      if (a == null || b == null) {
        return a != null
            ? 'Starts ${clock(a, zone: _zone)}'
            : 'Ends ${clock(b!, zone: _zone)}';
      }
      return '${clock(a, zone: _zone)} to ${clock(b, zone: _zone)} '
          '(${formatLength(b.difference(a))})';
    }

    return Wrap(
      spacing: 8,
      runSpacing: 8,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: [
        Tooltip(
          message: 'Start the clip at the playhead ([)',
          child: OutlinedButton.icon(
            onPressed: now == null ? null : () => _setStart(now),
            icon: const Icon(Icons.first_page),
            label: const Text('Set start'),
          ),
        ),
        Tooltip(
          message: 'End the clip at the playhead (])',
          child: OutlinedButton.icon(
            onPressed: now == null ? null : () => _setEnd(now),
            icon: const Icon(Icons.last_page),
            label: const Text('Set end'),
          ),
        ),
        Text(
          describe(),
          style: theme.textTheme.bodySmall?.copyWith(
            color: theme.colorScheme.onSurfaceVariant,
          ),
        ),
        if (a != null || b != null)
          TextButton(
            onPressed: () => setState(() => _markIn = _markOut = null),
            child: const Text('Clear'),
          ),
        FilledButton.tonalIcon(
          onPressed: a != null && b != null ? () => _export(a, b) : null,
          icon: const Icon(Icons.download),
          label: const Text('Export clip'),
        ),
        if (widget.incidents != null)
          OutlinedButton.icon(
            onPressed: a != null && b != null
                ? () => _clipToIncident(a, b)
                : null,
            icon: const Icon(Icons.create_new_folder_outlined),
            label: const Text('Add to incident'),
          ),
      ],
    );
  }

  /// Adds the clip between the start and end to an incident, which keeps
  /// its video with a bookmark of its own.
  Future<void> _clipToIncident(DateTime from, DateTime to) async {
    final length = to.difference(from);
    if (length < const Duration(seconds: 1)) {
      _snack('A clip must be at least 1 second long. Move the start or end.');
      return;
    }
    if (length > const Duration(hours: 24)) {
      _snack(
        'An incident keeps clips of up to 24 hours. Move the start or end.',
      );
      return;
    }
    final got = await addToIncident(
      context,
      source: widget.incidents!,
      item: NewIncidentItem.clip(widget.stream.cameraId, from, to),
      title: 'Clip of ${widget.title}',
    );
    // The incident keeps the clip's video with a bookmark: show it.
    if (got != null && got.problem == null) await _reloadBookmarks();
  }

  Future<void> _bookmarkToIncident(Bookmark b) => addToIncident(
    context,
    source: widget.incidents!,
    item: NewIncidentItem.bookmark(b.id),
    title: b.note.isEmpty ? 'Bookmark on ${widget.title}' : b.note,
  );

  Future<void> _export(DateTime from, DateTime to) => exportClipToFile(
    context,
    client: widget.client,
    cameraId: widget.stream.cameraId,
    title: widget.title,
    from: from,
    to: to,
    incidents: widget.incidents,
    zone: _zone,
  );

  Future<void> _reloadBookmarks() async {
    final range = _loaded;
    if (widget.bookmarks == null || range == null) return;
    final marks = await _bookmarksIn(range);
    if (mounted && marks != null && range == _loaded) {
      setState(() => _bookmarks = marks);
    }
  }

  /// Bookmarks the marked clip if both ends are set, else the playhead.
  Future<void> _addBookmark(DateTime now) async {
    final src = widget.bookmarks!;
    final a = _markIn, b = _markOut;
    final (start, end) = a != null && b != null ? (a, b) : (now, null);
    final note = await showDialog<String>(
      context: context,
      builder: (_) =>
          BookmarkNoteDialog(when: bookmarkWhen(start, end, zone: _zone)),
    );
    if (note == null || !mounted) return;
    try {
      await src.addBookmark(widget.stream.cameraId, start, note, end: end);
      _snack('Bookmark saved.');
      await _reloadBookmarks();
    } on ApiException catch (e) {
      _snack('Could not save the bookmark: ${e.message}');
    } catch (e) {
      _snack('Could not save the bookmark: ${errorText(e)}');
    }
  }

  bool _canRemove(Bookmark b) =>
      widget.isAdmin || (widget.canExport && b.by == widget.userName);

  Future<void> _showBookmarks() async {
    final picked = await showModalBottomSheet<Bookmark>(
      context: context,
      showDragHandle: true,
      isScrollControlled: true,
      builder: (context) => StatefulBuilder(
        builder: (context, setSheet) => ConstrainedBox(
          constraints: BoxConstraints(
            maxHeight: MediaQuery.sizeOf(context).height * 0.6,
          ),
          child: BookmarkList(
            bookmarks: _bookmarks,
            zone: _zone,
            onOpen: (b) => Navigator.pop(context, b),
            onAddToIncident: widget.incidents == null
                ? null
                : (b) {
                    Navigator.pop(context);
                    _bookmarkToIncident(b);
                  },
            canRemove: _canRemove,
            onRemove: (b) async {
              if (!await confirmRemoveBookmark(context, b, zone: _zone)) {
                return;
              }
              if (!context.mounted) return;
              try {
                // Someone else's bookmark asks for the password again on
                // servers after 0.19.0.
                final done = await withIdentity(context, (
                  password,
                  code,
                ) async {
                  await widget.bookmarks!.deleteBookmark(
                    b.id,
                    confirmPassword: password,
                    confirmCode: code,
                  );
                  return true;
                }, action: 'Remove');
                if (done == null) return;
              } catch (e) {
                if (mounted) {
                  _snack('Could not remove the bookmark: ${errorText(e)}');
                }
                return;
              }
              await _reloadBookmarks();
              // The sheet may have been closed while it was removed.
              if (context.mounted) setSheet(() {});
            },
          ),
        ),
      ),
    );
    if (picked != null && mounted) {
      // Drawn larger, with its note, and played from just before it.
      setState(() => _highlight = picked.id);
      _play(picked.start.subtract(const Duration(seconds: 5)));
    }
  }

  void _snack(String text) =>
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));

  /// The day the timeline's middle is in, on the server's clock.
  DateTime get _shownDay {
    final l = _zone.wall(_view.centre);
    return DateTime(l.year, l.month, l.day);
  }

  Future<void> _pickDay() async {
    final today = _zone.wall(DateTime.now());
    final kept = _keptFrom;
    final first = kept == null
        ? DateTime(today.year, today.month, today.day - 365)
        : _zone.wall(kept);
    final last = DateTime(today.year, today.month, today.day);
    var shown = _shownDay;
    if (shown.isAfter(last)) shown = last;
    // An alarm older than the recordings kept still opens on its day.
    var firstDay = DateTime(first.year, first.month, first.day);
    if (shown.isBefore(firstDay)) firstDay = shown;
    final picked = await showDatePicker(
      context: context,
      initialDate: shown,
      firstDate: firstDay,
      lastDate: last,
    );
    if (picked != null && mounted) _goDay(picked);
  }

  void _shiftDay(int days) {
    final l = _shownDay;
    final next = DateTime(l.year, l.month, l.day + days);
    if (_zone.at(next.year, next.month, next.day).isAfter(DateTime.now())) {
      return;
    }
    _goDay(next);
  }

  /// Shows the whole of [day] (a date on the server's clock) and plays
  /// its most recent recording.
  void _goDay(DateTime day) {
    final start = _zone.at(day.year, day.month, day.day);
    setState(() {
      _view = TimelineView.day(start, zone: _zone);
      _highlight = null;
    });
    _load(loadRange(_view, zone: _zone), latest: true);
  }

  /// This camera's alarms as the app hears of them, while the time loaded
  /// takes in now; null for other times, which don't change.
  List<Alarm>? _live() {
    final live = widget.liveAlarms;
    final range = _loaded;
    if (live == null || range == null) return null;
    final now = DateTime.now();
    return now.isBefore(range.from) || !now.isBefore(range.to) ? null : live();
  }

  TimelineView get _range => _loaded ?? loadRange(_view, zone: _zone);

  TimelineModel _model(List<Alarm>? live) {
    final r = _range;
    return _timeline.model(
      from: r.from,
      to: r.to,
      recordings: _spans,
      activity: _activity,
      live: live,
    );
  }

  /// The date over the ruler, which is also the day picker, with Previous
  /// and Next day beside it.
  Widget _dateRow(BuildContext context) {
    final theme = Theme.of(context);
    final d = _shownDay;
    final lastDay = _zone
        .at(d.year, d.month, d.day + 1)
        .isAfter(DateTime.now());
    final header = dateHeader(_view, zone: _zone);
    return Wrap(
      crossAxisAlignment: WrapCrossAlignment.center,
      children: [
        IconButton(
          tooltip: 'Previous day',
          icon: const Icon(Icons.chevron_left),
          onPressed: () => _shiftDay(-1),
        ),
        Semantics(
          label: '$header. Pick a day',
          button: true,
          excludeSemantics: true,
          child: TextButton(onPressed: _pickDay, child: Text(header)),
        ),
        IconButton(
          tooltip: 'Next day',
          icon: const Icon(Icons.chevron_right),
          onPressed: lastDay ? null : () => _shiftDay(1),
        ),
        if (_fetching)
          Semantics(
            label: 'Loading this part of the timeline',
            child: const Padding(
              padding: EdgeInsets.symmetric(horizontal: 8),
              child: SizedBox.square(
                dimension: 16,
                child: CircularProgressIndicator(strokeWidth: 2),
              ),
            ),
          )
        else if (_error != null && _clipStart != null) ...[
          Icon(Icons.error_outline, size: 18, color: theme.colorScheme.error),
          const SizedBox(width: 4),
          Text(
            'This part of the timeline couldn\'t be loaded.',
            style: theme.textTheme.bodySmall,
          ),
          TextButton(onPressed: _retry, child: const Text('Try again')),
        ],
      ],
    );
  }

  /// The bar, Previous and Next event, the zoom and the key, built again
  /// when the camera's alarms change.
  Widget _timelineArea(BuildContext context) {
    Widget build(BuildContext context) {
      final live = _live();
      final model = _model(live);
      final now = DateTime.now();
      final kept = _keptFrom;
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (_unavailable.isNotEmpty)
            UnavailableBanner(
              text: unavailableBanner(
                _unavailable,
                labels: _diskLabels,
                admin: widget.isAdmin,
              ),
            ),
          DayTimeline(
            day: _range.from,
            spans: _spans,
            unavailable: unavailableSpans(
              _unavailable,
              _range.from,
              _range.to,
              now: now,
            ),
            activity: _activity,
            live: live,
            cache: _timeline,
            bookmarks: _bookmarks,
            playhead: _now,
            loaded: _range,
            view: _view,
            onView: _show,
            zone: _zone,
            keptFrom: kept,
            selection: (_markIn, _markOut),
            onSelection: widget.canExport
                ? (s) => setState(() {
                    _markIn = s.$1;
                    _markOut = s.$2;
                  })
                : null,
            highlight: _highlight,
            onStep: (s) => _markStep = s,
            onPick: _play,
          ),
          const SizedBox(height: 8),
          Wrap(
            alignment: WrapAlignment.spaceBetween,
            crossAxisAlignment: WrapCrossAlignment.center,
            spacing: 8,
            runSpacing: 8,
            children: [
              EventSteps(
                model: () => _model(_live()),
                position: () => _now,
                onJump: _play,
              ),
              ZoomControls(
                view: _view,
                onZoom: _zoom,
                onSpan: (s) =>
                    _zoomTo(_view.withSpan(s, around: _zoomAround())),
              ),
            ],
          ),
          const SizedBox(height: 8),
          TimelineKey(
            model: model,
            bookmarks: widget.bookmarks != null,
            onRetry: _reloadActivity,
            future: _view.to.isAfter(now),
            beforeKept: kept != null && _view.from.isBefore(kept),
          ),
        ],
      );
    }

    final changes = widget.liveChanges;
    return changes == null
        ? build(context)
        : ListenableBuilder(
            listenable: changes,
            builder: (context, _) => build(context),
          );
  }

  /// What shows over the video while there is nothing to play.
  Widget? _overlay() {
    if (_loading) {
      final at = _pending;
      return Center(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            const CircularProgressIndicator(),
            if (at != null) ...[
              const SizedBox(height: 12),
              Padding(
                padding: const EdgeInsets.symmetric(horizontal: 16),
                child: Text(
                  loadingText(widget.title, at, zone: _zone),
                  textAlign: TextAlign.center,
                  style: const TextStyle(
                    color: Colors.white70,
                    fontFeatures: [FontFeature.tabularFigures()],
                  ),
                ),
              ),
            ],
          ],
        ),
      );
    }
    if (_clipStart != null) return null;
    final error = _error;
    if (error != null) return _Message(error, onRetry: _retry);
    if (_loaded != null && _spans.isEmpty && _unavailable.isNotEmpty) {
      return _Message(
        unavailableBanner(
          _unavailable,
          labels: _diskLabels,
          admin: widget.isAdmin,
        ),
      );
    }
    if (_loaded != null && _spans.isEmpty) {
      return _Message(
        _range.span > const Duration(hours: 25)
            ? 'Nothing was recorded on these days.'
            : 'Nothing was recorded on this day.',
      );
    }
    return null;
  }

  @override
  Widget build(BuildContext context) {
    final now = _now;
    final ready = _clipStart != null;
    final overlay = _overlay();
    final theme = Theme.of(context);
    return PlaybackKeys(
      player: _keys,
      onPlayPause: ready ? _player.playOrPause : null,
      onSkip: ready ? _skip : null,
      onFrame: ready ? _frame : null,
      onSpeed: ready ? (steps) => _setSpeed(stepSpeed(_speed, steps)) : null,
      onPage: ready
          ? (steps) => _skip((_markStep ?? pageStep(_view)) * steps)
          : null,
      onZoom: _zoom,
      onClipStart: widget.canExport && ready ? () => _setStart(_now!) : null,
      onClipEnd: widget.canExport && ready ? () => _setEnd(_now!) : null,
      child: Scaffold(
        backgroundColor: Colors.black,
        appBar: widget.embedded
            ? null
            : AppBar(title: Text('${widget.title}: recordings')),
        body: LayoutBuilder(
          builder: (context, box) => Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Expanded(
                child: Focus(
                  focusNode: _keys,
                  autofocus: true,
                  onFocusChange: (_) => setState(() {}),
                  child: Semantics(
                    label: 'Recording of ${widget.title}',
                    hint:
                        'Space plays or pauses. Left and Right move 5 '
                        'seconds.',
                    child: Listener(
                      // Clicking the video gives the playback keys to it.
                      onPointerDown: (_) => _keys.requestFocus(),
                      child: Stack(
                        fit: StackFit.expand,
                        children: [
                          ZoomableVideo(
                            child: TurnedVideo(
                              turn: widget.turn,
                              width: widget.stream.width,
                              height: widget.stream.height,
                              zones: widget.privacy,
                              video: Video(
                                controller: _video,
                                controls: NoVideoControls,
                              ),
                            ),
                          ),
                          ?overlay,
                          if (_keys.hasFocus)
                            IgnorePointer(
                              child: DecoratedBox(
                                decoration: BoxDecoration(
                                  border: Border.all(
                                    color: theme.colorScheme.primary,
                                    width: 2,
                                  ),
                                ),
                              ),
                            ),
                        ],
                      ),
                    ),
                  ),
                ),
              ),
              Material(
                color: theme.colorScheme.surface,
                // At most 60% of the page, so large text and the
                // timeline's key scroll rather than push the video out.
                child: ConstrainedBox(
                  constraints: BoxConstraints(maxHeight: box.maxHeight * 0.6),
                  child: SingleChildScrollView(
                    child: Padding(
                      padding: const EdgeInsets.fromLTRB(12, 8, 12, 12),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [
                          Wrap(
                            alignment: WrapAlignment.spaceBetween,
                            crossAxisAlignment: WrapCrossAlignment.center,
                            spacing: 8,
                            runSpacing: 4,
                            children: [
                              _dateRow(context),
                              PlaybackClock(at: now, zone: _zone),
                            ],
                          ),
                          Center(
                            child: PlaybackControls(
                              playing: _playing,
                              ready: ready,
                              speed: _speed,
                              onPlayPause: _player.playOrPause,
                              onSkip: _skip,
                              onFrame: _frame,
                              onSpeed: _setSpeed,
                              onPreviousRecording: _previousRecording,
                              onNextRecording: _nextRecording,
                            ),
                          ),
                          const SizedBox(height: 4),
                          _timelineArea(context),
                          if (widget.bookmarks != null) ...[
                            const SizedBox(height: 8),
                            Wrap(
                              spacing: 8,
                              runSpacing: 8,
                              children: [
                                if (widget.canExport)
                                  OutlinedButton.icon(
                                    onPressed: now == null
                                        ? null
                                        : () => _addBookmark(now),
                                    icon: const Icon(
                                      Icons.bookmark_add_outlined,
                                    ),
                                    label: Text(
                                      _markIn != null && _markOut != null
                                          ? 'Bookmark the clip'
                                          : 'Add bookmark',
                                    ),
                                  ),
                                TextButton.icon(
                                  onPressed: _showBookmarks,
                                  icon: const Icon(Icons.bookmarks_outlined),
                                  label: Text(
                                    'Bookmarks (${_bookmarks.length})',
                                  ),
                                ),
                              ],
                            ),
                          ],
                          if (widget.canExport) ...[
                            const SizedBox(height: 8),
                            _exportBar(context, now),
                          ],
                        ],
                      ),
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

class _Message extends StatelessWidget {
  const _Message(this.text, {this.onRetry});

  final String text;

  /// Offers Try again under the text, for a load that failed.
  final VoidCallback? onRetry;

  @override
  Widget build(BuildContext context) => Center(
    child: Padding(
      padding: const EdgeInsets.all(24),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(
            text,
            textAlign: TextAlign.center,
            style: const TextStyle(color: Colors.white70),
          ),
          if (onRetry != null) ...[
            const SizedBox(height: 12),
            OutlinedButton.icon(
              onPressed: onRetry,
              icon: const Icon(Icons.refresh),
              label: const Text('Try again'),
              style: OutlinedButton.styleFrom(foregroundColor: Colors.white),
            ),
          ],
        ],
      ),
    ),
  );
}

/// Saves the recording of camera [cameraId] on [client] from [from] to
/// [to] as an MP4 file the user picks (on Android, through its own Save
/// dialog), showing how far it has got with a way to stop it. Then it says
/// where the clip went, with its SHA-256, and offers Add to incident when
/// [incidents] is given. [title], the camera's name, names the file.
/// [zone] is the clock the times it gives are read on, as the timeline
/// gives them.
Future<void> exportClipToFile(
  BuildContext context, {
  required ApiClient client,
  required int cameraId,
  required String title,
  required DateTime from,
  required DateTime to,
  IncidentSource? incidents,
  ClockZone zone = ClockZone.local,
}) async {
  void snack(String text) =>
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));
  if (to.difference(from) > const Duration(hours: 2)) {
    snack('A clip can be at most 2 hours long. Move the start or end.');
    return;
  }
  String two(int n) => '$n'.padLeft(2, '0');
  final l = from.toLocal();
  final name =
      '${title.replaceAll(RegExp(r'[^A-Za-z0-9_-]+'), '-')}_'
      '${l.year}-${two(l.month)}-${two(l.day)}_'
      '${two(l.hour)}-${two(l.minute)}-${two(l.second)}.mp4';
  // On Android the clip goes into the app's cache first. Once it is all
  // in and checked, Android's own Save dialog copies it out to where the
  // person picks, such as Downloads, where it can be opened and shared.
  final android = defaultTargetPlatform == TargetPlatform.android;
  String? path;
  if (android) {
    path = (await cacheFile(name)).path;
  } else if (Platform.isIOS) {
    final dir = await getApplicationDocumentsDirectory();
    path = '${dir.path}/$name';
  } else {
    final loc = await getSaveLocation(
      suggestedName: name,
      acceptedTypeGroups: const [
        XTypeGroup(label: 'MP4 video', extensions: ['mp4']),
      ],
    );
    path = loc?.path;
  }
  if (path == null) return;
  final file = File(path);
  if (!context.mounted) {
    if (android) await _deleteQuietly(file);
    return;
  }
  String? hash;
  Object? error;
  ClipCoverage? coverage;
  var received = 0;
  // Asked again with partial when part of the time is on a disk that is
  // not connected and the user wants the rest.
  for (var partial = false; ; partial = true) {
    final progress = ValueNotifier<ExportProgress>(const (0, Duration.zero));
    final stop = Completer<void>();
    BuildContext? dialog;
    unawaited(
      showDialog<void>(
        context: context,
        barrierDismissible: false,
        builder: (context) {
          dialog = context;
          return ExportProgressDialog(
            length: to.difference(from),
            progress: progress,
            onCancel: () {
              if (!stop.isCompleted) stop.complete();
            },
          );
        },
      ),
    );
    hash = null;
    error = null;
    received = 0;
    final out = file.openWrite();
    try {
      hash = await client.exportClip(
        cameraId,
        from,
        to,
        out,
        onBytes: (n) => progress.value = (received = n, progress.value.$2),
        onTime: (t) => progress.value = (progress.value.$1, t),
        cancel: stop.future,
        partial: partial,
        onCoverage: (c) => coverage = c,
      );
    } catch (e) {
      error = e;
    }
    try {
      await out.close();
    } catch (e) {
      error ??= e;
    }
    // What arrived matched the server's SHA-256 and length; the file on
    // disk must hold all of it too.
    error ??= await checkSavedClip(file, received);
    if (error != null) {
      // A part of a clip is no evidence; don't leave it looking like one.
      await _deleteQuietly(file);
    }
    // The dialog closes even when this page has gone meanwhile.
    final shown = dialog;
    if (shown != null && shown.mounted) Navigator.of(shown).pop();
    progress.dispose();
    if (!context.mounted) {
      if (android) await _deleteQuietly(file);
      return;
    }
    final away = error;
    if (away is! DiskUnavailable || partial) break;
    if (!await askExportTheRest(context, away)) {
      if (android) await _deleteQuietly(file);
      return;
    }
    if (!context.mounted) return;
  }
  if (error is ExportCancelled) {
    snack('Export cancelled. The part already saved was deleted.');
    return;
  }
  var notSaved = false;
  if (android && error == null) {
    try {
      path = await saveCachedFile(file, name, mimeType: 'video/mp4');
    } catch (e) {
      error = e;
      notSaved = true;
    }
    if (!context.mounted) return;
    if (path == null && error == null) {
      snack('The clip was not saved.');
      return;
    }
  }
  await showDialog<void>(
    context: context,
    builder: (dialogContext) => AlertDialog(
      title: Text(
        error == null
            ? 'Clip saved'
            : notSaved
            ? 'Could not save the clip'
            : 'Could not export the clip',
      ),
      content: SelectableText(
        error == null
            ? 'Saved to $path\n\nSHA-256: $hash\n\n'
                  'The server keeps the same fingerprint in its audit log, '
                  'so this copy can be checked later.'
                  '${clipCoverageText(coverage, from: from, to: to, zone: zone)}'
            : notSaved
            ? saveFailure(error)
            : exportFailure(error, saved: received),
      ),
      actions: [
        if (error == null && hash != null && incidents != null)
          TextButton.icon(
            onPressed: () {
              Navigator.pop(dialogContext);
              addToIncident(
                context,
                source: incidents,
                item: NewIncidentItem.export(hash!),
                what: 'the exported clip',
                title: 'Clip of $title',
              );
            },
            icon: const Icon(Icons.create_new_folder_outlined),
            label: const Text('Add to incident'),
          ),
        FilledButton(
          onPressed: () => Navigator.pop(dialogContext),
          child: const Text('Done'),
        ),
      ],
    ),
  );
}

/// Asks whether to export what can be read, when part of the time is on
/// a disk that is not connected (section 12.9 of
/// docs/product/recording-disks-design.md).
Future<bool> askExportTheRest(BuildContext context, DiskUnavailable e) async {
  final ok = await showDialog<bool>(
    context: context,
    builder: (context) => AlertDialog(
      title: const Text('Part of this time can’t be exported'),
      content: Text('${sentence(e.message)} Export what can be read?'),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context, false),
          child: const Text('Cancel'),
        ),
        FilledButton(
          onPressed: () => Navigator.pop(context, true),
          child: const Text('Export the rest'),
        ),
      ],
    ),
  );
  return ok == true;
}

/// What an exported clip leaves out, after "Clip saved": its gaps, and
/// where it starts or ends when that is not the time asked; empty when
/// it is whole. [c] is null from servers before 0.21. Times are read on
/// [zone], the server's clock that the timeline shows.
String clipCoverageText(
  ClipCoverage? c, {
  required DateTime from,
  required DateTime to,
  ClockZone zone = ClockZone.local,
}) {
  if (c == null) return '';
  String t(DateTime x) => clock(x, zone: zone);

  final out = <String>[];
  if (c.gaps.isNotEmpty) {
    final listed = [for (final (a, b) in c.gaps) '${t(a)} to ${t(b)}'];
    final more = c.moreGaps > 0 ? ' and ${c.moreGaps} more' : '';
    out.add(
      'The clip has gaps: ${listed.join(', ')}$more. The export record '
      'lists them.',
    );
  }
  final a = c.start, b = c.end;
  const slack = Duration(seconds: 1);
  if (a != null &&
      b != null &&
      (a.difference(from) > slack || to.difference(b) > slack)) {
    out.add('It covers ${t(a)} to ${t(b)} of the time asked.');
  }
  return out.isEmpty ? '' : '\n\n${out.join(' ')}';
}

/// What the banner over the timeline says when some recordings may be on
/// a disk that is not connected. Admins see the disks' names ([labels],
/// else "Disk 2"); others, who may not see them, are told only that a
/// disk is not connected.
String unavailableBanner(
  List<UnavailableDisk> disks, {
  Map<int, String> labels = const {},
  bool admin = false,
}) {
  final ids = {for (final d in disks) d.diskId}.toList()..sort();
  if (!admin) {
    return 'Some recordings of this camera are on a disk that is not '
        'connected.';
  }
  if (ids.length == 1 && ids.first == 0) {
    return 'Some recordings of this camera are in the recordings folder, '
        'which can’t be read now.';
  }
  final names = [
    for (final id in ids)
      if (id != 0) '“${labels[id] ?? 'Disk $id'}”',
  ];
  final joined = names.length == 1
      ? names.first
      : '${names.sublist(0, names.length - 1).join(', ')} and ${names.last}';
  return 'Some recordings of this camera are on $joined, which '
      '${names.length == 1 ? 'is' : 'are'} not connected.';
}

/// The banner over the timeline: some recordings may be on a disk that is
/// not connected.
class UnavailableBanner extends StatelessWidget {
  const UnavailableBanner({super.key, required this.text});

  final String text;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Padding(
      padding: const EdgeInsets.only(bottom: 8),
      child: Row(
        children: [
          Icon(Icons.storage, size: 18, color: theme.colorScheme.error),
          const SizedBox(width: 8),
          Expanded(child: Text(text, style: theme.textTheme.bodySmall)),
        ],
      ),
    );
  }
}

Future<void> _deleteQuietly(File file) async {
  try {
    await file.delete();
  } catch (_) {}
}

/// Checks that [file] holds all [bytes] of an exported clip once closed:
/// a full disk can leave it short. Returns why it does not, or null.
Future<ExportIncomplete?> checkSavedClip(File file, int bytes) async {
  int saved;
  try {
    saved = await file.length();
  } catch (_) {
    return const ExportIncomplete('The saved clip could not be read back.');
  }
  if (saved == bytes) return null;
  return ExportIncomplete(
    'Only $saved of the clip’s $bytes bytes were saved. Check that the '
    'disk has room.',
  );
}

/// Why an export failed, for people, after the part of it already
/// [saved] (in bytes) was deleted.
String exportFailure(Object error, {required int saved}) {
  final why = errorText(error);
  if (saved == 0 && error is! ExportIncomplete) return why;
  return '$why\n\nThe part already saved was deleted, so it can’t be taken '
      'for the whole clip. Try the export again.';
}

/// Why a whole, checked clip could not be saved where the user chose
/// (Android's Save dialog), for people. Nothing is left there.
String saveFailure(Object error) =>
    'The whole clip was exported, but it could not be saved where you '
    'chose: ${errorText(error)}\n\nNothing was left there. Try the export '
    'again, or choose another place.';

/// How far an export has got: the bytes saved, and how far into the clip
/// the video has come.
typedef ExportProgress = (int bytes, Duration received);

/// Shows an export as it runs, against the clip's length, with a way to
/// stop it. Back does nothing while it runs, so an export is never left
/// going with nothing on screen.
class ExportProgressDialog extends StatefulWidget {
  const ExportProgressDialog({
    super.key,
    required this.length,
    required this.progress,
    required this.onCancel,
  });

  /// How long the clip is.
  final Duration length;
  final ValueListenable<ExportProgress> progress;
  final VoidCallback onCancel;

  @override
  State<ExportProgressDialog> createState() => _ExportProgressDialogState();
}

class _ExportProgressDialogState extends State<ExportProgressDialog> {
  bool _cancelling = false;

  @override
  Widget build(BuildContext context) => PopScope(
    canPop: false,
    child: AlertDialog(
      title: const Text('Exporting clip'),
      content: ValueListenableBuilder(
        valueListenable: widget.progress,
        builder: (context, p, _) {
          final (bytes, received) = p;
          final total = widget.length.inMilliseconds;
          final done = total <= 0 || received <= Duration.zero
              ? null
              : (received.inMilliseconds / total).clamp(0.0, 1.0);
          final mb = '${(bytes / 1048576).toStringAsFixed(1)} MB saved';
          return Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              LinearProgressIndicator(value: _cancelling ? null : done),
              const SizedBox(height: 16),
              Text(
                _cancelling
                    ? 'Cancelling…'
                    : done == null
                    ? 'Starting… $mb'
                    : '${formatLength(received)} of '
                          '${formatLength(widget.length)} '
                          '(${(done * 100).floor()}%). $mb',
              ),
            ],
          );
        },
      ),
      actions: [
        TextButton(
          onPressed: _cancelling
              ? null
              : () {
                  setState(() => _cancelling = true);
                  widget.onCancel();
                },
          child: const Text('Cancel'),
        ),
      ],
    ),
  );
}
