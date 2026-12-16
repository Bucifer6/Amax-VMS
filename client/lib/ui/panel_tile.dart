import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../screens/maps.dart';
import '../state/board.dart';
import '../state/views.dart';
import '../web/web_page.dart' show WebPageFallback;
import 'widgets.dart';

/// The name a panel shows at its top.
String panelTitle(TilePanel p) {
  if (p.title.trim().isNotEmpty) return p.title.trim();
  if (p.kind == PanelKind.web) {
    return Uri.tryParse(p.url)?.host ?? p.kind.label;
  }
  return p.kind.label;
}

/// A tile showing a web page, a site map or action buttons in place of a
/// camera, under a slim bar with its name and [menu].
class PanelTile extends StatelessWidget {
  const PanelTile({
    super.key,
    required this.panel,
    required this.board,
    required this.user,
    required this.actions,
    this.maps,
    this.menu,
    this.armed = false,
    this.selected = false,
  });

  final TilePanel panel;
  final Board board;
  final User user;
  final VmsActions actions;
  final MapSource? maps;
  final Widget? menu;

  /// Shows the Armed sign in the bar.
  final bool armed;
  final bool selected;

  /// The height of the bar at the top, with the name and [menu].
  static const barHeight = 34.0;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return DecoratedBox(
      position: DecorationPosition.foreground,
      decoration: BoxDecoration(
        border: Border.all(
          color: selected ? scheme.primary : scheme.outlineVariant,
          width: selected ? 3 : 1,
        ),
        borderRadius: BorderRadius.circular(4),
      ),
      child: ColoredBox(
        color: scheme.surface,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Material(
              color: scheme.surfaceContainerHigh,
              child: SizedBox(
                height: barHeight,
                child: Row(
                  children: [
                    const SizedBox(width: 8),
                    Icon(panel.kind.icon, size: 16),
                    const SizedBox(width: 6),
                    Expanded(
                      child: Text(
                        panelTitle(panel),
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: Theme.of(context).textTheme.labelLarge,
                      ),
                    ),
                    if (armed)
                      Tooltip(
                        message: 'Armed: alarms come up on this tile',
                        child: Icon(
                          Icons.notifications_active,
                          size: 16,
                          color: scheme.primary,
                        ),
                      ),
                    ?menu,
                  ],
                ),
              ),
            ),
            Expanded(child: _content(context)),
          ],
        ),
      ),
    );
  }

  Widget _content(BuildContext context) => switch (panel.kind) {
    PanelKind.web =>
      actions.webPage?.call(context, panel.url) ??
          WebPageFallback(url: panel.url),
    PanelKind.map =>
      maps == null
          ? const EmptyState(
              icon: Icons.map_outlined,
              title: 'Maps are not available',
            )
          : MapsPage(
              key: ValueKey('panel-map-${panel.mapId}'),
              board: board,
              user: user,
              source: maps!,
              actions: actions,
              mapId: panel.mapId == 0 ? null : panel.mapId,
              embedded: true,
            ),
    PanelKind.buttons =>
      actions.buttons == null
          ? const EmptyState(
              icon: Icons.touch_app_outlined,
              title: 'Action buttons are not available',
            )
          : ButtonsPanel(
              source: actions.buttons!,
              canPress: user.canAcknowledge,
            ),
  };
}

/// Every action button, ready to press: a button dashboard in a tile.
class ButtonsPanel extends StatefulWidget {
  const ButtonsPanel({super.key, required this.source, required this.canPress});

  final ActionSource source;

  /// Viewers see the buttons but can't press them.
  final bool canPress;

  @override
  State<ButtonsPanel> createState() => _ButtonsPanelState();
}

class _ButtonsPanelState extends State<ButtonsPanel> {
  List<ActionButton>? _buttons;
  String _error = '';
  int? _running;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    try {
      final list = await widget.source.buttons();
      if (mounted) {
        setState(() {
          _buttons = list;
          _error = '';
        });
      }
    } catch (e) {
      if (mounted) setState(() => _error = errorText(e));
    }
  }

  Future<void> _press(ActionButton b) async {
    final messenger = ScaffoldMessenger.of(context);
    setState(() => _running = b.id);
    try {
      await widget.source.pressButton(
        b.id,
        cameraId: b.cameras.length == 1 ? b.cameras.first : 0,
      );
      messenger.showSnackBar(SnackBar(content: Text('Done: ${b.name}')));
    } catch (e) {
      messenger.showSnackBar(SnackBar(content: Text(errorText(e))));
    } finally {
      if (mounted) setState(() => _running = null);
    }
  }

  @override
  Widget build(BuildContext context) {
    final list = _buttons;
    if (_error.isNotEmpty) {
      return EmptyState(
        icon: Icons.cloud_off,
        title: 'Cannot load the buttons',
        message: _error,
        action: OutlinedButton(
          onPressed: _load,
          child: const Text('Try again'),
        ),
      );
    }
    if (list == null) return const Center(child: CircularProgressIndicator());
    if (list.isEmpty) {
      return const EmptyState(
        icon: Icons.touch_app_outlined,
        title: 'No action buttons yet',
        message:
            'An admin adds them in Settings > Rules, with the event '
            '“An operator presses its button”.',
      );
    }
    return LayoutBuilder(
      builder: (context, box) {
        final cols = (box.maxWidth / 170).floor().clamp(1, 6);
        return GridView.count(
          padding: const EdgeInsets.all(8),
          crossAxisCount: cols,
          mainAxisSpacing: 8,
          crossAxisSpacing: 8,
          childAspectRatio: 2.4,
          children: [
            for (final b in list)
              FilledButton.tonal(
                key: ValueKey('panel-button-${b.id}'),
                style: FilledButton.styleFrom(
                  shape: RoundedRectangleBorder(
                    borderRadius: BorderRadius.circular(8),
                  ),
                  padding: const EdgeInsets.symmetric(horizontal: 8),
                ),
                onPressed: widget.canPress && _running == null
                    ? () => _press(b)
                    : null,
                child: _running == b.id
                    ? const SizedBox.square(
                        dimension: 18,
                        child: CircularProgressIndicator(strokeWidth: 2),
                      )
                    : Text(
                        b.name,
                        textAlign: TextAlign.center,
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                      ),
              ),
          ],
        );
      },
    );
  }
}

/// Asks what a tile should show: a web page, a map or the action buttons.
Future<TilePanel?> pickPanel(
  BuildContext context, {
  TilePanel? current,
  PanelKind kind = PanelKind.web,
  MapSource? maps,
  bool buttons = true,
}) => showDialog<TilePanel>(
  context: context,
  builder: (_) => PanelDialog(
    current: current,
    kind: current?.kind ?? kind,
    maps: maps,
    buttons: buttons,
  ),
);

class PanelDialog extends StatefulWidget {
  const PanelDialog({
    super.key,
    this.current,
    this.kind = PanelKind.web,
    this.maps,
    this.buttons = true,
  });

  final TilePanel? current;
  final PanelKind kind;
  final MapSource? maps;

  /// False hides the action buttons choice.
  final bool buttons;

  @override
  State<PanelDialog> createState() => _PanelDialogState();
}

class _PanelDialogState extends State<PanelDialog> {
  late PanelKind _kind = widget.kind;
  late final _title = TextEditingController(text: widget.current?.title);
  late final _url = TextEditingController(
    text: widget.current?.url.isNotEmpty == true
        ? widget.current!.url
        : 'https://',
  );
  late int _mapId = widget.current?.mapId ?? 0;
  List<SiteMap>? _maps;
  String _error = '';

  @override
  void initState() {
    super.initState();
    widget.maps
        ?.maps()
        .then((m) {
          if (mounted) setState(() => _maps = m);
        })
        .catchError((_) {
          if (mounted) setState(() => _maps = const []);
        });
  }

  @override
  void dispose() {
    _title.dispose();
    _url.dispose();
    super.dispose();
  }

  void _done() {
    final url = _url.text.trim();
    if (_kind == PanelKind.web && !isWebAddress(url)) {
      setState(() => _error = 'Type a full address, starting https://');
      return;
    }
    Navigator.pop(
      context,
      TilePanel(
        kind: _kind,
        title: _title.text.trim(),
        url: _kind == PanelKind.web ? url : '',
        mapId: _kind == PanelKind.map ? _mapId : 0,
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final kinds = [
      PanelKind.web,
      if (widget.maps != null) PanelKind.map,
      if (widget.buttons) PanelKind.buttons,
    ];
    final maps = _maps;
    return AlertDialog(
      title: const Text('Show in this tile'),
      content: SizedBox(
        width: 440,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            SegmentedButton<PanelKind>(
              showSelectedIcon: false,
              segments: [
                for (final k in kinds)
                  ButtonSegment(
                    value: k,
                    icon: Icon(k.icon),
                    label: Text(k.label),
                  ),
              ],
              selected: {_kind},
              onSelectionChanged: (s) => setState(() {
                _kind = s.first;
                _error = '';
              }),
            ),
            const SizedBox(height: 16),
            if (_kind == PanelKind.web)
              TextField(
                controller: _url,
                autofocus: true,
                keyboardType: TextInputType.url,
                decoration: InputDecoration(
                  labelText: 'Address',
                  helperText:
                      'Such as a building management, weather or '
                      'intercom page',
                  errorText: _error.isEmpty ? null : _error,
                ),
                onSubmitted: (_) => _done(),
              ),
            if (_kind == PanelKind.map)
              maps == null
                  ? const LinearProgressIndicator()
                  : maps.isEmpty
                  ? const Text('No site maps yet. An admin adds them on Maps.')
                  : DropdownButtonFormField<int>(
                      initialValue: maps.any((m) => m.id == _mapId)
                          ? _mapId
                          : maps.first.id,
                      decoration: const InputDecoration(labelText: 'Map'),
                      items: [
                        for (final m in maps)
                          DropdownMenuItem(value: m.id, child: Text(m.name)),
                      ],
                      onChanged: (v) => setState(() => _mapId = v!),
                    ),
            if (_kind == PanelKind.buttons)
              const Text(
                'Every action button, ready to press. Admins add buttons in '
                'Settings > Rules.',
              ),
            const SizedBox(height: 12),
            TextField(
              controller: _title,
              decoration: const InputDecoration(labelText: 'Name (optional)'),
            ),
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          onPressed: _kind == PanelKind.map && (maps == null || maps.isEmpty)
              ? null
              : () {
                  if (_kind == PanelKind.map &&
                      !maps!.any((m) => m.id == _mapId)) {
                    _mapId = maps.first.id;
                  }
                  _done();
                },
          child: const Text('Show'),
        ),
      ],
    );
  }
}
