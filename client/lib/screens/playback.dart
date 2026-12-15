import 'dart:async';
import 'dart:io';

import '../ui/file_dialogs.dart';

import 'package:flutter/foundation.dart'
    show TargetPlatform, ValueListenable, defaultTargetPlatform;
import 'package:material_ui/material_ui.dart';
import 'package:media_kit/media_kit.dart';
import 'package:media_kit_video/media_kit_video.dart';
import 'package:path_provider/path_provider.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../state/timeline.dart';
import '../ui/bookmarks.dart';
import '../ui/confirm_identity.dart';
import '../ui/incident_dialogs.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import '../ui/zoom.dart';
import '../video/playback_proxy.dart';
import '../ui/privacy.dart';

/// Recorded video for one camera: pick a day, see what was recorded, and
/// play from any moment.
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
    this.canExport = false,
    this.bookmarks,
    this.userName = '',
    this.isAdmin = false,
    this.privacy = const [],
    this.incidents,
  });

  /// Where clips, bookmarks and exports of this camera are added to
  /// incidents; null leaves out Add to incident. Only for operators, and
  /// only for the home server's cameras.
  final IncidentSource? incidents;

  /// Areas to cover, for cameras that can't hide them themselves.
  final List<Zone> privacy;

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
  /// timeline; null shows none.
  final Future<List<Alarm>> Function(DateTime from, DateTime to)? loadAlarms;

  @override
  State<PlaybackPage> createState() => _PlaybackPageState();
}

class _PlaybackPageState extends State<PlaybackPage> {
  late final Player _player = Player();
  late final VideoController _video = VideoController(_player);
  PlaybackProxy? _proxy;
  final _subs = <StreamSubscription<Object?>>[];

  // The local day, also when the moment to start at came as a UTC time
  // (such as the start of a recorded span).
  late DateTime _day = (widget.startAt ?? DateTime.now()).toLocal();
  late DateTime? _seek = widget.startAt;
  List<RecordingSpan> _spans = const [];
  List<Alarm> _alarms = const [];
  List<Bookmark> _bookmarks = const [];
  TimelineZoom _zoom = TimelineZoom.day;

  /// The clip to export, set from the playhead.
  DateTime? _markIn, _markOut;
  bool _loading = true;
  String? _error;

  /// The moment the current clip starts; the player's position adds to it.
  DateTime? _clipStart;
  Duration _clipLength = Duration.zero;
  Duration _position = Duration.zero;
  bool _playing = false;

  DateTime? get _now => _clipStart?.add(_position);

  /// Counts day loads, so an older day's answer that comes late is
  /// dropped instead of drawn over the day now picked.
  int _dayRun = 0;

  @override
  void initState() {
    super.initState();
    _subs.add(
      _player.stream.position.listen((p) {
        if (!mounted) return;
        setState(() => _position = p);
        final now = _now;
        if (now != null) widget.onPosition?.call(now);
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
    PlaybackProxy.start(widget.client, widget.media.playbackPort).then((p) {
      if (!mounted) {
        p.close();
        return;
      }
      _proxy = p;
      _loadDay();
    });
  }

  @override
  void dispose() {
    for (final s in _subs) {
      s.cancel();
    }
    _player.dispose();
    _proxy?.close();
    super.dispose();
  }

  Future<void> _loadDay() async {
    final run = ++_dayRun;
    setState(() {
      _loading = true;
      _error = null;
    });
    final (from, to) = dayBounds(_day);
    try {
      final spans = await widget.client.recordings(
        widget.media.playbackPort,
        widget.stream.path,
        from,
        to,
      );
      var alarms = const <Alarm>[];
      try {
        alarms = await widget.loadAlarms?.call(from, to) ?? const [];
      } catch (_) {
        // Markers are a help; recordings still play without them.
      }
      var marks = const <Bookmark>[];
      try {
        marks =
            await widget.bookmarks?.bookmarks(
              cameraId: widget.stream.cameraId,
              after: from,
              before: to,
              limit: 1000,
            ) ??
            const [];
      } catch (_) {}
      if (!mounted || run != _dayRun) return;
      setState(() {
        _spans = spans;
        _alarms = alarms;
        _bookmarks = marks;
        _loading = false;
      });
      final seek = _seek;
      _seek = null;
      if (seek != null && spans.isNotEmpty) {
        // A little before the moment asked for, to see what led up to it.
        _play(
          widget.embedded ? seek : seek.subtract(const Duration(seconds: 10)),
        );
      } else if (spans.isNotEmpty) {
        // Start at the most recent recording of the day, a minute before its end.
        final last = spans.last;
        final t = last.end.subtract(const Duration(minutes: 1));
        _play(t.isBefore(last.start) ? last.start : t);
      } else {
        await _player.stop();
        if (mounted && run == _dayRun) setState(() => _clipStart = null);
      }
    } catch (e) {
      if (mounted && run == _dayRun) {
        setState(() {
          _loading = false;
          _error = errorText(e);
        });
      }
    }
  }

  Future<void> _play(DateTime t) async {
    final proxy = _proxy;
    final from = playableFrom(_spans, t);
    if (proxy == null || from == null) {
      if (_spans.isNotEmpty && from == null) {
        _snack('Nothing was recorded after that time on this day.');
      }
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
    await _player.open(Media(proxy.local(url).toString()));
  }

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
        return a != null ? 'Starts ${clock(a)}' : 'Ends ${clock(b!)}';
      }
      return '${clock(a)} to ${clock(b)} (${formatLength(b.difference(a))})';
    }

    return Wrap(
      spacing: 8,
      runSpacing: 8,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: [
        OutlinedButton.icon(
          onPressed: now == null
              ? null
              : () => setState(() {
                  _markIn = now;
                  if (_markOut != null && !_markOut!.isAfter(now)) {
                    _markOut = null;
                  }
                }),
          icon: const Icon(Icons.first_page),
          label: const Text('Set start'),
        ),
        OutlinedButton.icon(
          onPressed: now == null
              ? null
              : () => setState(() {
                  _markOut = now;
                  if (_markIn != null && !_markIn!.isBefore(now)) {
                    _markIn = null;
                  }
                }),
          icon: const Icon(Icons.last_page),
          label: const Text('Set end'),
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

  Future<void> _exportToIncident(String sha256) => addToIncident(
    context,
    source: widget.incidents!,
    item: NewIncidentItem.export(sha256),
    what: 'the exported clip',
    title: 'Clip of ${widget.title}',
  );

  Future<void> _export(DateTime from, DateTime to) async {
    if (to.difference(from) > const Duration(hours: 2)) {
      _snack('A clip can be at most 2 hours long. Move the start or end.');
      return;
    }
    String two(int n) => '$n'.padLeft(2, '0');
    final l = from.toLocal();
    final name =
        '${widget.title.replaceAll(RegExp(r'[^A-Za-z0-9_-]+'), '-')}_'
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
    if (!mounted) {
      if (android) await _deleteQuietly(file);
      return;
    }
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
    String? hash;
    Object? error;
    var received = 0;
    final out = file.openWrite();
    try {
      hash = await widget.client.exportClip(
        widget.stream.cameraId,
        from,
        to,
        out,
        onBytes: (n) => progress.value = (received = n, progress.value.$2),
        onTime: (t) => progress.value = (progress.value.$1, t),
        cancel: stop.future,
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
    if (!mounted) {
      if (android) await _deleteQuietly(file);
      return;
    }
    if (error is ExportCancelled) {
      _snack('Export cancelled. The part already saved was deleted.');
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
      if (!mounted) return;
      if (path == null && error == null) {
        _snack('The clip was not saved.');
        return;
      }
    }
    await showDialog<void>(
      context: context,
      builder: (context) => AlertDialog(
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
              : notSaved
              ? saveFailure(error)
              : exportFailure(error, saved: received),
        ),
        actions: [
          if (error == null && hash != null && widget.incidents != null)
            TextButton.icon(
              onPressed: () {
                Navigator.pop(context);
                _exportToIncident(hash!);
              },
              icon: const Icon(Icons.create_new_folder_outlined),
              label: const Text('Add to incident'),
            ),
          FilledButton(
            onPressed: () => Navigator.pop(context),
            child: const Text('Done'),
          ),
        ],
      ),
    );
  }

  static Future<void> _deleteQuietly(File file) async {
    try {
      await file.delete();
    } catch (_) {}
  }

  Future<void> _reloadBookmarks() async {
    final src = widget.bookmarks;
    if (src == null) return;
    final (from, to) = dayBounds(_day);
    try {
      final marks = await src.bookmarks(
        cameraId: widget.stream.cameraId,
        after: from,
        before: to,
        limit: 1000,
      );
      if (mounted) setState(() => _bookmarks = marks);
    } catch (_) {}
  }

  /// Bookmarks the marked clip if both ends are set, else the playhead.
  Future<void> _addBookmark(DateTime now) async {
    final src = widget.bookmarks!;
    final a = _markIn, b = _markOut;
    final (start, end) = a != null && b != null ? (a, b) : (now, null);
    final note = await showDialog<String>(
      context: context,
      builder: (_) => BookmarkNoteDialog(when: bookmarkWhen(start, end)),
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
            onOpen: (b) => Navigator.pop(context, b),
            onAddToIncident: widget.incidents == null
                ? null
                : (b) {
                    Navigator.pop(context);
                    _bookmarkToIncident(b);
                  },
            canRemove: _canRemove,
            onRemove: (b) async {
              if (!await confirmRemoveBookmark(context, b)) return;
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
    if (picked != null) {
      _play(picked.start.subtract(const Duration(seconds: 5)));
    }
  }

  void _snack(String text) =>
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));

  Future<void> _pickDay() async {
    final today = DateTime.now();
    final keep = widget.media.retentionDays > 0
        ? widget.media.retentionDays
        : 365;
    final first = today.subtract(Duration(days: keep));
    final picked = await showDatePicker(
      context: context,
      initialDate: _day,
      // An alarm older than the recordings kept still opens on its day.
      firstDate: _day.isBefore(first) ? _day : first,
      lastDate: today,
    );
    if (picked != null && mounted) {
      setState(() => _day = picked);
      _loadDay();
    }
  }

  void _shiftDay(int days) {
    final next = DateTime(_day.year, _day.month, _day.day + days);
    if (next.isAfter(DateTime.now())) return;
    setState(() => _day = next);
    _loadDay();
  }

  @override
  Widget build(BuildContext context) {
    final now = _now;
    final loc = MaterialLocalizations.of(context);
    return Scaffold(
      backgroundColor: Colors.black,
      appBar: widget.embedded
          ? null
          : AppBar(title: Text('${widget.title}: recordings')),
      body: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Expanded(
            child: Stack(
              fit: StackFit.expand,
              children: [
                ZoomableVideo(
                  child: widget.privacy.isEmpty
                      ? Video(controller: _video, controls: NoVideoControls)
                      : Stack(
                          fit: StackFit.expand,
                          children: [
                            Video(
                              controller: _video,
                              controls: NoVideoControls,
                            ),
                            PrivacyOverlay(
                              zones: widget.privacy,
                              videoWidth: widget.stream.width,
                              videoHeight: widget.stream.height,
                            ),
                          ],
                        ),
                ),
                if (_loading)
                  const Center(child: CircularProgressIndicator())
                else if (_error != null)
                  _Message(_error!, onRetry: _loadDay)
                else if (_spans.isEmpty)
                  const _Message('Nothing was recorded on this day.'),
              ],
            ),
          ),
          Material(
            color: Theme.of(context).colorScheme.surface,
            child: Padding(
              padding: const EdgeInsets.fromLTRB(12, 8, 12, 12),
              child: Column(
                children: [
                  Row(
                    children: [
                      IconButton(
                        tooltip: 'Previous day',
                        icon: const Icon(Icons.chevron_left),
                        onPressed: () => _shiftDay(-1),
                      ),
                      TextButton(
                        onPressed: _pickDay,
                        child: Text(loc.formatMediumDate(_day)),
                      ),
                      IconButton(
                        tooltip: 'Next day',
                        icon: const Icon(Icons.chevron_right),
                        onPressed: () => _shiftDay(1),
                      ),
                      const Spacer(),
                      IconButton(
                        tooltip: 'Back 30 seconds',
                        icon: const Icon(Icons.replay_30),
                        onPressed: now == null
                            ? null
                            : () => _play(
                                now.subtract(const Duration(seconds: 30)),
                              ),
                      ),
                      IconButton.filled(
                        tooltip: _playing ? 'Pause' : 'Play',
                        icon: Icon(_playing ? Icons.pause : Icons.play_arrow),
                        onPressed: _clipStart == null
                            ? null
                            : _player.playOrPause,
                      ),
                      IconButton(
                        tooltip: 'Forward 30 seconds',
                        icon: const Icon(Icons.forward_30),
                        onPressed: now == null
                            ? null
                            : () => _play(now.add(const Duration(seconds: 30))),
                      ),
                      const Spacer(),
                      SizedBox(
                        width: 90,
                        child: Text(
                          now == null ? '--:--:--' : clock(now),
                          textAlign: TextAlign.end,
                          style: const TextStyle(
                            fontFeatures: [FontFeature.tabularFigures()],
                          ),
                        ),
                      ),
                    ],
                  ),
                  DayTimeline(
                    day: _day,
                    spans: _spans,
                    alarms: _alarms,
                    bookmarks: _bookmarks,
                    playhead: now,
                    zoom: _zoom,
                    selection: (_markIn, _markOut),
                    onPick: _play,
                  ),
                  const SizedBox(height: 8),
                  SizedBox(
                    width: double.infinity,
                    child: Wrap(
                      alignment: WrapAlignment.spaceBetween,
                      crossAxisAlignment: WrapCrossAlignment.center,
                      runSpacing: 8,
                      children: [
                        Row(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            _Key(
                              color: Theme.of(context).colorScheme.primary,
                              label: 'Recorded',
                            ),
                            const SizedBox(width: 16),
                            _Key(
                              color: StateColors.read(context).alarm,
                              label: 'Alarm',
                            ),
                            const SizedBox(width: 16),
                            _Key(
                              color: StateColors.read(context).motion,
                              label: 'Motion, detections',
                            ),
                            if (widget.bookmarks != null) ...[
                              const SizedBox(width: 16),
                              _Key(
                                color: Theme.of(context).colorScheme.tertiary,
                                label: 'Bookmark',
                                icon: Icons.bookmark,
                              ),
                            ],
                          ],
                        ),
                        SegmentedButton<TimelineZoom>(
                          showSelectedIcon: false,
                          segments: [
                            for (final z in TimelineZoom.values)
                              ButtonSegment(value: z, label: Text(z.label)),
                          ],
                          selected: {_zoom},
                          onSelectionChanged: (s) =>
                              setState(() => _zoom = s.first),
                        ),
                      ],
                    ),
                  ),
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
                            icon: const Icon(Icons.bookmark_add_outlined),
                            label: Text(
                              _markIn != null && _markOut != null
                                  ? 'Bookmark the clip'
                                  : 'Add bookmark',
                            ),
                          ),
                        TextButton.icon(
                          onPressed: _showBookmarks,
                          icon: const Icon(Icons.bookmarks_outlined),
                          label: Text('Bookmarks (${_bookmarks.length})'),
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
        ],
      ),
    );
  }
}

class _Key extends StatelessWidget {
  const _Key({required this.color, required this.label, this.icon});

  final Color color;
  final String label;

  /// Drawn instead of a square, for markers that have a shape.
  final IconData? icon;

  @override
  Widget build(BuildContext context) => Row(
    mainAxisSize: MainAxisSize.min,
    children: [
      if (icon != null)
        Icon(icon, size: 14, color: color)
      else
        Container(
          width: 12,
          height: 12,
          decoration: BoxDecoration(
            color: color,
            borderRadius: BorderRadius.circular(2),
          ),
        ),
      const SizedBox(width: 4),
      Text(label, style: Theme.of(context).textTheme.labelSmall),
    ],
  );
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

/// A 24-hour bar showing recorded spans and the playhead. Tap or drag to
/// pick a time.
class DayTimeline extends StatelessWidget {
  const DayTimeline({
    super.key,
    required this.day,
    required this.spans,
    required this.onPick,
    this.alarms = const [],
    this.bookmarks = const [],
    this.playhead,
    this.zoom = TimelineZoom.day,
    this.selection = (null, null),
  });

  /// The start and end of a clip being chosen; either may be null.
  final (DateTime?, DateTime?) selection;

  final DateTime day;
  final List<RecordingSpan> spans;
  final List<Alarm> alarms;
  final List<Bookmark> bookmarks;
  final DateTime? playhead;
  final TimelineZoom zoom;
  final ValueChanged<DateTime> onPick;

  @override
  Widget build(BuildContext context) {
    final (start, end) = timelineWindow(day, zoom.span, playhead);
    final colors = StateColors.read(context);
    final scheme = Theme.of(context).colorScheme;
    return LayoutBuilder(
      builder: (context, box) {
        void pick(double dx) {
          final f = (dx / box.maxWidth).clamp(0.0, 1.0);
          onPick(
            start.add(
              Duration(
                milliseconds: (end.difference(start).inMilliseconds * f)
                    .round(),
              ),
            ),
          );
        }

        return GestureDetector(
          behavior: HitTestBehavior.opaque,
          onTapUp: (d) => pick(d.localPosition.dx),
          child: Semantics(
            label:
                'Recordings timeline. ${spans.length} recorded periods, '
                '${alarms.length} alarms, ${bookmarks.length} bookmarks.',
            child: CustomPaint(
              size: Size(box.maxWidth, 54),
              painter: _TimelinePainter(
                start: start,
                end: end,
                spans: spans,
                alarms: alarms,
                bookmarks: bookmarks,
                bookmark: scheme.tertiary,
                selection: selection,
                playhead: playhead,
                labelEvery: zoom.labelEvery,
                alarm: colors.alarm,
                motion: colors.motion,
                track: scheme.surfaceContainerHighest,
                recorded: scheme.primary,
                head: scheme.error,
                text: scheme.onSurfaceVariant,
              ),
            ),
          ),
        );
      },
    );
  }
}

class _TimelinePainter extends CustomPainter {
  _TimelinePainter({
    required this.start,
    required this.end,
    required this.spans,
    required this.alarms,
    required this.bookmarks,
    required this.bookmark,
    required this.selection,
    required this.playhead,
    required this.labelEvery,
    required this.alarm,
    required this.motion,
    required this.track,
    required this.recorded,
    required this.head,
    required this.text,
  });

  final DateTime start, end;
  final List<RecordingSpan> spans;
  final List<Alarm> alarms;
  final List<Bookmark> bookmarks;
  final Color bookmark;
  final (DateTime?, DateTime?) selection;
  final DateTime? playhead;
  final Duration labelEvery;
  final Color track, recorded, head, text, alarm, motion;

  @override
  void paint(Canvas canvas, Size size) {
    // Bookmark flags sit above the bar.
    const barTop = 12.0, barHeight = 16.0;
    const laneTop = barTop + barHeight + 2, laneHeight = 6.0;
    final bar = RRect.fromRectAndRadius(
      Rect.fromLTWH(0, barTop, size.width, barHeight),
      const Radius.circular(4),
    );
    canvas.drawRRect(bar, Paint()..color = track);
    final fill = Paint()..color = recorded;
    canvas.save();
    canvas.clipRRect(bar);
    for (final s in spans) {
      final a = dayFraction(start, end, s.start) * size.width;
      final b = dayFraction(start, end, s.end) * size.width;
      canvas.drawRect(
        Rect.fromLTRB(a, barTop, b < a + 1 ? a + 1 : b, barTop + barHeight),
        fill,
      );
    }
    canvas.restore();
    // Alarms in a lane under the bar: motion first, so alarms that need
    // attention are drawn on top.
    for (final activity in const [true, false]) {
      final paint = Paint()..color = activity ? motion : alarm;
      for (final a in alarms) {
        if (isActivityKind(a.kind) != activity) continue;
        final from = a.started;
        final to = a.ended ?? DateTime.now();
        if (!to.isAfter(start) || !from.isBefore(end)) continue;
        final x0 = dayFraction(start, end, from) * size.width;
        final x1 = dayFraction(start, end, to) * size.width;
        canvas.drawRect(
          Rect.fromLTRB(
            x0,
            laneTop,
            x1 < x0 + 3 ? x0 + 3 : x1,
            laneTop + laneHeight,
          ),
          paint,
        );
      }
    }
    // Bookmarks: a flag pointing down at the start, and a line along a
    // range, so they differ from alarms by shape as well as colour.
    final flag = Paint()..color = bookmark;
    for (final b in bookmarks) {
      if (b.start.isBefore(start) || !b.start.isBefore(end)) continue;
      final x = dayFraction(start, end, b.start) * size.width;
      final e = b.end;
      if (e != null) {
        final x1 =
            dayFraction(start, end, e.isBefore(end) ? e : end) * size.width;
        canvas.drawRect(Rect.fromLTRB(x, 7, x1 < x + 2 ? x + 2 : x1, 10), flag);
      }
      canvas.drawPath(
        Path()
          ..moveTo(x - 5, 0)
          ..lineTo(x + 5, 0)
          ..lineTo(x, 10)
          ..close(),
        flag,
      );
    }
    // Time labels.
    for (final t in timelineLabels(start, end, labelEvery)) {
      final x = dayFraction(start, end, t) * size.width;
      String two(int n) => '$n'.padLeft(2, '0');
      final label = labelEvery >= const Duration(hours: 1)
          ? two(t.hour == 0 && t.isAtSameMomentAs(end) ? 24 : t.hour)
          : '${two(t.hour)}:${two(t.minute)}';
      final tp = TextPainter(
        text: TextSpan(
          text: label,
          style: TextStyle(color: text, fontSize: 10),
        ),
        textDirection: TextDirection.ltr,
      )..layout();
      final dx = (x - tp.width / 2).clamp(0.0, size.width - tp.width);
      tp.paint(canvas, Offset(dx, laneTop + laneHeight + 2));
    }
    // The clip being chosen: a shaded band with solid edges.
    final (a, b) = selection;
    final edge = Paint()..color = text;
    double? xa, xb;
    if (a != null) xa = dayFraction(start, end, a) * size.width;
    if (b != null) xb = dayFraction(start, end, b) * size.width;
    if (xa != null && xb != null) {
      canvas.drawRect(
        Rect.fromLTRB(xa, barTop, xb, barTop + barHeight),
        Paint()..color = text.withValues(alpha: 0.35),
      );
    }
    for (final x in [xa, xb]) {
      if (x != null) {
        canvas.drawRect(Rect.fromLTWH(x - 1.5, barTop, 3, barHeight), edge);
      }
    }
    final p = playhead;
    if (p != null && !p.isBefore(start) && p.isBefore(end)) {
      final x = dayFraction(start, end, p) * size.width;
      canvas.drawRect(
        Rect.fromLTWH(x - 1, 0, 2, laneTop + laneHeight),
        Paint()..color = head,
      );
    }
  }

  @override
  bool shouldRepaint(_TimelinePainter old) =>
      old.spans != spans ||
      old.alarms != alarms ||
      old.bookmarks != bookmarks ||
      old.playhead != playhead ||
      old.start != start ||
      old.end != end ||
      old.selection != selection;
}
