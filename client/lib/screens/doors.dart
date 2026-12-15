import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/fleet.dart' show isHomeId;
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
        // Doors belong to the home server, which knows only its own cameras.
        cameras: [
          for (final c in widget.board.cameras)
            if (isHomeId(c.id)) c,
        ],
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
            onUnlock: widget.user.canAcknowledge && d.canOpen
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

  /// How often a new system that sends its events must send something.
  final _silent = TextEditingController();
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
    _silent.dispose();
    super.dispose();
  }

  /// Whether the server can expect messages from systems that send their
  /// events. Servers before the check leave it out of every system; with
  /// none to tell by, the field shows and an older server ignores it.
  bool get _watchesSilence {
    final list = _systems ?? const <AccessSystem>[];
    return list.isEmpty || list.any((s) => s.watchesSilence);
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
    final heartbeat = _watchesSilence
        ? ' Between events, a system can send {"heartbeat": true} to say it '
              'is still there.'
        : '';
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
                'The server can connect to 2N intercoms and access units, '
                'Paxton Net2 and Avigilon ACM with an integration user made '
                'on the system: it finds their doors, follows their events '
                'and opens doors for operators. Other systems send their '
                'door events to this server with their own token: POST /api/v1/access/events with the header '
                '"Authorization: Bearer <token>" and a body such as '
                '{"door": "12", "door_name": "Front door", "event": '
                '"granted", "person": "Jane Smith"}. Events: granted, '
                'denied, forced, held, opened, closed.$heartbeat',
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
                  leading: Icon(
                    s.connected ? Icons.lan : Icons.settings_input_component,
                    color: !s.connected
                        ? null
                        : s.status?.connected == true
                        ? theme.colorScheme.primary
                        : theme.colorScheme.error,
                  ),
                  title: Text(s.name),
                  subtitle: Text(_systemLine(context, s)),
                  isThreeLine: s.connected,
                  trailing: PopupMenuButton<String>(
                    tooltip: 'System settings',
                    onSelected: (v) async {
                      if (v == 'change') {
                        final saved = await showDialog<bool>(
                          context: context,
                          builder: (_) => PushSystemDialog(
                            source: widget.source,
                            system: s,
                          ),
                        );
                        if (saved == true) _load();
                      } else if (v == 'edit') {
                        final saved = await showDialog<bool>(
                          context: context,
                          builder: (_) => ConnectSystemDialog(
                            source: widget.source,
                            system: s,
                          ),
                        );
                        if (saved == true) _load();
                      } else if (v == 'toggle') {
                        _do(() async {
                          await widget.source.updateAccessSystem(
                            s.id,
                            disabled: !s.disabled,
                          );
                          return null;
                        });
                      } else if (v == 'trust' &&
                          await _confirm(
                            'Trust a new certificate for ${s.name}?',
                            'Only do this when the system was reset or '
                                'replaced. The server trusts the next '
                                'certificate it sees.',
                            'Trust new certificate',
                          )) {
                        _do(() async {
                          await widget.source.updateAccessSystem(
                            s.id,
                            trustNewCertificate: true,
                          );
                          return null;
                        });
                      } else if (v == 'token' &&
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
                    itemBuilder: (_) => [
                      if (s.connected) ...[
                        const PopupMenuItem(
                          value: 'edit',
                          child: Text('Change connection'),
                        ),
                        PopupMenuItem(
                          value: 'toggle',
                          child: Text(s.disabled ? 'Turn on' : 'Turn off'),
                        ),
                        if (s.status?.error.contains('certificate') == true)
                          const PopupMenuItem(
                            value: 'trust',
                            child: Text('Trust new certificate'),
                          ),
                      ] else ...[
                        if (s.watchesSilence)
                          const PopupMenuItem(
                            value: 'change',
                            child: Text('Change'),
                          ),
                        const PopupMenuItem(
                          value: 'token',
                          child: Text('New token'),
                        ),
                      ],
                      const PopupMenuItem(
                        value: 'remove',
                        child: Text('Remove'),
                      ),
                    ],
                  ),
                ),
              const SizedBox(height: 8),
              Align(
                alignment: Alignment.centerLeft,
                child: FilledButton.tonalIcon(
                  onPressed: () async {
                    final saved = await showDialog<bool>(
                      context: context,
                      builder: (_) =>
                          ConnectSystemDialog(source: widget.source),
                    );
                    if (saved == true) _load();
                  },
                  icon: const Icon(Icons.add_link),
                  label: const Text('Connect a 2N, Paxton Net2 or ACM system'),
                ),
              ),
              const SizedBox(height: 16),
              Text(
                'Or add a system that sends its events to this server:',
                style: theme.textTheme.bodySmall,
              ),
              const SizedBox(height: 8),
              TextField(
                controller: _name,
                decoration: const InputDecoration(
                  labelText: 'New system name',
                  hintText: 'Main building ACS',
                  border: OutlineInputBorder(),
                  isDense: true,
                ),
              ),
              if (_watchesSilence) ...[
                const SizedBox(height: 12),
                silentMinutesField(
                  key: const ValueKey('new system silent minutes'),
                  controller: _silent,
                  onChanged: () => setState(() {}),
                  border: const OutlineInputBorder(),
                  isDense: true,
                ),
              ],
              const SizedBox(height: 8),
              Align(
                alignment: Alignment.centerLeft,
                child: OutlinedButton(
                  onPressed: switch (parseSilentMinutes(_silent.text)) {
                    final minutes? => () => _do(() async {
                      final s = await widget.source.addAccessSystem(
                        _name.text.trim(),
                        silentMinutes: _watchesSilence ? minutes : 0,
                      );
                      _name.clear();
                      _silent.clear();
                      return s;
                    }),
                    null => null,
                  },
                  child: const Text('Add'),
                ),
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

String _message(Object e) => errorText(e);

/// The line under a system in the list: how it is connected and how it
/// is doing.
String _systemLine(BuildContext context, AccessSystem s, {DateTime? now}) {
  if (!s.connected) {
    final heard = s.lastSeen == null
        ? 'Has not sent anything yet'
        : 'Last event ${formatWhen(context, s.lastSeen!)}';
    return s.silentMinutes > 0
        ? '$heard · expects a message every ${formatEvery(s.silentMinutes)}'
        : heard;
  }
  final kind = accessKindLabels[s.kind] ?? s.kind;
  final st = s.status;
  final String state;
  if (s.disabled) {
    state = 'Turned off';
  } else if (st == null) {
    state = 'Connecting…';
  } else if (st.connected) {
    state = st.info.isEmpty ? 'Connected' : 'Connected: ${st.info}';
  } else {
    state = st.error.isEmpty ? 'Connecting…' : 'Not connected: ${st.error}';
  }
  final last = st?.lastEventAt;
  final events = last == null
      ? ''
      : '. Last door event ${formatAgo(last, now ?? DateTime.now())}';
  return '$kind at ${s.address}\n$state$events';
}

/// Changes a system that sends its events: its name, and how often it
/// must send something before System health says it has gone quiet.
class PushSystemDialog extends StatefulWidget {
  const PushSystemDialog({
    super.key,
    required this.source,
    required this.system,
  });

  final DoorSource source;
  final AccessSystem system;

  @override
  State<PushSystemDialog> createState() => _PushSystemDialogState();
}

class _PushSystemDialogState extends State<PushSystemDialog> {
  late final _name = TextEditingController(text: widget.system.name);
  late final _silent = TextEditingController(
    text: widget.system.silentMinutes > 0
        ? '${widget.system.silentMinutes}'
        : '',
  );
  bool _busy = false;
  String? _error;

  @override
  void dispose() {
    _name.dispose();
    _silent.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    final minutes = parseSilentMinutes(_silent.text);
    if (minutes == null) return;
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await widget.source.updateAccessSystem(
        widget.system.id,
        name: _name.text.trim(),
        silentMinutes: minutes,
      );
      if (mounted) Navigator.pop(context, true);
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
    final valid = parseSilentMinutes(_silent.text) != null;
    return AlertDialog(
      title: Text('Change ${widget.system.name}'),
      content: SizedBox(
        width: 440,
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              TextField(
                controller: _name,
                decoration: const InputDecoration(
                  labelText: 'Name',
                  border: OutlineInputBorder(),
                  isDense: true,
                ),
              ),
              const SizedBox(height: 12),
              silentMinutesField(
                key: const ValueKey('silent minutes'),
                controller: _silent,
                onChanged: () => setState(() {}),
                border: const OutlineInputBorder(),
                isDense: true,
              ),
              const SizedBox(height: 8),
              Text(
                'Between events, it can send {"heartbeat": true} with its '
                'token to say it is still there.',
                style: theme.textTheme.bodySmall,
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
          onPressed: _busy ? null : () => Navigator.pop(context, false),
          child: const Text('Cancel'),
        ),
        FilledButton(
          onPressed: _busy || !valid ? null : _save,
          child: const Text('Save'),
        ),
      ],
    );
  }
}

/// [address] as the server keeps a system's address, to tell whether it
/// changed: HTTPS unless another scheme is written, with no trailing
/// slash.
String accessAddressKey(String address) {
  var a = address.trim();
  final i = a.indexOf('://');
  a = i < 0 ? 'https://$a' : a.substring(0, i).toLowerCase() + a.substring(i);
  return a.endsWith('/') ? a.substring(0, a.length - 1) : a;
}

/// Connects the server to an access control system with an integration
/// user, or changes how it connects. Test shows what the server finds
/// before anything is saved.
class ConnectSystemDialog extends StatefulWidget {
  const ConnectSystemDialog({super.key, required this.source, this.system});

  final DoorSource source;

  /// The system to change; null adds a new one.
  final AccessSystem? system;

  @override
  State<ConnectSystemDialog> createState() => _ConnectSystemDialogState();
}

class _ConnectSystemDialogState extends State<ConnectSystemDialog> {
  late String _kind = widget.system?.kind ?? '2n';
  late final _name = TextEditingController(text: widget.system?.name ?? '');
  late final _address = TextEditingController(
    text: widget.system?.address ?? '',
  );
  late final _user = TextEditingController(text: widget.system?.username ?? '');
  final _pass = TextEditingController();
  late final _clientId = TextEditingController(
    text: widget.system?.clientId ?? '',
  );
  bool _busy = false;
  String? _error;
  AccessTestResult? _test;

  @override
  void dispose() {
    for (final c in [_name, _address, _user, _pass, _clientId]) {
      c.dispose();
    }
    super.dispose();
  }

  bool get _editing => widget.system != null;

  /// Whether the address of a saved system was changed here: the saved
  /// password is only sent to the address it was typed for, so a new one
  /// needs it again.
  bool get _newAddress {
    final sys = widget.system;
    return sys != null &&
        accessAddressKey(_address.text) != accessAddressKey(sys.address);
  }

  /// Says so and returns false when a new address has no password.
  bool _passwordGiven() {
    if (!_newAddress || _pass.text.isNotEmpty) return true;
    setState(
      () => _error =
          'The address has changed, so enter the integration user’s '
          'password again.',
    );
    return false;
  }

  /// What the installer makes on each kind of system.
  static const _help = {
    '2n':
        'On the 2N web page, Services > HTTP API: turn the API on, then '
        'make an account with System, Switches and Access Control rights '
        '(Monitoring and Control) and Logging (Monitoring). Each switch is '
        'a door; the server opens it with a switch trigger. No licence is '
        'needed on 2N OS 2.35 or later.',
    'net2':
        'Install the Net2 Local API on the Net2 server (port 8443) and use a '
        'Net2 operator that can see doors and events and open doors. The '
        'client ID comes with Paxton\'s API licence, which Paxton gives to '
        'approved integrators.',
    'acm':
        'The ACM appliance needs its REST API licence. Make an identity with '
        'remote access and a role with the REST rights for doors. The server '
        'lists ACM\'s doors now; live events and opening doors come in a '
        'later version.',
  };

  Future<void> _run(Future<void> Function() f) async {
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await f();
    } catch (e) {
      if (mounted) setState(() => _error = _message(e));
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _doTest() async {
    if (!_passwordGiven()) return;
    await _run(() async {
      setState(() => _test = null);
      final r = await widget.source.testAccessSystem(
        id: widget.system?.id,
        kind: _kind,
        address: _address.text.trim(),
        username: _user.text.trim(),
        password: _pass.text,
        clientId: _clientId.text.trim(),
      );
      if (mounted) setState(() => _test = r);
    });
  }

  Future<void> _save() async {
    if (!_passwordGiven()) return;
    await _run(_send);
  }

  Future<void> _send() async {
    final sys = widget.system;
    if (sys == null) {
      await widget.source.addConnectedSystem(
        name: _name.text.trim(),
        kind: _kind,
        address: _address.text.trim(),
        username: _user.text.trim(),
        password: _pass.text,
        clientId: _clientId.text.trim(),
      );
    } else {
      await widget.source.updateAccessSystem(
        sys.id,
        name: _name.text.trim(),
        address: _address.text.trim(),
        username: _user.text.trim(),
        password: _pass.text,
        clientId: _kind == 'net2' ? _clientId.text.trim() : null,
      );
    }
    if (mounted) Navigator.pop(context, true);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final test = _test;
    InputDecoration field(String label, {String? hint, String? helper}) =>
        InputDecoration(
          labelText: label,
          hintText: hint,
          helperText: helper,
          border: const OutlineInputBorder(),
          isDense: true,
        );
    return AlertDialog(
      title: Text(
        _editing ? 'Change ${widget.system!.name}' : 'Connect a system',
      ),
      content: SizedBox(
        width: 480,
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              if (!_editing) ...[
                SegmentedButton<String>(
                  segments: const [
                    ButtonSegment(value: '2n', label: Text('2N')),
                    ButtonSegment(value: 'net2', label: Text('Paxton Net2')),
                    ButtonSegment(value: 'acm', label: Text('Avigilon ACM')),
                  ],
                  selected: {_kind},
                  onSelectionChanged: (v) => setState(() {
                    _kind = v.first;
                    _test = null;
                  }),
                ),
                const SizedBox(height: 12),
              ],
              Text(_help[_kind] ?? '', style: theme.textTheme.bodySmall),
              const SizedBox(height: 12),
              TextField(
                controller: _name,
                decoration: field(
                  'Name',
                  hint: _kind == '2n' ? 'Front gate' : 'Main building',
                  helper: _kind == '2n'
                      ? 'With one switch, the door takes this name'
                      : null,
                ),
              ),
              const SizedBox(height: 12),
              TextField(
                key: const ValueKey('system-address'),
                controller: _address,
                keyboardType: TextInputType.url,
                // The password field says when a new address needs it.
                onChanged: (_) => setState(() {}),
                decoration: field(
                  'Address',
                  hint: _kind == 'net2' ? '192.168.1.20:8443' : '192.168.1.50',
                  helper: 'HTTPS is used unless you write http://',
                ),
              ),
              const SizedBox(height: 12),
              TextField(
                controller: _user,
                autocorrect: false,
                decoration: field(
                  _kind == 'net2' ? 'Net2 operator' : 'Integration user',
                ),
              ),
              const SizedBox(height: 12),
              TextField(
                key: const ValueKey('system-password'),
                controller: _pass,
                obscureText: true,
                autocorrect: false,
                decoration: field(
                  'Password',
                  helper: _newAddress
                      ? 'Needed again for the new address'
                      : _editing && widget.system!.passwordSet
                      ? 'Leave blank to keep the saved password'
                      : null,
                ),
              ),
              if (_kind == 'net2') ...[
                const SizedBox(height: 12),
                TextField(
                  controller: _clientId,
                  autocorrect: false,
                  decoration: field(
                    'API client ID',
                    hint: '00000000-0000-0000-0000-000000000000',
                  ),
                ),
              ],
              if (test != null) ...[
                const SizedBox(height: 16),
                Card(
                  child: Padding(
                    padding: const EdgeInsets.all(12),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Row(
                          children: [
                            Icon(
                              Icons.check_circle,
                              color: theme.colorScheme.primary,
                            ),
                            const SizedBox(width: 8),
                            Expanded(
                              child: Text(
                                test.info,
                                style: theme.textTheme.titleSmall,
                              ),
                            ),
                          ],
                        ),
                        const SizedBox(height: 8),
                        if (test.doors.isEmpty)
                          const Text('No doors found.')
                        else
                          for (final d in test.doors)
                            Text(
                              '${d.name}${d.canOpen ? '' : ' (events only)'}',
                            ),
                      ],
                    ),
                  ),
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
          onPressed: _busy ? null : () => Navigator.pop(context, false),
          child: const Text('Cancel'),
        ),
        OutlinedButton(
          onPressed: _busy ? null : _doTest,
          child: const Text('Test'),
        ),
        FilledButton(
          onPressed: _busy ? null : _save,
          child: Text(_editing ? 'Save' : 'Connect'),
        ),
      ],
    );
  }
}
