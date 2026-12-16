import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../api/models.dart';
import '../state/board.dart';
import '../state/groups.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import 'cameras.dart';
import 'event_feed.dart';
import 'event_prefs.dart';
import 'event_replay.dart' show eventTime;

/// Whether Focus shows each camera as a compact cell rather than a card,
/// kept on this device.
class FocusCompactChoice extends ValueNotifier<bool> {
  FocusCompactChoice() : super(false);

  static const _key = 'focus.compact';
  bool _loaded = false;

  /// Reads the choice once; on a device that can't keep it, Focus shows
  /// cards.
  Future<void> load() async {
    if (_loaded) return;
    _loaded = true;
    try {
      final p = await SharedPreferences.getInstance();
      value = p.getBool(_key) ?? value;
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

/// The app's one choice of cards or compact cells on Focus.
final focusCompact = FocusCompactChoice();

/// The area a camera sits in, as people read it: "Athlone House ›
/// Gatehouse"; empty when it is in none.
String cameraPlace(CameraTile t) {
  final path = treePath(t.camera.site, t.camera.group);
  return path.isEmpty ? '' : CameraGroup(path, const []).label;
}

/// Where a camera sits, ending with its name:
/// "Athlone House › Gatehouse › Gatehouse Entrance".
String cameraPath(CameraTile t) {
  final place = cameraPlace(t);
  return place.isEmpty ? t.name : '$place \u203A ${t.name}';
}

/// The word for a camera's state on Focus: as the tile says, but
/// "Activity ended" while activity that just ended still shows.
String focusStateWord(CameraTile t) {
  final a = t.focusAttention;
  if (a == Attention.alarm && t.alarms > 1) return '${t.alarms} alarms';
  if (a == Attention.motion && t.afterglow) return 'Activity ended';
  return attentionLabel(a);
}

/// How wide [text] is on one line in [style], at the text size in use.
double _widthOf(BuildContext context, String text, TextStyle? style) {
  final p = TextPainter(
    text: TextSpan(text: text, style: style),
    textDirection: TextDirection.ltr,
    textScaler: MediaQuery.textScalerOf(context),
    maxLines: 1,
  )..layout();
  final width = p.width;
  p.dispose();
  return width;
}

/// The newest event on a camera, as "Motion · 18:03:33".
String lastEventWords(Alarm a) =>
    '${eventKindName(a.kind)} \u00B7 ${eventTime(a.started)}';

/// Focus: the whole site at a glance. Every camera is a status card (or,
/// compact, a small cell, so a hundred fit on one screen), grouped by
/// area and coloured by what needs attention, under a row of counts.
/// Only the events the operator chose to see colour it, and activity
/// that has just ended still shows for a few seconds, fading. Beside it,
/// the events with their pictures (see [EventFeed]): alarms waiting
/// pinned at the top, then everything else. Pointing at a cell previews
/// its live video and selecting one (or Space) keeps it there with its
/// alarms; Enter opens the camera. Where there is no room beside, a
/// switch flips between the cameras and the events.
class FocusPage extends StatefulWidget {
  const FocusPage({
    super.key,
    required this.board,
    required this.user,
    required this.actions,
    required this.wide,
  });

  final Board board;
  final User user;
  final VmsActions actions;

  /// True when there is room for the side panel.
  final bool wide;

  @override
  State<FocusPage> createState() => _FocusPageState();
}

class _FocusPageState extends State<FocusPage> {
  int? _hovered;
  int? _selected;

  /// A camera's live preview starts only once the pointer rests on its
  /// card, so sweeping across the grid doesn't open a stream for every
  /// card it crosses.
  static const hoverDelay = Duration(milliseconds: 400);
  Timer? _hovering;

  void _hover(int? id) {
    _hovering?.cancel();
    if (id == null) {
      if (_hovered != null) setState(() => _hovered = null);
      return;
    }
    _hovering = Timer(hoverDelay, () {
      if (mounted) setState(() => _hovered = id);
    });
  }

  @override
  void initState() {
    super.initState();
    focusCompact.load();
  }

  @override
  void dispose() {
    _hovering?.cancel();
    super.dispose();
  }

  /// Shows only cameras in this state; null shows all.
  Attention? _only;

  /// Leaves out cameras the user's choices (Events I see) don't hear
  /// from, while those choices leave some out.
  bool _onlyHeard = true;

  /// Shows the events instead of the cameras where there is no room for
  /// both.
  bool _events = false;
  bool _byArea = true;
  bool _urgentFirst = true;

  void _open(int id) =>
      openCamera(context, widget.board, widget.user, widget.actions, id);

  void _pick(int id) =>
      widget.wide ? setState(() => _selected = id) : _open(id);

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: Listenable.merge([widget.board, focusCompact]),
      builder: (context, _) {
        final board = widget.board;
        final everyone = board.tiles;
        if (everyone.isEmpty) {
          return const EmptyState(
            icon: Icons.radar,
            title: 'No cameras yet',
            message: 'Cameras appear here once an admin adds them.',
          );
        }
        final scoped = !board.prefs.allCameras;
        final all = scoped && _onlyHeard
            ? [
                for (final t in everyone)
                  if (board.hearsFrom(t.camera)) t,
              ]
            : everyone;
        final hidden = everyone.length - all.length;
        var tiles = [
          for (final t in all)
            if (_only == null ||
                t.focusAttention == _only ||
                (_only == Attention.offline &&
                    t.focusAttention == Attention.unknown))
              t,
        ];
        if (_urgentFirst) {
          tiles = [...tiles]
            ..sort((a, b) {
              final r = a.focusAttention.index.compareTo(
                b.focusAttention.index,
              );
              return r != 0 ? r : b.alarms.compareTo(a.alarms);
            });
        }
        // By where each camera sits in the camera tree, under its server's
        // name when there are several; cameras in no group last.
        final sections = <String?, List<CameraTile>>{};
        for (final t in tiles) {
          final area = _byArea ? treePath(t.camera.site, t.camera.group) : null;
          (sections[area] ??= []).add(t);
        }
        if (_byArea) {
          final keys = sections.keys.toList()
            ..sort((a, b) {
              if (a!.isEmpty != b!.isEmpty) return a.isEmpty ? 1 : -1;
              return a.toLowerCase().compareTo(b.toLowerCase());
            });
          final sorted = {for (final k in keys) k: sections[k]!};
          sections
            ..clear()
            ..addAll(sorted);
        }
        final compact = focusCompact.value;
        final focus = _hovered ?? _selected;
        final previewed = focus == null ? null : board.tile(focus);
        Widget grid(List<CameraTile> list, {Size? cell}) => StatusGrid(
          tiles: list,
          selected: _selected,
          onHover: widget.wide ? _hover : null,
          onTap: _pick,
          onOpen: _open,
          cell: cell,
        );
        Widget heading(String? key, List<CameraTile> list) =>
            _AreaHeading(CameraGroup(key!, list).label, list, compact: compact);
        final Widget content;
        if (tiles.isEmpty) {
          content = _only == null
              ? EmptyState(
                  icon: Icons.visibility_off_outlined,
                  title: 'No cameras you hear from',
                  message: 'Events I see leaves out every camera here.',
                  action: TextButton(
                    onPressed: () => setState(() => _onlyHeard = false),
                    child: const Text('Show all'),
                  ),
                )
              : EmptyState(
                  icon: Icons.task_alt,
                  title: 'Nothing here',
                  message: 'No camera is ${attentionLabel(_only!)} now.',
                  action: TextButton(
                    onPressed: () => setState(() => _only = null),
                    child: const Text('Show every camera'),
                  ),
                );
        } else if (compact) {
          // Cells as big as lets every camera fit without scrolling,
          // down to a smallest size; past that the page scrolls.
          // By area, each area is a block, a short heading over its cells,
          // and blocks flow side by side, so many small areas still fit.
          content = LayoutBuilder(
            builder: (context, box) {
              final scale = MediaQuery.textScalerOf(context).scale(1);
              final cell = StatusGrid.fitCompact(
                Size(box.maxWidth, box.maxHeight),
                [for (final l in sections.values) l.length],
                headingExtent: _byArea
                    ? _AreaHeading.compactExtent(context)
                    : 0,
                textScale: scale,
              );
              final usable = box.maxWidth - 2 * StatusGrid.side;
              return ListView(
                padding: const EdgeInsets.only(bottom: StatusGrid.compactEnd),
                children: [
                  if (!_byArea)
                    for (final l in sections.values) grid(l, cell: cell)
                  else
                    Padding(
                      padding: const EdgeInsets.symmetric(
                        horizontal: StatusGrid.side,
                      ),
                      child: Wrap(
                        spacing: StatusGrid.compactBlockGap,
                        children: [
                          for (final e in sections.entries)
                            // Tab goes through one area before the next.
                            FocusTraversalGroup(
                              child: SizedBox(
                                width: StatusGrid.blockWidth(
                                  e.value.length,
                                  cell,
                                  usable,
                                  textScale: scale,
                                ),
                                child: Column(
                                  mainAxisSize: MainAxisSize.min,
                                  crossAxisAlignment:
                                      CrossAxisAlignment.stretch,
                                  children: [
                                    _AreaHeading(
                                      CameraGroup(e.key!, e.value).label,
                                      e.value,
                                      compact: true,
                                      inBlock: true,
                                    ),
                                    StatusGrid(
                                      tiles: e.value,
                                      selected: _selected,
                                      onHover: widget.wide ? _hover : null,
                                      onTap: _pick,
                                      onOpen: _open,
                                      cell: cell,
                                      fill: false,
                                    ),
                                  ],
                                ),
                              ),
                            ),
                        ],
                      ),
                    ),
                ],
              );
            },
          );
        } else {
          content = ListView(
            padding: const EdgeInsets.only(bottom: 24),
            children: [
              for (final e in sections.entries) ...[
                if (e.key != null) heading(e.key, e.value),
                grid(e.value),
              ],
            ],
          );
        }
        final map = Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            _Summary(
              tiles: all,
              only: _only,
              onPick: (a) => setState(() => _only = _only == a ? null : a),
            ),
            _Toolbar(
              byArea: _byArea,
              urgentFirst: _urgentFirst,
              compact: compact,
              onlyHeard: scoped ? _onlyHeard : null,
              onByArea: (v) => setState(() => _byArea = v),
              onUrgentFirst: (v) => setState(() => _urgentFirst = v),
              onCompact: focusCompact.set,
              onOnlyHeard: (v) => setState(() => _onlyHeard = v),
              onPrefs: () => openEventPrefs(context, board),
              prefsLabel: board.prefs.minPriority >= 3
                  ? 'Showing high priority only'
                  : null,
            ),
            if (scoped && _onlyHeard && hidden > 0)
              _HiddenLine(
                count: hidden,
                onShowAll: () => setState(() => _onlyHeard = false),
              ),
            const Divider(height: 1),
            Expanded(child: content),
          ],
        );
        if (!widget.wide) {
          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Padding(
                padding: const EdgeInsets.fromLTRB(16, 12, 16, 0),
                child: SegmentedButton<bool>(
                  showSelectedIcon: false,
                  segments: [
                    const ButtonSegment(
                      value: false,
                      icon: Icon(Icons.grid_view),
                      label: Text('Cameras'),
                    ),
                    ButtonSegment(
                      value: true,
                      icon: const Icon(Icons.notifications_outlined),
                      label: Text(
                        widget.board.shownWaiting.isEmpty
                            ? 'Events'
                            : 'Events (${widget.board.shownWaiting.length})',
                      ),
                    ),
                  ],
                  selected: {_events},
                  onSelectionChanged: (s) => setState(() => _events = s.first),
                ),
              ),
              Expanded(
                child: _events
                    ? EventFeed(
                        board: widget.board,
                        user: widget.user,
                        actions: widget.actions,
                        onPick: _open,
                      )
                    : map,
              ),
            ],
          );
        }
        return Row(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Expanded(child: map),
            const VerticalDivider(width: 1),
            SizedBox(
              width: 400,
              child: previewed == null
                  ? EventFeed(
                      board: widget.board,
                      user: widget.user,
                      actions: widget.actions,
                      onPick: _pick,
                    )
                  : _Preview(
                      tile: previewed,
                      board: widget.board,
                      user: widget.user,
                      actions: widget.actions,
                      onOpen: _open,
                      onClose: _selected == null
                          ? null
                          : () => setState(() {
                              _hovering?.cancel();
                              _selected = null;
                              _hovered = null;
                            }),
                    ),
            ),
          ],
        );
      },
    );
  }
}

/// Counts by state as cards; selecting one shows only those cameras.
class _Summary extends StatelessWidget {
  const _Summary({
    required this.tiles,
    required this.only,
    required this.onPick,
  });

  final List<CameraTile> tiles;
  final Attention? only;
  final ValueChanged<Attention> onPick;

  @override
  Widget build(BuildContext context) {
    final colors = StateColors.read(context);
    int count(Attention a) => tiles
        .where(
          (t) =>
              t.focusAttention == a ||
              (a == Attention.offline && t.focusAttention == Attention.unknown),
        )
        .length;
    final cards = [
      (Attention.alarm, 'In alarm', colors.alarm),
      (Attention.motion, 'Activity', colors.motion),
      (Attention.offline, 'Offline', colors.offline),
      (Attention.normal, 'All clear', colors.normal),
    ];
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 4),
      child: LayoutBuilder(
        builder: (context, box) {
          final narrow = box.maxWidth < 520;
          return Wrap(
            spacing: 10,
            runSpacing: 10,
            children: [
              for (final (a, label, color) in cards)
                SizedBox(
                  width: narrow
                      ? (box.maxWidth - 10) / 2
                      : math.min(200, (box.maxWidth - 30) / 4),
                  child: _CountCard(
                    label: label,
                    count: count(a),
                    icon: attentionIcon(a),
                    color: color,
                    selected: only == a,
                    onTap: () => onPick(a),
                  ),
                ),
            ],
          );
        },
      ),
    );
  }
}

class _CountCard extends StatelessWidget {
  const _CountCard({
    required this.label,
    required this.count,
    required this.icon,
    required this.color,
    required this.selected,
    required this.onTap,
  });

  final String label;
  final int count;
  final IconData icon;
  final Color color;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final lit = count > 0;
    return Semantics(
      button: true,
      selected: selected,
      label: '$label: $count',
      excludeSemantics: true,
      child: Material(
        color: selected
            ? color.withValues(alpha: 0.16)
            : theme.colorScheme.surfaceContainerHigh,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(10),
          side: BorderSide(
            color: selected ? color : theme.colorScheme.outlineVariant,
            width: selected ? 2 : 1,
          ),
        ),
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: onTap,
          child: Padding(
            padding: const EdgeInsets.fromLTRB(12, 10, 12, 10),
            child: Row(
              children: [
                Container(
                  width: 34,
                  height: 34,
                  decoration: BoxDecoration(
                    color: lit
                        ? color.withValues(alpha: 0.18)
                        : theme.colorScheme.surfaceContainerHighest,
                    shape: BoxShape.circle,
                  ),
                  child: Icon(
                    icon,
                    size: 18,
                    color: lit ? color : theme.colorScheme.onSurfaceVariant,
                  ),
                ),
                const SizedBox(width: 10),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        '$count',
                        style: theme.textTheme.titleLarge?.copyWith(
                          fontWeight: FontWeight.w700,
                          fontFeatures: const [FontFeature.tabularFigures()],
                          color:
                              lit && color != StateColors.read(context).normal
                              ? color
                              : null,
                        ),
                      ),
                      Text(
                        label,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: theme.textTheme.labelMedium?.copyWith(
                          color: theme.colorScheme.onSurfaceVariant,
                        ),
                      ),
                    ],
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

class _Toolbar extends StatelessWidget {
  const _Toolbar({
    required this.byArea,
    required this.urgentFirst,
    required this.compact,
    required this.onByArea,
    required this.onUrgentFirst,
    required this.onCompact,
    required this.onOnlyHeard,
    required this.onPrefs,
    this.onlyHeard,
    this.prefsLabel,
  });

  final bool byArea, urgentFirst, compact;

  /// Whether only cameras the user hears from show; null when they hear
  /// from every camera, so there is nothing to leave out.
  final bool? onlyHeard;
  final ValueChanged<bool> onByArea, onUrgentFirst, onCompact, onOnlyHeard;
  final VoidCallback onPrefs;
  final String? prefsLabel;

  /// Cards or compact cells; with [words] false, icons alone.
  Widget _viewSwitch(BuildContext context, {required bool words}) =>
      SegmentedButton<bool>(
        showSelectedIcon: false,
        style: ButtonStyle(visualDensity: compactDensity(context)),
        segments: [
          ButtonSegment(
            value: false,
            icon: const Icon(Icons.view_module_outlined, size: 18),
            label: words ? const Text('Cards') : null,
            tooltip: words ? null : 'Cards',
          ),
          ButtonSegment(
            value: true,
            icon: const Icon(Icons.apps, size: 18),
            label: words ? const Text('Compact') : null,
            tooltip: words ? null : 'Compact',
          ),
        ],
        selected: {compact},
        onSelectionChanged: (v) => onCompact(v.first),
      );

  @override
  Widget build(BuildContext context) {
    final heard = onlyHeard;
    final scale = MediaQuery.textScalerOf(context).scale(1);
    final prefs = TextButton.icon(
      onPressed: onPrefs,
      icon: const Icon(Icons.tune, size: 18),
      label: Text(prefsLabel ?? 'Events I see'),
    );
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 6, 8, 6),
      child: LayoutBuilder(
        builder: (context, box) {
          // Where there is room, Events I see sits at the end of the row;
          // otherwise it wraps with the rest.
          final row = box.maxWidth >= 480 * scale;
          final choices = Wrap(
            spacing: 8,
            runSpacing: 4,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              // Without room for the words, the icons say it, and their
              // tooltips name them.
              _viewSwitch(context, words: box.maxWidth >= 220 * scale),
              FilterChip(
                avatar: const Icon(Icons.layers_outlined, size: 16),
                label: const Text('By area'),
                selected: byArea,
                showCheckmark: false,
                onSelected: onByArea,
              ),
              FilterChip(
                avatar: const Icon(Icons.priority_high, size: 16),
                label: const Text('Urgent first'),
                selected: urgentFirst,
                showCheckmark: false,
                onSelected: onUrgentFirst,
              ),
              if (heard != null)
                FilterChip(
                  avatar: const Icon(Icons.hearing, size: 16),
                  label: const Text('Only cameras I hear from'),
                  tooltip: 'Leave out cameras that Events I see leaves out',
                  selected: heard,
                  showCheckmark: false,
                  onSelected: onOnlyHeard,
                ),
              if (!row) prefs,
            ],
          );
          return row
              ? Row(
                  children: [
                    Expanded(child: choices),
                    prefs,
                  ],
                )
              : choices;
        },
      ),
    );
  }
}

/// Says how many cameras Events I see leaves out, with Show all.
class _HiddenLine extends StatelessWidget {
  const _HiddenLine({required this.count, required this.onShowAll});

  final int count;
  final VoidCallback onShowAll;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final muted = theme.colorScheme.onSurfaceVariant;
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 0, 8, 4),
      child: Row(
        children: [
          Icon(Icons.visibility_off_outlined, size: 16, color: muted),
          const SizedBox(width: Space.iconGap),
          Expanded(
            child: Text(
              '$count ${count == 1 ? 'camera' : 'cameras'} hidden by '
              'Events I see',
              style: theme.textTheme.bodySmall?.copyWith(color: muted),
            ),
          ),
          TextButton(onPressed: onShowAll, child: const Text('Show all')),
        ],
      ),
    );
  }
}

/// The heading over one area's cameras: its full path, such as
/// "Athlone House › Gatehouse", with how many cameras it has and how
/// many are in alarm.
class _AreaHeading extends StatelessWidget {
  const _AreaHeading(
    this.name,
    this.tiles, {
    this.compact = false,
    this.inBlock = false,
  });

  final String name;
  final List<CameraTile> tiles;

  /// On one line, close to its cells, so compact cells fit.
  final bool compact;

  /// Over an area's block of compact cells, which has the space either
  /// side already.
  final bool inBlock;

  static TextStyle? _style(BuildContext context) =>
      Theme.of(context).textTheme.labelLarge?.copyWith(letterSpacing: 1.1);

  /// How tall a compact heading is, with the space above it.
  static double compactExtent(BuildContext context) {
    final line = TextPainter(
      text: TextSpan(text: 'Ag', style: _style(context)),
      textScaler: MediaQuery.textScalerOf(context),
      textDirection: TextDirection.ltr,
      maxLines: 1,
    )..layout();
    final h = math.max(16.0, line.height);
    line.dispose();
    return _compactTop + h;
  }

  static const _compactTop = 10.0;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final alarms = tiles.where((t) => t.attention == Attention.alarm).length;
    final count = Text(
      alarms > 0
          ? '${tiles.length} cameras · $alarms in alarm'
          : '${tiles.length} ${tiles.length == 1 ? 'camera' : 'cameras'}',
      maxLines: compact ? 1 : null,
      overflow: compact ? TextOverflow.ellipsis : null,
      style: theme.textTheme.labelMedium?.copyWith(
        color: alarms > 0
            ? StateColors.read(context).alarm
            : theme.colorScheme.onSurfaceVariant,
      ),
    );
    // Cut short when compact; pointing at it shows the whole path.
    final title = Tooltip(
      message: name,
      excludeFromSemantics: true,
      child: Text(
        name.toUpperCase(),
        semanticsLabel: name,
        maxLines: compact ? 1 : null,
        overflow: compact ? TextOverflow.ellipsis : null,
        style: _style(context),
      ),
    );
    return Semantics(
      header: true,
      child: Padding(
        padding: EdgeInsets.fromLTRB(
          inBlock ? 0 : 16,
          compact ? _compactTop : 16,
          inBlock ? 0 : 16,
          0,
        ),
        child: Row(
          children: [
            Container(
              width: 4,
              height: 16,
              decoration: BoxDecoration(
                color: theme.colorScheme.primary,
                borderRadius: BorderRadius.circular(Space.xxs),
              ),
            ),
            const SizedBox(width: Space.sm),
            // The count goes under the name when both don't fit; compact,
            // the name gives way instead.
            Expanded(
              child: compact
                  ? Row(
                      children: [
                        Flexible(child: title),
                        const SizedBox(width: Space.sm),
                        Flexible(child: count),
                      ],
                    )
                  : Wrap(
                      spacing: Space.sm,
                      runSpacing: Space.xxs,
                      crossAxisAlignment: WrapCrossAlignment.center,
                      children: [title, count],
                    ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Lays cameras out as status cards in a grid that fills the width, or,
/// given a [cell] size, as compact cells of about that size.
class StatusGrid extends StatelessWidget {
  const StatusGrid({
    super.key,
    required this.tiles,
    required this.onTap,
    this.onOpen,
    this.onHover,
    this.selected,
    this.cell,
    this.fill = true,
  });

  final List<CameraTile> tiles;

  /// Selecting a camera, or Space on it.
  final ValueChanged<int> onTap;

  /// Enter on a camera: opens it.
  final ValueChanged<int>? onOpen;
  final ValueChanged<int?>? onHover;
  final int? selected;

  /// The compact cells' size, from [fitCompact]; null for cards.
  final Size? cell;

  /// Whether the cells stretch to fill the row, with space either side.
  /// False keeps compact cells exactly [cell] in size, inside an area's
  /// block (see [blockWidth]).
  final bool fill;

  static const cardWidth = 210.0;
  static const cardHeight = 76.0;
  static const gap = 10.0;

  /// Compact cells are at least [compactMin] and at most [compactMax]
  /// (both grown with large text), [compactGap] apart, with
  /// [compactTop] above and [compactBottom] below each area's cells,
  /// and [compactEnd] after the last.
  static const compactMin = Size(48, 40);
  static const compactMax = Size(150, 56);
  static const compactGap = 4.0;
  static const compactTop = 6.0;
  static const compactBottom = 2.0;
  static const compactEnd = 8.0;

  /// Areas side by side are [compactBlockGap] apart, and an area's block
  /// is at least [compactBlockMin] wide (grown with large text), so its
  /// heading can be read.
  static const compactBlockGap = 16.0;
  static const compactBlockMin = 120.0;

  /// The space either side of the cells.
  static const side = 16.0;

  /// How many cells of [width] go in a row [usable] wide.
  /// (A hair over, so a row exactly that wide isn't lost to rounding.)
  static int perRow(double usable, double width, double gap) =>
      math.max(1, ((usable + gap) / (width + gap) + 1e-9).floor());

  /// How wide the block of an area of [count] compact cells of [cell]
  /// is, in a row [usable] wide: its cells side by side, as many as fit,
  /// and at least [compactBlockMin] (grown with large text, up to twice).
  /// Areas whose blocks fit flow side by side, so a site of many small
  /// areas doesn't spend a whole row on each heading.
  static double blockWidth(
    int count,
    Size cell,
    double usable, {
    double textScale = 1,
  }) {
    final cols = math.max(
      1,
      math.min(count, perRow(usable, cell.width, compactGap)),
    );
    final w = cols * cell.width + (cols - 1) * compactGap;
    final least = compactBlockMin * textScale.clamp(1.0, 2.0);
    return math.min(usable, math.max(w, least));
  }

  /// How tall the areas of [counts] cameras are as compact cells of
  /// [cell], each under a heading [headingExtent] tall, flowing as
  /// blocks across a row [usable] wide, as a [Wrap] lays them out.
  static double compactHeight(
    double usable,
    List<int> counts,
    Size cell, {
    double headingExtent = 0,
    double textScale = 1,
  }) {
    var total = 0.0, used = 0.0, shelf = 0.0;
    for (final c in counts) {
      if (c == 0) continue;
      final bw = blockWidth(c, cell, usable, textScale: textScale);
      final rows = (c / perRow(bw, cell.width, compactGap)).ceil();
      final bh =
          headingExtent +
          compactTop +
          compactBottom +
          rows * cell.height +
          (rows - 1) * compactGap;
      if (used > 0 && used + compactBlockGap + bw > usable + 0.01) {
        total += shelf;
        used = shelf = 0;
      }
      used = used == 0 ? bw : used + compactBlockGap + bw;
      shelf = math.max(shelf, bh);
    }
    return total + shelf;
  }

  /// The biggest compact cell, from [compactMax] down to [compactMin],
  /// at which areas of [counts] cameras, each under a heading
  /// [headingExtent] tall, fit in [box] without scrolling; [compactMin]
  /// when none does. Areas flow side by side (see [compactHeight]).
  /// Text larger than standard ([textScale]) makes both ends bigger, up
  /// to twice.
  static Size fitCompact(
    Size box,
    List<int> counts, {
    double headingExtent = 0,
    double textScale = 1,
  }) {
    final s = textScale.clamp(1.0, 2.0);
    final minW = compactMin.width * s, minH = compactMin.height * s;
    final maxW = compactMax.width * s, maxH = compactMax.height * s;
    final usable = box.width - 2 * side;
    for (var w = maxW; w >= minW; w -= 2) {
      final h = minH + (maxH - minH) * (w - minW) / (maxW - minW);
      final total =
          compactEnd +
          compactHeight(
            usable,
            counts,
            Size(w, h),
            headingExtent: headingExtent,
            textScale: s,
          );
      if (total <= box.height) return Size(w, h);
    }
    return Size(minW, minH);
  }

  @override
  Widget build(BuildContext context) {
    final cell = this.cell;
    final g = cell == null ? gap : compactGap;
    return LayoutBuilder(
      builder: (context, box) {
        final edge = fill ? side : 0.0;
        final usable = box.maxWidth - 2 * edge;
        final n = perRow(usable, cell?.width ?? cardWidth, g);
        final w = !fill && cell != null
            ? cell.width
            : (usable - g * (n - 1)) / n;
        return Padding(
          padding: cell == null
              ? EdgeInsets.fromLTRB(edge, 10, edge, 4)
              : EdgeInsets.fromLTRB(edge, compactTop, edge, compactBottom),
          child: Wrap(
            spacing: g,
            runSpacing: g,
            children: [
              for (final t in tiles)
                SizedBox(
                  width: w,
                  height: cell?.height ?? cardHeight,
                  child: StatusCard(
                    tile: t,
                    compact: cell != null,
                    selected: t.camera.id == selected,
                    onTap: () => onTap(t.camera.id),
                    onOpen: onOpen == null ? null : () => onOpen!(t.camera.id),
                    onHover: onHover == null
                        ? null
                        : (inside) => onHover!(inside ? t.camera.id : null),
                  ),
                ),
            ],
          ),
        );
      },
    );
  }
}

/// Gives [builder] how strong a camera's outline is: full, except while
/// activity that just ended still shows, when it fades over what is
/// left of that time. With reduced motion it stays still instead.
class _Fading extends StatelessWidget {
  const _Fading({required this.tile, required this.builder});

  final CameraTile tile;
  final Widget Function(BuildContext context, double strength) builder;

  /// How faint the outline gets before it goes.
  static const faintest = 0.25;

  @override
  Widget build(BuildContext context) {
    final until = tile.glowUntil;
    if (!tile.afterglow ||
        until == null ||
        MediaQuery.disableAnimationsOf(context)) {
      return builder(context, 1);
    }
    final total = Board.afterglow.inMilliseconds;
    final left = until
        .difference(DateTime.now())
        .inMilliseconds
        .clamp(0, total);
    return TweenAnimationBuilder<double>(
      key: ValueKey(until),
      tween: Tween(
        begin: faintest + (1 - faintest) * left / total,
        end: faintest,
      ),
      duration: Duration(milliseconds: left),
      builder: (context, strength, _) => builder(context, strength),
    );
  }
}

/// One camera at a glance: a coloured state strip, its state icon, name
/// and state. Alarms and activity fill the card with their colour so they
/// stand out across a room; activity that has just ended keeps a fading
/// outline and says so. [compact] makes it a small cell with the state
/// icon and the name on up to two lines; its tooltip says the rest.
/// Enter opens the camera ([onOpen]); Space, like a click, selects it.
class StatusCard extends StatelessWidget {
  const StatusCard({
    super.key,
    required this.tile,
    required this.onTap,
    this.onOpen,
    this.onHover,
    this.selected = false,
    this.compact = false,
  });

  final CameraTile tile;
  final VoidCallback onTap;
  final VoidCallback? onOpen;
  final ValueChanged<bool>? onHover;
  final bool selected, compact;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final colors = StateColors.read(context);
    final t = tile;
    final a = t.focusAttention;
    final state = colors.of(a);
    final glow = a == Attention.motion && t.afterglow;
    final strong = a == Attention.alarm || (a == Attention.motion && !glow);
    final quiet = a == Attention.offline || a == Attention.unknown;
    final fill = strong
        ? state.withValues(alpha: 0.16)
        : scheme.surfaceContainerHigh;
    final word = focusStateWord(t);
    final path = cameraPath(t);
    final place = cameraPlace(t);
    final last = t.last;
    final tip = [
      path,
      word,
      if (last != null) 'Last event: ${lastEventWords(last)}',
    ].join('\n');
    final radius = compact ? Corners.small : 12.0;
    Widget body(double strength) => Material(
      color: fill,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(radius),
        side: BorderSide(
          color: selected
              ? scheme.primary
              : strong || glow
              ? state.withValues(alpha: state.a * strength)
              : scheme.outlineVariant,
          width: selected || strong || glow ? 2 : 1,
        ),
      ),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: onTap,
        child: compact
            ? _compactBody(context, a, state, quiet)
            : _cardBody(context, a, state, strong, quiet, word),
      ),
    );
    void open() => (onOpen ?? onTap)();
    return Tooltip(
      message: tip,
      excludeFromSemantics: true,
      waitDuration: const Duration(milliseconds: 600),
      child: Semantics(
        button: true,
        selected: selected,
        label: [
          t.name,
          word,
          if (t.videoState case final v? when videoStateLabel(v) != word)
            videoStateLabel(v).toLowerCase(),
          if (place.isNotEmpty) 'in $place',
          if (last != null) 'last event ${lastEventWords(last)}',
        ].join(', '),
        onTap: onTap,
        excludeSemantics: true,
        child: MouseRegion(
          onEnter: onHover == null ? null : (_) => onHover!(true),
          onExit: onHover == null ? null : (_) => onHover!(false),
          child: CallbackShortcuts(
            bindings: {
              const SingleActivator(LogicalKeyboardKey.enter): open,
              const SingleActivator(LogicalKeyboardKey.numpadEnter): open,
              const SingleActivator(LogicalKeyboardKey.space): onTap,
            },
            child: _Fading(tile: t, builder: (_, strength) => body(strength)),
          ),
        ),
      ),
    );
  }

  Widget _cardBody(
    BuildContext context,
    Attention a,
    Color state,
    bool strong,
    bool quiet,
    String word,
  ) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    return Row(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Container(width: 5, color: state),
        const SizedBox(width: 12),
        Center(
          child: Container(
            width: 36,
            height: 36,
            decoration: BoxDecoration(
              color: state.withValues(alpha: strong ? 0.28 : 0.14),
              shape: BoxShape.circle,
            ),
            child: Icon(attentionIcon(a), size: 20, color: state),
          ),
        ),
        const SizedBox(width: 12),
        Expanded(
          child: Column(
            mainAxisAlignment: MainAxisAlignment.center,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                tile.name,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: theme.textTheme.titleSmall?.copyWith(
                  fontWeight: FontWeight.w600,
                  color: quiet ? scheme.onSurfaceVariant : null,
                ),
              ),
              const SizedBox(height: 2),
              LayoutBuilder(
                builder: (context, box) {
                  final style = theme.textTheme.labelMedium?.copyWith(
                    color: a == Attention.normal
                        ? scheme.onSurfaceVariant
                        : state,
                    fontWeight: strong ? FontWeight.w700 : null,
                  );
                  // The recording dot, as on the live tiles, with its
                  // word where there is room and it doesn't say the
                  // state's word again.
                  final video = tile.videoState;
                  final dotWord =
                      video != null &&
                      videoStateLabel(video) != word &&
                      _widthOf(context, word, style) +
                              8 +
                              RecordingDot.size +
                              RecordingDot.gap +
                              _widthOf(
                                context,
                                videoStateLabel(video),
                                theme.textTheme.labelSmall,
                              ) <=
                          box.maxWidth;
                  return Row(
                    children: [
                      Flexible(
                        child: Text(
                          word,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: style,
                        ),
                      ),
                      if (video != null) ...[
                        const SizedBox(width: 8),
                        RecordingDot(tile, sayName: false, word: dotWord),
                      ],
                    ],
                  );
                },
              ),
            ],
          ),
        ),
        const SizedBox(width: 8),
      ],
    );
  }

  /// The state icon and the name on up to two lines: beside each other
  /// in a wider cell, one above the other in a narrow one.
  Widget _compactBody(
    BuildContext context,
    Attention a,
    Color state,
    bool quiet,
  ) {
    final theme = Theme.of(context);
    final style = theme.textTheme.labelSmall?.copyWith(
      fontWeight: FontWeight.w600,
      color: quiet ? theme.colorScheme.onSurfaceVariant : null,
    );
    final name = Text(
      tile.name,
      maxLines: 2,
      overflow: TextOverflow.ellipsis,
      style: style,
    );
    return Row(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Container(width: 3, color: state),
        Expanded(
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 3, vertical: 1),
            child: LayoutBuilder(
              builder: (context, box) => box.maxWidth >= 72
                  ? Row(
                      children: [
                        Icon(attentionIcon(a), size: 16, color: state),
                        const SizedBox(width: 4),
                        Expanded(child: name),
                      ],
                    )
                  // Tight lines, so the icon and two lines of the name
                  // fit the smallest cell.
                  : Column(
                      mainAxisAlignment: MainAxisAlignment.center,
                      children: [
                        Icon(attentionIcon(a), size: 12, color: state),
                        Flexible(
                          child: Text(
                            tile.name,
                            maxLines: 2,
                            overflow: TextOverflow.ellipsis,
                            textAlign: TextAlign.center,
                            style: style?.copyWith(height: 1.1),
                          ),
                        ),
                      ],
                    ),
            ),
          ),
        ),
      ],
    );
  }
}

class _Preview extends StatelessWidget {
  const _Preview({
    required this.tile,
    required this.board,
    required this.user,
    required this.actions,
    required this.onOpen,
    this.onClose,
  });

  final CameraTile tile;
  final Board board;
  final User user;
  final VmsActions actions;
  final ValueChanged<int> onOpen;
  final VoidCallback? onClose;

  @override
  Widget build(BuildContext context) {
    final t = tile;
    final theme = Theme.of(context);
    final place = cameraPlace(t);
    final last = t.last;
    final stream = board.media.tileStream(t.camera.id);
    final full = board.media.fullStream(t.camera.id);
    final waiting = board.shownWaiting
        .where((a) => a.cameraId == t.camera.id)
        .toList();
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        Row(
          children: [
            Expanded(child: Text(t.name, style: theme.textTheme.titleLarge)),
            if (onClose != null)
              IconButton(
                tooltip: 'Back to what needs attention',
                icon: const Icon(Icons.close),
                onPressed: onClose,
              ),
          ],
        ),
        if (place.isNotEmpty)
          Text(
            place,
            style: theme.textTheme.bodySmall?.copyWith(
              color: theme.colorScheme.onSurfaceVariant,
            ),
          ),
        if (last != null)
          Padding(
            padding: const EdgeInsets.only(top: 4),
            child: Row(
              children: [
                Icon(
                  eventKindIcon(last.kind),
                  size: 16,
                  color: theme.colorScheme.onSurfaceVariant,
                ),
                const SizedBox(width: 6),
                Flexible(
                  child: Text(
                    lastEventWords(last),
                    semanticsLabel: 'Last event: ${lastEventWords(last)}',
                    style: theme.textTheme.bodySmall,
                  ),
                ),
              ],
            ),
          ),
        const SizedBox(height: 8),
        StateRow(t),
        const SizedBox(height: 16),
        ClipRRect(
          borderRadius: BorderRadius.circular(8),
          child: AspectRatio(
            aspectRatio: 16 / 9,
            child: VideoTile(
              key: ValueKey(t.camera.id),
              tile: t,
              video: stream == null || actions.video == null
                  ? null
                  : actions.video!(context, stream, false),
            ),
          ),
        ),
        const SizedBox(height: 16),
        Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            FilledButton.icon(
              onPressed: () => onOpen(t.camera.id),
              icon: const Icon(Icons.open_in_full),
              label: const Text('Open'),
            ),
            if (full != null && actions.recordings != null)
              OutlinedButton.icon(
                onPressed: () => actions.recordings!(context, t.camera, full),
                icon: const Icon(Icons.history),
                label: const Text('Recordings'),
              ),
          ],
        ),
        if (waiting.isNotEmpty) ...[
          const SizedBox(height: 24),
          Text(
            'Waiting for acknowledgement',
            style: theme.textTheme.titleSmall,
          ),
          const SizedBox(height: 8),
          for (final a in waiting)
            ListTile(
              contentPadding: EdgeInsets.zero,
              leading: Icon(
                alarmKindIcon(a.kind),
                color: StateColors.read(context).alarm,
              ),
              title: Text(alarmKindLabel(a.kind)),
              subtitle: Text(
                '${formatWhen(context, a.started)}'
                '${a.active ? ', still active' : ''}',
              ),
              trailing: user.canAcknowledge
                  ? AckButton(filled: false, onAck: () => board.acknowledge(a))
                  : null,
            ),
        ],
      ],
    );
  }
}
