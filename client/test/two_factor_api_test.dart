import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:flutter_test/flutter_test.dart';

import 'client_test.dart' show testFingerprint;
import 'report_audit_api_test.dart' show secureServer;

// Servers after 0.19.0 want a code from the authenticator app in use
// before they set up a new one for an account that already has two-factor
// sign-in (SEC-3). Real HTTPS calls: widget tests can't make them, so
// this lives apart from two_factor_test.dart.

void main() {
  late HttpServer server;
  late List<String> seen;
  late ApiClient c;

  setUp(() async {
    server = await secureServer();
    seen = [];
    server.listen((req) async {
      final body = jsonDecode(await utf8.decodeStream(req)) as Map;
      seen.add('${req.method} ${req.uri.path} ${jsonEncode(body)}');
      final res = req.response..headers.contentType = ContentType.json;
      final code = body['code'] as String? ?? '';
      if (code != '654321') {
        res.statusCode = 403;
        res.write(
          jsonEncode({
            'error': code.isEmpty
                ? 'enter the code from the authenticator app you use now to '
                      'replace it'
                : 'that code is wrong or has expired',
            'two_factor_required': true,
          }),
        );
      } else {
        res.write(jsonEncode({'secret': 'NEWSECRET', 'uri': 'otpauth://x'}));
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

  test('setting up a new app sends the code from the one in use', () async {
    await expectLater(
      c.setupTwoFactor('right'),
      throwsA(
        isA<TwoFactorRequired>().having(
          (e) => e.message,
          'message',
          contains('you use now'),
        ),
      ),
    );
    final setup = await c.setupTwoFactor('right', code: '654321');
    expect(setup.secret, 'NEWSECRET');
    expect(seen, [
      'POST /api/v1/me/two-factor/setup {"password":"right"}',
      'POST /api/v1/me/two-factor/setup '
          '{"password":"right","code":"654321"}',
    ]);
  });
}
