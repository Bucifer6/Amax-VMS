import 'package:material_ui/material_ui.dart';

import 'brand.dart';
import 'theme.dart';

/// The version release builds are given (`--dart-define=AMAX_VERSION=
/// v0.22.0`), without its "v"; empty in other builds.
String get appVersion {
  final v = const String.fromEnvironment('AMAX_VERSION').trim();
  return v.startsWith('v') ? v.substring(1) : v;
}

/// A server the app is signed in to, and how to ask it its version.
typedef ServerVersion = ({String name, Future<String> Function() version});

/// Shows About Amax VMS: this app's version, each server's version, and
/// the licences of the software inside the app.
Future<void> showAboutAmax(
  BuildContext context, {
  required List<ServerVersion> servers,
  String? app,
}) => showDialog<void>(
  context: context,
  builder: (_) => AboutAmaxDialog(servers: servers, app: app ?? appVersion),
);

/// About Amax VMS: the app's and servers' versions, with Licences.
class AboutAmaxDialog extends StatefulWidget {
  const AboutAmaxDialog({super.key, required this.servers, required this.app});

  /// The servers the app is signed in to; the first is the home server.
  final List<ServerVersion> servers;

  /// This app's version; empty for a build without one.
  final String app;

  @override
  State<AboutAmaxDialog> createState() => _AboutAmaxDialogState();
}

class _AboutAmaxDialogState extends State<AboutAmaxDialog> {
  /// Each server's version as it answers: null while asking, empty when
  /// it gave none, and [_noAnswer] when it didn't answer.
  late final List<String?> _versions = List.filled(widget.servers.length, null);

  /// Stands for a server that didn't answer: no version reads like it.
  static const _noAnswer = '\u0000';

  @override
  void initState() {
    super.initState();
    for (final (i, s) in widget.servers.indexed) {
      s
          .version()
          .then((v) => v, onError: (_) => _noAnswer)
          .then((v) => mounted ? setState(() => _versions[i] = v) : null);
    }
  }

  String get _appText =>
      widget.app.isEmpty ? 'Development build' : 'Version ${widget.app}';

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final muted = theme.textTheme.bodyMedium?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    final one = widget.servers.length == 1;
    return AlertDialog(
      title: const Text('About ${AppBrand.name}'),
      content: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 440),
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const AppLogo(height: 56),
              const SizedBox(height: 12),
              ListTile(
                contentPadding: EdgeInsets.zero,
                leading: const Icon(Icons.apps),
                title: const Text('This app'),
                subtitle: Text(_appText),
              ),
              for (final (i, s) in widget.servers.indexed)
                ListTile(
                  contentPadding: EdgeInsets.zero,
                  leading: const Icon(Icons.dns_outlined),
                  title: Text(
                    one || s.name.isEmpty ? 'Server' : 'Server: ${s.name}',
                  ),
                  subtitle: Text(switch (_versions[i]) {
                    null => 'Checking…',
                    '' => 'Version not known: the server didn\'t say',
                    _noAnswer => 'Version not known: the server didn\'t answer',
                    final v => 'Version $v',
                  }),
                ),
              const SizedBox(height: 8),
              Text(
                'Video management for cameras, alarms and doors. The '
                'licences of the software the app is built with are under '
                'Licences.',
                style: muted,
              ),
            ],
          ),
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => showLicensePage(
            context: context,
            applicationName: AppBrand.name,
            applicationVersion: widget.app.isEmpty ? null : widget.app,
          ),
          child: const Text('Licences'),
        ),
        FilledButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Close'),
        ),
      ],
    );
  }
}
