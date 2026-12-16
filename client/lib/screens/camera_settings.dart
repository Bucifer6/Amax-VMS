import 'dart:async';
import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/clocks.dart';
import '../api/models.dart';
import '../state/board.dart';
import '../state/groups.dart';
import '../ui/confirm_identity.dart';
import '../ui/theme.dart';
import '../ui/ptz.dart';
import '../ui/turned_picture.dart';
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
  image('Image and rotation', Icons.tune),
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

  /// The tab last shown, to see when the Motion and AI tab is shown again.
  CameraSettingsTab? _shownTab;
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
    board.addListener(_followTurn);
  }

  /// Keeps the draft's turn as the camera's, once Turn in the app changes
  /// it on the Image and rotation tab: the zone, line and privacy editors
  /// then say the picture they show is not turned.
  void _followTurn() {
    final c = _camera, d = _draft;
    if (c != null && d != null) d.turn = c.turn;
  }

  @override
  void didUpdateWidget(CameraSettingsPage old) {
    super.didUpdateWidget(old);
    if (old.board != widget.board) {
      old.board.removeListener(_followTurn);
      widget.board.addListener(_followTurn);
    }
  }

  CameraDraft _makeDraft(Camera c) => CameraDraft.of(
    c,
    groups: groupPaths(board.tiles),
    picture: widget.actions.snapshot == null
        ? null
        : () => widget.actions.snapshot!(c),
    objectDetection: board.media.objectDetection,
    analyticsTuning: board.media.analyticsIntervalMs > 0,
    analyticsIntervalMs: board.media.analyticsIntervalMs,
    defaultRetentionDays: board.media.retentionDays,
    others: [
      for (final o in board.cameras)
        if (o.id != c.id) o,
    ],
    templates: widget.templates,
    ownEvents: switch (board.source) {
      final AlarmNameSource names => () => names.alarmNames(cameraId: c.id),
      _ => null,
    },
    motionPreview: switch (board.source) {
      final MotionPreviewSource m => (
        start: (a) => m.startMotionPreview(c.id, a),
        read: () => m.motionPreview(c.id),
        stop: () => m.stopMotionPreview(c.id),
      ),
      _ => null,
    },
  );

  @override
  void dispose() {
    board.removeListener(_followTurn);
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
      // Keeping less video may need the password again; cancelling it
      // saves nothing and leaves the changes to save.
      final done = await withIdentity(context, (password, code) async {
        await edit(cam, change, password: password, code: code);
        return true;
      }, action: 'Save');
      if (done == null) return;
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
    // Shown again, the Motion and AI tab's zone preview takes a new
    // picture: the camera may have turned its picture on the Image and
    // rotation tab meanwhile.
    if (_tab != _shownTab) {
      _shownTab = _tab;
      if (_tab == CameraSettingsTab.analytics) draft.forgetPicture();
    }
    return switch (_tab) {
      CameraSettingsTab.general => form([
        _DeviceSummary(
          camera: cam,
          setup: src is SetupSource ? src as SetupSource : null,
        ),
        // Rotation lives with the picture; this says where.
        if (_tabs.contains(CameraSettingsTab.image)) ...[
          const SizedBox(height: 8),
          _RotationLink(
            camera: cam,
            onOpen: () => setState(() => _tab = CameraSettingsTab.image),
          ),
        ],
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
        live: board.media.fullStream(cam.id),
        video: widget.actions.video,
        ptz: widget.actions.ptz,
        refresh: board.refresh,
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
        CameraAnalyticsFields(
          draft: draft,
          onOpenRecording: _tabs.contains(CameraSettingsTab.recording)
              ? () => setState(() => _tab = CameraSettingsTab.recording)
              : null,
        ),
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
        _PtzTab(source: widget.actions.ptz!, cameraId: cam.id, turn: cam.turn),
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

/// Where to turn the picture of a camera mounted on its side or upside
/// down, and how far the app turns it now.
class _RotationLink extends StatelessWidget {
  const _RotationLink({required this.camera, required this.onOpen});
  final Camera camera;
  final VoidCallback onOpen;

  @override
  Widget build(BuildContext context) => Card(
    margin: EdgeInsets.zero,
    child: ListTile(
      key: const ValueKey('rotation-link'),
      leading: const Icon(Icons.screen_rotation_alt),
      title: const Text('Rotation'),
      subtitle: Text(
        camera.turn == 0
            ? 'Turn the picture of a camera on its side or upside down, '
                  'under Image and rotation.'
            : 'The app turns the picture ${camera.turn}°. Change it under '
                  'Image and rotation.',
      ),
      trailing: const Icon(Icons.chevron_right),
      onTap: onOpen,
    ),
  );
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
      style: AmaxType.field,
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
    this.live,
    this.video,
    this.ptz,
    this.refresh,
  });
  final CameraDeviceSource source;
  final Camera camera;
  final bool streams;

  /// Reads the cameras again, once the app turns this one's picture.
  final Future<void> Function()? refresh;

  /// Other cameras the recorded stream's settings can be copied to.
  final List<Camera> others;
  final Future<Uint8List> Function()? snapshot;

  /// The camera's main stream and the app's player, for a large live
  /// picture; without them a still picture is shown.
  final StreamPath? live;
  final VideoBuilder? video;

  /// Zooms motorised lenses (they zoom through the camera's PTZ service).
  final PtzSource? ptz;

  @override
  State<_DeviceTab> createState() => _DeviceTabState();
}

class _DeviceTabState extends State<_DeviceTab> {
  CameraDeviceSettings? _settings;
  String? _error;
  Future<Uint8List>? _still;
  bool _zoom = false;

  /// The turn just set in the app, until the camera list says so too.
  int? _turn;

  CameraLensSource? get _lens => widget.source is CameraLensSource
      ? widget.source as CameraLensSource
      : null;

  CameraTurnSource? get _turnSource => widget.source is CameraTurnSource
      ? widget.source as CameraTurnSource
      : null;

  /// How far the app turns the picture now.
  int get _appTurn => _turn ?? widget.camera.turn;

  @override
  void didUpdateWidget(_DeviceTab old) {
    super.didUpdateWidget(old);
    if (old.camera.turn != widget.camera.turn) _turn = null;
  }

  @override
  void initState() {
    super.initState();
    _load();
    if (widget.live == null || widget.video == null) {
      _still = widget.snapshot?.call();
    }
    widget.ptz?.ptzInfo(widget.camera.id).then((i) {
      if (mounted) setState(() => _zoom = i.supported);
    }, onError: (_) {});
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

  /// Runs a change to the camera, says how it went, and reads the
  /// settings again when [reload].
  Future<void> _change(
    Future<void> Function() call,
    String done, {
    bool reload = false,
    String Function(Object e) failed = errorText,
  }) async {
    final messenger = ScaffoldMessenger.of(context);
    try {
      await call();
      messenger.showSnackBar(SnackBar(content: Text(done)));
      if (reload) await _load();
    } catch (e) {
      messenger.showSnackBar(SnackBar(content: Text(failed(e))));
    }
  }

  /// The large picture: live video when the app can play it, else a still
  /// with a button for a new one; zoom and focus buttons sit on it.
  Widget _picture(CameraLens lens) {
    final live = widget.live, video = widget.video;
    // Shown as the app shows the camera: turned when an admin set that.
    final turn = _appTurn;
    final aspect = TurnedPicture.shownAspect(
      live != null && live.width > 0 && live.height > 0
          ? live.width / live.height
          : 16 / 9,
      turn,
    );
    final Widget view = live != null && video != null
        ? video(context, live, true)
        : FutureBuilder<Uint8List>(
            future: _still,
            builder: (context, snap) => snap.hasData
                ? TurnedPicture(
                    turn: turn,
                    child: Image.memory(snap.data!, fit: BoxFit.contain),
                  )
                : Center(
                    child: snap.hasError || widget.snapshot == null
                        ? const Text(
                            'No picture',
                            style: TextStyle(color: Colors.white70),
                          )
                        : const CircularProgressIndicator(),
                  ),
          );
    final lensSource = _lens;
    final focus = lensSource != null && lens.canFocus;
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 16, 8, 16),
      child: Center(
        child: AspectRatio(
          aspectRatio: aspect,
          child: ClipRRect(
            borderRadius: BorderRadius.circular(8),
            child: ColoredBox(
              color: Colors.black,
              child: Stack(
                fit: StackFit.expand,
                children: [
                  view,
                  if (_still != null && widget.snapshot != null)
                    Positioned(
                      top: 8,
                      right: 8,
                      child: _OnPicture(
                        child: IconButton(
                          tooltip: 'New picture',
                          color: Colors.white,
                          onPressed: () =>
                              setState(() => _still = widget.snapshot!()),
                          icon: const Icon(Icons.refresh),
                        ),
                      ),
                    ),
                  if (_zoom || focus)
                    Positioned(
                      left: 0,
                      right: 0,
                      bottom: 12,
                      child: Center(
                        child: _LensBar(
                          cameraId: widget.camera.id,
                          ptz: _zoom ? widget.ptz : null,
                          lens: focus ? lensSource : null,
                          info: lens,
                          onError: (e) => ScaffoldMessenger.of(
                            context,
                          ).showSnackBar(SnackBar(content: Text(errorText(e)))),
                        ),
                      ),
                    ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }

  /// The rotation choice that lets the camera turn its picture as it
  /// needs (ONVIF's AUTO).
  static const _auto = -1;

  /// Turns the picture on the camera: [v] degrees, 0 for not at all, or
  /// [_auto]. A camera that restarts to do it asks first.
  Future<void> _rotate(CameraLens lens, int v) async {
    final source = _lens;
    if (source == null) return;
    final reboot = lens.rotateReboot;
    if (reboot) {
      final go = await showDialog<bool>(
        context: context,
        builder: (context) => AlertDialog(
          title: const Text('Restart the camera?'),
          content: const Text(_rebootText),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(context, false),
              child: const Text('Cancel'),
            ),
            FilledButton(
              key: const ValueKey('rotation-restart'),
              onPressed: () => Navigator.pop(context, true),
              child: const Text('Restart and turn'),
            ),
          ],
        ),
      );
      if (go != true || !mounted) return;
    }
    final mode = switch (v) {
      _auto => 'AUTO',
      0 => 'OFF',
      _ => 'ON',
    };
    final degree = v == _auto ? 0 : v;
    final done = switch (v) {
      _auto => 'The camera now turns the picture by itself.',
      0 => 'The picture is no longer turned.',
      _ => 'The picture is turned $v°.',
    };
    await _change(
      () async {
        await source.setCameraRotation(widget.camera.id, mode, degree);
        // A restarting camera can't be read again yet: show what was set.
        final s = _settings;
        if (reboot && s != null && mounted) {
          setState(() => _settings = s.withLens(s.lens.rotated(mode, degree)));
        }
      },
      [
        done,
        if (reboot) 'The camera is restarting.',
        if (_zoned) 'Check its zones and lines.',
      ].join(' '),
      reload: !reboot,
    );
  }

  /// True when the camera has privacy zones, or motion and AI zones or
  /// rules, drawn on its picture: they don't turn when the camera turns
  /// its picture, so they need checking after.
  bool get _zoned {
    final c = widget.camera;
    final a = c.analytics;
    return (c.privacy?.zones.isNotEmpty ?? false) ||
        (a != null && (a.zones.isNotEmpty || a.rules.isNotEmpty));
  }

  static const _zonesText =
      'Zones and lines don\'t turn with the picture. After turning it, check '
      'the privacy zones and the motion and AI zones.';

  static const _olderText =
      'This server is 0.19.1 or older and can\'t turn pictures in the app.';

  /// Turns the picture in the app, for a camera that can't turn it, or
  /// not by that angle.
  Future<void> _turnInApp(int v) async {
    final source = _turnSource;
    if (source == null) return;
    await _change(
      () async {
        await source.setCameraTurn(widget.camera.id, v);
        if (mounted) setState(() => _turn = v);
        await widget.refresh?.call();
      },
      v == 0
          ? 'The app shows the picture as the camera sends it.'
          : 'The app turns the picture $v°.',
      failed: (e) => olderServer(e) ? _olderText : errorText(e),
    );
  }

  static const _rebootText =
      'The camera restarts to turn its picture. Video stops for about a '
      'minute.';

  /// A choice of angles, scrolling sideways when the words are large.
  Widget _angles({
    required Key key,
    required List<int> angles,
    required int selected,
    required ValueChanged<int> onChanged,
    bool auto = false,
  }) => SingleChildScrollView(
    scrollDirection: Axis.horizontal,
    child: SegmentedButton<int>(
      key: key,
      showSelectedIcon: false,
      style: ButtonStyle(visualDensity: compactDensity(context)),
      segments: [
        for (final d in angles)
          ButtonSegment(
            value: d,
            label: Text('$d°'),
            tooltip: d == 0 ? 'Not turned' : 'Turned $d° clockwise',
          ),
        if (auto)
          const ButtonSegment(
            value: _auto,
            label: Text('Auto'),
            tooltip: 'The camera turns the picture by itself',
          ),
      ],
      selected: {selected},
      onSelectionChanged: (v) {
        if (v.first != selected) onChanged(v.first);
      },
    ),
  );

  /// Rotation, first on the tab so it is easy to find: the camera's own
  /// when it offers it, and turning the picture in the app for a camera
  /// that can't turn it, or can't turn it on its side. [lens] is null
  /// when the camera's settings could not be read.
  List<Widget> _rotation(CameraLens? lens) {
    final theme = Theme.of(context);
    final small = theme.textTheme.bodySmall;
    final lensSource = _lens;
    final turnSource = _turnSource;
    // The camera's own rotation, when it offers it and the app can set it.
    final cam = lensSource != null && lens != null && lens.offersRotation
        ? lens
        : null;
    final turn = _appTurn;
    // Turning in the app is for the angles the camera can't give, such
    // as on its side for one that only turns upside down; offered too
    // while it is turned, so it can be put back to 0°.
    final onSide =
        cam != null &&
        cam.rotateDegrees.contains(90) &&
        cam.rotateDegrees.contains(270);
    final appTurn = turnSource != null && (!onSide || turn != 0);
    final other = cam != null && !onSide
        ? ' Use it for an angle the camera doesn\'t offer.'
        : '';
    Widget note(String text, {IconData? icon}) => Padding(
      padding: const EdgeInsets.only(top: Space.xs, bottom: Space.md),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          if (icon != null) ...[
            Icon(icon, size: 16, color: theme.colorScheme.onSurfaceVariant),
            const SizedBox(width: Space.iconGap),
          ],
          Expanded(child: Text(text, style: small)),
        ],
      ),
    );
    final String problem;
    if (lens == null) {
      problem = CameraLens.unreadable;
    } else if (lens.rotateProblem.isNotEmpty) {
      problem = lens.rotateProblem;
    } else if (lensSource == null) {
      problem = 'This server can\'t change the camera\'s own rotation.';
    } else {
      problem = 'The camera does not offer rotation over ONVIF.';
    }
    return [
      Row(
        children: [
          Icon(Icons.screen_rotation_alt, color: theme.colorScheme.primary),
          const SizedBox(width: Space.sm),
          Expanded(child: Text('Rotation', style: theme.textTheme.titleSmall)),
        ],
      ),
      const SizedBox(height: Space.sm),
      if (cam != null) ...[
        _angles(
          key: const ValueKey('rotation'),
          angles: {0, ...cam.rotateDegrees, cam.turned}.toList()..sort(),
          auto: cam.canRotateAuto,
          selected: cam.rotate == 'AUTO' ? _auto : cam.turned,
          onChanged: (v) => _rotate(cam, v),
        ),
        note(
          'The camera turns the picture, so recordings and exported clips '
          'are turned too.${cam.rotateReboot ? ' $_rebootText' : ''}',
        ),
        if (_zoned) note(_zonesText, icon: Icons.warning_amber_outlined),
      ] else
        note(problem, icon: Icons.info_outline),
      if (appTurn && !widget.camera.serverTurns)
        note(_olderText, icon: Icons.info_outline)
      else if (appTurn) ...[
        Text('Turn in the app', style: theme.textTheme.labelLarge),
        const SizedBox(height: Space.xs),
        _angles(
          key: const ValueKey('app-turn'),
          angles: const [0, 90, 180, 270],
          selected: turn,
          onChanged: _turnInApp,
        ),
        note(
          'The app turns the picture when it shows it. Recordings and '
          'exported clips stay as the camera sends them.$other',
        ),
      ],
      const Divider(height: Space.lg),
    ];
  }

  /// Image rate and IR lamp, above the picture settings, after rotation.
  List<Widget> _imageExtras(CameraDeviceSettings s) {
    final lens = s.lens;
    final lensSource = _lens;
    final theme = Theme.of(context);
    final recorded = recordedStreamToken(s.streams);
    final rec = s.streams.where((x) => x.token == recorded).firstOrNull;
    Widget row(String label, Widget child) => Padding(
      padding: const EdgeInsets.only(bottom: 8),
      child: Row(
        children: [
          SizedBox(width: 120, child: Text(label)),
          Expanded(child: child),
        ],
      ),
    );
    return [
      ..._rotation(lens),
      if (rec != null && rec.frameRates != null && rec.frameRate > 0)
        _ImageRateRow(
          key: ValueKey('image-rate-${rec.token}-${rec.frameRate}'),
          stream: rec,
          onSave: (fps) => _change(
            () => widget.source.setStream(
              widget.camera.id,
              rec.token,
              frameRate: fps,
            ),
            'Image rate set to $fps fps.',
            reload: true,
          ),
        ),
      if (lensSource != null && lens.irLamp.length > 1)
        row(
          'IR lamp',
          SegmentedButton<String>(
            key: const ValueKey('ir-lamp'),
            showSelectedIcon: false,
            emptySelectionAllowed: true,
            style: ButtonStyle(visualDensity: compactDensity(context)),
            segments: [
              for (final m in lens.irLamp)
                ButtonSegment(value: m, label: Text(m)),
            ],
            // Cameras don't say which state the lamp is in.
            selected: const {},
            onSelectionChanged: (v) {
              if (v.isEmpty) return;
              _change(
                () => lensSource.setCameraIrLamp(widget.camera.id, v.first),
                'IR lamp set to ${v.first}.',
              );
            },
          ),
        ),
      if (lensSource != null && lens.irLamp.length > 1)
        Padding(
          padding: const EdgeInsets.only(left: 120, bottom: 8),
          child: Text(
            'Auto lets the camera dim and brighten its IR to suit the scene.',
            style: theme.textTheme.bodySmall,
          ),
        ),
      if (_zoom || (lensSource != null && lens.canFocus))
        Padding(
          padding: const EdgeInsets.only(bottom: 8),
          child: Text(
            'Zoom and focus with the buttons on the picture: hold a button '
            'to keep moving.',
            style: theme.textTheme.bodySmall,
          ),
        ),
      if (s.webPage.isNotEmpty)
        Padding(
          padding: const EdgeInsets.only(bottom: 8),
          child: Text(
            'Settings the camera does not share over ONVIF are on its own '
            'web page: ${s.webPage}',
            style: theme.textTheme.bodySmall,
          ),
        ),
      const Divider(height: 16),
    ];
  }

  Widget _panel(CameraDeviceSettings s) {
    const pad = EdgeInsets.fromLTRB(8, 16, 16, 16);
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
              padding: pad,
              onApplyToOthers: widget.others.isEmpty ? null : _applyToOthers,
            );
    }
    final extras = _imageExtras(s);
    if (s.picture == null) {
      return ListView(
        padding: pad,
        children: [
          ...extras,
          CameraMessage(text: s.pictureError),
        ],
      );
    }
    return CameraPictureForm(
      key: ValueKey('picture-${widget.camera.id}'),
      source: widget.source,
      cameraId: widget.camera.id,
      picture: s.picture!,
      options: s.pictureOptions,
      padding: pad,
      leading: extras,
    );
  }

  @override
  Widget build(BuildContext context) {
    if (_error != null) {
      final message = CameraMessage(
        text: 'Could not read the camera: $_error',
        onRetry: _load,
      );
      // Turning the picture in the app doesn't need the camera.
      if (widget.streams || _turnSource == null) return message;
      return ListView(
        padding: const EdgeInsets.fromLTRB(24, 0, 24, 24),
        children: [
          message,
          Center(
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 640),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: _rotation(null),
              ),
            ),
          ),
        ],
      );
    }
    final s = _settings;
    if (s == null) return const Center(child: CircularProgressIndicator());
    return LayoutBuilder(
      builder: (context, c) {
        final picture = _picture(s.lens);
        final panel = _panel(s);
        if (c.maxWidth >= 900) {
          // Picture as large as it fits, settings in a column beside it.
          return Row(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Expanded(child: picture),
              SizedBox(width: c.maxWidth >= 1300 ? 480 : 420, child: panel),
            ],
          );
        }
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            SizedBox(height: c.maxHeight * 0.45, child: picture),
            Expanded(child: panel),
          ],
        );
      },
    );
  }
}

/// A dark backing for controls on the picture.
class _OnPicture extends StatelessWidget {
  const _OnPicture({required this.child});
  final Widget child;

  @override
  Widget build(BuildContext context) => DecoratedBox(
    decoration: BoxDecoration(
      color: Colors.black.withValues(alpha: 0.55),
      borderRadius: BorderRadius.circular(24),
    ),
    child: child,
  );
}

/// Zoom and focus buttons for a motorised lens, on the picture. Hold a
/// button to keep moving; release to stop.
class _LensBar extends StatefulWidget {
  const _LensBar({
    required this.cameraId,
    required this.info,
    required this.onError,
    this.ptz,
    this.lens,
  });

  final int cameraId;
  final CameraLens info;
  final PtzSource? ptz;
  final CameraLensSource? lens;
  final ValueChanged<Object> onError;

  @override
  State<_LensBar> createState() => _LensBarState();
}

/// How often a continuous focus move is sent again while near or far is
/// held: the server stops one 5 seconds after the last.
const focusRenewEvery = Duration(seconds: 3);

class _LensBarState extends State<_LensBar> {
  Timer? _repeat;
  String _moving = '';
  bool _focusing = false;

  @override
  void dispose() {
    _stop();
    super.dispose();
  }

  Future<void> _guard(Future<void> Function() call) async {
    try {
      await call();
    } catch (e) {
      _repeat?.cancel();
      if (mounted) {
        setState(() => _moving = '');
        widget.onError(e);
      }
    }
  }

  void _zoom(double dir) {
    final ptz = widget.ptz!;
    setState(() => _moving = dir > 0 ? 'zoom-in' : 'zoom-out');
    void send() => _guard(() => ptz.ptzMove(widget.cameraId, zoom: dir * 0.5));
    send();
    // The camera stops by itself about a second after the last move.
    _repeat = Timer.periodic(const Duration(milliseconds: 500), (_) => send());
  }

  void _focus(String action) {
    final lens = widget.lens!;
    setState(() => _moving = action);
    _guard(() => lens.cameraFocus(widget.cameraId, action));
    // Cameras that move in steps get another step while held. A
    // continuous move is stopped by the server 5 seconds after the last
    // one (in case the stop is lost), so it is sent again while held.
    final every = widget.info.focusMove == 'relative'
        ? const Duration(milliseconds: 400)
        : focusRenewEvery;
    _repeat = Timer.periodic(
      every,
      (_) => _guard(() => lens.cameraFocus(widget.cameraId, action)),
    );
  }

  void _stop() {
    _repeat?.cancel();
    _repeat = null;
    final was = _moving;
    if (was.isEmpty) return;
    if (mounted) setState(() => _moving = '');
    if (was.startsWith('zoom')) {
      _guard(() => widget.ptz!.ptzStop(widget.cameraId));
    } else if (widget.info.focusMove == 'continuous') {
      _guard(() => widget.lens!.cameraFocus(widget.cameraId, 'stop'));
    }
  }

  Future<void> _autoFocus() async {
    setState(() => _focusing = true);
    await _guard(() => widget.lens!.cameraFocus(widget.cameraId, 'auto'));
    if (mounted) setState(() => _focusing = false);
  }

  Widget _hold(String id, IconData icon, String tip, VoidCallback start) =>
      Tooltip(
        message: tip,
        child: Listener(
          onPointerDown: (_) => start(),
          onPointerUp: (_) => _stop(),
          onPointerCancel: (_) => _stop(),
          child: Padding(
            key: ValueKey('lens-$id'),
            padding: const EdgeInsets.all(10),
            child: Icon(
              icon,
              color: _moving == id ? Colors.lightBlueAccent : Colors.white,
            ),
          ),
        ),
      );

  @override
  Widget build(BuildContext context) {
    final label = Theme.of(context).textTheme.labelSmall
        ?.copyWith(color: Colors.white70);
    final lens = widget.lens;
    return _OnPicture(
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 8),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            if (widget.ptz != null) ...[
              Text('Zoom', style: label),
              _hold('zoom-out', Icons.zoom_out, 'Zoom out', () => _zoom(-1)),
              _hold('zoom-in', Icons.zoom_in, 'Zoom in', () => _zoom(1)),
            ],
            if (widget.ptz != null && lens != null)
              const SizedBox(
                height: 28,
                child: VerticalDivider(color: Colors.white38, width: 16),
              ),
            if (lens != null && widget.info.focusMove.isNotEmpty) ...[
              Text('Focus', style: label),
              _hold(
                'near',
                Icons.filter_center_focus,
                'Focus nearer',
                () => _focus('near'),
              ),
              _hold(
                'far',
                Icons.landscape_outlined,
                'Focus further',
                () => _focus('far'),
              ),
            ],
            if (lens != null && widget.info.focusAuto)
              TextButton.icon(
                key: const ValueKey('lens-auto'),
                style: TextButton.styleFrom(foregroundColor: Colors.white),
                onPressed: _focusing ? null : _autoFocus,
                icon: _focusing
                    ? const SizedBox.square(
                        dimension: 16,
                        child: CircularProgressIndicator(strokeWidth: 2),
                      )
                    : const Icon(Icons.center_focus_strong, size: 20),
                label: const Text('Auto focus'),
              ),
          ],
        ),
      ),
    );
  }
}

/// The recorded stream's image rate, on the Image tab.
class _ImageRateRow extends StatefulWidget {
  const _ImageRateRow({super.key, required this.stream, required this.onSave});
  final StreamSettings stream;
  final Future<void> Function(int fps) onSave;

  @override
  State<_ImageRateRow> createState() => _ImageRateRowState();
}

class _ImageRateRowState extends State<_ImageRateRow> {
  late double _fps = widget.stream.frameRate.toDouble();
  bool _busy = false;

  @override
  Widget build(BuildContext context) {
    final r = widget.stream.frameRates!;
    final changed = _fps.round() != widget.stream.frameRate;
    return Padding(
      padding: const EdgeInsets.only(bottom: 8),
      child: Row(
        children: [
          const SizedBox(width: 120, child: Text('Image rate')),
          Expanded(
            child: Slider(
              key: const ValueKey('image-rate'),
              value: _fps.clamp(r.min, r.max).toDouble(),
              min: r.min,
              max: r.max,
              divisions: (r.max - r.min).round().clamp(1, 120),
              label: '${_fps.round()} fps',
              onChanged: _busy
                  ? null
                  : (v) => setState(() => _fps = v.roundToDouble()),
            ),
          ),
          SizedBox(
            width: 52,
            child: Text('${_fps.round()} fps', textAlign: TextAlign.end),
          ),
          const SizedBox(width: 4),
          TextButton(
            onPressed: !changed || _busy
                ? null
                : () async {
                    setState(() => _busy = true);
                    await widget.onSave(_fps.round());
                    if (mounted) setState(() => _busy = false);
                  },
            child: const Text('Set'),
          ),
        ],
      ),
    );
  }
}

/// Pan, tilt, zoom and presets, for cameras that can move.
class _PtzTab extends StatefulWidget {
  const _PtzTab({required this.source, required this.cameraId, this.turn = 0});
  final PtzSource source;
  final int cameraId;

  /// How far the app turns the picture: the arrows move it as it shows.
  final int turn;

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
        PtzPanel(
          source: widget.source,
          cameraId: widget.cameraId,
          turn: widget.turn,
        ),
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
