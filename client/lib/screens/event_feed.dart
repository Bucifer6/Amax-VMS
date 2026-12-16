import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../state/board.dart';
import '../ui/event_picture.dart';
import '../ui/priority.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import 'event_prefs.dart';
import 'event_replay.dart';

/// The Focus page's events, in the order they are shown.
class FocusFeed {
  const FocusFeed({required this.pinned, required this.rest});

  /// Alarms not yet acknowledged: they stay at the top until someone
  /// acknowledges them. Those waiting come first, newest first, then
  /// those snoozed for now, newest first.
  final List<Alarm> pinned;

  /// Every other event, newest first: activity, and alarms once
  /// acknowledged.
  final List<Alarm> rest;
}

/// Orders [shown], the events the operator chose to see, for the Focus
/// page: alarms not yet acknowledged pinned at the top, newest first, so
/// a new one always comes in at the top; snoozing one doesn't let it go,
/// it only moves under those waiting. Under them comes everything else
/// as it came, newest first, at most [limit]. Acknowledging a pinned
/// alarm moves it down among the rest, in time order. Alarms the server
/// acknowledged as they started never wait, so are never pinned.
FocusFeed focusFeed(Iterable<Alarm> shown, {int limit = 200}) {
  final waiting = <Alarm>[], snoozed = <Alarm>[], rest = <Alarm>[];
  for (final a in shown) {
    (a.waiting
            ? waiting
            : a.needsAck
            ? snoozed
            : rest)
        .add(a);
  }
  waiting.sort(newestFirst);
  snoozed.sort(newestFirst);
  rest.sort(newestFirst);
  return FocusFeed(
    pinned: [...waiting, ...snoozed],
    rest: rest.length > limit ? rest.sublist(0, limit) : rest,
  );
}

/// Whether the operator's choices keep raw motion out of view: its level
/// is Log only.
bool motionLogOnly(Board board) => !board.prefs.levelFor('motion').visible;

/// The Focus page's events, newest first with their pictures: alarms
/// waiting to be acknowledged pinned at the top, then everything else
/// the operator chose to see. Selecting a card's picture plays its 30
/// second replay; selecting the rest of it calls [onPick] with its
/// camera.
class EventFeed extends StatelessWidget {
  const EventFeed({
    super.key,
    required this.board,
    required this.user,
    required this.actions,
    required this.onPick,
  });

  final Board board;
  final User user;
  final VmsActions actions;
  final ValueChanged<int> onPick;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final feed = focusFeed(board.shownAlarms);
    Widget heading(String text, int n) => Padding(
      padding: const EdgeInsets.fromLTRB(16, 16, 16, 6),
      child: Row(
        children: [
          Expanded(
            child: Text(
              text.toUpperCase(),
              style: theme.textTheme.labelSmall?.copyWith(
                letterSpacing: 1.1,
                color: theme.colorScheme.onSurfaceVariant,
              ),
            ),
          ),
          Text('$n', style: theme.textTheme.labelMedium),
        ],
      ),
    );
    Widget card(Alarm a, {required bool pinned}) => Padding(
      key: ValueKey('event-${a.id}'),
      padding: const EdgeInsets.fromLTRB(12, 0, 12, 8),
      child: EventCard(
        alarm: a,
        board: board,
        pinned: pinned,
        canAcknowledge: user.canAcknowledge,
        onPick: a.cameraId == 0 ? null : () => onPick(a.cameraId),
        onPlay: canReplay(board, a)
            ? () => showEventReplay(
                context,
                board: board,
                actions: actions,
                alarm: a,
              )
            : null,
      ),
    );
    final items = <Widget Function()>[
      () => Padding(
        padding: const EdgeInsets.fromLTRB(16, 16, 16, 0),
        child: Text('Needs attention', style: theme.textTheme.titleMedium),
      ),
      () => Padding(
        padding: const EdgeInsets.fromLTRB(16, 2, 16, 0),
        child: Text(
          'Alarms stay at the top until acknowledged, even when snoozed. '
          'Select a picture to replay 30 seconds of it.',
          style: theme.textTheme.bodySmall?.copyWith(
            color: theme.colorScheme.onSurfaceVariant,
          ),
        ),
      ),
      if (motionLogOnly(board)) () => _MotionNote(board: board),
      () => heading('Waiting for acknowledgement', feed.pinned.length),
      if (feed.pinned.isEmpty)
        () => const ListTile(
          dense: true,
          leading: Icon(Icons.task_alt),
          title: Text('Nothing waiting'),
        ),
      for (final a in feed.pinned) () => card(a, pinned: true),
      () => heading('Recent', feed.rest.length),
      if (feed.rest.isEmpty)
        () => const ListTile(
          dense: true,
          leading: Icon(Icons.hourglass_empty),
          title: Text('Nothing you chose to see yet'),
        ),
      for (final a in feed.rest) () => card(a, pinned: false),
    ];
    return Material(
      color: theme.colorScheme.surfaceContainerLow,
      child: ListView.builder(
        padding: const EdgeInsets.only(bottom: Space.lg),
        itemCount: items.length,
        itemBuilder: (context, i) => items[i](),
      ),
    );
  }
}

/// Says motion is logged only, so it isn't listed, with a way to show it.
class _MotionNote extends StatelessWidget {
  const _MotionNote({required this.board});

  final Board board;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final muted = theme.colorScheme.onSurfaceVariant;
    // The button goes under the words when both don't fit, as with large
    // text on a phone.
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 8, 8, 0),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Padding(
            padding: const EdgeInsets.only(top: Space.sm),
            child: Icon(Icons.info_outline, size: 16, color: muted),
          ),
          const SizedBox(width: Space.iconGap),
          Expanded(
            child: Wrap(
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                Padding(
                  padding: const EdgeInsets.only(right: Space.sm),
                  child: Text(
                    'Motion is logged only, so it isn\'t listed here.',
                    style: theme.textTheme.bodySmall?.copyWith(color: muted),
                  ),
                ),
                TextButton(
                  onPressed: () =>
                      openEventPrefs(context, board, show: 'motion'),
                  child: const Text('Show motion'),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

/// One event on the Focus page: its picture, kind icon and word,
/// priority, camera, and time to the second, with a stripe in its
/// priority's colour. A [pinned] alarm, not yet acknowledged, says
/// whether it waits or is snoozed, and has an Acknowledge button for
/// those who may.
class EventCard extends StatelessWidget {
  const EventCard({
    super.key,
    required this.alarm,
    required this.board,
    this.pinned = false,
    this.canAcknowledge = false,
    this.onPick,
    this.onPlay,
  });

  final Alarm alarm;
  final Board board;
  final bool pinned, canAcknowledge;
  final VoidCallback? onPick;

  /// Plays the event's 30 second replay; null when it has none.
  final VoidCallback? onPlay;

  /// The picture's width beside the words; it goes above them when the
  /// card is narrow or the words are large.
  static const pictureWidth = 160.0;

  /// Where the alarm is in its handling, as an icon, a word and a colour;
  /// null for activity, which needs no handling.
  (IconData, String, Color)? _state(BuildContext context) {
    final a = alarm;
    final colors = StateColors.read(context);
    final time = MaterialLocalizations.of(context);
    if (a.acked != null) {
      return (
        Icons.check_circle,
        a.autoAcknowledged
            ? 'Acknowledged automatically'
            : a.ackedBy.isEmpty
            ? 'Acknowledged'
            : 'Acknowledged by ${a.ackedBy}',
        colors.normal,
      );
    }
    if (a.snoozed) {
      return (
        Icons.snooze,
        'Snoozed until ${time.formatTimeOfDay(TimeOfDay.fromDateTime(a.snoozedUntil!), alwaysUse24HourFormat: true)}',
        colors.offline,
      );
    }
    if (a.needsAck) {
      return (
        Icons.notification_important,
        a.claimedBy.isEmpty ? 'Waiting' : 'Waiting: ${a.claimedBy} has it',
        colors.alarm,
      );
    }
    return null;
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final a = alarm;
    final color = priorityColor(context, a.priority);
    final place = eventPlace(board, a);
    final when = eventTime(a.started);
    final state = _state(context);
    final muted = theme.textTheme.bodySmall?.copyWith(
      color: scheme.onSurfaceVariant,
    );
    // What the card shows, for screen readers, the priority as its
    // badge says it.
    final words = [
      alarmKindLabel(a.kind),
      '${priorityLabel(a.priority)} priority',
      if (place.isNotEmpty) place,
      when,
      if (a.active) 'still going',
      if (state != null) state.$2,
    ].join(', ');
    final picture = EventPicture(
      alarm: a,
      source: board.source,
      turn: board.turnOf(a.cameraId),
      onPlay: onPlay,
      label: eventWords(board, a),
    );
    final details = Semantics(
      label: words,
      excludeSemantics: true,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Wrap(
            spacing: Space.iconGap,
            runSpacing: Space.xxs,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Icon(alarmKindIcon(a.kind), size: 18, color: color),
              Text(
                alarmKindLabel(a.kind),
                style: theme.textTheme.titleSmall?.copyWith(
                  fontWeight: FontWeight.w700,
                ),
              ),
              PriorityBadge(a.priority, dense: true),
            ],
          ),
          if (place.isNotEmpty)
            Text(
              place,
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: theme.textTheme.bodyMedium,
            ),
          Text(
            a.active ? '$when · still going' : when,
            style: muted?.copyWith(
              fontFeatures: const [FontFeature.tabularFigures()],
            ),
          ),
          if (state != null) ...[
            const SizedBox(height: Space.xs),
            Row(
              children: [
                Icon(state.$1, size: 16, color: state.$3),
                const SizedBox(width: Space.xs),
                Flexible(
                  child: Text(
                    state.$2,
                    style: theme.textTheme.labelMedium?.copyWith(
                      color: state.$3,
                      fontWeight: FontWeight.w600,
                    ),
                  ),
                ),
              ],
            ),
          ],
        ],
      ),
    );
    // A snoozed alarm is pinned until acknowledged too, and can be
    // acknowledged from here, but isn't shown as urgent while it sleeps.
    final ack = pinned && canAcknowledge && a.needsAck
        ? Padding(
            padding: const EdgeInsets.only(top: Space.sm),
            child: AckButton(filled: false, onAck: () => board.acknowledge(a)),
          )
        : null;
    final colors = StateColors.read(context);
    final urgent = pinned && a.waiting;
    return Material(
      color: urgent ? statusTint(colors.alarm) : scheme.surfaceContainerHigh,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(Corners.large),
        side: BorderSide(
          color: urgent
              ? colors.alarm
              : pinned
              ? colors.offline
              : scheme.outlineVariant,
          width: pinned ? 2 : 1,
        ),
      ),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: onPick,
        // The stripe in the priority's colour, rounded with the card.
        child: DecoratedBox(
          decoration: BoxDecoration(
            border: Border(left: BorderSide(color: color, width: 5)),
          ),
          child: Padding(
            padding: const EdgeInsets.fromLTRB(15, 10, 10, 10),
            child: LayoutBuilder(
              builder: (context, box) {
                final side =
                    !largeText(context) && box.maxWidth >= pictureWidth * 2;
                if (side) {
                  return Row(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      SizedBox(width: pictureWidth, child: picture),
                      const SizedBox(width: Space.md),
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [details, ?ack],
                        ),
                      ),
                    ],
                  );
                }
                return Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    ConstrainedBox(
                      constraints: const BoxConstraints(maxWidth: 360),
                      child: picture,
                    ),
                    const SizedBox(height: Space.sm),
                    details,
                    ?ack,
                  ],
                );
              },
            ),
          ),
        ),
      ),
    );
  }
}
