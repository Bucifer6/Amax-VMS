import '../video/live_engine.dart';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/event_prefs.dart';
import '../api/models.dart';
import '../state/board.dart';
import '../state/views.dart';
import '../ui/alarm_tile.dart';
import '../ui/brand.dart';
import '../state/data_saver.dart';
import '../state/overlays.dart';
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
import 'live.dart';
import 'maps.dart';
import 'search.dart';
import 'settings.dart';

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
    this.twoFactor,
    this.doors,
    this.exports,
    this.onServers,
    this.onNewWindow,
    this.serverName,
    this.logoutLabel = 'Log out',
  });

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

  /// Server settings; offered to admins when set.
  final AdminSource? admin;

  /// Changes the user's own password: (current, new).
  final Future<void> Function(String current, String newPassword)?
  onChangePassword;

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
  search('Search', Icons.manage_search_outlined, Icons.manage_search),
  doors('Doors', Icons.door_front_door_outlined, Icons.door_front_door),
  maps('Maps', Icons.map_outlined, Icons.map);

  const _Page(this.title, this.icon, this.selectedIcon);
  final String title;
  final IconData icon, selectedIcon;
}

class _HomeShellState extends State<HomeShell> {
  _Page _current = _Page.live;
  ({int id, DateTime? at, int serial})? _review;
  int _serial = 0;

  void _openReview(int id, DateTime? at) {
    setState(() {
      _current = _Page.live;
      _review = (id: id, at: at, serial: ++_serial);
    });
  }

  VmsActions _desktopActions() {
    final source = widget.actions;
    if (source.reviewPlayer == null) return source;
    return VmsActions(
      video: source.video,
      reviewPlayer: source.reviewPlayer,
      recordedSpans: source.recordedSpans,
      ptz: source.ptz,
      editCamera: source.editCamera,
      snapshot: source.snapshot,
      buttons: source.buttons,
      recordTemplates: source.recordTemplates,
      webPage: source.webPage,
      removeCamera: source.removeCamera,
      addCamera: source.addCamera,
      recordings: (context, camera, stream, {at}) {
        if (ModalRoute.of(context)?.isFirst == false &&
            source.recordings != null) {
          source.recordings!(context, camera, stream, at: at);
        } else {
          _openReview(camera.id, at?.subtract(const Duration(seconds: 10)));
        }
      },
    );
  }

  List<_Page> get _pages => [
    _Page.live,
    _Page.focus,
    _Page.alarms,
    if (widget.bookmarks != null) _Page.search,
    if (widget.doors != null) _Page.doors,
    if (widget.maps != null) _Page.maps,
  ];

  void _go(_Page p) => setState(() => _current = p);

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
    _chrome = _chromeOf(widget.board);
    widget.board.addListener(_onBoard);
  }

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
    final text = [
      eventKindName(a.kind),
      if (where.isNotEmpty) where,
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
          ),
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
      _chrome = _chromeOf(widget.board);
    }
  }

  @override
  void dispose() {
    widget.board.removeListener(_onBoard);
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

  Widget _icon(_Page p, bool selected, String? badge) {
    final icon = Icon(selected ? p.selectedIcon : p.icon);
    if (p != _Page.alarms) return icon;
    return Badge(
      isLabelVisible: badge != null,
      label: Text(badge ?? ''),
      child: icon,
    );
  }

  @override
  Widget build(BuildContext context) {
    return Builder(
      builder: (context) => LayoutBuilder(
        builder: (context, box) {
          final rail = box.maxWidth >= 600;
          final wide = box.maxWidth >= 900;
          final waiting = _chrome.waiting;
          final badge = waiting == 0 ? null : '$waiting';
          final pages = _pages;
          if (!pages.contains(_current)) _current = _Page.live;
          final index = pages.indexOf(_current);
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
          return Scaffold(
            appBar: appBar,
            body: body,
            bottomNavigationBar: NavigationBar(
              selectedIndex: index,
              onDestinationSelected: (i) => _go(pages[i]),
              destinations: [
                for (final p in pages)
                  NavigationDestination(
                    icon: _icon(p, false, badge),
                    selectedIcon: _icon(p, true, badge),
                    label: p.title,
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
    final live = Offstage(
      offstage: !onLive,
      child: TickerMode(
        enabled: onLive,
        child: LivePage(
          key: _livePage,
          review: wide ? _review : null,
          openReview: _openReview,
          openAlarms: () => _go(_Page.alarms),
          returnLive: () => setState(() => _review = null),
          onAddCamera: widget.user.isAdmin ? widget.actions.addCamera : null,
          board: board,
          views: widget.views,
          user: widget.user,
          actions: actions,
          wide: wide,
          maps: widget.maps,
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
      ),
      _Page.search => SearchPage(
        board: board,
        bookmarks: widget.bookmarks!,
        objects: widget.objects,
        data: widget.actions.buttons,
        canTeach: widget.user.isAdmin,
        actions: widget.actions,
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

  Future<void> _changePassword(BuildContext context) async {
    final got = await showDialog<(String, String)>(
      context: context,
      builder: (_) => const ChangePasswordDialog(),
    );
    if (got == null || !context.mounted) return;
    final messenger = ScaffoldMessenger.of(context);
    try {
      await widget.onChangePassword!(got.$1, got.$2);
      messenger.showSnackBar(
        const SnackBar(content: Text('Password changed.')),
      );
    } catch (e) {
      messenger.showSnackBar(
        SnackBar(
          content: Text(
            'Password not changed: ${e is ApiException ? e.message : e}',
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
              backgroundColor: colors.alarm.withValues(alpha: 0.14),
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
        builder: (context, mode, _) => PopupMenuButton<String>(
          tooltip: 'Account and settings',
          icon: _Avatar(name: widget.user.username),
          onSelected: (v) => switch (v) {
            'logout' => widget.onLogout(),
            'servers' => widget.onServers?.call(),
            'new-window' => widget.onNewWindow?.call(),
            'password' => _changePassword(context),
            'two-factor' => _twoFactor(context),
            'verify' => showDialog<void>(
              context: context,
              builder: (_) => VerifyExportDialog(source: widget.exports!),
            ),
            'settings' => _openSettings(context),
            'events' => openEventPrefs(context, widget.board),
            'system' => widget.theme.set(ThemeMode.system),
            'light' => widget.theme.set(ThemeMode.light),
            'dark' => widget.theme.set(ThemeMode.dark),
            'data-saver' => dataSaver.set(!dataSaver.value),
            'boxes' => OverlayPrefs.instance.setBoxes(
              !OverlayPrefs.instance.boxes,
            ),
            'live-engine' => _chooseLiveEngine(context),
            _ => null,
          },
          itemBuilder: (_) => [
            PopupMenuItem(
              enabled: false,
              child: Text('${widget.user.username} (${widget.user.role})'),
            ),
            const PopupMenuDivider(),
            for (final (value, label) in [
              ('system', 'Match system theme'),
              ('light', 'Light theme'),
              ('dark', 'Dark theme'),
            ])
              CheckedPopupMenuItem(
                value: value,
                checked: mode.name == value,
                child: Text(label),
              ),
            PopupMenuItem(
              value: 'live-engine',
              child: Text(
                'Live video: ${LiveEngineChoice.instance.value.label}',
              ),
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
              const PopupMenuItem(value: 'servers', child: Text('Servers')),
            PopupMenuItem(value: 'logout', child: Text(widget.logoutLabel)),
          ],
        ),
      ),
    ];
  }

  /// Server settings at the foot of the side menu, for admins.

  void _openSettings(BuildContext context) => Navigator.of(context).push(
    MaterialPageRoute<void>(
      builder: (_) => SettingsPage(
        source: widget.admin!,
        me: widget.user,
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
      ),
    ),
  );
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
        color: color.withValues(alpha: 0.12),
        borderRadius: BorderRadius.circular(20),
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
