import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../state/board.dart';
import '../state/views.dart';
import '../ui/theme.dart';
import '../ui/two_factor.dart';
import '../ui/verify_export.dart';
import '../ui/widgets.dart';
import 'alarms.dart';
import 'cameras.dart';
import 'doors.dart';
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
  });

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
  focus('Focus', Icons.hexagon_outlined, Icons.hexagon),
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
    widget.board.addListener(_onBoard);
  }

  @override
  void didUpdateWidget(HomeShell old) {
    super.didUpdateWidget(old);
    if (old.board != widget.board) {
      old.board.removeListener(_onBoard);
      widget.board.addListener(_onBoard);
      _popupSeen = widget.board.popupVersion;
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
    final board = widget.board;
    if (board.popupVersion == _popupSeen || !mounted) return;
    _popupSeen = board.popupVersion;
    final p = board.popup;
    if (p == null || board.tile(p.cameraId) == null) return;
    final nav = Navigator.of(context);
    final route = MaterialPageRoute<void>(
      builder: (_) => CameraPage(
        board: board,
        user: widget.user,
        cameraId: p.cameraId,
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
    if (p.message.isNotEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text(p.message),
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
    return ListenableBuilder(
      listenable: widget.board,
      builder: (context, _) => LayoutBuilder(
        builder: (context, box) {
          final rail = box.maxWidth >= 600;
          final wide = box.maxWidth >= 900;
          final waiting = widget.board.unacknowledged.length;
          final badge = waiting == 0 ? null : '$waiting';
          final pages = _pages;
          if (!pages.contains(_current)) _current = _Page.live;
          final index = pages.indexOf(_current);
          final body = _body(wide);
          return Scaffold(
            appBar: AppBar(
              title: Text(_current.title),
              actions: _barActions(context, waiting, rail),
            ),
            body: rail
                ? Row(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      NavigationRail(
                        selectedIndex: index,
                        onDestinationSelected: (i) => _go(pages[i]),
                        destinations: [
                          for (final p in pages)
                            NavigationRailDestination(
                              icon: _icon(p, false, badge),
                              selectedIcon: _icon(p, true, badge),
                              label: Text(p.title),
                            ),
                        ],
                      ),
                      const VerticalDivider(width: 1),
                      Expanded(child: body),
                    ],
                  )
                : body,
            bottomNavigationBar: rail
                ? null
                : NavigationBar(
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
            floatingActionButton:
                _current == _Page.live &&
                    !wide &&
                    widget.user.isAdmin &&
                    widget.actions.addCamera != null
                ? FloatingActionButton.extended(
                    onPressed: () => widget.actions.addCamera!(context),
                    icon: const Icon(Icons.add),
                    label: const Text('Add camera'),
                  )
                : null,
          );
        },
      ),
    );
  }

  Widget _body(bool wide) {
    final board = widget.board;
    if (board.loading) return const Center(child: CircularProgressIndicator());
    if (board.error != null && board.tiles.isEmpty) {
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
    if ((_current == _Page.live || _current == _Page.focus) &&
        board.tiles.isEmpty) {
      return EmptyState(
        icon: Icons.videocam_outlined,
        title: 'No cameras yet',
        message: widget.user.isAdmin
            ? 'Add the cameras on this network to start watching and '
                  'recording them.'
            : 'An admin adds cameras on the server. They appear here as '
                  'soon as they are added.',
      );
    }
    return switch (_current) {
      _Page.live => LivePage(
        onAddCamera: widget.user.isAdmin ? widget.actions.addCamera : null,
        board: board,
        views: widget.views,
        user: widget.user,
        actions: widget.actions,
        wide: wide,
      ),
      _Page.focus => FocusPage(
        board: board,
        user: widget.user,
        actions: widget.actions,
        wide: wide,
      ),
      _Page.alarms => AlarmsPage(
        board: board,
        user: widget.user,
        actions: widget.actions,
      ),
      _Page.search => SearchPage(
        board: board,
        bookmarks: widget.bookmarks!,
        objects: widget.objects,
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
        actions: widget.actions,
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
        TextButton.icon(
          onPressed: () => _go(_Page.alarms),
          icon: Icon(Icons.notification_important, color: colors.alarm),
          label: Text(
            waiting == 1
                ? '1 alarm to acknowledge'
                : '$waiting alarms to acknowledge',
          ),
        ),
      Tooltip(
        message: live ? 'Live updates on' : 'Reconnecting for live updates',
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 8),
          child: Icon(
            live ? Icons.sensors : Icons.sensors_off,
            size: 20,
            color: live ? colors.normal : colors.offline,
          ),
        ),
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
          icon: const Icon(Icons.account_circle),
          onSelected: (v) => switch (v) {
            'logout' => widget.onLogout(),
            'password' => _changePassword(context),
            'two-factor' => _twoFactor(context),
            'verify' => showDialog<void>(
              context: context,
              builder: (_) => VerifyExportDialog(source: widget.exports!),
            ),
            'settings' => Navigator.of(context).push(
              MaterialPageRoute<void>(
                builder: (_) => SettingsPage(
                  source: widget.admin!,
                  me: widget.user,
                  cameras: widget.board.cameras,
                  ptz: widget.admin is PtzSource
                      ? widget.admin! as PtzSource
                      : null,
                ),
              ),
            ),
            'system' => widget.theme.set(ThemeMode.system),
            'light' => widget.theme.set(ThemeMode.light),
            'dark' => widget.theme.set(ThemeMode.dark),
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
            const PopupMenuDivider(),
            if (widget.user.isAdmin && widget.admin != null)
              const PopupMenuItem(
                value: 'settings',
                child: Text('Server settings'),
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
            const PopupMenuItem(value: 'logout', child: Text('Log out')),
          ],
        ),
      ),
    ];
  }
}
