import 'dart:async';
import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/clocks.dart';
import '../api/models.dart';
import '../state/board.dart';
import '../state/groups.dart';
import '../ui/ptz.dart';
import '../ui/widgets.dart';
import 'camera_clocks.dart' show driftText;
import 'camera_device.dart';
import 'camera_fields.dart';
import 'cameras.dart' show ApplyToCamerasDialog;
import 'setup.dart' show CameraPasswordDialog, ReplaceCameraDialog;

/// The parts of the camera settings page, in the order they are listed.
enum CameraSettingsTab {
  general('General', Icons.info_outline),
  network('Network', Icons.lan_outlined),
  image('Image', Icons.tune),
  streams('Streams', Icons.stream),
  recording('Recording', Icons.fiber_manual_record_outlined),
  analytics('Motion and AI', Icons.directions_run),
  privacy('Privacy', Icons.visibility_off_outlined),
  ptz('PTZ', Icons.control_camera),
  clock('Clock', Icons.schedule);

  const CameraSettingsTab(this.label, this.icon);
  final String label;
  final IconData icon;
}

/// Opens the settings page of one camera (admins).
Future<void> openCameraSettings(
  BuildContext context, {
  required Board board,
  required VmsActions actions,
  required int cameraId,
  CameraSettingsTab tab = CameraSettingsTab.general,
}) async {
  var templates = const <String>[];
  try {
    templates = await actions.recordTemplates?.call() ?? const [];
  } catch (_) {
    // The page still works without schedules to pick.
  }
  if (!context.mounted) return;
  await Navigator.of(context).push(
    MaterialPageRoute<void>(
      builder: (_) => CameraSettingsPage(
        board: board,
        actions: actions,
        cameraId: cameraId,
        templates: templates,
        initialTab: tab,
      ),
    ),
  );
}

/// Every setting of one camera on one page, in tabs: what the server
/// keeps (name, recording, analytics, privacy) and what the camera keeps
/// (network, image, streams, PTZ and clock), read from and written to the
/// camera through the server.
class CameraSettingsPage extends StatefulWidget {
  const CameraSettingsPage({
    super.key,
    required this.board,
    required this.cameraId,
    this.actions = const VmsActions(),
    this.templates = const [],
    this.initialTab = CameraSettingsTab.general,
  });

  final Board board;
  final int cameraId;
  final VmsActions actions;

  /// Names of the server's recording schedules.
  final List<String> templates;
  final CameraSettingsTab initialTab;

  @override
  State<CameraSettingsPage> createState() => _CameraSettingsPageState();
}

class _CameraSettingsPageState extends State<CameraSettingsPage> {
  late CameraSettingsTab _tab = widget.initialTab;
  CameraDraft? _draft;
  bool _saving = false;

  Board get board => widget.board;

  Camera? get _camera =>
      board.cameras.where((c) => c.id == widget.cameraId).firstOrNull;

  @override
  void initState() {
    super.initState();
    final c = _camera;
    if (c != null) _draft = _makeDraft(c);
  }

  CameraDraft _makeDraft(Camera c) => CameraDraft.of(
    c,
    groups: groupPaths(board.tiles),
    picture: widget.actions.snapshot == null
        ? null
        : () => widget.actions.snapshot!(c),
    objectDetection: board.media.objectDetection,
    defaultRetentionDays: board.media.retentionDays,
    others: [
      for (final o in board.cameras)
        if (o.id != c.id) o,
    ],
    templates: widget.templates,
  );

  @override
  void dispose() {
    _draft?.dispose();
    super.dispose();
  }

  /// The tabs this app and server can show.
  List<CameraSettingsTab> get _tabs => [
    CameraSettingsTab.general,
    if (board.source is CameraNetworkSource) CameraSettingsTab.network,
    if (board.source is CameraDeviceSource) ...[
      CameraSettingsTab.image,
      CameraSettingsTab.streams,
    ],
    if (widget.actions.editCamera != null) ...[
      CameraSettingsTab.recording,
      CameraSettingsTab.analytics,
      CameraSettingsTab.privacy,
    ],
    if (widget.actions.ptz != null) CameraSettingsTab.ptz,
    if (board.source is ClockSource) CameraSettingsTab.clock,
  ];

  /// Tabs whose changes wait for Save; the others change the camera at
  /// once with their own buttons.
  static const _saved = {
    CameraSettingsTab.general,
    CameraSettingsTab.recording,
    CameraSettingsTab.analytics,
    CameraSettingsTab.privacy,
  };

  Future<void> _save() async {
    final draft = _draft, cam = _camera, edit = widget.actions.editCamera;
    if (draft == null || cam == null || edit == null) return;
    final change = draft.toEdit();
    if (change == null) {
      setState(() => _tab = CameraSettingsTab.general);
      return;
    }
    setState(() => _saving = true);
    final messenger = ScaffoldMessenger.of(context);
    try {
      await edit(cam, change);
      draft.saved();
      messenger.showSnackBar(
        const SnackBar(content: Text('Camera settings saved.')),
      );
    } catch (e) {
      messenger.showSnackBar(
        SnackBar(content: Text('Could not save them: ${errorText(e)}')),
      );
    } finally {
      if (mounted) setState(() => _saving = false);
    }
  }

  Future<bool> _confirmLeave() async {
    final draft = _draft;
    if (draft == null || !draft.dirty) return true;
    final leave = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Leave without saving?'),
        content: const Text(
          'Changes to the name, recording, analytics or privacy zones are '
          'not saved yet.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Keep editing'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Leave'),
          ),
        ],
      ),
    );
    return leave == true;
  }

  Widget _body(Camera cam, CameraDraft draft) {
    final src = board.source;
    Widget form(List<Widget> children) => ListView(
      padding: const EdgeInsets.fromLTRB(24, 16, 24, 24),
      children: [
        Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 640),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: children,
            ),
          ),
        ),
      ],
    );
    final others = draft.others.isNotEmpty;
    return switch (_tab) {
      CameraSettingsTab.general => form([
        _DeviceSummary(
          camera: cam,
          setup: src is SetupSource ? src as SetupSource : null,
        ),
        const SizedBox(height: 24),
        if (widget.actions.editCamera != null)
          CameraGeneralFields(draft: draft),
        if (src is SetupSource) ...[
          const SizedBox(height: 24),
          _Maintenance(camera: cam, setup: src as SetupSource),
        ],
      ]),
      CameraSettingsTab.network => _NetworkTab(
        key: ValueKey('network-${cam.id}'),
        source: src as CameraNetworkSource,
        camera: cam,
      ),
      CameraSettingsTab.image || CameraSettingsTab.streams => _DeviceTab(
        key: ValueKey('device-${cam.id}-${_tab.name}'),
        source: src as CameraDeviceSource,
        camera: cam,
        streams: _tab == CameraSettingsTab.streams,
        others: draft.others,
        snapshot: widget.actions.snapshot == null
            ? null
            : () => widget.actions.snapshot!(cam),
      ),
      CameraSettingsTab.recording => form([
        CameraRecordingFields(draft: draft),
        if (others) ...[
          const SizedBox(height: 16),
          Align(
            alignment: Alignment.centerLeft,
            child: ApplyToOthersButton(draft: draft),
          ),
        ],
      ]),
      CameraSettingsTab.analytics => form([
        CameraAnalyticsFields(draft: draft),
        if (others) ...[
          const SizedBox(height: 16),
          Align(
            alignment: Alignment.centerLeft,
            child: ApplyToOthersButton(draft: draft),
          ),
        ],
      ]),
      CameraSettingsTab.privacy => form([
        Text(
          'Hidden areas are covered for every operator. The camera hides '
          'them itself when it can, so recordings and exports hide them '
          'too.',
          style: Theme.of(context).textTheme.bodyMedium,
        ),
        const SizedBox(height: 8),
        CameraPrivacyFields(draft: draft),
      ]),
      CameraSettingsTab.ptz => form([
        _PtzTab(source: widget.actions.ptz!, cameraId: cam.id),
      ]),
      CameraSettingsTab.clock => form([
        _ClockTab(source: src as ClockSource, cameraId: cam.id),
      ]),
    };
  }

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: board,
    builder: (context, _) {
      final cam = _camera;
      final draft = _draft;
      if (cam == null || draft == null) {
        return Scaffold(
          appBar: AppBar(title: const Text('Camera settings')),
          body: const EmptyState(
            icon: Icons.videocam_off_outlined,
            title: 'This camera was removed',
          ),
        );
      }
      final tabs = _tabs;
      if (!tabs.contains(_tab)) _tab = tabs.first;
      final theme = Theme.of(context);
      final canSave = widget.actions.editCamera != null;
      return PopScope(
        canPop: false,
        onPopInvokedWithResult: (popped, _) async {
          if (popped) return;
          final nav = Navigator.of(context);
          if (await _confirmLeave()) nav.pop();
        },
        child: Scaffold(
          appBar: AppBar(
            title: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                const Text('Camera settings'),
                Text(
                  [
                    cam.name,
                    '${cam.manufacturer} ${cam.model}'.trim(),
                  ].where((s) => s.isNotEmpty).join(' · '),
                  style: theme.textTheme.bodySmall,
                  overflow: TextOverflow.ellipsis,
                ),
              ],
            ),
            actions: [
              if (canSave)
                ListenableBuilder(
                  listenable: draft,
                  builder: (context, _) => Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 12),
                    child: FilledButton.icon(
                      key: const ValueKey('save-camera-settings'),
                      onPressed: draft.dirty && !_saving ? _save : null,
                      icon: _saving
                          ? const SizedBox.square(
                              dimension: 16,
                              child: CircularProgressIndicator(strokeWidth: 2),
                            )
                          : const Icon(Icons.save_outlined),
                      label: Text(draft.dirty ? 'Save changes' : 'Saved'),
                    ),
                  ),
                ),
            ],
          ),
          body: LayoutBuilder(
            builder: (context, box) {
              final note = _saved.contains(_tab) || !canSave
                  ? null
                  : Material(
                      color: theme.colorScheme.surfaceContainerHigh,
                      child: Padding(
                        padding: const EdgeInsets.symmetric(
                          horizontal: 24,
                          vertical: 8,
                        ),
                        child: Text(
                          'These settings are kept in the camera itself and '
                          'change when you press their own button, not Save.',
                          style: theme.textTheme.bodySmall,
                        ),
                      ),
                    );
              final content = Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  ?note,
                  Expanded(child: _body(cam, draft)),
                ],
              );
              if (box.maxWidth >= 760) {
                return Row(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    SizedBox(
                      width: 220,
                      child: Material(
                        color: theme.colorScheme.surfaceContainerLow,
                        child: ListView(
                          padding: const EdgeInsets.symmetric(vertical: 8),
                          children: [
                            for (final t in tabs)
                              ListTile(
                                key: ValueKey('camera-tab-${t.name}'),
                                leading: Icon(t.icon),
                                title: Text(t.label),
                                selected: t == _tab,
                                selectedTileColor:
                                    theme.colorScheme.secondaryContainer,
                                onTap: () => setState(() => _tab = t),
                              ),
                          ],
                        ),
                      ),
                    ),
                    const VerticalDivider(width: 1),
                    Expanded(child: content),
                  ],
                );
              }
              return Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  SingleChildScrollView(
                    scrollDirection: Axis.horizontal,
                    padding: const EdgeInsets.symmetric(
                      horizontal: 12,
                      vertical: 8,
                    ),
                    child: Row(
                      children: [
                        for (final t in tabs)
                          Padding(
                            padding: const EdgeInsets.only(right: 8),
                            child: ChoiceChip(
                              key: ValueKey('camera-tab-${t.name}'),
                              avatar: Icon(t.icon, size: 18),
                              label: Text(t.label),
                              selected: t == _tab,
                              onSelected: (_) => setState(() => _tab = t),
                            ),
                          ),
                      ],
                    ),
                  ),
                  const Divider(height: 1),
                  Expanded(child: content),
                ],
              );
            },
          ),
        ),
      );
    },
  );
}

/// Label: value rows, as on a device's information panel.
class _InfoRows extends StatelessWidget {
  const _InfoRows(this.rows);
  final List<(String, String)> rows;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (final (k, v) in rows)
          Padding(
            padding: const EdgeInsets.symmetric(vertical: 3),
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                SizedBox(
                  width: 130,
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
          ),
      ],
    );
  }
}

/// The camera's make, model, firmware, serial number, address and MAC.
class _DeviceSummary extends StatefulWidget {
  const _DeviceSummary({required this.camera, this.setup});
  final Camera camera;
  final SetupSource? setup;

  @override
  State<_DeviceSummary> createState() => _DeviceSummaryState();
}

class _DeviceSummaryState extends State<_DeviceSummary> {
  DeviceDetails? _details;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    final s = widget.setup;
    if (s == null) return;
    try {
      final d = await s.deviceDetails(widget.camera.id);
      if (mounted) setState(() => _details = d);
    } catch (e) {
      if (mounted) {
        setState(
          () => _details = DeviceDetails(
            cameraId: widget.camera.id,
            error: errorText(e),
          ),
        );
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = widget.camera;
    final d = _details;
    final host = Uri.tryParse(c.deviceUrl)?.host ?? c.deviceUrl;
    return Card(
      margin: EdgeInsets.zero,
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text('Device', style: Theme.of(context).textTheme.titleMedium),
            const SizedBox(height: 8),
            _InfoRows([
              ('Make and model', '${c.manufacturer} ${c.model}'.trim()),
              ('Firmware', c.firmware),
              ('Serial number', c.serial),
              ('Address', host),
              if (widget.setup != null)
                ('MAC address', d == null ? 'Reading…' : d.mac),
              (
                'Connection',
                switch ((c.controlEncryption, c.videoEncryption)) {
                  ('https', 'rtsps') => 'Encrypted (HTTPS and RTSPS)',
                  ('https', _) => 'Encrypted control (HTTPS), plain video',
                  (_, 'rtsps') => 'Plain control (HTTP), encrypted video',
                  ('', '') => '',
                  _ => 'Plain (HTTP and RTSP)',
                },
              ),
              if (c.streams.isNotEmpty)
                ('Streams', c.streams.map((s) => s.summary).join('\n')),
            ]),
            if (d != null && d.error.isNotEmpty)
              Padding(
                padding: const EdgeInsets.only(top: 8),
                child: Text(
                  d.error,
                  style: TextStyle(color: Theme.of(context).colorScheme.error),
                ),
              ),
          ],
        ),
      ),
    );
  }
}

/// Restart, password and replace: looking after the camera itself.
class _Maintenance extends StatelessWidget {
  const _Maintenance({required this.camera, required this.setup});
  final Camera camera;
  final SetupSource setup;

  Future<void> _reboot(BuildContext context) async {
    final yes = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Restart ${camera.name}?'),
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
    if (yes != true || !context.mounted) return;
    final messenger = ScaffoldMessenger.of(context);
    try {
      await setup.rebootCamera(camera.id);
      messenger.showSnackBar(
        SnackBar(content: Text('${camera.name} is restarting.')),
      );
    } catch (e) {
      messenger.showSnackBar(SnackBar(content: Text(errorText(e))));
    }
  }

  @override
  Widget build(BuildContext context) {
    final messenger = ScaffoldMessenger.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text('Maintenance', style: Theme.of(context).textTheme.titleMedium),
        const SizedBox(height: 8),
        Wrap(
          spacing: 12,
          runSpacing: 8,
          children: [
            OutlinedButton.icon(
              onPressed: () => _reboot(context),
              icon: const Icon(Icons.restart_alt),
              label: const Text('Restart camera'),
            ),
            OutlinedButton.icon(
              onPressed: () async {
                final ok = await showDialog<bool>(
                  context: context,
                  builder: (_) =>
                      CameraPasswordDialog(setup: setup, camera: camera),
                );
                if (ok == true) {
                  messenger.showSnackBar(
                    SnackBar(
                      content: Text('Changed the password on ${camera.name}.'),
                    ),
                  );
                }
              },
              icon: const Icon(Icons.password),
              label: const Text('Change camera password'),
            ),
            OutlinedButton.icon(
              onPressed: () async {
                final c = await showDialog<Camera>(
                  context: context,
                  builder: (_) =>
                      ReplaceCameraDialog(setup: setup, camera: camera),
                );
                if (c != null) {
                  messenger.showSnackBar(
                    SnackBar(
                      content: Text(
                        '${camera.name} now uses '
                        '${Uri.tryParse(c.deviceUrl)?.host ?? c.deviceUrl}.',
                      ),
                    ),
                  );
                }
              },
              icon: const Icon(Icons.swap_horiz),
              label: const Text('Replace camera or change its address'),
            ),
          ],
        ),
      ],
    );
  }
}

final _ipv4 = RegExp(
  r'^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$',
);

/// The camera's IP settings: DHCP or a fixed address, subnet, gateway, DNS
/// and ports. Sent to the camera at once; the server then follows it to
/// its new address.
class _NetworkTab extends StatefulWidget {
  const _NetworkTab({super.key, required this.source, required this.camera});
  final CameraNetworkSource source;
  final Camera camera;

  @override
  State<_NetworkTab> createState() => _NetworkTabState();
}

class _NetworkTabState extends State<_NetworkTab> {
  CameraNetworkSettings? _was;
  NetworkMove? _move;
  String? _loadError;
  String? _error;
  bool _busy = false;
  Timer? _poll;

  bool _dhcp = false, _dnsDhcp = false;
  final _address = TextEditingController();
  final _mask = TextEditingController();
  final _gateway = TextEditingController();
  final _dns1 = TextEditingController();
  final _dns2 = TextEditingController();
  final _http = TextEditingController();
  final _https = TextEditingController();
  final _rtsp = TextEditingController();

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void dispose() {
    _poll?.cancel();
    for (final c in [
      _address,
      _mask,
      _gateway,
      _dns1,
      _dns2,
      _http,
      _https,
      _rtsp,
    ]) {
      c.dispose();
    }
    super.dispose();
  }

  Future<void> _load({bool fill = true}) async {
    setState(() => _loadError = null);
    try {
      final r = await widget.source.cameraNetwork(widget.camera.id);
      if (!mounted) return;
      setState(() {
        _move = r.move;
        if (r.settings == null) {
          if (_was == null) _loadError = r.error;
        } else if (fill || _was == null) {
          _fill(r.settings!);
        }
      });
      _watch();
    } catch (e) {
      if (mounted) setState(() => _loadError = errorText(e));
    }
  }

  void _fill(CameraNetworkSettings n) {
    _was = n;
    _dhcp = n.dhcp;
    _dnsDhcp = n.dnsFromDhcp;
    _address.text = n.address;
    _mask.text = n.prefix > 0 ? prefixToMask(n.prefix) : '';
    _gateway.text = n.gateway;
    _dns1.text = n.dns.isNotEmpty ? n.dns[0] : '';
    _dns2.text = n.dns.length > 1 ? n.dns[1] : '';
    _http.text = n.httpPort > 0 ? '${n.httpPort}' : '';
    _https.text = n.httpsPort > 0 ? '${n.httpsPort}' : '';
    _rtsp.text = n.rtspPort > 0 ? '${n.rtspPort}' : '';
  }

  /// While the server looks for the camera, asks again every few seconds.
  void _watch() {
    _poll?.cancel();
    if (_move?.state != 'waiting') return;
    _poll = Timer(const Duration(seconds: 3), () {
      if (mounted) _load(fill: _move?.state != 'waiting');
    });
  }

  /// The settings typed, or null with [_error] set.
  CameraNetworkSettings? _typed() {
    final was = _was!;
    String? bad;
    int port(TextEditingController c, int before, String name) {
      final t = c.text.trim();
      if (t.isEmpty) return before;
      final n = int.tryParse(t);
      if (n == null || n < 1 || n > 65535) {
        bad ??= 'The $name port must be a number from 1 to 65535.';
        return before;
      }
      return n;
    }

    final address = _address.text.trim();
    final gateway = _gateway.text.trim();
    final prefix = maskToPrefix(_mask.text);
    final dns = [
      for (final c in [_dns1, _dns2])
        if (c.text.trim().isNotEmpty) c.text.trim(),
    ];
    if (!_dhcp) {
      if (!_ipv4.hasMatch(address)) {
        bad = 'Type the IP address as four numbers, such as 192.168.1.50.';
      } else if (prefix == null || prefix < 1 || prefix > 30) {
        bad = 'Type the subnet mask as four numbers, such as 255.255.255.0.';
      } else if (gateway.isNotEmpty && !_ipv4.hasMatch(gateway)) {
        bad = 'Type the gateway as four numbers, such as 192.168.1.1.';
      }
    }
    if (!_dhcp || !_dnsDhcp) {
      for (final d in dns) {
        if (!_ipv4.hasMatch(d)) bad ??= '$d is not an IPv4 address.';
      }
    }
    final out = was.copyWith(
      dhcp: _dhcp,
      address: _dhcp ? was.address : address,
      prefix: _dhcp ? was.prefix : prefix,
      gateway: _dhcp ? was.gateway : gateway,
      dnsFromDhcp: _dhcp && _dnsDhcp,
      dns: dns,
      httpPort: port(_http, was.httpPort, 'HTTP'),
      httpsPort: port(_https, was.httpsPort, 'HTTPS'),
      rtspPort: port(_rtsp, was.rtspPort, 'RTSP'),
    );
    setState(() => _error = bad);
    return bad == null ? out : null;
  }

  Future<void> _apply() async {
    final want = _typed();
    final was = _was;
    if (want == null || was == null) return;
    final moves =
        want.dhcp != was.dhcp ||
        (!want.dhcp && want.address != was.address) ||
        want.httpPort != was.httpPort ||
        want.httpsPort != was.httpsPort ||
        want.rtspPort != was.rtspPort;
    final name = widget.camera.name;
    final yes = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        icon: moves ? const Icon(Icons.warning_amber_rounded) : null,
        title: Text(moves ? 'Change how $name is reached?' : 'Send to $name?'),
        content: SizedBox(
          width: 420,
          child: Text(
            moves
                ? [
                    if (want.dhcp && !was.dhcp)
                      'The camera will ask the network for a new address. '
                          'The server looks for it by its serial number, '
                          'which only works on the server\'s own network.',
                    if (!want.dhcp && want.address != was.address)
                      'The camera moves to ${want.address}. Make sure the '
                          'server can reach that address, or the camera '
                          'will be lost until it is fixed on site.',
                    'Its video stops for a moment, and the camera may '
                        'restart. The server then finds it again and points '
                        'its video and recording at the new settings.',
                  ].join('\n\n')
                : 'The camera keeps its address; video carries on.',
          ),
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Change it'),
          ),
        ],
      ),
    );
    if (yes != true || !mounted) return;
    setState(() => _busy = true);
    final messenger = ScaffoldMessenger.of(context);
    try {
      final r = await widget.source.setCameraNetwork(widget.camera.id, want);
      if (!mounted) return;
      messenger.showSnackBar(
        SnackBar(
          content: Text(
            r.moving
                ? 'Sent. Waiting for $name to answer'
                      '${r.address.isEmpty ? '' : ' at ${r.address}'}…'
                : 'Network settings sent to $name.',
          ),
        ),
      );
      await _load(fill: !r.moving);
    } catch (e) {
      if (mounted) setState(() => _error = errorText(e));
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Widget _field(
    TextEditingController c,
    String label, {
    String? helper,
    bool enabled = true,
    Key? key,
  }) => Padding(
    padding: const EdgeInsets.only(bottom: 12),
    child: TextField(
      key: key,
      controller: c,
      enabled: enabled && !_busy,
      style: const TextStyle(fontSize: 16),
      keyboardType: const TextInputType.numberWithOptions(decimal: true),
      decoration: InputDecoration(labelText: label, helperText: helper),
    ),
  );

  Widget _moveBanner(BuildContext context) {
    final m = _move!;
    final scheme = Theme.of(context).colorScheme;
    final (icon, bg, fg) = switch (m.state) {
      'waiting' => (
        Icons.hourglass_top,
        scheme.secondaryContainer,
        scheme.onSecondaryContainer,
      ),
      'done' => (
        Icons.check_circle_outline,
        scheme.primaryContainer,
        scheme.onPrimaryContainer,
      ),
      _ => (
        Icons.error_outline,
        scheme.errorContainer,
        scheme.onErrorContainer,
      ),
    };
    return Card(
      key: const ValueKey('network-move'),
      color: bg,
      margin: const EdgeInsets.only(bottom: 16),
      child: ListTile(
        leading: m.state == 'waiting'
            ? const SizedBox.square(
                dimension: 20,
                child: CircularProgressIndicator(strokeWidth: 2),
              )
            : Icon(icon, color: fg),
        title: Text(m.message, style: TextStyle(color: fg)),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    if (_loadError != null) {
      return CameraMessage(
        text: 'Could not read the network settings: $_loadError',
        onRetry: _load,
      );
    }
    final was = _was;
    if (was == null) {
      return const Center(child: CircularProgressIndicator());
    }
    final waiting = _move?.state == 'waiting';
    return ListView(
      padding: const EdgeInsets.fromLTRB(24, 16, 24, 24),
      children: [
        Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 640),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                if (_move != null) _moveBanner(context),
                _InfoRows([
                  ('Network port', was.name.isEmpty ? was.interface : was.name),
                  ('MAC address', was.mac),
                ]),
                const SizedBox(height: 8),
                SwitchListTile(
                  key: const ValueKey('network-dhcp'),
                  contentPadding: EdgeInsets.zero,
                  title: const Text('Get an address automatically (DHCP)'),
                  subtitle: Text(
                    _dhcp
                        ? 'The network gives the camera its address. A fixed '
                              'address is better for cameras: it does not '
                              'change.'
                        : 'The camera keeps the address typed below',
                  ),
                  value: _dhcp,
                  onChanged: _busy ? null : (v) => setState(() => _dhcp = v),
                ),
                const SizedBox(height: 8),
                _field(
                  _address,
                  'IP address',
                  enabled: !_dhcp,
                  key: const ValueKey('network-address'),
                ),
                _field(
                  _mask,
                  'Subnet mask',
                  helper: 'Usually 255.255.255.0',
                  enabled: !_dhcp,
                ),
                _field(_gateway, 'Default gateway', enabled: !_dhcp),
                if (_dhcp)
                  SwitchListTile(
                    contentPadding: EdgeInsets.zero,
                    title: const Text('DNS servers from DHCP'),
                    value: _dnsDhcp,
                    onChanged: _busy
                        ? null
                        : (v) => setState(() => _dnsDhcp = v),
                  ),
                Row(
                  children: [
                    Expanded(
                      child: _field(
                        _dns1,
                        'DNS server',
                        enabled: !(_dhcp && _dnsDhcp),
                      ),
                    ),
                    const SizedBox(width: 12),
                    Expanded(
                      child: _field(
                        _dns2,
                        'Second DNS server',
                        enabled: !(_dhcp && _dnsDhcp),
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 8),
                Text('Ports', style: theme.textTheme.titleSmall),
                const SizedBox(height: 8),
                Row(
                  children: [
                    Expanded(child: _field(_http, 'HTTP')),
                    const SizedBox(width: 12),
                    Expanded(child: _field(_https, 'HTTPS')),
                    const SizedBox(width: 12),
                    Expanded(
                      child: _field(
                        _rtsp,
                        'RTSP (video)',
                        key: const ValueKey('network-rtsp'),
                      ),
                    ),
                  ],
                ),
                if (_error != null)
                  Padding(
                    padding: const EdgeInsets.only(bottom: 12),
                    child: Text(
                      _error!,
                      style: TextStyle(color: theme.colorScheme.error),
                    ),
                  ),
                Row(
                  children: [
                    TextButton(
                      onPressed: _busy
                          ? null
                          : () => setState(() {
                              _error = null;
                              _fill(was);
                            }),
                      child: const Text('Undo changes'),
                    ),
                    const Spacer(),
                    FilledButton.icon(
                      key: const ValueKey('network-apply'),
                      onPressed: _busy || waiting ? null : _apply,
                      icon: const Icon(Icons.send),
                      label: const Text('Send to camera'),
                    ),
                  ],
                ),
                const SizedBox(height: 16),
                Text(
                  'The server finds the camera again after a change and '
                  'points its video and recording at the new address. If '
                  'it can\'t, use Replace camera on the General tab to type '
                  'the address.',
                  style: theme.textTheme.bodySmall,
                ),
              ],
            ),
          ),
        ),
      ],
    );
  }
}

/// The camera's picture or streams, with a still of the picture beside
/// the image settings.
class _DeviceTab extends StatefulWidget {
  const _DeviceTab({
    super.key,
    required this.source,
    required this.camera,
    required this.streams,
    this.others = const [],
    this.snapshot,
  });
  final CameraDeviceSource source;
  final Camera camera;
  final bool streams;

  /// Other cameras the recorded stream's settings can be copied to.
  final List<Camera> others;
  final Future<Uint8List> Function()? snapshot;

  @override
  State<_DeviceTab> createState() => _DeviceTabState();
}

class _DeviceTabState extends State<_DeviceTab> {
  CameraDeviceSettings? _settings;
  String? _error;
  Future<Uint8List>? _still;

  @override
  void initState() {
    super.initState();
    _load();
    _still = widget.snapshot?.call();
  }

  Future<void> _load() async {
    setState(() => _error = null);
    try {
      final s = await widget.source.cameraSettings(widget.camera.id);
      if (mounted) setState(() => _settings = s);
    } catch (e) {
      if (mounted) setState(() => _error = errorText(e));
    }
  }

  /// Gives other cameras' recorded streams this one's image rate, key
  /// frame interval, bit rate and quality, each at its own full
  /// resolution.
  Future<void> _applyToOthers(StreamSettings from) async {
    final chosen = await showDialog<Set<int>>(
      context: context,
      builder: (_) => ApplyToCamerasDialog(
        cameras: widget.others,
        title: 'Apply stream settings',
        explain:
            'Their recorded streams get ${from.frameRate} fps'
            '${from.gop > 0 ? ', a key frame every ${from.gop} frames' : ''}'
            '${from.bitrate > 0 ? ', up to ${bandwidthText(from.bitrate)}' : ''}'
            ' and their own full resolution, where the camera allows it.',
      ),
    );
    if (chosen == null || chosen.isEmpty || !mounted) return;
    final messenger = ScaffoldMessenger.of(context);
    messenger.showSnackBar(
      SnackBar(content: Text('Changing ${chosen.length} cameras…')),
    );
    final failed = <String>[];
    for (final c in widget.others.where((c) => chosen.contains(c.id))) {
      try {
        final got = await widget.source.cameraSettings(c.id);
        final token = recordedStreamToken(got.streams);
        final st = got.streams.firstWhere((x) => x.token == token);
        int fit(int v, SettingRange? r) =>
            v <= 0 || (r != null && (v < r.min || v > r.max)) ? 0 : v;
        final full = st.fullSize;
        final q = from.quality;
        await widget.source.setStream(
          c.id,
          st.token,
          width: full != (st.width, st.height) ? full.$1 : 0,
          height: full != (st.width, st.height) ? full.$2 : 0,
          frameRate: fit(from.frameRate, st.frameRates),
          gop: fit(from.gop, st.gops),
          bitrate: fit(from.bitrate, st.bitrates),
          quality:
              q != null &&
                  st.qualities != null &&
                  q >= st.qualities!.min &&
                  q <= st.qualities!.max
              ? q
              : null,
        );
      } catch (_) {
        failed.add(c.name.isEmpty ? 'Camera ${c.id}' : c.name);
      }
    }
    messenger.showSnackBar(
      SnackBar(
        content: Text(
          failed.isEmpty
              ? 'Stream settings applied to ${chosen.length} cameras.'
              : 'Not applied to ${failed.join(', ')}.',
        ),
      ),
    );
  }

  Widget _stillView() => Padding(
    padding: const EdgeInsets.fromLTRB(24, 16, 24, 0),
    child: Row(
      crossAxisAlignment: CrossAxisAlignment.end,
      children: [
        ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 360, maxHeight: 200),
          child: AspectRatio(
            aspectRatio: 16 / 9,
            child: ClipRRect(
              borderRadius: BorderRadius.circular(8),
              child: ColoredBox(
                color: Colors.black,
                child: FutureBuilder<Uint8List>(
                  future: _still,
                  builder: (context, snap) => snap.hasData
                      ? Image.memory(snap.data!, fit: BoxFit.contain)
                      : Center(
                          child: snap.hasError
                              ? const Text(
                                  'No picture',
                                  style: TextStyle(color: Colors.white70),
                                )
                              : const CircularProgressIndicator(),
                        ),
                ),
              ),
            ),
          ),
        ),
        const SizedBox(width: 12),
        TextButton.icon(
          onPressed: () => setState(() => _still = widget.snapshot!()),
          icon: const Icon(Icons.refresh),
          label: const Text('New picture'),
        ),
      ],
    ),
  );

  @override
  Widget build(BuildContext context) {
    if (_error != null) {
      return CameraMessage(
        text: 'Could not read the camera: $_error',
        onRetry: _load,
      );
    }
    final s = _settings;
    if (s == null) return const Center(child: CircularProgressIndicator());
    if (widget.streams) {
      return s.streams.isEmpty
          ? CameraMessage(
              text: s.streamsError.isEmpty
                  ? 'The camera did not list its streams.'
                  : s.streamsError,
            )
          : CameraStreamsForm(
              source: widget.source,
              cameraId: widget.camera.id,
              streams: s.streams,
              onApplyToOthers: widget.others.isEmpty ? null : _applyToOthers,
            );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (widget.snapshot != null) _stillView(),
        Expanded(
          child: s.picture == null
              ? CameraMessage(text: s.pictureError)
              : CameraPictureForm(
                  source: widget.source,
                  cameraId: widget.camera.id,
                  picture: s.picture!,
                  options: s.pictureOptions,
                ),
        ),
      ],
    );
  }
}

/// Pan, tilt, zoom and presets, for cameras that can move.
class _PtzTab extends StatefulWidget {
  const _PtzTab({required this.source, required this.cameraId});
  final PtzSource source;
  final int cameraId;

  @override
  State<_PtzTab> createState() => _PtzTabState();
}

class _PtzTabState extends State<_PtzTab> {
  bool? _supported;

  @override
  void initState() {
    super.initState();
    widget.source
        .ptzInfo(widget.cameraId)
        .then(
          (i) {
            if (mounted) setState(() => _supported = i.supported);
          },
          onError: (_) {
            if (mounted) setState(() => _supported = false);
          },
        );
  }

  @override
  Widget build(BuildContext context) => switch (_supported) {
    null => const Center(child: CircularProgressIndicator()),
    false => const Text(
      'This camera can\'t pan, tilt or zoom, or does not offer it over '
      'ONVIF.',
    ),
    true => Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const Text(
          'Move the camera and go to its presets. Presets are made in the '
          'camera\'s own web page; rules can send the camera to one on an '
          'alarm.',
        ),
        const SizedBox(height: 16),
        PtzPanel(source: widget.source, cameraId: widget.cameraId),
      ],
    ),
  };
}

/// The camera's clock: how far out it is and whether the server keeps it
/// right.
class _ClockTab extends StatefulWidget {
  const _ClockTab({required this.source, required this.cameraId});
  final ClockSource source;
  final int cameraId;

  @override
  State<_ClockTab> createState() => _ClockTabState();
}

class _ClockTabState extends State<_ClockTab> {
  CameraClock? _clock;
  String? _error;
  bool _busy = false;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    try {
      final all = await widget.source.clocks();
      if (!mounted) return;
      setState(() {
        _clock = all.cameras
            .where((c) => c.cameraId == widget.cameraId)
            .firstOrNull;
        _error = _clock == null ? 'The server has not checked it yet.' : null;
      });
    } catch (e) {
      if (mounted) setState(() => _error = errorText(e));
    }
  }

  Future<void> _run(Future<CameraClock> Function() call) async {
    setState(() => _busy = true);
    try {
      final c = await call();
      if (mounted) {
        setState(() {
          _clock = c;
          _error = null;
        });
      }
    } catch (e) {
      if (mounted) setState(() => _error = errorText(e));
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final c = _clock;
    final theme = Theme.of(context);
    String when(DateTime? t) => t == null ? 'never' : formatWhen(context, t);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (c != null) ...[
          _InfoRows([
            (
              'Camera clock',
              c.offsetMs == null ? 'Not read yet' : driftText(c.offsetMs!),
            ),
            ('Last checked', when(c.checkedAt)),
            ('Last set', when(c.setAt)),
            (
              'How it is set',
              switch (c.method) {
                'ntp' => 'The camera takes time from the server (NTP)',
                'direct' => 'The server sets it directly',
                _ => c.method,
              },
            ),
          ]),
          const SizedBox(height: 8),
          SwitchListTile(
            contentPadding: EdgeInsets.zero,
            title: const Text('Keep this camera\'s clock right'),
            subtitle: const Text(
              'Recordings, alarms and exports carry the camera\'s time, so it '
              'must match the server\'s',
            ),
            value: c.sync,
            onChanged: _busy
                ? null
                : (v) => _run(
                    () => widget.source.setCameraClockSync(widget.cameraId, v),
                  ),
          ),
          if (c.error.isNotEmpty)
            Text(c.error, style: TextStyle(color: theme.colorScheme.error)),
        ],
        if (_error != null)
          Padding(
            padding: const EdgeInsets.only(bottom: 8),
            child: Text(_error!),
          ),
        Align(
          alignment: Alignment.centerLeft,
          child: OutlinedButton.icon(
            onPressed: _busy
                ? null
                : () => _run(
                    () => widget.source.syncCameraClock(widget.cameraId),
                  ),
            icon: const Icon(Icons.sync),
            label: const Text('Check and set it now'),
          ),
        ),
        const SizedBox(height: 16),
        Text(
          'How often clocks are checked, and the time zone, are in Server '
          'settings, Camera clocks.',
          style: theme.textTheme.bodySmall,
        ),
      ],
    );
  }
}
