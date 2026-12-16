import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/devices.dart';
import '../api/models.dart';

/// What adding a camera needs from the server; [ApiClient] in the app.
abstract interface class CameraAdmin {
  Future<List<DiscoveredDevice>> discover();
  Future<Camera> addCamera({
    required String address,
    required String username,
    required String password,
    String name,
  });
}

class _ClientAdmin implements CameraAdmin {
  _ClientAdmin(this.c);
  final ApiClient c;

  @override
  Future<List<DiscoveredDevice>> discover() => c.discover();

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

/// A [CameraAdmin] that can also give a factory-new camera its first
/// user, then add it.
abstract interface class CameraInitialiser {
  Future<Camera> initialiseCamera({
    required String address,
    required String username,
    required String password,
    String name,
  });
}

class _ClientInitialiser extends _ClientAdmin implements CameraInitialiser {
  _ClientInitialiser(super.c);

  @override
  Future<Camera> initialiseCamera({
    required String address,
    required String username,
    required String password,
    String name = '',
  }) => (c as DeviceListSource).initialiseCamera(
    address: address,
    username: username,
    password: password,
    name: name,
  );
}

CameraAdmin cameraAdmin(ApiClient c) => _ClientInitialiser(c);

/// The shortest password the app gives a new camera, as the server.
const minNewCameraPassword = 8;

/// Find cameras on the server's network and add one with its ONVIF login.
/// Cameras the server says are added already are left out of the list.
/// With a [CameraInitialiser], a factory-new camera can be given its
/// first user here, then added. Pops with the added camera.
class AddCameraPage extends StatefulWidget {
  const AddCameraPage({super.key, required this.admin, this.initial});

  final CameraAdmin admin;

  /// A found camera to fill the form with, as from Setup > Devices.
  final DiscoveredDevice? initial;

  @override
  State<AddCameraPage> createState() => _AddCameraPageState();
}

class _AddCameraPageState extends State<AddCameraPage> {
  final _address = TextEditingController();
  final _username = TextEditingController();
  final _password = TextEditingController();
  final _name = TextEditingController();

  final _again = TextEditingController();

  List<DiscoveredDevice>? _found;
  bool _scanning = false;
  bool _adding = false;
  String? _error;

  /// Whether the camera is factory-new: the user and password typed
  /// become its first user.
  bool _firstUser = false;

  @override
  void initState() {
    super.initState();
    final d = widget.initial;
    if (d != null) {
      _address.text = d.address;
      _name.text = d.name;
    }
    _scan();
  }

  @override
  void dispose() {
    _address.dispose();
    _username.dispose();
    _password.dispose();
    _name.dispose();
    _again.dispose();
    super.dispose();
  }

  Future<void> _scan() async {
    setState(() => _scanning = true);
    try {
      final found = await widget.admin.discover();
      if (mounted) setState(() => _found = found);
    } catch (e) {
      if (mounted) setState(() => _found = const []);
      _snack('Scan failed: ${errorText(e)}');
    }
    if (mounted) setState(() => _scanning = false);
  }

  void _pick(DiscoveredDevice d) {
    setState(() {
      _address.text = d.address;
      if (_name.text.isEmpty && d.name.isNotEmpty) _name.text = d.name;
      _error = null;
    });
  }

  Future<void> _add() async {
    if (_address.text.trim().isEmpty) {
      setState(
        () => _error = 'Pick a camera from the list or type its address.',
      );
      return;
    }
    final init = widget.admin;
    if (_firstUser && init is CameraInitialiser) {
      final problem = _newLoginProblem();
      if (problem != null) {
        setState(() => _error = problem);
        return;
      }
    }
    setState(() {
      _adding = true;
      _error = null;
    });
    try {
      final cam = _firstUser && init is CameraInitialiser
          ? await (init as CameraInitialiser).initialiseCamera(
              address: _address.text.trim(),
              username: _username.text.trim(),
              password: _password.text,
              name: _name.text.trim(),
            )
          : await widget.admin.addCamera(
              address: _address.text.trim(),
              username: _username.text.trim(),
              password: _password.text,
              name: _name.text.trim(),
            );
      if (mounted) Navigator.of(context).pop(cam);
      return;
    } on ApiException catch (e) {
      _error = _firstUser && olderServer(e)
          ? 'This server can’t set up new cameras. Update it to 0.22 or '
                'later, or give the camera its first user in its own web '
                'page.'
          : e.message;
    } catch (e) {
      _error = 'Could not add the camera: ${errorText(e)}';
    }
    if (mounted) setState(() => _adding = false);
  }

  /// What is wrong with the new camera user typed, or null.
  String? _newLoginProblem() {
    final user = _username.text.trim();
    if (!RegExp(r'^[A-Za-z0-9._-]{1,32}$').hasMatch(user)) {
      return 'Give the new user a name of up to 32 letters, digits, dots, '
          'dashes or underscores.';
    }
    if (_password.text.length < minNewCameraPassword ||
        _password.text.length > 64) {
      return 'The new password must be $minNewCameraPassword to 64 '
          'characters.';
    }
    if (_password.text != _again.text) {
      return 'The two passwords are not the same.';
    }
    return null;
  }

  void _snack(String text) {
    if (!mounted) return;
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    // Cameras the server has already are not offered again.
    final all = _found;
    final found = all?.where((d) => d.added != true).toList();
    final hidden = (all?.length ?? 0) - (found?.length ?? 0);
    final canInit = widget.admin is CameraInitialiser;
    final first = _firstUser && canInit;
    return Scaffold(
      appBar: AppBar(title: const Text('Add a camera')),
      body: ListView(
        padding: const EdgeInsets.all(16),
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  'Cameras found on the network',
                  style: theme.textTheme.titleSmall,
                ),
              ),
              TextButton.icon(
                onPressed: _scanning ? null : _scan,
                icon: _scanning
                    ? const SizedBox.square(
                        dimension: 16,
                        child: CircularProgressIndicator(strokeWidth: 2),
                      )
                    : const Icon(Icons.radar),
                label: Text(_scanning ? 'Scanning' : 'Scan again'),
              ),
            ],
          ),
          if (found != null && found.isEmpty && !_scanning)
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 8),
              child: Text(
                hidden > 0
                    ? 'Every camera that answered is added already. Cameras '
                          'on another network don\'t answer: type the address '
                          'below instead.'
                    : 'None answered. ONVIF discovery may be off on the '
                          'camera, or it is on another network: type its '
                          'address below instead.',
              ),
            ),
          for (final d in found ?? const <DiscoveredDevice>[])
            ListTile(
              key: ValueKey(d.address),
              contentPadding: EdgeInsets.zero,
              leading: const Icon(Icons.videocam_outlined),
              title: Text(d.label),
              subtitle: Text(d.host),
              selected: _address.text == d.address,
              onTap: () => _pick(d),
            ),
          if (hidden > 0 && found!.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(top: 4),
              child: Text(
                hidden == 1
                    ? '1 camera that answered is added already, so it is not '
                          'listed.'
                    : '$hidden cameras that answered are added already, so '
                          'they are not listed.',
                style: theme.textTheme.bodySmall,
              ),
            ),
          const Divider(height: 32),
          TextField(
            key: const Key('cam-address'),
            controller: _address,
            decoration: const InputDecoration(
              labelText: 'Address',
              hintText: '192.168.1.20, or its ONVIF URL',
            ),
            keyboardType: TextInputType.url,
            autocorrect: false,
          ),
          const SizedBox(height: 12),
          if (canInit) ...[
            const SizedBox(height: 4),
            SwitchListTile(
              key: const Key('cam-first-user'),
              contentPadding: EdgeInsets.zero,
              value: _firstUser,
              onChanged: _adding
                  ? null
                  : (v) => setState(() {
                      _firstUser = v;
                      _error = null;
                    }),
              title: const Text('New camera with no user yet'),
              subtitle: const Text(
                'For a camera fresh from the box or reset. The server gives '
                'it the user below as its first, an administrator, then '
                'adds it.',
              ),
            ),
          ],
          const SizedBox(height: 12),
          TextField(
            key: const Key('cam-username'),
            controller: _username,
            decoration: InputDecoration(
              labelText: first ? 'New user name' : 'ONVIF username',
            ),
            autocorrect: false,
          ),
          const SizedBox(height: 12),
          TextField(
            key: const Key('cam-password'),
            controller: _password,
            decoration: InputDecoration(
              labelText: first ? 'New password' : 'ONVIF password',
            ),
            obscureText: true,
          ),
          if (first) ...[
            const SizedBox(height: 12),
            TextField(
              key: const Key('cam-password-again'),
              controller: _again,
              decoration: const InputDecoration(labelText: 'Password again'),
              obscureText: true,
            ),
          ],
          const SizedBox(height: 12),
          TextField(
            key: const Key('cam-name'),
            controller: _name,
            decoration: const InputDecoration(
              labelText: 'Name (optional)',
              hintText: 'Front door',
            ),
          ),
          const SizedBox(height: 20),
          FilledButton(
            onPressed: _adding ? null : _add,
            child: _adding
                ? const Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      SizedBox.square(
                        dimension: 16,
                        child: CircularProgressIndicator(strokeWidth: 2),
                      ),
                      SizedBox(width: 12),
                      Text('Connecting to the camera'),
                    ],
                  )
                : Text(first ? 'Set up and add camera' : 'Add camera'),
          ),
          if (_error != null) ...[
            const SizedBox(height: 12),
            Text(
              _error!,
              key: const Key('cam-error'),
              style: TextStyle(color: theme.colorScheme.error),
            ),
          ],
          const SizedBox(height: 16),
          Text(
            'The server logs in to the camera, reads its model and streams, '
            'and starts recording. The camera needs an ONVIF user: on Avigilon '
            'cameras enable ONVIF in the web page; on Axis add one under '
            'System > Accounts > ONVIF accounts.',
            style: theme.textTheme.bodySmall,
          ),
        ],
      ),
    );
  }
}
