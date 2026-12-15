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
    late List<String> bodies;
    late ApiClient c;

    /// How the server answers: as 0.19, older, or failing.
    var answer = 'ok';
    setUp(() async {
      answer = 'ok';
      server = await secureServer();
      seen = [];
      bodies = [];
      server.listen((req) async {
        seen.add('${req.method} ${req.uri.path}');
        final res = req.response;
        switch ((answer, req.uri.path)) {
          case ('ok', '/api/v1/system/clock/accept'):
            bodies.add(await utf8.decodeStream(req));
            res.statusCode = 204;
          case ('paused', '/api/v1/system/clock/accept'):
            res.statusCode = 409;
            res.headers.contentType = ContentType.json;
            res.write(
              jsonEncode({'error': 'Deleting is not paused for the clock.'}),
            );
          case ('step-up', '/api/v1/system/clock/accept'):
            res.statusCode = 403;
            res.headers.contentType = ContentType.json;
            res.write(
              jsonEncode({
                'error': 'enter your password to say the new time is right',
                'password_required': true,
                'two_factor_required': true,
              }),
            );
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

    test('the new time is right is sent with the password and code', () async {
      await c.acceptClock(password: 'pw', code: '123 456');
      expect(seen.single, 'POST /api/v1/system/clock/accept');
      expect(jsonDecode(bodies.single), {'password': 'pw', 'code': '123456'});
      answer = 'step-up';
      await expectLater(
        c.acceptClock(),
        throwsA(
          isA<PasswordRequired>().having((e) => e.twoFactor, 'code', true),
        ),
      );
      answer = 'paused';
      await expectLater(
        c.acceptClock(password: 'pw'),
        throwsA(
          isA<ApiException>()
              .having((e) => e.statusCode, 'status', 409)
              .having(
                (e) => e.message,
                'message',
                'Deleting is not paused for the clock.',
              ),
        ),
      );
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
