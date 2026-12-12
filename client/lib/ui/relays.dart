import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import 'camera_caps.dart';

/// How long "Trigger" keeps an output on.
const relayPulseSeconds = 5;

/// Opens the card for triggering one of a camera's outputs, such as a gate
/// or a siren.
Future<void> showOutputs(
  BuildContext context, {
  required PtzSource source,
  required int cameraId,
  required String cameraName,
}) => showDialog<void>(
  context: context,
  builder: (_) =>
      OutputsCard(source: source, cameraId: cameraId, cameraName: cameraName),
);

/// Picks one of a camera's outputs and triggers it: on for a few seconds,
/// or on and off by hand.
class OutputsCard extends StatefulWidget {
  const OutputsCard({
    super.key,
    required this.source,
    required this.cameraId,
    required this.cameraName,
  });

  final PtzSource source;
  final int cameraId;
  final String cameraName;

  @override
  State<OutputsCard> createState() => _OutputsCardState();
}

class _OutputsCardState extends State<OutputsCard> {
  List<Relay>? _relays;
  Relay? _picked;
  String? _status, _error;
  bool _busy = false;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    final list = await CameraCaps.relays(widget.source, widget.cameraId);
    if (!mounted) return;
    setState(() {
      _relays = list;
      _picked = list.firstOrNull;
    });
  }

  static String name(Relay r, int index) =>
      'Output ${index + 1}${r.token.isEmpty ? '' : ' (${r.token})'}';

  Future<void> _set({required bool active, int seconds = 0}) async {
    final r = _picked;
    if (r == null) return;
    final label = name(r, _relays!.indexOf(r));
    setState(() {
      _busy = true;
      _error = null;
      _status = null;
    });
    try {
      await widget.source.setRelay(
        widget.cameraId,
        r.token,
        active: active,
        seconds: seconds,
      );
      if (!mounted) return;
      setState(
        () => _status = seconds > 0
            ? '$label is on for $seconds seconds'
            : '$label is ${active ? 'on' : 'off'}',
      );
    } catch (e) {
      if (mounted) setState(() => _error = errorText(e));
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final relays = _relays;
    final theme = Theme.of(context);
    final Widget body;
    if (relays == null) {
      body = const Padding(
        padding: EdgeInsets.all(16),
        child: Center(child: CircularProgressIndicator()),
      );
    } else if (relays.isEmpty) {
      body = const Text(
        'This camera has no outputs, or it could not be reached.',
      );
    } else {
      body = Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          RadioGroup<Relay>(
            groupValue: _picked,
            onChanged: (r) => setState(() {
              _picked = r;
              _status = _error = null;
            }),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                for (final (i, r) in relays.indexed)
                  RadioListTile<Relay>(
                    value: r,
                    contentPadding: EdgeInsets.zero,
                    title: Text(name(r, i)),
                    subtitle: r.mode.isEmpty
                        ? null
                        : Text(
                            r.mode.toLowerCase() == 'monostable'
                                ? 'Switches back by itself'
                                : 'Stays as set',
                          ),
                  ),
              ],
            ),
          ),
          const SizedBox(height: 12),
          Wrap(
            spacing: 8,
            runSpacing: 8,
            children: [
              FilledButton.icon(
                onPressed: _busy || _picked == null
                    ? null
                    : () => _set(active: true, seconds: relayPulseSeconds),
                icon: const Icon(Icons.bolt),
                label: const Text('Trigger for $relayPulseSeconds s'),
              ),
              OutlinedButton(
                onPressed: _busy || _picked == null
                    ? null
                    : () => _set(active: true),
                child: const Text('On'),
              ),
              OutlinedButton(
                onPressed: _busy || _picked == null
                    ? null
                    : () => _set(active: false),
                child: const Text('Off'),
              ),
            ],
          ),
          if (_error != null || _status != null)
            Padding(
              padding: const EdgeInsets.only(top: 12),
              child: Text(
                _error ?? _status!,
                style: TextStyle(
                  color: _error != null
                      ? theme.colorScheme.error
                      : theme.colorScheme.onSurfaceVariant,
                ),
              ),
            ),
        ],
      );
    }
    return AlertDialog(
      icon: const Icon(Icons.power_settings_new),
      title: Text('Outputs on ${widget.cameraName}'),
      content: SizedBox(width: 360, child: body),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Close'),
        ),
      ],
    );
  }
}
