import 'dart:async';
import 'dart:convert';
import 'dart:io';

/// A server that answered on the local network.
class FoundServer {
  const FoundServer({
    required this.host,
    required this.port,
    this.name = '',
    this.version = '',
    this.setupNeeded = false,
    this.fingerprint = '',
    this.thisComputer = false,
  });

  final String host;
  final int port;
  final String name, version;

  /// The server has no account yet and waits for its first-run setup.
  final bool setupNeeded;

  /// SHA-256 of the server's certificate, as it said. Trusted without
  /// asking only for a server on this computer.
  final String fingerprint;

  /// The server runs on this computer.
  final bool thisComputer;

  /// What to type in the Server box to reach it.
  String get address => port == 7443 ? host : '$host:$port';

  String get title => thisComputer
      ? 'This computer${name.isEmpty ? '' : ' ($name)'}'
      : (name.isEmpty ? host : name);
}

/// Finds servers on this computer and the local network; replaced in tests.
typedef ServerFinder = Future<List<FoundServer>> Function();

/// The question servers answer; it must match the server's lan package.
const _question = 'AMAXVMS-DISCOVER/1';
const _questionSize = 128;

/// Asks on UDP port [port] of this computer and of the whole local
/// network which Amax VMS servers there are, and collects the answers
/// for [wait]. A server on this computer comes first.
Future<List<FoundServer>> findServers({
  int port = 7443,
  Duration wait = const Duration(milliseconds: 1500),
}) async {
  final RawDatagramSocket socket;
  try {
    socket = await RawDatagramSocket.bind(InternetAddress.anyIPv4, 0);
  } catch (_) {
    return const [];
  }
  socket.broadcastEnabled = true;
  final question = utf8.encode(_question.padRight(_questionSize));
  final found = <String, FoundServer>{};
  final sub = socket.listen((event) {
    if (event != RawSocketEvent.read) return;
    final d = socket.receive();
    if (d == null) return;
    final s = parseAnswer(d.data, d.address);
    if (s == null) return;
    // A server on this computer answers twice: on loopback and on the
    // network. Keep it once, as this computer.
    final key = s.fingerprint.isEmpty ? s.address : s.fingerprint;
    final had = found[key];
    if (had == null || (s.thisComputer && !had.thisComputer)) found[key] = s;
  });
  void send(String to) {
    try {
      socket.send(question, InternetAddress(to), port);
    } catch (_) {
      // No network, or broadcast not allowed: the other one may work.
    }
  }

  send('127.0.0.1');
  send('255.255.255.255');
  // UDP can drop a packet; ask the network once more.
  await Future<void>.delayed(const Duration(milliseconds: 400));
  send('255.255.255.255');
  await Future<void>.delayed(wait);
  await sub.cancel();
  socket.close();
  final list = found.values.toList()
    ..sort((a, b) {
      if (a.thisComputer != b.thisComputer) return a.thisComputer ? -1 : 1;
      return a.title.compareTo(b.title);
    });
  return list;
}

/// The most characters of a server's name kept from its answer: anything
/// on the network can answer, with any name it likes.
const mostNameLength = 64;

/// [name] cut to [mostNameLength] characters, with "…" when cut.
String shortName(String name) {
  final runes = name.trim().runes.toList();
  return runes.length <= mostNameLength
      ? String.fromCharCodes(runes)
      : '${String.fromCharCodes(runes.take(mostNameLength - 1))}…';
}

/// Reads one server's answer, or null if it isn't one.
FoundServer? parseAnswer(List<int> data, InternetAddress from) {
  try {
    final j = jsonDecode(utf8.decode(data));
    if (j is! Map || j['service'] != 'amaxvms') return null;
    final local = from.isLoopback;
    return FoundServer(
      host: local ? 'localhost' : from.address,
      port: (j['port'] as num?)?.toInt() ?? 7443,
      name: shortName(j['name'] as String? ?? ''),
      version: j['version'] as String? ?? '',
      setupNeeded: j['setup_needed'] == true,
      fingerprint: j['fingerprint'] as String? ?? '',
      thisComputer: local,
    );
  } catch (_) {
    return null;
  }
}
