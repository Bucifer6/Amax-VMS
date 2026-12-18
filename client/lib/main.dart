import 'dart:async';

import 'package:desktop_multi_window/desktop_multi_window.dart';
import 'package:material_ui/material_ui.dart';
import 'package:media_kit/media_kit.dart';

import 'api/client.dart' show BookmarkSource, ObjectSource;
import 'api/finder.dart';
import 'screens/connect.dart';
import 'screens/servers.dart';
import 'screens/setup.dart' show DeviceServer;
import 'screens/shell.dart';
import 'state/app_prefs.dart';
import 'state/camera_list_width.dart';
import 'state/data_saver.dart';
import 'state/exit_sign_out.dart';
import 'state/overlays.dart';
import 'state/tile_fit.dart';
import 'state/saved.dart';
import 'state/server_scout.dart';
import 'state/servers.dart';
import 'state/sessions.dart';
import 'ui/app_messenger.dart';
import 'ui/theme.dart';
import 'video/live_engine.dart';
import 'windows/main_window.dart';
import 'windows/monitor_app.dart';
import 'windows/monitors.dart';
import 'workspace.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  MediaKit.ensureInitialized();
  final book = await ServerBook.load();
  final theme = await ThemeChoice.load();
  await dataSaver.load();
  await tileFit.load();
  await cameraListWidth.load();
  await OverlayPrefs.instance.load();
  await LiveEngineChoice.load();
  await appPrefs.load();
  // An extra window for another monitor runs this same app in its own
  // engine, told what to show.
  final monitor = await _monitorArgs();
  if (monitor != null) {
    final (controller, args) = monitor;
    await keepSettingsInMemory();
    final place =
        await MonitorPlace.load(args.id) ??
        MonitorPlace(id: args.id, view: args.view, page: args.page);
    final window = MonitorWindow(controller, place);
    await window.start(place.title);
    runApp(MonitorApp(args: args, theme: theme, window: window));
    return;
  }
  // The main window opens where App settings say: where it was, and full
  // screen.
  await MainWindow.start();
  runApp(AmaxVmsApp(sessions: Sessions(book), theme: theme));
}

Future<(WindowController, MonitorArgs)?> _monitorArgs() async {
  if (!monitorsSupported) return null;
  try {
    final c = await WindowController.fromCurrentEngine();
    final args = MonitorArgs.decode(c.arguments);
    return args == null ? null : (c, args);
  } catch (_) {
    // Built without multi-window support: one window.
    return null;
  }
}

class AmaxVmsApp extends StatefulWidget {
  const AmaxVmsApp({super.key, required this.sessions, required this.theme});

  final Sessions sessions;
  final ThemeChoice theme;

  @override
  State<AmaxVmsApp> createState() => _AmaxVmsAppState();
}

class _AmaxVmsAppState extends State<AmaxVmsApp> {
  Sessions get _sessions => widget.sessions;
  Workspace? _ws;

  /// Bumped with each workspace opened, so an older one still loading
  /// is dropped.
  int _opening = 0;

  /// Details from the sign-in form, for the server list.
  ({String address, String? fingerprint, String username})? _saved;

  @override
  void initState() {
    super.initState();
    _sessions.addListener(_sessionsChanged);
    _unfollowScout = _scout.follow(sessions: _sessions, prefs: appPrefs);
  }

  @override
  void dispose() {
    _sessions.removeListener(_sessionsChanged);
    _unfollowScout();
    _ws?.dispose();
    super.dispose();
  }

  final _navigator = GlobalKey<NavigatorState>();

  /// Looks for servers on this network that aren't in the list, while
  /// signed in and App settings allow it (not in a browser, which can't
  /// ask the network): see [ServerScout.follow].
  late final _scout = ServerScout(
    finder: findServers,
    known: () => _sessions.book.servers,
    onFound: _foundServer,
  );
  late final VoidCallback _unfollowScout;

  /// "Found a new server on this network", with Add: the Add form of the
  /// Site servers list that shows, or of a new one. A quiet notice: it
  /// waits while another message shows, and the scout tells it once the
  /// app's messages have gone (see [AppMessenger]).
  Future<NoticeEnd>? _foundServer(List<FoundServer> found) {
    final messenger = _messenger.currentState;
    if (messenger == null) return null;
    final one = found.length == 1 ? found.single : null;
    return showNewServers(
      messenger,
      found,
      onAdd: () {
        final here = _scout.addHere;
        if (here != null) return here(one);
        final nav = _navigator.currentState;
        if (nav != null && _ws != null) {
          _pushServers(nav, adding: one, openAdd: true);
        }
      },
    );
  }

  String get _signature =>
      [for (final s in _sessions.signedIn) '${s.entry.slot}:${s.entry.label}']
          .join(',');

  final _messenger = GlobalKey<AppMessengerState>();

  /// Signing in to or out of a server while the app is open shows the
  /// new set of servers.
  void _sessionsChanged() {
    final gone = _sessions.ended;
    if (gone != null) {
      // A sign-in ran out or was ended elsewhere. Extra windows use the
      // same sign-ins, so they close; they open again on the next one.
      _sessions.ended = null;
      _restored = false;
      unawaited(Monitors.closeAll());
      _messenger.currentState?.showSnackBar(
        SnackBar(
          content: Text(
            _sessions.signedIn.isEmpty
                ? 'Your sign-in has ended. Sign in again to carry on.'
                : 'Your sign-in to ${gone.label} has ended. Sign in to it '
                      'again from the server list.',
          ),
          duration: const Duration(seconds: 30),
          showCloseIcon: true,
        ),
      );
    }
    final ws = _ws;
    if (ws == null) return;
    if (ws.signature == _signature) {
      // Signing out of or removing a server the app does not show changes
      // only the health pill's count of servers not signed in.
      setState(() {});
      return;
    }
    if (_sessions.signedIn.isEmpty) {
      _close();
    } else {
      _open();
    }
  }

  Future<void> _open() async {
    final list = _sessions.signedIn;
    if (list.isEmpty) return;
    final n = ++_opening;
    final ws = await Workspace.open(list, servers: _sessions.book.servers);
    if (!mounted || n != _opening) {
      ws.dispose();
      return;
    }
    final old = _ws;
    setState(() => _ws = ws);
    old?.dispose();
    if (!_restored) {
      _restored = true;
      unawaited(Monitors.restore(ws.sessions));
    }
  }

  /// Extra windows open again once per sign-in.
  bool _restored = false;

  void _close() {
    _opening++;
    final old = _ws;
    setState(() => _ws = null);
    old?.dispose();
  }

  Future<void> _logout() async {
    _restored = false;
    await Monitors.closeAll();
    _close();
    await _sessions.signOutAll();
    if (mounted) setState(() {});
  }

  void _openServers(BuildContext context) =>
      _pushServers(Navigator.of(context));

  /// Opens Site servers; with [adding], its Add form for that server.
  void _pushServers(
    NavigatorState nav, {
    FoundServer? adding,
    bool openAdd = false,
  }) {
    nav.push(
      MaterialPageRoute<void>(
        builder: (_) => ServersScreen(
          sessions: _sessions,
          onOpenOne: (s) {
            nav.pop();
            _openOne(nav.context, s);
          },
          finder: findServers,
          scout: _scout,
          adding: adding,
          openAdd: openAdd,
        ),
      ),
    );
  }

  /// Opens one server on its own, for its settings, maps and doors.
  Future<void> _openOne(BuildContext context, Session s) async {
    final ws = await Workspace.open([s]);
    if (!context.mounted) {
      ws.dispose();
      return;
    }
    await Navigator.of(context).push(
      MaterialPageRoute<void>(
        builder: (context) => _shell(
          ws,
          onLogout: () => Navigator.of(context).pop(),
          logoutLabel: 'Close ${s.entry.label}',
        ),
      ),
    );
    ws.dispose();
  }

  Widget _shell(
    Workspace ws, {
    required VoidCallback onLogout,
    String logoutLabel = 'Log out',
    void Function(BuildContext context)? onServers,
    bool remembersPage = false,
  }) {
    final client = ws.home.client;
    // Search looks through every server's bookmarks, people and vehicles,
    // each asked about its own cameras.
    final BookmarkSource bookmarks = ws.fleet ?? client;
    final ObjectSource objects = ws.fleet ?? client;
    return Builder(
      builder: (context) => HomeShell(
        key: ObjectKey(ws),
        board: ws.board,
        views: ws.views,
        user: ws.home.user,
        theme: widget.theme,
        remembersPage: remembersPage,
        onLogout: onLogout,
        logoutLabel: logoutLabel,
        onServers: onServers == null ? null : () => onServers(context),
        onNewWindow: monitorsSupported
            ? () => Monitors.open(ws.sessions, view: ws.views.current.name)
            : null,
        // Alarms, Search and System health open in a window of their own
        // too, for another monitor.
        onPageWindow: monitorsSupported
            ? (page) => Monitors.open(
                ws.sessions,
                view: ws.views.current.name,
                page: page,
              )
            : null,
        serverName: ws.fleet == null ? null : ws.home.entry.label,
        // Setup > Devices lists the other servers this user is an admin
        // of too.
        deviceServers: [
          for (final s in ws.sessions.skip(1))
            if (s.user.isAdmin)
              DeviceServer(
                name: s.entry.label,
                setup: s.client,
                twoFactor: s.user.twoFactor,
              ),
        ],
        // About Amax VMS asks each server its version.
        serverVersions: [
          for (final s in ws.sessions)
            (name: s.entry.label, version: s.client.serverVersion),
        ],
        actions: workspaceActions(ws),
        maps: client,
        bookmarks: bookmarks,
        objects: objects,
        admin: client,
        onChangePassword: client.changePassword,
        onEndOtherSessions: client.endOtherSessions,
        twoFactor: client,
        doors: client,
        exports: client,
        // Incidents are the home server's; with several servers they hold
        // only its alarms and video.
        incidents: client,
        // Reports, like incidents, count the home server's alarms.
        reports: client,
        // System health is the home server's, like reports.
        health: client,
        // The top bar's health pill adds up every server the user is an
        // operator or admin of.
        otherHealth: [
          for (final s in ws.sessions.skip(1))
            if (s.user.canAcknowledge) (name: s.entry.label, source: s.client),
        ],
        // It also counts the site's servers that are not signed in, such as
        // one that was down at sign-in; not for one server opened on its
        // own.
        signedOutServers: [
          if (onServers != null)
            for (final e in _sessions.book.servers)
              if (_sessions.session(e.slot) == null) e.label,
        ],
      ),
    );
  }

  Widget _start() {
    final servers = _sessions.book.servers;
    if (servers.length > 1) {
      return ServersScreen(
        sessions: _sessions,
        onOpen: _open,
        finder: findServers,
      );
    }
    final entry = servers.firstOrNull;
    final saved = entry?.saved ?? const SavedServer();
    return ConnectScreen(
      key: ValueKey(saved.address),
      saved: saved,
      clientFactory: _sessions.clientFactory,
      relayClientFactory: _sessions.relayClientFactory,
      onSave: (s) async => _saved = (
        address: s.address,
        fingerprint: s.fingerprint,
        username: s.username,
      ),
      onConnected: (client, user) async {
        await _sessions.signedInTo(entry, _saved!, client, user);
        await _open();
      },
      finder: findServers,
      footer: Builder(
        builder: (context) => TextButton(
          key: const Key('several-servers'),
          onPressed: () => Navigator.of(context).push(
            MaterialPageRoute<void>(
              builder: (context) => ServersScreen(
                sessions: _sessions,
                onOpen: () {
                  Navigator.of(context).pop();
                  _open();
                },
                finder: findServers,
              ),
            ),
          ),
          child: const Text('Sign in to several servers'),
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final ws = _ws;
    // Closing the window ends the sign-ins on the servers too, so the
    // tokens stop working at once.
    return SignOutOnExit(
      sessions: _sessions,
      child: ValueListenableBuilder(
        valueListenable: widget.theme,
        builder: (context, look, _) => MaterialApp(
          navigatorKey: _navigator,
          // The app's own messenger, under MaterialApp's, so a notice of
          // new servers never holds up another message.
          builder: (context, child) => AppMessenger(
            key: _messenger,
            onIdle: _scout.tellWaiting,
            child: child!,
          ),
          title: AppBrand.name,
          theme: buildTheme(Brightness.light),
          darkTheme: look.darkTheme(),
          themeMode: look.mode,
          home: ws == null
              ? _start()
              : _shell(
                  ws,
                  onLogout: _logout,
                  onServers: _openServers,
                  remembersPage: true,
                ),
        ),
      ),
    );
  }
}
