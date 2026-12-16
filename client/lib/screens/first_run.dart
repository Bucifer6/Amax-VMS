import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../ui/brand.dart';
import '../ui/widgets.dart';

/// What the first-run setup needs from a new server; [ApiClient] in the app.
abstract interface class FirstRunSource {
  Future<SetupResult> runSetup({
    required String username,
    required String password,
    String code,
    String recordings,
  });
  Future<bool> waitUntilUp({Duration limit});
  Future<List<DiscoveredDevice>> discover();
  Future<List<DiscoveredDevice>> scanCameras(String range);
  Future<Camera> addCamera({
    required String address,
    required String username,
    required String password,
    String name,
  });
}

class _ClientFirstRun implements FirstRunSource {
  _ClientFirstRun(this.c);
  final ApiClient c;

  @override
  Future<SetupResult> runSetup({
    required String username,
    required String password,
    String code = '',
    String recordings = '',
  }) => c.runSetup(
    username: username,
    password: password,
    code: code,
    recordings: recordings,
  );

  @override
  Future<bool> waitUntilUp({Duration limit = const Duration(seconds: 90)}) =>
      c.waitUntilUp(limit: limit);

  @override
  Future<List<DiscoveredDevice>> discover() => c.discover();

  @override
  Future<List<DiscoveredDevice>> scanCameras(String range) =>
      c.scanCameras(range);

  @override
  Future<Camera> addCamera({
    required String address,
    required String username,
    required String password,
    String name = '',
  }) => c.addCamera(
    address: address,
    username: username,
    password: password,
    name: name,
  );
}

FirstRunSource firstRunSource(ApiClient c) => _ClientFirstRun(c);

/// Sets a new server up: the first admin account, the disk for recordings
/// and the cameras on its network. Pops with the new admin, signed in,
/// or null if the user goes back.
class FirstRunPage extends StatefulWidget {
  const FirstRunPage({
    super.key,
    required this.source,
    required this.info,
    required this.address,
  });

  final FirstRunSource source;
  final SetupInfo info;

  /// The server's address, for the heading.
  final String address;

  @override
  State<FirstRunPage> createState() => _FirstRunPageState();
}

enum _Step { account, recordings, working, cameras }

class _FirstRunPageState extends State<FirstRunPage> {
  final _username = TextEditingController(text: 'admin');
  final _password = TextEditingController();
  final _confirm = TextEditingController();
  final _code = TextEditingController();
  final _folder = TextEditingController();

  _Step _step = _Step.account;
  String? _error;
  String _working = '';
  User? _user;

  /// Goes up when the server comes back after a slow restart, so the
  /// camera step searches the network again.
  int _serverBack = 0;

  /// Keeps waiting for a server slow to start again, then clears the
  /// warning and searches for cameras.
  Future<void> _waitLonger() async {
    for (var i = 0; i < 10 && mounted; i++) {
      if (await widget.source.waitUntilUp(limit: const Duration(minutes: 1))) {
        if (mounted) {
          setState(() {
            _error = null;
            _serverBack++;
          });
        }
        return;
      }
    }
  }

  /// The volume picked for recordings; -1 is "another folder".
  late int _volume = _defaultVolume();

  int _defaultVolume() {
    final v = widget.info.volumes;
    if (v.isEmpty) return -1;
    // Recordings belong on a disk of their own when there is a big one.
    final system = v.where((x) => x.system).firstOrNull;
    for (var i = 0; i < v.length; i++) {
      if (!v[i].system && (system == null || v[i].free > system.free)) {
        return i;
      }
    }
    final s = v.indexWhere((x) => x.system);
    return s < 0 ? 0 : s;
  }

  @override
  void dispose() {
    _username.dispose();
    _password.dispose();
    _confirm.dispose();
    _code.dispose();
    _folder.dispose();
    super.dispose();
  }

  String get _recordings {
    if (widget.info.recordingsFixed) return widget.info.recordings;
    if (_volume < 0 || _volume >= widget.info.volumes.length) {
      return _folder.text.trim();
    }
    return widget.info.volumes[_volume].folder;
  }

  void _next() {
    String? error;
    if (_username.text.trim().isEmpty) {
      error = 'Choose a username for the administrator.';
    } else if (_password.text.length < 10) {
      error = 'The password needs at least 10 characters.';
    } else if (_password.text != _confirm.text) {
      error = 'The two passwords are not the same.';
    } else if (!widget.info.thisComputer && _code.text.trim().isEmpty) {
      error = 'Enter the setup code shown on the server computer.';
    }
    setState(() {
      _error = error;
      if (error == null) _step = _Step.recordings;
    });
  }

  Future<void> _setUp() async {
    if (_volume < 0 &&
        !widget.info.recordingsFixed &&
        _folder.text.trim().isEmpty) {
      setState(() => _error = 'Type the folder for recordings.');
      return;
    }
    setState(() {
      _error = null;
      _step = _Step.working;
      _working = 'Setting up the server…';
    });
    try {
      final r = await widget.source.runSetup(
        username: _username.text.trim(),
        password: _password.text,
        code: _code.text.trim(),
        recordings: _recordings,
      );
      _user = r.user;
      if (r.restarting) {
        if (mounted) {
          setState(
            () => _working =
                'Restarting the server to record onto the disk you picked…',
          );
        }
        if (!await widget.source.waitUntilUp()) {
          if (mounted) {
            setState(() {
              _step = _Step.cameras;
              _error =
                  'The server is taking longer than usual to start again. '
                  'Your account is made. This page keeps waiting and looks '
                  'for cameras as soon as it is back; if it is not back in a '
                  'few minutes, start it in the Amax Server Admin Tool.';
            });
          }
          _waitLonger();
          return;
        }
      }
      if (mounted) setState(() => _step = _Step.cameras);
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _error = e.message;
        // A wrong code or name belongs to the first step.
        _step =
            e.statusCode == 403 || e.statusCode == 409 || e.statusCode == 429
            ? _Step.account
            : _Step.recordings;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = 'Setup failed: ${errorText(e)}';
        _step = _Step.recordings;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final n = _step == _Step.account
        ? 1
        : _step == _Step.cameras
        ? 3
        : 2;
    return Scaffold(
      appBar: AppBar(
        title: const Text('Set up your server'),
        automaticallyImplyLeading: _step == _Step.account,
      ),
      body: Center(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(24),
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 560),
            child: Card(
              child: Padding(
                padding: const EdgeInsets.fromLTRB(28, 24, 28, 24),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    const Center(child: AmaxProductName()),
                    const SizedBox(height: 12),
                    Text(
                      'Step $n of 3',
                      key: const Key('first-run-step'),
                      style: theme.textTheme.labelMedium?.copyWith(
                        color: theme.colorScheme.primary,
                      ),
                    ),
                    const SizedBox(height: 4),
                    ...switch (_step) {
                      _Step.account => _account(theme),
                      _Step.recordings => _disks(theme),
                      _Step.working => _busy(theme),
                      _Step.cameras => [
                        if (_error != null) _errorText(theme),
                        CameraSetupStep(
                          key: ValueKey(_serverBack),
                          source: widget.source,
                          onDone: () => Navigator.of(context).pop(_user),
                        ),
                      ],
                    },
                  ],
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }

  Widget _errorText(ThemeData theme) => Padding(
    padding: const EdgeInsets.only(bottom: 12),
    child: Text(
      _error!,
      key: const Key('first-run-error'),
      style: TextStyle(color: theme.colorScheme.error),
    ),
  );

  List<Widget> _account(ThemeData theme) => [
    Text('Administrator account', style: theme.textTheme.headlineSmall),
    const SizedBox(height: 8),
    Text(
      '${widget.info.host.isEmpty ? widget.address : widget.info.host} is new '
      'and has no accounts yet. Choose the username and password of its first '
      'administrator. You can add other people later in Settings.',
      style: theme.textTheme.bodyMedium,
    ),
    const SizedBox(height: 20),
    AutofillGroup(
      child: Column(
        children: [
          TextField(
            key: const Key('setup-username'),
            controller: _username,
            decoration: const InputDecoration(labelText: 'Username'),
            autofillHints: const [AutofillHints.newUsername],
            autocorrect: false,
          ),
          const SizedBox(height: 12),
          TextField(
            key: const Key('setup-password'),
            controller: _password,
            decoration: const InputDecoration(
              labelText: 'Password',
              helperText: 'At least 10 characters',
            ),
            obscureText: true,
            autofillHints: const [AutofillHints.newPassword],
          ),
          const SizedBox(height: 12),
          TextField(
            key: const Key('setup-confirm'),
            controller: _confirm,
            decoration: const InputDecoration(labelText: 'Password again'),
            obscureText: true,
            onSubmitted: (_) => _next(),
          ),
        ],
      ),
    ),
    if (!widget.info.thisComputer) ...[
      const SizedBox(height: 12),
      TextField(
        key: const Key('setup-code'),
        controller: _code,
        decoration: const InputDecoration(
          labelText: 'Setup code',
          helperText:
              'Shown on the server computer: in the Amax Server Admin Tool, '
              'at the end of the install, or by "amaxvms setup-code"',
          helperMaxLines: 3,
        ),
        autocorrect: false,
        textCapitalization: TextCapitalization.characters,
      ),
    ],
    const SizedBox(height: 20),
    if (_error != null) _errorText(theme),
    FilledButton(
      key: const Key('setup-next'),
      onPressed: _next,
      child: const Text('Next'),
    ),
  ];

  List<Widget> _disks(ThemeData theme) {
    final info = widget.info;
    return [
      Text('Where to keep video', style: theme.textTheme.headlineSmall),
      const SizedBox(height: 8),
      if (info.recordingsFixed)
        Text(
          'Recordings go in ${info.recordings}, as chosen when the server was '
          'installed. The Amax Server Admin Tool on the server can change it.',
          style: theme.textTheme.bodyMedium,
        )
      else ...[
        Text(
          'Pick the disk for recordings. A disk of their own keeps the '
          'system disk from filling up. The server deletes the oldest video '
          'when the disk is nearly full.',
          style: theme.textTheme.bodyMedium,
        ),
        const SizedBox(height: 12),
        RadioGroup<int>(
          groupValue: _volume,
          onChanged: (v) => setState(() => _volume = v ?? _volume),
          child: Column(
            children: [
              for (var i = 0; i < info.volumes.length; i++)
                _volumeTile(theme, i, info.volumes[i]),
              RadioListTile<int>(
                key: const Key('volume-other'),
                value: -1,
                contentPadding: EdgeInsets.zero,
                title: const Text('Another folder'),
                subtitle: _volume == -1
                    ? Padding(
                        padding: const EdgeInsets.only(top: 8),
                        child: TextField(
                          key: const Key('setup-folder'),
                          controller: _folder,
                          decoration: const InputDecoration(
                            labelText: 'Folder on the server',
                            hintText:
                                r'D:\Amax VMS Recordings or /mnt/video/amaxvms',
                          ),
                          autocorrect: false,
                        ),
                      )
                    : const Text('A folder on the server, typed in full'),
              ),
            ],
          ),
        ),
      ],
      const SizedBox(height: 12),
      Text(
        'You can add more disks later, in Server settings › Recording disks.',
        style: theme.textTheme.bodyMedium,
      ),
      const SizedBox(height: 20),
      if (_error != null) _errorText(theme),
      Row(
        children: [
          TextButton(
            onPressed: () => setState(() {
              _error = null;
              _step = _Step.account;
            }),
            child: const Text('Back'),
          ),
          const Spacer(),
          FilledButton(
            key: const Key('setup-finish'),
            onPressed: _setUp,
            child: const Text('Set up server'),
          ),
        ],
      ),
    ];
  }

  Widget _volumeTile(ThemeData theme, int i, Volume v) {
    final name = v.label.isEmpty ? v.path : '${v.label}  ${v.path}';
    final where = v.system
        ? 'Recordings stay in the server\'s data folder'
        : 'Recordings go in ${v.folder}';
    return RadioListTile<int>(
      key: Key('volume-$i'),
      value: i,
      contentPadding: EdgeInsets.zero,
      title: Text(name),
      subtitle: Text(
        '${formatBytes(v.free)} free of ${formatBytes(v.total)}\n$where',
      ),
      isThreeLine: true,
    );
  }

  List<Widget> _busy(ThemeData theme) => [
    const SizedBox(height: 32),
    const Center(child: CircularProgressIndicator()),
    const SizedBox(height: 16),
    Text(_working, textAlign: TextAlign.center),
    const SizedBox(height: 32),
  ];
}

/// One camera in the cameras step.
class _Candidate {
  _Candidate(this.device, {this.manual = false});
  final DiscoveredDevice device;
  final bool manual;
  bool picked = true;

  /// Null until tried; then "" when added, or why it wasn't.
  String? result;
  bool get added => result == '';
}

/// Finds the cameras on the server's network, by the network-wide search,
/// an address range or an address typed in, and adds the ones picked with
/// one camera login. Used at first-run setup.
class CameraSetupStep extends StatefulWidget {
  const CameraSetupStep({
    super.key,
    required this.source,
    required this.onDone,
  });

  final FirstRunSource source;
  final VoidCallback onDone;

  @override
  State<CameraSetupStep> createState() => _CameraSetupStepState();
}

class _CameraSetupStepState extends State<CameraSetupStep> {
  final _search = TextEditingController();
  final _range = TextEditingController();
  final _manual = TextEditingController();
  final _username = TextEditingController(text: 'admin');
  final _password = TextEditingController();
  final List<_Candidate> _cams = [];

  bool _searching = false;
  bool _adding = false;
  String? _note;

  @override
  void initState() {
    super.initState();
    _discover();
  }

  @override
  void dispose() {
    _search.dispose();
    _range.dispose();
    _manual.dispose();
    _username.dispose();
    _password.dispose();
    super.dispose();
  }

  /// Adds cameras not in the list yet, by host.
  int _merge(Iterable<DiscoveredDevice> found, {bool manual = false}) {
    final have = {for (final c in _cams) c.device.host};
    var n = 0;
    for (final d in found) {
      if (d.address.isEmpty || have.contains(d.host)) continue;
      have.add(d.host);
      _cams.add(_Candidate(d, manual: manual));
      n++;
    }
    return n;
  }

  Future<void> _discover() async {
    setState(() {
      _searching = true;
      _note = null;
    });
    try {
      final found = await widget.source.discover();
      _merge(found);
      _note = found.isEmpty
          ? 'No cameras answered the network search. Scan an address range '
                'or add a camera by its address below.'
          : null;
    } catch (e) {
      _note = 'The network search failed: ${errorText(e)}';
    }
    if (mounted) setState(() => _searching = false);
  }

  Future<void> _scan() async {
    final range = _range.text.trim();
    if (range.isEmpty) {
      setState(() => _note = 'Type a range, such as 192.168.1.0/24.');
      return;
    }
    setState(() {
      _searching = true;
      _note = 'Scanning $range…';
    });
    try {
      final found = await widget.source.scanCameras(range);
      final n = _merge(found);
      _note = found.isEmpty
          ? 'No cameras found in $range.'
          : '$n new ${n == 1 ? 'camera' : 'cameras'} found in $range.';
    } on ApiException catch (e) {
      _note = e.message;
    } catch (e) {
      _note = 'The scan failed: ${errorText(e)}';
    }
    if (mounted) setState(() => _searching = false);
  }

  void _addManual() {
    final a = _manual.text.trim();
    if (a.isEmpty) return;
    setState(() {
      if (_merge([
            DiscoveredDevice(addresses: [a]),
          ], manual: true) ==
          0) {
        _note = '$a is in the list already.';
      } else {
        _note = null;
      }
      _manual.clear();
    });
  }

  Future<void> _addPicked() async {
    final todo = _cams.where((c) => c.picked && !c.added).toList();
    if (todo.isEmpty) {
      setState(() => _note = 'Tick the cameras to add.');
      return;
    }
    setState(() {
      _adding = true;
      _note = null;
    });
    for (final c in todo) {
      try {
        await widget.source.addCamera(
          address: c.device.address,
          username: _username.text.trim(),
          password: _password.text,
          name: c.device.name,
        );
        c.result = '';
        c.picked = false;
      } on ApiException catch (e) {
        c.result = e.message;
      } catch (e) {
        c.result = errorText(e);
      }
      if (mounted) setState(() {});
    }
    final failed = todo.where((c) => !c.added).length;
    if (mounted) {
      setState(() {
        _adding = false;
        _note = failed == 0
            ? null
            : '$failed not added. Check their login and try again; a camera '
                  'with its own login can be added on its own.';
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final q = _search.text.trim().toLowerCase();
    final shown = [
      for (final c in _cams)
        if (q.isEmpty ||
            '${c.device.host} ${c.device.label}'.toLowerCase().contains(q))
          c,
    ];
    final added = _cams.where((c) => c.added).length;
    final picked = _cams.where((c) => c.picked && !c.added).length;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text('Cameras', style: theme.textTheme.headlineSmall),
        const SizedBox(height: 8),
        Text(
          'These answered on the server\'s network. Tick the ones to record, '
          'give their login and add them. You can add more later.',
          style: theme.textTheme.bodyMedium,
        ),
        const SizedBox(height: 12),
        Row(
          children: [
            Expanded(
              child: TextField(
                key: const Key('camera-search'),
                controller: _search,
                decoration: const InputDecoration(
                  prefixIcon: Icon(Icons.search),
                  labelText: 'Search the list',
                  isDense: true,
                ),
                onChanged: (_) => setState(() {}),
              ),
            ),
            const SizedBox(width: 8),
            IconButton(
              tooltip: 'Search the network again',
              onPressed: _searching ? null : _discover,
              icon: const Icon(Icons.refresh),
            ),
          ],
        ),
        const SizedBox(height: 8),
        if (_searching) const LinearProgressIndicator(),
        if (_cams.isEmpty && !_searching)
          Padding(
            padding: const EdgeInsets.symmetric(vertical: 12),
            child: Text(
              'No cameras in the list yet.',
              style: theme.textTheme.bodySmall,
            ),
          ),
        for (final c in shown)
          CheckboxListTile(
            key: ValueKey('cam-${c.device.host}'),
            value: c.added || c.picked,
            onChanged: c.added || _adding
                ? null
                : (v) => setState(() => c.picked = v ?? false),
            contentPadding: EdgeInsets.zero,
            controlAffinity: ListTileControlAffinity.leading,
            title: Text(c.device.host),
            subtitle: Text(
              c.result == null
                  ? (c.manual ? 'Added by address' : c.device.label)
                  : c.added
                  ? 'Added'
                  : 'Not added: ${c.result}',
              style: c.result != null && !c.added
                  ? TextStyle(color: theme.colorScheme.error)
                  : null,
            ),
            secondary: c.added
                ? Icon(Icons.check_circle, color: theme.colorScheme.primary)
                : null,
          ),
        const SizedBox(height: 12),
        ExpansionTile(
          key: const Key('more-ways'),
          tilePadding: EdgeInsets.zero,
          title: const Text('Scan an address range, or add by address'),
          childrenPadding: const EdgeInsets.only(top: 8, bottom: 8),
          children: [
            Row(
              children: [
                Expanded(
                  child: TextField(
                    key: const Key('scan-range'),
                    controller: _range,
                    decoration: const InputDecoration(
                      labelText: 'Address range',
                      hintText: '192.168.1.0/24 or 192.168.1.10-200',
                      helperText:
                          'Also 192.168.1.10 - 192.168.1.200, 192.168.1.* '
                          'or several, separated by commas',
                      isDense: true,
                    ),
                    onSubmitted: (_) => _searching ? null : _scan(),
                  ),
                ),
                const SizedBox(width: 8),
                OutlinedButton(
                  key: const Key('scan-button'),
                  onPressed: _searching ? null : _scan,
                  child: const Text('Scan'),
                ),
              ],
            ),
            const SizedBox(height: 12),
            Row(
              children: [
                Expanded(
                  child: TextField(
                    key: const Key('manual-address'),
                    controller: _manual,
                    decoration: const InputDecoration(
                      labelText: 'Camera address',
                      hintText: '192.168.1.20 or 192.168.1.20:8080',
                      isDense: true,
                    ),
                    onSubmitted: (_) => _addManual(),
                  ),
                ),
                const SizedBox(width: 8),
                OutlinedButton(
                  key: const Key('manual-add'),
                  onPressed: _addManual,
                  child: const Text('Add to list'),
                ),
              ],
            ),
          ],
        ),
        const SizedBox(height: 8),
        Text('Camera login', style: theme.textTheme.titleSmall),
        const SizedBox(height: 4),
        Text(
          'The ONVIF username and password set on the cameras, used for every '
          'camera ticked.',
          style: theme.textTheme.bodySmall,
        ),
        const SizedBox(height: 8),
        Row(
          children: [
            Expanded(
              child: TextField(
                key: const Key('camera-username'),
                controller: _username,
                decoration: const InputDecoration(labelText: 'Username'),
                autocorrect: false,
              ),
            ),
            const SizedBox(width: 12),
            Expanded(
              child: TextField(
                key: const Key('camera-password'),
                controller: _password,
                decoration: const InputDecoration(labelText: 'Password'),
                obscureText: true,
              ),
            ),
          ],
        ),
        if (_note != null) ...[
          const SizedBox(height: 12),
          Text(_note!, key: const Key('camera-note')),
        ],
        const SizedBox(height: 20),
        Row(
          children: [
            TextButton(
              key: const Key('cameras-done'),
              onPressed: _adding ? null : widget.onDone,
              child: Text(added == 0 ? 'Skip for now' : 'Finish'),
            ),
            const Spacer(),
            FilledButton(
              key: const Key('cameras-add'),
              onPressed: _adding || picked == 0 ? null : _addPicked,
              child: _adding
                  ? const SizedBox.square(
                      dimension: 18,
                      child: CircularProgressIndicator(strokeWidth: 2),
                    )
                  : Text('Add $picked ${picked == 1 ? 'camera' : 'cameras'}'),
            ),
          ],
        ),
      ],
    );
  }
}
