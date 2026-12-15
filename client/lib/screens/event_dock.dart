import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../state/board.dart';
import '../ui/priority.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import 'event_prefs.dart';

/// The operator's event queue stays visible beside live and recorded
/// video. It lists only the events the operator chose to see; the rest
/// are counted, and one tap shows them too.
class EventDock extends StatefulWidget {
  const EventDock({
    super.key,
    required this.board,
    required this.actions,
    required this.openAlarms,
    required this.close,
  });
  final Board board;
  final VmsActions actions;
  final VoidCallback openAlarms;
  final VoidCallback close;

  @override
  State<EventDock> createState() => _EventDockState();
}

class _EventDockState extends State<EventDock> {
  bool waitingOnly = false;

  /// Shows events hidden by the operator's choices, for now.
  bool showHidden = false;

  @override
  Widget build(BuildContext context) =>
      ListenableBuilder(listenable: widget.board, builder: _build);

  Widget _build(BuildContext context, Widget? _) {
    final board = widget.board;
    final theme = Theme.of(context);
    final all = waitingOnly ? board.unacknowledged : board.alarms;
    final shown = showHidden ? all : all.where(board.shows).toList();
    final hidden = all.length - all.where(board.shows).length;
    // Waiting alarms go most urgent first, as in the queue; recent events
    // newest first.
    final items =
        <(int, DateTime, Widget)>[
          for (final a in shown)
            (
              waitingOnly ? a.priority : 0,
              a.started,
              _AlarmRow(alarm: a, dock: widget),
            ),
          if (!waitingOnly)
            for (final h in board.health)
              (0, h.at, _HealthRow(event: h, board: board)),
        ]..sort((a, b) {
          final p = b.$1.compareTo(a.$1);
          return p != 0 ? p : b.$2.compareTo(a.$2);
        });
    return Material(
      color: theme.colorScheme.surfaceContainerLow,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(12, 4, 0, 0),
            child: Row(
              children: [
                const Icon(Icons.notifications_active_outlined, size: 18),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    'Event monitor',
                    style: theme.textTheme.titleSmall,
                  ),
                ),
                IconButton(
                  tooltip: 'Choose the events I see',
                  icon: const Icon(Icons.tune, size: 18),
                  onPressed: () => openEventPrefs(context, board),
                ),
                IconButton(
                  tooltip: 'Close event monitor',
                  icon: const Icon(Icons.close, size: 16),
                  onPressed: widget.close,
                ),
              ],
            ),
          ),
          Padding(
            padding: const EdgeInsets.fromLTRB(10, 4, 10, 4),
            child: SegmentedButton<bool>(
              showSelectedIcon: false,
              segments: const [
                ButtonSegment(value: false, label: Text('Recent')),
                ButtonSegment(value: true, label: Text('Waiting')),
              ],
              selected: {waitingOnly},
              onSelectionChanged: (v) => setState(() => waitingOnly = v.first),
            ),
          ),
          if (hidden > 0)
            _HiddenBar(
              hidden: hidden,
              showing: showHidden,
              toggle: () => setState(() => showHidden = !showHidden),
            ),
          const Divider(height: 1),
          Expanded(
            child: items.isEmpty
                ? Center(
                    child: Padding(
                      padding: const EdgeInsets.all(16),
                      child: Text(
                        waitingOnly
                            ? 'No waiting alarms'
                            : hidden > 0
                            ? 'Nothing you chose to see yet'
                            : 'No recent events',
                        textAlign: TextAlign.center,
                      ),
                    ),
                  )
                : ListView.separated(
                    itemCount: items.length,
                    separatorBuilder: (_, _) => const Divider(height: 1),
                    itemBuilder: (context, i) => items[i].$3,
                  ),
          ),
          const Divider(height: 1),
          TextButton.icon(
            onPressed: widget.openAlarms,
            icon: const Icon(Icons.open_in_new, size: 16),
            label: const Text('Open alarm queue'),
          ),
        ],
      ),
    );
  }
}

class _HiddenBar extends StatelessWidget {
  const _HiddenBar({
    required this.hidden,
    required this.showing,
    required this.toggle,
  });

  final int hidden;
  final bool showing;
  final VoidCallback toggle;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return InkWell(
      onTap: toggle,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(12, 2, 12, 6),
        child: Row(
          children: [
            Icon(
              showing ? Icons.filter_alt_off_outlined : Icons.filter_alt,
              size: 14,
              color: theme.colorScheme.onSurfaceVariant,
            ),
            const SizedBox(width: 6),
            Expanded(
              child: Text(
                showing
                    ? 'Showing all, $hidden normally hidden'
                    : '$hidden hidden by your choices',
                style: theme.textTheme.labelSmall?.copyWith(
                  color: theme.colorScheme.onSurfaceVariant,
                ),
              ),
            ),
            Text(
              showing ? 'Hide' : 'Show',
              style: theme.textTheme.labelSmall?.copyWith(
                color: theme.colorScheme.primary,
                fontWeight: FontWeight.w600,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// One event: a stripe in its priority colour, what it was, where and
/// when.
class _EventRow extends StatelessWidget {
  const _EventRow({
    required this.kind,
    required this.priority,
    required this.title,
    required this.subtitle,
    this.icon,
    this.dim = false,
    this.waiting = false,
    this.badge = false,
    this.onTap,
  });

  final String kind, title, subtitle;

  /// 1 (low) to 4 (critical), shown as a badge with [badge].
  final int priority;
  final bool badge;
  final IconData? icon;
  final bool dim, waiting;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final color = priorityColor(context, priority);
    return Opacity(
      opacity: dim ? 0.55 : 1,
      child: InkWell(
        onTap: onTap,
        child: IntrinsicHeight(
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Container(width: 3, color: color),
              const SizedBox(width: 9),
              Padding(
                padding: const EdgeInsets.only(top: 10),
                child: Icon(
                  icon ?? eventKindIcon(kind),
                  size: 18,
                  color: color,
                ),
              ),
              const SizedBox(width: 10),
              Expanded(
                child: Padding(
                  padding: const EdgeInsets.symmetric(vertical: 8),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      _TitleLine(
                        title: Text(
                          title,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: theme.textTheme.labelLarge,
                        ),
                        marks: [
                          if (badge) PriorityBadge(priority, dense: true),
                          if (waiting)
                            Container(
                              width: 7,
                              height: 7,
                              decoration: BoxDecoration(
                                color: StateColors.read(context).alarm,
                                shape: BoxShape.circle,
                              ),
                            ),
                        ],
                      ),
                      Text(
                        subtitle,
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                        style: theme.textTheme.bodySmall?.copyWith(
                          color: theme.colorScheme.onSurfaceVariant,
                        ),
                      ),
                    ],
                  ),
                ),
              ),
              if (onTap != null)
                Padding(
                  padding: const EdgeInsets.fromLTRB(4, 10, 8, 0),
                  child: Icon(
                    Icons.play_arrow,
                    size: 16,
                    color: theme.colorScheme.onSurfaceVariant,
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }
}

class _AlarmRow extends StatelessWidget {
  const _AlarmRow({required this.alarm, required this.dock});
  final Alarm alarm;
  final EventDock dock;

  @override
  Widget build(BuildContext context) {
    final board = dock.board;
    final a = alarm;
    final tile = board.tile(a.cameraId);
    final stream = board.media.fullStream(a.cameraId);
    final review = dock.actions.recordings;
    final source = alarmSourceLabel(a.source);
    final where = a.cameraId == 0
        ? source
        : [
            tile?.name ?? 'Camera ${a.cameraId}',
            source,
          ].where((s) => s.isNotEmpty).join(' · ');
    return _EventRow(
      kind: a.kind,
      priority: a.priority,
      badge: true,
      title: alarmKindLabel(a.kind),
      subtitle: [
        if (where.isNotEmpty) where,
        formatWhen(context, a.started),
      ].join('\n'),
      dim: !board.shows(a),
      waiting: a.needsAck,
      onTap: tile == null || stream == null || review == null
          ? null
          : () => review(context, tile.camera, stream, at: a.started),
    );
  }
}

class _HealthRow extends StatelessWidget {
  const _HealthRow({required this.event, required this.board});
  final HealthEvent event;
  final Board board;

  @override
  Widget build(BuildContext context) {
    final name = board.tile(event.cameraId)?.name ?? 'Camera ${event.cameraId}';
    return _EventRow(
      kind: event.online ? 'online' : 'offline',
      priority: board.priorityOf('offline'),
      icon: event.online
          ? Icons.videocam_outlined
          : Icons.videocam_off_outlined,
      title: event.online ? 'Back online' : 'Camera offline',
      subtitle: '$name\n${formatWhen(context, event.at)}',
    );
  }
}

/// An event's title with its priority badge and waiting dot: on one line,
/// the title cut short to make room, or with large text, the marks
/// wrapping under the title.
class _TitleLine extends StatelessWidget {
  const _TitleLine({required this.title, required this.marks});

  final Text title;
  final List<Widget> marks;

  @override
  Widget build(BuildContext context) {
    if (largeText(context)) {
      return Wrap(
        spacing: Space.iconGap,
        runSpacing: Space.xxs,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: [title, ...marks],
      );
    }
    return Row(
      children: [
        Flexible(child: title),
        for (final m in marks) ...[const SizedBox(width: Space.iconGap), m],
      ],
    );
  }
}
