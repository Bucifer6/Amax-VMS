import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/finder.dart';
import '../api/models.dart';
import '../state/saved.dart';
import '../state/sessions.dart';

export '../state/sessions.dart'
    show
        ClientFactory,
        RelayClientFactory,
        defaultClientFactory,
        defaultRelayClientFactory;
import '../ui/brand.dart';
import '../ui/theme.dart';
import 'first_run.dart';
import 'scan_qr.dart';

/// Server address and login.
class ConnectScreen extends StatefulWidget {
  const ConnectScreen({
    super.key,
    required this.saved,
    required this.onConnected,
    this.clientFactory = defaultClientFactory,
    this.relayClientFactory = defaultRelayClientFactory,
    this.onSave,
    this.finder,
    this.title = 'Sign in',
    this.footer,
    this.scanQr = scanServerQr,
  });

  /// Scans a server's QR code; null for none. The camera scanner shows
  /// only on phones.
  final QrScanner? scanQr;

  /// The form's heading, such as "Add a server".
  final String title;

  /// Shown under the form, such as a link to the server list.
  final Widget? footer;

  final SavedServer saved;
  final void Function(ApiClient client, User user) onConnected;
  final ClientFactory clientFactory;
  final RelayClientFactory relayClientFactory;

  /// Remembers the server; [SavedServer.save] in the app.
  final Future<void> Function(SavedServer)? onSave;

  /// Finds servers on this computer and the network; [findServers] in the
  /// app, null for none.
  final ServerFinder? finder;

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

  /// Servers that answered on this computer or the network; null while
  /// looking.
  List<FoundServer>? _found;

  /// The server a QR code or pasted link named, while it is being added.
  String? _adding;

  @override
  void initState() {
    super.initState();
    if (widget.finder != null) _find();
  }

  Future<void> _find() async {
    setState(() => _found = null);
    var found = await widget.finder!();
    // Just installed, the server may still be starting: on a first run,
    // look a few more times before saying none answered.
    for (
      var i = 0;
      i < 4 && found.isEmpty && widget.saved.address.isEmpty;
      i++
    ) {
      await Future<void>.delayed(const Duration(seconds: 3));
      if (!mounted) return;
      found = await widget.finder!();
    }
    if (!mounted) return;
    setState(() => _found = found);
    // A fresh install: fill in the server found, and set it up if it is new.
    if (widget.saved.address.isEmpty &&
        _address.text.trim().isEmpty &&
        found.isNotEmpty) {
      _pick(found.first);
    }
  }

  /// Puts a found server in the Server box. One on this computer is
  /// trusted as it says; it starts setup when the server is new.
  void _pick(FoundServer s) {
    setState(() {
      _address.text = s.address;
      _error = null;
      if (s.thisComputer && s.fingerprint.isNotEmpty) {
        _fingerprint = s.fingerprint;
        _pinnedFor = s.address;
      }
    });
    if (s.setupNeeded && !_busy) _connect(setupOnly: true);
  }

  QrScanner? get _scanner =>
      identical(widget.scanQr, scanServerQr) && !canScanQr
      ? null
      : widget.scanQr;

  /// Scans a server's QR code and fills in its remote address.
  Future<void> _scan() async {
    final text = await _scanner!(context);
    if (text == null || !mounted) return;
    if (!_usePairLink(text)) {
      setState(() => _error = 'That QR code is not a server\'s code.');
    }
  }

  /// Puts a server's QR code link, scanned or pasted, in the Server box as
  /// its remote address; false if the text is not one.
  bool _usePairLink(String text) {
    final link = PairLink.parse(text);
    if (link == null) return false;
    setState(() {
      _address.text = link.address;
      _address.selection = TextSelection.collapsed(offset: link.address.length);
      _adding = link.name.isEmpty ? 'the server' : link.name;
      _error = null;
    });
    return true;
  }

  @override
  void dispose() {
    _address.dispose();
    _username.dispose();
    _password.dispose();
    _code.dispose();
    super.dispose();
  }

  /// Connects to the server: runs its first-run setup when it is new,
  /// else signs in. With [setupOnly], a server already set up just waits
  /// for the user to sign in.
  Future<void> _connect({bool setupOnly = false}) async {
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
      final info = await client.setupInfo();
      if (info.needed) {
        if (await _firstRun(client, info)) return;
        client.close();
        if (mounted) setState(() => _busy = false);
        return;
      }
      if (setupOnly) {
        client.close();
        if (mounted) setState(() => _busy = false);
        return;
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
        return _connect(setupOnly: setupOnly);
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

  /// Runs the first-run setup; true once the new admin is signed in.
  Future<bool> _firstRun(ApiClient client, SetupInfo info) async {
    if (!mounted) return false;
    final user = await Navigator.of(context).push(
      MaterialPageRoute<User>(
        builder: (_) => FirstRunPage(
          source: firstRunSource(client),
          info: info,
          address: _address.text.trim(),
        ),
      ),
    );
    if (user == null) return false;
    await widget.onSave?.call(
      SavedServer(
        address: _address.text.trim(),
        fingerprint: _fingerprint,
        username: user.username,
      ),
    );
    widget.onConnected(client, user);
    return true;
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
            SelectableText(groups, style: AmaxType.code),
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
    final canPop = ModalRoute.of(context)?.canPop ?? false;
    return Scaffold(
      appBar: canPop
          ? AppBar(
              backgroundColor: Colors.transparent,
              elevation: 0,
              scrolledUnderElevation: 0,
            )
          : null,
      extendBodyBehindAppBar: true,
      body: LayoutBuilder(
        builder: (context, box) {
          if (box.maxWidth < 820) return form(box);
          return Row(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Expanded(
                flex: 5,
                child: DecoratedBox(
                  // Deep blue glass with soft glows, as on the app icon.
                  decoration: const BoxDecoration(
                    gradient: LinearGradient(
                      begin: Alignment.topLeft,
                      end: Alignment.bottomRight,
                      colors: [
                        Color(0xFF1B3A82),
                        Color(0xFF0F1F4D),
                        Color(0xFF0A1230),
                      ],
                    ),
                  ),
                  child: DecoratedBox(
                    decoration: const BoxDecoration(
                      gradient: RadialGradient(
                        center: Alignment(0.9, 1),
                        radius: 1,
                        colors: [Color(0x598B5CFF), Color(0x008B5CFF)],
                      ),
                    ),
                    child: Center(
                      child: Column(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          const Padding(
                            padding: EdgeInsets.symmetric(horizontal: 24),
                            child: AppLogo(height: 88, color: Colors.white),
                          ),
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
          const Center(child: AppLogo(height: 56)),
          const SizedBox(height: 16),
        ],
        const Center(child: AppTagline()),
        const SizedBox(height: 8),
        const SizedBox(height: 16),
        Text(
          widget.title,
          style: Theme.of(context).textTheme.headlineSmall
              ?.copyWith(fontWeight: FontWeight.w700),
          textAlign: TextAlign.center,
        ),
        const SizedBox(height: 24),
        if (_scanner != null) ...[
          OutlinedButton.icon(
            key: const Key('scan-qr'),
            onPressed: _busy ? null : _scan,
            icon: const Icon(Icons.qr_code_scanner),
            label: const Text('Scan the server\'s QR code'),
          ),
          const SizedBox(height: 16),
        ],
        TextField(
          key: const Key('address'),
          controller: _address,
          // A pasted QR code link becomes the remote address.
          onChanged: (text) {
            if (!_usePairLink(text) && _adding != null) {
              setState(() => _adding = null);
            }
          },
          decoration: InputDecoration(
            labelText: 'Server',
            hintText: '192.168.1.10 or vms.local',
            helperText: _adding != null
                ? 'Adding $_adding through its relay. Sign in with your '
                      'own account.'
                : 'Away from the site: scan or paste the link from the '
                      'server\'s Remote access page, or type its remote '
                      'address, such as relay.example.com/3f0a…',
            helperMaxLines: 3,
          ),
          keyboardType: TextInputType.url,
          autocorrect: false,
        ),
        if (widget.finder != null) _foundList(context),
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
              // Authenticator apps list the server as "Amax VMS": that is the
              // issuer the server gives them (totp.URI in auth.go).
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
        if (widget.footer case final f?) ...[const SizedBox(height: 12), f],
      ],
    ),
  );

  Widget _foundList(BuildContext context) {
    final theme = Theme.of(context);
    final found = _found;
    return Padding(
      padding: const EdgeInsets.only(top: 8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  found == null
                      ? 'Looking for servers…'
                      : found.isEmpty
                      ? 'No server answered on this network.'
                      : 'Found:',
                  style: theme.textTheme.labelMedium,
                ),
              ),
              if (found != null)
                TextButton(
                  key: const Key('find-again'),
                  onPressed: _find,
                  child: const Text('Look again'),
                ),
            ],
          ),
          for (final s in found ?? const <FoundServer>[])
            ListTile(
              key: ValueKey('found-${s.address}'),
              dense: true,
              contentPadding: EdgeInsets.zero,
              leading: Icon(
                s.thisComputer ? Icons.computer : Icons.dns_outlined,
              ),
              title: Text(s.title),
              subtitle: Text(
                s.setupNeeded
                    ? '${s.address} · new, not set up yet'
                    : s.address,
              ),
              trailing: s.setupNeeded ? const Icon(Icons.arrow_forward) : null,
              selected: _address.text.trim() == s.address,
              onTap: _busy ? null : () => _pick(s),
            ),
        ],
      ),
    );
  }
}
