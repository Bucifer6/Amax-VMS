import 'package:material_ui/material_ui.dart';

import '../api/models.dart';

const dayNames = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];

/// The days Monday first, as people read a week.
const weekOrder = [1, 2, 3, 4, 5, 6, 0];

/// Describes a schedule in a few words: "Mon Tue 18:00–06:00".
String describeSchedule(RuleSchedule s) {
  final days = s.days.isEmpty || s.days.length == 7
      ? ''
      : '${weekOrder.where(s.days.contains).map((d) => dayNames[d]).join(' ')} ';
  return s.from == s.to ? '${days}all day' : '$days${s.from}–${s.to}';
}

/// Picks days of the week and a time window.
class ScheduleEditor extends StatelessWidget {
  const ScheduleEditor({
    super.key,
    required this.schedule,
    required this.onChanged,
  });

  final RuleSchedule schedule;
  final ValueChanged<RuleSchedule> onChanged;

  Future<void> _pickTime(BuildContext context, bool from) async {
    final cur = from ? schedule.from : schedule.to;
    final picked = await showTimePicker(
      context: context,
      initialTime: TimeOfDay(
        hour: int.parse(cur.substring(0, 2)),
        minute: int.parse(cur.substring(3)),
      ),
    );
    if (picked == null) return;
    final s =
        '${picked.hour.toString().padLeft(2, '0')}:'
        '${picked.minute.toString().padLeft(2, '0')}';
    onChanged(
      RuleSchedule(
        days: schedule.days,
        from: from ? s : schedule.from,
        to: from ? schedule.to : s,
      ),
    );
  }

  void _toggleDay(int d, bool on) {
    final days = {...schedule.days};
    on ? days.add(d) : days.remove(d);
    onChanged(
      RuleSchedule(
        days: days.toList()..sort(),
        from: schedule.from,
        to: schedule.to,
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Wrap(
          spacing: 8,
          runSpacing: 4,
          children: [
            for (final d in weekOrder)
              FilterChip(
                label: Text(dayNames[d]),
                selected: schedule.days.contains(d),
                onSelected: (v) => _toggleDay(d, v),
              ),
          ],
        ),
        const SizedBox(height: 8),
        Wrap(
          spacing: 12,
          runSpacing: 8,
          children: [
            OutlinedButton.icon(
              onPressed: () => _pickTime(context, true),
              icon: const Icon(Icons.schedule),
              label: Text('From ${schedule.from}'),
            ),
            OutlinedButton.icon(
              onPressed: () => _pickTime(context, false),
              icon: const Icon(Icons.schedule),
              label: Text('To ${schedule.to}'),
            ),
          ],
        ),
        const SizedBox(height: 4),
        Text(
          [
            schedule.days.isEmpty
                ? 'Every day.'
                : 'On the days picked; a night window counts from the day '
                      'it starts.',
            if (schedule.from == schedule.to) 'The same times mean all day.',
            'Times are the server’s.',
          ].join(' '),
          style: theme.textTheme.bodySmall,
        ),
      ],
    );
  }
}
