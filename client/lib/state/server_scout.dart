import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../api/client.dart' show RelayAddress, serverUri;
import '../api/finder.dart';
import 'app_prefs.dart';
import 'poll.dart';
import 'servers.dart';
import 'sessions.dart';

/// Looks for Amax VMS servers on this network that aren't in the app's
/// list, as the current system's notice of new sites does: once an hour
/// while signed in, and every [closelyEvery] while Site servers shows.
///
/// Each server is told about once ([onFound]), and never again: not on
/// the next look, and not after the app starts again. One notice shows at
/// a time: servers found together, or while one shows, share the next
/// one. A notice never holds up the app's other messages: it waits for
/// them, and one pushed off by another message comes back after it (see
/// `AppMessenger`). A server counts as told once the user had the chance
/// to read the notice. A server already in the list counts as told, so
/// one removed from the list later is not announced as new. One look
/// takes at most [mostPerLook] new servers: anything on the network can
/// answer, with any name and certificate it likes.
/// A server still waiting for its first-run setup is left out until it
/// is set up: it is not in use yet.
///
/// It follows the app's window, as [PollWhileSeen] does: minimised, or in
/// the background on a phone, it doesn't look and doesn't tell. A look
/// that comes due then is made once the app shows again, and a server
/// found just before is told about then.
class ServerScout with WidgetsBindingObserver {
  ServerScout({
    required this.finder,
    required this.known,
    required this.onFound,
    this.every = const Duration(hours: 1),
    this.closelyEvery = const Duration(minutes: 5),
    this.firstAfter = const Duration(seconds: 20),
  });

  /// Finds servers on this computer and the network; [findServers] in the
  /// app.
  final ServerFinder finder;

  /// The servers in the app's list now.
  final List<ServerEntry> Function() known;

  /// Tells the user about servers found that aren't in the list, in one
  /// notice, and completes with how it went once it has gone. Null if it
  /// can't show now, such as while another message shows: they wait for
  /// [tellWaiting], or the next look.
  final Future<NoticeEnd>? Function(List<FoundServer> servers) onFound;

  /// How often it looks while signed in.
  final Duration every;

  /// How often it looks while Site servers shows.
  final Duration closelyEvery;

  /// The first look after sign-in, so signing in isn't slowed.
  final Duration firstAfter;

  /// The servers told about, kept on this device; the most kept.
  static const toldKey = 'app.servers_told';
  static const mostTold = 200;

  /// The most new servers one look takes; the rest wait for a later look.
  static const mostPerLook = 10;

  bool _running = false;
  int _close = 0;
  bool _looking = false;
  Timer? _timer;

  /// Whether the app's window shows; see [PollWhileSeen.windowShows].
  bool _shown = true;
  bool _observing = false;

  /// A look came due while the app was in the background.
  bool _due = false;

  /// Servers found and not yet told about, by [keyOf]: they wait for the
  /// app to show.
  final _waiting = <String, FoundServer>{};

  /// Servers whose notice shows.
  final _showing = <String>{};

  /// Of those, the ones whose notice showed while the app went to the
  /// background: its time ran out, at least partly, unseen.
  final _wentAway = <String>{};

  /// Whether it is looking for servers now (signed in, notices on).
  bool get running => _running;

  /// Whether Site servers shows, so it looks every [closelyEvery].
  bool get closely => _close > 0;

  /// Starts looking: first after [firstAfter], then every [every].
  void start() {
    if (_running) return;
    _running = true;
    _observe(true);
    _schedule(firstAfter);
  }

  /// Stops looking, such as on signing out or turning notices off.
  void stop() {
    _running = false;
    _due = false;
    _waiting.clear();
    _timer?.cancel();
    _timer = null;
    _observe(false);
  }

  /// Looks only while signed in to a server and App settings allow
  /// notices of new servers, and never in a browser ([web]), which can't
  /// ask the network. Follows [sessions] and [prefs] from now on; the
  /// function returned stops following, and looking.
  VoidCallback follow({
    required Sessions sessions,
    required AppPrefs prefs,
    bool web = kIsWeb,
  }) {
    void apply() {
      if (!web && sessions.signedIn.isNotEmpty && prefs.newServerNotices) {
        start();
      } else {
        stop();
      }
    }

    final changes = Listenable.merge([sessions, prefs]);
    changes.addListener(apply);
    apply();
    return () {
      changes.removeListener(apply);
      stop();
    };
  }

  void _observe(bool on) {
    if (on == _observing) return;
    _observing = on;
    final binding = WidgetsBinding.instance;
    if (on) {
      binding.addObserver(this);
      _shown = PollWhileSeen.windowShows(binding.lifecycleState);
    } else {
      binding.removeObserver(this);
    }
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    final shown = PollWhileSeen.windowShows(state);
    if (shown == _shown) return;
    _shown = shown;
    if (!shown) _wentAway.addAll(_showing);
    if (!shown || !_running) return;
    _tellWaiting();
    if (_due) unawaited(look());
  }

  /// Site servers says it shows ([shows] true) or has gone. While one
  /// shows it looks at once, then every [closelyEvery]; after, every
  /// [every] again.
  void watching(bool shows) {
    final was = closely;
    _close = shows ? _close + 1 : (_close > 0 ? _close - 1 : 0);
    if (was == closely || !_running) return;
    if (closely) {
      unawaited(look());
    } else {
      _schedule(every);
    }
  }

  /// The Add form of the Site servers list that shows, if one does; the
  /// notice's Add opens it there rather than a second list. Null for
  /// several servers: the form lists them.
  void Function(FoundServer? server)? addHere;

  /// The timer keeps counting in the background, so the app knows on
  /// coming back whether a look is due; it doesn't look until then.
  void _schedule(Duration wait) {
    _timer?.cancel();
    if (!_running) return;
    _timer = Timer(wait, () => unawaited(look()));
  }

  /// Looks now, and tells about each new server, or keeps them for when
  /// the app shows. Returns the new servers found. The next look is from
  /// when this one ends. In the background it only notes that a look is
  /// due.
  Future<List<FoundServer>> look() async {
    if (_looking || !_running) return const [];
    _timer?.cancel();
    if (!_shown) {
      _due = true;
      return const [];
    }
    _due = false;
    _looking = true;
    var fresh = <FoundServer>[];
    try {
      final found = await finder();
      if (!_running) return const [];
      final p = await SharedPreferences.getInstance();
      final told = p.getStringList(toldKey) ?? <String>[];
      final list = known();
      final keys = <String>{};
      var changed = false;
      for (final s in found) {
        if (s.setupNeeded) continue;
        final key = keyOf(s);
        if (!keys.add(key) ||
            told.contains(key) ||
            _showing.contains(key) ||
            _waiting.containsKey(key)) {
          continue;
        }
        if (isKnown(s, list)) {
          told.add(key);
          changed = true;
        } else if (fresh.length < mostPerLook) {
          fresh.add(s);
        }
      }
      if (!_running) return const [];
      if (changed) await _save(p, told);
      if (!_running) return const [];
      for (final s in fresh) {
        _waiting[keyOf(s)] = s;
      }
      _tellWaiting();
    } catch (_) {
      // No network: the next look may work.
      fresh = const [];
    } finally {
      _looking = false;
      if (_running) _schedule(closely ? closelyEvery : every);
    }
    return fresh;
  }

  /// Tells about the servers waiting, in one notice, if the app shows
  /// and no notice shows already. The app calls it when its other
  /// messages have gone, for a notice that had to wait for them.
  void tellWaiting() => _tellWaiting();

  void _tellWaiting() {
    if (!_running || !_shown || _waiting.isEmpty || _showing.isNotEmpty) {
      return;
    }
    final now = Map.of(_waiting);
    final closed = onFound(now.values.toList());
    if (closed == null) return;
    _waiting.clear();
    _showing.addAll(now.keys);
    void ended() {
      _showing.clear();
      for (final key in now.keys) {
        _wentAway.remove(key);
      }
    }

    closed.then((end) {
      final away = now.keys.any(_wentAway.contains);
      ended();
      final read = switch (end) {
        NoticeEnd.answered => true,
        NoticeEnd.timedOut => !away,
        NoticeEnd.pushedOff => false,
      };
      if (read) return _markTold(now.keys);
      // Pushed off by another message, or its time ran out while
      // nobody could see it: it comes back, after the other message.
      if (!_running) return null;
      now.addAll(_waiting);
      _waiting
        ..clear()
        ..addAll(now);
      _tellWaiting();
      return null;
    }, onError: (Object _) => ended());
  }

  Future<void> _markTold(Iterable<String> keys) async {
    final p = await SharedPreferences.getInstance();
    final told = p.getStringList(toldKey) ?? <String>[];
    final add = keys.where((k) => !told.contains(k)).toList();
    if (add.isEmpty) return;
    told.addAll(add);
    await _save(p, told);
  }

  static Future<void> _save(SharedPreferences p, List<String> told) =>
      p.setStringList(
        toldKey,
        told.length > mostTold ? told.sublist(told.length - mostTold) : told,
      );

  /// What a server is remembered by: its certificate, else its address.
  static String keyOf(FoundServer s) {
    final f = _hex(s.fingerprint);
    return f.isNotEmpty ? 'cert:$f' : 'at:${s.host.toLowerCase()}:${s.port}';
  }

  static String _hex(String? f) =>
      (f ?? '').toLowerCase().replaceAll(RegExp('[^0-9a-f]'), '');

  static const _thisComputer = {'localhost', '127.0.0.1', '::1'};

  /// Whether [s] is in [list]: the same certificate, a relay address for
  /// its site, or the same address and port (this computer by any of its
  /// own names).
  static bool isKnown(FoundServer s, Iterable<ServerEntry> list) {
    final f = _hex(s.fingerprint);
    final host = s.host.toLowerCase();
    for (final e in list) {
      if (f.isNotEmpty && _hex(e.fingerprint) == f) return true;
      // Added for remote access, through a relay: its site ID is the
      // start of the server's certificate fingerprint.
      final relay = RelayAddress.parse(e.address);
      if (relay != null) {
        if (f.isNotEmpty && relay.matches(f)) return true;
        continue;
      }
      final Uri u;
      try {
        u = serverUri(e.address);
      } catch (_) {
        continue; // An address that can't be read.
      }
      if (u.port != s.port) continue;
      final h = u.host.toLowerCase();
      if (h == host) return true;
      if (s.thisComputer && _thisComputer.contains(h)) return true;
    }
    return false;
  }
}

/// How a notice of a new server went ([ServerScout.onFound]).
enum NoticeEnd {
  /// The user added the server, or closed the notice.
  answered,

  /// It stayed its full time.
  timedOut,

  /// Another message took its place before it could be read.
  pushedOff,
}

/// "Found a new server on this network: Depot (192.168.1.20)", or for
/// several, "Found 3 new servers on this network."
String newServersMessage(List<FoundServer> found) {
  if (found.length == 1) return newServerMessage(found.single);
  final here = found.every((s) => s.thisComputer)
      ? 'this computer'
      : 'this network';
  return 'Found ${found.length} new servers on $here.';
}

/// "Found a new server on this network: Depot (192.168.1.20)".
String newServerMessage(FoundServer s) {
  if (s.thisComputer) {
    return s.name.isEmpty
        ? 'Found a new server on this computer.'
        : 'Found a new server on this computer: ${s.name}';
  }
  return s.name.isEmpty
      ? 'Found a new server on this network: ${s.address}'
      : 'Found a new server on this network: ${s.name} (${s.address})';
}
