import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/fleet.dart' show isHomeId;
import '../api/models.dart';
import '../state/board.dart';
import '../ui/incident_dialogs.dart';
import '../ui/theme.dart';
import '../ui/turned_picture.dart';
import '../ui/widgets.dart';
import 'playback_controls.dart' show PlaybackStart;

/// One thing found: a bookmark or an alarm, with where to play from.
class SearchHit {
  const SearchHit({
    required this.cameraId,
    required this.at,
    required this.title,
    required this.detail,
    this.bookmark,
    this.alarm,
  });

  final int cameraId;
  final DateTime at;
  final String title, detail;
  final Bookmark? bookmark;
  final Alarm? alarm;

  /// The stretch it covers, which playback fits its timeline to: a
  /// bookmark's clip or an alarm's time, up to now while it goes on.
  (DateTime, DateTime) get range {
    final b = bookmark, a = alarm;
    if (b != null) return (b.start, b.end ?? b.start);
    if (a != null) return (a.started, a.ended ?? DateTime.now());
    return (at, at);
  }
}

/// How far back a search looks.
enum SearchPeriod {
  day('24 hours', Duration(days: 1)),
  week('7 days', Duration(days: 7)),
  month('30 days', Duration(days: 30));

  const SearchPeriod(this.label, this.span);
  final String label;
  final Duration span;
}

/// Merges bookmarks and alarms into one list, newest first. Alarms match
/// [query] on their kind, source or camera name; bookmarks were already
/// searched on the server.
List<SearchHit> mergeHits({
  required List<Bookmark> bookmarks,
  required List<Alarm> alarms,
  required String query,
  required String Function(int cameraId) cameraName,
}) {
  final q = query.trim().toLowerCase();
  final hits = <SearchHit>[
    for (final b in bookmarks)
      SearchHit(
        cameraId: b.cameraId,
        at: b.start,
        title: b.note,
        detail: [
          cameraName(b.cameraId),
          if (b.by.isNotEmpty) 'bookmarked by ${b.by}',
        ].join(' · '),
        bookmark: b,
      ),
    for (final a in alarms)
      if (q.isEmpty ||
          [
            alarmKindLabel(a.kind),
            a.source,
            cameraName(a.cameraId),
          ].any((s) => s.toLowerCase().contains(q)))
        SearchHit(
          cameraId: a.cameraId,
          at: a.started,
          title:
              '${alarmKindLabel(a.kind)}'
              '${alarmSourceLabel(a.source).isEmpty ? '' : ' (${alarmSourceLabel(a.source)})'}',
          detail: cameraName(a.cameraId),
          alarm: a,
        ),
  ]..sort((a, b) => b.at.compareTo(a.at));
  return hits;
}

/// What the search page looks through.
enum SearchMode { events, objects, data }

/// Finds bookmarks and alarms across every camera, or people and vehicles
/// the server's analytics saw, and plays from them.
class SearchPage extends StatefulWidget {
  const SearchPage({
    super.key,
    required this.board,
    required this.bookmarks,
    required this.actions,
    this.objects,
    this.data,
    this.canTeach = false,
    this.incidents,
    this.openIncident,
    this.initialMode = SearchMode.events,
    this.onlyBookmarks = false,
    this.onMode,
  });

  /// What it looks through first, as the main menu's Search entries ask;
  /// Events when that search isn't offered.
  final SearchMode initialMode;

  /// Whether Events starts with bookmarks only, alarms left out: the main
  /// menu's Bookmarks.
  final bool onlyBookmarks;

  /// Told what it shows each time that changes: the mode, and whether it
  /// is bookmarks alone. The main menu marks that entry "Open now".
  final void Function(SearchMode mode, bool onlyBookmarks)? onMode;

  /// Where results are added to incidents; null leaves out Add to
  /// incident.
  final IncidentSource? incidents;

  /// Shows an incident, after a result was added to it.
  final ValueChanged<int>? openIncident;

  /// External data sent by other systems (plates, tills…); null hides it.
  final ActionSource? data;

  final Board board;

  /// Whether the user may teach and delete classes (admins).
  final bool canTeach;
  final BookmarkSource bookmarks;
  final VmsActions actions;

  /// The footage search over people and vehicles; null hides it.
  final ObjectSource? objects;

  @override
  State<SearchPage> createState() => _SearchPageState();
}

class _SearchPageState extends State<SearchPage> {
  final _query = TextEditingController();
  int? _camera;
  SearchPeriod _period = SearchPeriod.week;
  bool _withBookmarks = true, _withAlarms = true;
  List<SearchHit>? _hits;
  late SearchMode _mode = switch (widget.initialMode) {
    SearchMode.objects when widget.objects != null => SearchMode.objects,
    SearchMode.data when widget.data != null => SearchMode.data,
    _ => SearchMode.events,
  };
  ObjectResults? _found;
  List<DataRecord>? _records;
  List<DataSource> _sources = const [];
  int? _source;

  /// The object whose look-alikes are listed, if any.
  SeenObject? _like;
  final _pictures = <int, Future<Uint8List>>{};

  /// The classes users taught; loaded with the first object search.
  List<TaughtClass> _classes = const [];

  /// Picking examples to teach a class: picture IDs, true for "it is",
  /// false for "it isn't".
  bool _teaching = false;
  final _marks = <int, bool>{};
  final _className = TextEditingController();
  bool _saving = false;
  String? _error;
  bool _busy = false;
  int _run = 0;

  @override
  void initState() {
    super.initState();
    if (widget.onlyBookmarks && _mode == SearchMode.events) {
      _withAlarms = false;
    }
    _search();
  }

  /// Tells [SearchPage.onMode] what shows now.
  void _sayMode() => widget.onMode?.call(
    _mode,
    _mode == SearchMode.events && _withBookmarks && !_withAlarms,
  );

  @override
  void dispose() {
    _query.dispose();
    _className.dispose();
    super.dispose();
  }

  String _name(int id) => widget.board.tile(id)?.name ?? 'Camera $id';

  Future<void> _search() async {
    final run = ++_run;
    _sayMode();
    setState(() {
      _busy = true;
      _error = null;
    });
    final after = DateTime.now().subtract(_period.span);
    final data = widget.data;
    if (_mode == SearchMode.data && data != null) {
      try {
        final (records, sources) = await (
          data.data(
            query: _query.text.trim(),
            sourceId: _source,
            cameraId: _camera,
            after: after,
            limit: 500,
          ),
          data.dataSources().catchError((_) => _sources),
        ).wait;
        if (!mounted || run != _run) return;
        setState(() {
          _records = records;
          _sources = sources;
          _busy = false;
        });
      } catch (e) {
        if (!mounted || run != _run) return;
        setState(() {
          _busy = false;
          _error = errorText(e);
        });
      }
      return;
    }
    final objects = widget.objects;
    if (_mode == SearchMode.objects && objects != null) {
      try {
        final (found, classes) = await (
          objects.objects(
            query: _like == null ? _query.text.trim() : '',
            like: _like?.id,
            cameraId: _camera,
            after: after,
            limit: 500,
          ),
          objects.classes().catchError((_) => const <TaughtClass>[]),
        ).wait;
        if (!mounted || run != _run) return;
        setState(() {
          _found = found;
          _classes = classes;
          _busy = false;
        });
      } catch (e) {
        if (!mounted || run != _run) return;
        setState(() {
          _busy = false;
          _error = errorText(e);
        });
      }
      return;
    }
    try {
      final results = await Future.wait([
        _withBookmarks
            ? widget.bookmarks.bookmarks(
                cameraId: _camera,
                after: after,
                query: _query.text.trim(),
                limit: 500,
              )
            : Future.value(const <Bookmark>[]),
        _withAlarms
            ? widget.board.source.alarms(
                cameraId: _camera,
                after: after,
                limit: 1000,
              )
            : Future.value(const <Alarm>[]),
      ]);
      if (!mounted || run != _run) return;
      setState(() {
        _hits = mergeHits(
          bookmarks: results[0] as List<Bookmark>,
          alarms: [
            for (final a in results[1] as List<Alarm>)
              if (!a.started.isBefore(after)) a,
          ],
          query: _query.text,
          cameraName: _name,
        );
        _busy = false;
      });
    } catch (e) {
      if (!mounted || run != _run) return;
      setState(() {
        _busy = false;
        _error = errorText(e);
      });
    }
  }

  void _open(SearchHit h, BuildContext asker) => _play(h.cameraId, h.at, asker);

  /// What a result adds to an incident, or null when it can't go in one:
  /// incidents hold the home server's alarms and bookmarks only.
  NewIncidentItem? _incidentItem(SearchHit h) {
    if (widget.incidents == null || !isHomeId(h.cameraId)) return null;
    final b = h.bookmark, a = h.alarm;
    if (b != null && b.id > 0 && isHomeId(b.id)) {
      return NewIncidentItem.bookmark(b.id);
    }
    if (a != null && a.id > 0 && isHomeId(a.id)) {
      return NewIncidentItem.alarm(a.id);
    }
    return null;
  }

  void _addToIncident(SearchHit h, NewIncidentItem item) {
    final a = h.alarm;
    addToIncident(
      context,
      source: widget.incidents!,
      item: item,
      title: a == null ? h.title : '${h.title} on ${_name(h.cameraId)}',
      priority: a?.priority ?? 2,
      onOpen: widget.openIncident,
    );
  }

  /// Adds the video of a person or vehicle the analytics saw, from a
  /// little before it came to a little after it went, as a clip.
  void _addObjectToIncident(SeenObject o) {
    final now = DateTime.now();
    final start = o.started.subtract(const Duration(seconds: 5));
    var end = o.ended.add(const Duration(seconds: 5));
    if (end.isAfter(now)) end = now;
    if (end.difference(start) < const Duration(seconds: 1)) {
      end = start.add(const Duration(seconds: 1));
    }
    if (end.difference(start) > const Duration(hours: 24)) {
      end = start.add(const Duration(hours: 24));
    }
    addToIncident(
      context,
      source: widget.incidents!,
      item: NewIncidentItem.clip(o.cameraId, start, end),
      title: '${o.description} on ${_name(o.cameraId)}',
      onOpen: widget.openIncident,
    );
  }

  /// Plays a result's recording. [asker] is the result's own context,
  /// under the [PlaybackStart] that fits the timeline to it.
  void _play(int cameraId, DateTime at, [BuildContext? asker]) {
    final tile = widget.board.tile(cameraId);
    final stream = widget.board.media.fullStream(cameraId);
    final open = widget.actions.recordings;
    if (tile == null || stream == null || open == null) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text('That camera has no recordings to play here.'),
        ),
      );
      return;
    }
    open(asker ?? context, tile.camera, stream, at: at);
  }

  /// Open in tile: the result's camera in the selected Live tile, at the
  /// result's moment.
  void _openInTile(int cameraId, DateTime at) {
    final tile = widget.board.tile(cameraId);
    final open = widget.actions.openInTile;
    if (tile == null || open == null) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text('That camera has no recordings to play here.'),
        ),
      );
      return;
    }
    open(tile.camera, at);
  }

  /// "Open in tile", where there are tiles to open in.
  Widget? _openInTileButton(int cameraId, DateTime at) =>
      widget.actions.openInTile == null
      ? null
      : IconButton(
          tooltip: 'Open in tile',
          visualDensity: compactDensity(context),
          icon: const Icon(Icons.grid_view),
          onPressed: () => _openInTile(cameraId, at),
        );

  Future<Uint8List> _picture(int id) =>
      _pictures[id] ??= widget.objects!.objectPicture(id);

  /// Taps while teaching go: not picked, then "it is", then "it isn't".
  void _mark(SeenObject o) => setState(() {
    switch (_marks[o.id]) {
      case null:
        _marks[o.id] = true;
      case true:
        _marks[o.id] = false;
      case false:
        _marks.remove(o.id);
    }
  });

  void _stopTeaching() => setState(() {
    _teaching = false;
    _marks.clear();
    _className.clear();
  });

  Future<void> _teach() async {
    final found = _found?.objects ?? const <SeenObject>[];
    final yes = [
      for (final e in _marks.entries)
        if (e.value) e.key,
    ];
    final no = [
      for (final e in _marks.entries)
        if (!e.value) e.key,
    ];
    final kinds = {
      for (final o in found)
        if (_marks[o.id] == true) o.kind,
    };
    setState(() => _saving = true);
    try {
      final c = await widget.objects!.teachClass(
        name: _className.text.trim(),
        kind: kinds.length == 1 ? kinds.first : '',
        positives: yes,
        negatives: no,
      );
      if (!mounted) return;
      setState(() => _saving = false);
      _stopTeaching();
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text(
            'Taught "${c.name}". It gets ${(c.accuracy * 100).round()}% of '
            'your examples right. Search for it by name in a moment, once '
            'the server has checked the other pictures.',
          ),
        ),
      );
      _search();
    } catch (e) {
      if (!mounted) return;
      setState(() => _saving = false);
      ScaffoldMessenger.of(context)
          .showSnackBar(SnackBar(content: Text(errorText(e))));
    }
  }

  Future<void> _forget(TaughtClass c) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Forget "${c.name}"?'),
        content: const Text(
          'Searches for it will stop working. The pictures stay.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Forget it'),
          ),
        ],
      ),
    );
    if (ok != true || !mounted) return;
    try {
      await widget.objects!.deleteClass(c.id);
      _search();
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context)
          .showSnackBar(SnackBar(content: Text(errorText(e))));
    }
  }

  /// Picking examples: what to do, the name, and save.
  Widget _teachBar(BuildContext context) {
    final theme = Theme.of(context);
    final yes = _marks.values.where((v) => v).length;
    final no = _marks.length - yes;
    final ready = yes >= 3 && _className.text.trim().isNotEmpty && !_saving;
    return Card(
      margin: const EdgeInsets.only(top: 8),
      color: theme.colorScheme.secondaryContainer,
      child: Padding(
        padding: const EdgeInsets.all(12),
        child: Wrap(
          spacing: 12,
          runSpacing: 8,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 460),
              child: Text(
                'Tap pictures of it once, and twice for ones that look '
                'similar but aren\'t. Pick at least 3 of it. '
                '$yes picked${no > 0 ? ', $no not it' : ''}.',
                style: theme.textTheme.bodyMedium?.copyWith(
                  color: theme.colorScheme.onSecondaryContainer,
                ),
              ),
            ),
            SizedBox(
              width: 220,
              child: TextField(
                controller: _className,
                style: AmaxType.field,
                maxLength: 40,
                decoration: const InputDecoration(
                  labelText: 'Name',
                  hintText: 'Such as "hi-vis vest"',
                  counterText: '',
                ),
                onChanged: (_) => setState(() {}),
                onSubmitted: (_) => ready ? _teach() : null,
              ),
            ),
            FilledButton.icon(
              onPressed: ready ? _teach : null,
              icon: _saving
                  ? const SizedBox.square(
                      dimension: 16,
                      child: CircularProgressIndicator(strokeWidth: 2),
                    )
                  : const Icon(Icons.school),
              label: const Text('Teach it'),
            ),
            TextButton(onPressed: _stopTeaching, child: const Text('Cancel')),
          ],
        ),
      ),
    );
  }

  Widget _objectResults(BuildContext context, ObjectResults found) {
    final theme = Theme.of(context);
    final muted = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    final list = found.objects;
    final summary = [
      list.length == 1 ? '1 result' : '${list.length} results',
      if (found.understood.isNotEmpty) 'for ${found.understood}',
    ].join(' ');
    return CustomScrollView(
      slivers: [
        SliverPadding(
          padding: const EdgeInsets.fromLTRB(16, 8, 16, 8),
          sliver: SliverToBoxAdapter(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(summary, style: theme.textTheme.labelLarge),
                if (found.ignored.isNotEmpty)
                  Text(
                    'Not understood, so left out: ${found.ignored.join(', ')}.'
                    '${found.freeText ? '' : ' An admin can turn on free-text search in Settings > System.'}',
                    style: muted,
                  ),
                if (_teaching)
                  _teachBar(context)
                else if (widget.canTeach && found.freeText)
                  Padding(
                    padding: const EdgeInsets.only(top: 6),
                    child: OutlinedButton.icon(
                      onPressed: list.isEmpty
                          ? null
                          : () => setState(() => _teaching = true),
                      icon: const Icon(Icons.school_outlined),
                      label: const Text('Teach it something new'),
                    ),
                  ),
                if (_classes.isNotEmpty && !_teaching)
                  Padding(
                    padding: const EdgeInsets.only(top: 6),
                    child: Wrap(
                      spacing: 8,
                      runSpacing: 4,
                      crossAxisAlignment: WrapCrossAlignment.center,
                      children: [
                        Text('Taught:', style: muted),
                        for (final c in _classes)
                          InputChip(
                            label: Text('${c.name} (${c.matches})'),
                            tooltip: 'Search for ${c.name}',
                            onPressed: () {
                              _query.text = c.name;
                              _like = null;
                              _search();
                            },
                            onDeleted: widget.canTeach
                                ? () => _forget(c)
                                : null,
                            deleteButtonTooltipMessage: 'Forget it',
                          ),
                      ],
                    ),
                  ),
                if (_like != null)
                  Padding(
                    padding: const EdgeInsets.only(top: 6),
                    child: InputChip(
                      label: Text('Looks like: ${_like!.description}'),
                      onDeleted: () {
                        _like = null;
                        _search();
                      },
                      deleteButtonTooltipMessage: 'Back to the search',
                    ),
                  ),
              ],
            ),
          ),
        ),
        if (list.isEmpty)
          SliverFillRemaining(
            hasScrollBody: false,
            child: EmptyState(
              icon: Icons.search_off,
              title: 'Nothing found',
              message:
                  'No matching people or vehicles in the last '
                  '${_period.label}. Only cameras with "Look for people and '
                  'vehicles" turned on are searched.',
            ),
          )
        else
          SliverPadding(
            padding: const EdgeInsets.fromLTRB(16, 0, 16, 16),
            sliver: SliverGrid.builder(
              gridDelegate: const SliverGridDelegateWithMaxCrossAxisExtent(
                maxCrossAxisExtent: 200,
                mainAxisSpacing: 12,
                crossAxisSpacing: 12,
                childAspectRatio: 0.72,
              ),
              itemCount: list.length,
              itemBuilder: (context, i) {
                final o = list[i];
                final mark = _teaching ? _marks[o.id] : null;
                final names = [
                  for (final c in _classes)
                    if (o.labels.contains(c.id)) c.name,
                ];
                return PlaybackStart(
                  from: o.started,
                  to: o.ended,
                  child: Builder(
                    builder: (context) => Card(
                      clipBehavior: Clip.antiAlias,
                      margin: EdgeInsets.zero,
                      shape: mark == null
                          ? null
                          : RoundedRectangleBorder(
                              borderRadius: BorderRadius.circular(12),
                              side: BorderSide(
                                width: 3,
                                color: mark
                                    ? theme.colorScheme.primary
                                    : theme.colorScheme.error,
                              ),
                            ),
                      child: InkWell(
                        onTap: _teaching
                            ? () => _mark(o)
                            : () => _play(
                                o.cameraId,
                                o.started.subtract(const Duration(seconds: 5)),
                                context,
                              ),
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.stretch,
                          children: [
                            Expanded(
                              child: Stack(
                                fit: StackFit.expand,
                                children: [
                                  ColoredBox(
                                    color: theme
                                        .colorScheme
                                        .surfaceContainerHighest,
                                    child: FutureBuilder<Uint8List>(
                                      future: _picture(o.id),
                                      builder: (context, snap) => snap.hasData
                                          // Turned as the app shows the
                                          // camera's video.
                                          ? TurnedPicture(
                                              turn: widget.board.turnOf(
                                                o.cameraId,
                                              ),
                                              child: Image.memory(
                                                snap.data!,
                                                fit: BoxFit.contain,
                                                gaplessPlayback: true,
                                                semanticLabel: o.description,
                                              ),
                                            )
                                          : Icon(
                                              o.kind == 'vehicle'
                                                  ? Icons.directions_car
                                                  : Icons.person,
                                              color: theme.colorScheme.outline,
                                            ),
                                    ),
                                  ),
                                  if (mark != null)
                                    Positioned(
                                      top: 4,
                                      left: 4,
                                      child: CircleAvatar(
                                        radius: 14,
                                        backgroundColor: mark
                                            ? theme.colorScheme.primary
                                            : theme.colorScheme.error,
                                        child: Icon(
                                          mark ? Icons.check : Icons.close,
                                          size: 18,
                                          semanticLabel: mark
                                              ? 'It is'
                                              : 'It isn\'t',
                                          color: mark
                                              ? theme.colorScheme.onPrimary
                                              : theme.colorScheme.onError,
                                        ),
                                      ),
                                    ),
                                  if (found.freeText && !_teaching)
                                    Positioned(
                                      top: 4,
                                      right: 4,
                                      child: IconButton.filledTonal(
                                        tooltip: 'Find look-alikes',
                                        visualDensity: compactDensity(context),
                                        onPressed: () {
                                          _like = o;
                                          _search();
                                        },
                                        icon: const Icon(Icons.image_search),
                                      ),
                                    ),
                                ],
                              ),
                            ),
                            Padding(
                              padding: const EdgeInsets.fromLTRB(8, 6, 8, 8),
                              child: Row(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Expanded(
                                    child: Column(
                                      crossAxisAlignment:
                                          CrossAxisAlignment.start,
                                      children: [
                                        Text(
                                          [o.description, ...names].join(', '),
                                          maxLines: 2,
                                          overflow: TextOverflow.ellipsis,
                                          style: theme.textTheme.bodyMedium,
                                        ),
                                        Text(
                                          [
                                            formatWhen(context, o.started),
                                            _name(o.cameraId),
                                            if (_like != null && o.match > 0)
                                              '${(o.match * 100).round()}% match',
                                          ].join(' · '),
                                          maxLines: 2,
                                          overflow: TextOverflow.ellipsis,
                                          style: muted,
                                        ),
                                      ],
                                    ),
                                  ),
                                  if (widget.incidents != null &&
                                      !_teaching &&
                                      isHomeId(o.cameraId))
                                    IconButton(
                                      tooltip: 'Add to incident',
                                      visualDensity: compactDensity(context),
                                      icon: const Icon(
                                        Icons.create_new_folder_outlined,
                                      ),
                                      onPressed: () => _addObjectToIncident(o),
                                    ),
                                  if (!_teaching)
                                    ?_openInTileButton(o.cameraId, o.started),
                                ],
                              ),
                            ),
                          ],
                        ),
                      ),
                    ),
                  ),
                );
              },
            ),
          ),
      ],
    );
  }

  Widget _dataResults(BuildContext context, List<DataRecord> list) {
    final theme = Theme.of(context);
    if (list.isEmpty) {
      return EmptyState(
        icon: Icons.search_off,
        title: 'Nothing found',
        message:
            'No data in the last ${_period.label}. Other systems, such as '
            'number plate cameras or tills, send data with an HTTP '
            'integration’s token (Settings > Integrations).',
      );
    }
    return ListView.separated(
      itemCount: list.length + 1,
      separatorBuilder: (_, _) => const Divider(height: 1),
      itemBuilder: (context, i) {
        if (i == 0) {
          return Padding(
            padding: const EdgeInsets.fromLTRB(16, 8, 16, 8),
            child: Text(
              list.length == 1 ? '1 result' : '${list.length} results',
              style: theme.textTheme.labelLarge,
            ),
          );
        }
        final r = list[i - 1];
        final fields = [
          for (final e in r.fields.entries)
            if (!r.text.contains(e.value)) '${e.key}: ${e.value}',
        ];
        final tileButton = r.cameras.isEmpty
            ? null
            : _openInTileButton(r.cameras.first, r.at);
        return PlaybackStart(
          from: r.at,
          to: r.at,
          child: Builder(
            builder: (context) => ListTile(
              leading: Icon(
                Icons.dataset_outlined,
                color: theme.colorScheme.primary,
              ),
              title: Text(r.text),
              subtitle: Text(
                [
                  formatWhen(context, r.at),
                  if (r.source.isNotEmpty) r.source,
                  for (final c in r.cameras) _name(c),
                  ...fields,
                ].join(' · '),
              ),
              trailing: r.cameras.isEmpty
                  ? null
                  : tileButton == null
                  ? const Icon(Icons.play_arrow)
                  : Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [tileButton, const Icon(Icons.play_arrow)],
                    ),
              onTap: r.cameras.isEmpty
                  ? null
                  : () => _play(
                      r.cameras.first,
                      r.at.subtract(const Duration(seconds: 5)),
                      context,
                    ),
            ),
          ),
        );
      },
    );
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final colors = StateColors.read(context);
    final tiles = [...widget.board.tiles]
      ..sort((a, b) => a.name.toLowerCase().compareTo(b.name.toLowerCase()));
    final hits = _hits;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 16, 16, 8),
          child: Wrap(
            spacing: 12,
            runSpacing: 12,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              if (widget.objects != null || widget.data != null)
                SegmentedButton<SearchMode>(
                  showSelectedIcon: false,
                  segments: [
                    const ButtonSegment(
                      value: SearchMode.events,
                      icon: Icon(Icons.event_note),
                      label: Text('Events'),
                    ),
                    if (widget.objects != null)
                      const ButtonSegment(
                        value: SearchMode.objects,
                        icon: Icon(Icons.person_search),
                        label: Text('People and vehicles'),
                      ),
                    if (widget.data != null)
                      const ButtonSegment(
                        value: SearchMode.data,
                        icon: Icon(Icons.dataset_outlined),
                        label: Text('Data'),
                      ),
                  ],
                  selected: {_mode},
                  onSelectionChanged: (s) {
                    _mode = s.first;
                    _search();
                  },
                ),
              ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: 420),
                child: TextField(
                  controller: _query,
                  style: AmaxType.field,
                  textInputAction: TextInputAction.search,
                  onSubmitted: (_) {
                    _like = null;
                    _search();
                  },
                  decoration: InputDecoration(
                    labelText: 'Search',
                    hintText: switch (_mode) {
                      SearchMode.objects =>
                        'Such as "red car" or "person with a backpack"',
                      SearchMode.data => 'A plate, receipt number or any text',
                      _ => 'A note, such as "van", or person, motion',
                    },
                    prefixIcon: const Icon(Icons.search),
                    suffixIcon: IconButton(
                      tooltip: 'Search now',
                      onPressed: () {
                        _like = null;
                        _search();
                      },
                      icon: const Icon(Icons.arrow_forward),
                    ),
                  ),
                ),
              ),
              ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: 260),
                child: DropdownButtonFormField<int?>(
                  initialValue: _camera,
                  isExpanded: true,
                  decoration: const InputDecoration(labelText: 'Camera'),
                  items: [
                    const DropdownMenuItem(
                      value: null,
                      child: Text('All cameras'),
                    ),
                    for (final t in tiles)
                      DropdownMenuItem(
                        value: t.camera.id,
                        child: Text(t.name, overflow: TextOverflow.ellipsis),
                      ),
                  ],
                  onChanged: (v) {
                    _camera = v;
                    _search();
                  },
                ),
              ),
              SegmentedButton<SearchPeriod>(
                showSelectedIcon: false,
                segments: [
                  for (final p in SearchPeriod.values)
                    ButtonSegment(value: p, label: Text(p.label)),
                ],
                selected: {_period},
                onSelectionChanged: (s) {
                  _period = s.first;
                  _search();
                },
              ),
              if (_mode == SearchMode.data && _sources.isNotEmpty)
                ConstrainedBox(
                  constraints: const BoxConstraints(maxWidth: 220),
                  child: DropdownButtonFormField<int?>(
                    initialValue: _source,
                    isExpanded: true,
                    decoration: const InputDecoration(labelText: 'From'),
                    items: [
                      const DropdownMenuItem(
                        value: null,
                        child: Text('Every system'),
                      ),
                      for (final src in _sources)
                        DropdownMenuItem(
                          value: src.id,
                          child: Text(
                            src.name,
                            overflow: TextOverflow.ellipsis,
                          ),
                        ),
                    ],
                    onChanged: (v) {
                      _source = v;
                      _search();
                    },
                  ),
                ),
              if (_mode == SearchMode.events) ...[
                FilterChip(
                  label: const Text('Bookmarks'),
                  selected: _withBookmarks,
                  onSelected: (v) {
                    _withBookmarks = v;
                    _search();
                  },
                ),
                FilterChip(
                  label: const Text('Alarms'),
                  selected: _withAlarms,
                  onSelected: (v) {
                    _withAlarms = v;
                    _search();
                  },
                ),
              ],
            ],
          ),
        ),
        if (_busy)
          const LinearProgressIndicator()
        else
          const Divider(height: 4),
        Expanded(
          child: _error != null
              ? EmptyState(
                  icon: Icons.cloud_off,
                  title: 'Search failed',
                  message: _error,
                  action: OutlinedButton(
                    onPressed: _search,
                    child: const Text('Try again'),
                  ),
                )
              : _mode == SearchMode.data
              ? (_records == null
                    ? const SizedBox.shrink()
                    : _dataResults(context, _records!))
              : _mode == SearchMode.objects
              ? (_found == null
                    ? const SizedBox.shrink()
                    : _objectResults(context, _found!))
              : hits == null
              ? const SizedBox.shrink()
              : hits.isEmpty
              ? EmptyState(
                  icon: Icons.search_off,
                  title: 'Nothing found',
                  message:
                      'Nothing matches in the last ${_period.label}. '
                      'Try fewer words, or a longer period.',
                )
              : ListView.separated(
                  itemCount: hits.length + 1,
                  separatorBuilder: (_, _) => const Divider(height: 1),
                  itemBuilder: (context, i) {
                    if (i == 0) {
                      return Padding(
                        padding: const EdgeInsets.fromLTRB(16, 8, 16, 8),
                        child: Text(
                          hits.length == 1
                              ? '1 result'
                              : '${hits.length} results',
                          style: theme.textTheme.labelLarge,
                        ),
                      );
                    }
                    final h = hits[i - 1];
                    final a = h.alarm;
                    final item = _incidentItem(h);
                    final tileButton = _openInTileButton(h.cameraId, h.at);
                    final (from, to) = h.range;
                    return PlaybackStart(
                      from: from,
                      to: to,
                      child: Builder(
                        builder: (context) => ListTile(
                          leading: Icon(
                            a == null ? Icons.bookmark : alarmKindIcon(a.kind),
                            color: a == null
                                ? theme.colorScheme.tertiary
                                : isActivityKind(a.kind)
                                ? colors.motion
                                : colors.alarm,
                          ),
                          title: Text(h.title),
                          subtitle: Text(
                            '${formatWhen(context, h.at)} · ${h.detail}',
                          ),
                          trailing: item == null && tileButton == null
                              ? const Icon(Icons.play_arrow)
                              : Row(
                                  mainAxisSize: MainAxisSize.min,
                                  children: [
                                    if (item != null)
                                      IconButton(
                                        tooltip: 'Add to incident',
                                        icon: const Icon(
                                          Icons.create_new_folder_outlined,
                                        ),
                                        onPressed: () =>
                                            _addToIncident(h, item),
                                      ),
                                    ?tileButton,
                                    const Icon(Icons.play_arrow),
                                  ],
                                ),
                          onTap: () => _open(h, context),
                        ),
                      ),
                    );
                  },
                ),
        ),
      ],
    );
  }
}
