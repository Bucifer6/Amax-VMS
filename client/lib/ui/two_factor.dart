import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';
import 'package:qr_flutter/qr_flutter.dart';

import '../api/client.dart';

/// Turns the signed-in user's two-factor sign-in on or off. Pops with the
/// new state, or null if nothing changed.
class TwoFactorDialog extends StatefulWidget {
  const TwoFactorDialog({
    super.key,
    required this.source,
    required this.enabled,
  });

  final TwoFactorSource source;

  /// Whether it is on now.
  final bool enabled;

  @override
  State<TwoFactorDialog> createState() => _TwoFactorDialogState();
}

class _TwoFactorDialogState extends State<TwoFactorDialog> {
  final _password = TextEditingController();
  final _code = TextEditingController();
  final _currentCode = TextEditingController();
  final _currentCodeFocus = FocusNode();
  TwoFactorSetup? _setup;
  bool _busy = false;

  /// Whether the server says two-factor sign-in is already on, as when it
  /// was turned on from another device since this app looked: setting up
  /// another app then needs a code from the one in use.
  bool _replacing = false;
  String? _error;

  @override
  void dispose() {
    _password.dispose();
    _code.dispose();
    _currentCode.dispose();
    _currentCodeFocus.dispose();
    super.dispose();
  }

  Future<void> _run(Future<void> Function() step) async {
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await step();
    } on ApiException catch (e) {
      _error = e.message;
    } catch (e) {
      _error = errorText(e);
    }
    if (mounted) setState(() => _busy = false);
  }

  String get _codeText => _code.text.replaceAll(' ', '');

  Future<void> _start() => _run(() async {
    try {
      _setup = await widget.source.setupTwoFactor(
        _password.text,
        code: _replacing ? _currentCode.text.replaceAll(' ', '') : '',
      );
    } on TwoFactorRequired {
      // The first time, it only says a code is needed: ask for it.
      if (_replacing) rethrow;
      _replacing = true;
      _currentCodeFocus.requestFocus();
      return;
    }
    _password.clear();
    _currentCode.clear();
  });

  Future<void> _turnOn() => _run(() async {
    await widget.source.enableTwoFactor(_codeText);
    if (mounted) Navigator.pop(context, true);
  });

  Future<void> _turnOff() => _run(() async {
    await widget.source.disableTwoFactor(_codeText);
    if (mounted) Navigator.pop(context, false);
  });

  Widget _codeField(VoidCallback submit) => TextField(
    key: const Key('2fa-code'),
    controller: _code,
    autofocus: true,
    decoration: const InputDecoration(
      labelText: 'Code from your authenticator app',
    ),
    keyboardType: TextInputType.number,
    autofillHints: const [AutofillHints.oneTimeCode],
    onSubmitted: (_) => _busy ? null : submit(),
  );

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final (body, action, onPressed) = switch ((widget.enabled, _setup)) {
      (true, _) => (
        <Widget>[
          const Text(
            'Signing in needs your password and a code from your '
            'authenticator app. To turn this off, enter a current code.',
          ),
          const SizedBox(height: 16),
          _codeField(_turnOff),
        ],
        'Turn off',
        _turnOff,
      ),
      (false, null) => (
        <Widget>[
          const Text(
            'Protect your account with a code from an authenticator app, '
            'such as Google Authenticator, Microsoft Authenticator, '
            '1Password or Authy, as well as your password.',
          ),
          const SizedBox(height: 16),
          TextField(
            key: const Key('2fa-password'),
            controller: _password,
            autofocus: true,
            obscureText: true,
            decoration: const InputDecoration(labelText: 'Your password'),
            autofillHints: const [AutofillHints.password],
            onSubmitted: (_) => _busy ? null : _start(),
          ),
          if (_replacing) ...[
            const SizedBox(height: 16),
            const Text(
              'Two-factor sign-in is already on for your account. To use '
              'another app, enter a code from the one you use now.',
            ),
            const SizedBox(height: 8),
            TextField(
              key: const Key('2fa-current-code'),
              controller: _currentCode,
              focusNode: _currentCodeFocus,
              decoration: const InputDecoration(
                labelText: 'Code from the app you use now',
              ),
              keyboardType: TextInputType.number,
              autofillHints: const [AutofillHints.oneTimeCode],
              onSubmitted: (_) => _busy ? null : _start(),
            ),
          ],
        ],
        'Continue',
        _start,
      ),
      (false, final setup?) => (
        <Widget>[
          const Text(
            '1. In your authenticator app, add an account and scan this code.',
          ),
          const SizedBox(height: 12),
          Center(
            child: Container(
              // A quiet zone in white, so the code scans in dark mode too.
              color: Colors.white,
              padding: const EdgeInsets.all(12),
              // A painter, not QrImageView: dialogs measure their content,
              // which QrImageView's LayoutBuilder can't answer.
              child: Semantics(
                label: 'QR code for your authenticator app',
                image: true,
                child: CustomPaint(
                  key: const Key('2fa-qr'),
                  size: const Size.square(184),
                  painter: QrPainter(
                    data: setup.uri,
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
            ),
          ),
          const SizedBox(height: 12),
          const Text('Or type this key into the app:'),
          const SizedBox(height: 4),
          Row(
            children: [
              Expanded(
                child: SelectableText(
                  _grouped(setup.secret),
                  key: const Key('2fa-secret'),
                  style: const TextStyle(fontFamily: 'monospace', fontSize: 16),
                ),
              ),
              IconButton(
                tooltip: 'Copy the key',
                icon: const Icon(Icons.copy),
                onPressed: () {
                  Clipboard.setData(ClipboardData(text: setup.secret));
                  ScaffoldMessenger.maybeOf(
                    context,
                  )?.showSnackBar(const SnackBar(content: Text('Key copied.')));
                },
              ),
            ],
          ),
          const SizedBox(height: 16),
          const Text('2. Enter the 6-digit code the app shows.'),
          const SizedBox(height: 8),
          _codeField(_turnOn),
        ],
        'Turn on',
        _turnOn,
      ),
    };
    return AlertDialog(
      title: const Text('Two-factor sign-in'),
      scrollable: true,
      content: SizedBox(
        width: 400,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            ...body,
            if (_error != null) ...[
              const SizedBox(height: 12),
              Text(
                _error!,
                key: const Key('2fa-error'),
                style: TextStyle(color: theme.colorScheme.error),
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
        FilledButton(onPressed: _busy ? null : onPressed, child: Text(action)),
      ],
    );
  }
}

/// Groups a key in fours so it is easier to type.
String _grouped(String s) => [
  for (var i = 0; i < s.length; i += 4)
    s.substring(i, i + 4 > s.length ? s.length : i + 4),
].join(' ');
