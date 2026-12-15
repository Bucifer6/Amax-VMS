import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:flutter_test/flutter_test.dart';

import 'client_test.dart' show testFingerprint;
import 'report_audit_api_test.dart' show secureServer;

// Load older alarms asks for the page past the oldest alarm it has, with
// the start time exactly as the server wrote it and the alarm's id.

void main() {
  late HttpServer server;
  late List<Map<String, String>> asked;
  late ApiClient c;

  setUp(() async {
    server = await secureServer();
    asked = [];
    server.listen((req) async {
      asked.add(req.uri.queryParameters);
      final res = req.response..headers.contentType = ContentType.json;
      res.write(
        jsonEncode({
          'alarms': [
            {
              'id': 8,
              'camera_id': 1,
              'kind': 'tamper',
              'started_at': '2026-12-15T09:00:00.123456789Z',
            },
            {
              'id': 7,
              'camera_id': 1,
              'kind': 'tamper',
              // More precise than the app's clock keeps.
              'started_at': '2026-12-15T08:59:59.987654321Z',
            },
          ],
        }),
      );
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

  test('the next page starts past the oldest alarm, exactly', () async {
    final page = await c.alarms(limit: 2);
    expect(page.last.startedText, '2026-12-15T08:59:59.987654321Z');
    await c.alarms(olderThan: AlarmCursor.after(page.last), limit: 2);
    expect(asked.last['before'], '2026-12-15T08:59:59.987654321Z');
    expect(asked.last['before_id'], '7');
    expect(asked.last['limit'], '2');
  });

  test('a time alone sends no before_id, as before', () async {
    await c.alarms(before: DateTime.utc(2026, 12, 15, 9));
    expect(asked.last['before'], '2026-12-15T09:00:00.000Z');
    expect(asked.last, isNot(contains('before_id')));
    // A point with no alarm, such as just past one the board let go of.
    await c.alarms(olderThan: AlarmCursor(DateTime.utc(2026, 12, 15, 9)));
    expect(asked.last['before'], '2026-12-15T09:00:00.000Z');
    expect(asked.last, isNot(contains('before_id')));
  });

  test('an alarm keeps its start as sent through every copy', () {
    final a = Alarm.fromJson({
      'id': 3,
      'camera_id': 1,
      'kind': 'input',
      'started_at': '2026-12-15T09:00:00.5Z',
    });
    expect(a.withIds(9, 2).startedText, '2026-12-15T09:00:00.5Z');
    expect(a.copyWith(ackedBy: 'op').startedText, '2026-12-15T09:00:00.5Z');
    expect(AlarmCursor.after(a).wire, '2026-12-15T09:00:00.5Z');
  });
}
