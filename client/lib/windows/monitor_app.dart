import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../screens/alarms.dart';
import '../screens/cameras.dart' show openCamera;
import '../screens/health.dart';
import '../screens/live.dart';
import '../screens/search.dart';
import '../state/board.dart';
import '../state/health.dart';
import '../state/sessions.dart';
import '../state/views.dart';
import '../ui/brand.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import '../workspace.dart';
import 'monitors.dart';

/// An extra window for another monitor: one saved view, full size, with
/// a slim bar to pick another view or go full screen. Or one page in place
/// of the view: Alarms, Search or System health.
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

  /// Whether it shows a page rather than a view's tiles.
  bool get _onPage => widget.args.page != WindowPage.view;

  String _title(Workspace ws) => _onPage
      ? '${AppBrand.name} · ${widget.args.page.title}'
      : '${AppBrand.name} · ${ws.views.current.name}';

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

  void _leaveFull() {
    if (_full) _toggleFull();
  }

  /// F11 goes full screen and back. With the cameras open, the tiles take
  /// the keys of the main window's full-screen wall: Z enlarges the
  /// selected tile, Esc puts it back before it leaves full screen, and
  /// Ctrl+Shift with an arrow swaps it with the next tile that way.
  Map<ShortcutActivator, VoidCallback> _keys(BuildContext context) {
    final ws = _ws;
    return {
      if (ws == null || _onPage)
        const SingleActivator(LogicalKeyboardKey.escape): _leaveFull
      else
        ...wallKeys(
          context,
          views: ws.views,
          board: ws.board,
          onEscape: _leaveFull,
        ),
      const SingleActivator(LogicalKeyboardKey.f11): _toggleFull,
    };
  }

  @override
  Widget build(BuildContext context) => ValueListenableBuilder(
    valueListenable: widget.theme,
    builder: (context, look, _) => MaterialApp(
      debugShowCheckedModeBanner: false,
      title: AppBrand.name,
      theme: buildTheme(Brightness.light),
      darkTheme: look.darkTheme(),
      themeMode: look.mode,
      // Under the app, so a swap's message with Undo has somewhere to go.
      home: Builder(
        builder: (inApp) => CallbackShortcuts(
          bindings: _keys(inApp),
          child: Focus(autofocus: true, child: _body(context)),
        ),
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
    if (_onPage) {
      final client = ws.home.client;
      return Scaffold(
        body: Column(
          children: [
            if (!_full) _bar(context, ws),
            Expanded(
              child: MonitorPageView(
                page: widget.args.page,
                board: ws.board,
                user: ws.home.user,
                actions: workspaceActions(ws),
                // Search looks through every server, as in the main window.
                bookmarks: ws.fleet ?? client,
                objects: ws.fleet ?? client,
                incidents: client,
                health: client,
                serverName: ws.fleet == null ? null : ws.home.entry.label,
              ),
            ),
          ],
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
            const AppLogo(height: 32),
            const SizedBox(width: 16),
            if (_onPage)
              Flexible(
                child: Text(
                  widget.args.page.title,
                  style: theme.textTheme.titleSmall,
                  overflow: TextOverflow.ellipsis,
                ),
              )
            else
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

/// A page shown in an extra window of its own: Alarms, Search or System
/// health, from the window's own connection, as in the main window.
/// Recordings open on their own page here, not in a Live tile.
class MonitorPageView extends StatefulWidget {
  const MonitorPageView({
    super.key,
    required this.page,
    required this.board,
    required this.user,
    required this.actions,
    this.bookmarks,
    this.objects,
    this.incidents,
    this.health,
    this.serverName,
  });

  final WindowPage page;
  final Board board;
  final User user;
  final VmsActions actions;

  /// What Search looks through; null leaves Search empty.
  final BookmarkSource? bookmarks;
  final ObjectSource? objects;

  /// Where operators add alarms and video to incidents.
  final IncidentSource? incidents;

  /// The home server's health, for operators and admins.
  final HealthSource? health;

  /// The home server's name, when the window shows several servers.
  final String? serverName;

  @override
  State<MonitorPageView> createState() => _MonitorPageViewState();
}

class _MonitorPageViewState extends State<MonitorPageView> {
  final _alarms = AlarmCommands();
  HealthWatch? _watch;

  @override
  void initState() {
    super.initState();
    final health = widget.health;
    if (widget.page == WindowPage.health &&
        health != null &&
        widget.user.canAcknowledge) {
      _watch = HealthWatch(health, widget.board);
    }
  }

  @override
  void dispose() {
    _watch?.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) =>
      ListenableBuilder(listenable: widget.board, builder: _page);

  Widget _page(BuildContext context, Widget? _) {
    final user = widget.user;
    final incidents = user.canAcknowledge ? widget.incidents : null;
    switch (widget.page) {
      case WindowPage.alarms:
        // With the queue's keys, as in the main window.
        return AlarmKeys(
          commands: _alarms,
          child: AlarmsPage(
            board: widget.board,
            user: user,
            actions: widget.actions,
            commands: _alarms,
            incidents: incidents,
          ),
        );
      case WindowPage.search:
        final bookmarks = widget.bookmarks;
        if (bookmarks == null) break;
        return SearchPage(
          board: widget.board,
          bookmarks: bookmarks,
          objects: widget.objects,
          data: widget.actions.buttons,
          canTeach: user.isAdmin,
          actions: widget.actions,
          incidents: incidents,
        );
      case WindowPage.health:
        final watch = _watch;
        if (watch == null) {
          return const EmptyState(
            icon: Icons.lock_outline,
            title: 'System health is for operators and admins',
            message: 'Ask an admin if you need to see it.',
          );
        }
        return HealthPage(
          watch: watch,
          serverName: widget.serverName,
          openCamera: (context, id) =>
              openCamera(context, widget.board, user, widget.actions, id),
        );
      case WindowPage.view:
        break;
    }
    return const EmptyState(
      icon: Icons.web_asset_off_outlined,
      title: 'Nothing to show here',
      message: 'Close this window and open it again from the main window.',
    );
  }
}
