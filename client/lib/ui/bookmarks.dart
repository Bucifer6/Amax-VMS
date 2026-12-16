import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../state/timeline.dart';
import 'theme.dart';
import 'widgets.dart';

/// Asks for a bookmark's note. Returns the note, or null if cancelled.
class BookmarkNoteDialog extends StatefulWidget {
  const BookmarkNoteDialog({super.key, required this.when});

  /// Describes what is being marked, such as "14:02:10" or a range.
  final String when;

  @override
  State<BookmarkNoteDialog> createState() => _BookmarkNoteDialogState();
}

class _BookmarkNoteDialogState extends State<BookmarkNoteDialog> {
  final _note = TextEditingController();

  @override
  void dispose() {
    _note.dispose();
    super.dispose();
  }

  void _save() {
    final text = _note.text.trim();
    if (text.isNotEmpty) Navigator.pop(context, text);
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: const Text('Add bookmark'),
    content: SizedBox(
      width: 400,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text('At ${widget.when}'),
          const SizedBox(height: 12),
          TextField(
            controller: _note,
            autofocus: true,
            maxLength: 500,
            minLines: 1,
            maxLines: 4,
            style: AmaxType.field,
            decoration: const InputDecoration(
              labelText: 'Note',
              hintText: 'What happened, such as "Van at the gate"',
            ),
            onChanged: (_) => setState(() {}),
            onSubmitted: (_) => _save(),
          ),
        ],
      ),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(
        onPressed: _note.text.trim().isEmpty ? null : _save,
        child: const Text('Save bookmark'),
      ),
    ],
  );
}

/// Asks before a bookmark is removed.
/// Times are read on [zone]'s clock, as the timeline reads them.
Future<bool> confirmRemoveBookmark(
  BuildContext context,
  Bookmark b, {
  ClockZone zone = ClockZone.local,
}) async =>
    await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Remove this bookmark?'),
        content: Text(
          '"${b.note}" at ${clock(b.start, zone: zone)} will be removed.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Keep bookmark'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Remove bookmark'),
          ),
        ],
      ),
    ) ??
    false;

/// When a bookmark is, as text: "14:02:10" or "14:02:10 to 14:03:00 (50 s)",
/// on [zone]'s clock.
String bookmarkWhen(
  DateTime start,
  DateTime? end, {
  ClockZone zone = ClockZone.local,
}) => end == null
    ? clock(start, zone: zone)
    : '${clock(start, zone: zone)} to ${clock(end, zone: zone)} '
          '(${formatLength(end.difference(start))})';

/// A day's bookmarks, oldest first. Tapping one plays from it.
class BookmarkList extends StatelessWidget {
  const BookmarkList({
    super.key,
    required this.bookmarks,
    required this.onOpen,
    this.canRemove,
    this.onRemove,
    this.onAddToIncident,
    this.zone = ClockZone.local,
  });

  final List<Bookmark> bookmarks;

  /// The clock the times are read on: the server's, as on the timeline.
  final ClockZone zone;
  final ValueChanged<Bookmark> onOpen;

  /// Adds a bookmark to an incident; null leaves the button out.
  final ValueChanged<Bookmark>? onAddToIncident;

  /// Whether the user may remove a bookmark; null lets nobody.
  final bool Function(Bookmark)? canRemove;
  final ValueChanged<Bookmark>? onRemove;

  Widget? _buttons(Bookmark b) {
    final buttons = [
      if (onAddToIncident != null)
        IconButton(
          tooltip: 'Add to incident',
          icon: const Icon(Icons.create_new_folder_outlined),
          onPressed: () => onAddToIncident!(b),
        ),
      if (onRemove != null && (canRemove?.call(b) ?? false))
        IconButton(
          tooltip: 'Remove bookmark',
          icon: const Icon(Icons.delete_outline),
          onPressed: () => onRemove!(b),
        ),
    ];
    if (buttons.length < 2) return buttons.firstOrNull;
    return Row(mainAxisSize: MainAxisSize.min, children: buttons);
  }

  @override
  Widget build(BuildContext context) {
    if (bookmarks.isEmpty) {
      return const Padding(
        padding: EdgeInsets.all(24),
        child: Text('No bookmarks on this day.', textAlign: TextAlign.center),
      );
    }
    final sorted = [...bookmarks]..sort((a, b) => a.start.compareTo(b.start));
    return ListView(
      shrinkWrap: true,
      children: [
        for (final b in sorted)
          ListTile(
            leading: const Icon(Icons.bookmark),
            title: Text(b.note),
            subtitle: Text(
              [
                bookmarkWhen(b.start, b.end, zone: zone),
                if (b.by.isNotEmpty) b.by,
              ].join(' · '),
            ),
            onTap: () => onOpen(b),
            trailing: _buttons(b),
          ),
      ],
    );
  }
}
