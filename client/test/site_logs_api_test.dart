import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/logs.dart';
import 'package:flutter_test/flutter_test.dart';

import 'client_test.dart' show testFingerprint;
import 'report_audit_api_test.dart' show secureServer;

// Real HTTPS calls to a small fake server; widget tests can't make them,
// so these live apart from the page's tests in site_logs_test.dart.

void main() {
  group('log calls', () {
    late HttpServer server;
    late List<String> seen;
    late ApiClient c;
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
          case '/api/v1/logs':
            res.headers.contentType = ContentType.json;
            res.write(
              jsonEncode({
                'entries': [
                  {
                    'id': 's9',
                    'at': '2026-12-16T11:00:00Z',
                    'type': 'device',
                    'severity': 'warning',
                    'source_kind': 'camera',
                    'source_id': 3,
                    'source_name': 'Gate',
                    'code': 'recording.stopped',
                    'message': 'Recording stopped.',
                  },
                ],
                'next_before_id': '1765882800-s9',
              }),
            );
          case '/api/v1/logs.csv':
            res.headers
              ..contentType = ContentType('text', 'csv', charset: 'utf-8')
              ..set(
                'content-disposition',
                'attachment; filename="logs-2026-12-16.csv"',
              )
              ..set('x-truncated', 'true');
            res.write('id,at\ns9,2026-12-16T11:00:00Z\n');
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

    final q = LogQuery(
      types: const {'device'},
      severities: const {LogSeverity.warning},
      sources: {const LogSourcePick('camera', id: 3)},
    );

    test('a page sends the filters and says where the next starts', () async {
      final page = await c.logsPage(q, beforeId: '1765886400-a4', limit: 50);
      expect(seen, [
        'GET /api/v1/logs?types=device&severities=warning&sources=camera%3A3'
            '&before_id=1765886400-a4&limit=50',
      ]);
      expect(page.entries.single.code, 'recording.stopped');
      expect(page.entries.single.severity, LogSeverity.warning);
      expect(page.nextBeforeId, '1765882800-s9');
    });

    test('the CSV takes the same filters and keeps its name', () async {
      final file = await c.logsCsv(q);
      expect(seen, [
        'GET /api/v1/logs.csv?types=device&severities=warning'
            '&sources=camera%3A3',
      ]);
      expect(file.fileName, 'logs-2026-12-16.csv');
      expect(file.truncated, isTrue);
      expect(utf8.decode(file.bytes), startsWith('id,at\n'));
    });

    test('an older server is told apart', () async {
      older = true;
      Object? error;
      try {
        await c.logsPage(const LogQuery());
      } catch (e) {
        error = e;
      }
      expect(error, isNotNull);
      expect(olderServer(error!), isTrue);
    });
  });
}
