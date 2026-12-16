import 'package:material_ui/material_ui.dart';

import '../api/client.dart';

/// Runs [run] for something the server guards with the user's password,
/// such as a settings backup or keeping a log for less time. It runs
/// first with no password: a sign-in from the last few minutes needs
/// none. When the server wants the password again ([PasswordRequired]),
/// asks for it (and the code from the user's authenticator app when they
/// sign in with one) and runs [run] with them, asking again while they
/// are wrong.
///
/// Returns what [run] returned, or null when the user cancelled. Errors
/// other than a wrong or missing password are thrown, with the server's
/// own message.
Future<T?> withIdentity<T extends Object>(
  BuildContext context,
  Future<T> Function(String password, String code) run, {
  String action = 'Confirm',
}) async {
  PasswordRequired asked;
  try {
    return await run('', '');
  } on PasswordRequired catch (e) {
    asked = e;
  }
  if (!context.mounted) return null;
  final got = await showDialog<_Outcome<T>>(
    context: context,
    builder: (_) =>
        ConfirmIdentityDialog<T>(asked: asked, run: run, action: action),
  );
  if (got == null) return null;
  final error = got.error;
  if (error != null) Error.throwWithStackTrace(error, got.stack!);
  return got.value;
}

/// Like [withIdentity], but asks for the user's password (and, with
/// [twoFactor], the code from their authenticator app) before the first
/// try and sends them with it, for a request too big to send twice, such
/// as a restore's backup file: the server reads all of it before it says
/// it wants the password. [what] says what for, as the server would
/// ("restore a backup"). Servers that don't want them ignore them. Asks
/// again while they are wrong; returns null when the user cancelled.
/// [note] says why it is asked, under the request.
Future<T?> withIdentityFirst<T extends Object>(
  BuildContext context,
  Future<T> Function(String password, String code) run, {
  required String what,
  bool twoFactor = false,
  String action = 'Confirm',
  String note =
      'The server may want it before this. It goes with the file, so '
      'the file is sent only once.',
}) async {
  final got = await showDialog<_Outcome<T>>(
    context: context,
    builder: (_) => ConfirmIdentityDialog<T>(
      asked: PasswordRequired(
        0,
        'enter your password'
        '${twoFactor ? ' and the code from your authenticator app' : ''} '
        'to $what',
        twoFactor: twoFactor,
      ),
      run: run,
      action: action,
      note: note,
    ),
  );
  if (got == null) return null;
  final error = got.error;
  if (error != null) Error.throwWithStackTrace(error, got.stack!);
  return got.value;
}

/// What [ConfirmIdentityDialog] ended with: the value, or an error other
/// than a wrong password.
class _Outcome<T> {
  const _Outcome.value(T this.value) : error = null, stack = null;
  const _Outcome.error(Object this.error, StackTrace this.stack) : value = null;

  final T? value;
  final Object? error;
  final StackTrace? stack;
}

/// Asks for the user's password, and the code from their authenticator
/// app with [PasswordRequired.twoFactor], then runs the guarded change
/// with them. Says so and asks again while they are wrong. Use
/// [withIdentity] rather than showing it directly.
class ConfirmIdentityDialog<T extends Object> extends StatefulWidget {
  const ConfirmIdentityDialog({
    super.key,
    required this.asked,
    required this.run,
    this.action = 'Confirm',
    this.note =
        'You signed in a while ago, so the server asks again before '
        'this.',
  });

  /// The server's request for the password, which says what it is for.
  final PasswordRequired asked;
  final Future<T> Function(String password, String code) run;

  /// The button that runs it.
  final String action;

  /// Why it is asked, under the request.
  final String note;

  @override
  State<ConfirmIdentityDialog<T>> createState() =>
      _ConfirmIdentityDialogState<T>();
}

class _ConfirmIdentityDialogState<T extends Object>
    extends State<ConfirmIdentityDialog<T>> {
  final _password = TextEditingController();
  final _code = TextEditingController();
  late bool _twoFactor = widget.asked.twoFactor;
  bool _busy = false;
  String? _error;

  @override
  void dispose() {
    _password.dispose();
    _code.dispose();
    super.dispose();
  }

  Future<void> _go() async {
    final code = _code.text.replaceAll(' ', '');
    if (_password.text.isEmpty) {
      setState(() => _error = 'Enter your password.');
      return;
    }
    if (_twoFactor && code.isEmpty) {
      setState(() => _error = 'Enter the code from your authenticator app.');
      return;
    }
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final v = await widget.run(_password.text, _twoFactor ? code : '');
      if (mounted) Navigator.pop(context, _Outcome<T>.value(v));
    } on PasswordRequired catch (e) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        _twoFactor = _twoFactor || e.twoFactor;
        _error = sentence(e.message);
        _code.clear();
      });
    } catch (e, s) {
      if (mounted) Navigator.pop(context, _Outcome<T>.error(e, s));
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return AlertDialog(
      title: const Text('Confirm it’s you'),
      content: SizedBox(
        width: 400,
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(sentence(widget.asked.message)),
              const SizedBox(height: 4),
              Text(
                widget.note,
                style: theme.textTheme.bodySmall?.copyWith(
                  color: theme.colorScheme.onSurfaceVariant,
                ),
              ),
              const SizedBox(height: 12),
              TextField(
                key: const ValueKey('identity-password'),
                controller: _password,
                obscureText: true,
                autofocus: true,
                autofillHints: const [AutofillHints.password],
                decoration: const InputDecoration(labelText: 'Your password'),
                onSubmitted: (_) => _busy || _twoFactor ? null : _go(),
              ),
              if (_twoFactor)
                TextField(
                  key: const ValueKey('identity-code'),
                  controller: _code,
                  keyboardType: TextInputType.number,
                  autofillHints: const [AutofillHints.oneTimeCode],
                  decoration: const InputDecoration(
                    labelText: 'Code from your authenticator app',
                  ),
                  onSubmitted: (_) => _busy ? null : _go(),
                ),
              if (_error != null) ...[
                const SizedBox(height: 12),
                Text(_error!, style: TextStyle(color: theme.colorScheme.error)),
              ],
            ],
          ),
        ),
      ),
      actions: [
        TextButton(
          onPressed: _busy ? null : () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          key: const ValueKey('identity-confirm'),
          onPressed: _busy ? null : _go,
          child: Text(widget.action),
        ),
      ],
    );
  }
}

/// [s] as a sentence: a capital first letter and a full stop. The server
/// words its errors in lower case without one.
String sentence(String s) {
  final t = s.trim();
  if (t.isEmpty) return t;
  final c = t[0].toUpperCase() + t.substring(1);
  return RegExp(r'[.!?]$').hasMatch(c) ? c : '$c.';
}
