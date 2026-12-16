import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/fleet.dart';
import 'package:amax_vms/api/models.dart';
import 'package:flutter_test/flutter_test.dart';

import 'client_test.dart' show testFingerprint;
import 'fleet_test.dart' show SiteSource;
import 'report_audit_api_test.dart' show secureServer;

/// A server with alarm names, recording what it was asked.
class _NamesSite extends SiteSource implements AlarmNameSource {
  _NamesSite(super.prefix, this.names);

  final List<AlarmName> names;

  @override
  Future<List<AlarmName>> alarmNames({
    int? cameraId,
    DateTime? after,
    DateTime? before,
  }) async {
    asked.add('names ${cameraId ?? 'all'}');
    return names;
  }
}

// Not widget tests: those answer every HTTP request with 400.
void main() {
  group('alarm names from the server', () {
    late HttpServer server;
    late List<String> seen;
    late ApiClient c;
    var older = false;

    setUp(() async {
      server = await secureServer();
      seen = [];
      older = false;
      server.listen((req) async {
        seen.add('${req.method} ${req.uri}');
        final res = req.response;
        res.headers.contentType = ContentType.json;
        if (older) {
          // How servers 0.19 and 0.20 read "names": as an alarm id.
          res.statusCode = 400;
          res.write(jsonEncode({'error': 'invalid alarm id'}));
        } else {
          res.write(
            jsonEncode({
              'names': [
                {
                  'kind': 'person',
                  'source': 'Day activity',
                  'camera_ids': [3, 4],
                  'count': 37,
                  'origin': 'camera',
                },
                {'kind': 'tamper', 'source': '', 'camera_ids': [], 'count': 1},
              ],
            }),
          );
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

    test('asks for a camera and reads the answer', () async {
      final got = await c.alarmNames(
        cameraId: 3,
        after: DateTime.utc(2026, 11, 16),
      );
      expect(seen, [
        'GET /api/v1/alarms/names?camera=3&after=2026-11-16T00%3A00%3A00.000Z',
      ]);
      expect(got.first.source, 'Day activity');
      expect(got.first.cameraIds, [3, 4]);
      expect(got.first.count, 37);
      expect(got.first.origin, 'camera');
      expect(got.last.source, '');
      expect(got.last.origin, isNull);
      await c.alarmNames();
      expect(seen.last, 'GET /api/v1/alarms/names');
    });

    test('an older server is told apart', () async {
      older = true;
      await expectLater(
        c.alarmNames(cameraId: 3),
        throwsA(predicate((e) => e is Object && olderServer(e))),
      );
    });
  });

  test('a fleet asks the camera\'s own server, in its ids', () async {
    final home = _NamesSite('A', const [
      AlarmName(
        kind: 'person',
        source: 'Day activity',
        cameraIds: [1],
        count: 2,
      ),
    ]);
    final depot = _NamesSite('B', const [
      AlarmName(
        kind: 'person',
        source: 'Day activity',
        cameraIds: [2],
        count: 5,
      ),
      AlarmName(kind: 'input', source: 'Gate', cameraIds: [1], count: 1),
      AlarmName(
        kind: 'tamper',
        source: 'Fence',
        cameraIds: [2],
        count: 1,
        origin: 'camera',
      ),
      AlarmName(
        kind: 'tamper',
        source: 'Fence',
        cameraIds: [1],
        count: 1,
        origin: 'point',
      ),
    ]);
    final fleet = FleetSource(
      fleetSites([
        (slot: 0, name: 'Head office', source: home),
        (slot: 3, name: 'Depot', source: depot),
      ]),
    );
    final one = await fleet.alarmNames(cameraId: 3 * siteStride + 2);
    expect(depot.asked, ['names 2']);
    expect(one.first.cameraIds, [3 * siteStride + 2]);
    final all = await fleet.alarmNames();
    final day = all.first;
    expect(day.source, 'Day activity');
    expect(day.count, 7);
    expect(day.cameraIds, [1, 3 * siteStride + 2]);
    expect(all.where((n) => n.kind == 'input').single.cameraIds, [
      3 * siteStride + 1,
    ]);
    // The same name from two origins stays apart, each with its own.
    final fence = all.where((n) => n.source == 'Fence').toList();
    expect(fence.map((n) => n.origin), unorderedEquals(['camera', 'point']));
    expect(fence.firstWhere((n) => n.origin == 'point').cameraIds, [
      3 * siteStride + 1,
    ]);
  });
}
