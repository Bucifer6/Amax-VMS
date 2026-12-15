import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:flutter_test/flutter_test.dart';

import 'client_test.dart' show testFingerprint;
import 'report_audit_api_test.dart' show secureServer;

// When the media server turns a stream down, live video asks the API
// whether the sign-in still holds. Real HTTPS calls: widget tests can't
// make them, so this lives apart from live_view_test.dart.

void main() {
  test('the API tells a busy media server from an ended sign-in', () async {
    final server = await secureServer();
    var ended = false;
    final seen = <String>[];
    server.listen((req) async {
      seen.add('${req.method} ${req.uri.path}');
      final res = req.response..headers.contentType = ContentType.json;
      if (ended) {
        res.statusCode = 401;
        res.write(jsonEncode({'error': 'sign in again'}));
      } else {
        res.write(jsonEncode({'version': '0.19.1'}));
      }
      await res.close();
    });
    final c = ApiClient(
      Uri.parse('https://127.0.0.1:${server.port}'),
      pinnedFingerprint: testFingerprint,
    )..token = 't0k';
    addTearDown(() async {
      c.close();
      await server.close(force: true);
    });

    // Tiles asking at once share one call.
    expect(await Future.wait([c.stillSignedIn(), c.stillSignedIn()]), [
      true,
      true,
    ]);
    expect(seen, ['GET /api/v1/status']);
    expect(c.sessionEnded, isFalse);

    ended = true;
    final told = c.onSessionEnded.first;
    expect(await c.stillSignedIn(), isFalse);
    await told;
    expect(c.sessionEnded, isTrue);
    // Once ended, it doesn't ask again.
    expect(await c.stillSignedIn(), isFalse);
    expect(seen, hasLength(2));
  });
}
