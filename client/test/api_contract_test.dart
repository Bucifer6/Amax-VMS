// The app's API client against what a real 0.19 server sent.
//
// test/fixtures/api/ holds responses recorded from the server: built from
// this repository, set up from scratch, with two simulated cameras and
// three people (sam and jo, operators; admin). An alarm was raised, taken,
// noted, snoozed, forwarded, acknowledged in bulk and resolved; one waited
// until it escalated; an incident was opened from two of them, given a
// note, a clip and a bookmark, reported on, closed and opened again; then
// the alarm report, system health and the audit log were read, with their
// CSV downloads, and the live events of admin and jo were recorded
// throughout. Person detections came from a simulated camera meanwhile.
//
// The disk_* and disks_* answers come from a 0.22 server with two
// recording disks on Linux: Disk 1, a small one in use (tmpfs), and "Yard
// disk", a 40 GB ext4 disk added from the app. Disk 1 filled up, so the
// cameras' second streams moved to Yard disk and their main streams after
// them; Yard disk was stopped and resumed, then unmounted, and the lists,
// exports and health were read again while it was not connected. It was
// then removed and added again (as disk 3), counted, and unmounted once
// more. A `.h` file beside an answer holds the headers and trailers the
// server sent.
//
// Here a small HTTPS server sends those recordings back as answers to the
// client's own calls, so each call is read by the same code as in the
// app, and the test checks both what the client asks for and what it
// makes of each answer.
import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/audit.dart';
import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/disks.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/api/reports.dart';
import 'package:amax_vms/state/board.dart';
import 'package:crypto/crypto.dart';
import 'package:flutter_test/flutter_test.dart';

import 'client_test.dart' show testFingerprint;

const _dir = 'test/fixtures/api';

String _fixture(String name) => File('$_dir/$name').readAsStringSync();

/// One recorded answer: its status and the file with its body.
class _Answer {
  const _Answer(this.file, {this.status = 200});

  final String file;
  final int status;

  String get contentType => switch (file.split('.').last) {
    'html' => 'text/html; charset=utf-8',
    'csv' => 'text/csv; charset=utf-8',
    'sse' => 'text/event-stream',
    _ => 'application/json',
  };

  /// The Content-Disposition the server sent with a download.
  String? get disposition {
    final f = File('$_dir/${file.split('.').first}.disposition');
    if (!f.existsSync()) return null;
    return f.readAsStringSync().split(':').skip(1).join(':').trim();
  }

  /// The server's own headers (`amax-…`) it sent with this answer, from
  /// the `.h` file beside it.
  Map<String, String> get headers => _recordedHeaders(file.split('.').first);
}

/// The `amax-…` fields of `<name>.h`, as curl saved them: the headers,
/// or with [trailers] those after the body.
Map<String, String> _recordedHeaders(String name, {bool trailers = false}) {
  final f = File('$_dir/$name.h');
  if (!f.existsSync()) return const {};
  final parts = f.readAsStringSync().split(RegExp(r'\r?\n\r?\n'));
  final part = trailers ? (parts.length > 1 ? parts[1] : '') : parts.first;
  return {
    for (final line in part.split(RegExp(r'\r?\n')))
      if (line.toLowerCase().startsWith('amax-') && line.contains(':'))
        line.substring(0, line.indexOf(':')).toLowerCase(): line
            .substring(line.indexOf(':') + 1)
            .trim(),
  };
}

/// Recorded answers by "METHOD /path", or "METHOD /path?query" where the
/// query matters. A path with several answers gives them in turn.
final Map<String, List<_Answer>> _answers = {
  // F1: alarm handling.
  'POST /api/v1/cameras/1/alarm': [const _Answer('alarm_raise.json')],
  'POST /api/v1/alarms/1/claim': [const _Answer('alarm_claim.json')],
  'POST /api/v1/alarms/1/notes': [const _Answer('alarm_note.json')],
  'POST /api/v1/alarms/2/snooze': [const _Answer('alarm_snooze.json')],
  'GET /api/v1/alarms?state=snoozed&limit=200': [
    const _Answer('alarms_snoozed.json'),
  ],
  'GET /api/v1/alarms/3/forward': [const _Answer('alarm_forward_targets.json')],
  'POST /api/v1/alarms/3/forward': [const _Answer('alarm_forward.json')],
  'GET /api/v1/alarms?sort=priority&priority_min=3&state=waiting&limit=500': [
    const _Answer('alarms_queue.json'),
  ],
  'POST /api/v1/alarms/ack': [const _Answer('alarm_bulk_ack.json')],
  'POST /api/v1/alarms/1/resolve': [
    const _Answer('alarm_resolve_none.json', status: 400),
    const _Answer('alarm_resolve.json'),
    const _Answer('alarm_resolve_again.json', status: 409),
  ],
  'POST /api/v1/alarms/2/ack': [const _Answer('alarm_ack_note.json')],
  'GET /api/v1/alarms/1': [const _Answer('alarm_detail.json')],
  'GET /api/v1/alarms/3': [const _Answer('alarm_detail_forwarded.json')],
  'POST /api/v1/alarms/5/snooze': [const _Answer('alarm_wake.json')],
  'GET /api/v1/alarms/6': [const _Answer('alarm_escalated.json')],
  'GET /api/v1/alarms?limit=1000': [const _Answer('alarms_all.json')],
  'GET /api/v1/alarm-settings': [const _Answer('alarm_settings.json')],
  'PUT /api/v1/alarm-settings': [const _Answer('alarm_settings_put.json')],
  // F2: incidents.
  'POST /api/v1/incidents': [const _Answer('incident_create.json')],
  'POST /api/v1/incidents/1/items': [
    const _Answer('incident_note.json'),
    const _Answer('incident_clip.json'),
    const _Answer('incident_bookmark.json'),
  ],
  'GET /api/v1/incidents/1': [const _Answer('incident_get.json')],
  'GET /api/v1/incidents/1/report': [const _Answer('incident_report.html')],
  'PATCH /api/v1/incidents/1': [
    const _Answer('incident_close.json'),
    const _Answer('incident_reopen.json'),
  ],
  'GET /api/v1/incidents?status=closed&limit=200': [
    const _Answer('incidents_closed.json'),
  ],
  'GET /api/v1/incidents?q=%231&limit=200': [const _Answer('incidents.json')],
  // F3: the alarm report.
  'GET /api/v1/reports/alarms': [const _Answer('report.json')],
  'GET /api/v1/reports/alarms?camera=1&group=Head+office': [
    const _Answer('report_camera.json'),
  ],
  'GET /api/v1/reports/alarms?after=2026-12-14T00%3A00%3A00.000Z': [
    const _Answer('report_bad.json', status: 400),
  ],
  'GET /api/v1/reports/alarms.csv': [const _Answer('report_csv.csv')],
  // F4: system health.
  'GET /api/v1/health/overview': [const _Answer('health.json')],
  'GET /api/v1/integrations': [const _Answer('integrations.json')],
  'GET /api/v1/access/systems': [const _Answer('access_systems.json')],
  'GET /api/v1/status': [const _Answer('status.json')],
  'GET /api/v1/cameras': [const _Answer('cameras.json')],
  // F6: the audit log.
  'GET /api/v1/audit?limit=5': [const _Answer('audit_page1.json')],
  'GET /api/v1/audit?before_id=45&limit=5': [const _Answer('audit_page2.json')],
  'GET /api/v1/audit?actor=SAM&action=alarm.&q=gate&limit=1000': [
    const _Answer('audit_filtered.json'),
  ],
  'GET /api/v1/audit?action=bad+action%21&limit=200': [
    const _Answer('audit_bad.json', status: 400),
  ],
  'GET /api/v1/audit.csv?action=alarm.': [const _Answer('audit_csv.csv')],
  'GET /api/v1/audit/settings': [const _Answer('audit_settings.json')],
  'PUT /api/v1/audit/settings': [
    const _Answer('audit_settings_put.json'),
    const _Answer('audit_settings_forever.json'),
  ],
  // Live events, as admin saw them.
  'GET /api/v1/events': [const _Answer('events-admin.sse')],
};

/// Recorded answers of the server with two recording disks, in the order
/// they were asked.
final Map<String, List<_Answer>> _diskAnswers = {
  'GET /api/v1/recording-disks': [
    const _Answer('disks.json'),
    const _Answer('disks_offline.json'),
  ],
  'GET /api/v1/recording-disks/2': [const _Answer('disk_2.json')],
  'GET /api/v1/recording-disks/volumes': [const _Answer('disk_volumes.json')],
  'POST /api/v1/recording-disks': [
    const _Answer('disk_add_bad_path.json', status: 400),
    const _Answer('disk_add_system.json', status: 400),
    const _Answer('disk_add_not_connected.json', status: 422),
    const _Answer('disk_add_same_disk.json', status: 409),
    const _Answer('disk_add_nested.json', status: 409),
    const _Answer('disk_add.json', status: 201),
    const _Answer('disk_add_already.json', status: 409),
    const _Answer('disk_add_again.json', status: 201),
  ],
  'PATCH /api/v1/recording-disks/1': [const _Answer('disk_reserve.json')],
  'PATCH /api/v1/recording-disks/2': [
    const _Answer('disk_drain.json'),
    const _Answer('disk_resume.json'),
  ],
  'DELETE /api/v1/recording-disks/2': [
    const _Answer('disk_remove_password.json', status: 403),
    const _Answer('disk_remove.json'),
  ],
  'GET /api/v1/system': [const _Answer('disks_system.json')],
  'GET /api/v1/media': [const _Answer('disks_media.json')],
  'GET /api/v1/health/overview': [const _Answer('disks_health.json')],
  'GET /list': [
    const _Answer('disks_list_recordings.json'),
    const _Answer('disks_list_unavailable.json'),
    const _Answer('disks_list_unavailable_span.json', status: 404),
  ],
  'GET /api/v1/cameras/1/export': [
    const _Answer('disks_export_refused.json', status: 409),
    const _Answer('disks_export_refused_span.json', status: 409),
  ],
};

/// A server that answers an export with the trailers recorded in
/// `<name>.h`, as Dart's HttpServer can't send trailers. The body is a
/// stand-in for the recorded MP4, so `Amax-Sha256` and `Amax-Bytes` are
/// worked out for it; the other trailers are as recorded.
Future<SecureServerSocket> _trailerServer(
  String name,
  List<String> seen,
) async {
  final ctx = SecurityContext()
    ..useCertificateChain('test/fixtures/test.crt')
    ..usePrivateKey('test/fixtures/test.key');
  final server = await SecureServerSocket.bind(
    InternetAddress.loopbackIPv4,
    0,
    ctx,
  );
  const body = 'a stand-in for the recorded clip';
  final trailers = {
    ..._recordedHeaders(name, trailers: true),
    'amax-sha256': sha256.convert(utf8.encode(body)).toString(),
    'amax-bytes': '${body.length}',
  };
  server.listen((s) {
    final head = <int>[];
    var answered = false;
    s.listen((d) async {
      if (answered) return;
      head.addAll(d);
      final text = latin1.decode(head);
      if (!text.contains('\r\n\r\n')) return;
      answered = true;
      seen.add(text.split('\r\n').first);
      final b = StringBuffer(
        'HTTP/1.1 200 OK\r\nContent-Type: video/mp4\r\n'
        'Transfer-Encoding: chunked\r\n'
        'Trailer: ${trailers.keys.join(', ')}\r\n\r\n'
        '${body.length.toRadixString(16)}\r\n$body\r\n0\r\n',
      );
      trailers.forEach((k, v) => b.write('$k: $v\r\n'));
      b.write('\r\n');
      s.add(latin1.encode(b.toString()));
      await s.flush();
      await s.close();
    }, onError: (_) {});
  });
  return server;
}

/// Keeps what an export writes.
class _Collect implements IOSink {
  final bytes = <int>[];
  @override
  void add(List<int> data) => bytes.addAll(data);
  @override
  Future<void> flush() async {}
  @override
  dynamic noSuchMethod(Invocation i) => super.noSuchMethod(i);
}

/// A server that sends the recorded answers back, noting each request as
/// "METHOD /path?query body".
Future<(HttpServer, List<String>)> _replay(
  Map<String, List<_Answer>> answers,
) async {
  final ctx = SecurityContext()
    ..useCertificateChain('test/fixtures/test.crt')
    ..usePrivateKey('test/fixtures/test.key');
  final server = await HttpServer.bindSecure(
    InternetAddress.loopbackIPv4,
    0,
    ctx,
  );
  final left = {
    for (final e in answers.entries) e.key: [...e.value],
  };
  final seen = <String>[];
  server.listen((req) async {
    final body = await utf8.decodeStream(req);
    final path = '${req.method} ${req.uri.path}';
    final full = req.uri.hasQuery ? '$path?${req.uri.query}' : path;
    seen.add(body.isEmpty ? full : '$full $body');
    final res = req.response;
    final queue = left[full] ?? left[path];
    if (queue == null || queue.isEmpty) {
      res.statusCode = 404;
      res.headers.contentType = ContentType.json;
      res.write(jsonEncode({'error': 'no recording for $full'}));
    } else {
      final a = queue.length > 1 ? queue.removeAt(0) : queue.first;
      res.statusCode = a.status;
      res.headers.set(HttpHeaders.contentTypeHeader, a.contentType);
      if (a.disposition case final d?) {
        res.headers.set('content-disposition', d);
      }
      a.headers.forEach(res.headers.set);
      res.add(File('$_dir/${a.file}').readAsBytesSync());
    }
    await res.close();
  });
  return (server, seen);
}

DateTime _utc(String s) => DateTime.parse(s);

/// Matches a time at the same moment as [s], whatever its time zone.
Matcher _at(String s) => predicate<DateTime?>(
  (t) => t != null && t.isAtSameMomentAs(_utc(s)),
  'the moment $s',
);

/// What [f] failed with.
Future<ApiException> _failure(Future<Object?> f) async {
  try {
    await f;
  } on ApiException catch (e) {
    return e;
  }
  fail('expected the server to refuse');
}

void main() {
  late HttpServer server;
  late List<String> seen;
  late ApiClient c;

  setUp(() async {
    (server, seen) = await _replay(_answers);
    c = ApiClient(
      Uri.parse('https://127.0.0.1:${server.port}'),
      pinnedFingerprint: testFingerprint,
    )..token = 't0k';
  });
  tearDown(() async {
    c.close();
    await server.close(force: true);
  });

  group('F1 alarm handling', () {
    test('an alarm raised by hand, taken, noted and snoozed', () async {
      final a = await c.raiseAlarm(1, note: 'Man climbing the gate');
      expect(seen.last, contains('{"note":"Man climbing the gate"}'));
      expect(a.id, 1);
      expect(a.cameraId, 1);
      expect(a.kind, 'manual');
      expect(a.priority, 4);
      expect(a.lifecycle, isTrue);
      expect(a.state, AlarmState.waiting);
      expect(a.started, _at('2026-12-14T00:19:57.183Z'));

      final taken = await c.claimAlarm(1);
      expect(taken.claimedBy, 'sam');
      expect(taken.claimed, _at('2026-12-14T00:19:57.378Z'));
      expect(taken.state, AlarmState.inHand);

      final note = await c.addAlarmNote(1, 'Police called, ref 4471');
      expect(seen.last, endsWith('{"text":"Police called, ref 4471"}'));
      expect(note.id, 2);
      expect(note.by, 'sam');
      expect(note.action, 'note');
      expect(note.text, 'Police called, ref 4471');

      final snoozed = await c.snoozeAlarm(
        2,
        15,
        note: 'Driver known, back in 15',
      );
      expect(
        seen.last,
        endsWith('{"minutes":15,"note":"Driver known, back in 15"}'),
      );
      expect(snoozed.snoozedUntil, _at('2026-12-14T00:34:57.491Z'));
      expect(snoozed.snoozedBy, 'sam');

      final list = await c.alarms(state: 'snoozed');
      expect(list.single.id, 2);
      expect(list.single.snoozedBy, 'sam');
    });

    test('forwarding an alarm to another operator', () async {
      final targets = await c.forwardTargets(3);
      expect(
        [for (final t in targets) '${t.username} ${t.role}'],
        ['admin admin', 'jo operator'],
      );
      final a = await c.forwardAlarm(
        3,
        'jo',
        note: 'Jo has the gate camera on the wall',
      );
      expect(
        seen.last,
        endsWith('{"to":"jo","note":"Jo has the gate camera on the wall"}'),
      );
      expect(a.forwardedTo, 'jo');
      expect(a.claimedBy, 'jo');
      expect(a.state, AlarmState.inHand);

      final detail = await c.alarm(3);
      expect(detail.state, AlarmState.acknowledged);
      expect(detail.ackedBy, 'jo');
      expect(
        [for (final h in detail.history) h.action],
        ['forwarded', 'acknowledged'],
      );
      expect(detail.history.first.detail, 'jo');
      expect(detail.history.first.by, 'sam');
    });

    test('the waiting queue, most urgent first', () async {
      final queue = await c.alarms(
        state: 'waiting',
        byPriority: true,
        minPriority: 3,
        limit: 500,
      );
      expect([for (final a in queue) a.id], [4, 3, 1]);
      expect(queue.every((a) => a.priority == 4), isTrue);
      expect(queue[1].forwardedTo, 'jo');
    });

    test('acknowledging many at once', () async {
      final r = await c.acknowledgeAlarms([3, 4, 999999]);
      expect(seen.last, endsWith('{"ids":[3,4,999999]}'));
      expect(r.acknowledged, [3, 4]);
      expect(r.skipped, [999999]);
    });

    test('resolving needs an outcome, and only once', () async {
      final none = await _failure(c.resolveAlarm(1));
      expect(none.statusCode, 400);
      expect(none.message, contains('choose an outcome'));

      final a = await c.resolveAlarm(
        1,
        disposition: 'genuine',
        note: 'Police attended, man arrested',
      );
      expect(
        seen.last,
        endsWith(
          '{"disposition":"genuine","note":"Police attended, man arrested"}',
        ),
      );
      expect(a.state, AlarmState.resolved);
      expect(a.disposition, 'genuine');
      expect(a.resolvedBy, 'sam');
      expect(a.ackedBy, 'sam', reason: 'resolving acknowledges it too');

      final again = await _failure(c.resolveAlarm(1, disposition: 'genuine'));
      expect(again.statusCode, 409);
      expect(again.message, contains('already resolved'));
    });

    test('an alarm\'s history', () async {
      final a = await c.alarm(1);
      expect(
        [for (final h in a.history) h.action],
        ['claimed', 'note', 'acknowledged', 'resolved'],
      );
      expect(a.history.last.detail, 'genuine');
      expect(a.history.last.text, 'Police attended, man arrested');
      // The notes are those with something written.
      expect([for (final n in a.notes) n.action], ['note', 'resolved']);
    });

    test('acknowledging with a note ends a snooze', () async {
      final a = await c.acknowledgeWithNote(2, 'Shutter checked, no damage');
      expect(seen.last, endsWith('{"note":"Shutter checked, no damage"}'));
      expect(a.ackedBy, 'sam');
      expect(a.state, AlarmState.acknowledged);
      expect(a.snoozedUntil, isNull);
    });

    test('waking a snoozed alarm', () async {
      final a = await c.snoozeAlarm(5, 0, note: 'Back on the list');
      expect(seen.last, endsWith('{"minutes":0,"note":"Back on the list"}'));
      expect(a.snoozedUntil, isNull);
      expect(a.state, AlarmState.waiting);
    });

    test('an alarm that waited too long escalates', () async {
      final a = await c.alarm(6);
      expect(a.escalations, 1);
      expect(a.escalated, _at('2026-12-14T00:21:19.211Z'));
      expect(a.state, AlarmState.waiting);
    });

    test('detections need no acknowledgement and never escalate', () async {
      final all = await c.alarms(limit: 1000);
      expect(all, hasLength(8));
      final people = all.where((a) => a.kind == 'person').toList();
      expect(people, hasLength(2));
      for (final a in people) {
        // The server calls them waiting; the app knows they need nothing.
        expect(a.needsAck, isFalse);
        expect(a.waiting, isFalse);
        expect(a.escalations, 0);
        expect(a.priority, 2);
      }
      expect(
        [
          for (final a in all)
            if (a.waiting) a.id,
        ],
        [6],
      );
    });

    test('alarm settings, read and saved', () async {
      final s = await c.alarmSettings();
      expect(s.requireDisposition, isFalse);
      expect(s.dispositions.map((d) => d.code), [
        'genuine',
        'false_environment',
        'false_equipment',
        'test',
        'duplicate',
        'other',
      ]);
      expect(s.priorities, isEmpty);
      expect(s.escalation, {1: 0, 2: 15, 3: 5, 4: 2});
      expect(s.defaultPriorities['fire'], 4);
      expect(s.defaultPriorities['motion'], 1);
      expect(s.fallbackPriority, 2);

      final saved = await c.saveAlarmSettings(
        AlarmSettings(
          priorities: const {'intrusion': 3, 'motion': 1},
          dispositions: [
            ...s.dispositions.take(4),
            const Disposition('wildlife', 'Fox or deer on the fence'),
          ],
          requireDisposition: true,
          escalation: const {1: 0, 2: 1, 3: 5, 4: 1},
        ),
      );
      final sent = jsonDecode(seen.last.split(' ').skip(2).join(' ')) as Map;
      expect(sent['priorities'], {'intrusion': 3, 'motion': 1});
      expect(sent['escalation'], {'1': 0, '2': 1, '3': 5, '4': 1});
      expect(sent['require_disposition'], isTrue);
      expect(sent.containsKey('default_priorities'), isFalse);
      expect(saved.priorities, {'intrusion': 3, 'motion': 1});
      expect(saved.dispositions.last.code, 'wildlife');
      expect(saved.requireDisposition, isTrue);
      expect(saved.escalation, {1: 0, 2: 1, 3: 5, 4: 1});
    });
  });

  group('F2 incidents', () {
    test('opened from alarms, added to, reported on and closed', () async {
      final i = await c.createIncident(
        title: 'Break-in at the front gate',
        summary: 'Man climbed the gate at midnight.\nPolice attended.',
        alarmIds: [1, 3],
      );
      final sent = jsonDecode(seen.last.split(' ').skip(2).join(' ')) as Map;
      expect(sent['alarm_ids'], [1, 3]);
      expect(i.id, 1);
      expect(i.isOpen, isTrue);
      expect(i.priority, 4, reason: 'the highest of its alarms');
      expect(i.owner, 'sam');
      expect(i.itemCount, 2);
      expect(
        [for (final x in i.items) x.type],
        [IncidentItemType.alarm, IncidentItemType.alarm],
      );
      expect(i.items.first.alarm?.disposition, 'genuine');
      expect(i.items.first.cameraName, 'Front gate');
      expect(i.items.first.bookmarkId, 1);

      final note = await c.addIncidentItem(
        1,
        const NewIncidentItem.note('Spoke to PC Patel, crime ref 4471.'),
      );
      expect(note.type, IncidentItemType.note);
      expect(note.text, 'Spoke to PC Patel, crime ref 4471.');
      expect(note.addedBy, 'sam');

      final start = _utc('2026-12-14T00:09:58Z');
      final clip = await c.addIncidentItem(
        1,
        NewIncidentItem.clip(
          2,
          start,
          start.add(const Duration(minutes: 5)),
          comment: 'Van leaving the loading bay',
        ),
      );
      final clipSent =
          jsonDecode(seen.last.split(' ').skip(2).join(' ')) as Map;
      expect(clipSent['type'], 'clip');
      expect(clipSent['camera_id'], 2);
      expect(clip.type, IncidentItemType.clip);
      expect(clip.cameraName, 'Loading bay');
      expect(clip.at, _at('2026-12-14T00:09:58Z'));
      expect(clip.end, _at('2026-12-14T00:14:58.5Z'));
      expect(clip.bookmarkId, 3);
      expect(clip.video, isNotNull);

      final mark = await c.addIncidentItem(
        1,
        const NewIncidentItem.bookmark(4),
      );
      expect(mark.type, IncidentItemType.bookmark);
      expect(mark.bookmark?.note, 'Man at the gate');

      final full = await c.incident(1);
      expect(full.itemCount, 5);
      expect(
        [for (final x in full.items) x.type.wire],
        ['clip', 'bookmark', 'alarm', 'alarm', 'note'],
      );

      final report = await c.incidentReport(1);
      expect(report.fileName, 'incident-1.html');
      final html = utf8.decode(report.html);
      expect(html, contains('Incident #1: Break-in at the front gate'));
      expect(html, isNot(contains('<script')));

      final closed = await c.updateIncident(
        1,
        status: 'closed',
        outcome: 'Man arrested and charged. Gate lock replaced.',
      );
      expect(closed.isOpen, isFalse);
      expect(closed.closedBy, 'sam');
      expect(closed.closed, _at('2026-12-14T00:19:58.537Z'));
      expect(closed.outcome, 'Man arrested and charged. Gate lock replaced.');

      final list = await c.incidents(status: 'closed');
      expect(list.single.status, 'closed');

      final reopened = await c.updateIncident(1, status: 'open', owner: 'jo');
      expect(reopened.isOpen, isTrue);
      expect(reopened.owner, 'jo');
      expect(reopened.closed, isNull);
      expect(reopened.outcome, isNotEmpty, reason: 'kept from before');

      final found = await c.incidents(query: '#1');
      expect(found.single.id, 1);
      expect(found.single.itemCount, 4);
      expect(found.single.items, isEmpty, reason: 'lists leave items out');
    });
  });

  group('F3 alarm report', () {
    test('the week\'s report', () async {
      final r = await c.alarmReport(const ReportQuery());
      expect(seen.last, 'GET /api/v1/reports/alarms');
      expect(r.totals.alarms, 8);
      expect(r.totals.acknowledged, 6);
      expect(r.totals.resolved, 2);
      expect(r.totals.escalated, 1);
      expect(r.totals.waiting, 0, reason: 'detections never wait');
      expect(r.totals.falseAlarms, 1);
      expect(r.falseAlarmRate, 0.5);
      expect(r.byPriority, {1: 0, 2: 2, 3: 0, 4: 6});
      expect(
        {for (final k in r.byKind) k.kind: k.count},
        {'manual': 6, 'person': 2},
      );
      expect(
        [for (final d in r.byDisposition) d.code],
        ['genuine', 'false_environment'],
      );
      expect(r.byDay, hasLength(8));
      expect(r.byHour, hasLength(24));
      expect(r.topCameras.first.name, 'Loading bay');
      expect(r.timeToAck.all.count, 6);
      expect(r.timeToAck.all.median, 0.5);
      expect(r.timeToAck.byPriority[4]?.count, 6);
      expect(r.operators.map((o) => o.username), ['sam', 'jo']);
      expect(r.alarmRate.peak, 8);
      expect(r.timeZone, 'UTC');
      expect(r.truncated, isFalse);
      expect(r.cameraId, isNull);
    });

    test('for one camera in a group', () async {
      final r = await c.alarmReport(
        const ReportQuery(cameraId: 1, group: 'Head office'),
      );
      expect(r.cameraId, 1);
      expect(r.group, 'Head office');
      expect(r.totals.alarms, 3);
    });

    test('a refused time', () async {
      final e = await _failure(
        c.alarmReport(ReportQuery(after: _utc('2026-12-14T00:00:00Z'))),
      );
      expect(e.statusCode, 400);
      expect(e.message, contains('RFC 3339'));
    });

    test('the CSV download', () async {
      final f = await c.alarmReportCsv(const ReportQuery());
      expect(f.fileName, 'alarms-2026-12-07-to-2026-12-14.csv');
      expect(f.truncated, isFalse);
      final lines = const LineSplitter().convert(utf8.decode(f.bytes));
      expect(
        lines.first,
        'id,started,ended,camera_id,camera,kind,priority,acked_at,acked_by,'
        'resolved_at,resolved_by,disposition,escalations,seconds_to_ack,'
        'seconds_to_resolve',
      );
      expect(lines, hasLength(9));
    });
  });

  group('F4 system health', () {
    test('the overview', () async {
      final h = await c.healthOverview();
      expect(h.serverStatus.name, 'critical');
      expect(h.checkedAt, isNotNull);
      expect(
        [for (final p in h.problems) p.key],
        [
          'media.missing',
          'integration.silent:1',
          'integration.disconnected:2',
          'time.server',
          'backup.none',
        ],
      );
      expect(h.criticalCount, 1);
      expect(h.warningCount, 4);
      expect(h.problems[1].integrationId, 1);
      expect(h.problems[1].area, 'integrations');
      expect(h.cameras?.total, 2);
      expect(h.cameras?.offline, 2);
      expect(h.storage, isNotNull);
      expect(
        [for (final i in h.integrations) i.state],
        ['silent', 'disconnected'],
      );
      expect(h.integrations.first.pointKind, 'smoke');
      expect(
        h.integrations.first.lastMessageAt,
        _at('2026-12-14T00:19:58.973Z'),
      );
      expect(h.accessSystems.single.kind, 'push');
      expect(h.accessSystems.single.state, 'connected');
      expect(h.mediaServer?.installed, isFalse);
      expect(h.certificateExpiresAt, _at('2036-12-14T00:19:49Z'));
      expect(h.lastBackupAt, isNull);
      expect(h.version, 'dev');
    });

    test('integrations, access systems and stream status', () async {
      final list = await c.integrations();
      expect(list.first.name, 'Fire panel gateway');
      expect(list.first.silentMinutes, 1);
      expect(list.first.lastMessageAt, _at('2026-12-14T00:19:58.973Z'));
      expect(list.last.type, 'mqtt');
      expect(list.last.connected, isFalse);
      expect(list.last.error, contains('connection refused'));

      final systems = await c.accessSystems();
      expect(systems.single.name, 'Reception doors');

      final st = await c.status();
      expect(st.available, isFalse);
      expect(st.streams, isEmpty);
      // No media server at all: none has stopped.
      expect(st.stopped, isEmpty);
      expect(st.checkedAt, isNull);

      // One that stopped answering, and one an older server describes.
      final down = ServerStatus.fromJson({
        'available': true,
        'running': false,
        'checked_at': '2026-12-14T00:19:58.973Z',
        'streams': [],
      });
      expect(down.running, isFalse);
      expect(down.stopped, {0});
      expect(down.checkedAt, _at('2026-12-14T00:19:58.973Z'));
      final old = ServerStatus.fromJson({'available': true, 'streams': []});
      expect(old.running, isTrue);

      final cams = await c.cameras();
      expect(cams.map((x) => x.name), ['Front gate', 'Loading bay']);
      expect(cams.first.group, 'Head office/Car park');
    });
  });

  group('F6 audit log', () {
    test('paging back through it', () async {
      final first = await c.auditPage(const AuditQuery(), limit: 5);
      expect(first.entries.map((e) => e.id), [49, 48, 47, 46, 45]);
      expect(first.nextBeforeId, 45);
      expect(first.entries.first.action, 'report.alarms.export');
      expect(first.entries.first.ip, '127.0.0.1');

      final next = await c.auditPage(
        const AuditQuery(),
        beforeId: first.nextBeforeId,
        limit: 5,
      );
      expect(next.entries.map((e) => e.id), [44, 43, 42, 41, 40]);
    });

    test('filtered by who, what and words', () async {
      final page = await c.auditPage(
        const AuditQuery(actor: 'SAM', action: 'alarm.', text: 'gate'),
        limit: 1000,
      );
      expect(page.entries, hasLength(2));
      expect(page.entries.every((e) => e.actor == 'sam'), isTrue);
      expect(page.entries.every((e) => e.action == 'alarm.raise'), isTrue);
      expect(page.nextBeforeId, isNull, reason: 'that was all of them');

      final bad = await _failure(
        c.auditPage(const AuditQuery(action: 'Bad Action!')),
      );
      expect(bad.statusCode, 400);
    });

    test('the CSV download', () async {
      final f = await c.auditCsv(const AuditQuery(action: 'alarm.'));
      expect(f.fileName, 'audit-2026-12-14.csv');
      final lines = const LineSplitter().convert(utf8.decode(f.bytes));
      expect(lines.first, 'id,at,actor,action,target,ip');
      expect(lines.skip(1).every((l) => l.contains(',alarm.')), isTrue);
    });

    test('how long it is kept', () async {
      final s = await c.auditSettings();
      expect(s.retentionDays, 365);
      expect(s.defaultRetentionDays, 365);
      expect(s.minRetentionDays, 30);
      expect(s.maxRetentionDays, 3660);
      final shorter = await c.setAuditSettings(90);
      expect(seen.last, endsWith('{"retention_days":90}'));
      expect(shorter.retentionDays, 90);
      final forever = await c.setAuditSettings(0);
      expect(forever.retentionDays, 0);
    });
  });

  group('live events', () {
    test('every new event arrives and reads as the app expects', () async {
      final events = await c.events().toList();
      expect(events, hasLength(58));
      final types = events.map((e) => e.type).toSet();
      expect(
        types,
        containsAll([
          'alarm.started',
          'alarm.ended',
          'alarm.claimed',
          'alarm.note',
          'alarm.snoozed',
          'alarm.forwarded',
          'alarm.acknowledged',
          'alarm.resolved',
          'alarm.escalated',
          'alarm_settings.changed',
          'incident.created',
          'incident.changed',
          'incident.closed',
          'health.problem',
          'audit_settings.changed',
        ]),
      );
      // Alarm 6 escalated each minute it waited; no detection did.
      final escalated = events.where((e) => e.type == 'alarm.escalated');
      expect(escalated.map((e) => e.data['alarm_id']), [6, 6]);
      expect(escalated.map((e) => e.data['kind']), ['manual', 'manual']);
      expect(escalated.map((e) => e.data['escalations']), [1, 2]);
      expect(escalated.first.cameraId, 1);

      final notices = [for (final e in events) ?IncidentNotice.fromEvent(e)];
      expect(notices.first.type, 'incident.created');
      expect(notices.first.title, 'Break-in at the front gate');
      final reopened = notices.firstWhere((n) => n.change == 'reopened');
      expect(reopened.owner, 'jo');
      expect(reopened.previousOwner, 'sam');
      expect(reopened.madeOwner('jo'), isTrue);
      expect(notices.last.deleted, isTrue);
      expect(notices.last.incidentId, 2);

      final problems = events.where((e) => e.type == 'health.problem');
      expect(
        problems.map((e) => e.data['key']),
        containsAll([
          'media.missing',
          'integration.silent:1',
          'integration.disconnected:2',
          'backup.none',
        ]),
      );
    });

    test('jo hears that an alarm was forwarded to them', () async {
      await server.close(force: true);
      (server, seen) = await _replay({
        'GET /api/v1/events': [const _Answer('events-jo.sse')],
      });
      final jo = ApiClient(
        Uri.parse('https://127.0.0.1:${server.port}'),
        pinnedFingerprint: testFingerprint,
      )..token = 't0k';
      addTearDown(jo.close);
      final events = await jo.events().toList();
      final forwarded = events.where((e) => e.type == 'alarm.forwarded');
      final n = forwarded.single;
      final notice = ForwardNotice(
        alarmId: (n.data['alarm_id'] as num).toInt(),
        by: n.data['by'] as String,
        to: n.data['to'] as String,
      );
      expect(notice.alarmId, 3);
      expect(notice.by, 'sam');
      expect(notice.isFor('JO'), isTrue);
    });

    test('a board that follows them ends where the server did', () async {
      final src = _EventsOnly(c);
      final board = Board(src, retryDelay: const Duration(hours: 1));
      addTearDown(board.dispose);
      await board.start();
      await src.done.future;
      await pumpEventQueue();

      Alarm alarm(int id) => board.alarm(id)!;
      expect(alarm(1).state, AlarmState.resolved);
      expect(alarm(1).disposition, 'genuine');
      expect(alarm(1).resolvedBy, 'sam');
      expect(alarm(2).ackedBy, 'sam');
      expect(alarm(2).snoozedUntil, isNull);
      expect(alarm(3).forwardedTo, 'jo');
      expect(alarm(3).ackedBy, 'jo');
      expect(alarm(4).acked, isNotNull);
      expect(alarm(5).disposition, 'false_environment');
      expect(alarm(6).escalations, 2);
      expect(alarm(6).ackedBy, 'sam');
      final people = board.alarms.where((a) => a.kind == 'person');
      expect(people, isNotEmpty);
      expect(people.every((a) => a.priority == 2 && !a.needsAck), isTrue);
      expect(board.unacknowledged, isEmpty);

      expect(board.forwarded?.alarmId, 3);
      expect(board.forwarded?.to, 'jo');
      expect(board.incident?.incidentId, 2);
      expect(board.incident?.deleted, isTrue);
      expect(board.auditRetentionDays, 0);
      expect(board.healthVersion, greaterThan(0));
    });
  });

  group('Recording disks (0.22, two disks)', () {
    late HttpServer disks;
    late List<String> asked;
    late ApiClient d;

    setUp(() async {
      (disks, asked) = await _replay(_diskAnswers);
      d = ApiClient(
        Uri.parse('https://127.0.0.1:${disks.port}'),
        pinnedFingerprint: testFingerprint,
      )..token = 't0k';
    });
    tearDown(() async {
      d.close();
      await disks.close(force: true);
    });

    test('the disks after the cameras moved off a full disk', () async {
      final got = await d.recordingDisks();
      expect(got.disks.map((x) => x.label), ['Disk 1', 'Yard disk']);
      final (one, yard) = (got.disks[0], got.disks[1]);
      expect(one.state, DiskState.full);
      expect(one.reason, DiskReason.full);
      expect(one.first, isTrue);
      expect(one.inUse, isTrue);
      expect(one.takesRecordings, isTrue);
      expect(one.streams, 0);
      expect(one.reserveSet, isTrue);
      expect(one.reserve, 8482560409);
      expect(yard.id, 2);
      expect(yard.state, DiskState.ok);
      expect(yard.reason, DiskReason.none);
      expect(yard.fsType, 'ext4');
      expect(yard.streams, 4);
      expect(yard.cameras, 2);
      expect(yard.total, 42183639040);
      expect(yard.oldest, _at('2026-12-16T20:36:12.624Z'));
      expect(yard.addedBy, 'admin');
      expect(got.pool.taking, 2);
      expect(got.pool.full, isFalse);
      expect(got.pool.daysHeld, 8);
      expect(got.pool.retentionTargetDays, 30);
      expect(got.pool.retentionMet, isFalse);
      expect(got.pool.notRecording, 0);

      final off = await d.recordingDisks();
      final gone = off.disks[1];
      expect(gone.state, DiskState.offline);
      expect(gone.reason, DiskReason.missingFolder);
      expect(gone.total, isNull);
      expect(gone.free, isNull);
      expect(gone.offlineSince, _at('2026-12-16T20:51:32.470636739Z'));
      expect(off.pool.taking, 1);
      expect(off.pool.full, isTrue);
    });

    test('one disk with the bookmark and incident on it', () async {
      final got = await d.recordingDisk(2);
      expect(asked.last, 'GET /api/v1/recording-disks/2');
      expect(got.disk.label, 'Yard disk');
      expect(got.bookmarks.single.note, 'Van at the gate');
      expect(got.bookmarks.single.cameraId, 1);
      expect(got.incidents.single, (
        id: 1,
        title: 'Van at the gate',
        status: 'open',
      ));
    });

    test('the volumes to pick a folder on', () async {
      final got = await d.recordingDiskVolumes();
      expect(got.map((v) => v.volume.path), ['/', '/mnt/amax2']);
      expect(got[0].volume.system, isTrue);
      expect(got[1].volume.folder, '/mnt/amax2/amaxvms-recordings');
      expect(got[1].fsType, 'ext4');
      expect(got[1].network, isFalse);
      expect(got[1].diskId, 0);
    });

    test('adding a disk: each refusal, then the disk', () async {
      Future<DiskRefused> refused(String path) async {
        try {
          await d.addRecordingDisk(path, confirmPassword: 'pw');
        } on DiskRefused catch (e) {
          return e;
        }
        fail('expected a refusal for $path');
      }

      final relative = await refused('amaxvms');
      expect((relative.statusCode, relative.code), (400, 'bad_path'));
      expect(relative.why, 'relative');
      final system = await refused('/etc/amaxvms-video');
      expect((system.code, system.why), ('bad_path', 'system'));
      expect(system.message, '/etc/amaxvms-video is a system folder.');
      final gone = await refused('/mnt/gone/amaxvms');
      expect((gone.statusCode, gone.code), (422, 'not_connected'));
      final same = await refused('/mnt/amax1/other');
      expect((same.statusCode, same.code, same.diskId), (409, 'same_disk', 1));
      final nested = await refused('/mnt/amax1/rec/inner');
      expect((nested.code, nested.diskId), ('nested', 1));

      final added = await d.addRecordingDisk(
        '/mnt/amax2/rec',
        label: 'Yard disk',
        confirmPassword: 'pw',
      );
      expect(
        asked.last,
        'POST /api/v1/recording-disks '
        '{"path":"/mnt/amax2/rec","label":"Yard disk"}',
      );
      expect(added.status, 201);
      expect(added.disk.id, 2);
      expect(added.disk.state, DiskState.ok);
      expect(added.disk.addedBy, 'admin');

      final again = await refused('/mnt/amax2/rec');
      expect((again.code, again.diskId), ('already_added', 2));

      // Removed and added again later: the same folder, a new number.
      final back = await d.addRecordingDisk(
        '/mnt/amax2/rec',
        label: 'Yard disk',
        confirmPassword: 'pw',
      );
      expect((back.status, back.disk.id), (201, 3));
    });

    test('free space to keep, stop and resume new recordings', () async {
      final kept = await d.updateRecordingDisk(
        1,
        setReserve: true,
        reserveGb: 8.53,
        confirmPassword: 'pw',
      );
      expect(asked.last, 'PATCH /api/v1/recording-disks/1 {"reserve_gb":8.53}');
      expect(kept.reserveSet, isTrue);
      expect(kept.reserve, 9159017758);

      final drained = await d.updateRecordingDisk(2, mode: 'drain');
      expect(asked.last, 'PATCH /api/v1/recording-disks/2 {"mode":"drain"}');
      expect(drained.mode, 'drain');
      expect(drained.state, DiskState.draining);
      expect(drained.takesRecordings, isFalse);
      final resumed = await d.updateRecordingDisk(2, mode: 'record');
      expect(resumed.mode, 'record');
      expect(resumed.state, DiskState.ok);
      expect(resumed.takesRecordings, isTrue);
    });

    test(
      'removing a disk asks for the password, then says what is on it',
      () async {
        final e = await _failure(d.removeRecordingDisk(2));
        expect(e, isA<PasswordRequired>());
        final gone = await d.removeRecordingDisk(2, confirmPassword: 'pw');
        expect(gone.id, 2);
        expect(gone.label, 'Yard disk');
        expect(gone.recordingsBytes, 107920105);
        expect(gone.oldest, _at('2026-12-16T20:36:12.624035Z'));
        expect(gone.newest, _at('2026-12-16T20:50:01.250660581Z'));
      },
    );

    test('System lists the disks and where each stream records', () async {
      final got = await d.systemInfo();
      expect(got.disks?.map((x) => x.label), ['Disk 1', 'Yard disk']);
      expect(got.diskTotal, 50773573632);
      expect(got.minFree, 10591742361);
      expect(got.cameras.map((c) => c.recordsOn), [
        {'hi': 2, 'lo': 2},
        {'hi': 2, 'lo': 2},
      ]);
      final media = await d.mediaInfo();
      expect(media.recordingsAvailable, isTrue);
      expect(media.liveAvailable, isTrue);
      expect(media.playbackPort, 9996);
    });

    test('System health with a disk not connected', () async {
      final got = await d.healthOverview();
      final offline = got.problems.singleWhere(
        (p) => p.key == 'storage.offline:2',
      );
      expect(offline.severity, 'warning');
      expect(offline.area, 'storage');
      expect(offline.title, 'Recording disk “Yard disk” is not connected');
      final disks = got.storage!.disks!;
      expect(disks.map((x) => (x.id, x.state, x.reason)), [
        (1, 'full', 'full'),
        (2, 'offline', 'missing_folder'),
      ]);
      expect(disks[1].free, isNull);
      expect(disks[1].recordingsBytes, 93513785);
    });

    test('recordings across a move, then with a disk not connected', () async {
      final from = _utc('2026-12-16T20:45:00Z');
      final to = _utc('2026-12-16T20:52:00Z');
      final both = await d.recordingList(disks.port, 'cam1_hi', from, to);
      expect(asked.last, startsWith('GET /list?path=cam1_hi&start=2026-12-16'));
      expect(both.unavailable, isEmpty);
      expect(both.spans.map((s) => s.start), [
        _at('2026-12-16T20:46:14.651377Z'),
        _at('2026-12-16T20:49:12.651326Z'),
      ]);
      // The main stream moved at 20:49:12: 0.2 seconds were not recorded.
      expect(
        both.spans[1].start.difference(both.spans[0].end),
        const Duration(milliseconds: 200),
      );

      final part = await d.recordingList(disks.port, 'cam1_hi', from, to);
      expect(part.unavailable, [const UnavailableDisk(2)]);
      expect(part.spans, hasLength(2));
      // Its last count was before the move, so when it holds video is
      // not known: the timeline shades nothing for it.
      expect(unavailableSpans(part.unavailable, from, to, now: to), isEmpty);

      // Later, counted after the move and unplugged again, with the
      // recordings on Disk 1 deleted meanwhile: nothing can be read, and
      // the timeline shades what the disk holds.
      final none = await d.recordingList(disks.port, 'cam1_hi', from, to);
      expect(none.spans, isEmpty);
      final held = (
        _utc('2026-12-16T20:49:12.651Z'),
        _utc('2026-12-16T20:50:01.25Z'),
      );
      expect(none.unavailable, [
        UnavailableDisk(3, from: held.$1, to: held.$2),
      ]);
      expect(unavailableSpans(none.unavailable, from, to, now: to), [held]);
    });

    test('an export refused for a disk not connected, then the rest', () async {
      final start = _utc('2026-12-16T20:49:10Z');
      final end = _utc('2026-12-16T20:49:14Z');
      final e = await _failure(d.exportClip(1, start, end, _Collect()));
      expect(e, isA<DiskUnavailable>());
      final refused = e as DiskUnavailable;
      expect(refused.statusCode, 409);
      expect(
        refused.message,
        'Part of this time is on “Yard disk”, which is not connected.',
      );
      expect(refused.disks.single.id, 2);
      expect(refused.disks.single.label, 'Yard disk');
      expect(refused.disks.single.from, isNull);
      final later = await _failure(d.exportClip(1, start, end, _Collect()));
      final span = (later as DiskUnavailable).disks.single;
      expect((span.id, span.label), (3, 'Yard disk'));
      expect(span.from, _at('2026-12-16T20:49:12.651Z'));
      expect(span.to, _at('2026-12-16T20:49:14Z'));

      final seen = <String>[];
      final raw = await _trailerServer('disks_export_partial', seen);
      addTearDown(raw.close);
      final r = ApiClient(
        Uri.parse('https://127.0.0.1:${raw.port}'),
        pinnedFingerprint: testFingerprint,
      )..token = 't0k';
      addTearDown(r.close);
      ClipCoverage? got;
      final out = _Collect();
      await r.exportClip(
        1,
        start,
        end,
        out,
        partial: true,
        onCoverage: (c) => got = c,
      );
      expect(seen.single, contains('partial=1'));
      expect(utf8.decode(out.bytes), 'a stand-in for the recorded clip');
      expect(got!.start, _at('2026-12-16T20:49:10.051333Z'));
      expect(got!.end, _at('2026-12-16T20:49:12.451333Z'));
      expect(got!.gaps, [
        (_utc('2026-12-16T20:49:12.451333Z'), _utc('2026-12-16T20:49:14Z')),
      ]);
      expect(got!.moreGaps, 0);
    });
  });

  test('every recorded answer is used', () {
    final used = {
      for (final a in [..._answers.values, ..._diskAnswers.values])
        for (final x in a) x.file,
      // Read by the export with trailers.
      'disks_export_partial.h',
      // The headers sent with an answer (the first list has none).
      for (final a in _diskAnswers.values)
        for (final x in a)
          if (File('$_dir/${x.file.split('.').first}.h').existsSync())
            '${x.file.split('.').first}.h',
    };
    final files = Directory(_dir)
        .listSync()
        .map((f) => f.uri.pathSegments.last)
        .where((n) => !n.endsWith('.disposition'))
        .toSet();
    expect(files.difference({...used, 'events-jo.sse'}), isEmpty);
  });

  test('downloads are named as the server says', () {
    for (final (file, name) in [
      ('incident_report', 'incident-1.html'),
      ('report_csv', 'alarms-2026-12-07-to-2026-12-14.csv'),
      ('audit_csv', 'audit-2026-12-14.csv'),
    ]) {
      final header = _fixture('$file.disposition').split(': ').last.trim();
      expect(attachmentName(header, 'fallback'), name);
    }
  });
}

/// A board's source with no cameras or alarms of its own: everything it
/// knows comes from the recorded live events.
class _EventsOnly implements VmsSource {
  _EventsOnly(this.client);

  final ApiClient client;
  final done = Completer<void>();

  @override
  Future<List<Camera>> cameras() => client.cameras();

  @override
  Future<ServerStatus> status() => client.status();

  @override
  Future<MediaInfo> mediaInfo() async =>
      const MediaInfo(available: false, streams: []);

  @override
  Stream<VmsEvent> events({void Function()? onOpen}) async* {
    try {
      yield* client.events(onOpen: onOpen);
    } finally {
      if (!done.isCompleted) done.complete();
    }
  }

  @override
  Future<List<Alarm>> alarms({
    int? cameraId,
    DateTime? after,
    DateTime? before,
    AlarmCursor? olderThan,
    bool unacked = false,
    int limit = 200,
    bool byPriority = false,
    int minPriority = 0,
    String state = '',
    String claimed = '',
  }) async => const [];

  @override
  Future<Alarm> acknowledge(int alarmId) => throw UnimplementedError();
}
