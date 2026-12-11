import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../state/saved.dart';
import '../ui/brand.dart';
import '../ui/theme.dart';

/// Opens a client for a server; replaced in tests.
typedef ClientFactory = ApiClient Function(Uri base, String? fingerprint);

ApiClient defaultClientFactory(Uri base, String? fingerprint) =>
    ApiClient(base, pinnedFingerprint: fingerprint);

/// Opens a client for a server behind a relay; replaced in tests.
typedef RelayClientFactory = Future<ApiClient> Function(RelayAddress address);

Future<ApiClient> defaultRelayClientFactory(RelayAddress address) async {
  final tunnel = await RelayTunnel.open(address);
  return ApiClient(tunnel.base, tunnel: tunnel);
}

/// Server address and login.
class ConnectScreen extends StatefulWidget {
  const ConnectScreen({
    super.key,
    required this.saved,
    required this.onConnected,
    this.clientFactory = defaultClientFactory,
    this.relayClientFactory = defaultRelayClientFactory,
    this.onSave,
  });

  final SavedServer saved;
  final void Function(ApiClient client, User user) onConnected;
  final ClientFactory clientFactory;
  final RelayClientFactory relayClientFactory;

  /// Remembers the server; [SavedServer.save] in the app.
  final Future<void> Function(SavedServer)? onSave;

  @override
  State<ConnectScreen> createState() => _ConnectScreenState();
}

class _ConnectScreenState extends State<ConnectScreen> {
  late final _address = TextEditingController(text: widget.saved.address);
  late final _username = TextEditingController(text: widget.saved.username);
  final _password = TextEditingController();
  final _code = TextEditingController();

  /// The account signs in with an authenticator code too.
  bool _needCode = false;
  late String? _fingerprint = widget.saved.fingerprint;
  late String _pinnedFor = widget.saved.address;
  bool _busy = false;
  String? _error;

  @override
  void dispose() {
    _address.dispose();
    _username.dispose();
    _password.dispose();
    _code.dispose();
    super.dispose();
  }

  Future<void> _connect() async {
    setState(() {
      _busy = true;
      _error = null;
    });
    ApiClient? client;
    try {
      // A fingerprint belongs to one server address.
      if (_address.text.trim() != _pinnedFor) _fingerprint = null;
      final relay = RelayAddress.parse(_address.text);
      if (relay != null) {
        // The relay address names the server's certificate itself.
        _fingerprint = null;
        client = await widget.relayClientFactory(relay);
      } else {
        client = widget.clientFactory(serverUri(_address.text), _fingerprint);
      }
      final code = _code.text.replaceAll(' ', '');
      final user = await client.login(
        _username.text.trim(),
        _password.text,
        code: _needCode && code.isNotEmpty ? code : null,
      );
      _password.clear();
      _code.clear();
      await widget.onSave?.call(
        SavedServer(
          address: _address.text.trim(),
          fingerprint: _fingerprint,
          username: _username.text.trim(),
        ),
      );
      widget.onConnected(client, user);
      return;
    } on UntrustedCertificate catch (e) {
      client?.close();
      if (!mounted) return;
      if (await _askTrust(e)) {
        _fingerprint = e.fingerprint;
        _pinnedFor = _address.text.trim();
        setState(() => _busy = false);
        return _connect();
      }
      _error = 'Not connected: the certificate was not trusted.';
    } on FormatException catch (e) {
      _error = e.message;
    } on TwoFactorRequired catch (e) {
      client?.close();
      // The first time it only asks; after a code it says what was wrong.
      _error = _needCode && _code.text.isNotEmpty ? e.message : null;
      _needCode = true;
      _code.clear();
    } on ApiException catch (e) {
      client?.close();
      _error = e.message;
    } catch (e) {
      client?.close();
      _error = 'Cannot reach the server: ${errorText(e)}';
    }
    if (mounted) setState(() => _busy = false);
  }

  Future<bool> _askTrust(UntrustedCertificate e) async {
    final groups = [
      for (var i = 0; i < e.fingerprint.length; i += 4)
        e.fingerprint.substring(
          i,
          i + 4 > e.fingerprint.length ? e.fingerprint.length : i + 4,
        ),
    ].join(' ');
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text(e.changed ? 'Certificate changed' : 'Trust this server?'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            if (e.changed)
              Text(
                'This server now shows a different certificate. If nobody '
                'reinstalled the server, someone may be intercepting the connection.',
                style: TextStyle(color: Theme.of(context).colorScheme.error),
              ),
            const SizedBox(height: 8),
            const Text(
              'Check that this fingerprint matches the "TLS certificate" '
              'line the server printed when it started:',
            ),
            const SizedBox(height: 12),
            SelectableText(
              groups,
              style: const TextStyle(fontFamily: 'monospace', fontSize: 13),
            ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('They match, trust it'),
          ),
        ],
      ),
    );
    return ok ?? false;
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    Widget form(BoxConstraints box) => Center(
      child: SingleChildScrollView(
        padding: const EdgeInsets.all(24),
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 380),
          child: Card(
            child: Padding(
              padding: const EdgeInsets.fromLTRB(28, 28, 28, 24),
              child: _form(context, logo: box.maxWidth < 820),
            ),
          ),
        ),
      ),
    );
    return Scaffold(
      body: LayoutBuilder(
        builder: (context, box) {
          if (box.maxWidth < 820) return form(box);
          return Row(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Expanded(
                flex: 5,
                child: ColoredBox(
                  color: AmaxBrand.rail,
                  child: Center(
                    child: Column(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        const AmaxLogo(width: 300),
                        const SizedBox(height: 32),
                        Text(
                          'Video management for the sites we protect',
                          style: theme.textTheme.titleMedium?.copyWith(
                            color: AmaxBrand.railText,
                          ),
                        ),
                      ],
                    ),
                  ),
                ),
              ),
              Expanded(flex: 4, child: form(box)),
            ],
          );
        },
      ),
    );
  }

  Widget _form(BuildContext context, {required bool logo}) => AutofillGroup(
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        if (logo) ...[
          const Center(child: AmaxLogo(width: 150)),
          const SizedBox(height: 16),
        ],
        const Center(child: AmaxProductName()),
        const SizedBox(height: 8),
        const SizedBox(height: 16),
        Text(
          'Sign in',
          style: Theme.of(context).textTheme.headlineSmall
              ?.copyWith(fontWeight: FontWeight.w700),
          textAlign: TextAlign.center,
        ),
        const SizedBox(height: 24),
        TextField(
          key: const Key('address'),
          controller: _address,
          decoration: const InputDecoration(
            labelText: 'Server',
            hintText: '192.168.1.10 or vms.local',
            helperText:
                'Away from the site: the remote address from '
                'Server settings, such as relay.example.com/3f0a…',
            helperMaxLines: 2,
          ),
          keyboardType: TextInputType.url,
          autocorrect: false,
        ),
        const SizedBox(height: 12),
        TextField(
          key: const Key('username'),
          controller: _username,
          decoration: const InputDecoration(labelText: 'Username'),
          autofillHints: const [AutofillHints.username],
          autocorrect: false,
        ),
        const SizedBox(height: 12),
        TextField(
          key: const Key('password'),
          controller: _password,
          decoration: const InputDecoration(labelText: 'Password'),
          obscureText: true,
          autofillHints: const [AutofillHints.password],
          onSubmitted: (_) => _busy ? null : _connect(),
        ),
        if (_needCode) ...[
          const SizedBox(height: 12),
          TextField(
            key: const Key('code'),
            controller: _code,
            autofocus: true,
            decoration: const InputDecoration(
              labelText: 'Code from your authenticator app',
              helperText: 'The 6-digit code shown for Amax VMS',
            ),
            keyboardType: TextInputType.number,
            autofillHints: const [AutofillHints.oneTimeCode],
            autocorrect: false,
            maxLength: 7,
            buildCounter: (
              _, {
              required currentLength,
              required isFocused,
              maxLength,
            }) => null,
            onSubmitted: (_) => _busy ? null : _connect(),
          ),
        ],
        const SizedBox(height: 20),
        FilledButton(
          onPressed: _busy ? null : _connect,
          child: _busy
              ? const SizedBox.square(
                  dimension: 18,
                  child: CircularProgressIndicator(strokeWidth: 2),
                )
              : const Text('Log in'),
        ),
        if (_error != null) ...[
          const SizedBox(height: 16),
          Text(
            _error!,
            key: const Key('error'),
            style: TextStyle(color: Theme.of(context).colorScheme.error),
          ),
        ],
      ],
    ),
  );
}
