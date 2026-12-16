import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/audit.dart' show auditActionKinds;
import 'package:amax_vms/api/client.dart';
import 'package:flutter_test/flutter_test.dart';

import 'client_test.dart' show testFingerprint;
import 'report_audit_api_test.dart' show secureServer;

// A real HTTPS call to a small fake server, as widget tests can't make one.

void main() {
  late HttpServer server;
  late List<(String, Object?)> seen;
  late ApiClient c;
  var older = false;

  setUp(() async {
    older = false;
    seen = [];
    server = await secureServer();
    server.listen((req) async {
      final body = await utf8.decoder.bind(req).join();
      seen.add((
        '${req.method} ${req.uri.path}',
        body.isEmpty ? null : jsonDecode(body),
      ));
      final res = req.response;
      if (older) {
        res.statusCode = 404;
        res.headers.contentType = ContentType.text;
        res.write('404 page not found');
      } else {
        res.statusCode = 204;
      }
      await res.close();
    });
    c = ApiClient(
      Uri.parse('https://127.0.0.1:${server.port}'),
      pinnedFingerprint: testFingerprint,
    )..token = 't0k';
  });
  tearDown(() async {
    c.close();
    await server.close(force: true);
  });

  test('a saved picture is noted with its time, in UTC', () async {
    await c.notePicture(3, DateTime.utc(2026, 12, 15, 15, 11, 52));
    final (call, body) = seen.single;
    expect(call, 'POST /api/v1/cameras/3/pictures');
    expect(body, {'at': '2026-12-15T15:11:52.000Z'});
  });

  test('a server without the record says 404', () async {
    older = true;
    await expectLater(
      c.notePicture(3, DateTime.utc(2026, 12, 15)),
      throwsA(isA<ApiException>().having((e) => e.statusCode, 'status', 404)),
    );
  });

  test('the audit filter that takes in saved pictures says so', () {
    // The server matches the start of an action's name, so "video." takes
    // in video.picture as well as watching.
    final kinds = {for (final (start, words) in auditActionKinds) start: words};
    expect(kinds['video.'], 'Video watched or saved');
    expect(kinds['video.picture'], 'Pictures saved');
    expect(
      [
        for (final (start, words) in auditActionKinds)
          if ('video.picture'.startsWith(start)) words,
      ],
      ['Video watched or saved', 'Pictures saved'],
    );
  });
}
