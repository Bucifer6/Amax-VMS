import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'package:amax_vms/api/alarm_pictures.dart';
import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/fleet.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/ui/event_picture.dart';
import 'package:flutter_test/flutter_test.dart';

import 'client_test.dart' show testFingerprint;
import 'fleet_test.dart' show SiteSource;
import 'report_audit_api_test.dart' show secureServer;

// Calls to a real (local) server, kept apart from widget tests, which
// stop every HTTP request.

/// A 1 by 1 pixel PNG, standing in for a server's JPEG.
final png = base64Decode(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAACklEQVR4nGMAAQAABQABDQot'
  'tAAAAABJRU5ErkJggg==',
);

/// A fleet server that keeps pictures.
class _PictureSite extends SiteSource implements AlarmPictureSource {
  _PictureSite(super.prefix);

  @override
  Future<Uint8List> alarmPicture(int id) async {
    asked.add('picture $id');
    return png;
  }
}

void main() {
  group('from the server', () {
    late HttpServer server;
    late ApiClient c;

    /// The alarm settings as the server keeps them; null answers as a
    /// server before 0.19.2 does, without auto_acknowledge.
    List<String>? auto;

    /// What the app sent to save.
    Map<String, dynamic>? put;

    setUp(() async {
      auto = ['input'];
      put = null;
      server = await secureServer();
      server.listen((req) async {
        final res = req.response;
        final body = await utf8.decodeStream(req);
        switch (req.uri.path) {
          case '/api/v1/alarm-settings':
            if (req.method == 'PUT') {
              put = jsonDecode(body) as Map<String, dynamic>;
              // As the server: lower-cased, trimmed and sorted.
              if (auto != null) {
                auto = [
                  for (final k in put!['auto_acknowledge'] as List? ?? [])
                    (k as String).trim().toLowerCase(),
                ]..sort();
              }
            }
            res.headers.contentType = ContentType.json;
            res.write(
              jsonEncode({
                'priorities': {},
                'dispositions': [],
                'require_disposition': false,
                'escalation': {'4': 2, '3': 5, '2': 15, '1': 0},
                'default_priorities': {'tamper': 3},
                'fallback_priority': 2,
                'auto_acknowledge': ?auto,
              }),
            );
          case '/api/v1/alarms/5/picture':
            res.headers.contentType = ContentType('image', 'jpeg');
            res.headers.set('Cache-Control', 'private, max-age=86400');
            res.add(png);
          case '/api/v1/alarms/6/picture':
            res.statusCode = 404;
            res.headers.contentType = ContentType.json;
            res.write(jsonEncode({'error': 'this alarm has no picture'}));
          default:
            // As a server without the route.
            res.statusCode = 404;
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

    test('an alarm\'s picture, none, and a server without pictures', () async {
      expect(await c.alarmPicture(5), png);
      await expectLater(
        c.alarmPicture(6),
        throwsA(
          isA<ApiException>()
              .having((e) => e.statusCode, 'status', 404)
              .having((e) => e, 'older server', isNot(isA<NotOnServer>())),
        ),
      );
      await expectLater(c.alarmPicture(7), throwsA(isA<NotOnServer>()));
      // The app takes each of the last two as no picture.
      final cache = AlarmPictureCache.of(c)!;
      expect(await cache.load(5), png);
      expect(await cache.load(6), isNull);
      expect(await cache.load(7), isNull);
      expect(cache.missing(6), isTrue);
      expect(cache.missing(7), isTrue);
    });

    test('the kinds acknowledged automatically go there and back', () async {
      final s = await c.alarmSettings();
      expect(s.canAutoAcknowledge, isTrue);
      expect(s.autoAcknowledge, {'input'});
      final saved = await c.saveAlarmSettings(
        s.copyWith(autoAcknowledge: {'tamper', 'input', 'manual'}),
      );
      expect(put!['auto_acknowledge'], ['input', 'manual', 'tamper']);
      expect(saved.autoAcknowledge, {'input', 'manual', 'tamper'});
      expect(saved, s.copyWith(autoAcknowledge: saved.autoAcknowledge));
      // Clearing the list sends an empty one, which the server keeps.
      final cleared = await c.saveAlarmSettings(
        saved.copyWith(autoAcknowledge: {}),
      );
      expect(put!['auto_acknowledge'], isEmpty);
      expect(cleared.autoAcknowledge, isEmpty);
      expect(cleared.canAutoAcknowledge, isTrue);
    });

    test('older servers get the settings they know', () async {
      auto = null;
      final s = await c.alarmSettings();
      expect(s.canAutoAcknowledge, isFalse);
      expect(s.autoAcknowledge, isEmpty);
      await c.saveAlarmSettings(s);
      expect(put!.containsKey('auto_acknowledge'), isFalse);
    });

    test('alarms say whether they have a picture', () {
      final now = Alarm.fromJson({
        'id': 1,
        'camera_id': 2,
        'kind': 'tamper',
        'started_at': '2026-12-15T14:02:10Z',
        'has_picture': true,
        'auto_acknowledged': false,
      });
      expect(now.hasPicture, isTrue);
      expect(now.autoAcknowledged, isFalse);
      // Servers up to 0.19.1 send neither.
      final old = Alarm.fromJson({
        'id': 1,
        'camera_id': 2,
        'kind': 'tamper',
        'started_at': '2026-12-15T14:02:10Z',
      });
      expect(old.hasPicture, isFalse);
      expect(old.autoAcknowledged, isFalse);
    });
  });

  group('a fleet', () {
    test('asks the alarm\'s own server, by its own number', () async {
      final a = _PictureSite('A'), b = _PictureSite('B');
      final fleet = FleetSource(
        fleetSites([
          (slot: 0, name: 'Head office', source: a),
          (slot: 3, name: 'Depot', source: b),
        ]),
      );
      expect(await fleet.alarmPicture(3 * siteStride + 4), png);
      expect(b.asked, ['picture 4']);
      expect(await fleet.alarmPicture(4), png);
      expect(a.asked, ['picture 4']);
    });

    test('a server it can\'t ask counts as having none', () async {
      final fleet = FleetSource(
        fleetSites([
          (slot: 0, name: 'Head office', source: _PictureSite('A')),
          (slot: 3, name: 'Depot', source: SiteSource('B')),
        ]),
      );
      final cache = AlarmPictureCache.of(fleet)!;
      expect(await cache.load(3 * siteStride + 4), isNull);
      expect(cache.missing(3 * siteStride + 4), isTrue);
      expect(await cache.load(4), png);
    });
  });
}
