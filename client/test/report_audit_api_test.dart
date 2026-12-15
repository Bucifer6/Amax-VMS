import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/audit.dart';
import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/reports.dart';
import 'package:flutter_test/flutter_test.dart';

import 'client_test.dart' show testFingerprint;
import 'reports_test.dart' show reportJson;

// Real HTTPS calls to a small fake server; widget tests can't make them,
// so these live apart from the pages' tests.

Future<HttpServer> secureServer() => HttpServer.bindSecure(
  InternetAddress.loopbackIPv4,
  0,
  SecurityContext()
    ..useCertificateChain('test/fixtures/test.crt')
    ..usePrivateKey('test/fixtures/test.key'),
);

void main() {
  group('report calls', () {
    late HttpServer server;
    late List<String> seen;
    late ApiClient c;

    /// The server answers as one older than 0.19.
    var older = false;
    setUp(() async {
      older = false;
      server = await secureServer();
      seen = [];
      server.listen((req) async {
        seen.add(
          '${req.method} ${req.uri.path}'
          '${req.uri.hasQuery ? '?${req.uri.query}' : ''}',
        );
        final res = req.response;
        switch (older ? '' : req.uri.path) {
          case '/api/v1/reports/alarms' when req.uri.query.contains('camera=9'):
            res.statusCode = 404;
            res.headers.contentType = ContentType.json;
            res.write(jsonEncode({'error': 'camera not found'}));
          case '/api/v1/reports/alarms':
            res.headers.contentType = ContentType.json;
            res.write(jsonEncode(reportJson()));
          case '/api/v1/reports/alarms.csv':
            res.headers
              ..contentType = ContentType('text', 'csv', charset: 'utf-8')
              ..set(
                'content-disposition',
                'attachment; filename="alarms-2026-12-06-to-2026-12-13.csv"',
              )
              ..set('x-truncated', 'true');
            res.write('id,started\n7,2026-12-13T09:00:00Z\n');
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

    test('the report asks for the range, camera and group', () async {
      final r = await c.alarmReport(
        ReportQuery(
          after: DateTime.utc(2026, 12, 6, 19),
          cameraId: 3,
          group: 'Head office',
        ),
      );
      expect(r.totals.alarms, 6);
      expect(
        seen.single,
        'GET /api/v1/reports/alarms?after=2026-12-06T19%3A00%3A00.000Z'
        '&camera=3&group=Head+office',
      );
      seen.clear();
      await c.alarmReport(const ReportQuery());
      expect(seen.single, 'GET /api/v1/reports/alarms');
    });

    test('the CSV keeps its name and says when it was cut short', () async {
      final f = await c.alarmReportCsv(const ReportQuery(cameraId: 1));
      expect(f.fileName, 'alarms-2026-12-06-to-2026-12-13.csv');
      expect(f.truncated, isTrue);
      expect(utf8.decode(f.bytes), startsWith('id,started\n7,'));
      expect(seen.single, 'GET /api/v1/reports/alarms.csv?camera=1');
    });

    test('an older server is told apart from a camera not found', () async {
      Object? error;
      try {
        await c.alarmReport(const ReportQuery(cameraId: 9));
      } catch (e) {
        error = e;
      }
      expect(errorText(error!), 'camera not found');
      expect(olderServer(error), isFalse);
      older = true;
      for (final call in [
        () => c.alarmReport(const ReportQuery()),
        () => c.alarmReportCsv(const ReportQuery()),
      ]) {
        error = null;
        try {
          await call();
        } catch (e) {
          error = e;
        }
        expect(olderServer(error!), isTrue);
      }
    });
  });

  group('audit calls', () {
    late HttpServer server;
    late List<String> seen;
    late ApiClient c;
    var retention = 365;

    /// The server answers as one older than 0.19.
    var older = false;
    setUp(() async {
      server = await secureServer();
      seen = [];
      retention = 365;
      older = false;
      server.listen((req) async {
        final body = await utf8.decodeStream(req);
        seen.add(
          '${req.method} ${req.uri.path}'
          '${req.uri.hasQuery ? '?${req.uri.query}' : ''}'
          '${body.isEmpty ? '' : ' $body'}',
        );
        final res = req.response..headers.contentType = ContentType.json;
        Map<String, dynamic> settings() => {
          'retention_days': retention,
          'default_retention_days': 365,
          'min_retention_days': 30,
          'max_retention_days': 3660,
        };
        switch (older ? '' : '${req.method} ${req.uri.path}') {
          case 'GET /api/v1/audit'
              when req.uri.queryParameters.containsKey('before_id'):
            res.write(
              jsonEncode({
                'entries': [
                  {
                    'id': 5,
                    'at': '2026-12-01T09:00:00Z',
                    'actor': 'sam',
                    'action': 'login',
                    'target': '',
                    'ip': '10.0.0.5',
                  },
                ],
              }),
            );
          case 'GET /api/v1/audit':
            res.write(
              jsonEncode({
                'entries': [
                  {
                    'id': 7,
                    'at': '2026-12-01T10:00:00Z',
                    'actor': 'sam',
                    'action': 'video.live',
                    'target': 'camera 3 (Gate), stream hi',
                    'ip': '10.0.0.5',
                  },
                  'not an entry',
                  {'id': 6, 'actor': 'server', 'action': 'audit.prune'},
                ],
                'next_before_id': 6,
              }),
            );
          case 'GET /api/v1/audit.csv':
            res.headers
              ..contentType = ContentType('text', 'csv', charset: 'utf-8')
              ..set(
                'content-disposition',
                'attachment; filename="audit-2026-12-13.csv"',
              );
            res.write('id,at,actor,action,target,ip\n');
          case 'GET /api/v1/audit/settings':
            res.write(jsonEncode(settings()));
          case 'PUT /api/v1/audit/settings':
            final j = jsonDecode(body) as Map;
            final days = j['retention_days'] as int;
            final shorter = retention == 0
                ? days != 0
                : days != 0 && days < retention;
            if (shorter && j['password'] == null) {
              res.statusCode = 403;
              res.write(
                jsonEncode({
                  'error':
                      'enter your password and the code from your '
                      'authenticator app to keep the audit log for less time',
                  'password_required': true,
                  'two_factor_required': true,
                }),
              );
            } else if (shorter && j['password'] != 'right') {
              res.statusCode = 403;
              res.write(
                jsonEncode({
                  'error': 'your password or code is wrong',
                  'password_required': true,
                  'two_factor_required': true,
                }),
              );
            } else {
              retention = days;
              res.write(jsonEncode(settings()));
            }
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

    test('a page sends the filters and says where the next starts', () async {
      final page = await c.auditPage(
        AuditQuery(
          actor: ' Sam ',
          action: 'Video.',
          text: 'gate',
          after: DateTime.utc(2026, 12, 1),
          before: DateTime.utc(2026, 12, 2),
        ),
        limit: 50,
      );
      expect(
        seen.single,
        'GET /api/v1/audit?actor=Sam&action=video.&q=gate'
        '&after=2026-12-01T00%3A00%3A00.000Z'
        '&before=2026-12-02T00%3A00%3A00.000Z&limit=50',
      );
      expect(page.entries.map((e) => e.id), [7, 6]);
      expect(page.entries.first.at, DateTime.utc(2026, 12, 1, 10).toLocal());
      expect(page.entries.last.target, '');
      expect(page.nextBeforeId, 6);
      seen.clear();
      final next = await c.auditPage(const AuditQuery(), beforeId: 6);
      expect(seen.single, 'GET /api/v1/audit?before_id=6&limit=200');
      expect(next.entries.single.id, 5);
      expect(next.nextBeforeId, isNull);
    });

    test('the CSV takes the same filters and keeps its name', () async {
      final f = await c.auditCsv(const AuditQuery(action: 'login'));
      expect(seen.single, 'GET /api/v1/audit.csv?action=login');
      expect(f.fileName, 'audit-2026-12-13.csv');
      expect(f.truncated, isFalse);
    });

    test('keeping it for less time needs the password again', () async {
      expect((await c.auditSettings()).retentionDays, 365);
      Object? error;
      try {
        await c.setAuditSettings(90);
      } catch (e) {
        error = e;
      }
      expect(
        error,
        isA<PasswordRequired>()
            .having((e) => e.twoFactor, 'two-factor', isTrue)
            .having((e) => e.statusCode, 'status', 403),
      );
      expect(seen.last, 'PUT /api/v1/audit/settings {"retention_days":90}');
      await expectLater(
        c.setAuditSettings(90, password: 'nope', code: '1'),
        throwsA(
          isA<PasswordRequired>().having(
            (e) => e.message,
            'message',
            'your password or code is wrong',
          ),
        ),
      );
      final saved = await c.setAuditSettings(
        90,
        password: 'right',
        code: ' 123456 ',
      );
      expect(saved.retentionDays, 90);
      expect(
        seen.last,
        'PUT /api/v1/audit/settings '
        '{"retention_days":90,"password":"right","code":"123456"}',
      );
      // Keeping it longer, or forever, needs nothing more.
      expect((await c.setAuditSettings(0)).forever, isTrue);
    });

    test('an older server has no audit settings', () async {
      older = true;
      Object? error;
      try {
        await c.auditSettings();
      } catch (e) {
        error = e;
      }
      expect(olderServer(error!), isTrue);
    });
  });

  group('ending sessions', () {
    late HttpServer server;
    late List<String> seen;
    var older = false;

    setUp(() async {
      older = false;
      server = await secureServer();
      seen = [];
      server.listen((req) async {
        seen.add('${req.method} ${req.uri.path}');
        final res = req.response;
        switch ('${req.method} ${req.uri.path}') {
          case _ when older:
            res.statusCode = 404;
            res.write('404 page not found');
          case 'DELETE /api/v1/me/sessions':
            res.headers.contentType = ContentType.json;
            res.write(jsonEncode({'ended': 2}));
          case 'DELETE /api/v1/users/5/sessions':
            res.headers.contentType = ContentType.json;
            res.write(jsonEncode({'ended': 1}));
          default:
            res.statusCode = 404;
            res.headers.contentType = ContentType.json;
            res.write(jsonEncode({'error': 'user not found'}));
        }
        await res.close();
      });
    });

    tearDown(() => server.close(force: true));

    test('sign out everywhere else, or a user everywhere', () async {
      final c = ApiClient(
        Uri.parse('https://127.0.0.1:${server.port}'),
        pinnedFingerprint: testFingerprint,
      )..token = 't0k';
      addTearDown(c.close);
      expect(await c.endOtherSessions(), 2);
      expect(await c.endUserSessions(5), 1);
      expect(seen, [
        'DELETE /api/v1/me/sessions',
        'DELETE /api/v1/users/5/sessions',
      ]);
      await expectLater(
        c.endUserSessions(9),
        throwsA(
          isA<ApiException>()
              .having((e) => e.message, 'message', 'user not found')
              .having(olderServer, 'older server', isFalse),
        ),
      );
      older = true;
      await expectLater(
        c.endOtherSessions(),
        throwsA(predicate<Object>(olderServer, 'an older server')),
      );
      expect(c.token, 't0k');
    });
  });

  group('calls that can need the password again', () {
    late HttpServer server;
    late List<String> seen;
    late ApiClient c;
    var history = 0;

    setUp(() async {
      history = 0;
      server = await secureServer();
      seen = [];
      server.listen((req) async {
        final body = await utf8.decodeStream(req);
        seen.add('${req.method} ${req.uri.path} $body');
        final res = req.response;
        res.headers.contentType = ContentType.json;
        final j = body.isEmpty ? const {} : jsonDecode(body) as Map;
        final asked = j['password'] == null;
        final wrong = j['password'] != null && j['password'] != 'right';
        void refuse(String what) {
          res.statusCode = 403;
          res.write(
            jsonEncode({
              'error': wrong
                  ? 'your password or code is wrong'
                  : 'enter your password to $what',
              'password_required': true,
              'two_factor_required': false,
            }),
          );
        }

        switch ('${req.method} ${req.uri.path}') {
          case 'POST /api/v1/backup' when asked || wrong:
            refuse('make a backup');
          case 'POST /api/v1/backup':
            res.headers.contentType = ContentType(
              'application',
              'octet-stream',
            );
            res.add([1, 2, 3]);
          case 'GET /api/v1/history/settings':
            res.write(
              jsonEncode({
                'retention_days': history,
                'kept_days': 400,
                'default_retention_days': 365,
                'min_retention_days': 7,
                'max_retention_days': 3660,
              }),
            );
          case 'PUT /api/v1/history/settings'
              when (j['retention_days'] as int) > 0 && (asked || wrong):
            refuse('keep event history for less time');
          case 'PUT /api/v1/history/settings':
            history = j['retention_days'] as int;
            res.write(
              jsonEncode({'retention_days': history, 'kept_days': history}),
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

    test('a backup asks for the password, then comes', () async {
      await expectLater(
        c.backup('long passphrase'),
        throwsA(
          isA<PasswordRequired>()
              .having((e) => e.statusCode, 'status', 403)
              .having(
                (e) => e.message,
                'message',
                'enter your password to '
                    'make a backup',
              ),
        ),
      );
      expect(seen.last, 'POST /api/v1/backup {"passphrase":"long passphrase"}');
      await expectLater(
        c.backup('long passphrase', password: 'nope'),
        throwsA(
          isA<PasswordRequired>().having(
            (e) => e.message,
            'message',
            'your password or code is wrong',
          ),
        ),
      );
      expect(
        await c.backup('long passphrase', password: 'right', code: ' 1 '),
        [1, 2, 3],
      );
      expect(
        seen.last,
        'POST /api/v1/backup '
        '{"passphrase":"long passphrase","password":"right","code":"1"}',
      );
      // A refused backup is not a session that ended.
      expect(c.sessionEnded, isFalse);
    });

    test('event history settings read and save', () async {
      final s = await c.historySettings();
      expect(s.followsVideo, isTrue);
      expect(s.keptDays, 400);
      expect(s.minRetentionDays, 7);
      await expectLater(
        c.setHistorySettings(30),
        throwsA(isA<PasswordRequired>()),
      );
      final saved = await c.setHistorySettings(30, password: 'right');
      expect(saved.retentionDays, 30);
      expect(
        seen.last,
        'PUT /api/v1/history/settings '
        '{"retention_days":30,"password":"right"}',
      );
      expect((await c.setHistorySettings(0)).followsVideo, isTrue);
    });
  });
}
