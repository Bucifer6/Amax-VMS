import 'dart:async';
import 'dart:io';
import 'dart:math';

import '../api/client.dart';

/// Lets the video player fetch recordings without handling the server's
/// certificate or the user's credentials itself.
///
/// The player reads plain HTTP from 127.0.0.1; this proxy forwards each
/// request over the pinned HTTPS connection with the user's login. Only
/// requests carrying a random secret in their path are served, so other
/// programs on the same computer can't use it.
class PlaybackProxy {
  PlaybackProxy._(this._server, this._secret, this._client, this._port) {
    _server.listen(_handle);
  }

  final HttpServer _server;
  final String _secret;
  final ApiClient _client;
  final int _port;

  static Future<PlaybackProxy> start(ApiClient client, int playbackPort) async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final rnd = Random.secure();
    final secret = List.generate(
      32,
      (_) => rnd.nextInt(256),
    ).map((b) => b.toRadixString(16).padLeft(2, '0')).join();
    return PlaybackProxy._(server, secret, client, playbackPort);
  }

  /// The local URL the player opens for a server playback [url].
  Uri local(Uri url) => Uri(
    scheme: 'http',
    host: '127.0.0.1',
    port: _server.port,
    path: '/$_secret${url.path}',
    query: url.query,
  );

  Future<void> _handle(HttpRequest req) async {
    final res = req.response;
    final prefix = '/$_secret/';
    if (req.method != 'GET' ||
        !req.uri.path.startsWith(prefix) ||
        req.uri.path.substring(prefix.length) != 'get') {
      res.statusCode = HttpStatus.notFound;
      await res.close();
      return;
    }
    final upstream = _client.base.replace(
      port: _port,
      path: '/get',
      query: req.uri.query,
    );
    var started = false;
    try {
      final up = await _client.openPlayback(upstream);
      started = true;
      res.statusCode = up.statusCode;
      final type = up.headers.contentType;
      if (type != null) res.headers.contentType = type;
      res.headers.set('Accept-Ranges', 'none');
      await res.addStream(up);
    } catch (_) {
      if (!started) res.statusCode = HttpStatus.badGateway;
    }
    try {
      await res.close();
    } catch (_) {
      // The player went away mid-stream.
    }
  }

  Future<void> close() => _server.close(force: true);
}
