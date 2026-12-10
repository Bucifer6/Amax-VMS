import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../state/board.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';

/// Doors from access control systems: who came and went, alarms at each
/// door with the video of its cameras, and unlocking for operators.
class DoorsPage extends StatefulWidget {
  const DoorsPage({
    super.key,
    required this.board,
    required this.user,
    required this.source,
    required this.actions,
    required this.wide,
  });

  final Board board;
  final User user;
  final DoorSource source;
  final VmsActions actions;
  final bool wide;

  @override
  State<DoorsPage> createState() => _DoorsPageState();
}

class _DoorsPageState extends State<DoorsPage> {
  List<Door>? _doors;
  String? _error;
  int? _selected;
  int _seen = 0;

  @override
  void initState() {
    super.initState();
    _seen = widget.board.doorsVersion;
    widget.board.addListener(_onBoard);
    _load();
  }

  @override
  void dispose() {
    widget.board.removeListener(_onBoard);
    super.dispose();
  }

  void _onBoard() {
    if (widget.board.doorsVersion != _seen) {
      _seen = widget.board.doorsVersion;
      _load();
    }
  }

  Future<void> _load() async {
    try {
      final doors = await widget.source.doors();
      if (!mounted) return;
      setState(() {
        _doors = doors;
        _error = null;
        if (_selected != null && !doors.any((d) => d.id == _selected)) {
          _selected = null;
        }
      });
    } catch (e) {
      if (mounted) setState(() => _error = _message(e));
    }
  }

  Door? _door(int id) => _doors?.where((d) => d.id == id).firstOrNull;

  Future<void> _unlock(Door d) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Unlock ${d.name}?'),
        content: const Text(
          'The access control system opens the door now. Your name is '
          'recorded with the event.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Unlock'),
          ),
        ],
      ),
    );
    if (ok != true || !mounted) return;
    final messenger = ScaffoldMessenger.of(context);
    try {
      await widget.source.unlockDoor(d.id);
      messenger.showSnackBar(SnackBar(content: Text('${d.name} unlocked.')));
      _load();
    } catch (e) {
      messenger.showSnackBar(
        SnackBar(content: Text('${d.name} not unlocked: ${_message(e)}')),
      );
    }
  }

  Future<void> _edit(Door d) async {
    final saved = await showDialog<Door>(
      context: context,
      builder: (_) => DoorDialog(
        door: d,
        cameras: widget.board.cameras,
        source: widget.source,
      ),
    );
    if (saved != null) _load();
  }

  Future<void> _remove(Door d) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Remove ${d.name}?'),
        content: const Text(
          'Its event history goes too. If the access control system sends '
          'another event for this door, it comes back without cameras.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Remove'),
          ),
        ],
      ),
    );
    if (ok != true || !mounted) return;
    try {
      await widget.source.deleteDoor(d.id);
      _load();
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text('Not removed: ${_message(e)}')));
      }
    }
  }

  Future<void> _systems() async {
    await showDialog<void>(
      context: context,
      builder: (_) => AccessSystemsDialog(source: widget.source),
    );
    _load();
  }

  void _open(Door? d) {
    if (widget.wide) {
      setState(() => _selected = d?.id);
      return;
    }
    Navigator.of(context).push(
      MaterialPageRoute<void>(
        builder: (_) => Scaffold(
          appBar: AppBar(title: Text(d?.name ?? 'All door events')),
          body: DoorEventLog(
            key: ValueKey(d?.id),
            board: widget.board,
            source: widget.source,
            actions: widget.actions,
            doors: _doors ?? const [],
            door: d,
          ),
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final doors = _doors;
    if (doors == null) {
      return _error == null
          ? const Center(child: CircularProgressIndicator())
          : EmptyState(
              icon: Icons.cloud_off,
              title: 'Cannot load doors',
              message: _error,
              action: OutlinedButton(
                onPressed: _load,
                child: const Text('Try again'),
              ),
            );
    }
    final admin = widget.user.isAdmin;
    if (doors.isEmpty) {
      return EmptyState(
        icon: Icons.door_front_door_outlined,
        title: 'No doors yet',
        message: admin
            ? 'Add your access control system to get a token for it. Doors '
                  'appear here when it sends its first events; then link '
                  'each door to the cameras that watch it.'
            : 'Doors appear here once an admin connects the access control '
                  'system and links its doors to your cameras.',
        action: admin
            ? FilledButton.icon(
                onPressed: _systems,
                icon: const Icon(Icons.add),
                label: const Text('Add access control system'),
              )
            : null,
      );
    }
    final list = ListView(
      padding: const EdgeInsets.symmetric(vertical: 8),
      children: [
        if (admin)
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
            child: Align(
              alignment: Alignment.centerLeft,
              child: OutlinedButton.icon(
                onPressed: _systems,
                icon: const Icon(Icons.settings_input_component),
                label: const Text('Access control systems'),
              ),
            ),
          ),
        ListTile(
          leading: const Icon(Icons.list_alt),
          title: const Text('All door events'),
          selected: widget.wide && _selected == null,
          onTap: () => _open(null),
        ),
        const Divider(height: 1),
        for (final d in doors)
          _DoorTile(
            door: d,
            selected: widget.wide && _selected == d.id,
            onTap: () => _open(d),
            onUnlock: widget.user.canAcknowledge && d.unlockSet
                ? () => _unlock(d)
                : null,
            onEdit: admin ? () => _edit(d) : null,
            onRemove: admin ? () => _remove(d) : null,
          ),
      ],
    );
    if (!widget.wide) return list;
    final door = _selected == null ? null : _door(_selected!);
    return Row(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        SizedBox(width: 380, child: list),
        const VerticalDivider(width: 1),
        Expanded(
          child: DoorEventLog(
            key: ValueKey(door?.id),
            board: widget.board,
            source: widget.source,
            actions: widget.actions,
            doors: doors,
            door: door,
          ),
        ),
      ],
    );
  }
}

class _DoorTile extends StatelessWidget {
  const _DoorTile({
    required this.door,
    required this.selected,
    required this.onTap,
    this.onUnlock,
    this.onEdit,
    this.onRemove,
  });

  final Door door;
  final bool selected;
  final VoidCallback onTap;
  final VoidCallback? onUnlock, onEdit, onRemove;

  @override
  Widget build(BuildContext context) {
    final colors = StateColors.read(context);
    final last = door.last;
    final alarm = last != null && last.isAlarm;
    return ListTile(
      selected: selected,
      onTap: onTap,
      leading: Icon(
        alarm ? Icons.sensor_door : Icons.door_front_door_outlined,
        color: alarm ? colors.alarm : null,
      ),
      title: Text(door.name),
      subtitle: Text(
        last == null
            ? 'No events yet'
            : [
                doorEventLabel(last.kind),
                if (last.person.isNotEmpty) last.person,
                formatWhen(context, last.at),
              ].join(' · '),
        maxLines: 2,
        overflow: TextOverflow.ellipsis,
      ),
      trailing: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (onUnlock != null)
            TextButton.icon(
              onPressed: onUnlock,
              icon: const Icon(Icons.lock_open),
              label: const Text('Unlock'),
            ),
          if (onEdit != null)
            PopupMenuButton<String>(
              tooltip: 'Door settings',
              onSelected: (v) => v == 'edit' ? onEdit!() : onRemove!(),
              itemBuilder: (_) => const [
                PopupMenuItem(value: 'edit', child: Text('Edit door')),
                PopupMenuItem(value: 'remove', child: Text('Remove door')),
              ],
            ),
        ],
      ),
    );
  }
}

/// The events of one door, or of every door, newest first, with a search
/// by person or card and playback from each event.
class DoorEventLog extends StatefulWidget {
  const DoorEventLog({
    super.key,
    required this.board,
    required this.source,
    required this.actions,
    required this.doors,
    this.door,
  });

  final Board board;
  final DoorSource source;
  final VmsActions actions;
  final List<Door> doors;
  final Door? door;

  @override
  State<DoorEventLog> createState() => _DoorEventLogState();
}

class _DoorEventLogState extends State<DoorEventLog> {
  final _person = TextEditingController();
  bool _alarmsOnly = false;
  List<DoorEvent>? _events;
  String? _error;
  bool _more = false, _busy = false;
  int _run = 0;
  int _seen = 0;
  static const _page = 100;

  @override
  void initState() {
    super.initState();
    _seen = widget.board.doorsVersion;
    widget.board.addListener(_onBoard);
    _load();
  }

  @override
  void dispose() {
    widget.board.removeListener(_onBoard);
    _person.dispose();
    super.dispose();
  }

  void _onBoard() {
    if (widget.board.doorsVersion != _seen) {
      _seen = widget.board.doorsVersion;
      _load();
    }
  }

  Future<void> _load({bool older = false}) async {
    final run = ++_run;
    setState(() => _busy = true);
    try {
      final got = await widget.source.doorEvents(
        doorId: widget.door?.id,
        kinds: _alarmsOnly ? doorAlarmEvents.toList() : const [],
        person: _person.text.trim(),
        before: older ? _events!.last.at : null,
        limit: _page,
      );
      if (!mounted || run != _run) return;
      setState(() {
        _events = older ? [..._events!, ...got] : got;
        _more = got.length == _page;
        _error = null;
      });
    } catch (e) {
      if (mounted && run == _run) setState(() => _error = _message(e));
    } finally {
      if (mounted && run == _run) setState(() => _busy = false);
    }
  }

  String _doorName(int id) =>
      widget.doors.where((d) => d.id == id).firstOrNull?.name ?? 'Door $id';

  @override
  Widget build(BuildContext context) {
    final events = _events;
    final colors = StateColors.read(context);
    final filters = Padding(
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 4),
      child: Wrap(
        spacing: 12,
        runSpacing: 8,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: [
          SizedBox(
            width: 280,
            child: TextField(
              controller: _person,
              decoration: const InputDecoration(
                labelText: 'Person or card',
                prefixIcon: Icon(Icons.search),
                border: OutlineInputBorder(),
                isDense: true,
              ),
              textInputAction: TextInputAction.search,
              onSubmitted: (_) => _load(),
            ),
          ),
          FilterChip(
            label: const Text('Alarms only'),
            selected: _alarmsOnly,
            onSelected: (v) {
              setState(() => _alarmsOnly = v);
              _load();
            },
          ),
          if (_busy)
            const SizedBox.square(
              dimension: 20,
              child: CircularProgressIndicator(strokeWidth: 2),
            ),
        ],
      ),
    );
    Widget body;
    if (events == null) {
      body = _error == null
          ? const Center(child: CircularProgressIndicator())
          : EmptyState(
              icon: Icons.cloud_off,
              title: 'Cannot load door events',
              message: _error,
              action: OutlinedButton(
                onPressed: _load,
                child: const Text('Try again'),
              ),
            );
    } else if (events.isEmpty) {
      body = const EmptyState(
        icon: Icons.event_busy,
        title: 'No door events',
        message:
            'Nothing matches. Events arrive as the access control '
            'system sends them.',
      );
    } else {
      body = ListView.builder(
        itemCount: events.length + (_more ? 1 : 0),
        itemBuilder: (context, i) {
          if (i == events.length) {
            return Padding(
              padding: const EdgeInsets.all(16),
              child: Center(
                child: OutlinedButton(
                  onPressed: _busy ? null : () => _load(older: true),
                  child: const Text('Load older events'),
                ),
              ),
            );
          }
          final e = events[i];
          final door =
              widget.door ??
              widget.doors.where((d) => d.id == e.doorId).firstOrNull;
          final tile = door?.cameras
              .map(widget.board.tile)
              .whereType<CameraTile>()
              .firstOrNull;
          final stream = tile == null
              ? null
              : widget.board.media.fullStream(tile.camera.id);
          return ListTile(
            leading: Icon(
              e.isAlarm ? Icons.warning_amber : _icon(e.kind),
              color: e.isAlarm ? colors.alarm : null,
            ),
            title: Text(
              widget.door == null
                  ? '${doorEventLabel(e.kind)} · ${_doorName(e.doorId)}'
                  : doorEventLabel(e.kind),
            ),
            subtitle: Text(
              [
                if (e.person.isNotEmpty) e.person,
                if (e.credential.isNotEmpty) 'card ${e.credential}',
                formatWhen(context, e.at),
              ].join(' · '),
            ),
            trailing:
                tile != null &&
                    stream != null &&
                    widget.actions.recordings != null
                ? TextButton.icon(
                    onPressed: () => widget.actions.recordings!(
                      context,
                      tile.camera,
                      stream,
                      at: e.at.subtract(const Duration(seconds: 5)),
                    ),
                    icon: const Icon(Icons.play_arrow),
                    label: Text('Play ${tile.name}'),
                  )
                : null,
          );
        },
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        filters,
        Expanded(child: body),
      ],
    );
  }

  static IconData _icon(String kind) => switch (kind) {
    'granted' => Icons.how_to_reg,
    'opened' => Icons.meeting_room,
    'closed' => Icons.door_front_door,
    'unlocked' => Icons.lock_open,
    _ => Icons.event,
  };
}

/// Changes a door's name, cameras and unlock address (admins).
class DoorDialog extends StatefulWidget {
  const DoorDialog({
    super.key,
    required this.door,
    required this.cameras,
    required this.source,
  });

  final Door door;
  final List<Camera> cameras;
  final DoorSource source;

  @override
  State<DoorDialog> createState() => _DoorDialogState();
}

class _DoorDialogState extends State<DoorDialog> {
  late final _name = TextEditingController(text: widget.door.name);
  final _unlock = TextEditingController();
  late final Set<int> _cams = {...widget.door.cameras};
  bool _clearUnlock = false, _busy = false;
  String? _error;

  @override
  void dispose() {
    _name.dispose();
    _unlock.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    setState(() {
      _busy = true;
      _error = null;
    });
    final url = _unlock.text.trim();
    try {
      final d = await widget.source.updateDoor(
        widget.door.id,
        name: _name.text.trim(),
        cameras: _cams.toList()..sort(),
        unlockUrl: _clearUnlock ? '' : (url.isEmpty ? null : url),
      );
      if (mounted) Navigator.pop(context, d);
    } catch (e) {
      if (mounted) {
        setState(() {
          _busy = false;
          _error = _message(e);
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return AlertDialog(
      title: const Text('Edit door'),
      content: SizedBox(
        width: 480,
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                'Door ${widget.door.externalId} in the access control system',
                style: theme.textTheme.bodySmall,
              ),
              const SizedBox(height: 12),
              TextField(
                controller: _name,
                decoration: const InputDecoration(
                  labelText: 'Name',
                  border: OutlineInputBorder(),
                ),
              ),
              const SizedBox(height: 16),
              Text('Cameras that watch it', style: theme.textTheme.titleSmall),
              Text(
                'Alarms at the door show on these cameras, and its events '
                'play their recordings.',
                style: theme.textTheme.bodySmall,
              ),
              if (widget.cameras.isEmpty)
                const Padding(
                  padding: EdgeInsets.symmetric(vertical: 8),
                  child: Text('No cameras yet.'),
                ),
              for (final c in widget.cameras)
                CheckboxListTile(
                  contentPadding: EdgeInsets.zero,
                  value: _cams.contains(c.id),
                  title: Text(c.name.isEmpty ? 'Camera ${c.id}' : c.name),
                  subtitle: c.group.isEmpty ? null : Text(c.group),
                  onChanged: (v) => setState(
                    () => v == true ? _cams.add(c.id) : _cams.remove(c.id),
                  ),
                ),
              const SizedBox(height: 16),
              Text('Unlock from the app', style: theme.textTheme.titleSmall),
              Text(
                'An address the server calls with POST to open the door, '
                'from your access control system\'s API. It is kept '
                'encrypted and never shown again.',
                style: theme.textTheme.bodySmall,
              ),
              const SizedBox(height: 8),
              TextField(
                controller: _unlock,
                enabled: !_clearUnlock,
                decoration: InputDecoration(
                  labelText: 'Unlock address',
                  hintText: widget.door.unlockSet
                      ? 'Leave empty to keep the saved address'
                      : 'https://acs.example/api/doors/1/open',
                  border: const OutlineInputBorder(),
                ),
                keyboardType: TextInputType.url,
              ),
              if (widget.door.unlockSet)
                CheckboxListTile(
                  contentPadding: EdgeInsets.zero,
                  value: _clearUnlock,
                  title: const Text('Remove the unlock address'),
                  onChanged: (v) => setState(() => _clearUnlock = v ?? false),
                ),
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
          child: const Text('Save'),
        ),
      ],
    );
  }
}

/// Adds and removes access control systems, and shows each new token once.
class AccessSystemsDialog extends StatefulWidget {
  const AccessSystemsDialog({super.key, required this.source});

  final DoorSource source;

  @override
  State<AccessSystemsDialog> createState() => _AccessSystemsDialogState();
}

class _AccessSystemsDialogState extends State<AccessSystemsDialog> {
  final _name = TextEditingController();
  List<AccessSystem>? _systems;
  String? _error;

  /// The token just made, shown until the dialog closes.
  AccessSystem? _token;

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void dispose() {
    _name.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    try {
      final list = await widget.source.accessSystems();
      if (mounted) setState(() => _systems = list);
    } catch (e) {
      if (mounted) setState(() => _error = _message(e));
    }
  }

  Future<void> _do(Future<AccessSystem?> Function() f) async {
    setState(() => _error = null);
    try {
      final got = await f();
      if (!mounted) return;
      setState(() => _token = got);
      _load();
    } catch (e) {
      if (mounted) setState(() => _error = _message(e));
    }
  }

  Future<bool> _confirm(String title, String message, String action) async =>
      await showDialog<bool>(
        context: context,
        builder: (context) => AlertDialog(
          title: Text(title),
          content: Text(message),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(context, false),
              child: const Text('Cancel'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(context, true),
              child: Text(action),
            ),
          ],
        ),
      ) ==
      true;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final systems = _systems;
    final token = _token;
    return AlertDialog(
      title: const Text('Access control systems'),
      content: SizedBox(
        width: 520,
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                'Each system sends its door events to this server with its '
                'own token: POST /api/v1/access/events with the header '
                '"Authorization: Bearer <token>" and a body such as '
                '{"door": "12", "door_name": "Front door", "event": '
                '"granted", "person": "Jane Smith"}. Events: granted, '
                'denied, forced, held, opened, closed.',
                style: theme.textTheme.bodySmall,
              ),
              if (token != null) ...[
                const SizedBox(height: 16),
                Card(
                  child: Padding(
                    padding: const EdgeInsets.all(12),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        Text(
                          'Token for ${token.name}. Copy it now: it is not '
                          'shown again.',
                          style: theme.textTheme.titleSmall,
                        ),
                        const SizedBox(height: 8),
                        SelectableText(
                          token.token,
                          style: const TextStyle(fontFamily: 'monospace'),
                        ),
                        Align(
                          alignment: Alignment.centerLeft,
                          child: TextButton.icon(
                            onPressed: () => Clipboard.setData(
                              ClipboardData(text: token.token),
                            ),
                            icon: const Icon(Icons.copy),
                            label: const Text('Copy token'),
                          ),
                        ),
                      ],
                    ),
                  ),
                ),
              ],
              const SizedBox(height: 12),
              if (systems == null && _error == null)
                const Center(child: CircularProgressIndicator()),
              for (final s in systems ?? const <AccessSystem>[])
                ListTile(
                  contentPadding: EdgeInsets.zero,
                  leading: const Icon(Icons.settings_input_component),
                  title: Text(s.name),
                  subtitle: Text(
                    s.lastSeen == null
                        ? 'Has not sent anything yet'
                        : 'Last event ${formatWhen(context, s.lastSeen!)}',
                  ),
                  trailing: PopupMenuButton<String>(
                    tooltip: 'System settings',
                    onSelected: (v) async {
                      if (v == 'token' &&
                          await _confirm(
                            'New token for ${s.name}?',
                            'The old token stops working at once. Put the '
                                'new one in the access control system.',
                            'Make new token',
                          )) {
                        _do(() => widget.source.newAccessToken(s.id));
                      } else if (v == 'remove' &&
                          await _confirm(
                            'Remove ${s.name}?',
                            'Its doors and their event history go too.',
                            'Remove',
                          )) {
                        _do(() async {
                          await widget.source.deleteAccessSystem(s.id);
                          return null;
                        });
                      }
                    },
                    itemBuilder: (_) => const [
                      PopupMenuItem(value: 'token', child: Text('New token')),
                      PopupMenuItem(value: 'remove', child: Text('Remove')),
                    ],
                  ),
                ),
              const SizedBox(height: 8),
              Row(
                children: [
                  Expanded(
                    child: TextField(
                      controller: _name,
                      decoration: const InputDecoration(
                        labelText: 'New system name',
                        hintText: 'Main building ACS',
                        border: OutlineInputBorder(),
                        isDense: true,
                      ),
                    ),
                  ),
                  const SizedBox(width: 8),
                  OutlinedButton(
                    onPressed: () => _do(() async {
                      final s = await widget.source.addAccessSystem(
                        _name.text.trim(),
                      );
                      _name.clear();
                      return s;
                    }),
                    child: const Text('Add'),
                  ),
                ],
              ),
              if (_error != null) ...[
                const SizedBox(height: 12),
                Text(_error!, style: TextStyle(color: theme.colorScheme.error)),
              ],
            ],
          ),
        ),
      ),
      actions: [
        FilledButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Done'),
        ),
      ],
    );
  }
}

String _message(Object e) => e is ApiException ? e.message : '$e';
