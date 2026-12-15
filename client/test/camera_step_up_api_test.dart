import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:flutter_test/flutter_test.dart';

import 'client_test.dart' show testFingerprint;
import 'report_audit_api_test.dart' show secureServer;

// Servers after 0.19.0 want the admin's password again (and the code
// with two-factor sign-in) before a camera or recording schedule change
// that keeps less video, or removing a camera. A fake server answers 403
// with password_required until the password comes in the headers, then
// 200. Real HTTPS calls: widget tests can't make them, so these live
// apart from the pages' tests (camera_step_up_test.dart).

void main() {
  group('camera calls that can need the password again', () {
    late HttpServer server;
    late List<String> seen;
    late ApiClient c;

    setUp(() async {
      server = await secureServer();
      seen = [];
      server.listen((req) async {
        final body = await utf8.decodeStream(req);
        final header = req.headers.value('x-confirm-password');
        final password = header == null
            ? '-'
            : utf8.decode(base64Url.decode(header));
        final code = req.headers.value('x-confirm-code') ?? '-';
        seen.add('${req.method} ${req.uri.path} $password $code');
        final res = req.response;
        res.headers.contentType = ContentType.json;
        if (password != 'rïght' || code != '123456') {
          // As a server after 0.19.0 does for a change that keeps less.
          res.statusCode = 403;
          res.write(
            jsonEncode({
              'error': header == null
                  ? 'enter your password and the code from your '
                        'authenticator app to keep less video'
                  : 'your password or code is wrong',
              'password_required': true,
              'two_factor_required': true,
            }),
          );
          await res.close();
          return;
        }
        switch ('${req.method} ${req.uri.path}') {
          case 'PATCH /api/v1/cameras/3':
            final j = jsonDecode(body) as Map;
            res.write(
              jsonEncode({
                'id': 3,
                'name': 'Gate',
                'retention_days': j['retention_days'],
              }),
            );
          case 'DELETE /api/v1/cameras/3':
            res.statusCode = 204;
          case 'DELETE /api/v1/bookmarks/5':
            res.statusCode = 204;
          case 'PUT /api/v1/recording-templates':
            res.write(
              jsonEncode({
                'templates': [
                  {'id': 'sch_1', 'name': 'Nights', 'windows': []},
                ],
              }),
            );
          case 'POST /api/v1/cameras/recording-defaults':
            res.write(
              jsonEncode({
                'cameras': [3],
              }),
            );
          default:
            res.statusCode = 404;
            res.write(jsonEncode({'error': 'not found'}));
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

    test('the first try sends no password; the next one sends it', () async {
      await expectLater(
        c.updateCamera(3, retentionDays: 7),
        throwsA(
          isA<PasswordRequired>()
              .having((e) => e.twoFactor, 'two-factor', isTrue)
              .having((e) => e.message, 'message', contains('less video')),
        ),
      );
      final cam = await c.updateCamera(
        3,
        retentionDays: 7,
        confirmPassword: 'rïght',
        confirmCode: '123456',
      );
      expect(cam.retentionDays, 7);
      expect(seen, [
        'PATCH /api/v1/cameras/3 - -',
        'PATCH /api/v1/cameras/3 rïght 123456',
      ]);
    });

    test('removing someone else\'s bookmark too', () async {
      await expectLater(c.deleteBookmark(5), throwsA(isA<PasswordRequired>()));
      await c.deleteBookmark(
        5,
        confirmPassword: 'rïght',
        confirmCode: '123456',
      );
      expect(seen, [
        'DELETE /api/v1/bookmarks/5 - -',
        'DELETE /api/v1/bookmarks/5 rïght 123456',
      ]);
    });

    test('removing a camera, schedules and motion recording too', () async {
      await expectLater(c.deleteCamera(3), throwsA(isA<PasswordRequired>()));
      await c.deleteCamera(3, confirmPassword: 'rïght', confirmCode: '123456');
      const nights = RecordingTemplate(id: 'sch_1', name: 'Nights');
      await expectLater(
        c.setRecordingTemplates([nights]),
        throwsA(isA<PasswordRequired>()),
      );
      final saved = await c.setRecordingTemplates(
        [nights],
        confirmPassword: 'rïght',
        confirmCode: '123456',
      );
      expect(saved.templates.single.name, 'Nights');
      await expectLater(
        c.applyRecordingDefaults(cameras: [3]),
        throwsA(isA<PasswordRequired>()),
      );
      expect(
        await c.applyRecordingDefaults(
          cameras: [3],
          confirmPassword: 'rïght',
          confirmCode: '123456',
        ),
        [3],
      );
      // A wrong password is asked for again.
      await expectLater(
        c.deleteCamera(3, confirmPassword: 'wrong', confirmCode: '1'),
        throwsA(
          isA<PasswordRequired>().having(
            (e) => e.message,
            'message',
            'your password or code is wrong',
          ),
        ),
      );
      expect(seen, [
        'DELETE /api/v1/cameras/3 - -',
        'DELETE /api/v1/cameras/3 rïght 123456',
        'PUT /api/v1/recording-templates - -',
        'PUT /api/v1/recording-templates rïght 123456',
        'POST /api/v1/cameras/recording-defaults - -',
        'POST /api/v1/cameras/recording-defaults rïght 123456',
        'DELETE /api/v1/cameras/3 wrong 1',
      ]);
    });
  });
}
