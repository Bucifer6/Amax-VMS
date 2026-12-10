import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../state/board.dart';
import '../state/views.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import 'alarms.dart';
import 'focus.dart';
import 'live.dart';
import 'maps.dart';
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
    this.admin,
    this.onChangePassword,
  });

  /// Server settings; offered to admins when set.
  final AdminSource? admin;

  /// Changes the user's own password: (current, new).
  final Future<void> Function(String current, String newPassword)?
  onChangePassword;

  /// Site maps; null hides the Maps page.
  final MapSource? maps;

  final Board board;
  final Views views;
  final User user;
  final VoidCallback onLogout;
  final ThemeChoice theme;
  final VmsActions actions;

  @override
  State<HomeShell> createState() => _HomeShellState();
}

class _HomeShellState extends State<HomeShell> {
  int _page = 0;

  static const _titles = ['Live', 'Focus', 'Alarms', 'Maps'];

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
          final body = _body(wide);
          return Scaffold(
            appBar: AppBar(
              title: Text(_titles[_page]),
              actions: _barActions(context, waiting, rail),
            ),
            body: rail
                ? Row(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      NavigationRail(
                        selectedIndex: _page,
                        onDestinationSelected: (i) => setState(() => _page = i),
                        destinations: [
                          const NavigationRailDestination(
                            icon: Icon(Icons.grid_view_outlined),
                            selectedIcon: Icon(Icons.grid_view),
                            label: Text('Live'),
                          ),
                          const NavigationRailDestination(
                            icon: Icon(Icons.hexagon_outlined),
                            selectedIcon: Icon(Icons.hexagon),
                            label: Text('Focus'),
                          ),
                          NavigationRailDestination(
                            icon: Badge(
                              isLabelVisible: badge != null,
                              label: Text(badge ?? ''),
                              child: const Icon(Icons.notifications_outlined),
                            ),
                            selectedIcon: Badge(
                              isLabelVisible: badge != null,
                              label: Text(badge ?? ''),
                              child: const Icon(Icons.notifications),
                            ),
                            label: const Text('Alarms'),
                          ),
                          if (widget.maps != null)
                            const NavigationRailDestination(
                              icon: Icon(Icons.map_outlined),
                              selectedIcon: Icon(Icons.map),
                              label: Text('Maps'),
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
                    selectedIndex: _page,
                    onDestinationSelected: (i) => setState(() => _page = i),
                    destinations: [
                      const NavigationDestination(
                        icon: Icon(Icons.grid_view_outlined),
                        selectedIcon: Icon(Icons.grid_view),
                        label: 'Live',
                      ),
                      const NavigationDestination(
                        icon: Icon(Icons.hexagon_outlined),
                        selectedIcon: Icon(Icons.hexagon),
                        label: 'Focus',
                      ),
                      NavigationDestination(
                        icon: Badge(
                          isLabelVisible: badge != null,
                          label: Text(badge ?? ''),
                          child: const Icon(Icons.notifications_outlined),
                        ),
                        label: 'Alarms',
                      ),
                      if (widget.maps != null)
                        const NavigationDestination(
                          icon: Icon(Icons.map_outlined),
                          selectedIcon: Icon(Icons.map),
                          label: 'Maps',
                        ),
                    ],
                  ),
            floatingActionButton:
                _page == 0 &&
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
    if (_page < 2 && board.tiles.isEmpty) {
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
    return switch (_page) {
      0 => LivePage(
        onAddCamera: widget.user.isAdmin ? widget.actions.addCamera : null,
        board: board,
        views: widget.views,
        user: widget.user,
        actions: widget.actions,
        wide: wide,
      ),
      1 => FocusPage(
        board: board,
        user: widget.user,
        actions: widget.actions,
        wide: wide,
      ),
      2 => AlarmsPage(board: board, user: widget.user, actions: widget.actions),
      _ => MapsPage(
        board: board,
        user: widget.user,
        source: widget.maps!,
        actions: widget.actions,
      ),
    };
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
      if (waiting > 0 && _page != 2 && !roomy)
        IconButton(
          tooltip: '$waiting to acknowledge',
          onPressed: () => setState(() => _page = 2),
          icon: Badge(
            label: Text('$waiting'),
            child: Icon(Icons.notification_important, color: colors.alarm),
          ),
        ),
      if (waiting > 0 && _page != 2 && roomy)
        TextButton.icon(
          onPressed: () => setState(() => _page = 2),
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
            'settings' => Navigator.of(context).push(
              MaterialPageRoute<void>(
                builder: (_) =>
                    SettingsPage(source: widget.admin!, me: widget.user),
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
            if (widget.onChangePassword != null)
              const PopupMenuItem(
                value: 'password',
                child: Text('Change my password'),
              ),
            const PopupMenuItem(value: 'logout', child: Text('Log out')),
          ],
        ),
      ),
    ];
  }
}
