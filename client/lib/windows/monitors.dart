import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:desktop_multi_window/desktop_multi_window.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:path_provider/path_provider.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:shared_preferences_platform_interface/shared_preferences_platform_interface.dart';
import 'package:window_manager/window_manager.dart';

import '../api/client.dart';
import '../api/models.dart';
import '../state/desktop_notices.dart' show extraWindowFocused;
import '../state/servers.dart';
import '../state/sessions.dart';
import '../ui/theme.dart';

/// Extra windows, one per monitor, each showing a saved view. Each window
/// runs its own copy of the app, signed in with the main window's
/// sessions; the main window keeps the views, the windows only show them.
/// Desktop only.
bool get monitorsSupported =>
    !kIsWeb && (Platform.isWindows || Platform.isMacOS || Platform.isLinux);

/// Keeps an extra window's settings in memory only. Each window runs its
/// own copy of the app, and on Windows and Linux each copy reads the
/// settings file once and writes the whole of it back on any change. An
/// extra window saving anything there would put back its older copy of
/// the main window's views. So the main window alone writes settings;
/// what an extra window changes lasts while it is open.
Future<void> keepSettingsInMemory() async {
  final shared = SharedPreferencesStorePlatform.instance;
  final now = await shared.getAll();
  SharedPreferencesStorePlatform.instance =
      InMemorySharedPreferencesStore.withData(now);
  // Read again from the copy, so the app's settings object uses it too.
  await (await SharedPreferences.getInstance()).reload();
}

/// One signed-in server, handed to a new window. The session token stays
/// in memory: it goes from one window to another in the same app and is
/// never saved.
class MonitorTicket {
  const MonitorTicket({
    required this.entry,
    required this.token,
    required this.user,
  });

  final ServerEntry entry;
  final String token;
  final User user;

  factory MonitorTicket.of(Session s) =>
      MonitorTicket(entry: s.entry, token: s.client.token ?? '', user: s.user);

  Map<String, dynamic> toJson() => {
    'server': entry.toJson(),
    'token': token,
    'user': {'id': user.id, 'username': user.username, 'role': user.role},
  };

  factory MonitorTicket.fromJson(Map<String, dynamic> j) => MonitorTicket(
    entry: ServerEntry.fromJson((j['server'] as Map).cast<String, dynamic>()),
    token: j['token'] as String? ?? '',
    user: User.fromJson((j['user'] as Map).cast<String, dynamic>()),
  );

  /// Opens a connection that uses the main window's session.
  Future<Session> connect({
    ClientFactory clientFactory = defaultClientFactory,
    RelayClientFactory relayClientFactory = defaultRelayClientFactory,
  }) async {
    final relay = RelayAddress.parse(entry.address);
    final client = relay != null
        ? await relayClientFactory(relay)
        : clientFactory(serverUri(entry.address), entry.fingerprint);
    client
      ..token = token
      ..username = user.username;
    return Session(entry, client, user);
  }
}

/// What an extra window shows: a saved view's tiles, or one of the pages
/// that can open in a window of their own.
enum WindowPage {
  view(''),
  alarms('Alarms'),
  search('Search'),
  health('System health');

  const WindowPage(this.title);

  /// The page's name; empty for a view, which is named after the view.
  final String title;

  /// The page a window was told, or a view for anything else, such as a
  /// window saved before pages could open in one.
  static WindowPage parse(Object? name) => WindowPage.values.firstWhere(
    (p) => p.name == name,
    orElse: () => WindowPage.view,
  );
}

/// What a new window is told: which saved spot it fills, the view or
/// page to show, and the servers to show it from.
class MonitorArgs {
  const MonitorArgs({
    required this.id,
    required this.view,
    required this.servers,
    this.page = WindowPage.view,
  });

  static const kind = 'amax-vms-monitor';

  /// Names the window's saved place and view.
  final String id;
  final String view;
  final List<MonitorTicket> servers;

  /// The page it shows in place of the view's tiles.
  final WindowPage page;

  String encode() => jsonEncode({
    'kind': kind,
    'id': id,
    'view': view,
    if (page != WindowPage.view) 'page': page.name,
    'servers': [for (final s in servers) s.toJson()],
  });

  /// The window's arguments, or null for the main window.
  static MonitorArgs? decode(String text) {
    if (text.isEmpty) return null;
    try {
      final j = (jsonDecode(text) as Map).cast<String, dynamic>();
      if (j['kind'] != kind) return null;
      return MonitorArgs(
        id: j['id'] as String? ?? '',
        view: j['view'] as String? ?? '',
        page: WindowPage.parse(j['page']),
        servers: [
          for (final s in j['servers'] as List? ?? const [])
            MonitorTicket.fromJson((s as Map).cast<String, dynamic>()),
        ],
      );
    } on FormatException {
      return null;
    }
  }
}

/// Where a window was and what it showed, kept so it opens there again.
class MonitorPlace {
  const MonitorPlace({
    required this.id,
    this.view = '',
    this.page = WindowPage.view,
    this.bounds,
    this.fullScreen = false,
  });

  final String id;
  final String view;

  /// The page it shows in place of [view]'s tiles. A place saved before
  /// pages could open in a window reads as a view.
  final WindowPage page;
  final Rect? bounds;
  final bool fullScreen;

  /// The window's title: "Amax VMS · " and the view or page it shows.
  String get title =>
      '${AppBrand.name} · ${page == WindowPage.view ? view : page.title}';

  /// Where places were kept before they had files of their own.
  static const prefix = 'monitor.';

  /// The folder the places are kept in, one small file per window, so
  /// windows saving at once don't overwrite each other or the main
  /// window's settings. Replaced in tests.
  static Future<Directory> Function() folder = () async => Directory(
    '${(await getApplicationSupportDirectory()).path}'
    '${Platform.pathSeparator}monitors',
  );

  /// Window ids are made by the app; anything else is not a file name.
  static bool _valid(String id) => RegExp(r'^[a-z0-9]{1,32}$').hasMatch(id);

  static Future<File?> _file(String id) async => _valid(id)
      ? File('${(await folder()).path}${Platform.pathSeparator}$id.json')
      : null;

  MonitorPlace copyWith({String? view, Rect? bounds, bool? fullScreen}) =>
      MonitorPlace(
        id: id,
        view: view ?? this.view,
        page: page,
        bounds: bounds ?? this.bounds,
        fullScreen: fullScreen ?? this.fullScreen,
      );

  Map<String, dynamic> toJson() => {
    'view': view,
    if (page != WindowPage.view) 'page': page.name,
    if (bounds case final b?) 'bounds': [b.left, b.top, b.width, b.height],
    'full_screen': fullScreen,
  };

  factory MonitorPlace.fromJson(String id, Map<String, dynamic> j) {
    final b = j['bounds'];
    return MonitorPlace(
      id: id,
      view: j['view'] as String? ?? '',
      page: WindowPage.parse(j['page']),
      bounds: b is List && b.length == 4
          ? Rect.fromLTWH(
              (b[0] as num).toDouble(),
              (b[1] as num).toDouble(),
              (b[2] as num).toDouble(),
              (b[3] as num).toDouble(),
            )
          : null,
      fullScreen: j['full_screen'] as bool? ?? false,
    );
  }

  /// Saves the place in the window's own file, written whole and then
  /// moved into place, so a half-written file is never read.
  Future<void> save() async {
    final f = await _file(id);
    if (f == null) return;
    await f.parent.create(recursive: true);
    final part = File('${f.path}.part');
    await part.writeAsString(jsonEncode(toJson()), flush: true);
    await part.rename(f.path);
  }

  Future<void> forget() async {
    final f = await _file(id);
    if (f != null && await f.exists()) await f.delete();
  }

  static MonitorPlace? _read(String id, String text) {
    try {
      return MonitorPlace.fromJson(
        id,
        (jsonDecode(text) as Map).cast<String, dynamic>(),
      );
    } on FormatException {
      return null;
    } on TypeError {
      return null;
    }
  }

  static Future<MonitorPlace?> load(String id) async {
    final f = await _file(id);
    if (f != null && await f.exists()) return _read(id, await f.readAsString());
    // Saved by an older version, in the settings.
    final text = (await SharedPreferences.getInstance()).getString(
      '$prefix$id',
    );
    return text == null ? null : _read(id, text);
  }

  /// Every window that was open when the app last closed. Run by the main
  /// window, which also moves places an older version kept in the
  /// settings into files.
  static Future<List<MonitorPlace>> all() async {
    final p = await SharedPreferences.getInstance();
    for (final k in p.getKeys().where((k) => k.startsWith(prefix)).toList()) {
      final id = k.substring(prefix.length);
      final text = p.getString(k);
      final place = text == null ? null : _read(id, text);
      final f = await _file(id);
      if (place != null && f != null && !await f.exists()) await place.save();
      await p.remove(k);
    }
    final dir = await folder();
    if (!await dir.exists()) return [];
    final out = <MonitorPlace>[];
    await for (final e in dir.list()) {
      final name = e.uri.pathSegments.last;
      if (e is! File || !name.endsWith('.json')) continue;
      final id = name.substring(0, name.length - 5);
      if (!_valid(id)) continue;
      final place = _read(id, await e.readAsString());
      if (place != null) out.add(place);
    }
    out.sort((a, b) => a.id.compareTo(b.id));
    return out;
  }
}

/// Asks a window to close without forgetting its place: when the main
/// window signs out.
const _closeMethod = 'monitor_close';

/// An extra window tells the main window it has the focus, or has lost
/// it, so the main window sends no desktop notice while the user works in
/// one of the app's own windows.
const _focusMethod = 'app_window_focus';

/// What the main window hears from extra windows.
@visibleForTesting
Future<Object?> mainWindowCall(MethodCall call) async {
  if (call.method == _focusMethod) {
    extraWindowFocused = call.arguments == true;
    return null;
  }
  throw MissingPluginException(call.method);
}

/// Opening and closing extra windows, from the main window.
class Monitors {
  Monitors._();

  /// In the main window: hears when an extra window gets or loses the
  /// focus.
  static Future<void> listen() async {
    if (!monitorsSupported) return;
    try {
      final main = await WindowController.fromCurrentEngine();
      await main.setWindowMethodHandler(mainWindowCall);
    } catch (_) {
      // Not built with multi-window support: there are no extra windows.
    }
  }

  /// Opens a window showing [view] from [sessions], or [page] in place
  /// of the view's tiles; with [id], in the place that window had before.
  static Future<void> open(
    List<Session> sessions, {
    required String view,
    WindowPage page = WindowPage.view,
    String? id,
  }) async {
    final args = MonitorArgs(
      id: id ?? DateTime.now().microsecondsSinceEpoch.toRadixString(36),
      view: view,
      page: page,
      servers: [for (final s in sessions) MonitorTicket.of(s)],
    );
    if (id == null) {
      await MonitorPlace(id: args.id, view: view, page: page).save();
    }
    final w = await WindowController.create(
      WindowConfiguration(arguments: args.encode(), hiddenAtLaunch: true),
    );
    await w.show();
  }

  /// Opens again the windows that were open when the app last closed.
  static Future<void> restore(List<Session> sessions) async {
    if (!monitorsSupported) return;
    try {
      final open = {
        for (final w in await WindowController.getAll())
          ?MonitorArgs.decode(w.arguments)?.id,
      };
      for (final place in await MonitorPlace.all()) {
        if (open.contains(place.id)) continue;
        await Monitors.open(
          sessions,
          view: place.view,
          page: place.page,
          id: place.id,
        );
      }
    } on MissingPluginException {
      // Not built with multi-window support.
    }
  }

  /// Closes every extra window, keeping their places for next time.
  static Future<void> closeAll() async {
    if (!monitorsSupported) return;
    try {
      for (final w in await WindowController.getAll()) {
        if (MonitorArgs.decode(w.arguments) == null) continue;
        try {
          await w.invokeMethod<void>(_closeMethod);
        } catch (_) {
          // Already closing.
        }
      }
    } on MissingPluginException {
      // Not built with multi-window support.
    }
  }
}

/// Runs in an extra window: puts it where it was, saves where the user
/// moves it, and closes when asked.
class MonitorWindow with WindowListener {
  MonitorWindow(this.controller, this.place);

  final WindowController controller;
  MonitorPlace place;
  Timer? _saving;

  /// Set up before the window shows.
  Future<void> start(String title) async {
    await windowManager.ensureInitialized();
    await controller.setWindowMethodHandler((call) async {
      if (call.method == _closeMethod) {
        await windowManager.destroy();
        return null;
      }
      throw MissingPluginException(call.method);
    });
    windowManager.addListener(this);
    await windowManager.setPreventClose(true);
    await windowManager.setTitle(title);
    final b = place.bounds;
    if (b != null) {
      await windowManager.setBounds(b);
    } else {
      await windowManager.setSize(const Size(1280, 800));
      await windowManager.center();
    }
    await windowManager.show();
    if (place.fullScreen) await windowManager.setFullScreen(true);
  }

  Future<void> setTitle(String title) => windowManager.setTitle(title);

  Future<void> setFullScreen(bool on) async {
    await windowManager.setFullScreen(on);
    place = place.copyWith(fullScreen: on);
    await place.save();
  }

  Future<bool> get fullScreen => windowManager.isFullScreen();

  /// Shows another view, and opens with it next time.
  Future<void> showView(String view) async {
    place = place.copyWith(view: view);
    await place.save();
  }

  void _saveBounds() {
    _saving?.cancel();
    _saving = Timer(const Duration(milliseconds: 400), () async {
      if (await windowManager.isFullScreen()) return;
      place = place.copyWith(bounds: await windowManager.getBounds());
      await place.save();
    });
  }

  @override
  void onWindowMoved() => _saveBounds();

  @override
  void onWindowResized() => _saveBounds();

  @override
  void onWindowFocus() => _tellMain(focused: true);

  @override
  void onWindowBlur() => _tellMain(focused: false);

  /// Tells the main window whether this window has the focus.
  Future<void> _tellMain({required bool focused}) async {
    try {
      for (final w in await WindowController.getAll()) {
        if (MonitorArgs.decode(w.arguments) != null) continue;
        await w.invokeMethod<void>(_focusMethod, focused);
      }
    } catch (_) {
      // The main window can't hear: it sends notices as it did before.
    }
  }

  /// Closed by the user: not opened again next time.
  @override
  void onWindowClose() async {
    _saving?.cancel();
    await _tellMain(focused: false);
    await place.forget();
    await windowManager.destroy();
  }
}
