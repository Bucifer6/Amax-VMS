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

/// Finds bookmarks and alarms across every camera, and plays from them.
class SearchPage extends StatefulWidget {
  const SearchPage({
    super.key,
    required this.board,
    required this.bookmarks,
    required this.actions,
  });

  final Board board;
  final BookmarkSource bookmarks;
  final VmsActions actions;

  @override
  State<SearchPage> createState() => _SearchPageState();
}

class _SearchPageState extends State<SearchPage> {
  final _query = TextEditingController();
  int? _camera;
  SearchPeriod _period = SearchPeriod.week;
  bool _withBookmarks = true, _withAlarms = true;
  List<SearchHit>? _hits;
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

  void _open(SearchHit h) {
    final tile = widget.board.tile(h.cameraId);
    final stream = widget.board.media.fullStream(h.cameraId);
    final open = widget.actions.recordings;
    if (tile == null || stream == null || open == null) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text('That camera has no recordings to play here.'),
        ),
      );
      return;
    }
    open(context, tile.camera, stream, at: h.at);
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
              ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: 420),
                child: TextField(
                  controller: _query,
                  style: const TextStyle(fontSize: 16),
                  textInputAction: TextInputAction.search,
                  onSubmitted: (_) => _search(),
                  decoration: InputDecoration(
                    labelText: 'Search',
                    hintText: 'A note, such as "van", or person, motion',
                    prefixIcon: const Icon(Icons.search),
                    suffixIcon: IconButton(
                      tooltip: 'Search now',
                      onPressed: _search,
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
