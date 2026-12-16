import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/activity.dart';
import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/fleet.dart';
import 'package:flutter_test/flutter_test.dart';

import 'client_test.dart' show testFingerprint;
import 'fleet_test.dart' show SiteSource;
import 'report_audit_api_test.dart' show secureServer;

/// A server with the activity list, recording which camera it was asked
/// about.
class _ActivitySite extends SiteSource implements ActivitySource {
  _ActivitySite(super.prefix);

  @override
  Future<CameraActivity> activity(
    int cameraId,
    DateTime from,
    DateTime to,
  ) async {
    asked.add('activity $cameraId');
    return CameraActivity(
      alarms: [ActivityAlarm(id: 4, kind: 'tamper', start: from)],
    );
  }
}

DateTime at(int h) => DateTime(2025, 12, 15, h);

void main() {
  group('from the server', () {
    late HttpServer server;
    late List<String> seen;
    late ApiClient c;

    setUp(() async {
      server = await secureServer();
      seen = [];
      server.listen((req) async {
        seen.add('${req.method} ${req.uri}');
        final res = req.response;
        if (req.uri.path == '/api/v1/cameras/3/activity') {
          res.headers.contentType = ContentType.json;
          res.write(
            jsonEncode({
              'activity': [
                {
                  'kind': 'person',
                  'start': '2026-12-15T09:00:00Z',
                  'end': '2026-12-15T09:00:35Z',
                  'kept': true,
                },
              ],
              'alarms': [],
              'record_mode': '',
              'pre_event_seconds': 10,
              'post_event_seconds': 30,
              'motion_source': 'none',
              'history_from': null,
              'history_days': 0,
              'truncated': false,
            }),
          );
        } else {
          // How a server up to 0.19.1 answers a path it doesn't know.
          res.statusCode = 404;
          res.write('404 page not found\n');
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

    test('asks for the window and reads the answer', () async {
      final a = await c.activity(
        3,
        DateTime.utc(2026, 12, 15),
        DateTime.utc(2026, 12, 16),
      );
      expect(seen, [
        'GET /api/v1/cameras/3/activity?from=2026-12-15T00%3A00%3A00.000Z'
            '&to=2026-12-16T00%3A00%3A00.000Z',
      ]);
      expect(a.activity.single.kind, 'person');
      expect(a.motionSource, MotionSource.none);
      // An older server doesn't know the path.
      await expectLater(
        c.activity(4, DateTime.utc(2026, 12, 15), DateTime.utc(2026, 12, 16)),
        throwsA(isA<NotOnServer>()),
      );
    });
  });

  test('a fleet asks the camera\'s own server, in its ids', () async {
    final home = SiteSource('A');
    final depot = _ActivitySite('B');
    final fleet = FleetSource(
      fleetSites([
        (slot: 0, name: 'Head office', source: home),
        (slot: 3, name: 'Depot', source: depot),
      ]),
    );
    final a = await fleet.activity(3 * siteStride + 2, at(0), at(23));
    expect(depot.asked, ['activity 2']);
    expect(a.alarms.single.id, 3 * siteStride + 4);
    // The home server here doesn't have it: the timeline falls back.
    await expectLater(
      fleet.activity(2, at(0), at(23)),
      throwsA(isA<ApiException>()),
    );
  });
}
