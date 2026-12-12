import 'dart:convert';

import 'package:shared_preferences/shared_preferences.dart';

import 'saved.dart';

/// One server the app remembers: its address (or relay address), the
/// certificate the user trusted for it, and the username last used.
/// Passwords and session tokens are never saved.
class ServerEntry {
  const ServerEntry({
    required this.slot,
    this.name = '',
    this.address = '',
    this.fingerprint,
    this.username = '',
  });

  /// A number that stays with the server while it is in the list, and is
  /// never given to another one. Cameras from several servers are told
  /// apart by it, so saved views keep pointing at the right cameras.
  final int slot;

  /// What the user calls the server, such as "Head office"; empty shows
  /// the address.
  final String name;
  final String address;
  final String? fingerprint;
  final String username;

  /// The name to show: [name], else the address.
  String get label => name.trim().isNotEmpty ? name.trim() : address;

  ServerEntry copyWith({
    String? name,
    String? address,
    String? Function()? fingerprint,
    String? username,
  }) => ServerEntry(
    slot: slot,
    name: name ?? this.name,
    address: address ?? this.address,
    fingerprint: fingerprint != null ? fingerprint() : this.fingerprint,
    username: username ?? this.username,
  );

  SavedServer get saved => SavedServer(
    address: address,
    fingerprint: fingerprint,
    username: username,
  );

  Map<String, dynamic> toJson() => {
    'slot': slot,
    'name': name,
    'address': address,
    'fingerprint': ?fingerprint,
    'username': username,
  };

  factory ServerEntry.fromJson(Map<String, dynamic> j) => ServerEntry(
    slot: (j['slot'] as num?)?.toInt() ?? 0,
    name: j['name'] as String? ?? '',
    address: j['address'] as String? ?? '',
    fingerprint: j['fingerprint'] as String?,
    username: j['username'] as String? ?? '',
  );
}

/// The servers the app remembers, in the order the user added them.
class ServerBook {
  ServerBook([List<ServerEntry> servers = const [], int next = 0])
    : servers = List.of(servers),
      _next = [
        next,
        for (final s in servers) s.slot + 1,
      ].reduce((a, b) => a > b ? a : b);

  final List<ServerEntry> servers;

  /// The next slot to give out; slots of removed servers are not reused.
  int _next;

  static const _key = 'servers.list';

  /// Loads the list. A copy of the app from before it knew several
  /// servers kept one; that one becomes the first entry.
  static Future<ServerBook> load() async {
    final p = await SharedPreferences.getInstance();
    final text = p.getString(_key);
    if (text != null) {
      try {
        return ServerBook.decode(text);
      } catch (_) {
        // A damaged list: start again from the single saved server.
      }
    }
    final one = await SavedServer.load();
    if (one.address.isEmpty) return ServerBook();
    return ServerBook([
      ServerEntry(
        slot: 0,
        address: one.address,
        fingerprint: one.fingerprint,
        username: one.username,
      ),
    ]);
  }

  factory ServerBook.decode(String text) {
    final j = (jsonDecode(text) as Map).cast<String, dynamic>();
    return ServerBook([
      for (final e in j['servers'] as List? ?? const [])
        ServerEntry.fromJson((e as Map).cast<String, dynamic>()),
    ], (j['next'] as num?)?.toInt() ?? 0);
  }

  String encode() => jsonEncode({
    'next': _next,
    'servers': [for (final s in servers) s.toJson()],
  });

  Future<void> save() async {
    final p = await SharedPreferences.getInstance();
    await p.setString(_key, encode());
    // Keep the single-server keys too, for the first entry, so an older
    // copy of the app still finds its server.
    if (servers.isNotEmpty) await servers.first.saved.save();
  }

  ServerEntry? bySlot(int slot) =>
      servers.where((s) => s.slot == slot).firstOrNull;

  /// The entry for [address], if the list has it.
  ServerEntry? byAddress(String address) {
    final a = address.trim().toLowerCase();
    return servers
        .where((s) => s.address.trim().toLowerCase() == a)
        .firstOrNull;
  }

  /// Adds a new server with a slot no server has had.
  ServerEntry add({
    required String address,
    String name = '',
    String? fingerprint,
    String username = '',
  }) {
    final e = ServerEntry(
      slot: _next++,
      name: name,
      address: address,
      fingerprint: fingerprint,
      username: username,
    );
    servers.add(e);
    return e;
  }

  /// Replaces the entry with the same slot.
  void update(ServerEntry entry) {
    final i = servers.indexWhere((s) => s.slot == entry.slot);
    if (i >= 0) servers[i] = entry;
  }

  void remove(int slot) => servers.removeWhere((s) => s.slot == slot);
}
