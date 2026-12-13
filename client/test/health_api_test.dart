import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:flutter_test/flutter_test.dart';

import 'client_test.dart' show testFingerprint;
import 'health_test.dart' show cameraOffline, overviewJson;
import 'report_audit_api_test.dart' show secureServer;

// Real HTTPS calls to a small fake server; widget tests can't make them,
// so these live apart from the page's tests.

void main() {
  group('health calls', () {
    late HttpServer server;
    late List<String> seen;
    late ApiClient c;

    /// How the server answers: as 0.19, older, or failing.
    var answer = 'ok';
    setUp(() async {
      answer = 'ok';
      server = await secureServer();
      seen = [];
      server.listen((req) async {
        seen.add('${req.method} ${req.uri.path}');
        final res = req.response;
        switch ((answer, req.uri.path)) {
          case ('ok', '/api/v1/health/overview'):
            res.headers.contentType = ContentType.json;
            res.write(jsonEncode(overviewJson(problems: [cameraOffline])));
          case ('viewer', '/api/v1/health/overview'):
            res.statusCode = 403;
            res.headers.contentType = ContentType.json;
            res.write(jsonEncode({'error': 'your role does not allow this'}));
          default:
            res.statusCode = 404;
            res.headers.contentType = ContentType.text;
            res.write('404 page not found');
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

    test('the overview reads the server\'s answer', () async {
      final o = await c.healthOverview();
      expect(seen.single, 'GET /api/v1/health/overview');
      expect(o.problems.single.key, 'camera.offline:1');
      expect(o.cameras!.total, 2);
    });

    test('an older server is told apart from a refusal', () async {
      Object? error;
      answer = 'older';
      try {
        await c.healthOverview();
      } catch (e) {
        error = e;
      }
      expect(olderServer(error!), isTrue);
      answer = 'viewer';
      try {
        await c.healthOverview();
      } catch (e) {
        error = e;
      }
      expect(olderServer(error), isFalse);
      expect(errorText(error), 'your role does not allow this');
    });
  });
}
