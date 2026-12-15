import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:crypto/crypto.dart';
import 'package:amax_vms/video/playback_proxy.dart';
import 'package:flutter_test/flutter_test.dart';

const testFingerprint =
    '4dfb70144de2d8426db3e500d194b1f7e2a5a7b727b4138fa5767b1192a2c50a';

/// Completed when the app hangs up on the long export of camera 2.
Completer<void>? longExportStopped;

/// A small HTTPS server with the test certificate that mimics the VMS API.
Future<HttpServer> fakeServer() async {
  final ctx = SecurityContext()
    ..useCertificateChain('test/fixtures/test.crt')
    ..usePrivateKey('test/fixtures/test.key');
  final server = await HttpServer.bindSecure(
    InternetAddress.loopbackIPv4,
    0,
    ctx,
  );
  server.listen((req) async {
    final res = req.response;
    res.headers.contentType = ContentType.json;
    final auth = req.headers.value(HttpHeaders.authorizationHeader);
    switch ('${req.method} ${req.uri.path}') {
      case 'POST /api/v1/auth/login':
        final body = jsonDecode(await utf8.decodeStream(req)) as Map;
        if (body['password'] != 'right') {
          res.statusCode = 401;
          res.write(jsonEncode({'error': 'wrong username or password'}));
        } else {
          res.write(
            jsonEncode({
              'token': 't0k',
              'user': {'id': 1, 'username': body['username'], 'role': 'viewer'},
            }),
          );
        }
      case 'GET /api/v1/cameras' when auth == 'Bearer t0k':
        res.write(
          jsonEncode({
            'cameras': [
              {
                'id': 1,
                'name': 'Front',
                'manufacturer': 'Avigilon',
                'model': '3.0C-H3A-BO1-IR',
                'streams': [
                  {
                    'name': 'Primary',
                    'encoding': 'H264',
                    'width': 2048,
                    'height': 1536,
                    'frame_rate': 20,
                  },
                ],
              },
            ],
          }),
        );
      case 'GET /api/v1/events' when auth == 'Bearer t0k':
        res.headers.contentType = ContentType('text', 'event-stream');
        res.write(': connected\n\n');
        res.write(
          'event: camera.offline\ndata: ${jsonEncode({
            'id': 'e1',
            'type': 'camera.offline',
            'at': '2026-12-10T09:00:00Z',
            'camera_id': 1,
            'data': {'role': 'hi'},
          })}\n\n',
        );
      case 'POST /cam1_lo/whep'
          when auth == 'Basic ${base64Encode(utf8.encode('john:t0k'))}':
        final offer = await utf8.decodeStream(req);
        res.statusCode = 201;
        res.headers.contentType = ContentType('application', 'sdp');
        res.headers.set('Location', '/cam1_lo/whep/abc-123');
        res.write('answer-to:$offer');
      case 'GET /api/v1/cameras/1/export' when auth == 'Bearer t0k':
        if (req.uri.queryParameters['start']!.startsWith('2020')) {
          res.statusCode = 404;
          res.write(jsonEncode({'error': 'nothing was recorded in that time'}));
        } else {
          res.headers.contentType = ContentType('video', 'mp4');
          res.write('clip-bytes');
        }
      case 'GET /api/v1/cameras/2/export' when auth == 'Bearer t0k':
        // A long clip that keeps coming until the app hangs up.
        res.headers.contentType = ContentType('video', 'mp4');
        try {
          for (var i = 0; i < 1000; i++) {
            res.add(List.filled(1024, i % 256));
            await res.flush();
            await Future<void>.delayed(const Duration(milliseconds: 10));
          }
        } catch (_) {
          longExportStopped?.complete();
          return;
        }
      case 'GET /list'
          when auth == 'Basic ${base64Encode(utf8.encode('john:t0k'))}':
        if (req.uri.queryParameters['path'] == 'cam3_hi') {
          // What MediaMTX answers when one segment of the day is empty,
          // as a full disk leaves them.
          res.statusCode = 500;
          res.write('{"status":"error","error":"EOF"}');
          break;
        }
        if (req.uri.queryParameters['path'] != 'cam1_hi') {
          res.statusCode = 404;
          break;
        }
        res.write(
          jsonEncode([
            {'start': '2026-12-10T11:00:00Z', 'duration': 60, 'url': 'x'},
            {'start': '2026-12-10T09:00:00Z', 'duration': 3600, 'url': 'y'},
          ]),
        );
      case 'GET /get'
          when auth == 'Basic ${base64Encode(utf8.encode('john:t0k'))}':
        res.headers.contentType = ContentType('video', 'mp4');
        res.write(
          'clip:${req.uri.queryParameters['path']}@${req.uri.queryParameters['start']}+${req.uri.queryParameters['duration']}',
        );
      case 'POST /cam9_lo/whep':
        res.statusCode = 404;
      default:
        res.statusCode = 401;
        res.write(jsonEncode({'error': 'unauthorized'}));
    }
    await res.close();
  });
  return server;
}

void main() {
  late HttpServer server;
  late Uri base;
  setUp(() async {
    server = await fakeServer();
    base = Uri.parse('https://127.0.0.1:${server.port}');
  });
  tearDown(() => server.close(force: true));

  test('serverUri fills in https and the default port', () {
    expect(serverUri('192.168.1.10').toString(), 'https://192.168.1.10:7443');
    expect(serverUri(' vms.local:9443 ').toString(), 'https://vms.local:9443');
    expect(() => serverUri('http://vms'), throwsFormatException);
    expect(() => serverUri(''), throwsFormatException);
  });

  test(
    'an unknown certificate is refused and reported with its fingerprint',
    () async {
      final c = ApiClient(base);
      await expectLater(
        c.login('john', 'right'),
        throwsA(
          isA<UntrustedCertificate>()
              .having((e) => e.fingerprint, 'fingerprint', testFingerprint)
              .having((e) => e.changed, 'changed', false),
        ),
      );
      c.close();
    },
  );

  test('a different pinned certificate is reported as changed', () async {
    final c = ApiClient(base, pinnedFingerprint: 'ab' * 32);
    await expectLater(
      c.login('john', 'right'),
      throwsA(
        isA<UntrustedCertificate>().having((e) => e.changed, 'changed', true),
      ),
    );
    c.close();
  });

  test('with the pinned certificate: login, cameras and events', () async {
    final c = ApiClient(base, pinnedFingerprint: testFingerprint);
    await expectLater(
      c.login('john', 'wrong'),
      throwsA(
        isA<ApiException>().having(
          (e) => e.message,
          'message',
          'wrong username or password',
        ),
      ),
    );
    final user = await c.login('john', 'right');
    expect(user.username, 'john');
    expect(c.token, 't0k');
    final cams = await c.cameras();
    expect(cams.single.model, '3.0C-H3A-BO1-IR');
    expect(cams.single.streams.single.summary, 'H264 2048x1536 @ 20 fps');
    final events = await c.events().toList();
    expect(events.single.type, 'camera.offline');
    expect(events.single.cameraId, 1);

    // WebRTC signalling uses the username and session token, over the pinned connection.
    final answer = await c.whepOffer(server.port, 'cam1_lo', 'v=0 offer');
    expect(answer.sdp, 'answer-to:v=0 offer');
    expect(answer.session.toString(), '$base/cam1_lo/whep/abc-123');
    await expectLater(
      c.whepOffer(server.port, 'cam9_lo', 'x'),
      throwsA(isA<ApiException>().having((e) => e.statusCode, 'status', 404)),
    );
    c.close();
  });

  test('a session the server turns down is noted once', () async {
    final c = ApiClient(base, pinnedFingerprint: testFingerprint);
    var told = 0;
    c.onSessionEnded.listen((_) => told++);
    // A wrong password at sign-in is not an ended session.
    await expectLater(c.login('john', 'wrong'), throwsA(isA<ApiException>()));
    await c.login('john', 'right');
    expect(c.sessionEnded, isFalse);
    c.token = 'revoked';
    await expectLater(c.cameras(), throwsA(isA<ApiException>()));
    await expectLater(c.cameras(), throwsA(isA<ApiException>()));
    await Future<void>.delayed(Duration.zero);
    expect(c.sessionEnded, isTrue);
    expect(told, 1);
    // The media server's refusal doesn't say why, so it says both.
    await expectLater(
      c.whepOffer(server.port, 'cam1_lo', 'x'),
      throwsA(
        isA<ApiException>().having(
          (e) => e.message,
          'message',
          contains('busy'),
        ),
      ),
    );
    c.close();
  });

  test(
    'recordings list and clips go through the local proxy with the login',
    () async {
      final c = ApiClient(base, pinnedFingerprint: testFingerprint);
      await c.login('john', 'right');
      final day = DateTime.utc(2026, 12, 10);
      final spans = await c.recordings(
        server.port,
        'cam1_hi',
        day,
        day.add(const Duration(days: 1)),
      );
      expect(spans.map((s) => s.start.hour), [9, 11]); // sorted
      expect(await c.recordings(server.port, 'cam2_hi', day, day), isEmpty);
      await expectLater(
        c.recordings(server.port, 'cam3_hi', day, day),
        throwsA(
          isA<ApiException>().having(
            (e) => e.message,
            'message',
            contains('could not read one of the recording files'),
          ),
        ),
      );

      final proxy = await PlaybackProxy.start(c, server.port);
      final clip = c.clipUrl(
        server.port,
        'cam1_hi',
        DateTime.utc(2026, 12, 10, 9, 30),
        const Duration(minutes: 5),
      );
      final local = proxy.local(clip);
      expect(local.host, '127.0.0.1');
      final plain = HttpClient();
      Future<(int, String)> fetch(Uri u) async {
        final res = await (await plain.getUrl(u)).close();
        return (res.statusCode, await utf8.decodeStream(res));
      }

      final (status, body) = await fetch(local);
      expect(status, 200);
      expect(body, 'clip:cam1_hi@2026-12-10T09:30:00.000Z+300');
      // Without the secret, or for anything but clips, the proxy refuses.
      expect((await fetch(local.replace(path: '/get'))).$1, 404);
      expect(
        (await fetch(
          local.replace(path: local.path.replaceFirst('/get', '/list')),
        )).$1,
        404,
      );
      plain.close(force: true);
      await proxy.close();
      c.close();
    },
  );

  test('exports a clip to a sink and returns its SHA-256', () async {
    final c = ApiClient(base, pinnedFingerprint: testFingerprint)
      ..token = 't0k';
    final out = _Collect();
    var seen = 0;
    final hash = await c.exportClip(
      1,
      DateTime.utc(2026, 12, 10, 9),
      DateTime.utc(2026, 12, 10, 9, 1),
      out,
      onBytes: (n) => seen = n,
    );
    expect(utf8.decode(out.bytes), 'clip-bytes');
    expect(seen, 10);
    expect(hash, sha256.convert(utf8.encode('clip-bytes')).toString());
    await expectLater(
      c.exportClip(
        1,
        DateTime.utc(2020),
        DateTime.utc(2020, 1, 1, 0, 1),
        _Collect(),
      ),
      throwsA(
        isA<ApiException>().having(
          (e) => e.message,
          'message',
          'nothing was recorded in that time',
        ),
      ),
    );
    c.close();
  });

  test('a cancelled export stops and hangs up on the server', () async {
    final c = ApiClient(base, pinnedFingerprint: testFingerprint)
      ..token = 't0k';
    longExportStopped = Completer<void>();
    final stop = Completer<void>();
    var seen = 0;
    await expectLater(
      c.exportClip(
        2,
        DateTime.utc(2026, 12, 10, 9),
        DateTime.utc(2026, 12, 10, 11),
        _Collect(),
        onBytes: (n) {
          seen = n;
          if (n >= 4096 && !stop.isCompleted) stop.complete();
        },
        cancel: stop.future,
      ),
      throwsA(isA<ExportCancelled>()),
    );
    expect(seen, lessThan(1024 * 1000));
    // The server notices and stops reading the recording.
    await longExportStopped!.future.timeout(const Duration(seconds: 10));
    c.close();
  });

  test('an export cancelled before the server answers stops too', () async {
    final c = ApiClient(base, pinnedFingerprint: testFingerprint)
      ..token = 't0k';
    await expectLater(
      c.exportClip(
        1,
        DateTime.utc(2026, 12, 10, 9),
        DateTime.utc(2026, 12, 10, 9, 1),
        _Collect(),
        cancel: Future.value(),
      ),
      throwsA(isA<ExportCancelled>()),
    );
    c.close();
  });
}

class _Collect implements IOSink {
  final bytes = <int>[];

  @override
  void add(List<int> data) => bytes.addAll(data);

  @override
  Future<void> flush() async {}

  @override
  dynamic noSuchMethod(Invocation i) => super.noSuchMethod(i);
}
