import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../state/board.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';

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
              '${a.source.isEmpty ? '' : ' (${a.source})'}',
          detail: cameraName(a.cameraId),
          alarm: a,
        ),
  ]..sort((a, b) => b.at.compareTo(a.at));
  return hits;
}

/// What the search page looks through.
enum SearchMode { events, objects }

/// Finds bookmarks and alarms across every camera, or people and vehicles
/// the server's analytics saw, and plays from them.
class SearchPage extends StatefulWidget {
  const SearchPage({
    super.key,
    required this.board,
    required this.bookmarks,
    required this.actions,
    this.objects,
  });

  final Board board;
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
  SearchMode _mode = SearchMode.events;
  ObjectResults? _found;

  /// The object whose look-alikes are listed, if any.
  SeenObject? _like;
  final _pictures = <int, Future<Uint8List>>{};
  String? _error;
  bool _busy = false;
  int _run = 0;

  @override
  void initState() {
    super.initState();
    _search();
  }

  @override
  void dispose() {
    _query.dispose();
    super.dispose();
  }

  String _name(int id) => widget.board.tile(id)?.name ?? 'Camera $id';

  Future<void> _search() async {
    final run = ++_run;
    setState(() {
      _busy = true;
      _error = null;
    });
    final after = DateTime.now().subtract(_period.span);
    final objects = widget.objects;
    if (_mode == SearchMode.objects && objects != null) {
      try {
        final found = await objects.objects(
          query: _like == null ? _query.text.trim() : '',
          like: _like?.id,
          cameraId: _camera,
          after: after,
          limit: 500,
        );
        if (!mounted || run != _run) return;
        setState(() {
          _found = found;
          _busy = false;
        });
      } catch (e) {
        if (!mounted || run != _run) return;
        setState(() {
          _busy = false;
          _error = e is ApiException ? e.message : '$e';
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
        _error = e is ApiException ? e.message : '$e';
      });
    }
  }

  void _open(SearchHit h) => _play(h.cameraId, h.at);

  void _play(int cameraId, DateTime at) {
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
    open(context, tile.camera, stream, at: at);
  }

  Future<Uint8List> _picture(int id) =>
      _pictures[id] ??= widget.objects!.objectPicture(id);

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
                return Card(
                  clipBehavior: Clip.antiAlias,
                  margin: EdgeInsets.zero,
                  child: InkWell(
                    onTap: () => _play(
                      o.cameraId,
                      o.started.subtract(const Duration(seconds: 5)),
                    ),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        Expanded(
                          child: Stack(
                            fit: StackFit.expand,
                            children: [
                              ColoredBox(
                                color:
                                    theme.colorScheme.surfaceContainerHighest,
                                child: FutureBuilder<Uint8List>(
                                  future: _picture(o.id),
                                  builder: (context, snap) => snap.hasData
                                      ? Image.memory(
                                          snap.data!,
                                          fit: BoxFit.contain,
                                          gaplessPlayback: true,
                                          semanticLabel: o.description,
                                        )
                                      : Icon(
                                          o.kind == 'vehicle'
                                              ? Icons.directions_car
                                              : Icons.person,
                                          color: theme.colorScheme.outline,
                                        ),
                                ),
                              ),
                              if (found.freeText)
                                Positioned(
                                  top: 4,
                                  right: 4,
                                  child: IconButton.filledTonal(
                                    tooltip: 'Find look-alikes',
                                    visualDensity: VisualDensity.compact,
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
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text(
                                o.description,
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
                      ],
                    ),
                  ),
                );
              },
            ),
          ),
      ],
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
              if (widget.objects != null)
                SegmentedButton<SearchMode>(
                  showSelectedIcon: false,
                  segments: const [
                    ButtonSegment(
                      value: SearchMode.events,
                      icon: Icon(Icons.event_note),
                      label: Text('Events'),
                    ),
                    ButtonSegment(
                      value: SearchMode.objects,
                      icon: Icon(Icons.person_search),
                      label: Text('People and vehicles'),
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
                  style: const TextStyle(fontSize: 16),
                  textInputAction: TextInputAction.search,
                  onSubmitted: (_) {
                    _like = null;
                    _search();
                  },
                  decoration: InputDecoration(
                    labelText: 'Search',
                    hintText: _mode == SearchMode.objects
                        ? 'Such as "red car" or "person with a backpack"'
                        : 'A note, such as "van", or person, motion',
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
                    return ListTile(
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
                      trailing: const Icon(Icons.play_arrow),
                      onTap: () => _open(h),
                    );
                  },
                ),
        ),
      ],
    );
  }
}
