import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:path_provider/path_provider.dart';

import '../api/client.dart';
import '../api/models.dart';
import 'file_dialogs.dart';
import 'priority.dart';
import 'widgets.dart';

/// "#12 Break-in at the yard".
String incidentName(Incident i) => '#${i.id} ${i.title}';

/// "No items", "1 item", "5 items".
String incidentItemCount(int n) => switch (n) {
  0 => 'No items',
  1 => '1 item',
  _ => '$n items',
};

/// The icon and word for an incident's status, so it reads without
/// colour.
(IconData, String) incidentStatus(Incident i) =>
    i.isOpen ? (Icons.folder_open, 'Open') : (Icons.task_alt, 'Closed');

final _control = RegExp(r'[\x00-\x1f\x7f]');

/// What is wrong with a title, as the server checks it, or null.
String? incidentTitleProblem(String title) {
  final t = title.trim();
  if (t.isEmpty) return 'Give the incident a title.';
  if (t.runes.length > incidentTitleMax) {
    return 'Keep the title to $incidentTitleMax characters.';
  }
  if (_control.hasMatch(t)) return 'Keep the title on one line.';
  return null;
}

/// What is wrong with a text of 1 to [max] characters, or null.
String? _textProblem(String text, int max, String empty) {
  final t = text.trim();
  if (t.isEmpty) return empty;
  if (t.runes.length > max) return 'Keep it to $max characters.';
  return null;
}

/// A new incident's or an edited one's title, priority, summary and owner.
typedef IncidentDraft = ({
  String title,
  int priority,
  String summary,
  String owner,
});

/// Opens a new incident, or edits one: its title, priority and summary,
/// and for an existing one who owns it. [onSave] does the work, so the
/// server's answer shows in the dialog; it closes with the saved
/// incident.
class IncidentDialog extends StatefulWidget {
  const IncidentDialog({
    super.key,
    required this.onSave,
    this.incident,
    this.title = '',
    this.priority = 2,
    this.about = '',
  });

  /// The incident to edit; null opens a new one.
  final Incident? incident;
  final Future<Incident> Function(IncidentDraft draft) onSave;

  /// The title and priority a new incident starts with.
  final String title;
  final int priority;

  /// What a new incident starts with, such as "It starts with the
  /// alarm Tampering on Yard."
  final String about;

  @override
  State<IncidentDialog> createState() => _IncidentDialogState();
}

class _IncidentDialogState extends State<IncidentDialog> {
  late final _title = TextEditingController(
    text: widget.incident?.title ?? widget.title,
  );
  late final _summary = TextEditingController(
    text: widget.incident?.summary ?? '',
  );
  late final _owner = TextEditingController(text: widget.incident?.owner ?? '');
  late int _priority = (widget.incident?.priority ?? widget.priority).clamp(
    1,
    4,
  );
  String? _titleProblem, _ownerProblem, _error;
  bool _busy = false;

  @override
  void dispose() {
    _title.dispose();
    _summary.dispose();
    _owner.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    final editing = widget.incident != null;
    setState(() {
      _titleProblem = incidentTitleProblem(_title.text);
      _ownerProblem = editing && _owner.text.trim().isEmpty
          ? 'Choose who owns the incident.'
          : null;
      _error = null;
    });
    if (_titleProblem != null || _ownerProblem != null) return;
    setState(() => _busy = true);
    try {
      final saved = await widget.onSave((
        title: _title.text.trim(),
        priority: _priority,
        summary: _summary.text.trim(),
        owner: _owner.text.trim(),
      ));
      if (mounted) Navigator.pop(context, saved);
    } catch (e) {
      if (mounted) {
        setState(() {
          _busy = false;
          _error = errorText(e);
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final editing = widget.incident != null;
    final theme = Theme.of(context);
    return AlertDialog(
      title: Text(editing ? 'Edit incident' : 'New incident'),
      content: SizedBox(
        width: 480,
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              if (widget.about.isNotEmpty) ...[
                Text(widget.about),
                const SizedBox(height: 12),
              ],
              TextField(
                key: const Key('incident-title'),
                controller: _title,
                autofocus: !editing,
                maxLength: incidentTitleMax,
                enabled: !_busy,
                textInputAction: TextInputAction.next,
                decoration: InputDecoration(
                  labelText: 'Title',
                  hintText: 'What happened, such as "Break-in at the yard"',
                  errorText: _titleProblem,
                ),
              ),
              const SizedBox(height: 8),
              Text('Priority', style: theme.textTheme.labelLarge),
              const SizedBox(height: 6),
              // Chips wrap onto a second line in a narrow dialog.
              Wrap(
                spacing: 8,
                runSpacing: 4,
                children: [
                  for (final p in const [1, 2, 3, 4])
                    ChoiceChip(
                      avatar: Icon(priorityIcon(p), size: 16),
                      label: Text(priorityLabel(p)),
                      showCheckmark: false,
                      selected: _priority == p,
                      onSelected: _busy
                          ? null
                          : (_) => setState(() => _priority = p),
                    ),
                ],
              ),
              const SizedBox(height: 16),
              TextField(
                key: const Key('incident-summary'),
                controller: _summary,
                enabled: !_busy,
                minLines: 2,
                maxLines: 6,
                maxLength: incidentSummaryMax,
                decoration: const InputDecoration(
                  labelText: 'Summary (optional)',
                  hintText: 'What is known so far, and what is being done',
                  alignLabelWithHint: true,
                ),
              ),
              if (editing) ...[
                const SizedBox(height: 8),
                TextField(
                  key: const Key('incident-owner'),
                  controller: _owner,
                  enabled: !_busy,
                  decoration: InputDecoration(
                    labelText: 'Owner',
                    helperText:
                        'The username of the operator or admin in charge.',
                    errorText: _ownerProblem,
                  ),
                  onSubmitted: (_) => _save(),
                ),
              ],
              if (_error != null) ...[
                const SizedBox(height: 12),
                Text(_error!, style: TextStyle(color: theme.colorScheme.error)),
              ],
            ],
          ),
        ),
      ),
      actions: [
        TextButton(
          onPressed: _busy ? null : () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          onPressed: _busy ? null : _save,
          child: Text(
            _busy
                ? 'Saving...'
                : editing
                ? 'Save'
                : 'Open incident',
          ),
        ),
      ],
    );
  }
}

/// Asks for a text of 1 to [max] characters, such as a note or how an
/// incident ended, and closes with what [onSave] returned once it worked.
class IncidentTextDialog<T> extends StatefulWidget {
  const IncidentTextDialog({
    super.key,
    required this.title,
    required this.label,
    required this.button,
    required this.empty,
    required this.onSave,
    this.max = incidentNoteMax,
    this.message = '',
    this.hint = '',
    this.text = '',
  });

  final String title, label, button;

  /// What to say when nothing was written.
  final String empty;
  final String message, hint, text;
  final int max;
  final Future<T> Function(String text) onSave;

  @override
  State<IncidentTextDialog<T>> createState() => _IncidentTextDialogState<T>();
}

class _IncidentTextDialogState<T> extends State<IncidentTextDialog<T>> {
  late final _text = TextEditingController(text: widget.text);
  String? _problem;
  bool _busy = false;

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    final problem = _textProblem(_text.text, widget.max, widget.empty);
    setState(() => _problem = problem);
    if (problem != null) return;
    setState(() => _busy = true);
    try {
      final saved = await widget.onSave(_text.text.trim());
      if (mounted) Navigator.pop(context, saved);
    } catch (e) {
      if (mounted) {
        setState(() {
          _busy = false;
          _problem = errorText(e);
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: Text(widget.title),
    content: SizedBox(
      width: 440,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (widget.message.isNotEmpty) ...[
            Text(widget.message),
            const SizedBox(height: 12),
          ],
          TextField(
            controller: _text,
            autofocus: true,
            enabled: !_busy,
            minLines: 3,
            maxLines: 8,
            maxLength: widget.max,
            decoration: InputDecoration(
              labelText: widget.label,
              hintText: widget.hint.isEmpty ? null : widget.hint,
              alignLabelWithHint: true,
              errorText: _problem,
              errorMaxLines: 3,
            ),
          ),
        ],
      ),
    ),
    actions: [
      TextButton(
        onPressed: _busy ? null : () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(
        onPressed: _busy ? null : _save,
        child: Text(_busy ? 'Saving...' : widget.button),
      ),
    ],
  );
}

/// Writes a note in an incident; closes with the new item.
Future<IncidentItem?> addIncidentNote(
  BuildContext context,
  IncidentSource source,
  Incident incident,
) => showDialog<IncidentItem>(
  context: context,
  builder: (_) => IncidentTextDialog<IncidentItem>(
    title: 'Add note',
    label: 'Note',
    hint: 'What happened, or what was done',
    button: 'Add note',
    empty: 'Write the note first.',
    onSave: (text) =>
        source.addIncidentItem(incident.id, NewIncidentItem.note(text)),
  ),
);

/// Closes an incident, asking how it ended; closes with the closed
/// incident.
Future<Incident?> closeIncident(
  BuildContext context,
  IncidentSource source,
  Incident incident,
) => showDialog<Incident>(
  context: context,
  builder: (_) => IncidentTextDialog<Incident>(
    title: 'Close ${incidentName(incident)}?',
    message:
        'Say how it ended. The outcome goes in the incident and its report. '
        'It can be opened again later.',
    label: 'Outcome',
    hint: 'Such as "Police arrested two people. Fence repaired."',
    button: 'Close incident',
    empty: 'Say how the incident ended.',
    max: incidentOutcomeMax,
    text: incident.outcome,
    onSave: (outcome) =>
        source.updateIncident(incident.id, status: 'closed', outcome: outcome),
  ),
);

/// Opens a new incident; closes with it. With [alarmIds] it starts with
/// those alarms.
Future<Incident?> newIncident(
  BuildContext context,
  IncidentSource source, {
  String title = '',
  int priority = 2,
  List<int> alarmIds = const [],
  String about = '',
}) => showDialog<Incident>(
  context: context,
  builder: (_) => IncidentDialog(
    title: title,
    priority: priority,
    about: about,
    onSave: (d) => source.createIncident(
      title: d.title,
      priority: d.priority,
      summary: d.summary,
      alarmIds: alarmIds,
    ),
  ),
);

/// What adding something to an incident came to: the incident, whether
/// it was opened for it, and why the thing could not be added to a new
/// incident (null when it was).
typedef IncidentAdded = ({Incident incident, bool opened, String? problem});

/// Adds [item] to an open incident the person picks, or to a new one,
/// and says how it went. [what] names it in messages ("the alarm");
/// a new incident starts with [title] and [priority]. [onOpen] adds an
/// Open button to the message.
Future<IncidentAdded?> addToIncident(
  BuildContext context, {
  required IncidentSource source,
  required NewIncidentItem item,
  String what = '',
  String title = '',
  int priority = 2,
  ValueChanged<int>? onOpen,
}) async {
  final name = what.isEmpty ? item.name : what;
  final messenger = ScaffoldMessenger.of(context);
  final got = await showDialog<IncidentAdded>(
    context: context,
    builder: (_) => AddToIncidentDialog(
      source: source,
      item: item,
      what: name,
      title: title,
      priority: priority,
    ),
  );
  if (got == null) return null;
  final i = got.incident;
  final text = got.problem != null
      ? 'Opened incident #${i.id}, but $name was not added: ${got.problem}'
      : got.opened
      ? 'Opened incident #${i.id} with $name.'
      : 'Added $name to incident #${i.id}.';
  messenger
    ..hideCurrentSnackBar()
    ..showSnackBar(
      SnackBar(
        content: Text(text),
        showCloseIcon: true,
        action: onOpen == null
            ? null
            : SnackBarAction(label: 'Open', onPressed: () => onOpen(i.id)),
      ),
    );
  return got;
}

/// Picks an open incident to add [item] to, or opens a new one for it.
/// It adds it itself, so the server's answer shows here, such as when the
/// incident already holds it; it closes with what was done.
class AddToIncidentDialog extends StatefulWidget {
  const AddToIncidentDialog({
    super.key,
    required this.source,
    required this.item,
    required this.what,
    this.title = '',
    this.priority = 2,
  });

  final IncidentSource source;
  final NewIncidentItem item;

  /// What is added, for messages: "the alarm".
  final String what;

  /// The title and priority a new incident starts with.
  final String title;
  final int priority;

  @override
  State<AddToIncidentDialog> createState() => _AddToIncidentDialogState();
}

class _AddToIncidentDialogState extends State<AddToIncidentDialog> {
  final _query = TextEditingController();
  List<Incident>? _open;
  String? _loadError, _error;
  bool _missing = false;

  /// The incident being added to, while the server answers.
  int? _adding;
  int _run = 0;

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void dispose() {
    _query.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    final run = ++_run;
    setState(() {
      _loadError = null;
      _missing = false;
    });
    try {
      final list = await widget.source.incidents(
        status: 'open',
        query: _query.text,
        limit: 100,
      );
      if (mounted && run == _run) setState(() => _open = list);
    } catch (e) {
      if (!mounted || run != _run) return;
      setState(() {
        _open = null;
        _missing = incidentsMissing(e);
        _loadError = errorText(e);
      });
    }
  }

  Future<void> _addTo(Incident i) async {
    setState(() {
      _adding = i.id;
      _error = null;
    });
    try {
      await widget.source.addIncidentItem(i.id, widget.item);
      if (mounted) {
        Navigator.pop<IncidentAdded>(context, (
          incident: i,
          opened: false,
          problem: null,
        ));
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _adding = null;
          _error = 'Not added to #${i.id}: ${errorText(e)}';
        });
      }
    }
  }

  Future<void> _openNew() async {
    final item = widget.item;
    final alarm = item.type == IncidentItemType.alarm;
    String? problem;
    final made = await newIncident(
      context,
      widget.source,
      title: widget.title,
      priority: widget.priority,
      // An alarm goes in as the incident is opened; anything else is
      // added once it is open.
      alarmIds: alarm ? [item.refId] : const [],
      about: 'It starts with ${widget.what}.',
    );
    if (made == null || !mounted) return;
    if (!alarm) {
      try {
        await widget.source.addIncidentItem(made.id, item);
      } catch (e) {
        problem = errorText(e);
      }
    }
    if (mounted) {
      Navigator.pop<IncidentAdded>(context, (
        incident: made,
        opened: true,
        problem: problem,
      ));
    }
  }

  Widget _list(BuildContext context) {
    final open = _open;
    if (open == null) {
      if (_loadError == null) {
        return const Padding(
          padding: EdgeInsets.all(24),
          child: Center(child: CircularProgressIndicator()),
        );
      }
      return EmptyState(
        icon: _missing ? Icons.folder_off_outlined : Icons.cloud_off,
        title: _missing
            ? 'This server has no incidents'
            : 'Cannot load incidents',
        message: _missing
            ? 'Incidents need Amax VMS server 0.19 or later.'
            : _loadError,
        action: _missing
            ? null
            : OutlinedButton(onPressed: _load, child: const Text('Try again')),
      );
    }
    if (open.isEmpty) {
      return Padding(
        padding: const EdgeInsets.all(24),
        child: Text(
          _query.text.trim().isEmpty
              ? 'No incidents are open. Open a new one for ${widget.what}.'
              : 'No open incident matches. Try other words or the '
                    'incident number.',
          textAlign: TextAlign.center,
        ),
      );
    }
    return ListView(
      shrinkWrap: true,
      children: [
        for (final i in open)
          ListTile(
            enabled: _adding == null,
            leading: _adding == i.id
                ? const SizedBox.square(
                    dimension: 24,
                    child: CircularProgressIndicator(strokeWidth: 2),
                  )
                : const Icon(Icons.folder_shared_outlined),
            title: Text(incidentName(i)),
            subtitle: Padding(
              padding: const EdgeInsets.only(top: 4),
              child: Wrap(
                spacing: 8,
                runSpacing: 4,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  PriorityBadge(i.priority, dense: true),
                  Text(
                    [
                      if (i.owner.isNotEmpty) i.owner,
                      incidentItemCount(i.itemCount),
                      'changed ${formatWhen(context, i.updated)}',
                    ].join(' · '),
                  ),
                ],
              ),
            ),
            onTap: () => _addTo(i),
          ),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return AlertDialog(
      title: const Text('Add to incident'),
      content: SizedBox(
        width: 480,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              'Pick an open incident for ${widget.what}, or open a new one.',
            ),
            const SizedBox(height: 12),
            if (!_missing)
              TextField(
                controller: _query,
                textInputAction: TextInputAction.search,
                decoration: const InputDecoration(
                  prefixIcon: Icon(Icons.search),
                  labelText: 'Find an incident',
                  hintText: 'Words from its title, or its number',
                ),
                onSubmitted: (_) => _load(),
              ),
            const SizedBox(height: 8),
            Flexible(child: _list(context)),
            if (_error != null) ...[
              const SizedBox(height: 8),
              Text(_error!, style: TextStyle(color: theme.colorScheme.error)),
            ],
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: _adding != null ? null : () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        if (!_missing)
          FilledButton.tonalIcon(
            onPressed: _adding != null ? null : _openNew,
            icon: const Icon(Icons.create_new_folder_outlined),
            label: const Text('New incident'),
          ),
      ],
    );
  }
}

/// Where an incident's report went.
typedef ReportSaver = Future<String?> Function(IncidentReport report);

/// Saves a report where the person picks, or on phones and tablets into
/// the app's documents, as clips are. Returns the path, or null when the
/// person cancelled.
Future<String?> saveIncidentReport(IncidentReport report) async {
  String? path;
  if (Platform.isAndroid || Platform.isIOS) {
    final dir = await getApplicationDocumentsDirectory();
    path = '${dir.path}/${report.fileName}';
  } else {
    final loc = await getSaveLocation(
      suggestedName: report.fileName,
      acceptedTypeGroups: const [
        XTypeGroup(label: 'Web page', extensions: ['html', 'htm']),
      ],
    );
    path = loc?.path;
  }
  if (path == null) return null;
  await File(path).writeAsBytes(report.html, flush: true);
  return path;
}
