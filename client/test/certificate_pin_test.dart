// A server's pinned certificate is checked on every connection, not only
// when the computer does not trust the certificate: a TLS inspection
// proxy, or any certificate authority the computer trusts, must not get
// the session token by presenting a certificate of its own.
import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/video/rtsp_tunnel.dart';
import 'package:flutter_test/flutter_test.dart';

/// The fingerprint of test/fixtures/test.crt, the genuine server's.
const testFingerprint =
    '4dfb70144de2d8426db3e500d194b1f7e2a5a7b727b4138fa5767b1192a2c50a';

const _fixtures = 'test/fixtures';

SecurityContext _identity(String name) {
  final key = name == 'test' ? 'test.key' : '$name.key';
  return SecurityContext()
    ..useCertificateChain('$_fixtures/$name.crt')
    ..usePrivateKey('$_fixtures/$key');
}

/// An HTTPS server with the genuine certificate ('test') or one a trusted
/// authority signed ('impostor'), noting what reached it.
class _Server {
  _Server(this.server);

  final HttpServer server;
  final seen = <String>[];

  static Future<_Server> start(String cert) async {
    final s = _Server(
      await HttpServer.bindSecure(
        InternetAddress.loopbackIPv4,
        0,
        _identity(cert),
      ),
    );
    s.server.listen((req) {
      s.seen.add(
        '${req.uri.path} ${req.headers.value(HttpHeaders.authorizationHeader)}',
      );
      req.response.headers.contentType = ContentType.json;
      req.response.write(
        jsonEncode(switch (req.uri.path) {
          '/api/v1/cameras' => {'cameras': []},
          '/api/v1/status' => {'available': false, 'streams': []},
          _ => {'needed': false},
        }),
      );
      req.response.close();
    });
    return s;
  }

  Uri get base => Uri.parse('https://127.0.0.1:${server.port}');

  Future<void> stop() => server.close(force: true);
}

/// A TLS port that notes every byte that reaches it, as the media server's
/// RTSPS port would get the player's sign-in.
class _TlsPort {
  _TlsPort(this.server);

  final SecureServerSocket server;
  final received = <int>[];

  static Future<_TlsPort> start(String cert) async {
    final p = _TlsPort(
      await SecureServerSocket.bind(
        InternetAddress.loopbackIPv4,
        0,
        _identity(cert),
      ),
    );
    p.server.listen(
      (s) => s.listen((data) {
        p.received.addAll(data);
        s.add(data);
      }, onError: (_) {}),
      onError: (_) {},
    );
    return p;
  }

  Future<void> stop() => server.close();
}

/// Sends [text] through the tunnel's local port; returns what came back
/// before the connection closed or [wait] passed.
Future<String> _through(RtspTunnel t, String text, {Duration? wait}) async {
  final local = await Socket.connect(
    InternetAddress.loopbackIPv4,
    t.url('cam1_hi').port,
  );
  final got = <int>[];
  final done = Completer<void>();
  local.listen(
    got.addAll,
    onDone: () => done.isCompleted ? null : done.complete(),
    onError: (_) => done.isCompleted ? null : done.complete(),
  );
  // The tunnel may hang up before it reads what was sent.
  unawaited(local.done.then((_) {}, onError: (_) {}));
  local.add(utf8.encode(text));
  await done.future.timeout(
    wait ?? const Duration(seconds: 5),
    onTimeout: () {},
  );
  local.destroy();
  return utf8.decode(got, allowMalformed: true);
}

void main() {
  setUpAll(() {
    // A managed computer: its trust store holds a TLS inspection root, so
    // the impostor's certificate passes the usual checks.
    SecurityContext.defaultContext.setTrustedCertificates(
      '$_fixtures/inspection-ca.crt',
    );
  });

  group('a server with a pinned certificate', () {
    test('is reached when it shows that certificate', () async {
      final s = await _Server.start('test');
      addTearDown(s.stop);
      final c = ApiClient(s.base, pinnedFingerprint: testFingerprint)
        ..token = 'secret';
      addTearDown(c.close);
      expect(await c.cameras(), isEmpty);
      expect(s.seen, ['/api/v1/cameras Bearer secret']);
    });

    test('refuses another certificate, even one the computer trusts', () async {
      final s = await _Server.start('impostor');
      addTearDown(s.stop);
      final c = ApiClient(s.base, pinnedFingerprint: testFingerprint)
        ..token = 'secret';
      addTearDown(c.close);
      await expectLater(
        c.cameras(),
        throwsA(
          isA<UntrustedCertificate>().having(
            (e) => e.changed,
            'changed',
            isTrue,
          ),
        ),
      );
      // Nor do live events or the sign-in go there.
      await expectLater(c.events().drain<void>(), throwsA(anything));
      await expectLater(
        c.login('john', 'password'),
        throwsA(isA<UntrustedCertificate>()),
      );
      expect(s.seen, isEmpty, reason: 'nothing, the token least of all');
    });

    test('refuses it for clip exports too', () async {
      final s = await _Server.start('impostor');
      addTearDown(s.stop);
      final c = ApiClient(s.base, pinnedFingerprint: testFingerprint)
        ..token = 'secret';
      addTearDown(c.close);
      final out = File(
        '${Directory.systemTemp.createTempSync('pin').path}/clip.mp4',
      ).openWrite();
      addTearDown(out.close);
      final now = DateTime.now();
      await expectLater(
        c.exportClip(1, now.subtract(const Duration(minutes: 1)), now, out),
        throwsA(isA<UntrustedCertificate>()),
      );
      expect(s.seen, isEmpty);
    });

    test('refuses it for live video over RTSPS', () async {
      final genuine = await _TlsPort.start('test');
      final impostor = await _TlsPort.start('impostor');
      addTearDown(genuine.stop);
      addTearDown(impostor.stop);
      const hello = 'OPTIONS rtsp://127.0.0.1/cam1_hi RTSP/1.0\r\n\r\n';

      final good = ApiClient(
        Uri.parse('https://127.0.0.1:1'),
        pinnedFingerprint: testFingerprint,
      )..token = 'secret';
      addTearDown(good.close);
      final t1 = await RtspTunnel.forClient(good, genuine.server.port);
      expect(
        await _through(t1, hello, wait: const Duration(seconds: 1)),
        hello,
      );

      final bad = ApiClient(
        Uri.parse('https://127.0.0.1:1'),
        pinnedFingerprint: testFingerprint,
      )..token = 'secret';
      addTearDown(bad.close);
      final t2 = await RtspTunnel.forClient(bad, impostor.server.port);
      expect(await _through(t2, hello), isEmpty);
      expect(impostor.received, isEmpty);
    });
  });

  group('a server with no pin yet', () {
    test('asks to trust its own certificate, as before', () async {
      final s = await _Server.start('test');
      addTearDown(s.stop);
      final c = ApiClient(s.base);
      addTearDown(c.close);
      await expectLater(
        c.setupInfo(),
        throwsA(
          isA<UntrustedCertificate>()
              .having((e) => e.fingerprint, 'fingerprint', testFingerprint)
              .having((e) => e.changed, 'changed', isFalse),
        ),
      );
      expect(s.seen, isEmpty);
    });

    test('is reached as before when the computer trusts it', () async {
      final s = await _Server.start('impostor');
      addTearDown(s.stop);
      final c = ApiClient(s.base);
      addTearDown(c.close);
      expect((await c.setupInfo()).needed, isFalse);
    });
  });

  group('through a relay', () {
    // The relay's own certificate is a public one the computer trusts;
    // the inspection root stands in for that here.
    Future<RelayTunnel> relayTo(_Server server, {String? site}) async {
      final relay = await SecureServerSocket.bind(
        InternetAddress.loopbackIPv4,
        0,
        _identity('impostor'),
      );
      addTearDown(relay.close);
      relay.listen((c) {
        final head = <int>[];
        late StreamSubscription<List<int>> sub;
        sub = c.listen((data) async {
          head.addAll(data);
          final text = latin1.decode(head);
          final end = text.indexOf('\r\n\r\n');
          if (end < 0) return;
          sub.pause();
          final back = await Socket.connect(
            InternetAddress.loopbackIPv4,
            server.server.port,
          );
          c.write(
            'HTTP/1.1 101 Switching Protocols\r\n'
            'Upgrade: amax-relay\r\nConnection: Upgrade\r\n\r\n',
          );
          if (head.length > end + 4) back.add(head.sublist(end + 4));
          back.listen(c.add, onDone: c.destroy, onError: (_) => c.destroy());
          sub
            ..onData(back.add)
            ..onDone(back.destroy);
          sub.resume();
        }, onError: (_) {});
      }, onError: (_) {});
      final t = await RelayTunnel.open(
        RelayAddress(
          '127.0.0.1',
          relay.port,
          site ?? testFingerprint.substring(0, 20),
        ),
      );
      addTearDown(t.close);
      return t;
    }

    test('reaches the server whose certificate the address names', () async {
      final s = await _Server.start('test');
      addTearDown(s.stop);
      final t = await relayTo(s);
      final c = ApiClient(t.base, tunnel: t)..token = 'secret';
      expect((await c.status()).available, isFalse);
      expect(s.seen, ['/api/v1/status Bearer secret']);
    });

    test('refuses any other server, even one the computer trusts', () async {
      final s = await _Server.start('impostor');
      addTearDown(s.stop);
      final t = await relayTo(s);
      final c = ApiClient(t.base, tunnel: t)..token = 'secret';
      await expectLater(
        c.status(),
        throwsA(
          isA<ApiException>().having(
            (e) => e.message,
            'message',
            contains('not the one it names'),
          ),
        ),
      );
      expect(s.seen, isEmpty);
    });
  });
}
