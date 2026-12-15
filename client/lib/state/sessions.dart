import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/models.dart';
import 'servers.dart';

/// Opens a client for a server; replaced in tests.
typedef ClientFactory = ApiClient Function(Uri base, String? fingerprint);

ApiClient defaultClientFactory(Uri base, String? fingerprint) =>
    ApiClient(base, pinnedFingerprint: fingerprint);

/// Opens a client for a server behind a relay; replaced in tests.
typedef RelayClientFactory = Future<ApiClient> Function(RelayAddress address);

Future<ApiClient> defaultRelayClientFactory(RelayAddress address) async {
  final tunnel = await RelayTunnel.open(address);
  return ApiClient(tunnel.base, tunnel: tunnel);
}

/// One server the user is signed in to.
class Session {
  const Session(this.entry, this.client, this.user);

  final ServerEntry entry;
  final ApiClient client;
  final User user;
}

/// The saved servers and which of them the user is signed in to.
class Sessions extends ChangeNotifier {
  Sessions(
    this.book, {
    this.clientFactory = defaultClientFactory,
    this.relayClientFactory = defaultRelayClientFactory,
    this.persist = true,
  });

  final ServerBook book;
  final ClientFactory clientFactory;
  final RelayClientFactory relayClientFactory;

  /// False in tests: the list is not written to the device.
  final bool persist;

  final Map<int, Session> _bySlot = {};
  final Map<int, StreamSubscription<void>> _watching = {};

  /// The server whose sign-in ended by itself (it expired, or the user
  /// was signed out elsewhere) since the app last looked, so it can say
  /// so; the app sets it back to null once it has.
  ServerEntry? ended;

  /// Signs out of a server as soon as it turns the session down.
  void _watch(Session s) {
    final slot = s.entry.slot;
    _watching.remove(slot)?.cancel();
    _watching[slot] = s.client.onSessionEnded.listen((_) {
      final now = _bySlot[slot];
      if (now == null || now.client != s.client) return;
      ended = now.entry;
      signOut(slot);
    });
  }

  /// The servers signed in to, in slot order (home first).
  List<Session> get signedIn =>
      _bySlot.values.toList()
        ..sort((a, b) => a.entry.slot.compareTo(b.entry.slot));

  Session? session(int slot) => _bySlot[slot];

  Future<void> _save() async {
    if (persist) await book.save();
  }

  /// Remembers a server the user just signed in to, from the sign-in
  /// form's [saved] details; adds it to the list when it is new.
  Future<Session> signedInTo(
    ServerEntry? entry,
    ({String address, String? fingerprint, String username}) saved,
    ApiClient client,
    User user,
  ) async {
    final known = entry ?? book.byAddress(saved.address);
    final e = known == null
        ? book.add(
            address: saved.address,
            fingerprint: saved.fingerprint,
            username: saved.username,
          )
        : known.copyWith(
            address: saved.address,
            fingerprint: () => saved.fingerprint,
            username: saved.username,
          );
    book.update(e);
    await _save();
    final old = _bySlot[e.slot];
    if (old != null && old.client != client) old.client.close();
    final s = Session(e, client, user);
    _bySlot[e.slot] = s;
    _watch(s);
    notifyListeners();
    return s;
  }

  /// Signs in to every saved server not signed in yet with the same
  /// username and password. Returns, by slot, why the servers that did
  /// not sign in did not; a server whose certificate is not trusted yet,
  /// or that asks for an authenticator code, needs signing in on its own.
  Future<Map<int, String>> signInAll(String username, String password) async {
    final failed = <int, String>{};
    await Future.wait([
      for (final e in book.servers)
        if (!_bySlot.containsKey(e.slot))
          _signIn(e, username, password).then(
            (_) {},
            onError: (Object err) {
              failed[e.slot] = switch (err) {
                UntrustedCertificate() =>
                  'Sign in to this server on its own first, to check its '
                      'certificate.',
                TwoFactorRequired() => 'This account needs an authenticator code: sign in on its own.',
                _ => errorText(err),
              };
            },
          ),
    ]);
    return failed;
  }

  Future<void> _signIn(ServerEntry e, String username, String password) async {
    ApiClient? client;
    try {
      final relay = RelayAddress.parse(e.address);
      client = relay != null
          ? await relayClientFactory(relay)
          : clientFactory(serverUri(e.address), e.fingerprint);
      final user = await client.login(username.trim(), password);
      await signedInTo(
        e,
        (
          address: e.address,
          fingerprint: relay != null ? null : e.fingerprint,
          username: username.trim(),
        ),
        client,
        user,
      );
    } catch (_) {
      client?.close();
      rethrow;
    }
  }

  /// Signs out of one server.
  Future<void> signOut(int slot) async {
    final s = _bySlot.remove(slot);
    _watching.remove(slot)?.cancel();
    notifyListeners();
    await _close(s);
  }

  /// Signs out of every server.
  Future<void> signOutAll() async {
    final all = _bySlot.values.toList();
    _bySlot.clear();
    for (final w in _watching.values) {
      w.cancel();
    }
    _watching.clear();
    notifyListeners();
    await Future.wait(all.map(_close));
  }

  /// Ends every sign-in on its server as the app closes, so the session
  /// tokens stop working at once rather than in 12 hours. Waits at most
  /// [timeout], so a server that does not answer never holds the app
  /// open; the list is left as it is, as the app is going away.
  Future<void> endAllOnExit({
    Duration timeout = const Duration(seconds: 2),
  }) async {
    final all = _bySlot.values.toList();
    if (all.isEmpty) return;
    await Future.wait([
      for (final s in all) s.client.logout().catchError((Object _) {}),
    ]).timeout(timeout, onTimeout: () => const []);
  }

  Future<void> _close(Session? s) async {
    if (s == null) return;
    try {
      await s.client.logout();
    } catch (_) {
      // The session ends on the server when it expires anyway.
    }
    s.client.close();
  }

  /// Signs out of a server and forgets it.
  Future<void> forget(int slot) async {
    book.remove(slot);
    await _save();
    await signOut(slot);
  }

  /// Gives a server the name cameras are grouped under.
  Future<void> rename(int slot, String name) async {
    final e = book.bySlot(slot);
    if (e == null) return;
    final renamed = e.copyWith(name: name.trim());
    book.update(renamed);
    final s = _bySlot[slot];
    if (s != null) _bySlot[slot] = Session(renamed, s.client, s.user);
    await _save();
    notifyListeners();
  }
}
