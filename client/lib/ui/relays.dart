import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';

/// Switches for a camera's digital outputs, such as a gate or a siren.
/// Shows nothing for a camera without outputs.
class RelayPanel extends StatefulWidget {
  const RelayPanel({super.key, required this.source, required this.cameraId});

  final PtzSource source;
  final int cameraId;

  /// How long "Open for a moment" keeps an output on.
  static const pulseSeconds = 5;

  @override
  State<RelayPanel> createState() => _RelayPanelState();
}

class _RelayPanelState extends State<RelayPanel> {
  List<Relay> _relays = const [];
  String? _status, _error;
  bool _busy = false;

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void didUpdateWidget(RelayPanel old) {
    super.didUpdateWidget(old);
    if (old.cameraId != widget.cameraId) {
      _relays = const [];
      _status = _error = null;
      _load();
    }
  }

  Future<void> _load() async {
    final id = widget.cameraId;
    try {
      final list = await widget.source.relays(id);
      if (mounted && id == widget.cameraId) setState(() => _relays = list);
    } catch (_) {
      // A camera that can't be reached shows no switches.
    }
  }

  Future<void> _set(Relay r, {required bool active, int seconds = 0}) async {
    setState(() {
      _busy = true;
      _error = null;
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
            ? '${_name(r)} is on for $seconds seconds'
            : '${_name(r)} is ${active ? 'on' : 'off'}',
      );
    } catch (e) {
      if (mounted) {
        setState(() => _error = e is ApiException ? e.message : e.toString());
      }
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  String _name(Relay r) => 'Output ${r.token}';

  @override
  Widget build(BuildContext context) {
    if (_relays.isEmpty) return const SizedBox.shrink();
    final theme = Theme.of(context);
    final buttons = ButtonStyle(
      foregroundColor: WidgetStateProperty.resolveWith(
        (s) => s.contains(WidgetState.disabled) ? Colors.white38 : Colors.white,
      ),
      side: const WidgetStatePropertyAll(BorderSide(color: Colors.white54)),
      minimumSize: const WidgetStatePropertyAll(Size(44, 44)),
    );
    return Material(
      color: const Color(0xFF242424),
      child: Padding(
        padding: const EdgeInsets.fromLTRB(16, 4, 16, 8),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          mainAxisSize: MainAxisSize.min,
          children: [
            for (final r in _relays)
              Wrap(
                spacing: 8,
                runSpacing: 4,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  Padding(
                    padding: const EdgeInsets.only(right: 8),
                    child: Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        const Icon(
                          Icons.power_settings_new,
                          color: Colors.white,
                        ),
                        const SizedBox(width: 8),
                        Text(
                          _name(r),
                          style: theme.textTheme.labelLarge?.copyWith(
                            color: Colors.white,
                          ),
                        ),
                      ],
                    ),
                  ),
                  OutlinedButton(
                    style: buttons,
                    onPressed: _busy
                        ? null
                        : () => _set(
                            r,
                            active: true,
                            seconds: RelayPanel.pulseSeconds,
                          ),
                    child: const Text('On for ${RelayPanel.pulseSeconds} s'),
                  ),
                  OutlinedButton(
                    style: buttons,
                    onPressed: _busy ? null : () => _set(r, active: true),
                    child: const Text('On'),
                  ),
                  OutlinedButton(
                    style: buttons,
                    onPressed: _busy ? null : () => _set(r, active: false),
                    child: const Text('Off'),
                  ),
                ],
              ),
            if (_error != null)
              Padding(
                padding: const EdgeInsets.only(top: 4),
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    const Icon(Icons.error_outline, color: Color(0xFFFFB4AB)),
                    const SizedBox(width: 8),
                    Flexible(
                      child: Text(
                        _error!,
                        style: const TextStyle(color: Color(0xFFFFB4AB)),
                      ),
                    ),
                  ],
                ),
              )
            else if (_status != null)
              Padding(
                padding: const EdgeInsets.only(top: 4),
                child: Text(
                  _status!,
                  style: const TextStyle(color: Colors.white70),
                ),
              ),
          ],
        ),
      ),
    );
  }
}
