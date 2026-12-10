import 'dart:io';

import 'package:crypto/crypto.dart';
import 'package:file_selector/file_selector.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import 'theme.dart';
import 'widgets.dart';

/// A picked file's name and SHA-256, or null when nothing was picked.
typedef FileHasher = Future<(String name, String sha256)?> Function();

/// Picks a file and hashes it on this device; the file itself is never
/// sent to the server.
Future<(String, String)?> pickAndHash() async {
  final f = await openFile(
    acceptedTypeGroups: const [
      XTypeGroup(label: 'Video', extensions: ['mp4']),
    ],
  );
  if (f == null) return null;
  final digest = await sha256.bind(File(f.path).openRead()).first;
  return (f.name, digest.toString());
}

/// Checks whether a video file is an unchanged export from this server.
class VerifyExportDialog extends StatefulWidget {
  const VerifyExportDialog({
    super.key,
    required this.source,
    this.hasher = pickAndHash,
  });

  final ExportSource source;
  final FileHasher hasher;

  @override
  State<VerifyExportDialog> createState() => _VerifyExportDialogState();
}

class _VerifyExportDialogState extends State<VerifyExportDialog> {
  bool _busy = false;
  String? _name, _hash, _error;
  List<ExportRecord>? _matches;

  Future<void> _check() async {
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final picked = await widget.hasher();
      if (picked == null) return;
      final (name, hash) = picked;
      setState(() {
        _name = name;
        _hash = hash;
        _matches = null;
      });
      final m = await widget.source.verifyExport(hash);
      if (mounted) setState(() => _matches = m);
    } catch (e) {
      if (mounted) {
        setState(() => _error = e is ApiException ? e.message : e.toString());
      }
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  String _time(BuildContext context, DateTime t, {bool date = true}) {
    final l = t.toLocal();
    String two(int n) => '$n'.padLeft(2, '0');
    final hms = '${two(l.hour)}:${two(l.minute)}:${two(l.second)}';
    if (!date) return hms;
    const months = [
      'Jan',
      'Feb',
      'Mar',
      'Apr',
      'May',
      'Jun',
      'Jul',
      'Aug',
      'Sep',
      'Oct',
      'Nov',
      'Dec',
    ];
    return '${l.day} ${months[l.month - 1]} ${l.year}, $hms';
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final colors = StateColors.read(context);
    final m = _matches;
    return AlertDialog(
      title: const Text('Check an exported clip'),
      content: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 480),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            const Text(
              'Choose an MP4 file exported from this server. The app works '
              'out its fingerprint (SHA-256) here and asks the server '
              'whether it exported a file with that fingerprint. The file '
              'is not uploaded.',
            ),
            if (_name != null) ...[
              const SizedBox(height: 16),
              Text(_name!, style: theme.textTheme.titleSmall),
              SelectableText(
                'SHA-256 $_hash',
                style: theme.textTheme.bodySmall?.copyWith(
                  fontFamily: 'monospace',
                ),
              ),
            ],
            if (_busy) ...[
              const SizedBox(height: 16),
              const LinearProgressIndicator(),
            ],
            if (m != null && m.isEmpty) ...[
              const SizedBox(height: 16),
              _Verdict(
                icon: Icons.gpp_bad_outlined,
                color: colors.alarm,
                text:
                    'No match. This server has no record of exporting this '
                    'file. It may have been changed, or exported from '
                    'another server or by someone who can’t see that camera.',
              ),
            ],
            if (m != null && m.isNotEmpty) ...[
              const SizedBox(height: 16),
              _Verdict(
                icon: Icons.verified_outlined,
                color: colors.normal,
                text: 'Unchanged. This is the file the server exported.',
              ),
              for (final e in m)
                Padding(
                  padding: const EdgeInsets.only(top: 8, left: 32),
                  child: Text(
                    '${e.cameraName}, ${_time(context, e.start)} to '
                    '${_time(context, e.end, date: false)} '
                    '(${e.stream == 'lo' ? 'low' : 'full'} quality, '
                    '${formatBytes(e.bytes)}). Exported by ${e.by} on '
                    '${_time(context, e.at)}.',
                  ),
                ),
            ],
            if (_error != null) ...[
              const SizedBox(height: 16),
              Text(_error!, style: TextStyle(color: theme.colorScheme.error)),
            ],
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Close'),
        ),
        FilledButton(
          onPressed: _busy ? null : _check,
          child: Text(_name == null ? 'Choose file' : 'Choose another file'),
        ),
      ],
    );
  }
}

class _Verdict extends StatelessWidget {
  const _Verdict({required this.icon, required this.color, required this.text});

  final IconData icon;
  final Color color;
  final String text;

  @override
  Widget build(BuildContext context) => Row(
    crossAxisAlignment: CrossAxisAlignment.start,
    children: [
      Icon(icon, color: color),
      const SizedBox(width: 8),
      Expanded(
        child: Text(
          text,
          style: Theme.of(context).textTheme.bodyMedium
              ?.copyWith(fontWeight: FontWeight.w600),
        ),
      ),
    ],
  );
}
