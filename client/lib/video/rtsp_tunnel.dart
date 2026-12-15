import 'dart:async';
import 'dart:io';

import '../api/client.dart';

/// [text] with the sign-in taken out of any rtsp:// address in it, and
/// the session [token] wherever else it shows, so an error shown on a
/// video wall or in a screenshot never gives the session away.
String withoutSignIn(String text, String? token) {
  var out = text.replaceAllMapped(
    RegExp(r'(rtsps?://)[^/@\s]+@', caseSensitive: false),
    (m) => m[1]!,
  );
  if (token != null && token.isNotEmpty) {
    for (final t in {token, Uri.encodeComponent(token)}) {
      out = out.replaceAll(t, '…');
    }
  }
  return out;
}

/// Lets the media player read live video over the server's RTSPS port
/// without handling the server's certificate itself.
///
/// The player connects to plain RTSP on 127.0.0.1; each connection is
/// carried over TLS to the media server, accepting only the server's pinned
/// certificate. The player still signs in to the media server with the
/// user's name and session token, so other programs on this computer gain
/// nothing from the local port.
class RtspTunnel {
  RtspTunnel._(this._server, this._client, this._port) {
    _server.listen(_handle);
  }

  final ServerSocket _server;
  final ApiClient _client;
  final int _port;

  static final _open = Expando<Future<RtspTunnel>>();

  /// The tunnel for [client]'s media server on [port], started on first use.
  static Future<RtspTunnel> forClient(ApiClient client, int port) {
    final have = _open[client];
    if (have != null) return have;
    final started = ServerSocket.bind(
      InternetAddress.loopbackIPv4,
      0,
    ).then((s) => RtspTunnel._(s, client, port));
    _open[client] = started;
    // A failed start is tried again next time.
    started.then<void>((_) {}, onError: (Object e) => _open[client] = null);
    return started;
  }

  /// The local URL the player opens for media [path], such as "cam1_lo".
  Uri url(String path) => Uri(
    scheme: 'rtsp',
    userInfo:
        '${Uri.encodeComponent(_client.username ?? '')}:'
        '${Uri.encodeComponent(_client.token ?? '')}',
    host: '127.0.0.1',
    port: _server.port,
    path: '/$path',
  );

  Future<void> _handle(Socket local) async {
    SecureSocket? remote;
    try {
      remote = await SecureSocket.connect(
        _client.base.host,
        _port,
        context: _client.tlsContext,
        onBadCertificate: _client.trusts,
        timeout: const Duration(seconds: 10),
      );
      remote.setOption(SocketOption.tcpNoDelay, true);
      local.setOption(SocketOption.tcpNoDelay, true);
      final up = local.cast<List<int>>().pipe(remote);
      final down = remote.cast<List<int>>().pipe(local);
      await Future.any([up, down]);
    } catch (_) {
      // The player sees the connection close and tries again.
    } finally {
      remote?.destroy();
      local.destroy();
    }
  }
}
