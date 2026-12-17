import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../api/sessions.dart';
import '../state/poll.dart';
import '../ui/confirm_identity.dart';
import '../ui/widgets.dart';

/// Settings > Users: the user list, and "Signed in now" beside it where
/// the app can ask the server who is signed in.
class UsersAndSessions extends StatefulWidget {
  const UsersAndSessions({
    super.key,
    required this.users,
    this.sessions,
    this.twoFactor = false,
    this.cameras = const [],
    this.startWithSessions = false,
  });

  /// Whether it opens on "Signed in now", as the main menu's entry asks.
  final bool startWithSessions;

  /// The user list (UsersTab).
  final Widget users;

  /// Who is signed in; null shows the user list alone.
  final SessionSource? sessions;

  /// Whether the admin signs in with an authenticator code too.
  final bool twoFactor;

  /// The server's cameras, to name what each session is watching.
  final List<Camera> cameras;

  @override
  State<UsersAndSessions> createState() => _UsersAndSessionsState();
}

class _UsersAndSessionsState extends State<UsersAndSessions> {
  late int _shown =
      PageStorage.maybeOf(context)?.readState(context) as int? ??
      (widget.startWithSessions && widget.sessions != null ? 1 : 0);

  void _show(int i) {
    PageStorage.maybeOf(context)?.writeState(context, i);
    setState(() => _shown = i);
  }

  @override
  Widget build(BuildContext context) {
    final sessions = widget.sessions;
    if (sessions == null) return widget.users;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 12, 16, 0),
          child: Align(
            alignment: AlignmentDirectional.centerStart,
            child: SegmentedButton<int>(
              segments: const [
                ButtonSegment(
                  value: 0,
                  icon: Icon(Icons.people_outline),
                  label: Text('Users'),
                  tooltip: 'Who may sign in, and what they may do',
                ),
                ButtonSegment(
                  value: 1,
                  icon: Icon(Icons.devices_outlined),
                  label: Text('Signed in now'),
                  tooltip: 'Every app and script signed in at the moment',
                ),
              ],
              selected: {_shown},
              showSelectedIcon: false,
              onSelectionChanged: (s) => _show(s.first),
            ),
          ),
        ),
        Expanded(
          child: IndexedStack(
            index: _shown,
            children: [
              widget.users,
              // Built only while shown, so it asks the server only then.
              _shown == 1
                  ? SignedInView(
                      source: sessions,
                      twoFactor: widget.twoFactor,
                      cameras: widget.cameras,
                    )
                  : const SizedBox(),
            ],
          ),
        ),
      ],
    );
  }
}

/// Everyone signed in to the server now, as a table: who, on what, from
/// where, for how long, and what they watch. Tick rows to sign them out,
/// or sign everyone else out. This app's own row can't be ticked.
class SignedInView extends StatefulWidget {
  const SignedInView({
    super.key,
    required this.source,
    this.twoFactor = false,
    this.cameras = const [],
    this.now = DateTime.now,
    this.refreshEvery = const Duration(seconds: 30),
  });

  final SessionSource source;
  final bool twoFactor;
  final List<Camera> cameras;

  /// The time now, for "Signed in for" and "Last used".
  final DateTime Function() now;

  /// How often the list is read again while it shows.
  final Duration refreshEvery;

  @override
  State<SignedInView> createState() => _SignedInViewState();
}

class _SignedInViewState extends State<SignedInView> {
  List<SignedInSession>? _rows;
  Object? _error;
  final _ticked = <String>{};
  bool _busy = false;
  late final PollWhileSeen _poll;

  @override
  void initState() {
    super.initState();
    _load();
    // Each read also asks the media server what everyone watches, so it
    // stops while the app is in the background or another page covers
    // this one, and reads at once when it shows again.
    _poll = PollWhileSeen(widget.refreshEvery, _load);
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _poll.onScreen(TickerMode.valuesOf(context).enabled);
  }

  @override
  void dispose() {
    _poll.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    try {
      final got = await widget.source.signedInSessions();
      if (!mounted) return;
      setState(() {
        _rows = got;
        _error = null;
        // Rows that went keep no tick.
        _ticked.retainAll(got.where((s) => !s.isThis).map((s) => s.id));
      });
    } catch (e) {
      if (mounted) setState(() => _error = e);
    }
  }

  void _snack(String text) =>
      ScaffoldMessenger.maybeOf(context)
          ?.showSnackBar(SnackBar(content: Text(text)));

  static String _connections(int n) =>
      n == 1 ? '1 connection' : '$n connections';

  Future<bool> _ask(String title, String body, String action) async =>
      await showDialog<bool>(
        context: context,
        builder: (context) => AlertDialog(
          title: Text(title),
          content: Text(body),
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

  Future<void> _end({required bool allButMe}) async {
    final ids = _ticked.toList();
    final ok = allButMe
        ? await _ask(
            'Sign everyone else out?',
            'Every other app and script is signed out and must sign in '
                'again. Their live video stops. This app stays signed in.',
            'Sign everyone else out',
          )
        : await _ask(
            'Sign out ${_connections(ids.length)}?',
            'They must sign in again. Their live video stops.',
            'Sign out',
          );
    if (!ok || !mounted) return;
    setState(() => _busy = true);
    try {
      final n = await withIdentityFirst<int>(
        context,
        (password, code) => widget.source.endSessions(
          ids: ids,
          allButMe: allButMe,
          password: password,
          code: code,
        ),
        what: 'sign people out',
        twoFactor: widget.twoFactor,
        action: 'Sign out',
        note: 'Signing people out always asks for your password again.',
      );
      if (n == null || !mounted) return;
      _ticked.clear();
      _snack(
        n == 0
            ? 'Nobody was signed out: they had already gone.'
            : 'Signed out ${_connections(n)}.',
      );
    } catch (e) {
      if (mounted) _snack(errorText(e));
    } finally {
      if (mounted) setState(() => _busy = false);
      await _load();
    }
  }

  @override
  Widget build(BuildContext context) {
    final rows = _rows;
    final error = _error;
    if (rows == null && error != null) {
      if (olderServer(error)) {
        return const EmptyState(
          icon: Icons.update,
          title: 'This server can’t list who is signed in',
          message:
              'It is older than 0.22. To sign someone out, use End sessions '
              'on them in the Users list.',
        );
      }
      return EmptyState(
        icon: Icons.cloud_off,
        title: 'Cannot load who is signed in',
        message: errorText(error),
        action: OutlinedButton(
          onPressed: _load,
          child: const Text('Try again'),
        ),
      );
    }
    if (rows == null) return const Center(child: CircularProgressIndicator());
    final others = rows.where((s) => !s.isThis).length;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 12, 16, 8),
          child: Wrap(
            spacing: 8,
            runSpacing: 8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              FilledButton.tonalIcon(
                onPressed: _busy || _ticked.isEmpty
                    ? null
                    : () => _end(allButMe: false),
                icon: const Icon(Icons.logout),
                label: Text(
                  _ticked.isEmpty
                      ? 'Sign out'
                      : 'Sign out ${_connections(_ticked.length)}',
                ),
              ),
              OutlinedButton.icon(
                onPressed: _busy || others == 0
                    ? null
                    : () => _end(allButMe: true),
                icon: const Icon(Icons.group_remove_outlined),
                label: const Text('Sign everyone else out'),
              ),
              IconButton(
                tooltip: 'Refresh',
                onPressed: _busy ? null : _load,
                icon: const Icon(Icons.refresh),
              ),
              Semantics(
                liveRegion: true,
                child: Text(
                  '${_connections(rows.length)} signed in',
                  style: Theme.of(context).textTheme.bodyMedium,
                ),
              ),
            ],
          ),
        ),
        if (error != null)
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
            child: Row(
              children: [
                Icon(
                  Icons.cloud_off,
                  size: 18,
                  color: Theme.of(context).colorScheme.error,
                ),
                const SizedBox(width: 8),
                Expanded(child: Text('Cannot refresh: ${errorText(error)}')),
              ],
            ),
          ),
        Expanded(
          child: LayoutBuilder(
            builder: (context, box) {
              final scale = MediaQuery.textScalerOf(context).scale(1);
              final wide = box.maxWidth >= 900 && scale <= 1.3;
              return wide ? _table(rows) : _list(rows);
            },
          ),
        ),
      ],
    );
  }

  String _cameraNames(SignedInSession s) {
    final names = [
      for (final id in s.cameras)
        widget.cameras.where((c) => c.id == id).firstOrNull?.name ??
            'Camera $id',
    ];
    return names.join(', ');
  }

  void _tick(SignedInSession s, bool? on) => setState(() {
    if (on == true) {
      _ticked.add(s.id);
    } else {
      _ticked.remove(s.id);
    }
  });

  Widget _clientCell(SignedInSession s) {
    final c = describeClient(s.client);
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Icon(clientIcon(c.kind, c.platform), size: 20),
        const SizedBox(width: 8),
        Flexible(child: Text(c.label, overflow: TextOverflow.ellipsis)),
      ],
    );
  }

  Widget _watchingCell(SignedInSession s) {
    final text = watchingText(s);
    final names = _cameraNames(s);
    final cell = Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Icon(
          s.liveStreams > 0
              ? Icons.videocam_outlined
              : Icons.videocam_off_outlined,
          size: 20,
        ),
        const SizedBox(width: 8),
        Text(text),
      ],
    );
    return names.isEmpty
        ? cell
        : Tooltip(
            message: names,
            child: Semantics(label: 'Watching $names', child: cell),
          );
  }

  String _user(SignedInSession s) =>
      s.isThis ? '${s.username} (this app)' : s.username;

  /// What a row's tick box reads to a screen reader: whose session it
  /// is and on what, or why this app's own row can't be ticked.
  String _tickLabel(SignedInSession s) {
    if (s.isThis) return '${s.username}, this app: sign out instead';
    return [
      'Select ${s.username}',
      describeClient(s.client).label,
      if (s.device.isNotEmpty) s.device,
    ].join(', ');
  }

  /// The tick box over the table: ticks every row that can be ticked,
  /// or none.
  Widget _tickAll(List<SignedInSession> rows) {
    final ids = [
      for (final s in rows)
        if (!s.isThis) s.id,
    ];
    final ticked = ids.where(_ticked.contains).length;
    return Checkbox(
      tristate: true,
      value: ticked == 0
          ? false
          : ticked == ids.length
          ? true
          : null,
      semanticLabel: 'Select everyone else',
      onChanged: _busy || ids.isEmpty
          ? null
          : (_) => setState(() {
              if (ticked == ids.length) {
                _ticked.clear();
              } else {
                _ticked.addAll(ids);
              }
            }),
    );
  }

  Widget _table(List<SignedInSession> rows) {
    final now = widget.now();
    return SingleChildScrollView(
      child: SingleChildScrollView(
        scrollDirection: Axis.horizontal,
        // The tick boxes are a column of their own, as DataTable's give
        // a screen reader no name for the row.
        child: DataTable(
          showCheckboxColumn: false,
          columns: [
            DataColumn(label: _tickAll(rows)),
            const DataColumn(label: Text('User')),
            const DataColumn(label: Text('Client')),
            const DataColumn(label: Text('Computer')),
            const DataColumn(label: Text('Address')),
            const DataColumn(label: Text('Signed in for')),
            const DataColumn(label: Text('Last used')),
            const DataColumn(label: Text('Watching')),
          ],
          rows: [
            for (final s in rows)
              DataRow(
                key: ValueKey(s.id),
                selected: _ticked.contains(s.id),
                // This app's own row can't be ticked: sign out instead.
                onSelectChanged: s.isThis || _busy ? null : (v) => _tick(s, v),
                cells: [
                  // The row's tap ticks it, so the cell itself reads
                  // as the tick box, with whose session it is.
                  DataCell(
                    Semantics(
                      label: _tickLabel(s),
                      checked: _ticked.contains(s.id),
                      enabled: !s.isThis && !_busy,
                      child: ExcludeSemantics(
                        child: Checkbox(
                          value: _ticked.contains(s.id),
                          semanticLabel: _tickLabel(s),
                          onChanged: s.isThis || _busy
                              ? null
                              : (v) => _tick(s, v),
                        ),
                      ),
                    ),
                  ),
                  DataCell(Text(_user(s))),
                  DataCell(_clientCell(s)),
                  DataCell(Text(s.device.isEmpty ? '—' : s.device)),
                  DataCell(Text(s.ip.isEmpty ? '—' : s.ip)),
                  DataCell(Text(spanText(now.difference(s.signedInAt)))),
                  DataCell(Text(agoText(now.difference(s.lastUsedAt)))),
                  DataCell(_watchingCell(s)),
                ],
              ),
          ],
        ),
      ),
    );
  }

  Widget _tile(SignedInSession s, DateTime now) {
    final client = describeClient(s.client);
    final from = [
      client.label,
      if (s.device.isNotEmpty) s.device,
      if (s.ip.isNotEmpty) s.ip,
    ].join(' · ');
    final since = spanText(now.difference(s.signedInAt)).toLowerCase();
    final used = agoText(now.difference(s.lastUsedAt)).toLowerCase();
    final watching = watchingText(s).toLowerCase();
    return CheckboxListTile(
      key: ValueKey(s.id),
      controlAffinity: ListTileControlAffinity.leading,
      value: _ticked.contains(s.id),
      // This app's own row can't be ticked: sign out instead.
      onChanged: s.isThis || _busy ? null : (v) => _tick(s, v),
      secondary: Icon(clientIcon(client.kind, client.platform)),
      title: Text(_user(s)),
      subtitle: Text(
        '$from\nSigned in for $since · Last used $used · Watching $watching',
      ),
      isThreeLine: true,
    );
  }

  Widget _list(List<SignedInSession> rows) {
    final now = widget.now();
    return ListView(children: [for (final s in rows) _tile(s, now)]);
  }
}

/// The icon for a session's client: the app's platform, a script, or a
/// question mark when it is not known.
IconData clientIcon(ClientKind kind, String platform) => switch (kind) {
  ClientKind.api => Icons.code,
  ClientKind.unknown => Icons.help_outline,
  ClientKind.other => Icons.devices_other,
  ClientKind.app => switch (platform.toLowerCase()) {
    'windows' => Icons.desktop_windows_outlined,
    'macos' => Icons.desktop_mac_outlined,
    'linux' => Icons.computer_outlined,
    'android' => Icons.phone_android_outlined,
    'ios' => Icons.phone_iphone_outlined,
    _ => Icons.devices_outlined,
  },
};
