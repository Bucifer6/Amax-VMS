import 'dart:ui' show AppExitResponse;

import 'package:material_ui/material_ui.dart';

import 'sessions.dart';

/// Signs out of every server when the app is closed, where the platform
/// says so first (closing the window on Windows, Linux and macOS). It is
/// best effort: a server that does not answer within [timeout] keeps the
/// session until it runs out.
class SignOutOnExit extends StatefulWidget {
  const SignOutOnExit({
    super.key,
    required this.sessions,
    required this.child,
    this.timeout = const Duration(seconds: 2),
  });

  final Sessions sessions;
  final Widget child;
  final Duration timeout;

  @override
  State<SignOutOnExit> createState() => _SignOutOnExitState();
}

class _SignOutOnExitState extends State<SignOutOnExit> {
  late final AppLifecycleListener _listener;

  @override
  void initState() {
    super.initState();
    _listener = AppLifecycleListener(onExitRequested: _exiting);
  }

  Future<AppExitResponse> _exiting() async {
    await widget.sessions.endAllOnExit(timeout: widget.timeout);
    return AppExitResponse.exit;
  }

  @override
  void dispose() {
    _listener.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => widget.child;
}
