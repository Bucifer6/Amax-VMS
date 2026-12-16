import '../video/live_engine.dart';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/disks.dart' show RecordingDiskSource;
import '../api/event_prefs.dart';
import '../api/fleet.dart' show isHomeId;
import '../api/logs.dart' show SiteLogSource;
import '../api/models.dart';
import '../state/board.dart';
import '../state/views.dart';
import '../ui/alarm_tile.dart' hide alarmTitle;
import '../ui/brand.dart';
import '../state/data_saver.dart';
import '../state/health.dart';
import '../state/overlays.dart';
import '../state/poll.dart';
import '../state/tile_fit.dart';
import '../ui/command_palette.dart';
import '../ui/keyboard.dart';
import '../ui/priority.dart';
import '../ui/theme.dart';
import '../ui/two_factor.dart';
import '../ui/verify_export.dart';
import '../ui/widgets.dart';
import 'alarms.dart';
import 'camera_settings.dart';
import 'cameras.dart';
import 'doors.dart';
import 'event_prefs.dart';
import 'focus.dart';
import 'health.dart';
import 'incidents.dart';
import 'live.dart';
import 'maps.dart';
import 'playback_controls.dart' show PlaybackStart;
import 'recording_disks.dart' show recordingDisksKnown;
import 'reports.dart';
import 'search.dart';
import 'site_health.dart' show SiteHealthIndicator;
import 'settings.dart';
import 'setup.dart' show DeviceServer;

/// The app once logged in: Live video, the Focus overview and Alarms, with
/// a side rail on wide screens and a bottom bar on phones.
class HomeShell extends StatefulWidget {
  const HomeShell({
    super.key,
    required this.board,
    required this.views,
    required this.user,
    required this.onLogout,
    required this.theme,
    this.actions = const VmsActions(),
    this.maps,
    this.bookmarks,
    this.objects,
    this.admin,
    this.onChangePassword,
    this.onEndOtherSessions,
    this.twoFactor,
    this.doors,
    this.exports,
    this.incidents,
    this.reports,
    this.health,
    this.otherHealth = const [],
    this.signedOutServers = const [],
    this.onServers,
    this.onNewWindow,
    this.serverName,
    this.logoutLabel = 'Log out',
    this.deviceServers = const [],
  });

  /// The other servers the user is signed in to as an admin, for the
  /// Devices tab's server choice.
  final List<DeviceServer> deviceServers;

  /// Opens the list of servers to sign in to more of them; null hides it.
  final VoidCallback? onServers;

  /// Opens the current view in a new window, for another monitor; null
  /// hides it (phones and tablets).
  final VoidCallback? onNewWindow;

  /// The server that Server settings change, named when the app shows
  /// several servers.
  final String? serverName;

  /// "Log out", or "Close" for one server opened on its own.
  final String logoutLabel;

  /// Checks exported clips; offered to operators and admins when set.
  final ExportSource? exports;

  /// Doors of access control systems; null hides the Doors page.
  final DoorSource? doors;

  /// The home server's incidents; null hides the Incidents page.
  final IncidentSource? incidents;

  /// The home server's alarm reports, offered to operators and admins;
  /// null hides them.
  final ReportSource? reports;

  /// The home server's system health, shown to operators and admins in
  /// the top bar and on its own page; null hides it.
  final HealthSource? health;

  /// The system health of the other servers the app shows, for those the
  /// user is an operator or admin of. With any, the top bar's health
  /// pill adds up every server ("2 servers · 1 warning"), checked every
  /// 30 seconds, and opens the Site servers list.
  final List<({String name, HealthSource source})> otherHealth;

  /// The names of the site's servers the app knows but is not signed in
  /// to. The health pill counts them ("3 servers · 1 signed out"), so a
  /// server left out of the sign-in is never missing from the total.
  final List<String> signedOutServers;

  /// Server settings; offered to admins when set.
  final AdminSource? admin;

  /// Changes the user's own password: (current, new), with the code from
  /// their authenticator app when they sign in with one.
  final Future<void> Function(
    String current,
    String newPassword, {
    String code,
  })?
  onChangePassword;

  /// Signs the user out on every other device and returns how many
  /// sessions ended; null hides it.
  final Future<int> Function()? onEndOtherSessions;

  /// The user's own two-factor sign-in; null hides it.
  final TwoFactorSource? twoFactor;

  /// Site maps; null hides the Maps page.
  final MapSource? maps;

  /// Bookmarks; null hides the Search page.
  final BookmarkSource? bookmarks;

  /// The footage search over people and vehicles; null hides it.
  final ObjectSource? objects;

  final Board board;
  final Views views;
  final User user;
  final VoidCallback onLogout;
  final ThemeChoice theme;
  final VmsActions actions;

  @override
  State<HomeShell> createState() => _HomeShellState();
}

enum _Page {
  live('Live', Icons.grid_view_outlined, Icons.grid_view),
  focus('Focus', Icons.radar_outlined, Icons.radar),
  alarms('Alarms', Icons.notifications_outlined, Icons.notifications),
  incidents('Incidents', Icons.folder_shared_outlined, Icons.folder_shared),
  search('Search', Icons.manage_search_outlined, Icons.manage_search),
  doors('Doors', Icons.door_front_door_outlined, Icons.door_front_door),
  maps('Maps', Icons.map_outlined, Icons.map);

  const _Page(this.title, this.icon, this.selectedIcon);
  final String title;
  final IconData icon, selectedIcon;
}

/// How the review's timeline starts (see [PlaybackStart]).
typedef _ReviewStart = ({Duration? span, DateTime? from, DateTime? to});

class _HomeShellState extends State<HomeShell> {
  _Page _current = _Page.live;
  ({int id, DateTime? at, int serial})? _review;
  int _serial = 0;

  /// What the review's timeline first shows (see [PlaybackStart]); null
  /// shows the whole day. Only the review's own player sees it, and it
  /// ends with the review, so a later Recordings from a tile starts
  /// afresh.
  _ReviewStart? _reviewStart;

  void _openReview(int id, DateTime? at, {_ReviewStart? start}) {
    setState(() {
      _current = _Page.live;
      _review = (id: id, at: at, serial: ++_serial);
      _reviewStart = start;
    });
  }

  /// Back to the live view grid from a review.
  void _endReview() {
    if (_review == null && _reviewStart == null) return;
    setState(() {
      _review = null;
      _reviewStart = null;
    });
  }

  /// Open in tile: [camera] in the selected Live tile, in Recordings
  /// mode, at exactly [at], with the timeline at a minute.
  void _openInTile(Camera camera, DateTime at) {
    // An alarm on its own page, over the shell in a window too narrow
    // for the queue beside it, closes so the tile shows.
    final route = _route;
    if (route != null && !route.isCurrent && route.isActive) {
      Navigator.of(context).popUntil((r) => r == route);
    }
    final views = widget.views;
    final cell = views.selectedCell;
    if (views.current.cells[cell] != camera.id) {
      views.place(cell, camera.id);
      // Placing moves on to the next empty tile: this one stays picked.
      views.selectCell(cell);
    }
    _openReview(
      camera.id,
      at,
      start: (span: const Duration(minutes: 1), from: null, to: null),
    );
  }

  VmsActions _desktopActions() {
    final source = widget.actions;
    if (source.reviewPlayer == null) return source;
    return VmsActions(
      video: source.video,
      // The start asked for (see [PlaybackStart]) reaches the review's
      // player only, not the tiles and lists around it.
      reviewPlayer: (camera, stream, at, onPosition) => PlaybackStart(
        span: _reviewStart?.span,
        from: _reviewStart?.from,
        to: _reviewStart?.to,
        child: source.reviewPlayer!(camera, stream, at, onPosition),
      ),
      recordedSpans: source.recordedSpans,
      ptz: source.ptz,
      editCamera: source.editCamera,
      snapshot: source.snapshot,
      buttons: source.buttons,
      recordTemplates: source.recordTemplates,
      webPage: source.webPage,
      removeCamera: source.removeCamera,
      addCamera: source.addCamera,
      clipPlayer: source.clipPlayer,
      exportClip: source.exportClip,
      savePicture: source.savePicture,
      openInTile: _openInTile,
      recordings: (context, camera, stream, {at}) {
        if (ModalRoute.of(context)?.isFirst == false &&
            source.recordings != null) {
          source.recordings!(context, camera, stream, at: at);
        } else {
          // A search result asks for its stretch on the timeline.
          final start = PlaybackStart.of(context);
          _openReview(
            camera.id,
            at?.subtract(const Duration(seconds: 10)),
            start: start == null
                ? null
                : (span: start.span, from: start.from, to: start.to),
          );
        }
      },
    );
  }

  List<_Page> get _pages => [
    _Page.live,
    _Page.focus,
    _Page.alarms,
    if (widget.incidents != null) _Page.incidents,
    if (widget.bookmarks != null) _Page.search,
    if (widget.doors != null) _Page.doors,
    if (widget.maps != null) _Page.maps,
  ];

  void _go(_Page p) {
    // The keyboard leaves whatever had it on the old page, such as the
    // camera search, which stays in place hidden under other pages.
    if (p != _current) _keys.requestFocus();
    setState(() => _current = p);
  }

  /// The keyboard: the app's shortcuts work while the shell, or anything
  /// in it, has it.
  final _keys = KeyFocusNode(debugLabel: 'App keys', skipTraversal: true);
  final _live = LiveCommands();
  final _alarms = AlarmCommands();
  final _incidents = IncidentCommands();

  /// Whether the last layout had room for the Live page's view grid.
  bool _wide = false;
  ModalRoute<Object?>? _route;

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _route = ModalRoute.of(context);
    // The servers' health is checked only while the shell shows, not
    // under a page opened over it (such as System health, which checks
    // itself).
    _sitePoll?.onScreen(TickerMode.valuesOf(context).enabled);
  }

  /// Takes the keyboard back when it falls out of the app, as when the
  /// alarm card that had it leaves the queue, so the keys keep working.
  /// Windows opened over the shell keep it.
  void _keepKeys() {
    if (!mounted || _keys.hasFocus) return;
    final route = _route;
    if (route != null && !route.isCurrent) return;
    final f = FocusManager.instance.primaryFocus;
    if (f == null || f is FocusScopeNode) _keys.requestFocus();
  }

  /// Whether the Live page's view grid shows, for the tile keys.
  bool get _onGrid =>
      _current == _Page.live &&
      _wide &&
      _review == null &&
      !_chrome.loading &&
      !_chrome.failed &&
      !_chrome.empty;

  /// The keys for the page that is open.
  Map<ShortcutActivator, Intent> get _shortcuts => {
    ...globalShortcuts,
    if (_current == _Page.live) ...liveShortcuts,
    if (_current == _Page.alarms) ...alarmShortcuts,
  };

  late final Map<Type, Action<Intent>> _keyActions = {
    PaletteIntent: KeyAction<PaletteIntent>((_) => _openPalette()),
    ShortcutsIntent: KeyAction<ShortcutsIntent>((_) => _showShortcuts()),
    PageIntent: KeyAction<PageIntent>(
      (i) => _go(_pages[i.index]),
      enabled: (i) => i.index < _pages.length,
    ),
    // Esc also puts an enlarged tile back.
    LeaveFieldIntent: KeyAction<LeaveFieldIntent>(
      (_) => isTyping() ? _keys.requestFocus() : widget.views.enlarge(null),
      enabled: (_) => isTyping() || _onGrid && widget.views.enlarged != null,
    ),
    MoveTileIntent: KeyAction<MoveTileIntent>((i) {
      final views = widget.views;
      views.selectCell(
        nextTile(views.current.layout.tiles, views.selectedCell, i.direction),
      );
    }, enabled: (_) => _onGrid),
    SelectTileIntent: KeyAction<SelectTileIntent>(
      (i) => widget.views.selectCell(i.index),
      enabled: (i) =>
          _onGrid && i.index < widget.views.current.layout.tiles.length,
    ),
    OpenTileIntent: KeyAction<OpenTileIntent>(
      (_) => _openTile(),
      enabled: (_) => _onGrid,
    ),
    EnlargeTileIntent: KeyAction<EnlargeTileIntent>(
      (_) => widget.views.toggleEnlarged(widget.views.selectedCell),
      enabled: (_) => _onGrid && widget.views.current.cells.length > 1,
    ),
    SwapTileIntent: KeyAction<SwapTileIntent>((i) {
      final views = widget.views;
      final from = views.selectedCell;
      final to = nextTile(views.current.layout.tiles, from, i.direction);
      swapTiles(context, views: views, board: widget.board, from: from, to: to);
    }, enabled: (_) => _onGrid),
    ClearTileIntent: KeyAction<ClearTileIntent>(
      (_) => takeOffTile(
        context,
        views: widget.views,
        board: widget.board,
        cell: widget.views.selectedCell,
      ),
      enabled: (_) => _onGrid,
    ),
    FullScreenIntent: KeyAction<FullScreenIntent>(
      (_) => _live.fullScreen(),
      enabled: (_) => _onGrid,
    ),
    LayoutIntent: KeyAction<LayoutIntent>(
      (i) => sayLayoutChange(
        context,
        widget.views,
        widget.views.setColumns(i.side),
      ),
      enabled: (_) => _onGrid,
    ),
    TileRecordingsIntent: KeyAction<TileRecordingsIntent>(
      (_) => _tileRecordings(),
      enabled: (_) => _onGrid,
    ),
    FindCameraIntent: KeyAction<FindCameraIntent>(
      (_) => _live.findCamera(),
      enabled: (_) => _current == _Page.live && !_chrome.empty,
    ),
    MoveAlarmIntent: KeyAction<MoveAlarmIntent>(
      (i) => _alarms.move(i.step),
      enabled: (_) => _current == _Page.alarms,
    ),
    AlarmIntent: KeyAction<AlarmIntent>(
      (i) => pressAlarmKey(context, _alarms, i.command),
      enabled: (_) => _current == _Page.alarms,
    ),
    TickAlarmIntent: KeyAction<TickAlarmIntent>(
      (_) => _alarms.tick(),
      enabled: (_) => _current == _Page.alarms && _alarms.canTick,
    ),
    OpenAlarmIntent: KeyAction<OpenAlarmIntent>(
      (_) => _alarms.open(),
      enabled: (_) => _current == _Page.alarms && _alarms.canOpen,
    ),
  };

  /// Says something short, in place of what was said before.
  void _say(String text) => ScaffoldMessenger.of(context)
    ..hideCurrentSnackBar()
    ..showSnackBar(SnackBar(content: Text(text)));

  /// The camera the selected tile shows, if it has one this app knows.
  int? get _tileCamera {
    final view = widget.views.current;
    final cell = widget.views.selectedCell;
    final id = view.alarms[cell]?.cameraId ?? view.cells[cell];
    return id != null && widget.board.tile(id) != null ? id : null;
  }

  String get _noCamera =>
      'Tile ${widget.views.selectedCell + 1} has no camera. Pick one from '
      'the camera list.';

  void _openTile() {
    final id = _tileCamera;
    if (id == null) return _say(_noCamera);
    openCamera(context, widget.board, widget.user, _desktopActions(), id);
  }

  void _tileRecordings() {
    final id = _tileCamera;
    if (id == null) return _say(_noCamera);
    final tile = widget.board.tile(id)!;
    final stream = widget.board.media.fullStream(id);
    final recordings = _desktopActions().recordings;
    if (stream == null || recordings == null) {
      return _say('Recordings of ${tile.name} can\'t be played here.');
    }
    recordings(context, tile.camera, stream);
  }

  void _showShortcuts() =>
      showShortcutsSheet(context, pages: [for (final p in _pages) p.title]);

  void _openPalette() => showCommandPalette(
    context,
    _commands(context),
    emptyNote: widget.board.loading
        ? 'Cameras and alarms are still loading.'
        : '',
  );

  /// Shows the view full screen, from any page.
  void _openWall() {
    _endReview();
    _go(_Page.live);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _live.fullScreen();
    });
  }

  /// Opens an alarm: beside the queue on the Alarms page, or on its own
  /// page in a narrow window.
  void _showAlarm(int id) {
    _alarms.show(id);
    _go(_Page.alarms);
  }

  /// Where operators add alarms, bookmarks and video to incidents; null
  /// for viewers, who can't.
  IncidentSource? get _addsToIncidents =>
      widget.user.canAcknowledge ? widget.incidents : null;

  /// Opens an incident: beside the list on the Incidents page, or on its
  /// own page in a narrow window.
  void _showIncident(int id) {
    if (widget.incidents == null) return;
    _incidents.show(id);
    _go(_Page.incidents);
  }

  /// Opens Edit layouts over the view grid, from any page.
  void _openLayouts() {
    _toGrid();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _live.editLayouts();
    });
  }

  /// Back to the live view grid, for a command that changes it.
  void _toGrid() {
    _endReview();
    _go(_Page.live);
  }

  /// Everything the command palette offers, by group, for this user and
  /// what is on screen. Cameras and alarms are only those the board holds,
  /// which are the ones the server lets this user see.
  List<PaletteCommand> _commands(BuildContext context) {
    final board = widget.board;
    final views = widget.views;
    final user = widget.user;
    final grid = _wide && !_chrome.empty;
    final dark = Theme.of(context).brightness == Brightness.dark;
    final alarm = _current == _Page.alarms ? _alarms.openAlarm : null;
    final ticked = _current == _Page.alarms ? _alarms.ticked : 0;
    return [
      for (final (i, p) in _pages.indexed)
        PaletteCommand(
          group: 'Pages',
          label: 'Go to ${p.title}',
          icon: p.icon,
          keys: i < pageKeyCount ? [pageKey, '${i + 1}'] : const [],
          keywords: 'open page',
          run: () => _go(p),
        ),
      if (ticked > 0)
        PaletteCommand(
          group: 'Actions',
          label: ticked == 1
              ? 'Acknowledge 1 ticked alarm'
              : 'Acknowledge $ticked ticked alarms',
          icon: Icons.done_all,
          keys: const ['A'],
          run: _alarms.acknowledgeTicked,
        ),
      if (alarm != null)
        for (final c in AlarmCommand.values)
          if (_alarms.title(c) case final title?)
            PaletteCommand(
              group: 'Actions',
              label: title,
              detail: alarmTitle(board, alarm),
              icon: switch (c) {
                AlarmCommand.acknowledge => Icons.done,
                AlarmCommand.resolve => Icons.verified_outlined,
                AlarmCommand.snooze => Icons.snooze,
                AlarmCommand.claim => Icons.front_hand_outlined,
                AlarmCommand.play => Icons.play_arrow,
              },
              keys: [c.key],
              keywords: 'alarm',
              run: () => pressAlarmKey(this.context, _alarms, c),
            ),
      if (grid)
        PaletteCommand(
          group: 'Actions',
          label: 'Toggle full screen',
          icon: Icons.fullscreen,
          keys: const ['F11'],
          keywords: 'video wall',
          run: _openWall,
        ),
      PaletteCommand(
        group: 'Actions',
        label: 'Switch theme',
        detail: dark ? 'To the light theme' : 'To the dark theme',
        icon: dark ? Icons.light_mode_outlined : Icons.dark_mode_outlined,
        keywords: 'light dark colours colors',
        run: () => widget.theme.set(dark ? ThemeLook.light : ThemeLook.dark),
      ),
      PaletteCommand(
        group: 'Actions',
        label: 'Use the control room theme',
        detail: 'Dark greys for a dimmed room',
        icon: Icons.nightlight_outlined,
        keywords: 'theme dark night colours colors isa',
        run: () => widget.theme.set(ThemeLook.controlRoom),
      ),
      PaletteCommand(
        group: 'Actions',
        label: 'Show keyboard shortcuts',
        icon: Icons.keyboard_outlined,
        keys: const ['?'],
        keywords: 'keys help',
        run: _showShortcuts,
      ),
      PaletteCommand(
        group: 'Actions',
        label: 'Refresh',
        icon: Icons.refresh,
        keywords: 'reload cameras alarms',
        run: board.refresh,
      ),
      PaletteCommand(
        group: 'Actions',
        label: 'Choose the events I see',
        icon: Icons.tune,
        keywords: 'notifications priority sounds',
        run: () => openEventPrefs(this.context, board),
      ),
      if (user.canAcknowledge && widget.exports != null)
        PaletteCommand(
          group: 'Actions',
          label: 'Check an exported clip',
          icon: Icons.verified_user_outlined,
          keywords: 'export verify hash evidence',
          run: () => showDialog<void>(
            context: this.context,
            builder: (_) => VerifyExportDialog(source: widget.exports!),
          ),
        ),
      if (_addsToIncidents != null)
        PaletteCommand(
          group: 'Actions',
          label: 'New incident',
          icon: Icons.create_new_folder_outlined,
          keywords: 'incident case investigation open',
          run: () {
            _incidents.create();
            _go(_Page.incidents);
          },
        ),
      if (_canReport)
        PaletteCommand(
          group: 'Actions',
          label: 'Open reports',
          icon: Icons.insights_outlined,
          keywords: 'report kpi statistics false alarm rate response csv',
          run: () => _openReports(this.context),
        ),
      if (_health != null)
        PaletteCommand(
          group: 'Actions',
          label: 'Open system health',
          icon: Icons.monitor_heart_outlined,
          keywords: 'status problems offline storage disk certificate backup',
          run: () => _openHealth(this.context),
        ),
      if (_canAudit)
        PaletteCommand(
          group: 'Actions',
          label: 'Open audit log',
          icon: Icons.receipt_long_outlined,
          keywords: 'who signed in changed watched exported history security',
          run: () => _openSettings(this.context, tab: SettingsTab.audit),
        ),
      if (user.isAdmin && widget.admin is SiteLogSource)
        PaletteCommand(
          group: 'Actions',
          label: 'Open site logs',
          icon: Icons.list_alt_outlined,
          keywords: 'logs events offline recording disk errors warnings',
          run: () => _openSettings(this.context, tab: SettingsTab.logs),
        ),
      if (user.isAdmin &&
          widget.admin is RecordingDiskSource &&
          recordingDisksKnown(widget.admin as RecordingDiskSource) != false)
        PaletteCommand(
          group: 'Actions',
          label: 'Open recording disks',
          icon: Icons.storage,
          keywords: 'disk storage drive volume full add',
          run: () => _openSettings(this.context, tab: SettingsTab.storage),
        ),
      if (user.isAdmin && widget.admin != null)
        PaletteCommand(
          group: 'Actions',
          label: 'Open server settings',
          icon: Icons.settings_outlined,
          keywords: 'admin users rules alarm handling audit',
          run: () => _openSettings(this.context),
        ),
      if (user.isAdmin && widget.actions.addCamera != null)
        PaletteCommand(
          group: 'Actions',
          label: 'Add camera',
          icon: Icons.add,
          keywords: 'new',
          run: () => widget.actions.addCamera!(this.context),
        ),
      if (widget.onNewWindow != null)
        PaletteCommand(
          group: 'Actions',
          label: 'Open view in new window',
          icon: Icons.open_in_new,
          keywords: 'monitor screen',
          run: widget.onNewWindow!,
        ),
      if (widget.onChangePassword != null)
        PaletteCommand(
          group: 'Actions',
          label: 'Change my password',
          icon: Icons.password,
          keywords: 'account',
          run: () => _changePassword(this.context),
        ),
      for (final a in board.alarms.take(8))
        PaletteCommand(
          group: 'Recent alarms',
          label: alarmTitle(board, a),
          detail:
              '${priorityLabel(a.priority)} · ${a.state.label} · '
              '${formatWhen(context, a.started)}',
          icon: alarmKindIcon(a.kind),
          keywords: 'alarm ${a.kind}',
          run: () => _showAlarm(a.id),
        ),
      if (grid)
        for (final (i, v) in views.views.indexed)
          PaletteCommand(
            group: 'Views',
            label: 'Switch to view ${v.name}',
            detail: i == views.selected
                ? 'Open now'
                : '${v.cells.length} ${v.cells.length == 1 ? 'tile' : 'tiles'}',
            icon: Icons.dashboard_outlined,
            keywords: 'layout wall',
            run: () {
              views.select(i);
              _toGrid();
            },
          ),
      if (grid)
        PaletteCommand(
          group: 'Views',
          label: 'Edit layouts',
          detail: 'The layouts the layout button offers',
          icon: Icons.dashboard_customize_outlined,
          keywords: 'layout grid tiles join split merge columns rows',
          run: _openLayouts,
        ),
      for (final t in board.tiles) ...[
        PaletteCommand(
          group: 'Cameras',
          label: 'Open camera ${t.name}',
          detail: [
            if (t.camera.group.isNotEmpty)
              t.camera.group.split('/').join(' \u203A '),
            if (t.online == false) 'Offline',
          ].join(' · '),
          icon: Icons.videocam_outlined,
          keywords: '${t.camera.manufacturer} ${t.camera.model}',
          run: () => openCamera(
            this.context,
            board,
            user,
            grid ? _desktopActions() : widget.actions,
            t.camera.id,
          ),
        ),
        if (grid)
          PaletteCommand(
            group: 'Cameras',
            label: 'Show ${t.name} in selected tile',
            detail: 'Tile ${views.selectedCell + 1} of ${views.current.name}',
            icon: Icons.input,
            keywords: 'place put',
            run: () {
              views.place(views.selectedCell, t.camera.id);
              _toGrid();
            },
          ),
      ],
    ];
  }

  int _popupSeen = 0;
  Route<void>? _popupRoute;

  @override
  void initState() {
    super.initState();
    _popupSeen = widget.board.popupVersion;
    _noticeSeen = widget.board.noticeVersion;
    _alertSeen = widget.board.alertVersion;
    _alarmPopupSeen = widget.board.alarmPopupVersion;
    _forwardSeen = widget.board.forwardedVersion;
    _incidentSeen = widget.board.incidentsVersion;
    _chrome = _chromeOf(widget.board);
    widget.board.addListener(_onBoard);
    FocusManager.instance.addListener(_keepKeys);
    final health = widget.health;
    if (health != null && widget.user.canAcknowledge) {
      _health = HealthWatch(health, widget.board)..refresh();
    }
    _others = [
      for (final o in widget.otherHealth)
        HealthWatch(o.source, widget.board)..refresh(),
    ];
    if (_others.isNotEmpty) {
      _sitePoll = PollWhileSeen(const Duration(seconds: 30), () {
        _health?.refresh();
        for (final w in _others) {
          w.refresh();
        }
      });
    }
  }

  /// The other servers' health, for the top bar's total; empty with one
  /// server.
  List<HealthWatch> _others = const [];

  /// Checks every server again every 30 seconds while the app is in front
  /// and the shell shows; null with one server.
  PollWhileSeen? _sitePoll;

  /// The home server's health, for operators and admins; null for viewers
  /// and when it isn't offered.
  HealthWatch? _health;

  /// What the bars and page switch show from the board. The shell builds
  /// again only when this changes, not with every live event: each page
  /// follows the board itself.
  late ({bool loading, bool failed, bool empty, int waiting, bool live})
  _chrome;

  static ({bool loading, bool failed, bool empty, int waiting, bool live})
  _chromeOf(Board b) => (
    loading: b.loading,
    failed: b.error != null && b.tiles.isEmpty,
    empty: b.tiles.isEmpty,
    waiting: b.shownWaiting.length,
    live: b.live,
  );

  int _alarmPopupSeen = 0;
  Route<void>? _alarmPopupRoute;

  /// Brings up the window a rule's alarm asked for, in place of the one
  /// brought up before.
  void _onAlarmPopup() {
    final board = widget.board;
    if (board.alarmPopupVersion == _alarmPopupSeen || !mounted) return;
    _alarmPopupSeen = board.alarmPopupVersion;
    final p = board.alarmPopup;
    if (p == null) return;
    final cam = p.alarm.cameraId;
    final shown = cam != 0 && board.tile(cam) != null;
    final video = widget.actions.video;
    final route = DialogRoute<void>(
      context: context,
      barrierDismissible: false,
      builder: (context) => AlarmPopupDialog(
        board: board,
        popup: p,
        canAcknowledge: widget.user.canAcknowledge,
        video: !shown || video == null
            ? null
            : LayoutBuilder(
                builder: (context, box) {
                  final stream = board.media.liveFor(
                    cam,
                    box.maxWidth * MediaQuery.devicePixelRatioOf(context),
                  );
                  if (stream == null) return const SizedBox.shrink();
                  return KeyedSubtree(
                    key: ValueKey(stream.path),
                    child: video(context, stream, false),
                  );
                },
              ),
        onView: shown ? () => _showCamera(cam, '') : null,
      ),
    );
    final nav = Navigator.of(context);
    final old = _alarmPopupRoute;
    _alarmPopupRoute = route;
    if (old != null && old.isActive) {
      nav.replace(oldRoute: old, newRoute: route);
    } else {
      nav.push(route);
    }
  }

  int _alertSeen = 0;
  DateTime _lastSound = DateTime.fromMillisecondsSinceEpoch(0);

  /// Sounds, or brings up, an event the user chose to hear about. Sounds
  /// are at most one every three seconds, so a burst stays bearable.
  void _onAlert() {
    final board = widget.board;
    if (board.alertVersion == _alertSeen || !mounted) return;
    _alertSeen = board.alertVersion;
    final a = board.alert;
    if (a == null || !a.level.audible) return;
    final now = DateTime.now();
    if (now.difference(_lastSound) > const Duration(seconds: 3)) {
      _lastSound = now;
      SystemSound.play(SystemSoundType.alert);
    }
    final where = a.cameraId == 0
        ? alarmSourceLabel(a.source)
        : board.tile(a.cameraId)?.name ?? 'Camera ${a.cameraId}';
    final waited = a.waited;
    final text = [
      eventKindName(a.kind),
      if (where.isNotEmpty) where,
      if (waited != null) 'not acknowledged after ${formatWait(waited)}',
    ].join(' · ');
    if (a.level == EventLevel.popup &&
        a.cameraId != 0 &&
        board.tile(a.cameraId) != null) {
      _showCamera(a.cameraId, text);
      return;
    }
    final messenger = ScaffoldMessenger.of(context);
    messenger.hideCurrentSnackBar();
    messenger.showSnackBar(
      SnackBar(
        content: Text(text),
        duration: const Duration(seconds: 10),
        showCloseIcon: true,
        action: SnackBarAction(
          label: a.cameraId != 0 && board.tile(a.cameraId) != null
              ? 'View'
              : 'Alarms',
          onPressed: () => a.cameraId != 0 && board.tile(a.cameraId) != null
              ? _showCamera(a.cameraId, '')
              : _go(_Page.alarms),
        ),
      ),
    );
  }

  int _forwardSeen = 0;

  /// Tells the user when someone forwards an alarm to them, with a button
  /// that opens it.
  void _onForward() {
    final board = widget.board;
    if (board.forwardedVersion == _forwardSeen || !mounted) return;
    _forwardSeen = board.forwardedVersion;
    final f = board.forwarded;
    if (f == null || !f.isFor(widget.user.username)) return;
    final messenger = ScaffoldMessenger.of(context);
    messenger.hideCurrentSnackBar();
    messenger.showSnackBar(
      SnackBar(
        content: Text(
          '${f.by.isEmpty ? 'Someone' : f.by} forwarded an alarm to you',
        ),
        duration: const Duration(seconds: 20),
        showCloseIcon: true,
        action: SnackBarAction(
          label: 'Open',
          onPressed: () => openAlarm(
            context,
            board: board,
            user: widget.user,
            actions: widget.actions,
            alarmId: f.alarmId,
            incidents: _addsToIncidents,
            openIncident: _showIncident,
          ),
        ),
      ),
    );
  }

  int _incidentSeen = 0;

  /// Tells the user when someone else makes them the owner of an
  /// incident, with a button that opens it.
  void _onIncident() {
    final board = widget.board;
    if (board.incidentsVersion == _incidentSeen || !mounted) return;
    _incidentSeen = board.incidentsVersion;
    final n = board.incident;
    if (n == null || widget.incidents == null) return;
    if (n.deleted || !n.madeOwner(widget.user.username)) return;
    final by = n.by.isEmpty ? 'Someone' : n.by;
    final title = n.title.isEmpty ? '' : ': ${n.title}';
    ScaffoldMessenger.of(context)
      ..hideCurrentSnackBar()
      ..showSnackBar(
        SnackBar(
          content: Text(
            '$by made you the owner of incident #${n.incidentId}$title',
          ),
          duration: const Duration(seconds: 20),
          showCloseIcon: true,
          action: SnackBarAction(
            label: 'Open',
            onPressed: () => _showIncident(n.incidentId),
          ),
        ),
      );
  }

  int _noticeSeen = 0;

  /// Plays the alert sound or opens the saved view a rule asked for.
  void _onNotice() {
    final board = widget.board;
    if (board.noticeVersion == _noticeSeen || !mounted) return;
    _noticeSeen = board.noticeVersion;
    final n = board.notice;
    if (n == null) return;
    var text = n.message;
    if (n.sound) {
      SystemSound.play(SystemSoundType.alert);
    } else {
      final views = widget.views.views;
      final i = views.indexWhere(
        (v) => v.name.trim().toLowerCase() == n.view.trim().toLowerCase(),
      );
      if (i < 0) return; // this app has no view by that name
      widget.views.select(i);
      _go(_Page.live);
      text = 'Opened “${views[i].name}”${text.isEmpty ? '' : ' · $text'}';
    }
    if (text.isNotEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text(text),
          duration: const Duration(seconds: 15),
          showCloseIcon: true,
        ),
      );
    }
  }

  @override
  void didUpdateWidget(HomeShell old) {
    super.didUpdateWidget(old);
    if (old.board != widget.board) {
      old.board.removeListener(_onBoard);
      widget.board.addListener(_onBoard);
      _popupSeen = widget.board.popupVersion;
      _noticeSeen = widget.board.noticeVersion;
      _alertSeen = widget.board.alertVersion;
      _alarmPopupSeen = widget.board.alarmPopupVersion;
      _forwardSeen = widget.board.forwardedVersion;
      _incidentSeen = widget.board.incidentsVersion;
      _chrome = _chromeOf(widget.board);
    }
  }

  @override
  void dispose() {
    widget.board.removeListener(_onBoard);
    FocusManager.instance.removeListener(_keepKeys);
    _health?.dispose();
    _sitePoll?.dispose();
    for (final w in _others) {
      w.dispose();
    }
    _keys.dispose();
    _shortcutManager.dispose();
    super.dispose();
  }

  /// Opens the camera a rule asked to show, in place of the one a rule
  /// opened before, with the rule's message.
  void _onBoard() {
    final chrome = _chromeOf(widget.board);
    if (chrome != _chrome && mounted) setState(() => _chrome = chrome);
    _onNotice();
    _onAlert();
    _onAlarmPopup();
    _onForward();
    _onIncident();
    final board = widget.board;
    if (board.popupVersion == _popupSeen || !mounted) return;
    _popupSeen = board.popupVersion;
    final p = board.popup;
    if (p == null || board.tile(p.cameraId) == null) return;
    _showCamera(p.cameraId, p.message);
  }

  /// Brings a camera up full size, in place of one brought up before.
  void _showCamera(int cameraId, String message) {
    final board = widget.board;
    final nav = Navigator.of(context);
    final route = MaterialPageRoute<void>(
      builder: (_) => CameraPage(
        board: board,
        user: widget.user,
        cameraId: cameraId,
        actions: widget.actions,
      ),
    );
    final old = _popupRoute;
    _popupRoute = route;
    if (old != null && old.isActive) {
      nav.replace(oldRoute: old, newRoute: route);
    } else {
      nav.push(route);
    }
    if (message.isNotEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text(message),
          duration: const Duration(seconds: 20),
          showCloseIcon: true,
        ),
      );
    }
  }

  /// The most places a phone's bottom bar has. With more pages, its last
  /// place is a More button that lists the rest.
  static const _barPlaces = 5;

  /// The pages in a phone's bottom bar, and those under More. When they
  /// don't all fit, Incidents goes after Search, so it is the one that
  /// moves under More and Search keeps its place.
  (List<_Page>, List<_Page>) _phoneBar(List<_Page> pages) {
    if (pages.length <= _barPlaces) return (pages, const []);
    final order = [
      for (final p in pages)
        if (p != _Page.incidents) p,
    ];
    if (pages.contains(_Page.incidents)) {
      final search = order.indexOf(_Page.search);
      final at = search < 0 ? order.indexOf(_Page.alarms) + 1 : search + 1;
      order.insert(at, _Page.incidents);
    }
    return (order.sublist(0, _barPlaces - 1), order.sublist(_barPlaces - 1));
  }

  /// Lists the pages that don't fit in a phone's bottom bar.
  Future<void> _openMore(BuildContext context, List<_Page> more) async {
    final picked = await showModalBottomSheet<_Page>(
      context: context,
      showDragHandle: true,
      builder: (context) => SafeArea(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            for (final p in more)
              ListTile(
                leading: Icon(p == _current ? p.selectedIcon : p.icon),
                title: Text(p.title),
                selected: p == _current,
                onTap: () => Navigator.pop(context, p),
              ),
          ],
        ),
      ),
    );
    if (picked != null && mounted) _go(picked);
  }

  Widget _icon(_Page p, bool selected, String? badge) {
    final icon = Icon(selected ? p.selectedIcon : p.icon);
    if (p != _Page.alarms) return icon;
    return Badge(
      isLabelVisible: badge != null,
      label: Text(badge ?? ''),
      child: icon,
    );
  }

  /// Maps the keys to their intents, through the shell's own focus node.
  final _shortcutManager = KeyMap();

  @override
  Widget build(BuildContext context) {
    _shortcutManager.shortcuts = _shortcuts;
    return Actions(
      actions: _keyActions,
      // It only holds the keyboard for the shortcuts: screen readers see
      // the pages, not it.
      child: Focus(
        focusNode: _keys,
        autofocus: true,
        includeSemantics: false,
        onKeyEvent: _shortcutManager.onKeyEvent,
        child: _layout(),
      ),
    );
  }

  Widget _layout() {
    return Builder(
      builder: (context) => LayoutBuilder(
        builder: (context, box) {
          final rail = box.maxWidth >= 600;
          final wide = box.maxWidth >= 900;
          _wide = wide;
          final waiting = _chrome.waiting;
          final badge = waiting == 0 ? null : '$waiting';
          final pages = _pages;
          if (!pages.contains(_current)) _current = _Page.live;
          final body = _body(wide);
          final appBar = AppBar(
            toolbarHeight: 64,
            leadingWidth: rail ? null : 76,
            leading: rail
                ? null
                : const Padding(
                    padding: EdgeInsets.only(left: 12),
                    child: Center(child: AmaxLogo(width: 60)),
                  ),
            title: Text(_current.title),
            actions: [
              ..._barActions(context, waiting, rail),
              const SizedBox(width: 12),
            ],
          );
          final fab =
              _current == _Page.live &&
                  !wide &&
                  widget.user.isAdmin &&
                  widget.actions.addCamera != null
              ? FloatingActionButton.extended(
                  onPressed: () => widget.actions.addCamera!(context),
                  icon: const Icon(Icons.add),
                  label: const Text('Add camera'),
                )
              : null;
          if (rail) {
            // One slim bar across the top: logo, pages, then status and
            // account, so the whole width below is left for video.
            return Scaffold(
              appBar: AppBar(
                toolbarHeight: 52,
                titleSpacing: 0,
                automaticallyImplyLeading: false,
                title: Row(
                  children: [
                    const Padding(
                      padding: EdgeInsets.symmetric(horizontal: 14),
                      child: AmaxLogo(width: 56),
                    ),
                    Expanded(
                      child: SingleChildScrollView(
                        scrollDirection: Axis.horizontal,
                        child: Row(
                          children: [
                            for (final p in pages)
                              _TopTab(
                                label: p.title,
                                icon: _icon(p, p == _current, badge),
                                selected: p == _current,
                                compact: !wide,
                                onTap: () => _go(p),
                              ),
                          ],
                        ),
                      ),
                    ),
                  ],
                ),
                actions: [
                  ..._barActions(context, waiting, wide),
                  if (widget.user.isAdmin && widget.admin != null)
                    IconButton(
                      tooltip: 'Server settings',
                      icon: const Icon(Icons.settings_outlined),
                      onPressed: () => _openSettings(context),
                    ),
                  const SizedBox(width: 8),
                ],
              ),
              body: body,
              floatingActionButton: fab,
            );
          }
          final (bar, more) = _phoneBar(pages);
          final inMore = more.contains(_current);
          return Scaffold(
            appBar: appBar,
            body: body,
            bottomNavigationBar: NavigationBar(
              selectedIndex: inMore ? bar.length : bar.indexOf(_current),
              onDestinationSelected: (i) =>
                  i < bar.length ? _go(bar[i]) : _openMore(context, more),
              destinations: [
                for (final p in bar)
                  NavigationDestination(
                    icon: _icon(p, false, badge),
                    selectedIcon: _icon(p, true, badge),
                    label: p.title,
                  ),
                if (more.isNotEmpty)
                  NavigationDestination(
                    icon: const Icon(Icons.more_horiz),
                    label: 'More',
                    tooltip: 'More pages',
                  ),
              ],
            ),
            floatingActionButton: fab,
          );
        },
      ),
    );
  }

  Widget _body(bool wide) {
    final board = widget.board;
    if (_chrome.loading) {
      return const Center(child: CircularProgressIndicator());
    }
    if (_chrome.failed) {
      return EmptyState(
        icon: Icons.cloud_off,
        title: 'Cannot load cameras',
        message: board.error,
        action: OutlinedButton(
          onPressed: board.refresh,
          child: const Text('Try again'),
        ),
      );
    }
    if ((_current == _Page.live || _current == _Page.focus) && _chrome.empty) {
      return EmptyState(
        icon: Icons.videocam_outlined,
        title: 'No cameras yet',
        action: wide && widget.user.isAdmin && widget.actions.addCamera != null
            ? FilledButton.icon(
                onPressed: () => widget.actions.addCamera!(context),
                icon: const Icon(Icons.add),
                label: const Text('Add camera'),
              )
            : null,
        message: widget.user.isAdmin
            ? 'Add the cameras on this network to start watching and '
                  'recording them.'
            : 'An admin adds cameras on the server. They appear here as '
                  'soon as they are added.',
      );
    }
    final actions = wide ? _desktopActions() : widget.actions;
    final onLive = _current == _Page.live;
    // The Live page stays in place while another page shows, so its
    // camera list, scroll position and tours are still there on return.
    // Hidden, its tickers stop, and live video pauses after a moment.
    // Hidden, nothing in it can have the keyboard either, so its keys
    // and search box can't take typing meant for the page in front.
    final live = ExcludeFocus(
      excluding: !onLive,
      child: Offstage(
        offstage: !onLive,
        child: TickerMode(
          enabled: onLive,
          child: LivePage(
            key: _livePage,
            commands: _live,
            review: wide ? _review : null,
            openReview: _openReview,
            openAlarms: () => _go(_Page.alarms),
            returnLive: _endReview,
            onAddCamera: widget.user.isAdmin ? widget.actions.addCamera : null,
            board: board,
            views: widget.views,
            user: widget.user,
            actions: actions,
            wide: wide,
            maps: widget.maps,
          ),
        ),
      ),
    );
    if (onLive) return Stack(fit: StackFit.expand, children: [live]);
    return Stack(
      fit: StackFit.expand,
      children: [
        live,
        ListenableBuilder(
          listenable: board,
          builder: (context, _) => _page(board, wide, actions),
        ),
      ],
    );
  }

  final _livePage = GlobalKey(debugLabel: 'Live page');

  /// Pages other than Live, built again with each change on the board.
  Widget _page(Board board, bool wide, VmsActions actions) {
    return switch (_current) {
      _Page.live => const SizedBox.shrink(),
      _Page.focus => FocusPage(
        board: board,
        user: widget.user,
        actions: actions,
        wide: wide,
      ),
      _Page.alarms => AlarmsPage(
        board: board,
        user: widget.user,
        actions: actions,
        commands: _alarms,
        incidents: _addsToIncidents,
        openIncident: _showIncident,
        openReports: _canReport ? () => _openReports(context) : null,
      ),
      _Page.incidents => IncidentsPage(
        board: board,
        user: widget.user,
        source: widget.incidents!,
        actions: actions,
        wide: wide,
        commands: _incidents,
      ),
      _Page.search => SearchPage(
        board: board,
        bookmarks: widget.bookmarks!,
        objects: widget.objects,
        data: widget.actions.buttons,
        canTeach: widget.user.isAdmin,
        // As the Alarms page: results play in the Live page's tile on a
        // desktop.
        actions: actions,
        incidents: _addsToIncidents,
        openIncident: _showIncident,
      ),
      _Page.doors => DoorsPage(
        board: board,
        user: widget.user,
        source: widget.doors!,
        actions: widget.actions,
        wide: wide,
      ),
      _Page.maps => MapsPage(
        board: board,
        user: widget.user,
        source: widget.maps!,
        actions: actions,
      ),
    };
  }

  /// Whether the user signs in with a code, as changed here.
  late bool _twoFactorOn = widget.user.twoFactor;

  Future<void> _twoFactor(BuildContext context) async {
    final on = await showDialog<bool>(
      context: context,
      builder: (_) =>
          TwoFactorDialog(source: widget.twoFactor!, enabled: _twoFactorOn),
    );
    if (on == null || !context.mounted) return;
    setState(() => _twoFactorOn = on);
    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(
        content: Text(
          on
              ? 'Two-factor sign-in is on. Signing in now needs a code from your app.'
              : 'Two-factor sign-in is off.',
        ),
      ),
    );
  }

  Future<void> _chooseLiveEngine(BuildContext context) async {
    final choice = LiveEngineChoice.instance;
    final picked = await showDialog<LiveEngine>(
      context: context,
      builder: (context) => SimpleDialog(
        title: const Text('Live video on this device'),
        children: [
          RadioGroup<LiveEngine>(
            groupValue: choice.value,
            onChanged: (v) => Navigator.of(context).pop(v),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                for (final (engine, about) in [
                  (
                    LiveEngine.automatic,
                    'The media player on Windows. Elsewhere WebRTC, switching '
                        'to the media player if no picture shows.',
                  ),
                  (
                    LiveEngine.webrtc,
                    'Lowest delay. Needed for remote viewing through the relay.',
                  ),
                  (
                    LiveEngine.player,
                    'The player that plays recordings, over the server\'s '
                        'secure RTSP port (8322). Desktop apps on the site '
                        'network only.',
                  ),
                ])
                  RadioListTile<LiveEngine>(
                    value: engine,
                    title: Text(engine.label),
                    subtitle: Text(about),
                  ),
              ],
            ),
          ),
        ],
      ),
    );
    if (picked != null) await choice.set(picked);
  }

  /// How live tiles show the picture on this device. Each tile can still
  /// choose otherwise from its menu.
  Future<void> _chooseTileFit(BuildContext context) async {
    final picked = await showDialog<bool>(
      context: context,
      builder: (context) => SimpleDialog(
        title: const Text('Live tiles on this device'),
        children: [
          RadioGroup<bool>(
            groupValue: tileFit.value,
            onChanged: (v) => Navigator.of(context).pop(v),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                for (final (fill, about) in const [
                  (
                    false,
                    'Nothing is cut off. Pictures that don\'t match the '
                        'tile\'s shape have black bars.',
                  ),
                  (
                    true,
                    'No black bars. The edges of the picture that don\'t '
                        'fit are cut off.',
                  ),
                ])
                  RadioListTile<bool>(
                    value: fill,
                    title: Text(TileFit.label(fill)),
                    subtitle: Text(about),
                  ),
              ],
            ),
          ),
          const Padding(
            padding: EdgeInsets.fromLTRB(24, 4, 24, 0),
            child: Text(
              'A tile can choose otherwise from its menu. An enlarged tile '
              'always shows the whole picture.',
            ),
          ),
        ],
      ),
    );
    if (picked != null) await tileFit.set(picked);
  }

  Future<void> _changePassword(BuildContext context) async {
    final got = await showDialog<(String, String, String)>(
      context: context,
      builder: (_) => ChangePasswordDialog(twoFactor: _twoFactorOn),
    );
    if (got == null || !context.mounted) return;
    final messenger = ScaffoldMessenger.of(context);
    try {
      await widget.onChangePassword!(got.$1, got.$2, code: got.$3);
      messenger.showSnackBar(
        const SnackBar(content: Text('Password changed.')),
      );
    } catch (e) {
      // Two-factor sign-in was turned on elsewhere: ask for the code
      // next time.
      if (e is TwoFactorRequired && mounted) {
        setState(() => _twoFactorOn = true);
      }
      messenger.showSnackBar(
        SnackBar(
          content: Text(
            'Password not changed: ${e is ApiException ? e.message : e}',
          ),
        ),
      );
    }
  }

  /// Signs the user out on every other device, after asking.
  Future<void> _endOtherSessions(BuildContext context) async {
    final where = widget.serverName == null ? '' : ' on ${widget.serverName}';
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Sign out everywhere else?'),
        content: Text(
          'Every other app and device signed in as '
          '${widget.user.username}$where is signed out and must sign in '
          'again. This one stays signed in. Use it when you left the app '
          'signed in somewhere.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Sign out others'),
          ),
        ],
      ),
    );
    if (ok != true || !context.mounted) return;
    final messenger = ScaffoldMessenger.of(context);
    try {
      final n = await widget.onEndOtherSessions!();
      messenger.showSnackBar(
        SnackBar(
          content: Text(
            n == 0
                ? 'No other device was signed in.'
                : n == 1
                ? 'Signed out 1 other session.'
                : 'Signed out $n other sessions.',
          ),
        ),
      );
    } catch (e) {
      messenger.showSnackBar(
        SnackBar(
          content: Text(
            olderServer(e)
                ? 'This server is older than 0.19 and can’t sign out other '
                      'devices. Change your password instead: that signs '
                      'out everywhere else.'
                : 'Other devices are still signed in: ${errorText(e)}',
          ),
        ),
      );
    }
  }

  List<Widget> _barActions(BuildContext context, int waiting, bool roomy) {
    final colors = StateColors.read(context);
    final live = widget.board.live;
    return [
      if (waiting > 0 && _current != _Page.alarms && !roomy)
        IconButton(
          tooltip: '$waiting to acknowledge',
          onPressed: () => _go(_Page.alarms),
          icon: Badge(
            label: Text('$waiting'),
            child: Icon(Icons.notification_important, color: colors.alarm),
          ),
        ),
      if (waiting > 0 && _current != _Page.alarms && roomy)
        Padding(
          padding: const EdgeInsets.only(right: 8),
          child: FilledButton.tonalIcon(
            style: FilledButton.styleFrom(
              backgroundColor: statusTint(colors.alarm),
              foregroundColor: colors.alarm,
            ),
            onPressed: () => _go(_Page.alarms),
            icon: const Icon(Icons.notification_important),
            label: Text(
              waiting == 1
                  ? '1 alarm to acknowledge'
                  : '$waiting alarms to acknowledge',
            ),
          ),
        ),
      if (_others.isNotEmpty ||
          (_health != null && widget.signedOutServers.isNotEmpty))
        SiteHealthIndicator(
          watches: [?_health, ..._others],
          signedOut: widget.signedOutServers,
          compact: !roomy,
          onTap: widget.onServers ?? () => _openHealth(context),
        )
      else if (_health case final health?)
        HealthIndicator(
          watch: health,
          compact: !roomy,
          onTap: () => _openHealth(context),
        ),
      Tooltip(
        message: live ? 'Live updates on' : 'Reconnecting for live updates',
        child: _LiveChip(live: live, compact: !roomy),
      ),
      IconButton(
        tooltip: 'Refresh',
        icon: const Icon(Icons.refresh),
        onPressed: widget.board.refresh,
      ),
      ValueListenableBuilder(
        valueListenable: widget.theme,
        builder: (context, look, _) => PopupMenuButton<String>(
          tooltip: 'Account and settings',
          icon: _Avatar(name: widget.user.username),
          onSelected: (v) => switch (v) {
            'logout' => widget.onLogout(),
            'servers' => widget.onServers?.call(),
            'new-window' => widget.onNewWindow?.call(),
            'password' => _changePassword(context),
            'two-factor' => _twoFactor(context),
            'end-sessions' => _endOtherSessions(context),
            'verify' => showDialog<void>(
              context: context,
              builder: (_) => VerifyExportDialog(source: widget.exports!),
            ),
            'settings' => _openSettings(context),
            'reports' => _openReports(context),
            'health' => _openHealth(context),
            'events' => openEventPrefs(context, widget.board),
            'theme:system' => widget.theme.set(ThemeLook.system),
            'theme:light' => widget.theme.set(ThemeLook.light),
            'theme:dark' => widget.theme.set(ThemeLook.dark),
            'theme:controlRoom' => widget.theme.set(ThemeLook.controlRoom),
            'data-saver' => dataSaver.set(!dataSaver.value),
            'boxes' => OverlayPrefs.instance.setBoxes(
              !OverlayPrefs.instance.boxes,
            ),
            'live-engine' => _chooseLiveEngine(context),
            'tile-fit' => _chooseTileFit(context),
            'keys' => _showShortcuts(),
            _ => null,
          },
          itemBuilder: (_) => [
            PopupMenuItem(
              enabled: false,
              child: Text('${widget.user.username} (${widget.user.role})'),
            ),
            const PopupMenuDivider(),
            for (final l in ThemeLook.values)
              CheckedPopupMenuItem(
                value: 'theme:${l.name}',
                checked: look == l,
                child: Text(l.label),
              ),
            PopupMenuItem(
              value: 'live-engine',
              child: Text(
                'Live video: ${LiveEngineChoice.instance.value.label}',
              ),
            ),
            PopupMenuItem(
              value: 'tile-fit',
              child: Text('Live tiles: ${TileFit.label(tileFit.value)}'),
            ),
            const PopupMenuDivider(),
            CheckedPopupMenuItem(
              value: 'data-saver',
              checked: dataSaver.value,
              child: const Tooltip(
                message:
                    'Live video uses each camera\'s small stream, even full '
                    'screen: for mobile data or a slow connection.',
                child: Text('Save data'),
              ),
            ),
            CheckedPopupMenuItem(
              value: 'boxes',
              checked: OverlayPrefs.instance.boxes,
              child: const Tooltip(
                message:
                    'Outlines people, vehicles and movement the server\'s '
                    'analytics find, on live video. Each tile can still turn '
                    'its own on or off.',
                child: Text('Show analytics outlines'),
              ),
            ),
            const PopupMenuDivider(),
            const PopupMenuItem(value: 'events', child: Text('Events I see')),
            PopupMenuItem(
              value: 'keys',
              child: Row(
                children: [
                  const Expanded(child: Text('Keyboard shortcuts')),
                  KeyHint.of(const ['?']),
                ],
              ),
            ),
            if (_canReport)
              const PopupMenuItem(value: 'reports', child: Text('Reports')),
            if (_health != null)
              const PopupMenuItem(
                value: 'health',
                child: Text('System health'),
              ),
            if (widget.user.isAdmin && widget.admin != null)
              PopupMenuItem(
                value: 'settings',
                child: Text(
                  widget.serverName == null
                      ? 'Server settings'
                      : 'Server settings: ${widget.serverName}',
                ),
              ),
            if (widget.user.canAcknowledge && widget.exports != null)
              const PopupMenuItem(
                value: 'verify',
                child: Text('Check an exported clip'),
              ),
            if (widget.onChangePassword != null)
              const PopupMenuItem(
                value: 'password',
                child: Text('Change my password'),
              ),
            if (widget.twoFactor != null)
              PopupMenuItem(
                value: 'two-factor',
                child: Text(
                  'Two-factor sign-in: ${_twoFactorOn ? 'on' : 'off'}',
                ),
              ),
            if (widget.onEndOtherSessions != null)
              const PopupMenuItem(
                value: 'end-sessions',
                child: Text('Sign out everywhere else'),
              ),
            if (widget.onNewWindow != null)
              const PopupMenuItem(
                value: 'new-window',
                child: Tooltip(
                  message:
                      'Shows this view in its own window: drag it to another '
                      'monitor. Open windows come back where you left them.',
                  child: Text('Open view in new window'),
                ),
              ),
            if (widget.onServers != null)
              const PopupMenuItem(
                value: 'servers',
                child: Text('Site servers'),
              ),
            PopupMenuItem(value: 'logout', child: Text(widget.logoutLabel)),
          ],
        ),
      ),
    ];
  }

  /// Whether the user may see alarm reports: operators and admins.
  bool get _canReport => widget.user.canAcknowledge && widget.reports != null;

  /// Whether the audit log can be opened: it is in Server settings, for
  /// admins of a server that keeps one.
  bool get _canAudit => widget.user.isAdmin && widget.admin is AuditSource;

  /// Opens the alarm reports of the home server, over its cameras.
  void _openReports(BuildContext context) {
    if (!_canReport) return;
    Navigator.of(context).push(
      MaterialPageRoute<void>(
        builder: (_) => ReportsPage(
          source: widget.reports!,
          cameras: [
            for (final c in widget.board.cameras)
              if (isHomeId(c.id)) c,
          ],
          board: widget.board,
        ),
      ),
    );
  }

  /// Opens System health: the home server's problems and parts, with ways
  /// to cameras for everyone who may see it, and to integration, access
  /// and backup settings for admins.
  void _openHealth(BuildContext context) {
    final health = _health;
    if (health == null) return;
    final admin = widget.user.isAdmin ? widget.admin : null;
    final doors = widget.user.isAdmin ? widget.doors : null;
    Navigator.of(context).push(
      MaterialPageRoute<void>(
        builder: (_) => HealthPage(
          watch: health,
          serverName: widget.serverName,
          openCamera: (context, id) => openCamera(
            context,
            widget.board,
            widget.user,
            _desktopActions(),
            id,
          ),
          openIntegrations: admin == null
              ? null
              : (context) =>
                    _openSettings(context, tab: SettingsTab.integrations),
          openAccessSystems: doors == null
              ? null
              : (context) => showDialog<void>(
                  context: context,
                  builder: (_) => AccessSystemsDialog(source: doors),
                ),
          openBackup: admin is SetupSource
              ? (context) => _openSettings(context, tab: SettingsTab.backup)
              : null,
          openRecordingDisks:
              admin is RecordingDiskSource &&
                  recordingDisksKnown(admin as RecordingDiskSource) != false
              ? (context) => _openSettings(context, tab: SettingsTab.storage)
              : null,
        ),
      ),
    );
  }

  /// Server settings at the foot of the side menu, for admins.

  void _openSettings(
    BuildContext context, {
    SettingsTab tab = SettingsTab.setup,
  }) => Navigator.of(context).push(
    MaterialPageRoute<void>(
      builder: (_) => SettingsPage(
        initialTab: tab,
        source: widget.admin!,
        me: widget.user,
        board: widget.board,
        cameras: widget.board.cameras,
        ptz: widget.admin is PtzSource ? widget.admin! as PtzSource : null,
        setup: widget.admin is SetupSource
            ? widget.admin! as SetupSource
            : null,
        online: (id) => widget.board.tile(id)?.online,
        onCameraSettings: (context, c) => openCameraSettings(
          context,
          board: widget.board,
          actions: widget.actions,
          cameraId: c.id,
        ),
        openRecording: _openRecordingAt,
        serverName: widget.serverName ?? '',
        deviceServers: widget.deviceServers,
      ),
    ),
  );

  /// Plays [camera]'s recording a few seconds before [at], or says why it
  /// can't.
  void _openRecordingAt(BuildContext context, Camera camera, DateTime at) {
    final open = widget.actions.recordings;
    final stream = widget.board.media.fullStream(camera.id);
    if (open == null || stream == null) {
      ScaffoldMessenger.maybeOf(context)?.showSnackBar(
        SnackBar(
          content: Text('Recordings of ${camera.name} can\'t be played here.'),
        ),
      );
      return;
    }
    open(context, camera, stream, at: at.subtract(const Duration(seconds: 5)));
  }
}

/// A page link in the top bar: icon and label, underlined in gold when
/// open.
class _TopTab extends StatelessWidget {
  const _TopTab({
    required this.label,
    required this.icon,
    required this.selected,
    required this.onTap,
    this.compact = false,
  });

  final String label;
  final Widget icon;
  final bool selected, compact;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final color = selected
        ? theme.colorScheme.primary
        : theme.colorScheme.onSurfaceVariant;
    return Tooltip(
      message: compact ? label : '',
      child: Semantics(
        button: true,
        selected: selected,
        label: label,
        excludeSemantics: true,
        child: InkWell(
          onTap: onTap,
          child: Container(
            height: 52,
            padding: const EdgeInsets.symmetric(horizontal: 12),
            decoration: BoxDecoration(
              border: Border(
                bottom: BorderSide(
                  width: 2,
                  color: selected
                      ? theme.colorScheme.primary
                      : Colors.transparent,
                ),
              ),
            ),
            child: Row(
              children: [
                IconTheme.merge(
                  data: IconThemeData(color: color, size: 20),
                  child: icon,
                ),
                if (!compact) ...[
                  const SizedBox(width: 8),
                  Text(
                    label,
                    style: theme.textTheme.labelLarge?.copyWith(
                      color: color,
                      fontWeight: selected ? FontWeight.w700 : FontWeight.w500,
                    ),
                  ),
                ],
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// Whether live updates are flowing, as a small pill with a dot.
class _LiveChip extends StatelessWidget {
  const _LiveChip({required this.live, this.compact = false});

  final bool live;
  final bool compact;

  @override
  Widget build(BuildContext context) {
    final colors = StateColors.read(context);
    final color = live ? colors.normal : colors.offline;
    return Container(
      margin: const EdgeInsets.symmetric(horizontal: 6),
      padding: EdgeInsets.symmetric(horizontal: compact ? 8 : 12, vertical: 6),
      decoration: BoxDecoration(
        color: statusTint(color),
        borderRadius: BorderRadius.circular(Corners.pill),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Icon(
            live ? Icons.sensors : Icons.sensors_off,
            size: 16,
            color: color,
          ),
          if (!compact) ...[
            const SizedBox(width: 6),
            Text(
              live ? 'Live' : 'Reconnecting',
              style: Theme.of(context).textTheme.labelLarge
                  ?.copyWith(color: color, fontWeight: FontWeight.bold),
            ),
          ],
        ],
      ),
    );
  }
}

/// The signed-in user's initial in an Amax navy circle.
class _Avatar extends StatelessWidget {
  const _Avatar({required this.name});

  final String name;

  @override
  Widget build(BuildContext context) => CircleAvatar(
    radius: 16,
    backgroundColor: AmaxBrand.navy,
    foregroundColor: Colors.white,
    child: Text(
      name.isEmpty ? '?' : name.characters.first.toUpperCase(),
      style: const TextStyle(
        fontFamily: AmaxBrand.font,
        fontWeight: FontWeight.w700,
        fontSize: 14,
      ),
    ),
  );
}
