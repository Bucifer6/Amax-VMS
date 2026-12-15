import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/fleet.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/state/board.dart';
import 'package:flutter_test/flutter_test.dart';

import 'board_test.dart' show FakeSource;
import 'client_test.dart' show testFingerprint;

/// An incident as a 0.19 server sends it, holding one of each item.
Map<String, dynamic> incidentJson({
  int id = 12,
  String status = 'open',
  List<Map<String, dynamic>>? items,
}) => {
  'id': id,
  'title': 'Break-in at the yard',
  'status': status,
  'priority': 3,
  'owner': 'sam',
  'created_by': 'john',
  'created_at': '2026-12-13T10:00:00Z',
  'updated_at': '2026-12-13T10:30:00Z',
  if (status == 'closed') 'closed_at': '2026-12-13T11:00:00Z',
  if (status == 'closed') 'closed_by': 'sam',
  'summary': 'Two people over the fence.\nPolice called.',
  'outcome': status == 'closed' ? 'Police arrested both.' : '',
  'item_count': (items ?? sampleItems()).length,
  'items': items ?? sampleItems(),
};

List<Map<String, dynamic>> sampleItems() => [
  {
    'id': 1,
    'incident_id': 12,
    'type': 'alarm',
    'ref_id': 40,
    'camera_id': 2,
    'camera_name': 'Yard',
    'at': '2026-12-13T09:58:00Z',
    'end_at': '2026-12-13T09:59:30Z',
    'text': '',
    'added_by': 'john',
    'added_at': '2026-12-13T10:00:00Z',
    'bookmark_id': 7,
    'alarm': {
      'id': 40,
      'camera_id': 2,
      'kind': 'tamper',
      'started_at': '2026-12-13T09:58:00Z',
      'ended_at': '2026-12-13T09:59:30Z',
      'priority': 3,
      'state': 'resolved',
      'acked_at': '2026-12-13T09:58:30Z',
      'acked_by': 'sam',
      'resolved_at': '2026-12-13T09:59:40Z',
      'resolved_by': 'sam',
      'disposition': 'genuine',
      'notes': [
        {
          'id': 3,
          'at': '2026-12-13T09:59:00Z',
          'by': 'sam',
          'action': 'note',
          'text': 'Two people at the fence',
        },
      ],
    },
  },
  {
    'id': 2,
    'incident_id': 12,
    'type': 'bookmark',
    'ref_id': 3,
    'camera_id': 2,
    'camera_name': 'Yard',
    'at': '2026-12-13T09:58:10Z',
    'end_at': '2026-12-13T09:58:40Z',
    'text': 'Faces seen here',
    'added_by': 'sam',
    'added_at': '2026-12-13T10:05:00Z',
    'bookmark': {
      'id': 3,
      'camera_id': 2,
      'start': '2026-12-13T09:58:10Z',
      'end': '2026-12-13T09:58:40Z',
      'note': 'Van at the gate',
      'by': 'sam',
    },
  },
  {
    'id': 3,
    'incident_id': 12,
    'type': 'clip',
    'ref_id': 0,
    'camera_id': 1,
    'camera_name': 'Front',
    'at': '2026-12-13T09:57:00Z',
    'end_at': '2026-12-13T09:59:00Z',
    'text': '',
    'added_by': 'sam',
    'added_at': '2026-12-13T10:06:00Z',
    'bookmark_id': 8,
  },
  {
    'id': 4,
    'incident_id': 12,
    'type': 'export',
    'ref_id': 5,
    'camera_id': 2,
    'camera_name': 'Yard',
    'at': '2026-12-13T09:58:00Z',
    'end_at': '2026-12-13T09:59:00Z',
    'text': '',
    'added_by': 'sam',
    'added_at': '2026-12-13T10:20:00Z',
    'export': {
      'id': 5,
      'camera_id': 2,
      'camera_name': 'Yard',
      'start': '2026-12-13T09:58:00Z',
      'end': '2026-12-13T09:59:00Z',
      'stream': 'hi',
      'bytes': 4200000,
      'sha256': 'ab' * 32,
      'by': 'sam',
      'at': '2026-12-13T10:19:00Z',
    },
  },
  {
    'id': 5,
    'incident_id': 12,
    'type': 'note',
    'ref_id': 0,
    'camera_id': 0,
    'at': '2026-12-13T10:25:00Z',
    'text': 'Police on the way.',
    'added_by': 'sam',
    'added_at': '2026-12-13T10:25:00Z',
  },
];

/// A 0.19 server's incident API that notes each request.
Future<(HttpServer, List<String>)> incidentServer() async {
  final ctx = SecurityContext()
    ..useCertificateChain('test/fixtures/test.crt')
    ..usePrivateKey('test/fixtures/test.key');
  final server = await HttpServer.bindSecure(
    InternetAddress.loopbackIPv4,
    0,
    ctx,
  );
  final seen = <String>[];
  server.listen((req) async {
    final body = await utf8.decodeStream(req);
    final confirm = req.headers.value('x-confirm-password');
    seen.add(
      '${req.method} ${req.uri.path}'
      '${req.uri.hasQuery ? '?${req.uri.query}' : ''}'
      '${body.isEmpty ? '' : ' $body'}'
      '${confirm == null ? '' : ' confirm ${utf8.decode(base64Url.decode(confirm))} ${req.headers.value('x-confirm-code') ?? '-'}'}',
    );
    final res = req.response..headers.contentType = ContentType.json;
    switch ('${req.method} ${req.uri.path}') {
      case 'GET /api/v1/incidents':
        final one = Map.of(incidentJson())..remove('items');
        res.write(
          jsonEncode({
            'incidents': [one, 'not an incident'],
          }),
        );
      case 'POST /api/v1/incidents':
        res.statusCode = 201;
        res.write(jsonEncode(incidentJson(id: 13, items: const [])));
      case 'PATCH /api/v1/incidents/12':
        final change = jsonDecode(body) as Map;
        if (change['status'] == 'closed' && change['outcome'] == null) {
          res.statusCode = 400;
          res.write(
            jsonEncode({
              'error':
                  'say how the incident ended: an outcome of 1 to 2000 '
                  'characters',
            }),
          );
        } else {
          res.write(jsonEncode(incidentJson(status: 'closed')));
        }
      case 'POST /api/v1/incidents/12/items':
        final item = jsonDecode(body) as Map;
        if (item['type'] == 'alarm' && item['ref_id'] == 40) {
          res.statusCode = 409;
          res.write(
            jsonEncode({'error': 'that alarm is already in the incident'}),
          );
        } else {
          res.statusCode = 201;
          res.write(jsonEncode(sampleItems().last));
        }
      case 'DELETE /api/v1/incidents/12/items/5':
      case 'DELETE /api/v1/incidents/12':
        res.statusCode = 204;
      case 'GET /api/v1/incidents/12/report':
        res.headers
          ..contentType = ContentType.html
          ..set(
            'content-disposition',
            'attachment; filename="incident-12.html"',
          );
        res.write('<!doctype html><title>Incident 12</title>');
      case 'GET /api/v1/incidents/12':
        res.write(jsonEncode(incidentJson()));
      default:
        // An older server: Go's own plain-text not found page.
        res.statusCode = 404;
        res.headers.contentType = ContentType.text;
        res.write('404 page not found');
    }
    await res.close();
  });
  return (server, seen);
}

VmsEvent incidentEv(String type, Map<String, dynamic> data) => VmsEvent(
  id: 'i$type',
  type: type,
  at: DateTime.now(),
  data: {
    'incident_id': 12,
    'title': 'Break-in',
    'status': type == 'incident.closed' ? 'closed' : 'open',
    'priority': 3,
    'owner': 'sam',
    'by': 'sam',
    'cameras': [2],
    ...data,
  },
);

void main() {
  group('reading incidents', () {
    test('an incident with one of each item', () {
      final i = Incident.fromJson(incidentJson());
      expect(i.id, 12);
      expect(i.isOpen, isTrue);
      expect(i.priority, 3);
      expect(i.owner, 'sam');
      expect(i.createdBy, 'john');
      expect(i.created, DateTime.utc(2026, 12, 13, 10).toLocal());
      expect(i.updated.isAfter(i.created), isTrue);
      expect(i.closed, isNull);
      expect(i.summary, contains('\n'));
      expect(i.itemCount, 5);
      expect(
        [for (final x in i.items) x.type],
        [
          IncidentItemType.alarm,
          IncidentItemType.bookmark,
          IncidentItemType.clip,
          IncidentItemType.export,
          IncidentItemType.note,
        ],
      );

      final alarm = i.items[0];
      expect(alarm.cameraName, 'Yard');
      expect(alarm.bookmarkId, 7);
      expect(alarm.alarm!.kind, 'tamper');
      expect(alarm.alarm!.disposition, 'genuine');
      expect(alarm.alarm!.notes.single.text, 'Two people at the fence');
      expect(i.items[1].bookmark!.note, 'Van at the gate');
      expect(i.items[1].text, 'Faces seen here');
      expect(i.items[3].export!.sha256, 'ab' * 32);
      expect(i.items[3].export!.cameraId, 2);
      expect(i.items[4].text, 'Police on the way.');
    });

    test('a closed incident keeps who closed it and how it ended', () {
      final i = Incident.fromJson(incidentJson(status: 'closed'));
      expect(i.isOpen, isFalse);
      expect(i.closedBy, 'sam');
      expect(i.closed, isNotNull);
      expect(i.outcome, 'Police arrested both.');
    });

    test('missing or odd fields still read', () {
      final i = Incident.fromJson({
        'id': 3,
        'title': 'Lost key',
        'priority': 9,
        'items': [
          {'id': 1, 'type': 'sound', 'at': '2026-12-13T10:00:00Z'},
          'junk',
          {'id': 2, 'type': 'note', 'text': 'Found it'},
        ],
      });
      expect(i.status, 'open');
      expect(i.priority, 4);
      expect(i.summary, '');
      expect(i.outcome, '');
      expect(i.updated, i.created);
      expect(i.items.single.text, 'Found it', reason: 'unknown kinds left out');
      expect(i.itemCount, 1, reason: 'counted from the items when not sent');
      expect(Incident.fromJson({'id': 4}).priority, 2);
      expect(
        () => IncidentItem.fromJson({'id': 1, 'type': 'sound'}),
        throwsFormatException,
      );
    });

    test('an export without times still shows its item', () {
      final item = IncidentItem.fromJson({
        'id': 9,
        'type': 'export',
        'camera_id': 2,
        'at': '2026-12-13T10:00:00Z',
        'export': {'sha256': 'cd' * 32},
      });
      expect(item.export, isNull);
      expect(item.video?.cameraId, 2);
    });

    test('each item plays the right stretch of video', () {
      final items = Incident.fromJson(incidentJson()).items;
      final t = DateTime.utc(2026, 12, 13, 9, 58).toLocal();
      expect(items[0].video, (
        cameraId: 2,
        start: t,
        end: t.add(const Duration(seconds: 90)),
      ));
      expect(items[1].video!.start, t.add(const Duration(seconds: 10)));
      expect(items[2].video!.cameraId, 1);
      expect(items[3].video, (
        cameraId: 2,
        start: t,
        end: t.add(const Duration(minutes: 1)),
      ));
      expect(items[4].video, isNull, reason: 'notes have no video');
      final noCamera = IncidentItem.fromJson({
        'id': 6,
        'type': 'alarm',
        'camera_id': 0,
        'at': '2026-12-13T10:00:00Z',
        'alarm': {'id': 41, 'kind': 'input', 'camera_id': 0},
      });
      expect(noCamera.video, isNull);
    });

    test('new items send what the server expects', () {
      final start = DateTime.utc(2026, 12, 13, 10);
      expect(const NewIncidentItem.alarm(40).toJson(), {
        'type': 'alarm',
        'ref_id': 40,
      });
      expect(const NewIncidentItem.bookmark(3, comment: ' Faces ').toJson(), {
        'type': 'bookmark',
        'ref_id': 3,
        'text': 'Faces',
      });
      expect(NewIncidentItem.export(' ${'AB' * 32} ').toJson(), {
        'type': 'export',
        'sha256': 'AB' * 32,
      });
      expect(
        NewIncidentItem.clip(
          2,
          start,
          start.add(const Duration(minutes: 2)),
        ).toJson(),
        {
          'type': 'clip',
          'camera_id': 2,
          'at': '2026-12-13T10:00:00.000Z',
          'end_at': '2026-12-13T10:02:00.000Z',
        },
      );
      expect(const NewIncidentItem.note(' Police here ').toJson(), {
        'type': 'note',
        'text': 'Police here',
      });
      expect(NewIncidentItem.clip(1, start, start).name, 'the clip');
    });

    test('report file names are kept safe', () {
      expect(
        attachmentName('attachment; filename="incident-12.html"', 'x.html'),
        'incident-12.html',
      );
      expect(attachmentName(null, 'incident-3.html'), 'incident-3.html');
      expect(
        attachmentName('attachment; filename="../../evil.sh"', 'x.html'),
        'x.html',
      );
      expect(
        attachmentName('attachment; filename=".bashrc"', 'x.html'),
        'x.html',
      );
    });
  });

  group('incident calls', () {
    late HttpServer server;
    late List<String> seen;
    late ApiClient c;
    setUp(() async {
      (server, seen) = await incidentServer();
      c = ApiClient(
        Uri.parse('https://127.0.0.1:${server.port}'),
        pinnedFingerprint: testFingerprint,
      )..token = 't0k';
    });
    tearDown(() async {
      c.close();
      await server.close(force: true);
    });

    test(
      'the list filters on the server and skips what it cannot read',
      () async {
        final list = await c.incidents(
          status: 'open',
          query: ' #12 ',
          limit: 50,
        );
        expect(list.single.title, 'Break-in at the yard');
        expect(list.single.items, isEmpty);
        expect(list.single.itemCount, 5);
        expect(
          seen.single,
          'GET /api/v1/incidents?status=open&q=%2312&limit=50',
        );
        seen.clear();
        await c.incidents();
        expect(seen.single, 'GET /api/v1/incidents?limit=200');
      },
    );

    test(
      'opening, changing and closing send what the server expects',
      () async {
        final made = await c.createIncident(
          title: ' Break-in ',
          summary: '  ',
          alarmIds: [40, 41],
        );
        expect(made.id, 13);
        expect(
          seen.last,
          'POST /api/v1/incidents {"title":"Break-in","alarm_ids":[40,41]}',
        );
        await c.createIncident(title: 'Lost key', priority: 1, summary: 'Gate');
        expect(
          seen.last,
          'POST /api/v1/incidents '
          '{"title":"Lost key","priority":1,"summary":"Gate"}',
        );
        final closed = await c.updateIncident(
          12,
          status: 'closed',
          outcome: ' Police arrested both. ',
        );
        expect(closed.isOpen, isFalse);
        expect(
          seen.last,
          'PATCH /api/v1/incidents/12 '
          '{"status":"closed","outcome":"Police arrested both."}',
        );
        await expectLater(
          c.updateIncident(12, status: 'closed'),
          throwsA(
            isA<ApiException>()
                .having((e) => e.statusCode, 'status', 400)
                .having((e) => e.message, 'message', startsWith('say how')),
          ),
        );
        await c.updateIncident(12, title: 'Yard', priority: 4, owner: ' alex ');
        expect(
          seen.last,
          'PATCH /api/v1/incidents/12 {"title":"Yard","priority":4,"owner":"alex"}',
        );
      },
    );

    test('items are added and removed', () async {
      final note = await c.addIncidentItem(
        12,
        const NewIncidentItem.note('Police on the way.'),
      );
      expect(note.type, IncidentItemType.note);
      expect(
        seen.last,
        'POST /api/v1/incidents/12/items '
        '{"type":"note","text":"Police on the way."}',
      );
      await expectLater(
        c.addIncidentItem(12, const NewIncidentItem.alarm(40)),
        throwsA(
          isA<ApiException>().having(
            (e) => e.message,
            'message',
            'that alarm is already in the incident',
          ),
        ),
      );
      await c.removeIncidentItem(12, 5);
      expect(seen.last, 'DELETE /api/v1/incidents/12/items/5');
      await c.deleteIncident(12);
      expect(seen.last, 'DELETE /api/v1/incidents/12');
      // An admin's password, when the server asks for it again.
      await c.removeIncidentItem(
        12,
        5,
        confirmPassword: 'right',
        confirmCode: '123456',
      );
      expect(
        seen.last,
        'DELETE /api/v1/incidents/12/items/5 confirm right 123456',
      );
      await c.deleteIncident(12, confirmPassword: 'right');
      expect(seen.last, 'DELETE /api/v1/incidents/12 confirm right -');
    });

    test('the report comes with its file name', () async {
      final r = await c.incidentReport(12);
      expect(r.fileName, 'incident-12.html');
      expect(utf8.decode(r.html), contains('<title>Incident 12</title>'));
      await expectLater(
        c.incidentReport(99),
        throwsA(isA<ApiException>().having((e) => e.statusCode, 'status', 404)),
      );
    });

    test('an older server reads as having no incidents', () async {
      final old = ApiClient(
        Uri.parse('https://127.0.0.1:${server.port}/old/'),
        pinnedFingerprint: testFingerprint,
      )..token = 't0k';
      Object? error;
      try {
        await old.incident(99);
      } catch (e) {
        error = e;
      }
      expect(error, isA<ApiException>());
      expect(incidentsMissing(error!), isTrue);
      expect(errorText(error), 'The server answered 404.');
      old.close();
    });
  });

  group('incident events', () {
    test('each change reaches the board, with who it was for', () async {
      final src = FakeSource();
      final board = Board(src);
      await board.start();
      final v = board.incidentsVersion;
      src.feed.add(incidentEv('incident.created', {}));
      await Future<void>.delayed(Duration.zero);
      expect(board.incidentsVersion, v + 1);
      expect(board.incident!.incidentId, 12);
      expect(board.incident!.type, 'incident.created');

      src.feed.add(
        incidentEv('incident.changed', {
          'change': 'edited',
          'owner': 'Alex',
          'previous_owner': 'sam',
        }),
      );
      await Future<void>.delayed(Duration.zero);
      final n = board.incident!;
      expect(board.incidentsVersion, v + 2);
      expect(n.change, 'edited');
      expect(n.madeOwner('alex'), isTrue);
      expect(n.madeOwner('sam'), isFalse);

      src.feed.add(incidentEv('incident.changed', {'change': 'deleted'}));
      await Future<void>.delayed(Duration.zero);
      expect(board.incident!.deleted, isTrue);
      expect(board.incident!.madeOwner('sam'), isFalse);

      src.feed.add(incidentEv('incident.closed', {'incident_id': 'x'}));
      await Future<void>.delayed(Duration.zero);
      expect(board.incident, isNull, reason: 'names no incident');
      board.dispose();
    });

    test('only the home server\'s incidents reach a fleet\'s board', () async {
      final home = FakeSource();
      final depot = FakeSource();
      final board = Board(
        FleetSource(
          fleetSites([
            (slot: 0, name: 'Head office', source: home),
            (slot: 1, name: 'Depot', source: depot),
          ]),
        ),
      );
      await board.start();
      final v = board.incidentsVersion;
      depot.feed.add(incidentEv('incident.created', {}));
      await Future<void>.delayed(Duration.zero);
      expect(board.incidentsVersion, v, reason: 'its ids would mix');
      home.feed.add(incidentEv('incident.created', {}));
      await Future<void>.delayed(Duration.zero);
      expect(board.incidentsVersion, v + 1);
      board.dispose();
    });

    test('taking it on yourself is no news', () {
      final n = IncidentNotice.fromEvent(
        incidentEv('incident.changed', {
          'owner': 'sam',
          'previous_owner': 'alex',
          'by': 'SAM',
        }),
      )!;
      expect(n.madeOwner('sam'), isFalse);
      final created = IncidentNotice.fromEvent(
        incidentEv('incident.created', {'owner': 'alex', 'by': 'sam'}),
      )!;
      expect(created.madeOwner('alex'), isFalse, reason: 'no previous owner');
    });
  });
}
