import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

/// A server reached through a relay: `relay.example.com/SITE-ID`. The
/// site ID is the start of the server certificate's SHA-256 fingerprint,
/// so the app can check it reached the right server by itself.
class RelayAddress {
  const RelayAddress(this.host, this.port, this.siteId);

  final String host;
  final int port;
  final String siteId;

  /// Reads a relay address, or a server's QR code link, or returns null
  /// for an ordinary address.
  static RelayAddress? parse(String input) {
    final link = PairLink.parse(input);
    if (link != null) return parse(link.address);
    var text = input.trim();
    if (text.startsWith('relay://')) text = text.substring(8);
    if (text.startsWith('https://')) text = text.substring(8);
    final slash = text.indexOf('/');
    if (slash <= 0) return null;
    final site = text.substring(slash + 1).toLowerCase().replaceAll('/', '');
    if (!RegExp(r'^[0-9a-f]{20}$').hasMatch(site)) return null;
    final hostPort = Uri.tryParse('https://${text.substring(0, slash)}');
    if (hostPort == null || hostPort.host.isEmpty) return null;
    return RelayAddress(
      hostPort.host,
      hostPort.hasPort ? hostPort.port : 443,
      site,
    );
  }

  /// Whether a certificate fingerprint belongs to this site.
  bool matches(String fingerprint) =>
      fingerprint.toLowerCase().startsWith(siteId);
}

/// What a server's QR code holds: `amaxvms://add?relay=…&site=…&name=…`.
/// Nothing in it is secret; people still sign in with their own account.
class PairLink {
  const PairLink({required this.relay, required this.siteId, this.name = ''});

  /// The relay, as host or host:port.
  final String relay;

  /// The site ID, which pins the server's certificate.
  final String siteId;

  /// The server's name, to show while adding it.
  final String name;

  /// The address the app keeps for the site: `relay/site`.
  String get address => '$relay/$siteId';

  /// Reads a QR code or pasted link; null if it is not a server's link.
  static PairLink? parse(String input) {
    final text = input.trim();
    if (!text.toLowerCase().startsWith('amaxvms://')) return null;
    final uri = Uri.tryParse(text);
    if (uri == null || uri.host != 'add') return null;
    final relay = uri.queryParameters['relay']?.trim() ?? '';
    final site = uri.queryParameters['site']?.trim().toLowerCase() ?? '';
    if (!RegExp(r'^[0-9a-f]{20}$').hasMatch(site)) return null;
    // A host name with an optional port, nothing else.
    if (!RegExp(r'^[A-Za-z0-9.\-]+(:[0-9]{1,5})?$').hasMatch(relay)) {
      return null;
    }
    var name = (uri.queryParameters['name'] ?? '').trim();
    name = name.replaceAll(RegExp(r'[\x00-\x1f\x7f]'), '');
    if (name.length > 60) name = name.substring(0, 60);
    return PairLink(relay: relay, siteId: site, name: name);
  }
}

/// Local ports that lead through the relay to the server's API and media
/// ports. Everything the app sends stays encrypted end to end: it speaks
/// TLS to the server, and the relay only passes the bytes along.
class RelayTunnel {
  RelayTunnel._(this.address, this._servers);

  final RelayAddress address;
  final Map<String, ServerSocket> _servers;
  final _open = <Socket>{};

  /// The last reason a connection through the relay failed.
  String? lastError;

  /// The server's ports the relay can open.
  static const ports = ['api', 'webrtc', 'hls', 'playback'];

  /// Opens a local port for each of the server's ports.
  static Future<RelayTunnel> open(
    RelayAddress address, {
    SecurityContext? context,
  }) async {
    final servers = <String, ServerSocket>{};
    for (final p in ports) {
      servers[p] = await ServerSocket.bind(InternetAddress.loopbackIPv4, 0);
    }
    final t = RelayTunnel._(address, servers);
    servers.forEach((name, s) => s.listen((c) => t._pipe(name, c, context)));
    return t;
  }

  /// The local port leading to one of the server's ports.
  int port(String name) => _servers[name]!.port;

  /// The local address the app uses as the server's.
  Uri get base => Uri(scheme: 'https', host: '127.0.0.1', port: port('api'));

  Future<void> _pipe(String name, Socket local, SecurityContext? ctx) async {
    _open.add(local);
    SecureSocket? remote;
    try {
      remote = await SecureSocket.connect(
        address.host,
        address.port,
        context: ctx,
        supportedProtocols: const ['http/1.1'],
        timeout: const Duration(seconds: 10),
      );
      _open.add(remote);
      remote.write(
        'GET /v1/connect/${address.siteId}/$name HTTP/1.1\r\n'
        'Host: ${address.host}\r\n'
        'Upgrade: amax-relay\r\nConnection: Upgrade\r\n\r\n',
      );
      final r = remote;
      final header = BytesBuilder(copy: false);
      var piping = false;
      final done = Completer<void>();
      void finish() {
        if (done.isCompleted) return;
        done.complete();
        local.destroy();
        r.destroy();
        _open
          ..remove(local)
          ..remove(r);
      }

      r.listen(
        (data) {
          if (piping) {
            local.add(data);
            return;
          }
          header.add(data);
          final bytes = header.toBytes();
          final end = _headerEnd(bytes);
          if (end < 0) {
            if (bytes.length > 8192) finish();
            return;
          }
          final head = latin1.decode(bytes.sublist(0, end));
          if (!head.startsWith('HTTP/1.1 101')) {
            final body = utf8.decode(bytes.sublist(end), allowMalformed: true);
            lastError = body.trim().isEmpty
                ? head.split('\r\n').first
                : body.trim();
            finish();
            return;
          }
          piping = true;
          if (end < bytes.length) local.add(bytes.sublist(end));
          local.listen(r.add, onDone: finish, onError: (_) => finish());
        },
        onDone: finish,
        onError: (_) => finish(),
      );
      await done.future;
    } catch (e) {
      lastError = 'Cannot reach the relay: $e';
      local.destroy();
      remote?.destroy();
      _open
        ..remove(local)
        ..remove(remote);
    }
  }

  static int _headerEnd(Uint8List b) {
    for (var i = 3; i < b.length; i++) {
      if (b[i - 3] == 13 && b[i - 2] == 10 && b[i - 1] == 13 && b[i] == 10) {
        return i + 1;
      }
    }
    return -1;
  }

  /// Closes the local ports and every open connection.
  Future<void> close() async {
    for (final s in _servers.values) {
      await s.close();
    }
    for (final s in _open.toList()) {
      s.destroy();
    }
    _open.clear();
  }
}
