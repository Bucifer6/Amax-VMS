import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../screens/live.dart';
import '../state/board.dart';
import '../state/sessions.dart';
import '../state/views.dart';
import '../ui/brand.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import '../workspace.dart';
import 'monitors.dart';

/// An extra window for another monitor: one saved view, full size, with
/// a slim bar to pick another view or go full screen.
class MonitorApp extends StatefulWidget {
  const MonitorApp({
    super.key,
    required this.args,
    required this.theme,
    this.window,
  });

  final MonitorArgs args;
  final ThemeChoice theme;

  /// The window itself; null in tests.
  final MonitorWindow? window;

  @override
  State<MonitorApp> createState() => _MonitorAppState();
}

class _MonitorAppState extends State<MonitorApp> {
  Workspace? _ws;
  String? _error;
  bool _full = false;
  final _ended = <StreamSubscription<void>>[];

  @override
  void initState() {
    super.initState();
    _open();
  }

  Future<void> _open() async {
    try {
      final sessions = <Session>[
        for (final t in widget.args.servers) await t.connect(),
      ]..sort((a, b) => a.entry.slot.compareTo(b.entry.slot));
      final ws = await Workspace.open(sessions, readOnlyViews: true);
      final i = ws.views.views.indexWhere((v) => v.name == widget.args.view);
      if (i >= 0) ws.views.select(i);
      if (!mounted) {
        ws.dispose();
        return;
      }
      _full = await widget.window?.fullScreen ?? false;
      // The main window closes this one when a sign-in ends; until it
      // does, the cameras stop here rather than show errors.
      for (final s in sessions) {
        _ended.add(s.client.onSessionEnded.listen((_) => _signedOut()));
      }
      setState(() => _ws = ws);
      await widget.window?.setTitle(_title(ws));
    } catch (e) {
      if (mounted) setState(() => _error = errorText(e));
    }
  }

  void _signedOut() {
    final ws = _ws;
    if (ws == null || !mounted) return;
    setState(() {
      _ws = null;
      _error = 'your sign-in has ended';
    });
    ws.dispose();
  }

  String _title(Workspace ws) => 'Amax VMS · ${ws.views.current.name}';

  @override
  void dispose() {
    for (final e in _ended) {
      e.cancel();
    }
    _ws?.dispose();
    super.dispose();
  }

  Future<void> _pick(int index) async {
    final ws = _ws!;
    ws.views.select(index);
    await widget.window?.showView(ws.views.current.name);
    await widget.window?.setTitle(_title(ws));
  }

  Future<void> _toggleFull() async {
    final on = !_full;
    setState(() => _full = on);
    await widget.window?.setFullScreen(on);
  }

  @override
  Widget build(BuildContext context) => ValueListenableBuilder(
    valueListenable: widget.theme,
    builder: (context, mode, _) => MaterialApp(
      debugShowCheckedModeBanner: false,
      title: 'Amax VMS',
      theme: buildTheme(Brightness.light),
      darkTheme: buildTheme(Brightness.dark),
      themeMode: mode,
      home: CallbackShortcuts(
        bindings: {
          const SingleActivator(LogicalKeyboardKey.f11): _toggleFull,
          const SingleActivator(LogicalKeyboardKey.escape): () {
            if (_full) _toggleFull();
          },
        },
        child: Focus(autofocus: true, child: _body(context)),
      ),
    ),
  );

  Widget _body(BuildContext context) {
    final ws = _ws;
    if (ws == null) {
      return Scaffold(
        body: Center(
          child: _error == null
              ? const CircularProgressIndicator()
              : Padding(
                  padding: const EdgeInsets.all(24),
                  child: Text(
                    'This window could not open the cameras: $_error\n'
                    'Close it and open it again from the main window.',
                    key: const Key('monitor-error'),
                    textAlign: TextAlign.center,
                  ),
                ),
        ),
      );
    }
    return Scaffold(
      backgroundColor: Colors.black,
      body: Column(
        children: [
          if (!_full) _bar(context, ws),
          Expanded(
            child: MonitorWall(
              board: ws.board,
              views: ws.views,
              user: ws.home.user,
              actions: workspaceActions(ws),
              maps: ws.home.client,
            ),
          ),
        ],
      ),
    );
  }

  Widget _bar(BuildContext context, Workspace ws) {
    final theme = Theme.of(context);
    return Material(
      color: theme.colorScheme.surface,
      child: SizedBox(
        height: 44,
        child: Row(
          children: [
            const SizedBox(width: 12),
            const AmaxLogo(width: 64),
            const SizedBox(width: 16),
            ListenableBuilder(
              listenable: ws.views,
              builder: (context, _) => PopupMenuButton<int>(
                key: const Key('monitor-view'),
                tooltip: 'Show another view',
                onSelected: _pick,
                itemBuilder: (_) => [
                  for (final (i, v) in ws.views.views.indexed)
                    CheckedPopupMenuItem(
                      value: i,
                      checked: i == ws.views.selected,
                      child: Text(v.name),
                    ),
                ],
                child: Row(
                  children: [
                    const Icon(Icons.grid_view, size: 18),
                    const SizedBox(width: 8),
                    Text(
                      ws.views.current.name,
                      style: theme.textTheme.titleSmall,
                    ),
                    const Icon(Icons.arrow_drop_down),
                  ],
                ),
              ),
            ),
            const Spacer(),
            Text(
              'F11 for full screen',
              style: theme.textTheme.labelSmall?.copyWith(
                color: theme.colorScheme.onSurfaceVariant,
              ),
            ),
            IconButton(
              key: const Key('monitor-full'),
              tooltip: 'Full screen (F11; Esc to leave)',
              icon: const Icon(Icons.fullscreen),
              onPressed: _toggleFull,
            ),
            const SizedBox(width: 4),
          ],
        ),
      ),
    );
  }
}

/// The open view's tiles in an extra window, with map panels and instant
/// replay as in the main window. Replay opens the recording on its own
/// page here.
class MonitorWall extends StatelessWidget {
  const MonitorWall({
    super.key,
    required this.board,
    required this.views,
    required this.user,
    required this.actions,
    this.maps,
  });

  final Board board;
  final Views views;
  final User user;
  final VmsActions actions;
  final MapSource? maps;

  @override
  Widget build(BuildContext context) {
    final recordings = actions.recordings;
    return ViewGrid(
      board: board,
      views: views,
      user: user,
      actions: actions,
      maps: maps,
      onReplay: recordings == null
          ? null
          : (id) {
              final tile = board.tile(id);
              final stream = board.media.fullStream(id);
              if (tile == null || stream == null) return;
              recordings(
                context,
                tile.camera,
                stream,
                at: DateTime.now().subtract(const Duration(seconds: 30)),
              );
            },
    );
  }
}
