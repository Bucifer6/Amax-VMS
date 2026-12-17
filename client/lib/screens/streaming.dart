import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../state/poll.dart';

/// Live video on the System tab: how busy it is now, how cameras are
/// reached, and the limits that keep many viewers from overloading the
/// server or its network.
class StreamingSection extends StatefulWidget {
  const StreamingSection({super.key, required this.source});

  final StreamingSource source;

  @override
  State<StreamingSection> createState() => _StreamingSectionState();
}

class _StreamingSectionState extends State<StreamingSection> {
  StreamingInfo? _info;
  String? _error;

  /// Reloads while the System tab can be seen.
  late final PollWhileSeen _poll;
  bool _saving = false;
  final _mbps = TextEditingController();
  final _perUser = TextEditingController();
  final _perStream = TextEditingController();

  @override
  void initState() {
    super.initState();
    _load(fillIn: true);
    _poll = PollWhileSeen(const Duration(seconds: 5), _load);
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _poll.onScreen(TickerMode.valuesOf(context).enabled);
  }

  @override
  void dispose() {
    _poll.dispose();
    _mbps.dispose();
    _perUser.dispose();
    _perStream.dispose();
    super.dispose();
  }

  String _n(num v) => v == 0
      ? ''
      : v == v.roundToDouble()
      ? v.toInt().toString()
      : v.toStringAsFixed(1);

  Future<void> _load({bool fillIn = false}) async {
    try {
      final info = await widget.source.streaming();
      if (!mounted) return;
      setState(() {
        _info = info;
        _error = null;
      });
      if (fillIn) {
        _mbps.text = _n(info.limits.maxOutboundMbps);
        _perUser.text = _n(info.limits.maxStreamsPerUser);
        _perStream.text = _n(info.limits.maxViewersPerStream);
      }
    } catch (e) {
      // Older servers have no streaming page; leave the section out.
      if (mounted) setState(() => _error = errorText(e));
      _poll.dispose();
    }
  }

  Future<void> _save() async {
    setState(() => _saving = true);
    try {
      await widget.source.setStreamLimits(
        StreamLimits(
          maxOutboundMbps: double.tryParse(_mbps.text.trim()) ?? 0,
          maxStreamsPerUser: int.tryParse(_perUser.text.trim()) ?? 0,
          maxViewersPerStream: int.tryParse(_perStream.text.trim()) ?? 0,
        ),
      );
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(content: Text('Live video limits saved.')),
        );
      }
      await _load(fillIn: true);
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text(errorText(e))));
      }
    }
    if (mounted) setState(() => _saving = false);
  }

  Widget _field(TextEditingController c, String label, String help) => Padding(
    padding: const EdgeInsets.only(bottom: 12),
    child: TextField(
      controller: c,
      keyboardType: const TextInputType.numberWithOptions(decimal: true),
      inputFormatters: [FilteringTextInputFormatter.allow(RegExp(r'[0-9.]'))],
      decoration: InputDecoration(
        labelText: label,
        helperText: help,
        helperMaxLines: 3,
        hintText: 'No limit',
        isDense: true,
      ),
    ),
  );

  @override
  Widget build(BuildContext context) {
    final info = _info;
    if (info == null) return const SizedBox.shrink();
    final theme = Theme.of(context);
    final muted = theme.textTheme.bodyMedium?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    String mbps(double v) => '${v.toStringAsFixed(v < 10 ? 1 : 0)} Mbps';
    final cap = info.limits.maxOutboundMbps;
    final allVideo = info.cameras > 0 && info.videoEncrypted == info.cameras;
    final allControl =
        info.cameras > 0 && info.controlEncrypted == info.cameras;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const SizedBox(height: 24),
        Text('Live video', style: theme.textTheme.titleMedium),
        const SizedBox(height: 4),
        if (_error != null) Text(_error!, style: muted),
        if (info.available) ...[
          Text(
            'Each camera is pulled once, however many people watch it. '
            'Viewers get copies from the server.',
            style: muted,
          ),
          const SizedBox(height: 8),
          Wrap(
            spacing: 24,
            runSpacing: 8,
            children: [
              _Figure('Watching now', '${info.viewers} streams'),
              _Figure('Sent to apps', mbps(info.outboundMbps)),
              _Figure('From cameras', mbps(info.inboundMbps)),
              _Figure('Camera streams pulled', '${info.cameraPulls}'),
            ],
          ),
          if (cap > 0) ...[
            const SizedBox(height: 12),
            ClipRRect(
              borderRadius: BorderRadius.circular(4),
              child: LinearProgressIndicator(
                value: (info.outboundMbps / cap).clamp(0, 1),
                minHeight: 8,
                color: info.outboundMbps >= cap
                    ? theme.colorScheme.error
                    : null,
                semanticsLabel: 'Live video sent, of the limit',
              ),
            ),
            const SizedBox(height: 4),
            Text('${mbps(info.outboundMbps)} of ${mbps(cap)}.', style: muted),
          ],
          if (info.perUser.isNotEmpty) ...[
            const SizedBox(height: 8),
            Text(
              'By user: ${(info.perUser.entries.toList()..sort((a, b) => b.value.compareTo(a.value))).map((e) => '${e.key.isEmpty ? 'unnamed' : e.key} ${e.value}').join(', ')}',
              style: muted,
            ),
          ],
        ],
        const SizedBox(height: 12),
        ListTile(
          contentPadding: EdgeInsets.zero,
          leading: Icon(
            allVideo && allControl ? Icons.lock : Icons.lock_open,
            color: allVideo && allControl ? null : theme.colorScheme.error,
          ),
          title: Text(
            info.cameras == 0
                ? 'No cameras yet'
                : 'Encrypted video from ${info.videoEncrypted} of '
                      '${info.cameras} cameras, encrypted control from '
                      '${info.controlEncrypted}',
          ),
          subtitle: const Text(
            'The server uses RTSPS for video and HTTPS for control wherever '
            'a camera offers them, and trusts only the certificate it saw '
            'first. Apps always get encrypted video. Cameras that can\'t '
            'encrypt are best kept on their own network (VLAN). See each '
            'camera under Devices.',
          ),
        ),
        const SizedBox(height: 8),
        Text('Limits', style: theme.textTheme.titleSmall),
        const SizedBox(height: 8),
        _field(
          _mbps,
          'Live video sent out, at most (Mbps)',
          'Near it, apps get small streams instead of full ones; a fifth '
              'over it, new streams wait. Set it a little below what the '
              'server\'s network link carries.',
        ),
        _field(
          _perUser,
          'Streams one user may watch at once',
          'Over all their phones and computers. 64 allows four 4×4 walls.',
        ),
        _field(
          _perStream,
          'Viewers of one camera stream, at most',
          'Leave empty for no limit.',
        ),
        Align(
          alignment: Alignment.centerLeft,
          child: FilledButton.tonal(
            onPressed: _saving ? null : _save,
            child: const Text('Save limits'),
          ),
        ),
      ],
    );
  }
}

class _Figure extends StatelessWidget {
  const _Figure(this.label, this.value);

  final String label, value;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(value, style: theme.textTheme.titleLarge),
        Text(
          label,
          style: theme.textTheme.bodySmall?.copyWith(
            color: theme.colorScheme.onSurfaceVariant,
          ),
        ),
      ],
    );
  }
}
