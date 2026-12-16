import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:flutter_test/flutter_test.dart';

import 'client_test.dart' show testFingerprint;

/// A server that notes what the app sends when it signs in, lists who is
/// signed in and ends sessions, or (with [older]) knows none of it.
Future<(HttpServer, List<Map<String, Object?>>)> sessionServer({
  bool older = false,
}) async {
  final ctx = SecurityContext()
    ..useCertificateChain('test/fixtures/test.crt')
    ..usePrivateKey('test/fixtures/test.key');
  final server = await HttpServer.bindSecure(
    InternetAddress.loopbackIPv4,
    0,
    ctx,
  );
  final seen = <Map<String, Object?>>[];
  server.listen((req) async {
    final res = req.response;
    final body = await utf8.decodeStream(req);
    seen.add({
      'path': '${req.method} ${req.uri.path}',
      'client': req.headers.value('X-Amax-Client'),
      'confirm': req.headers.value('X-Confirm-Password'),
      'body': body.isEmpty ? null : jsonDecode(body),
    });
    switch ('${req.method} ${req.uri.path}') {
      case 'POST /api/v1/auth/login':
        res.headers.contentType = ContentType.json;
        res.write(
          jsonEncode({
            'token': 't0k',
            'user': {'id': 1, 'username': 'john', 'role': 'admin'},
          }),
        );
      case 'GET /api/v1/sessions' when !older:
        res.headers.contentType = ContentType.json;
        res.write(
          jsonEncode({
            'sessions': [
              {
                'id': 'aaaaaaaaaaaaaaaaaaaaaaaa',
                'user_id': 2,
                'username': 'amy',
                'role': 'viewer',
                'client': 'Amax app 0.22; Windows',
                'device': 'FRONT-DESK',
                'ip': '10.0.0.5',
                'signed_in_at': '2026-12-14T08:00:00Z',
                'last_used_at': '2026-12-16T11:57:00Z',
                'expires_at': '2027-01-13T08:00:00Z',
                'live_streams': 3,
                'cameras': [1, 2],
                'this': false,
              },
            ],
          }),
        );
      case 'POST /api/v1/sessions/end' when !older:
        res.headers.contentType = ContentType.json;
        res.write(jsonEncode({'ended': 1}));
      default:
        // An older server: Go's plain-text 404.
        res.statusCode = 404;
        res.write('404 page not found');
    }
    await res.close();
  });
  return (server, seen);
}

void main() {
  test('signing in names the app and the computer', () async {
    final (server, seen) = await sessionServer();
    addTearDown(() => server.close(force: true));
    final c = ApiClient(
      Uri.parse('https://127.0.0.1:${server.port}'),
      pinnedFingerprint: testFingerprint,
    );
    addTearDown(c.close);
    final oldName = ApiClient.deviceName;
    addTearDown(() => ApiClient.deviceName = oldName);
    ApiClient.deviceName = 'FRONT-DESK';
    await c.login('john', 'right');
    expect(seen.single['client'], ApiClient.clientName);
    expect(ApiClient.clientName, startsWith('Amax app'));
    expect((seen.single['body'] as Map)['device'], 'FRONT-DESK');

    final rows = await c.signedInSessions();
    expect(rows.single.username, 'amy');
    expect(rows.single.device, 'FRONT-DESK');
    expect(rows.single.cameras, [1, 2]);
    expect(rows.single.liveStreams, 3);
    expect(rows.single.signedInAt.isUtc, isFalse);

    expect(
      await c.endSessions(ids: ['aaaaaaaaaaaaaaaaaaaaaaaa'], password: 'pw'),
      1,
    );
    expect(seen.last['body'], {
      'ids': ['aaaaaaaaaaaaaaaaaaaaaaaa'],
    });
    expect(seen.last['confirm'], base64Url.encode(utf8.encode('pw')));
    await c.endSessions(allButMe: true, password: 'pw');
    expect(seen.last['body'], {'all_but_me': true});
  });

  test('a phone with no computer name sends none', () async {
    final (server, seen) = await sessionServer();
    addTearDown(() => server.close(force: true));
    final c = ApiClient(
      Uri.parse('https://127.0.0.1:${server.port}'),
      pinnedFingerprint: testFingerprint,
    );
    addTearDown(c.close);
    final oldName = ApiClient.deviceName;
    addTearDown(() => ApiClient.deviceName = oldName);
    ApiClient.deviceName = '';
    await c.login('john', 'right');
    expect((seen.single['body'] as Map).containsKey('device'), isFalse);
  });

  test('an older server has no list: NotOnServer', () async {
    final (server, _) = await sessionServer(older: true);
    addTearDown(() => server.close(force: true));
    final c = ApiClient(
      Uri.parse('https://127.0.0.1:${server.port}'),
      pinnedFingerprint: testFingerprint,
    );
    addTearDown(c.close);
    await c.login('john', 'right');
    await expectLater(c.signedInSessions(), throwsA(isA<NotOnServer>()));
  });
}
