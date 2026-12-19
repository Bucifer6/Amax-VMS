import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';
import 'package:qr_flutter/qr_flutter.dart';
import 'package:url_launcher/url_launcher.dart';

import '../api/client.dart';
import '../api/clocks.dart';
import '../api/disks.dart';
import '../api/event_prefs.dart';
import '../api/logs.dart';
import '../api/models.dart';
import '../api/sessions.dart';
import '../state/board.dart';
import '../ui/confirm_identity.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import 'alarm_settings.dart';
import 'audit_log.dart';
import 'camera_clocks.dart';
import 'event_prefs.dart';
import 'history_retention.dart';
import 'recording_disks.dart';
import 'integrations.dart';
import 'rules.dart';
import 'server_log.dart';
import 'recording_templates.dart';
import 'setup.dart';
import 'signed_in.dart';
import 'site_logs.dart';
import 'streaming.dart';
import 'training.dart';

/// A tab Server settings can open on, for pages that send admins to fix
/// something there. [logs] opens Logs on the site logs, [audit] on the
/// audit log under it. [storage] opens Recording disks, where the server
/// has them.
enum SettingsTab {
  setup,
  integrations,
  backup,
  logs,
  audit,
  storage,

  /// Users, showing who is signed in now.
  signedIn,
}

/// Server settings for admins: a Setup page of tiles, then devices,
/// users, rules, alarm handling, email groups, integrations, webhooks,
/// backups and the logs (the site logs, with the audit log under them).
class SettingsPage extends StatelessWidget {
  const SettingsPage({
    super.key,
    required this.source,
    required this.me,
    this.cameras = const [],
    this.ptz,
    this.setup,
    this.online,
    this.onCameraSettings,
    this.board,
    this.initialTab = SettingsTab.setup,
    this.openRecording,
    this.serverName = '',
    this.deviceServers = const [],
  });

  /// The server's name, when the app is signed in to several; else empty.
  final String serverName;

  /// The other servers the user is signed in to as an admin, for the
  /// Devices tab's server choice.
  final List<DeviceServer> deviceServers;

  /// Opens a camera's recording at a time, from the site logs; null hides
  /// "Open recording at this time".
  final void Function(BuildContext context, Camera camera, DateTime at)?
  openRecording;

  /// Live events, for tabs that follow changes other admins make; null
  /// leaves that out.
  final Board? board;

  /// The tab it opens on; Setup when that tab isn't offered.
  final SettingsTab initialTab;

  /// Opens a camera's settings page; null hides the button.
  final void Function(BuildContext context, Camera camera)? onCameraSettings;

  final AdminSource source;

  /// The server's cameras, for choosing which ones a user sees.
  final List<Camera> cameras;

  /// Lists PTZ presets for rules; null means presets are typed.
  final PtzSource? ptz;

  /// Devices, email groups and backups; null hides those tabs.
  final SetupSource? setup;

  /// Whether a camera's video is coming in; null when unknown.
  final bool? Function(int cameraId)? online;

  /// The signed-in admin, who can't remove or disable themselves here.
  final User me;

  @override
  Widget build(BuildContext context) =>
      RecordingDisksProbe(source: source, builder: _page);

  Widget _page(BuildContext context) {
    final s = setup;
    final tabs = <(Tab, Widget)>[];
    int add(IconData icon, String text, Widget body) {
      tabs.add((Tab(icon: Icon(icon), text: text), body));
      return tabs.length - 1;
    }

    // The hub goes first; its tiles point at the tabs added after it.
    final groups = <String, List<SetupTile>>{};
    tabs.add((
      const Tab(icon: Icon(Icons.apps), text: 'Setup'),
      const SizedBox(),
    ));
    // Its body comes once the Logs tab, which it points to, has a
    // place.
    final system = add(
      Icons.monitor_heart_outlined,
      'System',
      const SizedBox(),
    );
    // Recording disks, beside System, where the server has them (not
    // before 0.22: hidden once it answers that it has none).
    final diskSource = source;
    final disks =
        diskSource is RecordingDiskSource &&
            recordingDisksKnown(diskSource as RecordingDiskSource) != false
        ? add(
            Icons.storage,
            'Recording disks',
            RecordingDisksTab(
              source: diskSource as RecordingDiskSource,
              board: board,
            ),
          )
        : null;
    final devices = s == null
        ? null
        : add(
            Icons.videocam_outlined,
            'Devices',
            DevicesTab(
              setup: s,
              cameras: cameras,
              online: online,
              serverName: serverName,
              others: deviceServers,
              twoFactor: me.twoFactor,
              onChanged: board == null ? null : () => board!.refresh(),
              onSettings: onCameraSettings == null
                  ? null
                  : (c) => onCameraSettings!(context, c),
            ),
          );
    final schedules = s == null
        ? null
        : add(
            Icons.event_repeat,
            'Recording schedules',
            RecordingTemplatesTab(setup: s, cameras: cameras),
          );
    final clockSource = source;
    final clocks = clockSource is ClockSource
        ? add(
            Icons.schedule,
            'Camera clocks',
            CameraClocksTab(source: clockSource as ClockSource),
          )
        : null;
    final users = add(
      Icons.people_outline,
      'Users',
      UsersAndSessions(
        users: UsersTab(source: source, me: me, cameras: cameras),
        sessions: source is SessionSource ? source as SessionSource : null,
        startWithSessions: initialTab == SettingsTab.signedIn,
        twoFactor: me.twoFactor,
        cameras: cameras,
      ),
    );
    final eventSource = source;
    final eventDefaults = eventSource is EventPrefsSource
        ? add(
            Icons.tune,
            'Event defaults',
            EventDefaultsTab(
              source: eventSource as EventPrefsSource,
              cameras: cameras,
            ),
          )
        : null;
    final rules = add(
      Icons.rule,
      'Rules',
      RulesTab(source: source, cameras: cameras, ptz: ptz, setup: s),
    );
    final alarmSource = source;
    final alarmHandling = alarmSource is AlarmLifecycleSource
        ? add(
            Icons.notification_important_outlined,
            'Alarm handling',
            AlarmSettingsTab(source: alarmSource as AlarmLifecycleSource),
          )
        : null;
    final email = s == null
        ? null
        : add(Icons.group_outlined, 'Email groups', EmailGroupsTab(setup: s));
    final integrations = add(
      Icons.hub_outlined,
      'Integrations',
      IntegrationsTab(source: source, cameras: cameras),
    );
    final webhooks = add(
      Icons.webhook,
      'Webhooks',
      WebhooksTab(source: source),
    );
    final backup = s == null
        ? null
        : add(
            Icons.settings_backup_restore,
            'Backup',
            BackupTab(setup: s, twoFactor: me.twoFactor),
          );
    // Logs: the site logs where the server keeps them, with the audit
    // log under them.
    final auditSource = source;
    final logSource = source;
    final adminSource = source;
    final doorSource = source;
    // Which part of Logs shows: the Event history tile on the System tab
    // opens the audit log. Made with the page; LogsTab carries over what
    // shows when the page is built again.
    final logsPart = ValueNotifier<int>(
      initialTab == SettingsTab.audit ? 1 : 0,
    );
    final audit = auditSource is AuditSource
        ? add(Icons.receipt_long_outlined, 'Logs', () {
            final auditLog = AuditLogTab(
              source: auditSource as AuditSource,
              board: board,
              historyTab: auditSource is HistorySource ? system : null,
            );
            if (logSource is! SiteLogSource) return auditLog;
            return LogsTab(
              startWithAudit: initialTab == SettingsTab.audit,
              part: logsPart,
              auditLog: auditLog,
              siteLogs: SiteLogsView(
                source: logSource as SiteLogSource,
                cameras: cameras,
                openRecording: openRecording,
                integrations: () async => [
                  for (final i in await adminSource.integrations())
                    (i.id, i.name),
                ],
                accessSystems: doorSource is DoorSource
                    ? () async => [
                        for (final a
                            in await (doorSource as DoorSource).accessSystems())
                          (a.id, a.name),
                      ]
                    : null,
                users: () async => [
                  for (final u in await adminSource.users()) u.username,
                ],
              ),
            );
          }())
        : null;
    tabs[system] = (
      tabs[system].$1,
      SystemTab(
        source: source,
        cameras: cameras,
        board: board,
        auditTab: audit,
        openAudit: () => logsPart.value = 1,
        disksTab: disks,
      ),
    );

    groups['Site'] = [
      SetupTile(
        system,
        Icons.monitor_heart_outlined,
        'Server health',
        disks == null
            ? 'Storage, retention, email server and how the server is running'
            : 'Retention, email server and how the server is running',
      ),
      if (disks != null)
        SetupTile(
          disks,
          Icons.storage,
          'Recording disks',
          'Where video is kept; add a disk when it fills up',
        ),
      if (backup != null)
        SetupTile(
          backup,
          Icons.settings_backup_restore,
          'Backup and restore',
          'Save every setting to an encrypted file, or load one back',
        ),
      if (audit != null)
        SetupTile(
          audit,
          Icons.receipt_long_outlined,
          'Logs',
          logSource is SiteLogSource
              ? 'What happened to cameras, the server and doors, and who '
                    'did what'
              : 'Who signed in, what they changed and what they watched',
        ),
    ];
    groups['Cameras'] = [
      if (devices != null)
        SetupTile(
          devices,
          Icons.videocam_outlined,
          'Devices',
          'Find, replace, restart and change passwords of cameras',
        ),
      if (schedules != null)
        SetupTile(
          schedules,
          Icons.event_repeat,
          'Recording schedules',
          'Weekly plans cameras record by, such as office hours',
        ),
      if (clocks != null)
        SetupTile(
          clocks,
          Icons.schedule,
          'Camera clocks',
          'Keep every camera on the server\'s time',
        ),
      SetupTile(
        integrations,
        Icons.hub_outlined,
        'Integrations',
        'Doors, detectors, alarm panels and outputs',
      ),
    ];
    groups['People'] = [
      SetupTile(
        users,
        Icons.people_outline,
        'Users',
        'Who can sign in, their role and which cameras they see',
      ),
      if (eventDefaults != null)
        SetupTile(
          eventDefaults,
          Icons.tune,
          'Event defaults',
          'Which events each role sees, hears and has popped up',
        ),
      if (email != null)
        SetupTile(
          email,
          Icons.group_outlined,
          'Email groups',
          'Named lists of people that rules can email',
        ),
    ];
    groups['Automation'] = [
      SetupTile(
        rules,
        Icons.rule,
        'Rules',
        'When something happens, tell people or act on it',
      ),
      if (alarmHandling != null)
        SetupTile(
          alarmHandling,
          Icons.notification_important_outlined,
          'Alarm handling',
          'Priorities, outcomes and when unattended alarms escalate',
        ),
      SetupTile(
        webhooks,
        Icons.webhook,
        'Webhooks',
        'Send events to other systems over HTTPS',
      ),
    ];
    tabs[0] = (tabs[0].$1, SetupHub(groups: groups));

    return DefaultTabController(
      // Made again when Recording disks comes or goes, so the tabs keep
      // their places.
      key: ValueKey(disks != null),
      length: tabs.length,
      initialIndex: switch (initialTab) {
        SettingsTab.setup => 0,
        SettingsTab.integrations => integrations,
        SettingsTab.backup => backup ?? 0,
        SettingsTab.logs || SettingsTab.audit => audit ?? 0,
        SettingsTab.storage => disks ?? system,
        SettingsTab.signedIn => users,
      },
      child: Scaffold(
        appBar: AppBar(
          title: const Text('Server settings'),
          bottom: TabBar(
            isScrollable: true,
            tabAlignment: TabAlignment.start,
            tabs: [for (final t in tabs) t.$1],
          ),
        ),
        body: TabBarView(children: [for (final t in tabs) t.$2]),
      ),
    );
  }
}

/// How long the free disk lasts, in words: "less than a day", "about
/// 1 day", "about 12 days".
String diskDaysText(double days) {
  if (days < 1) return 'less than a day';
  final n = days.round();
  return n == 1 ? 'about 1 day' : 'about $n days';
}

String _message(Object e) => errorText(e);

void _snack(BuildContext context, String text) =>
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));

const _roles = {
  'viewer': 'Viewer: watches live video and recordings',
  'operator': 'Operator: also acknowledges alarms, exports clips, moves PTZ',
  'admin': 'Admin: also manages cameras, users, maps and settings',
};

/// A list that loads from the server, with a retry on failure.
abstract class _Loading<T, W extends StatefulWidget> extends State<W> {
  List<T>? items;
  String? error;

  Future<List<T>> fetch();

  @override
  void initState() {
    super.initState();
    load();
  }

  Future<void> load() async {
    try {
      final got = await fetch();
      if (mounted) {
        setState(() {
          items = got;
          error = null;
        });
      }
    } catch (e) {
      if (mounted) setState(() => error = _message(e));
    }
  }

  /// The loading spinner or error, or null once loaded.
  Widget? status(String what) {
    if (error != null && items == null) {
      return EmptyState(
        icon: Icons.cloud_off,
        title: 'Cannot load $what',
        message: error,
        action: OutlinedButton(onPressed: load, child: const Text('Try again')),
      );
    }
    if (items == null) return const Center(child: CircularProgressIndicator());
    return null;
  }

  /// Runs a change, then reloads; shows what went wrong if it fails.
  Future<bool> change(Future<void> Function() f) async {
    try {
      await f();
      await load();
      return true;
    } catch (e) {
      if (mounted) _snack(context, _message(e));
      return false;
    }
  }
}

/// Lists users; admins add them, change roles and passwords, and disable or
/// remove them.
class UsersTab extends StatefulWidget {
  const UsersTab({
    super.key,
    required this.source,
    required this.me,
    this.cameras = const [],
  });

  final AdminSource source;
  final User me;
  final List<Camera> cameras;

  @override
  State<UsersTab> createState() => _UsersTabState();
}

class _UsersTabState extends _Loading<UserAccount, UsersTab> {
  @override
  Future<List<UserAccount>> fetch() => widget.source.users();

  /// Runs a user change, then reloads. Servers after 0.19.0 can want the
  /// admin's password again first: [withIdentity] asks for it. False
  /// when the change failed (it says why) or the admin cancelled.
  Future<bool> _confirmed(
    Future<void> Function(String password, String code) f,
  ) async {
    try {
      final done = await withIdentity(context, (password, code) async {
        await f(password, code);
        return true;
      });
      if (done == null) return false;
      await load();
      return true;
    } catch (e) {
      if (mounted) _snack(context, _message(e));
      return false;
    }
  }

  Future<void> _add() async {
    final made = await showDialog<(String, String, String)>(
      context: context,
      builder: (_) => const _UserDialog(),
    );
    if (made == null) return;
    if (await _confirmed(
      (p, c) => widget.source.addUser(
        made.$1,
        made.$2,
        made.$3,
        confirmPassword: p,
        confirmCode: c,
      ),
    )) {
      if (mounted) _snack(context, 'Added ${made.$1}.');
    }
  }

  Future<void> _password(UserAccount u) async {
    final pw = await showDialog<String>(
      context: context,
      builder: (_) => _NewPasswordDialog(username: u.username),
    );
    if (pw == null) return;
    if (await _confirmed(
      (p, c) => widget.source.updateUser(
        u.id,
        password: pw,
        confirmPassword: p,
        confirmCode: c,
      ),
    )) {
      if (mounted) {
        _snack(context, '${u.username} has a new password and is signed out.');
      }
    }
  }

  Future<void> _twoFactorOff(UserAccount u) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Turn off two-factor sign-in for ${u.username}?'),
        content: const Text(
          'Do this when they have lost their phone. They then sign in with '
          'their password alone until they set it up again.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Turn it off'),
          ),
        ],
      ),
    );
    if (ok != true) return;
    if (await _confirmed(
      (p, c) => widget.source.updateUser(
        u.id,
        twoFactorOff: true,
        confirmPassword: p,
        confirmCode: c,
      ),
    )) {
      if (mounted) {
        _snack(context, '${u.username} signs in with a password alone now.');
      }
    }
  }

  Future<void> _cameras(UserAccount u) async {
    final picked = await showDialog<(CameraAccess?,)>(
      context: context,
      builder: (_) => CameraAccessDialog(
        username: u.username,
        cameras: widget.cameras,
        access: u.access,
      ),
    );
    if (picked == null) return;
    if (await _confirmed(
      (p, c) => widget.source.updateUser(
        u.id,
        setAccess: true,
        access: picked.$1,
        confirmPassword: p,
        confirmCode: c,
      ),
    )) {
      if (mounted) _snack(context, 'Saved the cameras ${u.username} sees.');
    }
  }

  String _accessText(UserAccount u) {
    final a = u.access;
    if (u.role == 'admin' || a == null) return 'All cameras';
    final n = widget.cameras.where(a.allows).length;
    return n == 1 ? '1 camera' : '$n cameras';
  }

  /// Signs a user out on every device, for a lost laptop or a token that
  /// got out; their account stays as it is.
  Future<void> _endSessions(UserAccount u) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Sign ${u.username} out everywhere?'),
        content: Text(
          'Every app and device signed in as ${u.username} is signed out '
          'and must sign in again. Their password, role and cameras stay '
          'as they are. Use it for a lost laptop or phone.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('End sessions'),
          ),
        ],
      ),
    );
    if (ok != true || !mounted) return;
    try {
      final n = await withIdentity(
        context,
        (p, c) => widget.source.endUserSessions(
          u.id,
          confirmPassword: p,
          confirmCode: c,
        ),
      );
      if (n == null || !mounted) return;
      _snack(
        context,
        n == 0
            ? '${u.username} was not signed in anywhere.'
            : n == 1
            ? 'Signed ${u.username} out of 1 session.'
            : 'Signed ${u.username} out of $n sessions.',
      );
    } catch (e) {
      if (!mounted) return;
      _snack(
        context,
        olderServer(e)
            ? 'This server is older than 0.19 and can’t end sessions. '
                  'Set a new password for ${u.username} instead: that signs '
                  'them out everywhere.'
            : _message(e),
      );
    }
  }

  Future<void> _remove(UserAccount u) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Remove ${u.username}?'),
        content: const Text(
          'They are signed out and can no longer sign in. The audit log keeps '
          'what they did.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Keep user'),
          ),
          FilledButton(
            style: FilledButton.styleFrom(
              backgroundColor: Theme.of(context).colorScheme.error,
              foregroundColor: Theme.of(context).colorScheme.onError,
            ),
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Remove user'),
          ),
        ],
      ),
    );
    if (ok == true) {
      await _confirmed(
        (p, c) =>
            widget.source.deleteUser(u.id, confirmPassword: p, confirmCode: c),
      );
    }
  }

  @override
  Widget build(BuildContext context) {
    final wait = status('users');
    final theme = Theme.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 16, 16, 8),
          child: Align(
            alignment: Alignment.centerLeft,
            child: FilledButton.icon(
              onPressed: _add,
              icon: const Icon(Icons.person_add_alt),
              label: const Text('Add user'),
            ),
          ),
        ),
        Expanded(
          child:
              wait ??
              RefreshIndicator(
                onRefresh: load,
                child: ListView(
                  children: [
                    for (final u in items!)
                      ListTile(
                        minTileHeight: 56,
                        leading: Icon(
                          u.disabled ? Icons.person_off_outlined : Icons.person,
                        ),
                        title: Text(
                          u.username == widget.me.username
                              ? '${u.username} (you)'
                              : u.username,
                        ),
                        subtitle: Text(
                          [
                            '${u.role[0].toUpperCase()}${u.role.substring(1)}',
                            _accessText(u),
                            if (u.twoFactor) 'Two-factor sign-in',
                            if (u.disabled) 'Cannot sign in',
                          ].join(' · '),
                          style: u.disabled
                              ? TextStyle(color: theme.colorScheme.error)
                              : null,
                        ),
                        trailing: u.username == widget.me.username
                            ? null
                            : PopupMenuButton<String>(
                                tooltip: 'Change ${u.username}',
                                onSelected: (v) => switch (v) {
                                  'password' => _password(u),
                                  'cameras' => _cameras(u),
                                  '2fa-off' => _twoFactorOff(u),
                                  'sessions' => _endSessions(u),
                                  'disable' => _confirmed(
                                    (p, c) => widget.source.updateUser(
                                      u.id,
                                      disabled: !u.disabled,
                                      confirmPassword: p,
                                      confirmCode: c,
                                    ),
                                  ),
                                  'remove' => _remove(u),
                                  _ => _confirmed(
                                    (p, c) => widget.source.updateUser(
                                      u.id,
                                      role: v,
                                      confirmPassword: p,
                                      confirmCode: c,
                                    ),
                                  ),
                                },
                                itemBuilder: (_) => [
                                  for (final r in _roles.keys)
                                    CheckedPopupMenuItem(
                                      value: r,
                                      checked: u.role == r,
                                      child: Text(
                                        'Make ${r[0].toUpperCase()}${r.substring(1)}',
                                      ),
                                    ),
                                  const PopupMenuDivider(),
                                  if (u.role != 'admin')
                                    const PopupMenuItem(
                                      value: 'cameras',
                                      child: Text('Choose cameras'),
                                    ),
                                  const PopupMenuItem(
                                    value: 'password',
                                    child: Text('Set a new password'),
                                  ),
                                  if (u.twoFactor)
                                    const PopupMenuItem(
                                      value: '2fa-off',
                                      child: Text(
                                        'Turn off two-factor sign-in',
                                      ),
                                    ),
                                  const PopupMenuItem(
                                    value: 'sessions',
                                    child: Text('End sessions'),
                                  ),
                                  PopupMenuItem(
                                    value: 'disable',
                                    child: Text(
                                      u.disabled
                                          ? 'Allow sign-in'
                                          : 'Stop sign-in',
                                    ),
                                  ),
                                  const PopupMenuItem(
                                    value: 'remove',
                                    child: Text('Remove user'),
                                  ),
                                ],
                              ),
                      ),
                  ],
                ),
              ),
        ),
      ],
    );
  }
}

class _UserDialog extends StatefulWidget {
  const _UserDialog();

  @override
  State<_UserDialog> createState() => _UserDialogState();
}

class _UserDialogState extends State<_UserDialog> {
  final _name = TextEditingController();
  final _pw = TextEditingController();
  String _role = 'viewer';
  String? _nameError, _pwError;

  @override
  void dispose() {
    _name.dispose();
    _pw.dispose();
    super.dispose();
  }

  void _save() {
    final name = _name.text.trim();
    setState(() {
      _nameError = name.isEmpty ? 'Give a username.' : null;
      _pwError = _pw.text.length < 10 ? 'At least 10 characters.' : null;
    });
    if (_nameError == null && _pwError == null) {
      Navigator.pop(context, (name, _pw.text, _role));
    }
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: const Text('Add user'),
    content: SizedBox(
      width: 420,
      child: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            TextField(
              controller: _name,
              autofocus: true,
              style: AmaxType.field,
              decoration: InputDecoration(
                labelText: 'Username',
                errorText: _nameError,
              ),
            ),
            const SizedBox(height: 16),
            TextField(
              controller: _pw,
              obscureText: true,
              style: AmaxType.field,
              decoration: InputDecoration(
                labelText: 'Password',
                helperText: 'At least 10 characters. Tell them separately.',
                errorText: _pwError,
              ),
            ),
            const SizedBox(height: 16),
            Text('Role', style: Theme.of(context).textTheme.labelLarge),
            RadioGroup<String>(
              groupValue: _role,
              onChanged: (v) => setState(() => _role = v ?? _role),
              child: Column(
                children: [
                  for (final e in _roles.entries)
                    RadioListTile<String>(
                      value: e.key,
                      contentPadding: EdgeInsets.zero,
                      title: Text(e.value),
                    ),
                ],
              ),
            ),
          ],
        ),
      ),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(onPressed: _save, child: const Text('Add user')),
    ],
  );
}

class _NewPasswordDialog extends StatefulWidget {
  const _NewPasswordDialog({required this.username});

  final String username;

  @override
  State<_NewPasswordDialog> createState() => _NewPasswordDialogState();
}

class _NewPasswordDialogState extends State<_NewPasswordDialog> {
  final _pw = TextEditingController();
  String? _error;

  @override
  void dispose() {
    _pw.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: Text('New password for ${widget.username}'),
    content: TextField(
      controller: _pw,
      autofocus: true,
      obscureText: true,
      style: AmaxType.field,
      decoration: InputDecoration(
        labelText: 'New password',
        helperText: 'They are signed out everywhere.',
        errorText: _error,
      ),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(
        onPressed: () {
          if (_pw.text.length < 10) {
            setState(() => _error = 'At least 10 characters.');
          } else {
            Navigator.pop(context, _pw.text);
          }
        },
        child: const Text('Set password'),
      ),
    ],
  );
}

/// Event families a webhook can choose, with what each covers.
const webhookFamilies = {
  '*': 'Everything',
  'alarm.*':
      'Alarms: started, ended, taken, acknowledged, resolved, snoozed, '
      'forwarded and escalated',
  'incident.*': 'Incidents opened, changed or closed',
  'camera.*': 'Cameras: online, offline, added, changed, removed',
  'recording.*': 'Recording started or stopped',
  'security.*': 'Failed and blocked logins',
  'map.*': 'Site maps changed',
  'storage.*': 'A recording disk fills up or changes',
  'bookmark.*': 'Bookmarks added or removed',
  'health.*': 'System health: problems found and cleared',
  'media.*': 'Media server stopped or back',
};

/// Lists webhooks; admins add, pause, test and remove them.
class WebhooksTab extends StatefulWidget {
  const WebhooksTab({super.key, required this.source});

  final AdminSource source;

  @override
  State<WebhooksTab> createState() => _WebhooksTabState();
}

class _WebhooksTabState extends _Loading<Webhook, WebhooksTab> {
  @override
  Future<List<Webhook>> fetch() => widget.source.webhooks();

  Future<void> _add() async {
    final made = await showDialog<(String, List<String>)>(
      context: context,
      builder: (_) => const _WebhookDialog(),
    );
    if (made == null) return;
    Webhook? hook;
    if (!await change(
      () async => hook = await widget.source.addWebhook(made.$1, made.$2),
    )) {
      return;
    }
    if (!mounted || hook == null || hook!.secret.isEmpty) return;
    await showDialog<void>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Webhook added'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            const Text(
              'Every delivery is signed with this secret. Copy it to the '
              'receiving system now: it is not shown again.',
            ),
            const SizedBox(height: 16),
            SelectableText(
              hook!.secret,
              style: const TextStyle(fontFamily: 'monospace'),
            ),
          ],
        ),
        actions: [
          TextButton.icon(
            onPressed: () {
              Clipboard.setData(ClipboardData(text: hook!.secret));
              _snack(context, 'Secret copied.');
            },
            icon: const Icon(Icons.copy),
            label: const Text('Copy secret'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context),
            child: const Text('Done'),
          ),
        ],
      ),
    );
  }

  Future<void> _test(Webhook h) async {
    _snack(context, 'Sending a test event to ${h.url}...');
    final err = await widget.source.testWebhook(h.id);
    if (!mounted) return;
    ScaffoldMessenger.of(context).hideCurrentSnackBar();
    _snack(context, err == null ? 'Delivered.' : 'Not delivered: $err');
  }

  @override
  Widget build(BuildContext context) {
    final wait = status('webhooks');
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 16, 16, 8),
          child: Row(
            children: [
              FilledButton.icon(
                onPressed: _add,
                icon: const Icon(Icons.add_link),
                label: const Text('Add webhook'),
              ),
              const Spacer(),
              // How deliveries go changes as events are sent.
              IconButton(
                tooltip: 'Check again',
                onPressed: load,
                icon: const Icon(Icons.refresh),
              ),
            ],
          ),
        ),
        Expanded(
          child:
              wait ??
              (items!.isEmpty
                  ? const EmptyState(
                      icon: Icons.webhook,
                      title: 'No webhooks',
                      message:
                          'A webhook sends events, such as alarms, to another '
                          'system as they happen.',
                    )
                  : ListView(
                      children: [
                        for (final h in items!)
                          ListTile(
                            minTileHeight: 56,
                            title: Text(
                              h.url,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                            ),
                            subtitle: _WebhookState(h),
                            trailing: Row(
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                Switch(
                                  value: h.enabled,
                                  onChanged: (v) => change(
                                    () => widget.source.setWebhookEnabled(
                                      h.id,
                                      v,
                                    ),
                                  ),
                                ),
                                PopupMenuButton<String>(
                                  tooltip: 'More for this webhook',
                                  onSelected: (v) => v == 'test'
                                      ? _test(h)
                                      : change(
                                          () =>
                                              widget.source.deleteWebhook(h.id),
                                        ),
                                  itemBuilder: (_) => const [
                                    PopupMenuItem(
                                      value: 'test',
                                      child: Text('Send a test event'),
                                    ),
                                    PopupMenuItem(
                                      value: 'remove',
                                      child: Text('Remove webhook'),
                                    ),
                                  ],
                                ),
                              ],
                            ),
                          ),
                      ],
                    )),
        ),
      ],
    );
  }
}

/// How a webhook's deliveries go, in words: when one last got through,
/// how many events wait and how many were given up. Empty for servers
/// before 0.19, which don't say.
String webhookDelivery(Webhook h, DateTime now) {
  if (!h.reportsDelivery) return '';
  String events(int n) => n == 1 ? '1 event' : '$n events';
  final ok = h.lastSuccess;
  final pending = h.pending ?? 0, failed = h.failed ?? 0;
  return [
    ok == null ? 'Nothing delivered yet' : 'Delivered ${formatAgo(ok, now)}',
    if (pending > 0) '${events(pending)} waiting',
    if (failed > 0) '${events(failed)} given up',
  ].join(' · ');
}

/// When a webhook's delivery last failed and why, in words; empty when
/// none has.
String webhookFailure(Webhook h, DateTime now) {
  final bad = h.lastFailure;
  if (bad == null) return '';
  return 'Last failed ${formatAgo(bad, now)}'
      '${h.lastError.isEmpty ? '' : ': ${h.lastError}'}';
}

/// A webhook's events and how its deliveries go. A failure since the
/// last delivery shows with a warning icon in the fault colour.
class _WebhookState extends StatelessWidget {
  const _WebhookState(this.hook);

  final Webhook hook;

  @override
  Widget build(BuildContext context) {
    final h = hook;
    final now = DateTime.now();
    final delivery = webhookDelivery(h, now);
    final failure = webhookFailure(h, now);
    final fault = StateColors.read(context).fault;
    final small = Theme.of(context).textTheme.bodySmall;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text([h.events.join(', '), if (!h.enabled) 'Paused'].join(' · ')),
        if (delivery.isNotEmpty) Text(delivery, style: small),
        if (failure.isNotEmpty)
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              if (h.failing) ...[
                Icon(Icons.warning_amber, size: 16, color: fault),
                const SizedBox(width: 4),
              ],
              Expanded(
                child: Text(
                  failure,
                  style: h.failing ? small?.copyWith(color: fault) : small,
                ),
              ),
            ],
          ),
      ],
    );
  }
}

class _WebhookDialog extends StatefulWidget {
  const _WebhookDialog();

  @override
  State<_WebhookDialog> createState() => _WebhookDialogState();
}

class _WebhookDialogState extends State<_WebhookDialog> {
  final _url = TextEditingController();
  final _chosen = <String>{'alarm.*'};
  String? _error;

  @override
  void dispose() {
    _url.dispose();
    super.dispose();
  }

  void _save() {
    final url = _url.text.trim();
    final u = Uri.tryParse(url);
    if (u == null ||
        !(u.isScheme('https') || u.isScheme('http')) ||
        u.host.isEmpty) {
      setState(() => _error = 'Give a full address starting with https://');
      return;
    }
    if (_chosen.isEmpty) {
      setState(() => _error = 'Choose at least one kind of event.');
      return;
    }
    Navigator.pop(context, (
      url,
      _chosen.contains('*') ? ['*'] : _chosen.toList(),
    ));
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: const Text('Add webhook'),
    content: SizedBox(
      width: 460,
      child: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            TextField(
              controller: _url,
              autofocus: true,
              keyboardType: TextInputType.url,
              style: AmaxType.field,
              decoration: InputDecoration(
                labelText: 'Address',
                hintText: 'https://example.com/hooks/vms',
                errorText: _error,
              ),
            ),
            const SizedBox(height: 16),
            Text('Send', style: Theme.of(context).textTheme.labelLarge),
            for (final e in webhookFamilies.entries)
              CheckboxListTile(
                contentPadding: EdgeInsets.zero,
                value: _chosen.contains(e.key),
                onChanged: (v) => setState(
                  () => v == true ? _chosen.add(e.key) : _chosen.remove(e.key),
                ),
                title: Text(e.value),
              ),
          ],
        ),
      ),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(onPressed: _save, child: const Text('Add webhook')),
    ],
  );
}

/// Asks for the current password and a new one, twice, and with
/// [twoFactor] the code from the user's authenticator app. Returns
/// (current, new, code); the code is empty without two-factor sign-in.
class ChangePasswordDialog extends StatefulWidget {
  const ChangePasswordDialog({super.key, this.twoFactor = false});

  /// The user signs in with an authenticator app too, so changing the
  /// password takes a code from it.
  final bool twoFactor;

  @override
  State<ChangePasswordDialog> createState() => _ChangePasswordDialogState();
}

class _ChangePasswordDialogState extends State<ChangePasswordDialog> {
  final _current = TextEditingController();
  final _new = TextEditingController();
  final _again = TextEditingController();
  final _code = TextEditingController();
  String? _error;

  @override
  void dispose() {
    _current.dispose();
    _new.dispose();
    _again.dispose();
    _code.dispose();
    super.dispose();
  }

  void _save() {
    String? err;
    if (_current.text.isEmpty) {
      err = 'Give your current password.';
    } else if (_new.text.length < 10) {
      err = 'The new password needs at least 10 characters.';
    } else if (_new.text != _again.text) {
      err = 'The new passwords are not the same.';
    }
    final code = widget.twoFactor ? _code.text.replaceAll(' ', '') : '';
    if (err == null && widget.twoFactor && code.isEmpty) {
      err = 'Enter the code from your authenticator app.';
    }
    if (err != null) {
      setState(() => _error = err);
      return;
    }
    Navigator.pop(context, (_current.text, _new.text, code));
  }

  @override
  Widget build(BuildContext context) {
    Widget field(TextEditingController c, String label, {bool first = false}) =>
        Padding(
          padding: const EdgeInsets.only(bottom: 16),
          child: TextField(
            controller: c,
            autofocus: first,
            obscureText: true,
            style: AmaxType.field,
            decoration: InputDecoration(labelText: label),
          ),
        );
    return AlertDialog(
      title: const Text('Change your password'),
      content: SizedBox(
        width: 400,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            field(_current, 'Current password', first: true),
            field(_new, 'New password (at least 10 characters)'),
            field(_again, 'New password again'),
            if (widget.twoFactor)
              Padding(
                padding: const EdgeInsets.only(bottom: 16),
                child: TextField(
                  controller: _code,
                  keyboardType: TextInputType.number,
                  autofillHints: const [AutofillHints.oneTimeCode],
                  style: AmaxType.field,
                  decoration: const InputDecoration(
                    labelText: 'Code from your authenticator app',
                  ),
                ),
              ),
            const Text('Your other devices will be signed out.'),
            if (_error != null) ...[
              const SizedBox(height: 8),
              Text(
                _error!,
                style: TextStyle(color: Theme.of(context).colorScheme.error),
              ),
            ],
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(onPressed: _save, child: const Text('Change password')),
      ],
    );
  }
}

/// Disk space, recordings by camera and how long the disk can keep them.
class SystemTab extends StatefulWidget {
  const SystemTab({
    super.key,
    required this.source,
    this.cameras = const [],
    this.board,
    this.auditTab,
    this.openAudit,
    this.disksTab,
  });

  final AdminSource source;

  /// The Audit log tab, which keeps its own setting for how long entries
  /// are kept; null leaves the pointer to it out.
  final int? auditTab;

  /// The Recording disks tab, where disks are added and stopped; null
  /// leaves the pointer to it out.
  final int? disksTab;

  /// Shows the audit log part of the Logs tab before the pointer opens
  /// it; null opens the tab as it is.
  final VoidCallback? openAudit;

  /// Live events, so settings other admins change show; null leaves that
  /// out.
  final Board? board;

  /// The cameras, to take training pictures from.
  final List<Camera> cameras;

  @override
  State<SystemTab> createState() => _SystemTabState();
}

class _SystemTabState extends State<SystemTab> {
  SystemInfo? _info;
  SearchModelStatus? _model;
  String? _error;
  Timer? _poll;
  int _storageSeen = 0;

  @override
  void dispose() {
    _poll?.cancel();
    widget.board?.removeListener(_onBoard);
    super.dispose();
  }

  /// A recording disk changed or filled up: read the figures again.
  void _onBoard() {
    final v = widget.board!.storageVersion;
    if (v == _storageSeen) return;
    _storageSeen = v;
    _load();
  }

  Future<void> _loadModel() async {
    try {
      final m = await widget.source.searchModel();
      if (!mounted) return;
      setState(() => _model = m);
      _poll?.cancel();
      if (m.busy) _poll = Timer(const Duration(seconds: 2), _loadModel);
    } catch (_) {
      // Older servers have no search model; leave the section out.
    }
  }

  Future<void> _download() async {
    try {
      final m = await widget.source.downloadSearchModel();
      if (mounted) setState(() => _model = m);
      _loadModel();
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text(_message(e))));
      }
    }
  }

  Widget _searchModelTile(SearchModelStatus m) {
    String n(int v) => MaterialLocalizations.of(context).formatDecimal(v);
    final (String title, String body, Widget? action) = switch (m.state) {
      'missing' => (
        'Free-text search is off',
        'Download the search model (about 420 MB) to search footage in any '
            'words, such as "hi-vis vest" or "dog", and to find people and '
            'vehicles that look like one you pick. It runs on this server; '
            'nothing is sent anywhere.',
        FilledButton.tonal(onPressed: _download, child: const Text('Download')),
      ),
      'downloading' => (
        'Downloading the search model',
        m.total > 0
            ? '${formatBytes(m.done)} of ${formatBytes(m.total)}'
            : formatBytes(m.done),
        null,
      ),
      'loading' => ('Loading the search model', 'Almost ready.', null),
      'ready' => (
        'Free-text search is on',
        '${n(m.indexed)} pictures searchable'
            '${m.waiting > 0 ? ', ${n(m.waiting)} waiting to be looked at' : ''}.',
        null,
      ),
      'failed' => (
        'The search model could not be set up',
        m.error,
        OutlinedButton(onPressed: _download, child: const Text('Try again')),
      ),
      _ => ('', '', null),
    };
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        ListTile(
          contentPadding: EdgeInsets.zero,
          leading: const Icon(Icons.manage_search),
          title: Text(title),
          subtitle: Text(body),
          trailing: action,
        ),
        if (m.state == 'downloading')
          LinearProgressIndicator(
            value: m.total > 0 ? m.done / m.total : null,
            semanticsLabel: 'Download progress',
          ),
      ],
    );
  }

  @override
  void initState() {
    super.initState();
    _storageSeen = widget.board?.storageVersion ?? 0;
    widget.board?.addListener(_onBoard);
    _load();
  }

  @override
  void didUpdateWidget(SystemTab old) {
    super.didUpdateWidget(old);
    if (old.board != widget.board) {
      old.board?.removeListener(_onBoard);
      widget.board?.addListener(_onBoard);
    }
  }

  Future<void> _load() async {
    _loadModel();
    try {
      final info = await widget.source.systemInfo();
      if (mounted) {
        setState(() {
          _info = info;
          _error = null;
        });
      }
    } catch (e) {
      if (mounted) setState(() => _error = _message(e));
    }
  }

  @override
  Widget build(BuildContext context) {
    final info = _info;
    if (info == null) {
      return Center(
        child: _error == null
            ? const CircularProgressIndicator()
            : Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text('Could not load the system status: $_error'),
                  const SizedBox(height: 12),
                  OutlinedButton(
                    onPressed: _load,
                    child: const Text('Try again'),
                  ),
                ],
              ),
      );
    }
    final theme = Theme.of(context);
    final muted = theme.textTheme.bodyMedium?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    final loc = MaterialLocalizations.of(context);
    final cams = [...info.cameras]..sort((a, b) => b.bytes.compareTo(a.bytes));
    final days = info.daysOfSpace;
    // Recording disks (servers from 0.22): the figures are the pool's.
    final disks = info.disks;
    final diskLabels = {
      for (final d in disks ?? const <RecordingDisk>[]) d.id: d.label,
    };
    final several = (disks?.where((d) => d.takesRecordings).length ?? 0) > 1;
    return RefreshIndicator(
      onRefresh: _load,
      child: LayoutBuilder(
        builder: (context, box) => ListView(
          // Keep lines a readable length on wide screens.
          padding: EdgeInsets.symmetric(
            horizontal: box.maxWidth > 932 ? (box.maxWidth - 900) / 2 : 16,
            vertical: 16,
          ),
          children: [
            Row(
              children: [
                Expanded(
                  child: Text(
                    'Server ${info.version}'
                    '${info.startedAt == null ? '' : ', running since ${loc.formatMediumDate(info.startedAt!)} ${loc.formatTimeOfDay(TimeOfDay.fromDateTime(info.startedAt!))}'}',
                    style: muted,
                  ),
                ),
                IconButton(
                  tooltip: 'Check again',
                  onPressed: _load,
                  icon: const Icon(Icons.refresh),
                ),
              ],
            ),
            if (widget.source case final ServerLogSource logs)
              ListTile(
                contentPadding: EdgeInsets.zero,
                leading: const Icon(Icons.article_outlined),
                title: const Text('Server log'),
                subtitle: const Text(
                  'What the server and its cameras are doing, including '
                  'why live video or a camera fails.',
                ),
                trailing: const Icon(Icons.chevron_right),
                onTap: () => Navigator.of(context).push(
                  MaterialPageRoute<void>(
                    builder: (_) => ServerLogPage(source: logs),
                  ),
                ),
              ),
            if (widget.source case final HistorySource history)
              HistoryRetentionTile(
                source: history,
                board: widget.board,
                auditTab: widget.auditTab,
                openAudit: widget.openAudit,
              ),
            ListTile(
              contentPadding: EdgeInsets.zero,
              leading: Icon(
                info.ai.accelerated ? Icons.memory : Icons.developer_board,
              ),
              title: Text('AI analytics: ${info.ai.label}'),
              subtitle: Text(
                info.ai.note.isNotEmpty
                    ? info.ai.note
                    : info.ai.accelerated
                    ? 'Detection and search use the accelerator.'
                    : 'Runs on the processor. A graphics card would let more '
                          'cameras be checked at once and index footage faster.',
              ),
            ),
            if (_model != null && _model!.state != 'off')
              _searchModelTile(_model!),
            if (widget.source case final TrainingSource t)
              SiteDetectorTile(source: t, cameras: widget.cameras),
            if (!info.mediaAvailable)
              const ListTile(
                leading: Icon(Icons.videocam_off_outlined),
                title: Text('Recording is off'),
                subtitle: Text(
                  'MediaMTX was not found beside the server, so there is no '
                  'live video or recording.',
                ),
              ),
            // Recordings already made still play and are kept without
            // MediaMTX on servers with recording disks.
            if (info.mediaAvailable || disks != null) ...[
              Text(
                disks == null ? 'Recordings disk' : 'Recording disks',
                style: theme.textTheme.titleMedium,
              ),
              const SizedBox(height: 8),
              if (info.diskTotal > 0) ...[
                ClipRRect(
                  borderRadius: BorderRadius.circular(4),
                  child: LinearProgressIndicator(
                    value: 1 - info.diskFree / info.diskTotal,
                    minHeight: 12,
                    color: info.diskLow ? theme.colorScheme.error : null,
                    semanticsLabel: 'Disk used',
                  ),
                ),
                const SizedBox(height: 8),
                Text(
                  '${formatBytes(info.diskFree)} free of '
                  '${formatBytes(info.diskTotal)}'
                  '${disks == null ? '' : ' on ${several ? '${disks.where((d) => d.takesRecordings).length} disks' : '1 disk'}'}. '
                  'Recordings use ${formatBytes(info.recordingsBytes)}.',
                ),
                if (info.diskLow)
                  Padding(
                    padding: const EdgeInsets.only(top: 8),
                    child: Row(
                      children: [
                        Icon(
                          Icons.warning_amber,
                          color: theme.colorScheme.error,
                          size: 20,
                        ),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Text(
                            '${several ? 'The disks are' : 'The disk is'} nearly full. Below '
                            '${formatBytes(info.minFree)} free, the oldest '
                            'recordings are deleted early.',
                            style: TextStyle(color: theme.colorScheme.error),
                          ),
                        ),
                      ],
                    ),
                  ),
              ],
              const SizedBox(height: 4),
              Text(
                [
                      if (info.retentionDays > 0)
                        'Recordings are kept for ${info.retentionDays} days',
                      if (info.minFree > 0)
                        'at least ${formatBytes(info.minFree)} is kept free',
                      if (days != null)
                        'at the current rate ${several ? 'the disks hold' : 'the disk holds'} '
                            '${diskDaysText(days)}'
                            '${info.retentionDays > 0 && days < info.retentionDays ? ', so the oldest are deleted before ${info.retentionDays} days' : ''}',
                    ]
                    .join(', ')
                    .replaceFirstMapped(
                      RegExp('^.'),
                      (m) => m[0]!.toUpperCase(),
                    ),
                style: muted,
              ),
              if (disks != null)
                for (final l in diskProblemLines(disks))
                  Padding(
                    padding: const EdgeInsets.only(top: 6),
                    child: Row(
                      children: [
                        Icon(
                          Icons.warning_amber,
                          color: theme.colorScheme.error,
                          size: 20,
                        ),
                        const SizedBox(width: 8),
                        Expanded(child: Text(l)),
                      ],
                    ),
                  ),
              if (disks != null && widget.disksTab != null)
                OtherTabLine(
                  icon: Icons.storage,
                  text:
                      'Add a disk, or stop one taking recordings, in '
                      'Recording disks.',
                  action: 'Open recording disks',
                  tab: widget.disksTab!,
                ),
              const SizedBox(height: 24),
              Text('Recordings by camera', style: theme.textTheme.titleMedium),
              const SizedBox(height: 4),
              for (final c in cams)
                ListTile(
                  contentPadding: EdgeInsets.zero,
                  leading: const Icon(Icons.videocam_outlined),
                  title: Text(c.name.isEmpty ? 'Camera ${c.cameraId}' : c.name),
                  subtitle: Text(
                    c.bytes == 0
                        ? 'Nothing recorded yet'
                        : [
                                'Since ${loc.formatMediumDate(c.oldest!)}',
                                if (c.perDay > 0)
                                  'about ${formatBytes(c.perDay)} a day',
                              ].join(', ') +
                              switch (c.recordsOn['hi'] ?? c.recordsOn['lo']) {
                                final int id when disks != null =>
                                  ' · records on ${diskLabels[id] ?? 'Disk $id'}',
                                _ => '',
                              },
                  ),
                  trailing: Text(
                    formatBytes(c.bytes),
                    style: theme.textTheme.bodyMedium,
                  ),
                ),
              if (info.removedCamerasBytes > 0)
                ListTile(
                  contentPadding: EdgeInsets.zero,
                  leading: const Icon(Icons.delete_outline),
                  title: const Text('Removed cameras'),
                  subtitle: const Text(
                    'Deleted once they are older than the retention period',
                  ),
                  trailing: Text(
                    formatBytes(info.removedCamerasBytes),
                    style: theme.textTheme.bodyMedium,
                  ),
                ),
            ],
            if (widget.source case final StreamingSource st)
              StreamingSection(source: st),
            const SizedBox(height: 24),
            RemoteAccessSection(source: widget.source),
          ],
        ),
      ),
    );
  }
}

/// Picks the cameras a user sees: all of them, or chosen groups and
/// cameras. It pops a one-item record: (null,) for all cameras.
class CameraAccessDialog extends StatefulWidget {
  const CameraAccessDialog({
    super.key,
    required this.username,
    required this.cameras,
    this.access,
  });

  final String username;
  final List<Camera> cameras;
  final CameraAccess? access;

  @override
  State<CameraAccessDialog> createState() => _CameraAccessDialogState();
}

class _CameraAccessDialogState extends State<CameraAccessDialog> {
  late bool _all = widget.access == null;
  late final Set<String> _groups = {...?widget.access?.groups};
  late final Set<int> _cams = {...?widget.access?.cameras};

  /// Every group and parent group the cameras are in, sorted.
  List<String> get _allGroups {
    final out = <String>{};
    for (final c in widget.cameras) {
      final parts = c.group.split('/');
      for (var i = 1; i <= parts.length; i++) {
        final g = parts.take(i).join('/');
        if (g.isNotEmpty) out.add(g);
      }
    }
    return out.toList()..sort();
  }

  CameraAccess get _access =>
      CameraAccess(cameras: _cams.toList()..sort(), groups: _groups.toList());

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final cams = [
      ...widget.cameras,
    ]..sort((a, b) => '${a.group}/${a.name}'.compareTo('${b.group}/${b.name}'));
    final byGroup = _access;
    final count = widget.cameras.where(byGroup.allows).length;
    return AlertDialog(
      title: Text('Cameras ${widget.username} sees'),
      scrollable: true,
      content: SizedBox(
        width: 420,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              title: const Text('All cameras'),
              subtitle: const Text('Including cameras added later'),
              value: _all,
              onChanged: (v) => setState(() => _all = v),
            ),
            if (!_all) ...[
              const Divider(),
              Text(
                'They see $count of ${widget.cameras.length} cameras. A group '
                'includes its subgroups and cameras added to it later.',
                style: theme.textTheme.bodySmall,
              ),
              if (_allGroups.isNotEmpty) ...[
                const SizedBox(height: 8),
                Text('Groups', style: theme.textTheme.titleSmall),
                for (final g in _allGroups)
                  CheckboxListTile(
                    contentPadding: EdgeInsets.zero,
                    controlAffinity: ListTileControlAffinity.leading,
                    title: Text(g),
                    value: _groups.contains(g),
                    onChanged: (v) => setState(
                      () => v == true ? _groups.add(g) : _groups.remove(g),
                    ),
                  ),
              ],
              const SizedBox(height: 8),
              Text('Cameras', style: theme.textTheme.titleSmall),
              if (cams.isEmpty)
                const Padding(
                  padding: EdgeInsets.symmetric(vertical: 8),
                  child: Text('There are no cameras yet.'),
                ),
              for (final c in cams)
                Builder(
                  builder: (context) {
                    // A camera in a chosen group is in by its group.
                    final inGroup = CameraAccess(groups: _groups.toList())
                        .allows(c);
                    return CheckboxListTile(
                      contentPadding: EdgeInsets.zero,
                      controlAffinity: ListTileControlAffinity.leading,
                      title: Text(c.name.isEmpty ? 'Camera ${c.id}' : c.name),
                      subtitle: Text(
                        [
                          if (c.group.isNotEmpty) c.group,
                          if (inGroup) 'in by its group',
                        ].join(' · '),
                      ),
                      value: inGroup || _cams.contains(c.id),
                      onChanged: inGroup
                          ? null
                          : (v) => setState(
                              () => v == true
                                  ? _cams.add(c.id)
                                  : _cams.remove(c.id),
                            ),
                    );
                  },
                ),
            ],
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          onPressed: () => Navigator.pop(context, (_all ? null : _access,)),
          child: const Text('Save cameras'),
        ),
      ],
    );
  }
}

/// Remote access through a relay: the server keeps an outbound link to it,
/// so people reach the site from anywhere without opening ports.
class RemoteAccessSection extends StatefulWidget {
  const RemoteAccessSection({super.key, required this.source});

  final AdminSource source;

  @override
  State<RemoteAccessSection> createState() => _RemoteAccessSectionState();
}

class _RemoteAccessSectionState extends State<RemoteAccessSection> {
  RemoteAccess? _remote;
  String? _error;
  bool _busy = false;
  Timer? _poll;

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void dispose() {
    _poll?.cancel();
    super.dispose();
  }

  Future<void> _load() async {
    try {
      final r = await widget.source.remote();
      if (mounted) {
        setState(() {
          _remote = r;
          _error = null;
        });
        _keepChecking(r);
      }
    } catch (e) {
      if (mounted) setState(() => _error = _message(e));
    }
  }

  /// While the link is coming up or waiting for the relay owner's
  /// approval, checks every few seconds, so the page moves on by itself.
  void _keepChecking(RemoteAccess r) {
    _poll?.cancel();
    if (r.enabled && !r.online) {
      _poll = Timer(const Duration(seconds: 5), () {
        if (mounted) _load();
      });
    }
  }

  void _show(RemoteAccess r) {
    setState(() => _remote = r);
    // The link takes a moment to come up.
    _poll?.cancel();
    _poll = Timer(const Duration(seconds: 2), () {
      if (mounted) _load();
    });
  }

  Future<void> _edit() async {
    final r = await showDialog<RemoteAccess>(
      context: context,
      builder: (_) => _RemoteDialog(source: widget.source, current: _remote!),
    );
    if (r != null && mounted) _show(r);
  }

  /// Turns remote access on through the built-in relay.
  Future<void> _turnOn() async {
    setState(() => _busy = true);
    try {
      final r = await widget.source.setRemote(_remote!.defaultRelay);
      if (mounted) _show(r);
    } catch (e) {
      if (mounted) _snack(context, 'Could not turn it on: ${_message(e)}');
    }
    if (mounted) setState(() => _busy = false);
  }

  Future<void> _enterCode() async {
    final r = await showDialog<RemoteAccess>(
      context: context,
      builder: (_) =>
          _EnrolCodeDialog(source: widget.source, current: _remote!),
    );
    if (r != null && mounted) _show(r);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final muted = theme.textTheme.bodyMedium?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    final r = _remote;
    final children = <Widget>[
      Text('Remote access', style: theme.textTheme.titleMedium),
      const SizedBox(height: 4),
      Text(
        'Watch from anywhere without opening ports: the server connects out '
        'to a relay, and video is end-to-end encrypted. Sign-in and '
        'two-factor still apply.',
        style: muted,
      ),
      const SizedBox(height: 8),
    ];
    if (r == null) {
      children.add(
        _error == null
            ? const LinearProgressIndicator()
            : Row(
                children: [
                  Expanded(child: Text('Could not load it: $_error')),
                  OutlinedButton(
                    onPressed: _load,
                    child: const Text('Try again'),
                  ),
                ],
              ),
      );
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: children,
      );
    }
    final (icon, title, subtitle) = !r.enabled
        ? (
            Icons.cloud_off_outlined,
            'Off',
            'Only reachable on the site network',
          )
        : r.online
        ? (
            Icons.cloud_done_outlined,
            'Reachable from anywhere',
            'Through ${r.address}',
          )
        : r.pending
        ? (
            Icons.hourglass_top,
            'Waiting for approval on the relay',
            'The relay\'s owner approves this server once',
          )
        : (
            Icons.cloud_sync_outlined,
            'Not connected to the relay yet',
            r.error.isEmpty ? 'Trying ${r.address}' : r.error,
          );
    children.add(
      ListTile(
        contentPadding: EdgeInsets.zero,
        leading: Icon(icon),
        title: Text(title),
        subtitle: Text(subtitle),
        trailing: IconButton(
          tooltip: 'Check remote access',
          onPressed: _load,
          icon: const Icon(Icons.refresh),
        ),
      ),
    );
    if (!r.enabled) {
      children.add(
        Wrap(
          spacing: 8,
          runSpacing: 8,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            if (r.defaultRelay.isNotEmpty)
              FilledButton.icon(
                key: const Key('remote-turn-on'),
                onPressed: _busy ? null : _turnOn,
                icon: const Icon(Icons.cloud_upload_outlined),
                label: const Text('Turn on remote access'),
              ),
            TextButton(
              onPressed: _busy ? null : _edit,
              child: Text(
                r.defaultRelay.isEmpty
                    ? 'Set up remote access'
                    : 'Use another relay',
              ),
            ),
          ],
        ),
      );
      if (r.defaultRelay.isNotEmpty) {
        children.add(
          Padding(
            padding: const EdgeInsets.only(top: 8),
            child: Text(
              'Uses the Amax relay, ${r.defaultRelay}.',
              style: muted,
            ),
          ),
        );
      }
    } else if (r.pending) {
      children.addAll([
        Text(
          'Ask the relay\'s owner to approve the server showing this code on '
          'the relay\'s admin page, or enter an enrolment code they give you.',
          style: muted,
        ),
        const SizedBox(height: 12),
        Center(
          child: SelectableText(
            r.match,
            key: const Key('remote-match'),
            style: AmaxType.code.copyWith(
              fontSize: 32,
              fontWeight: FontWeight.w700,
              letterSpacing: 2,
            ),
          ),
        ),
        if (r.error.isNotEmpty && !r.error.startsWith('waiting')) ...[
          const SizedBox(height: 8),
          Text(r.error, style: TextStyle(color: theme.colorScheme.error)),
        ],
        const SizedBox(height: 12),
        Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            FilledButton.icon(
              onPressed: _enterCode,
              icon: const Icon(Icons.password),
              label: const Text('Enter enrolment code'),
            ),
            if (r.relayAdmin.isNotEmpty)
              OutlinedButton.icon(
                onPressed: () => launchUrl(
                  Uri.parse(r.relayAdmin),
                  mode: LaunchMode.externalApplication,
                ),
                icon: const Icon(Icons.open_in_new),
                label: const Text('Open the relay\'s admin page'),
              ),
            TextButton(onPressed: _edit, child: const Text('Change relay')),
          ],
        ),
      ]);
    } else {
      if (r.online && r.pairLink.isNotEmpty) {
        children.add(_PairCode(remote: r));
      }
      if (r.appAddress.isNotEmpty) {
        children.add(
          ListTile(
            contentPadding: EdgeInsets.zero,
            leading: const Icon(Icons.link),
            title: SelectableText(r.appAddress),
            subtitle: const Text(
              'Or type this as the server address in the app',
            ),
            trailing: TextButton.icon(
              onPressed: () {
                Clipboard.setData(ClipboardData(text: r.appAddress));
                _snack(context, 'Remote address copied');
              },
              icon: const Icon(Icons.copy),
              label: const Text('Copy'),
            ),
          ),
        );
      }
      children.add(
        Align(
          alignment: Alignment.centerLeft,
          child: OutlinedButton.icon(
            onPressed: _edit,
            icon: const Icon(Icons.settings_remote_outlined),
            label: const Text('Change remote access'),
          ),
        ),
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: children,
    );
  }
}

/// The QR code phones scan to add this site: it holds the relay and the
/// site ID (which pins the server's certificate), nothing secret.
class _PairCode extends StatelessWidget {
  const _PairCode({required this.remote});

  final RemoteAccess remote;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final code = Container(
      // A quiet zone in white, so the code scans in dark mode too.
      color: Colors.white,
      padding: const EdgeInsets.all(12),
      child: Semantics(
        label: 'QR code to add this server in the app',
        image: true,
        child: CustomPaint(
          key: const Key('remote-qr'),
          size: const Size.square(176),
          painter: QrPainter(
            data: remote.pairLink,
            version: QrVersions.auto,
            eyeStyle: const QrEyeStyle(
              eyeShape: QrEyeShape.square,
              color: Colors.black,
            ),
            dataModuleStyle: const QrDataModuleStyle(
              dataModuleShape: QrDataModuleShape.square,
              color: Colors.black,
            ),
          ),
        ),
      ),
    );
    final words = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text('Add this site to a phone', style: theme.textTheme.titleSmall),
        const SizedBox(height: 4),
        const Text(
          'In the Watchglass app, tap Scan the server\'s QR code on the sign-in '
          'page (or Servers, Add a server) and point the phone at this code. Then '
          'sign in with your own account.',
        ),
        const SizedBox(height: 8),
        TextButton.icon(
          onPressed: () {
            Clipboard.setData(ClipboardData(text: remote.pairLink));
            _snack(context, 'Link copied: paste it as the server address');
          },
          icon: const Icon(Icons.copy),
          label: const Text('Copy link for a computer'),
        ),
      ],
    );
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 8),
      child: LayoutBuilder(
        builder: (context, box) => box.maxWidth < 480
            ? Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Center(child: code),
                  const SizedBox(height: 12),
                  words,
                ],
              )
            : Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  code,
                  const SizedBox(width: 16),
                  Expanded(child: words),
                ],
              ),
      ),
    );
  }
}

/// Lets the server on a relay with a one-time code from its owner.
class _EnrolCodeDialog extends StatefulWidget {
  const _EnrolCodeDialog({required this.source, required this.current});

  final AdminSource source;
  final RemoteAccess current;

  @override
  State<_EnrolCodeDialog> createState() => _EnrolCodeDialogState();
}

class _EnrolCodeDialogState extends State<_EnrolCodeDialog> {
  final _code = TextEditingController();
  bool _saving = false;
  String? _error;

  @override
  void dispose() {
    _code.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    final code = _code.text.trim();
    if (code.isEmpty) {
      setState(() => _error = 'Enter the code from the relay\'s owner');
      return;
    }
    setState(() {
      _saving = true;
      _error = null;
    });
    try {
      final r = await widget.source.setRemote(
        widget.current.address,
        enrolCode: code,
      );
      if (mounted) Navigator.pop(context, r);
    } catch (e) {
      if (mounted) {
        setState(() {
          _saving = false;
          _error = _message(e);
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: const Text('Enrolment code'),
    content: SizedBox(
      width: 380,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            'The relay\'s owner makes a code on its admin page. It works '
            'once, for 24 hours.',
          ),
          const SizedBox(height: 12),
          TextField(
            key: const Key('enrol-code'),
            controller: _code,
            autofocus: true,
            textCapitalization: TextCapitalization.characters,
            autocorrect: false,
            onSubmitted: (_) => _saving ? null : _save(),
            decoration: InputDecoration(
              labelText: 'Code',
              hintText: 'K7QD-M2XP',
              errorText: _error,
              errorMaxLines: 3,
            ),
          ),
        ],
      ),
    ),
    actions: [
      TextButton(
        onPressed: _saving ? null : () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(
        onPressed: _saving ? null : _save,
        child: const Text('Join the relay'),
      ),
    ],
  );
}

class _RemoteDialog extends StatefulWidget {
  const _RemoteDialog({required this.source, required this.current});

  final AdminSource source;
  final RemoteAccess current;

  @override
  State<_RemoteDialog> createState() => _RemoteDialogState();
}

class _RemoteDialogState extends State<_RemoteDialog> {
  late final _address = TextEditingController(
    text: widget.current.address.isNotEmpty
        ? widget.current.address
        : widget.current.defaultRelay,
  );
  final _key = TextEditingController();
  final _code = TextEditingController();
  final _keyFocus = FocusNode();
  bool _saving = false, _keyMissing = false;
  String? _error;

  static const _why = 'The relay has changed, so enter its join key again.';

  @override
  void dispose() {
    _address.dispose();
    _key.dispose();
    _code.dispose();
    _keyFocus.dispose();
    super.dispose();
  }

  /// Whether the saved join key would go to another relay, or another
  /// port, than it was typed for: servers after 0.19.0 refuse that unless
  /// it is typed again.
  bool get _keyAgain {
    final c = widget.current;
    final address = _address.text.trim();
    return c.joinKeySet &&
        c.address.isNotEmpty &&
        address.isNotEmpty &&
        relayKey(address) != relayKey(c.address);
  }

  Future<void> _save({bool off = false}) async {
    final address = off ? '' : _address.text.trim();
    if (!off && address.isEmpty) {
      setState(() => _error = 'Enter the relay address');
      return;
    }
    final code = off ? '' : _code.text.trim();
    if (!off && _keyAgain && _key.text.trim().isEmpty && code.isEmpty) {
      setState(() => _keyMissing = true);
      _keyFocus.requestFocus();
      return;
    }
    setState(() {
      _saving = true;
      _error = null;
    });
    try {
      final r = await widget.source.setRemote(
        address,
        joinKey: off ? '' : _key.text.trim(),
        clearJoinKey: off,
        enrolCode: code,
      );
      if (mounted) Navigator.pop(context, r);
    } catch (e) {
      if (mounted) {
        setState(() {
          _saving = false;
          _error = _message(e);
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: const Text('Remote access'),
    content: SizedBox(
      width: 420,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          TextField(
            controller: _address,
            autofocus: true,
            // The join key says when another relay needs it.
            onChanged: (_) => setState(() {}),
            decoration: const InputDecoration(
              labelText: 'Relay address',
              hintText: 'relay.example.com',
              helperText: 'The relay server, with :port if it is not 443',
            ),
          ),
          const SizedBox(height: 12),
          TextField(
            key: const ValueKey('relay-enrol-code'),
            controller: _code,
            textCapitalization: TextCapitalization.characters,
            autocorrect: false,
            decoration: const InputDecoration(
              labelText: 'Enrolment code',
              hintText: 'K7QD-M2XP',
              helperText:
                  'A one-time code from the relay\'s admin page. Leave empty '
                  'to ask its owner to approve this server.',
              helperMaxLines: 3,
            ),
          ),
          const SizedBox(height: 12),
          TextField(
            key: const ValueKey('relay-join-key'),
            controller: _key,
            focusNode: _keyFocus,
            obscureText: true,
            onChanged: (_) {
              if (_keyMissing) setState(() => _keyMissing = false);
            },
            decoration: InputDecoration(
              labelText: _keyAgain ? 'Join key (required)' : 'Join key',
              helperText: _keyAgain
                  ? _why
                  : widget.current.joinKeySet
                  ? 'Leave empty to keep the saved key'
                  : 'Only for relays without an admin page',
              helperMaxLines: 2,
              errorText: _keyAgain && _keyMissing ? _why : null,
              errorMaxLines: 2,
            ),
          ),
          if (_error != null) ...[
            const SizedBox(height: 12),
            Text(
              _error!,
              style: TextStyle(color: Theme.of(context).colorScheme.error),
            ),
          ],
        ],
      ),
    ),
    actions: [
      if (widget.current.enabled)
        TextButton(
          onPressed: _saving ? null : () => _save(off: true),
          child: const Text('Turn off'),
        ),
      TextButton(
        onPressed: _saving ? null : () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(
        onPressed: _saving ? null : _save,
        child: const Text('Save'),
      ),
    ],
  );
}
