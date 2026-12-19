import 'dart:io';

import '../ui/file_dialogs.dart';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';
import 'package:path_provider/path_provider.dart';

import '../api/client.dart';
import '../api/devices.dart';
import '../api/fleet.dart' show isHomeId;
import '../api/models.dart';
import '../ui/confirm_identity.dart';
import '../ui/theme.dart';
import 'add_camera.dart';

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

/// Another server the user is signed in to as an admin, for the Devices
/// tab's server choice.
class DeviceServer {
  const DeviceServer({
    required this.name,
    required this.setup,
    this.twoFactor = false,
    this.admin,
  });

  /// What the user calls the server.
  final String name;

  /// Its connection; an [ApiClient] in the app.
  final SetupSource setup;

  /// Whether the user signs in to it with an authenticator app, so
  /// removing a camera also asks for a code.
  final bool twoFactor;

  /// Adds cameras to it; null takes it from [setup] when that is an
  /// [ApiClient], else found cameras only offer Copy.
  final CameraAdmin? admin;
}

/// A column of the devices table.
enum DeviceColumn {
  name('Name', 3),
  address('Address', 2),
  model('Model', 2),
  mac('MAC', 2),
  status('Status', 2),
  security('Security', 3);

  const DeviceColumn(this.label, this.flex);
  final String label;
  final int flex;
}

/// What security reads as in the table.
String securityText(bool secure) =>
    secure ? 'Encrypted (HTTPS)' : 'Not encrypted (HTTP)';

/// [rows] sorted by [column], names breaking ties, as the devices table
/// shows them.
List<DeviceRow> sortDevices(
  Iterable<DeviceRow> rows,
  DeviceColumn column, {
  bool ascending = true,
}) {
  String key(DeviceRow r) => switch (column) {
    DeviceColumn.name => r.name.toLowerCase(),
    DeviceColumn.address => _addressKey(r.address),
    DeviceColumn.model => r.makeModel.toLowerCase(),
    DeviceColumn.mac => r.mac.toLowerCase(),
    DeviceColumn.status => '${r.status.index}',
    DeviceColumn.security => r.secure ? '0' : '1',
  };
  final out = [...rows];
  out.sort((a, b) {
    var c = key(a).compareTo(key(b));
    if (!ascending) c = -c;
    if (c != 0) return c;
    return a.name.toLowerCase().compareTo(b.name.toLowerCase());
  });
  return out;
}

/// An address that sorts by number: 10.0.0.9 before 10.0.0.10.
String _addressKey(String a) {
  final parts = a.split('.');
  if (parts.length == 4 && parts.every((p) => int.tryParse(p) != null)) {
    return parts.map((p) => p.padLeft(3, '0')).join('.');
  }
  return a.toLowerCase();
}

const _months = [
  'Jan',
  'Feb',
  'Mar',
  'Apr',
  'May',
  'Jun',
  'Jul',
  'Aug',
  'Sep',
  'Oct',
  'Nov',
  'Dec',
];

/// "Replaced on 3 Dec 2026".
String replacedText(DateTime at) {
  final l = at.toLocal();
  return 'Replaced on ${l.day} ${_months[l.month - 1]} ${l.year}';
}

/// One server's part of the Devices tab: its devices and what is found
/// on its network.
class _Site {
  _Site({
    required this.name,
    required this.setup,
    required this.home,
    required this.twoFactor,
    this.admin,
  });

  final String name;
  final SetupSource setup;

  /// The server the app signed in to first: [DevicesTab.cameras] and
  /// [DevicesTab.online] are its.
  final bool home;
  final bool twoFactor;
  final CameraAdmin? admin;

  List<DeviceRow> rows = const [];
  Map<int, Camera> cameras = {};
  final Map<int, DeviceDetails> details = {};
  final Set<int> reading = {};
  bool loading = false;

  /// The server answered 404 for the devices table: the app reads each
  /// camera itself, as before 0.22.
  bool older = false;
  String? error;
  List<DiscoveredDevice>? found;
  bool scanning = false;

  /// What the Add camera page needs for this server, or null.
  CameraAdmin? get adder {
    final a = admin;
    if (a != null) return a;
    final s = setup;
    return s is ApiClient ? cameraAdmin(s) : null;
  }
}

/// Setup > Devices: every camera as a device, in a sortable table on wide
/// screens (name, address, model, MAC address, status and security), with
/// a panel to replace, restart, change the password of or remove the one
/// picked; and cameras found on the network, to add. With several servers
/// signed in as admin, a Server choice shows one or all of them, each
/// under its own heading. Servers from 0.22 keep each camera's details,
/// so the table opens without asking the cameras; with older ones the
/// app reads each camera itself.
class DevicesTab extends StatefulWidget {
  const DevicesTab({
    super.key,
    required this.setup,
    this.cameras = const [],
    this.online,
    this.onSettings,
    this.serverName = '',
    this.others = const [],
    this.twoFactor = false,
    this.admin,
    this.onChanged,
  });

  final SetupSource setup;

  /// The home server's cameras, for servers that don't list their devices
  /// and for the panel.
  final List<Camera> cameras;

  /// Opens a home server camera's settings page; null hides the button.
  final void Function(Camera camera)? onSettings;

  /// Whether a home server camera's video is coming in; null when unknown.
  /// Used only with servers that don't list their devices.
  final bool? Function(int cameraId)? online;

  /// The home server's name; empty reads "This server".
  final String serverName;

  /// The other servers the user is signed in to as an admin.
  final List<DeviceServer> others;

  /// Whether the user signs in to the home server with an authenticator
  /// app.
  final bool twoFactor;

  /// Adds cameras to the home server; null takes it from [setup].
  final CameraAdmin? admin;

  /// Called after a camera is added or removed, so live view can follow.
  final VoidCallback? onChanged;

  @override
  State<DevicesTab> createState() => _DevicesTabState();
}

class _DevicesTabState extends State<DevicesTab> {
  late final List<_Site> _sites = [
    _Site(
      name: widget.serverName.isEmpty ? 'This server' : widget.serverName,
      setup: widget.setup,
      home: true,
      twoFactor: widget.twoFactor,
      admin: widget.admin,
    ),
    for (final o in widget.others)
      _Site(
        name: o.name,
        setup: o.setup,
        home: false,
        twoFactor: o.twoFactor,
        admin: o.admin,
      ),
  ];

  /// The server shown, by index in [_sites]; null shows all.
  int? _server;
  (_Site, int)? _selected;
  String _filter = '';
  DeviceColumn _sort = DeviceColumn.name;
  bool _ascending = true;

  @override
  void initState() {
    super.initState();
    for (final s in _sites) {
      _load(s);
    }
  }

  List<_Site> get _shown =>
      _server == null ? _sites : [_sites[_server!.clamp(0, _sites.length - 1)]];

  /// The home server's own cameras: with several servers, the board's
  /// list holds the others' too, under ids of their own.
  List<Camera> get _homeCameras => [
    for (final c in widget.cameras)
      if (isHomeId(c.id)) c,
  ];

  Future<void> _load(_Site s) async {
    setState(() {
      s.loading = true;
      s.error = null;
    });
    final src = s.setup;
    try {
      var cams = s.home ? _homeCameras : const <Camera>[];
      if (src is VmsSource && (!s.home || s.rows.isNotEmpty || s.older)) {
        // A fresh list after an add or remove, and the cameras of the
        // other servers.
        cams = await (src as VmsSource).cameras();
      }
      s.cameras = {for (final c in cams) c.id: c};
      if (src is DeviceListSource && !s.older) {
        try {
          final list = await (src as DeviceListSource).devices();
          if (!mounted) return;
          setState(() => s.rows = list.devices);
        } catch (e) {
          if (!olderServer(e)) rethrow;
          s.older = true;
        }
      } else {
        s.older = true;
      }
      if (s.older) {
        if (!mounted) return;
        setState(() => s.rows = [for (final c in cams) _rowOf(s, c)]);
        for (final c in cams) {
          _read(s, c.id);
        }
      }
    } catch (e) {
      if (mounted) setState(() => s.error = errorText(e));
    }
    if (mounted) setState(() => s.loading = false);
  }

  /// A row for a camera of a server that doesn't list its devices, from
  /// what the app read.
  DeviceRow _rowOf(_Site s, Camera c) {
    final d = s.details[c.id];
    final on = s.home ? widget.online?.call(c.id) : null;
    return DeviceRow.ofCamera(
      c,
      mac: d?.mac ?? '',
      secure: d?.secure,
      status: switch (on) {
        true => DeviceStatus.connected,
        false => DeviceStatus.notPresent,
        null => DeviceStatus.notChecked,
      },
    );
  }

  /// Reads one camera's network details from the camera itself.
  Future<void> _read(_Site s, int id) async {
    setState(() => s.reading.add(id));
    try {
      final d = await s.setup.deviceDetails(id);
      if (mounted) setState(() => s.details[id] = d);
    } catch (e) {
      if (mounted) {
        setState(
          () =>
              s.details[id] = DeviceDetails(cameraId: id, error: errorText(e)),
        );
      }
    }
    if (!mounted) return;
    setState(() {
      s.reading.remove(id);
      if (s.older) {
        s.rows = [
          for (final r in s.rows)
            r.cameraId == id && s.cameras[id] != null
                ? _rowOf(s, s.cameras[id]!)
                : r,
        ];
      }
    });
  }

  Future<void> _scan() async {
    final sites = _shown;
    setState(() {
      for (final s in sites) {
        s.scanning = true;
      }
    });
    await Future.wait([
      for (final s in sites)
        s.setup
            .discover()
            .then((found) {
              if (mounted) setState(() => s.found = [...found]);
            })
            .catchError((Object e) {
              if (mounted) {
                _snack(
                  context,
                  sites.length > 1
                      ? 'Finding cameras on ${s.name} failed: ${errorText(e)}'
                      : 'Finding cameras failed: ${errorText(e)}',
                );
              }
            }),
    ]);
    if (!mounted) return;
    setState(() {
      for (final s in sites) {
        s.scanning = false;
      }
    });
  }

  /// Whether a found device is one of [s]'s cameras: as the server says,
  /// or, from servers that don't, by its address.
  bool _added(_Site s, DiscoveredDevice d) =>
      d.added ??
      s.rows.any(
        (r) =>
            r.address.isNotEmpty &&
            (r.address == d.host || r.address == d.address),
      );

  Camera _cameraOf(_Site s, DeviceRow r) =>
      s.cameras[r.cameraId] ??
      Camera(
        id: r.cameraId,
        name: r.name,
        manufacturer: r.manufacturer,
        model: r.model,
        streams: const [],
        group: r.group,
        firmware: r.firmware,
        serial: r.serial,
        deviceUrl:
            '${r.secure ? 'https' : 'http'}://${r.address}/onvif/device_service',
      );

  Future<void> _add(_Site s, DiscoveredDevice d) async {
    final admin = s.adder;
    if (admin == null) return;
    final added = await Navigator.of(context).push(
      MaterialPageRoute<Camera>(
        builder: (_) => AddCameraPage(admin: admin, initial: d),
      ),
    );
    if (added == null || !mounted) return;
    setState(() => s.found?.remove(d));
    _snack(context, 'Added ${added.name}.');
    widget.onChanged?.call();
    await _load(s);
  }

  Future<void> _replace(_Site s, Camera c) async {
    final updated = await showDialog<Camera>(
      context: context,
      builder: (_) => ReplaceCameraDialog(setup: s.setup, camera: c),
    );
    if (updated == null || !mounted) return;
    setState(() => s.cameras[c.id] = updated);
    _snack(
      context,
      '${c.name} now uses ${Uri.tryParse(updated.deviceUrl)?.host ?? updated.deviceUrl}.',
    );
    if (s.older) _read(s, c.id);
    await _load(s);
  }

  Future<void> _encryption(
    _Site s,
    Camera c,
    CameraEncryptionSource src,
  ) async {
    final video = c.plainVideo || c.videoEncryption != 'rtsps';
    try {
      final updated = await src.setCameraEncryption(c.id, video: video);
      if (!mounted) return;
      setState(() => s.cameras[c.id] = updated);
      if (s.older) _read(s, c.id);
      _snack(context, switch (updated.videoEncryption) {
        'rtsps' => '${c.name} now sends encrypted video (RTSPS).',
        'mixed' => '${c.name} sends some streams encrypted.',
        _ when video =>
          '${c.name} does not offer encrypted video (RTSPS). '
              'Turn it on in the camera if it can, then try again.',
        _ => '${c.name} now sends plain video (RTSP).',
      });
      if (!s.older) await _load(s);
    } catch (e) {
      if (mounted) _snack(context, errorText(e));
    }
  }

  Future<void> _password(_Site s, Camera c) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (_) => CameraPasswordDialog(setup: s.setup, camera: c),
    );
    if (ok == true && mounted) {
      _snack(context, 'Changed the password on ${c.name}.');
    }
  }

  Future<void> _reboot(_Site s, Camera c) async {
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
      await s.setup.rebootCamera(c.id);
      if (mounted) _snack(context, '${c.name} is restarting.');
    } catch (e) {
      if (mounted) _snack(context, errorText(e));
    }
  }

  /// Removes a camera from the server, after asking, with the user's
  /// password asked again.
  Future<void> _remove(_Site s, DeviceListSource src, Camera c) async {
    final yes = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Remove ${c.name}?'),
        content: const Text(
          'Its recordings stay until they expire. You can add it again '
          'later.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            key: const ValueKey('device-remove-yes'),
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Remove…'),
          ),
        ],
      ),
    );
    if (yes != true || !mounted) return;
    try {
      final done = await withIdentityFirst<bool>(
        context,
        (password, code) async {
          await src.removeCamera(c.id, password: password, code: code);
          return true;
        },
        what: 'remove ${c.name}',
        twoFactor: s.twoFactor,
        action: 'Remove',
        note:
            'Removing a camera stops its recording, so the app asks '
            'again.',
      );
      if (done != true || !mounted) return;
      setState(() {
        _selected = null;
        s.rows = [
          for (final r in s.rows)
            if (r.cameraId != c.id) r,
        ];
        s.cameras.remove(c.id);
      });
      _snack(context, 'Removed ${c.name}.');
      widget.onChanged?.call();
      await _load(s);
    } catch (e) {
      if (mounted) _snack(context, errorText(e));
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final q = _filter.toLowerCase();
    final shown = _shown;
    final many = shown.length > 1;
    final sel = _selected;
    final selSite = sel?.$1;
    final selRow = sel == null
        ? null
        : selSite!.rows.where((r) => r.cameraId == sel.$2).firstOrNull;

    bool matches(DeviceRow r) =>
        q.isEmpty ||
        '${r.name} ${r.address} ${r.makeModel} ${r.mac}'.toLowerCase().contains(
          q,
        );

    return LayoutBuilder(
      builder: (context, box) {
        final wide = box.maxWidth >= 900;
        final searchBar = Wrap(
          spacing: 12,
          runSpacing: 8,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            SizedBox(
              width: wide ? 320 : box.maxWidth - 32,
              child: TextField(
                decoration: const InputDecoration(
                  prefixIcon: Icon(Icons.search),
                  hintText: 'Search name, address, model or MAC',
                  isDense: true,
                ),
                onChanged: (v) => setState(() => _filter = v.trim()),
              ),
            ),
            if (_sites.length > 1)
              DropdownButton<int?>(
                key: const ValueKey('device-server'),
                value: _server,
                hint: const Text('Server'),
                items: [
                  const DropdownMenuItem<int?>(
                    value: null,
                    child: Text('All servers'),
                  ),
                  for (var i = 0; i < _sites.length; i++)
                    DropdownMenuItem<int?>(
                      value: i,
                      child: Text(_sites[i].name),
                    ),
                ],
                onChanged: (v) => setState(() {
                  _server = v;
                  _selected = null;
                }),
              ),
            OutlinedButton.icon(
              onPressed: shown.any((s) => s.scanning) ? null : _scan,
              icon: shown.any((s) => s.scanning)
                  ? const SizedBox.square(
                      dimension: 16,
                      child: CircularProgressIndicator(strokeWidth: 2),
                    )
                  : const Icon(Icons.radar),
              label: const Text('Find cameras'),
            ),
            IconButton(
              tooltip: 'Refresh',
              onPressed: () {
                for (final s in shown) {
                  _load(s);
                }
              },
              icon: const Icon(Icons.refresh),
            ),
          ],
        );

        Widget label(String text) => Semantics(
          header: true,
          child: Text(
            text,
            style: theme.textTheme.labelMedium?.copyWith(
              color: theme.colorScheme.primary,
              letterSpacing: 1.2,
            ),
          ),
        );

        final children = <Widget>[searchBar, const SizedBox(height: 16)];
        for (final s in shown) {
          final rows = sortDevices(
            s.rows.where(matches),
            _sort,
            ascending: _ascending,
          );
          if (many) {
            children.add(
              Padding(
                padding: const EdgeInsets.only(top: 8, bottom: 4),
                child: Semantics(
                  header: true,
                  child: Text(s.name, style: theme.textTheme.titleMedium),
                ),
              ),
            );
          }
          children.add(label('CONNECTED (${s.rows.length})'));
          children.add(const SizedBox(height: 8));
          if (s.loading && s.rows.isEmpty) {
            children.add(const LinearProgressIndicator());
          }
          if (s.error != null) {
            children.add(
              Padding(
                padding: const EdgeInsets.only(bottom: 8),
                child: Text(
                  'Could not read the devices: ${s.error}',
                  style: TextStyle(color: theme.colorScheme.error),
                ),
              ),
            );
          }
          if (s.older && s.rows.isNotEmpty) {
            children.add(
              Padding(
                padding: const EdgeInsets.only(bottom: 8),
                child: Text(
                  'This server is older than 0.22, so the app asks each '
                  'camera itself, which is slower. Update the server to '
                  'see every camera at once.',
                  style: theme.textTheme.bodySmall,
                ),
              ),
            );
          }
          if (!s.loading && s.error == null && s.rows.isEmpty) {
            children.add(
              const Text('No cameras yet. Add one with Add camera.'),
            );
          }
          if (rows.isNotEmpty && wide) {
            children.add(
              _DeviceTable(
                rows: rows,
                keyOf: (r) => _rowKey(s, r),
                sort: _sort,
                ascending: _ascending,
                selected: selSite == s ? sel!.$2 : null,
                reading: s.reading,
                onSort: (c) => setState(() {
                  _ascending = _sort == c ? !_ascending : true;
                  _sort = c;
                }),
                onTap: (r) => setState(
                  () => _selected = selSite == s && sel!.$2 == r.cameraId
                      ? null
                      : (s, r.cameraId),
                ),
              ),
            );
          } else {
            for (final r in rows) {
              children.add(
                _DeviceRow(
                  key: ValueKey(_rowKey(s, r)),
                  row: r,
                  reading: s.reading.contains(r.cameraId),
                  error: s.older
                      ? s.details[r.cameraId]?.error ?? ''
                      : r.checkError,
                  selected: selSite == s && sel!.$2 == r.cameraId,
                  onTap: () => setState(
                    () => _selected = selSite == s && sel!.$2 == r.cameraId
                        ? null
                        : (s, r.cameraId),
                  ),
                ),
              );
            }
          }
          final found = s.found;
          if (found != null) {
            final fresh = [
              for (final d in found)
                if (!_added(s, d)) d,
            ];
            final admin = s.adder;
            children.addAll([
              const SizedBox(height: 24),
              label('FOUND ON THE NETWORK, NOT ADDED (${fresh.length})'),
              const SizedBox(height: 8),
              if (fresh.isEmpty)
                const Text(
                  'Every camera that answered is already added. Cameras on '
                  'other subnets don\'t answer a scan: add them by address.',
                ),
              for (final d in fresh)
                ListTile(
                  key: ValueKey('found-${s.name}-${d.address}'),
                  leading: const Icon(Icons.videocam_outlined),
                  title: Text(d.name.isEmpty ? d.host : d.name),
                  subtitle: Text(
                    [d.host, if (d.hardware.isNotEmpty) d.hardware].join(' · '),
                  ),
                  trailing: admin != null
                      ? OutlinedButton(
                          key: ValueKey('found-add-${d.address}'),
                          onPressed: () => _add(s, d),
                          child: Text(
                            'Add…',
                            semanticsLabel:
                                'Add ${d.name.isEmpty ? d.host : d.name}',
                          ),
                        )
                      : IconButton(
                          tooltip: 'Copy the address, for Add camera',
                          icon: const Icon(Icons.copy),
                          onPressed: () {
                            Clipboard.setData(ClipboardData(text: d.address));
                            _snack(context, 'Copied ${d.address}.');
                          },
                        ),
                ),
            ]);
          }
          children.add(const SizedBox(height: 16));
        }
        final list = ListView(
          padding: const EdgeInsets.all(16),
          children: children,
        );
        Widget? panel;
        if (selSite != null && selRow != null) {
          final s = selSite;
          final cam = _cameraOf(s, selRow);
          final src = s.setup;
          panel = _DevicePanel(
            camera: cam,
            row: selRow,
            server: many ? s.name : '',
            details: s.details[cam.id],
            reading: s.reading.contains(cam.id),
            onRefresh: () => _read(s, cam.id),
            onReplace: () => _replace(s, cam),
            onPassword: () => _password(s, cam),
            onReboot: () => _reboot(s, cam),
            onRemove: src is DeviceListSource
                ? () => _remove(s, src as DeviceListSource, cam)
                : null,
            onSettings: s.home && widget.onSettings != null
                ? () => widget.onSettings!(cam)
                : null,
            onEncryption: src is CameraEncryptionSource
                ? () => _encryption(s, cam, src as CameraEncryptionSource)
                : null,
          );
        }
        if (wide) {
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

  /// A row's key: the camera id on the home server, as before several
  /// servers; with the server's place for the others.
  String _rowKey(_Site s, DeviceRow r) {
    final i = _sites.indexOf(s);
    return i == 0 ? 'device-${r.cameraId}' : 'device-$i-${r.cameraId}';
  }
}

/// A status as an icon, a colour and a word.
(IconData, Color, String) _statusLook(BuildContext context, DeviceStatus s) {
  final theme = Theme.of(context);
  return switch (s) {
    DeviceStatus.connected => (
      Icons.check_circle,
      StateColors.read(context).normal,
      s.label,
    ),
    DeviceStatus.notPresent => (Icons.cancel, theme.colorScheme.error, s.label),
    DeviceStatus.notChecked => (
      Icons.help_outline,
      theme.colorScheme.outline,
      s.label,
    ),
  };
}

/// An icon and a word, the icon only decoration.
class _IconWord extends StatelessWidget {
  const _IconWord(this.icon, this.color, this.text);
  final IconData icon;
  final Color color;
  final String text;

  @override
  Widget build(BuildContext context) => Row(
    mainAxisSize: MainAxisSize.min,
    children: [
      Icon(icon, size: 18, color: color),
      const SizedBox(width: 6),
      Flexible(child: Text(text)),
    ],
  );
}

/// The devices table: a header to sort by each column, and a row per
/// camera that picks it.
class _DeviceTable extends StatelessWidget {
  const _DeviceTable({
    required this.rows,
    required this.keyOf,
    required this.sort,
    required this.ascending,
    required this.selected,
    required this.reading,
    required this.onSort,
    required this.onTap,
  });

  final List<DeviceRow> rows;
  final String Function(DeviceRow r) keyOf;
  final DeviceColumn sort;
  final bool ascending;
  final int? selected;
  final Set<int> reading;
  final void Function(DeviceColumn c) onSort;
  final void Function(DeviceRow r) onTap;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final head = theme.textTheme.labelLarge?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    Widget cell(DeviceColumn c, Widget child) => Expanded(
      flex: c.flex,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 10),
        child: child,
      ),
    );
    return Card(
      margin: EdgeInsets.zero,
      clipBehavior: Clip.antiAlias,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              for (final c in DeviceColumn.values)
                Expanded(
                  flex: c.flex,
                  child: Semantics(
                    button: true,
                    label: c == sort
                        ? '${c.label}, sorted ${ascending ? 'A to Z' : 'Z to A'}'
                        : 'Sort by ${c.label}',
                    excludeSemantics: true,
                    child: InkWell(
                      key: ValueKey('device-sort-${c.name}'),
                      onTap: () => onSort(c),
                      child: Padding(
                        padding: const EdgeInsets.symmetric(
                          horizontal: 8,
                          vertical: 10,
                        ),
                        child: Row(
                          children: [
                            Flexible(child: Text(c.label, style: head)),
                            if (c == sort)
                              Icon(
                                ascending
                                    ? Icons.arrow_upward
                                    : Icons.arrow_downward,
                                size: 16,
                                color: theme.colorScheme.primary,
                              ),
                          ],
                        ),
                      ),
                    ),
                  ),
                ),
            ],
          ),
          const Divider(height: 1),
          for (final r in rows) ...[
            Builder(
              builder: (context) {
                final (icon, color, status) = _statusLook(context, r.status);
                final secure = securityText(r.secure);
                return Semantics(
                  selected: r.cameraId == selected,
                  button: true,
                  label:
                      '${r.name}, ${r.address}, ${r.makeModel}, '
                      '${r.mac.isEmpty ? 'MAC not known' : 'MAC ${r.mac}'}, '
                      '$status, $secure'
                      '${r.replacedAt != null ? ', ${replacedText(r.replacedAt!)}' : ''}',
                  excludeSemantics: true,
                  child: Material(
                    color: r.cameraId == selected
                        ? theme.colorScheme.secondaryContainer
                        : Colors.transparent,
                    child: InkWell(
                      key: ValueKey(keyOf(r)),
                      onTap: () => onTap(r),
                      child: Row(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          cell(
                            DeviceColumn.name,
                            Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                Text(r.name),
                                if (r.replacedAt != null)
                                  Text(
                                    replacedText(r.replacedAt!),
                                    style: theme.textTheme.bodySmall?.copyWith(
                                      color: theme.colorScheme.onSurfaceVariant,
                                    ),
                                  ),
                              ],
                            ),
                          ),
                          cell(DeviceColumn.address, Text(r.address)),
                          cell(DeviceColumn.model, Text(r.makeModel)),
                          cell(
                            DeviceColumn.mac,
                            Text(
                              r.mac.isNotEmpty
                                  ? r.mac
                                  : reading.contains(r.cameraId)
                                  ? 'Reading…'
                                  : '–',
                            ),
                          ),
                          cell(
                            DeviceColumn.status,
                            _IconWord(icon, color, status),
                          ),
                          cell(
                            DeviceColumn.security,
                            _IconWord(
                              r.secure ? Icons.lock : Icons.lock_open,
                              r.secure
                                  ? StateColors.read(context).normal
                                  : theme.colorScheme.outline,
                              secure,
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                );
              },
            ),
            const Divider(height: 1),
          ],
        ],
      ),
    );
  }
}

/// A device as a card, on narrow screens.
class _DeviceRow extends StatelessWidget {
  const _DeviceRow({
    super.key,
    required this.row,
    required this.reading,
    required this.error,
    required this.selected,
    required this.onTap,
  });

  final DeviceRow row;
  final bool reading, selected;
  final String error;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final r = row;
    final (icon, color, status) = _statusLook(context, r.status);
    return Card(
      margin: const EdgeInsets.only(bottom: 8),
      color: selected ? theme.colorScheme.secondaryContainer : null,
      child: ListTile(
        onTap: onTap,
        selected: selected,
        leading: Icon(icon, color: color, semanticLabel: status),
        title: Text(r.name),
        subtitle: Text(
          [
            status,
            r.address,
            r.makeModel,
            r.mac,
            securityText(r.secure),
            if (r.replacedAt != null) replacedText(r.replacedAt!),
            if (reading) 'Reading…',
            error,
          ].where((s) => s.isNotEmpty).join(' · '),
        ),
        trailing: Icon(
          r.secure ? Icons.lock : Icons.lock_open,
          size: 18,
          color: r.secure
              ? StateColors.read(context).normal
              : theme.colorScheme.outline,
        ),
      ),
    );
  }
}

class _DevicePanel extends StatelessWidget {
  const _DevicePanel({
    required this.camera,
    required this.row,
    required this.server,
    required this.details,
    required this.reading,
    required this.onRefresh,
    required this.onReplace,
    required this.onPassword,
    required this.onReboot,
    this.onRemove,
    this.onEncryption,
    this.onSettings,
  });

  /// Opens the camera's settings page; null hides the button.
  final VoidCallback? onSettings;

  final Camera camera;
  final DeviceRow row;

  /// The server's name, with several; else empty.
  final String server;

  /// What the app read from the camera itself, after Read again.
  final DeviceDetails? details;
  final bool reading;
  final VoidCallback onRefresh, onReplace, onPassword, onReboot;

  /// Removes the camera from the server; null hides it.
  final VoidCallback? onRemove;

  /// Switches the camera's video between encrypted and plain; null hides it.
  final VoidCallback? onEncryption;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final d = details;
    final host = row.address;
    Widget line(String k, Widget v) => Padding(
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
          Expanded(child: v),
        ],
      ),
    );
    Widget pair(String k, String v) =>
        line(k, SelectableText(v.isEmpty ? '–' : v));
    final (icon, color, status) = _statusLook(context, row.status);
    final macs = [
      for (final n in d?.network ?? const <NetworkPort>[])
        if (n.mac.isNotEmpty) n.mac,
    ];
    final error = d != null && d.error.isNotEmpty ? d.error : row.checkError;
    return Material(
      color: theme.colorScheme.surfaceContainerLow,
      child: ListView(
        padding: const EdgeInsets.all(20),
        children: [
          Row(
            children: [
              Expanded(
                child: Semantics(
                  header: true,
                  child: Text(camera.name, style: theme.textTheme.titleMedium),
                ),
              ),
              IconButton(
                tooltip: 'Read again from the camera',
                onPressed: reading ? null : onRefresh,
                icon: const Icon(Icons.refresh),
              ),
            ],
          ),
          Text(
            [
              '${camera.manufacturer} ${camera.model}'.trim(),
              if (server.isNotEmpty) 'on $server',
            ].where((s) => s.isNotEmpty).join(' · '),
            style: theme.textTheme.bodyMedium?.copyWith(
              color: theme.colorScheme.onSurfaceVariant,
            ),
          ),
          const SizedBox(height: 12),
          line('Status', _IconWord(icon, color, status)),
          if (row.replacedAt != null)
            line('Replaced', Text(replacedText(row.replacedAt!))),
          pair('IP address', host),
          if (macs.isEmpty) pair('MAC address', row.mac),
          for (final n in d?.network ?? const <NetworkPort>[]) ...[
            pair('MAC address', n.mac),
            if (n.ipv4.isNotEmpty && n.ipv4 != host)
              pair('Camera says', '${n.ipv4}${n.dhcp ? ' (DHCP)' : ''}'),
            if (n.ipv4 == host) pair('Addressing', n.dhcp ? 'DHCP' : 'Fixed'),
          ],
          if (row.httpPort > 0 || row.httpsPort > 0 || row.rtspPort > 0)
            pair(
              'Ports',
              [
                if (row.httpPort > 0) 'HTTP ${row.httpPort}',
                if (row.httpsPort > 0) 'HTTPS ${row.httpsPort}',
                if (row.rtspPort > 0) 'RTSP ${row.rtspPort}',
              ].join(', '),
            ),
          pair('Firmware', camera.firmware),
          pair('Serial number', camera.serial),
          line(
            'Security',
            _IconWord(
              row.secure ? Icons.lock : Icons.lock_open,
              row.secure
                  ? StateColors.read(context).normal
                  : theme.colorScheme.outline,
              securityText(row.secure),
            ),
          ),
          if (camera.videoEncryption.isNotEmpty)
            pair('Video', switch (camera.videoEncryption) {
              'rtsps' => 'RTSPS (encrypted)',
              'mixed' => 'Some streams encrypted',
              _ when camera.plainVideo => 'RTSP (not encrypted, as chosen)',
              _ => 'RTSP (not encrypted)',
            }),
          pair('Signs in as', camera.username),
          if (row.checkedAt != null && d == null)
            pair('Last read', _when(row.checkedAt!)),
          if (reading) pair('', 'Reading…'),
          if (error.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(top: 8),
              child: Text(
                error,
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
              if (onRemove != null)
                OutlinedButton.icon(
                  key: const ValueKey('device-remove'),
                  onPressed: onRemove,
                  style: OutlinedButton.styleFrom(
                    foregroundColor: theme.colorScheme.error,
                  ),
                  icon: const Icon(Icons.delete_outline),
                  label: const Text('Remove from Amax…'),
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

  /// "3 Dec 2026, 14:05".
  static String _when(DateTime t) {
    final l = t.toLocal();
    String two(int n) => n.toString().padLeft(2, '0');
    return '${l.day} ${_months[l.month - 1]} ${l.year}, '
        '${two(l.hour)}:${two(l.minute)}';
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
            XTypeGroup(
              label: '${AppBrand.name} backup',
              extensions: ['amaxbackup'],
            ),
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
        XTypeGroup(
          label: '${AppBrand.name} backup',
          extensions: ['amaxbackup'],
        ),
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
              '${r.restarting ? 'The server is restarting now. Sign in again in a minute.' : 'Restart the ${AppBrand.name} server to finish.'}',
            ),
            actions: [
              FilledButton(
                onPressed: () => Navigator.pop(context),
                child: const Text('Done'),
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
      FilledButton(
        onPressed: _done,
        child: Text(widget.twice ? 'Make backup' : 'Continue'),
      ),
    ],
  );
}
