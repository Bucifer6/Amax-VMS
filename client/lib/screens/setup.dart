import 'dart:io';

import '../ui/file_dialogs.dart';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';
import 'package:path_provider/path_provider.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../ui/confirm_identity.dart';
import '../ui/theme.dart';

void _snack(BuildContext context, String text) =>
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));

/// One tile on the Setup page: a tab to open, with what it is for.
class SetupTile {
  const SetupTile(this.tab, this.icon, this.title, this.subtitle);

  /// The settings tab the tile opens.
  final int tab;
  final IconData icon;
  final String title, subtitle;
}

/// The Setup page: every admin area as a tile, in groups, so admins find
/// a setting by what it is for rather than by tab.
class SetupHub extends StatelessWidget {
  const SetupHub({super.key, required this.groups, this.serverName = ''});

  /// Tiles by group name, in order.
  final Map<String, List<SetupTile>> groups;
  final String serverName;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return ListView(
      padding: const EdgeInsets.all(24),
      children: [
        if (serverName.isNotEmpty)
          Padding(
            padding: const EdgeInsets.only(bottom: 8),
            child: Text(serverName, style: theme.textTheme.headlineSmall),
          ),
        for (final g in groups.entries) ...[
          Padding(
            padding: const EdgeInsets.only(top: 16, bottom: 12),
            child: Text(
              g.key.toUpperCase(),
              style: theme.textTheme.labelMedium?.copyWith(
                color: theme.colorScheme.primary,
                letterSpacing: 1.2,
              ),
            ),
          ),
          Wrap(
            spacing: 12,
            runSpacing: 12,
            children: [for (final t in g.value) _Tile(t)],
          ),
        ],
      ],
    );
  }
}

class _Tile extends StatelessWidget {
  const _Tile(this.t);
  final SetupTile t;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return SizedBox(
      width: 220,
      height: 148,
      child: Card(
        margin: EdgeInsets.zero,
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          key: ValueKey('setup-${t.title}'),
          onTap: () => DefaultTabController.of(context).animateTo(t.tab),
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Icon(t.icon, size: 28, color: theme.colorScheme.primary),
                const Spacer(),
                Text(t.title, style: theme.textTheme.titleSmall),
                const SizedBox(height: 2),
                Text(
                  t.subtitle,
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: theme.colorScheme.onSurfaceVariant,
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// The server's cameras as devices: how each is reached, its make, model,
/// firmware and MAC address, whether it is online and whether the server
/// talks to it securely; and cameras found on the network not added yet.
/// Admins replace a broken camera, change a camera's password or restart
/// it here.
class DevicesTab extends StatefulWidget {
  const DevicesTab({
    super.key,
    required this.setup,
    this.cameras = const [],
    this.online,
    this.onSettings,
  });

  final SetupSource setup;
  final List<Camera> cameras;

  /// Opens a camera's settings page; null hides the button.
  final void Function(Camera camera)? onSettings;

  /// Whether a camera's video is coming in; null when unknown.
  final bool? Function(int cameraId)? online;

  @override
  State<DevicesTab> createState() => _DevicesTabState();
}

class _DevicesTabState extends State<DevicesTab> {
  late final List<Camera> _cameras = [...widget.cameras]
    ..sort((a, b) => a.name.toLowerCase().compareTo(b.name.toLowerCase()));
  final Map<int, DeviceDetails> _details = {};
  final Set<int> _reading = {};
  List<DiscoveredDevice>? _found;
  bool _scanning = false;
  int? _selected;
  String _filter = '';

  @override
  void initState() {
    super.initState();
    for (final c in _cameras) {
      _read(c.id);
    }
  }

  Future<void> _read(int id) async {
    setState(() => _reading.add(id));
    try {
      final d = await widget.setup.deviceDetails(id);
      if (mounted) setState(() => _details[id] = d);
    } catch (e) {
      if (mounted) {
        setState(
          () => _details[id] = DeviceDetails(cameraId: id, error: errorText(e)),
        );
      }
    }
    if (mounted) setState(() => _reading.remove(id));
  }

  Future<void> _scan() async {
    setState(() => _scanning = true);
    try {
      final found = await widget.setup.discover();
      if (mounted) setState(() => _found = found);
    } catch (e) {
      if (mounted) _snack(context, 'Scan failed: ${errorText(e)}');
    }
    if (mounted) setState(() => _scanning = false);
  }

  /// The camera's host, from its ONVIF address.
  String _host(Camera c) => Uri.tryParse(c.deviceUrl)?.host ?? c.deviceUrl;

  bool _connected(DiscoveredDevice d) =>
      _cameras.any((c) => _host(c) == Uri.tryParse(d.address)?.host) ||
      _cameras.any((c) => _host(c) == d.address);

  Future<void> _replace(Camera c) async {
    final updated = await showDialog<Camera>(
      context: context,
      builder: (_) => ReplaceCameraDialog(setup: widget.setup, camera: c),
    );
    if (updated == null || !mounted) return;
    setState(() {
      final i = _cameras.indexWhere((x) => x.id == c.id);
      if (i >= 0) _cameras[i] = updated;
    });
    _read(c.id);
    _snack(context, '${c.name} now uses ${_host(updated)}.');
  }

  Future<void> _encryption(Camera c, CameraEncryptionSource src) async {
    final video = c.plainVideo || c.videoEncryption != 'rtsps';
    try {
      final updated = await src.setCameraEncryption(c.id, video: video);
      if (!mounted) return;
      setState(() {
        final i = _cameras.indexWhere((x) => x.id == c.id);
        if (i >= 0) _cameras[i] = updated;
      });
      _read(c.id);
      _snack(context, switch (updated.videoEncryption) {
        'rtsps' => '${c.name} now sends encrypted video (RTSPS).',
        'mixed' => '${c.name} sends some streams encrypted.',
        _ when video =>
          '${c.name} does not offer encrypted video (RTSPS). '
              'Turn it on in the camera if it can, then try again.',
        _ => '${c.name} now sends plain video (RTSP).',
      });
    } catch (e) {
      if (mounted) _snack(context, errorText(e));
    }
  }

  Future<void> _password(Camera c) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (_) => CameraPasswordDialog(setup: widget.setup, camera: c),
    );
    if (ok == true && mounted) {
      _snack(context, 'Changed the password on ${c.name}.');
    }
  }

  Future<void> _reboot(Camera c) async {
    final yes = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Restart ${c.name}?'),
        content: const Text(
          'Its video stops for a minute or two while it restarts, and '
          'nothing is recorded until it is back.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Restart'),
          ),
        ],
      ),
    );
    if (yes != true) return;
    try {
      await widget.setup.rebootCamera(c.id);
      if (mounted) _snack(context, '${c.name} is restarting.');
    } catch (e) {
      if (mounted) _snack(context, errorText(e));
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final q = _filter.toLowerCase();
    final cams = [
      for (final c in _cameras)
        if (q.isEmpty ||
            '${c.name} ${_host(c)} ${c.manufacturer} ${c.model} ${_details[c.id]?.mac ?? ''}'
                .toLowerCase()
                .contains(q))
          c,
    ];
    final sel = _cameras.where((c) => c.id == _selected).firstOrNull;
    final found = [
      for (final d in _found ?? const <DiscoveredDevice>[])
        if (!_connected(d)) d,
    ];
    return LayoutBuilder(
      builder: (context, box) {
        final list = ListView(
          padding: const EdgeInsets.all(16),
          children: [
            Row(
              children: [
                Expanded(
                  child: TextField(
                    decoration: const InputDecoration(
                      prefixIcon: Icon(Icons.search),
                      hintText: 'Search name, address, model or MAC',
                      isDense: true,
                    ),
                    onChanged: (v) => setState(() => _filter = v.trim()),
                  ),
                ),
                const SizedBox(width: 12),
                OutlinedButton.icon(
                  onPressed: _scanning ? null : _scan,
                  icon: _scanning
                      ? const SizedBox.square(
                          dimension: 16,
                          child: CircularProgressIndicator(strokeWidth: 2),
                        )
                      : const Icon(Icons.radar),
                  label: const Text('Find cameras'),
                ),
              ],
            ),
            const SizedBox(height: 16),
            Text(
              'CONNECTED (${_cameras.length})',
              style: theme.textTheme.labelMedium?.copyWith(
                color: theme.colorScheme.primary,
                letterSpacing: 1.2,
              ),
            ),
            const SizedBox(height: 8),
            if (_cameras.isEmpty)
              const Text('No cameras yet. Add one with Add camera.'),
            for (final c in cams)
              _DeviceRow(
                camera: c,
                host: _host(c),
                details: _details[c.id],
                reading: _reading.contains(c.id),
                online: widget.online?.call(c.id),
                selected: c.id == _selected,
                onTap: () =>
                    setState(() => _selected = _selected == c.id ? null : c.id),
              ),
            if (_found != null) ...[
              const SizedBox(height: 24),
              Text(
                'FOUND ON THE NETWORK, NOT ADDED (${found.length})',
                style: theme.textTheme.labelMedium?.copyWith(
                  color: theme.colorScheme.primary,
                  letterSpacing: 1.2,
                ),
              ),
              const SizedBox(height: 8),
              if (found.isEmpty)
                const Text(
                  'Every camera that answered is already added. Cameras on '
                  'other subnets don\'t answer a scan: add them by address.',
                ),
              for (final d in found)
                ListTile(
                  leading: const Icon(Icons.videocam_outlined),
                  title: Text(d.name.isEmpty ? d.address : d.name),
                  subtitle: Text(
                    [
                      d.address,
                      if (d.hardware.isNotEmpty) d.hardware,
                    ].join(' · '),
                  ),
                  trailing: IconButton(
                    tooltip: 'Copy the address, for Add camera',
                    icon: const Icon(Icons.copy),
                    onPressed: () {
                      Clipboard.setData(ClipboardData(text: d.address));
                      _snack(context, 'Copied ${d.address}.');
                    },
                  ),
                ),
            ],
          ],
        );
        final panel = sel == null
            ? null
            : _DevicePanel(
                camera: sel,
                host: _host(sel),
                details: _details[sel.id],
                online: widget.online?.call(sel.id),
                onRefresh: () => _read(sel.id),
                onReplace: () => _replace(sel),
                onPassword: () => _password(sel),
                onReboot: () => _reboot(sel),
                onSettings: widget.onSettings == null
                    ? null
                    : () => widget.onSettings!(sel),
                onEncryption: widget.setup is CameraEncryptionSource
                    ? () => _encryption(
                        sel,
                        widget.setup as CameraEncryptionSource,
                      )
                    : null,
              );
        if (box.maxWidth >= 900) {
          return Row(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Expanded(child: list),
              if (panel != null) SizedBox(width: 340, child: panel),
            ],
          );
        }
        return Column(
          children: [
            Expanded(child: list),
            if (panel != null)
              ConstrainedBox(
                constraints: BoxConstraints(maxHeight: box.maxHeight * 0.55),
                child: panel,
              ),
          ],
        );
      },
    );
  }
}

class _DeviceRow extends StatelessWidget {
  const _DeviceRow({
    required this.camera,
    required this.host,
    required this.details,
    required this.reading,
    required this.online,
    required this.selected,
    required this.onTap,
  });

  final Camera camera;
  final String host;
  final DeviceDetails? details;
  final bool reading, selected;
  final bool? online;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final d = details;
    final (icon, color, status) = switch (online) {
      true => (
        Icons.check_circle,
        StateColors.read(context).normal,
        'Connected',
      ),
      false => (Icons.cancel, theme.colorScheme.error, 'Not present'),
      null => (Icons.help_outline, theme.colorScheme.outline, 'Unknown'),
    };
    return Card(
      key: ValueKey('device-${camera.id}'),
      margin: const EdgeInsets.only(bottom: 8),
      color: selected ? theme.colorScheme.secondaryContainer : null,
      child: ListTile(
        onTap: onTap,
        leading: Icon(icon, color: color, semanticLabel: status),
        title: Text(camera.name),
        subtitle: Text(
          [
            host,
            '${camera.manufacturer} ${camera.model}'.trim(),
            if (d != null && d.mac.isNotEmpty) d.mac,
            if (reading) 'Reading…',
            if (d != null && d.error.isNotEmpty) d.error,
          ].where((s) => s.isNotEmpty).join(' · '),
        ),
        trailing: d == null
            ? null
            : Tooltip(
                message: d.secure
                    ? 'The server talks to it over HTTPS'
                    : 'The server talks to it over plain HTTP',
                child: Icon(
                  d.secure ? Icons.lock : Icons.lock_open,
                  size: 18,
                  color: d.secure
                      ? StateColors.read(context).normal
                      : theme.colorScheme.outline,
                ),
              ),
      ),
    );
  }
}

class _DevicePanel extends StatelessWidget {
  const _DevicePanel({
    required this.camera,
    required this.host,
    required this.details,
    required this.online,
    required this.onRefresh,
    required this.onReplace,
    required this.onPassword,
    required this.onReboot,
    this.onEncryption,
    this.onSettings,
  });

  /// Opens the camera's settings page; null hides the button.
  final VoidCallback? onSettings;

  final Camera camera;
  final String host;
  final DeviceDetails? details;
  final bool? online;
  final VoidCallback onRefresh, onReplace, onPassword, onReboot;

  /// Switches the camera's video between encrypted and plain; null hides it.
  final VoidCallback? onEncryption;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final d = details;
    Widget row(String k, String v) => Padding(
      padding: const EdgeInsets.symmetric(vertical: 3),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(
            width: 110,
            child: Text(
              k,
              style: theme.textTheme.bodySmall?.copyWith(
                color: theme.colorScheme.onSurfaceVariant,
              ),
            ),
          ),
          Expanded(child: SelectableText(v.isEmpty ? '–' : v)),
        ],
      ),
    );
    return Material(
      color: theme.colorScheme.surfaceContainerLow,
      child: ListView(
        padding: const EdgeInsets.all(20),
        children: [
          Row(
            children: [
              Expanded(
                child: Text(camera.name, style: theme.textTheme.titleMedium),
              ),
              IconButton(
                tooltip: 'Read again',
                onPressed: onRefresh,
                icon: const Icon(Icons.refresh),
              ),
            ],
          ),
          Text(
            '${camera.manufacturer} ${camera.model}'.trim(),
            style: theme.textTheme.bodyMedium?.copyWith(
              color: theme.colorScheme.onSurfaceVariant,
            ),
          ),
          const SizedBox(height: 12),
          row('Status', switch (online) {
            true => 'Connected',
            false => 'Not present',
            null => 'Unknown',
          }),
          row('IP address', host),
          for (final n in d?.network ?? const <NetworkPort>[]) ...[
            row('MAC address', n.mac),
            if (n.ipv4.isNotEmpty && n.ipv4 != host)
              row('Camera says', '${n.ipv4}${n.dhcp ? ' (DHCP)' : ''}'),
            if (n.ipv4 == host) row('Addressing', n.dhcp ? 'DHCP' : 'Fixed'),
          ],
          row('Firmware', camera.firmware),
          row('Serial number', camera.serial),
          row('Connection', switch (d?.secure) {
            true => 'HTTPS (encrypted)',
            false => 'HTTP (not encrypted)',
            null => '',
          }),
          if (camera.videoEncryption.isNotEmpty)
            row('Video', switch (camera.videoEncryption) {
              'rtsps' => 'RTSPS (encrypted)',
              'mixed' => 'Some streams encrypted',
              _ when camera.plainVideo => 'RTSP (not encrypted, as chosen)',
              _ => 'RTSP (not encrypted)',
            }),
          row('Signs in as', camera.username),
          if (d != null && d.error.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(top: 8),
              child: Text(
                d.error,
                style: TextStyle(color: theme.colorScheme.error),
              ),
            ),
          const SizedBox(height: 16),
          Wrap(
            spacing: 8,
            runSpacing: 8,
            children: [
              if (onSettings != null)
                FilledButton.icon(
                  key: const ValueKey('device-settings'),
                  onPressed: onSettings,
                  icon: const Icon(Icons.settings_outlined),
                  label: const Text('Camera settings'),
                ),
              OutlinedButton.icon(
                key: const ValueKey('device-replace'),
                onPressed: onReplace,
                icon: const Icon(Icons.swap_horiz),
                label: const Text('Replace…'),
              ),
              OutlinedButton.icon(
                key: const ValueKey('device-password'),
                onPressed: onPassword,
                icon: const Icon(Icons.password),
                label: const Text('Change password…'),
              ),
              if (onEncryption != null)
                OutlinedButton.icon(
                  key: const ValueKey('device-encryption'),
                  onPressed: onEncryption,
                  icon: Icon(
                    camera.videoEncryption == 'rtsps' && !camera.plainVideo
                        ? Icons.no_encryption_outlined
                        : Icons.enhanced_encryption_outlined,
                  ),
                  label: Text(
                    camera.videoEncryption == 'rtsps' && !camera.plainVideo
                        ? 'Use plain video'
                        : 'Encrypt video',
                  ),
                ),
              OutlinedButton.icon(
                key: const ValueKey('device-reboot'),
                onPressed: onReboot,
                icon: const Icon(Icons.restart_alt),
                label: const Text('Restart'),
              ),
            ],
          ),
          const SizedBox(height: 12),
          Text(
            'Replace moves this camera onto another device, such as a new '
            'camera fitted in place of a broken one. Its name, settings, '
            'rules and recordings stay.',
            style: theme.textTheme.bodySmall?.copyWith(
              color: theme.colorScheme.onSurfaceVariant,
            ),
          ),
        ],
      ),
    );
  }
}

class ReplaceCameraDialog extends StatefulWidget {
  const ReplaceCameraDialog({
    super.key,
    required this.setup,
    required this.camera,
  });
  final SetupSource setup;
  final Camera camera;

  @override
  State<ReplaceCameraDialog> createState() => _ReplaceCameraDialogState();
}

class _ReplaceCameraDialogState extends State<ReplaceCameraDialog> {
  late final _address = TextEditingController(
    text: Uri.tryParse(widget.camera.deviceUrl)?.host ?? '',
  );
  late final _user = TextEditingController(text: widget.camera.username);
  final _pass = TextEditingController();
  String? _error;
  bool _busy = false;

  @override
  void dispose() {
    _address.dispose();
    _user.dispose();
    _pass.dispose();
    super.dispose();
  }

  Future<void> _go() async {
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final cam = await widget.setup.replaceCamera(
        widget.camera.id,
        address: _address.text.trim(),
        username: _user.text.trim(),
        password: _pass.text,
      );
      if (mounted) Navigator.pop(context, cam);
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
  Widget build(BuildContext context) => AlertDialog(
    title: Text('Replace ${widget.camera.name}'),
    content: SizedBox(
      width: 420,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          const Text(
            'Enter the new camera’s address and login, or the same camera '
            'with a changed address or password.',
          ),
          const SizedBox(height: 12),
          TextField(
            key: const ValueKey('replace-address'),
            controller: _address,
            decoration: const InputDecoration(labelText: 'Address'),
          ),
          TextField(
            controller: _user,
            decoration: const InputDecoration(labelText: 'Username'),
          ),
          TextField(
            key: const ValueKey('replace-password'),
            controller: _pass,
            obscureText: true,
            decoration: const InputDecoration(labelText: 'Password'),
            onSubmitted: (_) => _go(),
          ),
          if (_error != null)
            Padding(
              padding: const EdgeInsets.only(top: 8),
              child: Text(
                _error!,
                style: TextStyle(color: Theme.of(context).colorScheme.error),
              ),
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
        onPressed: _busy ? null : _go,
        child: Text(_busy ? 'Connecting…' : 'Replace'),
      ),
    ],
  );
}

class CameraPasswordDialog extends StatefulWidget {
  const CameraPasswordDialog({
    super.key,
    required this.setup,
    required this.camera,
  });
  final SetupSource setup;
  final Camera camera;

  @override
  State<CameraPasswordDialog> createState() => _CameraPasswordDialogState();
}

class _CameraPasswordDialogState extends State<CameraPasswordDialog> {
  final _pass = TextEditingController();
  final _again = TextEditingController();
  String? _error;
  bool _busy = false;

  @override
  void dispose() {
    _pass.dispose();
    _again.dispose();
    super.dispose();
  }

  Future<void> _go() async {
    if (_pass.text.length < 8) {
      setState(() => _error = 'Use at least 8 characters.');
      return;
    }
    if (_pass.text != _again.text) {
      setState(() => _error = 'The two passwords differ.');
      return;
    }
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await widget.setup.setCameraPassword(widget.camera.id, _pass.text);
      if (mounted) Navigator.pop(context, true);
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
  Widget build(BuildContext context) => AlertDialog(
    title: Text('Change password on ${widget.camera.name}'),
    content: SizedBox(
      width: 400,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(
            'Sets a new password for “${widget.camera.username}” on the '
            'camera itself, and the server keeps using it.',
          ),
          const SizedBox(height: 12),
          TextField(
            controller: _pass,
            obscureText: true,
            decoration: const InputDecoration(labelText: 'New password'),
          ),
          TextField(
            controller: _again,
            obscureText: true,
            decoration: const InputDecoration(labelText: 'Again'),
            onSubmitted: (_) => _go(),
          ),
          if (_error != null)
            Padding(
              padding: const EdgeInsets.only(top: 8),
              child: Text(
                _error!,
                style: TextStyle(color: Theme.of(context).colorScheme.error),
              ),
            ),
        ],
      ),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context, false),
        child: const Text('Cancel'),
      ),
      FilledButton(onPressed: _busy ? null : _go, child: const Text('Change')),
    ],
  );
}

/// Email groups: named lists of people that rules email, such as
/// "Monitoring". Change a group and every rule using it follows.
class EmailGroupsTab extends StatefulWidget {
  const EmailGroupsTab({super.key, required this.setup});
  final SetupSource setup;

  @override
  State<EmailGroupsTab> createState() => _EmailGroupsTabState();
}

class _EmailGroupsTabState extends State<EmailGroupsTab> {
  List<EmailGroup>? _groups;
  String? _error;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    try {
      final g = await widget.setup.emailGroups();
      if (mounted) setState(() => _groups = g);
    } catch (e) {
      if (mounted) setState(() => _error = errorText(e));
    }
  }

  Future<void> _save(List<EmailGroup> next) async {
    try {
      final saved = await widget.setup.setEmailGroups(next);
      if (mounted) setState(() => _groups = saved);
    } catch (e) {
      if (mounted) _snack(context, errorText(e));
    }
  }

  Future<void> _edit([EmailGroup? g]) async {
    final out = await showDialog<EmailGroup>(
      context: context,
      builder: (_) => _GroupDialog(group: g),
    );
    if (out == null) return;
    final list = [...?_groups];
    final i = g == null ? -1 : list.indexWhere((x) => x.name == g.name);
    if (i >= 0) {
      list[i] = out;
    } else {
      list.add(out);
    }
    await _save(list);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final groups = _groups;
    if (groups == null) {
      return Center(
        child: _error == null
            ? const CircularProgressIndicator()
            : Text(_error!),
      );
    }
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        Text(
          'Email groups are lists of people rules send to by name, such as '
          '“Monitoring” or “Facilities”. Change a group here and every rule '
          'that uses it follows. Set up the email server on the Rules tab.',
          style: theme.textTheme.bodyMedium?.copyWith(
            color: theme.colorScheme.onSurfaceVariant,
          ),
        ),
        const SizedBox(height: 12),
        for (final g in groups)
          Card(
            child: ListTile(
              leading: const Icon(Icons.groups_outlined),
              title: Text(g.name),
              subtitle: Text(g.to.join(', ')),
              onTap: () => _edit(g),
              trailing: IconButton(
                tooltip: 'Remove the group',
                icon: const Icon(Icons.delete_outline),
                onPressed: () =>
                    _save([...groups.where((x) => x.name != g.name)]),
              ),
            ),
          ),
        const SizedBox(height: 8),
        Align(
          alignment: Alignment.centerLeft,
          child: FilledButton.tonalIcon(
            key: const ValueKey('add-email-group'),
            onPressed: () => _edit(),
            icon: const Icon(Icons.add),
            label: const Text('Add group'),
          ),
        ),
      ],
    );
  }
}

class _GroupDialog extends StatefulWidget {
  const _GroupDialog({this.group});
  final EmailGroup? group;

  @override
  State<_GroupDialog> createState() => _GroupDialogState();
}

class _GroupDialogState extends State<_GroupDialog> {
  late final _name = TextEditingController(text: widget.group?.name ?? '');
  late final _to = TextEditingController(
    text: (widget.group?.to ?? const []).join('\n'),
  );
  String? _error;

  @override
  void dispose() {
    _name.dispose();
    _to.dispose();
    super.dispose();
  }

  void _done() {
    final to = [
      for (final t in _to.text.split(RegExp(r'[,;\s]+')))
        if (t.trim().isNotEmpty) t.trim(),
    ];
    if (_name.text.trim().isEmpty || to.isEmpty) {
      setState(() => _error = 'A group needs a name and at least one address.');
      return;
    }
    Navigator.pop(context, EmailGroup(name: _name.text.trim(), to: to));
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: Text(widget.group == null ? 'Add email group' : 'Change group'),
    content: SizedBox(
      width: 400,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          TextField(
            key: const ValueKey('group-name'),
            controller: _name,
            decoration: const InputDecoration(
              labelText: 'Name',
              hintText: 'Monitoring',
            ),
          ),
          TextField(
            key: const ValueKey('group-to'),
            controller: _to,
            minLines: 3,
            maxLines: 8,
            decoration: const InputDecoration(
              labelText: 'Email addresses',
              helperText: 'One per line, or separated by commas',
            ),
          ),
          if (_error != null)
            Padding(
              padding: const EdgeInsets.only(top: 8),
              child: Text(
                _error!,
                style: TextStyle(color: Theme.of(context).colorScheme.error),
              ),
            ),
        ],
      ),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(onPressed: _done, child: const Text('Done')),
    ],
  );
}

/// Saves the server's settings to an encrypted file, and restores them,
/// for moving to a new server or recovering from a failed disk.
class BackupTab extends StatefulWidget {
  const BackupTab({super.key, required this.setup, this.twoFactor = false});
  final SetupSource setup;

  /// The admin signs in with a code from an authenticator app too, so a
  /// restore asks for it with their password.
  final bool twoFactor;

  @override
  State<BackupTab> createState() => _BackupTabState();
}

class _BackupTabState extends State<BackupTab> {
  bool _busy = false;

  Future<String?> _phrase({required bool twice}) => showDialog<String>(
    context: context,
    builder: (_) => _PassphraseDialog(twice: twice),
  );

  Future<void> _backup() async {
    final phrase = await _phrase(twice: true);
    if (phrase == null || !mounted) return;
    setState(() => _busy = true);
    try {
      // The backup holds every secret, so the server can ask for the
      // password again.
      final Uint8List? data = await withIdentity(
        context,
        (password, code) =>
            widget.setup.backup(phrase, password: password, code: code),
        action: 'Make the backup',
      );
      if (data == null) {
        if (mounted) setState(() => _busy = false);
        return;
      }
      final day = DateTime.now().toIso8601String().substring(0, 10);
      final name = 'amax-vms-settings-$day.amaxbackup';
      String? path;
      if (Platform.isAndroid || Platform.isIOS) {
        path = '${(await getApplicationDocumentsDirectory()).path}/$name';
      } else {
        path = (await getSaveLocation(
          suggestedName: name,
          acceptedTypeGroups: const [
            XTypeGroup(label: 'Amax VMS backup', extensions: ['amaxbackup']),
          ],
        ))?.path;
      }
      if (path != null) {
        await File(path).writeAsBytes(data);
        if (mounted) {
          _snack(context, 'Saved $path. Keep the passphrase with it.');
        }
      }
    } catch (e) {
      if (mounted) _snack(context, errorText(e));
    }
    if (mounted) setState(() => _busy = false);
  }

  Future<void> _restore() async {
    final file = await openFile(
      acceptedTypeGroups: const [
        XTypeGroup(label: 'Amax VMS backup', extensions: ['amaxbackup']),
      ],
    );
    if (file == null || !mounted) return;
    final phrase = await _phrase(twice: false);
    if (phrase == null || !mounted) return;
    final yes = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Replace this server’s settings?'),
        content: const Text(
          'Cameras, users and their passwords, rules, maps, doors, '
          'integrations and every other setting are replaced by the '
          'backup’s, and the server restarts. Everyone is signed out and '
          'signs in again.\n\n'
          'The server keeps its alarms, incidents, bookmarks, exports, door '
          'events and other history recorded since the backup, and its '
          'recordings. Its current settings are kept in a before-restore '
          'folder on the server.\n\n'
          'Servers up to 0.19.0 put back the backup’s history and sessions '
          'instead, so anyone who signed in since the backup signs in again.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Restore and restart'),
          ),
        ],
      ),
    );
    if (yes != true || !mounted) return;
    setState(() => _busy = true);
    try {
      final bytes = await file.readAsBytes();
      if (!mounted) return;
      // It replaces every user and setting, so servers after 0.19.0 can
      // ask for the password again. They read the whole file before they
      // ask, so the password goes with the first upload.
      final r = await withIdentityFirst(
        context,
        (password, code) => widget.setup.restore(
          bytes,
          phrase,
          restart: true,
          password: password,
          code: code,
        ),
        what: 'restore a backup',
        twoFactor: widget.twoFactor,
        action: 'Restore and restart',
      );
      if (r == null) {
        if (mounted) setState(() => _busy = false);
        return;
      }
      final m = r.manifest;
      if (mounted) {
        await showDialog<void>(
          context: context,
          builder: (context) => AlertDialog(
            title: const Text('Backup restored'),
            content: Text(
              'From ${m.host.isEmpty ? 'the server' : m.host}, '
              '${m.created.toString().substring(0, 16)}: ${m.cameras} cameras, '
              '${m.users} users, ${m.rules} rules.\n\n'
              '${r.restarting ? 'The server is restarting now. Sign in again in a minute.' : 'Restart the Amax VMS server to finish.'}',
            ),
            actions: [
              FilledButton(
                onPressed: () => Navigator.pop(context),
                child: const Text('OK'),
              ),
            ],
          ),
        );
      }
    } catch (e) {
      if (mounted) _snack(context, errorText(e));
    }
    if (mounted) setState(() => _busy = false);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final muted = theme.textTheme.bodyMedium?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        Card(
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('Back up settings', style: theme.textTheme.titleMedium),
                const SizedBox(height: 4),
                Text(
                  'Saves cameras, users, rules, maps, doors, integrations, '
                  'email and every other setting to one file, locked with a '
                  'passphrase you choose. It also holds the server’s '
                  'certificate, so apps and remote access keep working on a '
                  'replacement server. Recordings are not included.',
                  style: muted,
                ),
                const SizedBox(height: 12),
                FilledButton.icon(
                  key: const ValueKey('backup-make'),
                  onPressed: _busy ? null : _backup,
                  icon: const Icon(Icons.download),
                  label: const Text('Make a backup…'),
                ),
              ],
            ),
          ),
        ),
        Card(
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('Restore settings', style: theme.textTheme.titleMedium),
                const SizedBox(height: 4),
                Text(
                  'Puts a backup’s settings on this server, then restarts it. '
                  'Use it on a new server, or to undo a bad change. '
                  'Servers after 0.19.0 keep their history and recordings, '
                  'and everyone signs in again.',
                  style: muted,
                ),
                const SizedBox(height: 12),
                OutlinedButton.icon(
                  key: const ValueKey('backup-restore'),
                  onPressed: _busy ? null : _restore,
                  icon: const Icon(Icons.upload),
                  label: const Text('Restore from a backup…'),
                ),
              ],
            ),
          ),
        ),
      ],
    );
  }
}

class _PassphraseDialog extends StatefulWidget {
  const _PassphraseDialog({required this.twice});
  final bool twice;

  @override
  State<_PassphraseDialog> createState() => _PassphraseDialogState();
}

class _PassphraseDialogState extends State<_PassphraseDialog> {
  final _a = TextEditingController();
  final _b = TextEditingController();
  String? _error;

  @override
  void dispose() {
    _a.dispose();
    _b.dispose();
    super.dispose();
  }

  void _done() {
    if (widget.twice && _a.text.length < 8) {
      setState(() => _error = 'Use at least 8 characters.');
      return;
    }
    if (widget.twice && _a.text != _b.text) {
      setState(() => _error = 'The two passphrases differ.');
      return;
    }
    Navigator.pop(context, _a.text);
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: Text(widget.twice ? 'Choose a passphrase' : 'Backup passphrase'),
    content: SizedBox(
      width: 380,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (widget.twice)
            const Text(
              'The backup can only be restored with it. Amax cannot recover '
              'a lost passphrase.',
            ),
          TextField(
            key: const ValueKey('passphrase'),
            controller: _a,
            obscureText: true,
            autofocus: true,
            decoration: const InputDecoration(labelText: 'Passphrase'),
            onSubmitted: (_) => widget.twice ? null : _done(),
          ),
          if (widget.twice)
            TextField(
              key: const ValueKey('passphrase-again'),
              controller: _b,
              obscureText: true,
              decoration: const InputDecoration(labelText: 'Again'),
              onSubmitted: (_) => _done(),
            ),
          if (_error != null)
            Padding(
              padding: const EdgeInsets.only(top: 8),
              child: Text(
                _error!,
                style: TextStyle(color: Theme.of(context).colorScheme.error),
              ),
            ),
        ],
      ),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(onPressed: _done, child: const Text('OK')),
    ],
  );
}
