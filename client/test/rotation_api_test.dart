import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/fleet.dart';
import 'package:amax_vms/api/models.dart';
import 'package:flutter_test/flutter_test.dart';

import 'client_test.dart' show testFingerprint;
import 'fleet_test.dart' show SiteSource;
import 'report_audit_api_test.dart' show secureServer;

/// A server that can turn its cameras' pictures, recording what it was
/// asked.
class _TurningSite extends SiteSource
    implements CameraLensSource, CameraTurnSource {
  _TurningSite(super.prefix);

  @override
  Future<void> cameraFocus(int cameraId, String action) async =>
      asked.add('focus $cameraId $action');

  @override
  Future<void> setCameraRotation(
    int cameraId,
    String rotate,
    int degree,
  ) async => asked.add('rotate $cameraId $rotate $degree');

  @override
  Future<void> setCameraIrLamp(int cameraId, String state) async =>
      asked.add('ir $cameraId $state');

  @override
  Future<Camera> setCameraTurn(int cameraId, int turn) async {
    asked.add('turn $cameraId $turn');
    final c = cams.firstWhere((c) => c.id == cameraId);
    return Camera(
      id: c.id,
      name: c.name,
      manufacturer: c.manufacturer,
      model: c.model,
      streams: c.streams,
      group: c.group,
      turn: turn,
    );
  }
}

void main() {
  group('turn call', () {
    late HttpServer server;
    late List<String> seen;
    late ApiClient c;

    setUp(() async {
      server = await secureServer();
      seen = [];
      server.listen((req) async {
        final body = await utf8.decoder.bind(req).join();
        seen.add('${req.method} ${req.uri.path} $body');
        final res = req.response..headers.contentType = ContentType.json;
        final turn = (jsonDecode(body) as Map)['turn'];
        if (req.uri.path != '/api/v1/cameras/3/turn') {
          res.statusCode = 404;
          res.write(jsonEncode({'error': 'camera not found'}));
        } else if (turn is! int || turn % 90 != 0 || turn > 270) {
          res.statusCode = 400;
          res.write(jsonEncode({'error': 'turn must be 0, 90, 180 or 270'}));
        } else {
          res.write(
            jsonEncode({
              'id': 3,
              'name': 'Yard',
              'manufacturer': 'Axis',
              'model': 'M',
              'streams': [],
              'turn': turn,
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

    test('sends the turn and reads the camera back', () async {
      final cam = await c.setCameraTurn(3, 90);
      expect(seen, ['PUT /api/v1/cameras/3/turn {"turn":90}']);
      expect(cam.id, 3);
      expect(cam.turn, 90);
    });

    test('the server\'s reason comes through', () async {
      await expectLater(
        c.setCameraTurn(3, 45),
        throwsA(
          isA<ApiException>()
              .having((e) => e.statusCode, 'statusCode', 400)
              .having((e) => e.message, 'message', contains('0, 90, 180')),
        ),
      );
      await expectLater(
        c.setCameraTurn(9, 90),
        throwsA(
          isA<ApiException>().having((e) => e.statusCode, 'statusCode', 404),
        ),
      );
    });
  });

  group('fleet', () {
    late _TurningSite home;
    late _TurningSite depot;
    late FleetSource fleet;

    setUp(() {
      home = _TurningSite('A');
      depot = _TurningSite('B');
      fleet = FleetSource(
        fleetSites([
          (slot: 0, name: 'Head office', source: home),
          (slot: 3, name: 'Depot', source: depot),
        ]),
      );
    });

    test('turning goes to the camera\'s own server with its own id', () async {
      final cam = await fleet.setCameraTurn(3 * siteStride + 2, 270);
      expect(depot.asked, ['turn 2 270']);
      expect(home.asked, isEmpty);
      expect(cam.id, 3 * siteStride + 2);
      expect(cam.site, 'Depot');
      expect(cam.turn, 270);
    });

    test('the camera\'s own rotation goes to its server too', () async {
      await fleet.setCameraRotation(3 * siteStride + 1, 'ON', 180);
      await fleet.setCameraIrLamp(1, 'AUTO');
      await fleet.cameraFocus(3 * siteStride + 1, 'auto');
      expect(depot.asked, ['rotate 1 ON 180', 'focus 1 auto']);
      expect(home.asked, ['ir 1 AUTO']);
    });

    test('a server that cannot turn says so', () async {
      final plain = FleetSource(
        fleetSites([(slot: 0, name: 'Old site', source: SiteSource('C'))]),
      );
      await expectLater(
        plain.setCameraTurn(1, 90),
        throwsA(
          isA<ApiException>().having(
            (e) => e.message,
            'message',
            'Old site does not offer this yet.',
          ),
        ),
      );
    });
  });
}
