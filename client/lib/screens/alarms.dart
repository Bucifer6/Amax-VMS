import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../state/board.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';

/// Alarms from every camera: the ones waiting for someone to acknowledge
/// them, and the history, with a jump to the recording of each.
class AlarmsPage extends StatefulWidget {
  const AlarmsPage({
    super.key,
    required this.board,
    required this.user,
    required this.actions,
  });

  final Board board;
  final User user;
  final VmsActions actions;

  @override
  State<AlarmsPage> createState() => _AlarmsPageState();
}

enum _Show { waiting, all }

class _AlarmsPageState extends State<AlarmsPage> {
  _Show _show = _Show.waiting;
  final Set<String> _kinds = {...alarmKinds};

  /// Older alarms loaded on request, beyond what the board keeps.
  final List<Alarm> _older = [];
  bool _loadingOlder = false;
  bool _noMore = false;
  String? _olderError;

  Future<void> _loadOlder(List<Alarm> shown) async {
    if (shown.isEmpty) return;
    setState(() {
      _loadingOlder = true;
      _olderError = null;
    });
    try {
      final more = await widget.board.source.alarms(
        before: shown.last.started,
        limit: 100,
      );
      setState(() {
        _older.addAll(more);
        _noMore = more.isEmpty;
      });
    } catch (e) {
      setState(() => _olderError = e.toString());
    }
    if (mounted) setState(() => _loadingOlder = false);
  }

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: widget.board,
      builder: (context, _) {
        final board = widget.board;
        final waiting = board.unacknowledged;
        final seen = <int>{};
        final all = [
          for (final a in [...board.alarms, ..._older])
            // Kinds with no chip (points, rules) always show.
            if (seen.add(a.id) &&
                (_kinds.contains(a.kind) || !alarmKinds.contains(a.kind)))
              a,
        ];
        final list = _show == _Show.waiting ? waiting : all;
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 16, 16, 8),
              child: Wrap(
                spacing: 16,
                runSpacing: 8,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  SegmentedButton<_Show>(
                    showSelectedIcon: false,
                    segments: [
                      ButtonSegment(
                        value: _Show.waiting,
                        label: Text('To acknowledge (${waiting.length})'),
                      ),
                      const ButtonSegment(
                        value: _Show.all,
                        label: Text('History'),
                      ),
                    ],
                    selected: {_show},
                    onSelectionChanged: (s) => setState(() => _show = s.first),
                  ),
                  if (_show == _Show.all)
                    for (final k in alarmKinds)
                      FilterChip(
                        label: Text(alarmKindLabel(k)),
                        selected: _kinds.contains(k),
                        onSelected: (on) => setState(
                          () => on ? _kinds.add(k) : _kinds.remove(k),
                        ),
                      ),
                ],
              ),
            ),
            const Divider(height: 1),
            Expanded(
              child: list.isEmpty
                  ? EmptyState(
                      icon: Icons.task_alt,
                      title: _show == _Show.waiting
                          ? 'Nothing to acknowledge'
                          : 'No alarms yet',
                      message: _show == _Show.waiting
                          ? 'Tampering and input alarms appear here until '
                                'someone acknowledges them. Motion shows on '
                                'the cameras without needing it.'
                          : 'Alarms appear when cameras report motion, '
                                'tampering or an input. Turn these on in '
                                'each camera\'s own settings.',
                    )
                  : ListView.separated(
                      itemCount:
                          list.length +
                          (_show == _Show.all && !_noMore ? 1 : 0),
                      separatorBuilder: (_, _) => const Divider(height: 1),
                      itemBuilder: (context, i) {
                        if (i == list.length) {
                          return Padding(
                            padding: const EdgeInsets.all(16),
                            child: Column(
                              children: [
                                if (_olderError != null)
                                  Padding(
                                    padding: const EdgeInsets.only(bottom: 8),
                                    child: Text(
                                      'Could not load older alarms: $_olderError',
                                    ),
                                  ),
                                OutlinedButton(
                                  onPressed: _loadingOlder
                                      ? null
                                      : () => _loadOlder(list),
                                  child: Text(
                                    _loadingOlder
                                        ? 'Loading...'
                                        : 'Load older alarms',
                                  ),
                                ),
                              ],
                            ),
                          );
                        }
                        return AlarmRow(
                          alarm: list[i],
                          board: board,
                          user: widget.user,
                          actions: widget.actions,
                        );
                      },
                    ),
            ),
          ],
        );
      },
    );
  }
}

class AlarmRow extends StatelessWidget {
  const AlarmRow({
    super.key,
    required this.alarm,
    required this.board,
    required this.user,
    required this.actions,
  });

  final Alarm alarm;
  final Board board;
  final User user;
  final VmsActions actions;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final colors = StateColors.read(context);
    final a = alarm;
    final tile = board.tile(a.cameraId);
    final camera = tile?.name ?? 'Camera ${a.cameraId}';
    final stream = board.media.fullStream(a.cameraId);
    final source = a.source.isEmpty ? '' : ' (${a.source})';
    final when = a.active
        ? '${formatWhen(context, a.started)}, still active'
        : '${formatWhen(context, a.started)}, '
              '${formatLength(a.ended!.difference(a.started))}';
    final buttons = [
      if (tile != null && stream != null && actions.recordings != null)
        TextButton.icon(
          onPressed: () =>
              actions.recordings!(context, tile.camera, stream, at: a.started),
          icon: const Icon(Icons.play_arrow),
          label: const Text('Play recording'),
        ),
      if (a.needsAck && user.canAcknowledge)
        AckButton(filled: false, onAck: () => board.acknowledge(a)),
    ];
    final text = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          a.cameraId == 0
              ? '${alarmKindLabel(a.kind)}$source'
              : '${alarmKindLabel(a.kind)}$source on $camera',
          style: theme.textTheme.titleSmall,
        ),
        const SizedBox(height: 4),
        Text(
          [
            when,
            if (a.acked != null)
              'acknowledged by ${a.ackedBy.isEmpty ? 'someone' : a.ackedBy} '
                  'at ${formatWhen(context, a.acked!)}'
            else if (a.needsAck)
              'not acknowledged',
          ].join(' · '),
          style: theme.textTheme.bodySmall?.copyWith(
            color: theme.colorScheme.onSurfaceVariant,
          ),
        ),
      ],
    );
    return LayoutBuilder(
      builder: (context, box) {
        final narrow = box.maxWidth < 600;
        return Padding(
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Padding(
                padding: const EdgeInsets.only(top: 4, right: 16),
                child: Icon(
                  alarmKindIcon(a.kind),
                  color: isActivityKind(a.kind) ? colors.motion : colors.alarm,
                ),
              ),
              Expanded(
                child: narrow
                    ? Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          text,
                          if (buttons.isNotEmpty) ...[
                            const SizedBox(height: 8),
                            Wrap(spacing: 8, runSpacing: 8, children: buttons),
                          ],
                        ],
                      )
                    : Row(
                        children: [
                          Expanded(child: text),
                          for (final b in buttons) ...[
                            const SizedBox(width: 8),
                            b,
                          ],
                        ],
                      ),
              ),
            ],
          ),
        );
      },
    );
  }
}
