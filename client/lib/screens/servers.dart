import 'package:material_ui/material_ui.dart';

import '../api/client.dart' show ApiClient, HealthSource;
import '../api/finder.dart';
import '../state/health.dart';
import '../state/poll.dart';
import '../state/saved.dart';
import '../state/servers.dart';
import '../state/site_health.dart';
import '../state/sessions.dart';
import 'connect.dart';
import 'health.dart' show HealthPage;
import 'site_health.dart';

/// Site servers: the servers the app knows, each with its address, its
/// version, its cameras online out of all and its state as an icon and a
/// word ("Working", "2 warnings", "1 critical", "Not answering", "Signed
/// out"), from each server's health overview, checked again every
/// [refreshEvery] while the app is in front and the list shows: not in
/// the background, and not under a server's System health, which checks
/// that server itself. Selecting a server signed in to opens its System
/// health. Sign in to one, several or all of them, add, rename and remove
/// them. Cameras from every server signed in to show together, grouped
/// under each server's name.
class ServersScreen extends StatefulWidget {
  const ServersScreen({
    super.key,
    required this.sessions,
    this.onOpen,
    this.onOpenOne,
    this.finder,
    this.healthOf = defaultHealthOf,
    this.refreshEvery = const Duration(seconds: 30),
  });

  /// Where a signed-in server's health comes from: its own connection for
  /// operators and admins; null for viewers, who can't see it.
  static HealthSource? defaultHealthOf(Session s) =>
      s.user.canAcknowledge ? s.client : null;

  /// The health of a server signed in to; null when the user can't see it.
  final HealthSource? Function(Session session) healthOf;

  /// How often the servers' health is checked again while the list shows
  /// and the app is in front.
  final Duration refreshEvery;

  final Sessions sessions;

  /// Opens the app with the servers signed in to; null when the list is
  /// opened from inside the app.
  final VoidCallback? onOpen;

  /// Opens one server on its own, with its own settings, maps and views;
  /// null hides it.
  final void Function(Session session)? onOpenOne;

  /// Finds servers on the network for the Add form.
  final ServerFinder? finder;

  @override
  State<ServersScreen> createState() => _ServersScreenState();
}

class _ServersScreenState extends State<ServersScreen> {
  final _username = TextEditingController();
  final _password = TextEditingController();
  bool _busy = false;

  /// Why servers did not sign in with "Sign in to all", by slot.
  Map<int, String> _failed = const {};

  /// Each signed-in server's health, by slot, with the connection it
  /// checks: a new sign-in to the same slot gets a new watch.
  final Map<int, ({ApiClient client, HealthWatch watch})> _health = {};
  late final PollWhileSeen _poll;

  Sessions get _s => widget.sessions;

  @override
  void initState() {
    super.initState();
    _s.addListener(_changed);
    _username.text = _s.book.servers
        .map((e) => e.username)
        .firstWhere((u) => u.isNotEmpty, orElse: () => '');
    _followHealth();
    _poll = PollWhileSeen(widget.refreshEvery, () {
      for (final h in _health.values) {
        h.watch.refresh();
      }
    });
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    // Covered by a server's System health, or another page, the list stops
    // checking; it checks again once it shows.
    _poll.onScreen(TickerMode.valuesOf(context).enabled);
  }

  void _changed() {
    _followHealth();
    if (mounted) setState(() {});
  }

  /// Watches the health of each server signed in to, checking a new one
  /// at once, and stops watching those signed out of.
  void _followHealth() {
    final now = {for (final s in _s.signedIn) s.entry.slot: s};
    for (final slot in _health.keys.toList()) {
      final s = now[slot];
      if (s == null || s.client != _health[slot]!.client) _drop(slot);
    }
    for (final s in now.values) {
      if (_health.containsKey(s.entry.slot)) continue;
      final source = widget.healthOf(s);
      if (source == null) continue;
      final watch = HealthWatch(source, null)..addListener(_watchChanged);
      _health[s.entry.slot] = (client: s.client, watch: watch);
      watch.refresh();
    }
  }

  void _drop(int slot) {
    final h = _health.remove(slot);
    if (h == null) return;
    h.watch.removeListener(_watchChanged);
    h.watch.dispose();
  }

  void _watchChanged() {
    if (mounted) setState(() {});
  }

  @override
  void dispose() {
    _poll.dispose();
    _s.removeListener(_changed);
    for (final slot in _health.keys.toList()) {
      _drop(slot);
    }
    _username.dispose();
    _password.dispose();
    super.dispose();
  }

  /// Opens the System health of a server signed in to.
  void _openHealth(ServerEntry e, HealthWatch watch) {
    Navigator.of(context).push(
      MaterialPageRoute<void>(
        builder: (_) => HealthPage(
          watch: watch,
          serverName: e.label,
          refreshEvery: widget.refreshEvery,
        ),
      ),
    );
  }

  Future<void> _signInAll() async {
    setState(() {
      _busy = true;
      _failed = const {};
    });
    final failed = await _s.signInAll(_username.text, _password.text);
    if (!mounted) return;
    _password.clear();
    setState(() {
      _busy = false;
      _failed = failed;
    });
    if (failed.isEmpty && widget.onOpen != null) widget.onOpen!();
  }

  /// Opens the sign-in form for one server, or for a new one.
  Future<void> _signIn(ServerEntry? entry) async {
    ({String address, String? fingerprint, String username})? saved;
    final added = await Navigator.of(context).push(
      MaterialPageRoute<Session>(
        builder: (context) => ConnectScreen(
          saved: entry?.saved ?? SavedServer(username: _username.text.trim()),
          title: entry == null ? 'Add a server' : 'Sign in to ${entry.label}',
          finder: entry == null ? widget.finder : null,
          clientFactory: _s.clientFactory,
          relayClientFactory: _s.relayClientFactory,
          onSave: (s) async => saved = (
            address: s.address,
            fingerprint: s.fingerprint,
            username: s.username,
          ),
          onConnected: (client, user) async {
            final s = await _s.signedInTo(entry, saved!, client, user);
            if (context.mounted) Navigator.of(context).pop(s);
          },
        ),
      ),
    );
    if (added == null || !mounted) return;
    setState(() => _failed = Map.of(_failed)..remove(added.entry.slot));
    if (entry == null && added.entry.name.isEmpty) await _rename(added.entry);
  }

  Future<void> _rename(ServerEntry e) async {
    final name = await showDialog<String>(
      context: context,
      builder: (_) => _NameDialog(entry: e),
    );
    if (name != null) await _s.rename(e.slot, name);
  }

  Future<void> _forget(ServerEntry e) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Remove ${e.label}?'),
        content: const Text(
          'The app forgets this server and its trusted certificate. Nothing '
          'changes on the server; you can add it again later.',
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
    if (ok == true) await _s.forget(e.slot);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final servers = _s.book.servers;
    final waiting = servers.where((e) => _s.session(e.slot) == null).length;
    final signedIn = _s.signedIn.length;
    return Scaffold(
      appBar: AppBar(title: const Text('Site servers')),
      body: Center(
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 720),
          child: ListView(
            padding: const EdgeInsets.all(16),
            children: [
              Text(
                'Sign in to several servers to see all their cameras, '
                'alarms and events together. Each server keeps its own '
                'settings. Select a server to see its system health.',
                style: theme.textTheme.bodyMedium,
              ),
              const SizedBox(height: 16),
              if (servers.length > 1 && waiting > 0) ...[
                _allCard(context, waiting),
                const SizedBox(height: 16),
              ],
              Card(
                child: Column(
                  children: [
                    for (final e in servers) _row(context, e),
                    ListTile(
                      key: const Key('add-server'),
                      leading: const Icon(Icons.add),
                      title: const Text('Add a server'),
                      onTap: _busy ? null : () => _signIn(null),
                    ),
                  ],
                ),
              ),
              if (widget.onOpen != null) ...[
                const SizedBox(height: 16),
                FilledButton.icon(
                  key: const Key('open'),
                  onPressed: signedIn == 0 ? null : widget.onOpen,
                  icon: const Icon(Icons.videocam_outlined),
                  label: Text(
                    signedIn < 2 ? 'Open' : 'Open $signedIn servers together',
                  ),
                ),
              ],
            ],
          ),
        ),
      ),
    );
  }

  Widget _allCard(BuildContext context, int waiting) => Card(
    child: Padding(
      padding: const EdgeInsets.all(16),
      child: AutofillGroup(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              waiting == _s.book.servers.length
                  ? 'Sign in to all servers'
                  : 'Sign in to the other $waiting servers',
              style: Theme.of(context).textTheme.titleMedium,
            ),
            const SizedBox(height: 4),
            const Text('With the same username and password on each.'),
            const SizedBox(height: 12),
            TextField(
              key: const Key('all-username'),
              controller: _username,
              decoration: const InputDecoration(labelText: 'Username'),
              autofillHints: const [AutofillHints.username],
              autocorrect: false,
            ),
            const SizedBox(height: 12),
            TextField(
              key: const Key('all-password'),
              controller: _password,
              decoration: const InputDecoration(labelText: 'Password'),
              obscureText: true,
              autofillHints: const [AutofillHints.password],
              onSubmitted: (_) => _busy ? null : _signInAll(),
            ),
            const SizedBox(height: 12),
            Align(
              alignment: Alignment.centerRight,
              child: FilledButton(
                key: const Key('sign-in-all'),
                onPressed: _busy ? null : _signInAll,
                child: _busy
                    ? const SizedBox.square(
                        dimension: 18,
                        child: CircularProgressIndicator(strokeWidth: 2),
                      )
                    : const Text('Sign in'),
              ),
            ),
          ],
        ),
      ),
    ),
  );

  Widget _row(BuildContext context, ServerEntry e) {
    final theme = Theme.of(context);
    final s = _s.session(e.slot);
    final failed = s == null ? _failed[e.slot] : null;
    final watch = s == null ? null : _health[e.slot]?.watch;
    final status = siteStatus(signedIn: s != null, watch: watch);
    final facts = siteFacts(watch);
    final muted = theme.textTheme.bodyMedium?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    // A server's problems, a check that failed and why the user can't see
    // its health are said on the row; the rest only in the tooltip.
    final say = switch (status.state) {
      SiteState.notAnswering ||
      SiteState.unknown ||
      SiteState.older ||
      SiteState.viewer => status.detail,
      _ => '',
    };
    // On a narrow screen with large text, a Sign in button beside the
    // menu would leave the row no room: it moves into the menu (a tap on
    // the row signs in too).
    final scale = MediaQuery.textScalerOf(context).scale(1);
    return LayoutBuilder(
      builder: (context, box) {
        final signInMenu = s == null && box.maxWidth < 200 * scale;
        return ListTile(
          key: ValueKey('server-${e.slot}'),
          leading: const Icon(Icons.dns_outlined),
          title: Text(e.label),
          subtitle: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              const SizedBox(height: 2),
              KeyedSubtree(
                key: ValueKey('server-status-${e.slot}'),
                child: SiteStatusLabel(status: status),
              ),
              if (say.isNotEmpty) Text(say, style: muted),
              if (e.label != e.address) Text(e.address),
              if (facts.isNotEmpty) Text(facts),
              if (s != null)
                Text('Signed in as ${s.user.username} (${s.user.role})')
              else if (failed != null)
                Text(failed, style: TextStyle(color: theme.colorScheme.error)),
            ],
          ),
          isThreeLine: true,
          onTap: _busy
              ? null
              : s == null
              ? () => _signIn(e)
              : watch == null
              ? null
              : () => _openHealth(e, watch),
          trailing: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              if (s == null && !signInMenu)
                TextButton(
                  key: ValueKey('sign-in-${e.slot}'),
                  onPressed: _busy ? null : () => _signIn(e),
                  child: const Text('Sign in'),
                ),
              PopupMenuButton<String>(
                key: ValueKey('menu-${e.slot}'),
                tooltip: 'More',
                onSelected: (v) => switch (v) {
                  'sign-in' => _busy ? null : _signIn(e),
                  'own' => widget.onOpenOne?.call(s!),
                  'rename' => _rename(e),
                  'sign-out' => _s.signOut(e.slot),
                  'remove' => _forget(e),
                  _ => null,
                },
                itemBuilder: (_) => [
                  if (signInMenu)
                    const PopupMenuItem(
                      value: 'sign-in',
                      child: Text('Sign in'),
                    ),
                  if (s != null && widget.onOpenOne != null)
                    const PopupMenuItem(
                      value: 'own',
                      child: Text('Open on its own (settings, maps, doors)'),
                    ),
                  const PopupMenuItem(value: 'rename', child: Text('Rename')),
                  if (s != null)
                    const PopupMenuItem(
                      value: 'sign-out',
                      child: Text('Sign out'),
                    ),
                  const PopupMenuItem(value: 'remove', child: Text('Remove')),
                ],
              ),
            ],
          ),
        );
      },
    );
  }
}

/// Asks what to call a server.
class _NameDialog extends StatefulWidget {
  const _NameDialog({required this.entry});

  final ServerEntry entry;

  @override
  State<_NameDialog> createState() => _NameDialogState();
}

class _NameDialogState extends State<_NameDialog> {
  late final _name = TextEditingController(text: widget.entry.name);

  @override
  void dispose() {
    _name.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: const Text('Name this server'),
    content: TextField(
      key: const Key('server-name'),
      controller: _name,
      autofocus: true,
      decoration: InputDecoration(
        labelText: 'Name',
        hintText: 'Head office',
        helperText:
            'Its cameras are listed under this name.\n${widget.entry.address}',
        helperMaxLines: 3,
      ),
      onSubmitted: (_) => Navigator.pop(context, _name.text),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(
        key: const Key('save-name'),
        onPressed: () => Navigator.pop(context, _name.text),
        child: const Text('Save'),
      ),
    ],
  );
}
