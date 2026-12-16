import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/event_prefs.dart';
import 'package:amax_vms/api/fleet.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/state/board.dart';
import 'package:flutter_test/flutter_test.dart';

import 'board_test.dart' show FakeSource, alarmEv;
import 'client_test.dart' show testFingerprint;

/// The server's standard outcomes.
const standardOutcomes = [
  Disposition('genuine', 'Genuine: police or keyholder called'),
  Disposition('false_environment', 'False alarm: weather, animals or light'),
  Disposition('false_equipment', 'False alarm: equipment fault'),
  Disposition('test', 'Test or maintenance'),
  Disposition('duplicate', 'Duplicate of another alarm'),
  Disposition('other', 'Other, see note'),
];

/// A 0.19 server: alarms are resolved, snoozed, forwarded and
/// acknowledged in bulk, by its alarm settings. It notes every call.
class LifecycleSource extends FakeSource
    implements AlarmResponseSource, AlarmLifecycleSource {
  AlarmSettings settings = const AlarmSettings(
    dispositions: standardOutcomes,
    defaultPriorities: {'motion': 1, 'tamper': 3, 'fire': 4, 'rule': 3},
  );
  final calls = <String>[];
  List<ForwardTarget> targets = const [
    ForwardTarget(username: 'alex', role: 'operator'),
    ForwardTarget(username: 'sam', role: 'admin'),
  ];

  /// Thrown when asked who an alarm can go to, then cleared.
  Object? targetsError;

  /// Thrown when asked for the alarm settings, then cleared.
  Object? settingsError;

  /// Holds back the alarm settings until completed.
  Completer<void>? settingsGate;

  Alarm _find(int id) => alarmList.firstWhere((a) => a.id == id);

  Alarm _put(Alarm a) {
    alarmList[alarmList.indexWhere((x) => x.id == a.id)] = a;
    return a;
  }

  @override
  Future<Alarm> acknowledge(int alarmId) async {
    acked.add(alarmId);
    return _put(_find(alarmId).copyWith(acked: DateTime.now(), ackedBy: 'op'));
  }

  @override
  Future<Alarm> alarm(int id) async => _find(id);

  @override
  Future<Alarm> claimAlarm(int id, {bool release = false}) async => _put(
    _find(id).copyWith(
      claimed: () => release ? null : DateTime.now(),
      claimedBy: release ? '' : 'op',
      forwardedTo: '',
    ),
  );

  @override
  Future<AlarmNote> addAlarmNote(int id, String text) async =>
      AlarmNote(id: 1, at: DateTime.now(), by: 'op', text: text);

  @override
  Future<Alarm> acknowledgeWithNote(int id, String note) async {
    calls.add('ack $id: $note');
    return acknowledge(id);
  }

  @override
  Future<Alarm> resolveAlarm(
    int id, {
    String disposition = '',
    String note = '',
  }) async {
    calls.add('resolve $id: $disposition: $note');
    final a = _find(id);
    return _put(
      a.copyWith(
        acked: a.acked ?? DateTime.now(),
        ackedBy: a.acked == null ? 'op' : null,
        resolved: DateTime.now(),
        resolvedBy: 'op',
        disposition: disposition,
      ),
    );
  }

  @override
  Future<Alarm> snoozeAlarm(int id, int minutes, {String note = ''}) async {
    calls.add('snooze $id: $minutes: $note');
    return _put(
      _find(id).copyWith(
        snoozedUntil: () => minutes == 0
            ? null
            : DateTime.now().add(Duration(minutes: minutes)),
        snoozedBy: minutes == 0 ? '' : 'op',
      ),
    );
  }

  @override
  Future<Alarm> forwardAlarm(int id, String to, {String note = ''}) async {
    calls.add('forward $id: $to: $note');
    return _put(
      _find(id).copyWith(
        claimedBy: to,
        forwardedTo: to,
        claimed: () => DateTime.now(),
        snoozedUntil: () => null,
      ),
    );
  }

  @override
  Future<List<ForwardTarget>> forwardTargets(int id) async {
    calls.add('targets $id');
    final e = targetsError;
    targetsError = null;
    if (e != null) throw e;
    return targets;
  }

  @override
  Future<AckResult> acknowledgeAlarms(List<int> ids, {String note = ''}) async {
    calls.add('ack ${ids.join(',')}: $note');
    final done = <int>[], skipped = <int>[];
    for (final id in ids) {
      final i = alarmList.indexWhere((a) => a.id == id);
      if (i < 0 || alarmList[i].acked != null) {
        skipped.add(id);
        continue;
      }
      await acknowledge(id);
      done.add(id);
    }
    return AckResult(acknowledged: done, skipped: skipped);
  }

  @override
  Future<AlarmSettings> alarmSettings({int alarmId = 0}) async {
    calls.add('settings $alarmId');
    await settingsGate?.future;
    final e = settingsError;
    settingsError = null;
    if (e != null) throw e;
    return settings;
  }

  @override
  Future<AlarmSettings> saveAlarmSettings(AlarmSettings s) async {
    calls.add('save settings');
    // As the server: the read-only defaults come back with what was saved.
    return settings = AlarmSettings(
      priorities: s.priorities,
      dispositions: s.dispositions,
      requireDisposition: s.requireDisposition,
      escalation: s.escalation,
      defaultPriorities: settings.defaultPriorities,
      fallbackPriority: settings.fallbackPriority,
    );
  }
}

/// A server that answers the alarm calls as 0.19 does, noting each
/// request's method, path, query and body.
Future<(HttpServer, List<String>)> lifecycleServer() async {
  final ctx = SecurityContext()
    ..useCertificateChain('test/fixtures/test.crt')
    ..usePrivateKey('test/fixtures/test.key');
  final server = await HttpServer.bindSecure(
    InternetAddress.loopbackIPv4,
    0,
    ctx,
  );
  final seen = <String>[];
  final alarm = {
    'id': 12,
    'camera_id': 1,
    'kind': 'tamper',
    'started_at': '2026-12-13T10:00:00Z',
    'priority': 3,
    'state': 'snoozed',
    'snoozed_until': '2026-12-13T10:20:00Z',
    'snoozed_by': 'op',
    'escalations': 0,
  };
  server.listen((req) async {
    final body = await utf8.decodeStream(req);
    seen.add(
      '${req.method} ${req.uri.path}'
      '${req.uri.hasQuery ? '?${req.uri.query}' : ''}'
      '${body.isEmpty ? '' : ' $body'}',
    );
    final res = req.response..headers.contentType = ContentType.json;
    switch ('${req.method} ${req.uri.path}') {
      case 'GET /api/v1/alarms':
        res.write(
          jsonEncode({
            'alarms': [alarm],
          }),
        );
      case 'POST /api/v1/alarms/ack':
        final ids = (jsonDecode(body) as Map)['ids'] as List;
        res.write(jsonEncode({'acknowledged': ids, 'skipped': <int>[]}));
      case 'GET /api/v1/alarms/12/forward':
        res.write(
          jsonEncode({
            'users': [
              {'username': 'alex', 'role': 'operator'},
              {'role': 'admin'},
            ],
          }),
        );
      case 'POST /api/v1/alarms/12/resolve':
        res.statusCode = 400;
        res.write(jsonEncode({'error': 'choose an outcome'}));
      case 'GET /api/v1/alarm-settings':
      case 'PUT /api/v1/alarm-settings':
        res.write(
          jsonEncode({
            'priorities': {'person': 3},
            'dispositions': [
              {'code': 'genuine', 'label': 'Genuine'},
            ],
            'require_disposition': true,
            'escalation': {'1': 0, '2': 15, '3': 5, '4': 2},
            'default_priorities': {'motion': 1, 'fire': 4},
            'fallback_priority': 2,
          }),
        );
      default:
        res.write(jsonEncode(alarm));
    }
    await res.close();
  });
  return (server, seen);
}

/// A 0.19 server whose single-alarm reads wait for [gate], noting each.
class _GatedReads extends LifecycleSource {
  _GatedReads(this.gate, this.reads);
  final Completer<void> gate;
  final List<int> reads;

  @override
  Future<Alarm> alarm(int id) async {
    reads.add(id);
    await gate.future;
    return super.alarm(id);
  }
}

/// A 0.18 server: no bulk acknowledgement (Go's router answers 405 in
/// plain text, as the path matches GET /api/v1/alarms/{id}), but each
/// alarm acknowledges on its own. Alarm 3 is already acknowledged.
Future<(HttpServer, List<String>)> olderAckServer() async {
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
    seen.add('${req.method} ${req.uri.path}${body.isEmpty ? '' : ' $body'}');
    final res = req.response;
    final ack = RegExp(r'^/api/v1/alarms/(\d+)/ack$').firstMatch(req.uri.path);
    if (req.uri.path == '/api/v1/alarms/ack') {
      res.statusCode = 405;
      res.write('Method Not Allowed\n');
    } else if (req.method == 'POST' && ack != null) {
      final id = int.parse(ack[1]!);
      res.headers.contentType = ContentType.json;
      if (id == 3) {
        res.statusCode = 409;
        res.write(
          jsonEncode({'error': 'no such alarm, or it is already acknowledged'}),
        );
      } else {
        res.write(
          jsonEncode({
            'id': id,
            'camera_id': 1,
            'kind': 'tamper',
            'started_at': '2026-12-13T10:00:00Z',
            'acked_at': '2026-12-13T10:05:00Z',
            'acked_by': 'op',
          }),
        );
      }
    } else {
      res.statusCode = 404;
      res.write('404 page not found\n');
    }
    await res.close();
  });
  return (server, seen);
}

Alarm waitingAlarm(
  int id, {
  String kind = 'tamper',
  int priority = 3,
  int minutesAgo = 1,
  int camera = 1,
}) => Alarm(
  id: id,
  cameraId: camera,
  kind: kind,
  started: DateTime.now().subtract(Duration(minutes: minutesAgo)),
  priority: priority,
  lifecycle: true,
);

void main() {
  group('reading alarms', () {
    test('a 0.19 alarm keeps its priority, handling and history', () {
      final a = Alarm.fromJson({
        'id': 4,
        'camera_id': 2,
        'kind': 'motion',
        'started_at': '2026-12-13T10:00:00Z',
        'priority': 4,
        'state': 'resolved',
        'acked_at': '2026-12-13T10:01:00Z',
        'acked_by': 'sam',
        'resolved_at': '2026-12-13T10:02:00Z',
        'resolved_by': 'sam',
        'disposition': 'false_environment',
        'escalated_at': '2026-12-13T10:00:30Z',
        'escalations': 2,
        'forwarded_to': 'alex',
        'history': [
          {
            'id': 1,
            'at': '2026-12-13T10:01:00Z',
            'by': 'sam',
            'action': 'acknowledged',
            'text': '',
          },
          {
            'id': 2,
            'at': '2026-12-13T10:02:00Z',
            'by': 'sam',
            'action': 'resolved',
            'text': 'Fox',
            'detail': 'false_environment',
          },
        ],
        'notes': [],
      });
      expect(a.priority, 4, reason: 'the server says, not the kind');
      expect(a.lifecycle, isTrue);
      expect(a.state, AlarmState.resolved);
      expect(a.resolvedBy, 'sam');
      expect(a.disposition, 'false_environment');
      expect(a.escalations, 2);
      expect(a.forwardedTo, 'alex');
      expect(
        [for (final e in a.history) e.action],
        ['acknowledged', 'resolved'],
      );
      expect(a.history.last.detail, 'false_environment');
      expect(a.history.last.text, 'Fox');
    });

    test('an older server\'s alarm takes its kind\'s priority', () {
      final a = Alarm.fromJson({
        'id': 4,
        'camera_id': 2,
        'kind': 'fire',
        'started_at': '2026-12-13T10:00:00Z',
        'notes': [
          {'id': 1, 'at': '2026-12-13T10:01:00Z', 'by': 'op', 'text': 'Hi'},
        ],
      });
      expect(a.priority, 4);
      expect(a.lifecycle, isFalse);
      expect(a.history, isEmpty);
      expect(a.notes.single.action, 'note');
      expect(a.state, AlarmState.waiting);
      expect(
        Alarm.fromJson({'id': 1, 'kind': 'motion', 'priority': 0}).priority,
        1,
        reason: '0 is unknown',
      );
    });

    test('odd values in the JSON do not break reading', () {
      final a = Alarm.fromJson({
        'id': 4,
        'kind': 'tamper',
        'priority': 'high',
        'escalations': '3',
        'resolved_by': 7,
        'history': 'none',
        'plan': ['Look', 3],
      });
      expect(a.priority, 3);
      expect(a.escalations, 0);
      expect(a.resolvedBy, '');
      expect(a.history, isEmpty);
      expect(a.plan, ['Look']);
      expect(Alarm.fromJson({'id': 1, 'kind': 'x', 'priority': 9}).priority, 4);
    });

    test('a snoozed alarm waits apart until its time is up', () {
      final a = waitingAlarm(1);
      final later = a.copyWith(
        snoozedUntil: () => DateTime.now().add(const Duration(minutes: 5)),
      );
      expect(later.snoozed, isTrue);
      expect(later.waiting, isFalse);
      expect(later.state, AlarmState.snoozed);
      final over = a.copyWith(
        snoozedUntil: () => DateTime.now().subtract(const Duration(seconds: 1)),
      );
      expect(over.snoozed, isFalse);
      expect(over.waiting, isTrue);
      expect(
        later.copyWith(acked: DateTime.now()).snoozed,
        isFalse,
        reason: 'acknowledging ends it',
      );
      expect(a.copyWith(claimedBy: 'op').state, AlarmState.inHand);
    });

    test('alarm settings read safely and go back as the server takes them', () {
      final s = AlarmSettings.fromJson({
        'priorities': {'person': 3, 'bad': 'x', 'zero': 0, 'big': 7},
        'dispositions': [
          {'code': 'genuine', 'label': 'Genuine'},
          {'code': 'nolabel'},
          {'label': 'no code'},
          'junk',
        ],
        'require_disposition': true,
        'escalation': {'4': 1, '9': 5, 'x': 2},
        'default_priorities': {'motion': 1, 'fire': 4},
        'fallback_priority': 2,
      });
      expect(s.priorities, {'person': 3, 'big': 4});
      expect(s.dispositions, const [
        Disposition('genuine', 'Genuine'),
        Disposition('nolabel', 'nolabel'),
      ]);
      expect(s.escalation, {1: 0, 2: 15, 3: 5, 4: 1});
      expect(s.priorityOf('person'), 3);
      expect(s.priorityOf('fire'), 4);
      expect(s.priorityOf('door_held'), 2, reason: 'every other kind');
      expect(s.labelOf('genuine'), 'Genuine');
      expect(s.labelOf('gone'), 'gone');
      expect(s.toJson(), {
        'priorities': {'person': 3, 'big': 4},
        'dispositions': [
          {'code': 'genuine', 'label': 'Genuine'},
          {'code': 'nolabel', 'label': 'nolabel'},
        ],
        'require_disposition': true,
        'escalation': {'1': 0, '2': 15, '3': 5, '4': 1},
      });
      // Without defaults from the server, the app's own stand in.
      expect(const AlarmSettings().priorityOf('fire'), 4);
      expect(AlarmSettings.fromJson(const {}).escalation, {
        1: 0,
        2: 15,
        3: 5,
        4: 2,
      });
    });

    test('settings the server would refuse say why', () {
      const ok = AlarmSettings(dispositions: standardOutcomes);
      expect(ok.problem, isNull);
      expect(
        ok.copyWith(dispositions: [const Disposition('Bad Code', 'x')]).problem,
        contains('lower-case'),
      );
      expect(
        ok
            .copyWith(
              dispositions: [
                const Disposition('a', 'One'),
                const Disposition('a', 'Two'),
              ],
            )
            .problem,
        'Two outcomes have the code "a".',
      );
      expect(
        ok.copyWith(dispositions: [const Disposition('a', ' ')]).problem,
        'Every outcome needs a name.',
      );
      expect(
        ok.copyWith(dispositions: [], requireDisposition: true).problem,
        'Add an outcome, or stop asking for one when resolving.',
      );
      expect(
        ok.copyWith(escalation: {4: 1441}).problem,
        'Escalate after 0 to 1440 minutes.',
      );
      expect(
        ok
            .copyWith(
              dispositions: [
                for (var i = 0; i < 31; i++) Disposition('c$i', 'Outcome $i'),
              ],
            )
            .problem,
        'Keep to 30 outcomes or fewer.',
      );
    });
  });

  group('over HTTPS', () {
    late HttpServer server;
    late List<String> seen;
    late ApiClient c;
    setUp(() async {
      (server, seen) = await lifecycleServer();
      c = ApiClient(
        Uri.parse('https://127.0.0.1:${server.port}'),
        pinnedFingerprint: testFingerprint,
      )..token = 't0k';
    });
    tearDown(() async {
      c.close();
      await server.close(force: true);
    });

    test('filters and sorts the alarm list on the server', () async {
      final list = await c.alarms(
        unacked: true,
        limit: 500,
        byPriority: true,
        minPriority: 3,
        state: 'waiting',
      );
      expect(list.single.priority, 3);
      expect(list.single.snoozed, isFalse, reason: 'that time has passed');
      expect(
        seen.single,
        'GET /api/v1/alarms?unacked=true&sort=priority&priority_min=3'
        '&state=waiting&limit=500',
      );
      seen.clear();
      await c.alarms(limit: 10);
      expect(seen.single, 'GET /api/v1/alarms?limit=10');
      // Who has them: the History's Mine asks the server for the user's.
      seen.clear();
      await c.alarms(claimed: AlarmClaim.mine.wire, limit: 100);
      expect(seen.single, 'GET /api/v1/alarms?claimed=me&limit=100');
    });

    test('lifecycle calls send what the server expects', () async {
      await c.snoozeAlarm(12, 15, note: ' Engineer on site ');
      await c.snoozeAlarm(12, 0);
      await c.forwardAlarm(12, 'alex');
      final people = await c.forwardTargets(12);
      expect([for (final p in people) p.username], ['alex']);
      await expectLater(
        c.resolveAlarm(12, disposition: '', note: 'Fox'),
        throwsA(
          isA<ApiException>().having(
            (e) => e.message,
            'message',
            'choose an outcome',
          ),
        ),
      );
      final s = await c.alarmSettings();
      expect(s.requireDisposition, isTrue);
      await c.saveAlarmSettings(s);
      expect(seen, [
        'POST /api/v1/alarms/12/snooze {"minutes":15,"note":"Engineer on site"}',
        'POST /api/v1/alarms/12/snooze {"minutes":0}',
        'POST /api/v1/alarms/12/forward {"to":"alex"}',
        'GET /api/v1/alarms/12/forward',
        'POST /api/v1/alarms/12/resolve {"note":"Fox"}',
        'GET /api/v1/alarm-settings',
        'PUT /api/v1/alarm-settings ${jsonEncode(s.toJson())}',
      ]);
    });

    test('acknowledges many alarms 200 at a time, each once', () async {
      final ids = [for (var i = 1; i <= 450; i++) i, 1, 2];
      final r = await c.acknowledgeAlarms(ids, note: 'Storm');
      expect(r.acknowledged, hasLength(450));
      expect(r.skipped, isEmpty);
      expect(seen, hasLength(3));
      expect(
        [
          for (final s in seen)
            (jsonDecode(s.split(' ').skip(2).join(' ')) as Map)['ids'].length,
        ],
        [200, 200, 50],
      );
      expect(seen.first, contains('"note":"Storm"'));
    });
  });

  group('a server before 0.19', () {
    late HttpServer server;
    late List<String> seen;
    late ApiClient c;
    setUp(() async {
      (server, seen) = await olderAckServer();
      c = ApiClient(
        Uri.parse('https://127.0.0.1:${server.port}'),
        pinnedFingerprint: testFingerprint,
      )..token = 't0k';
    });
    tearDown(() async {
      c.close();
      await server.close(force: true);
    });

    test('acknowledges ticked alarms one at a time', () async {
      final r = await c.acknowledgeAlarms([1, 3, 2, 1], note: ' Storm ');
      expect(r.acknowledged, [1, 2]);
      expect(r.skipped, [3], reason: 'already acknowledged');
      expect(seen, [
        'POST /api/v1/alarms/ack {"ids":[1,3,2],"note":"Storm"}',
        'POST /api/v1/alarms/1/ack {"note":"Storm"}',
        'POST /api/v1/alarms/3/ack {"note":"Storm"}',
        'POST /api/v1/alarms/2/ack {"note":"Storm"}',
      ]);

      // Once it knows, it doesn't ask for the bulk call again.
      seen.clear();
      final again = await c.acknowledgeAlarms([4]);
      expect(again.acknowledged, [4]);
      expect(seen, ['POST /api/v1/alarms/4/ack']);
    });

    test('on the board, ticked alarms leave the queue', () async {
      final board = Board(c);
      addTearDown(board.dispose);
      final r = await board.acknowledgeAll([1, 2]);
      expect(r.acknowledged, [1, 2]);
    });
  });

  group('on the board', () {
    late LifecycleSource src;
    late Board board;
    setUp(() async {
      src = LifecycleSource();
      board = Board(src);
      await board.refresh();
    });
    tearDown(() => board.dispose());

    test('an alarm ending that the board doesn\'t hold is read, not '
        'queued again', () async {
      final long = DateTime.now().subtract(const Duration(days: 3));
      src.alarmList = [
        Alarm(
          id: 50,
          cameraId: 1,
          kind: 'tamper',
          started: long,
          ended: DateTime.now(),
          acked: long.add(const Duration(minutes: 1)),
          ackedBy: 'sam',
          priority: 3,
        ),
      ];
      board.apply(
        alarmEv(
          'alarm.ended',
          1,
          50,
          'tamper',
          extra: {'priority': 3, 'started_at': long.toUtc().toIso8601String()},
        ),
      );
      expect(board.unacknowledged, isEmpty, reason: 'not guessed as waiting');
      await Future<void>.delayed(Duration.zero);
      final a = board.alarm(50)!;
      expect(a.ackedBy, 'sam');
      expect(a.ended, isNotNull);
      expect(board.unacknowledged, isEmpty);
      expect(board.tile(1)!.alarms, 0);

      // One the server no longer has leaves nothing behind.
      board.apply(alarmEv('alarm.ended', 1, 51, 'input'));
      await Future<void>.delayed(Duration.zero);
      expect(board.alarm(51), isNull);
      expect(board.unacknowledged, isEmpty);

      // A burst is read a few at a time, not all at once.
      final gate = Completer<void>();
      final reads = <int>[];
      final held = _GatedReads(gate, reads)..alarmList = src.alarmList;
      final busy = Board(held);
      addTearDown(busy.dispose);
      for (var id = 100; id < 130; id++) {
        busy.apply(alarmEv('alarm.ended', 1, id, 'input'));
      }
      expect(reads, hasLength(Board.maxAlarmReads));
      gate.complete();
      await Future<void>.delayed(Duration.zero);

      // Motion needs no acknowledging, so it is kept as it ended.
      board.apply(alarmEv('alarm.ended', 1, 52, 'motion'));
      expect(board.alarm(52)?.ended, isNotNull);
      expect(board.unacknowledged, isEmpty);
    });

    test('loads the alarm settings and the queue most urgent first', () {
      expect(board.alarmSettings, isNotNull);
      expect(board.priorityOf('tamper'), 3);
      expect(board.priorityOf('fire'), 4);
    });

    test('events carry the server\'s priority and handling', () {
      board.apply(
        alarmEv('alarm.started', 1, 5, 'motion', extra: {'priority': 4}),
      );
      final a = board.alarm(5)!;
      expect(a.priority, 4);
      expect(a.lifecycle, isTrue);

      board.apply(
        alarmEv('alarm.started', 1, 6, 'tamper', extra: {'priority': 3}),
      );
      board.apply(
        alarmEv(
          'alarm.snoozed',
          1,
          6,
          'tamper',
          extra: {
            'by': 'op',
            'minutes': 15,
            'until': DateTime.now()
                .add(const Duration(minutes: 15))
                .toUtc()
                .toIso8601String(),
          },
        ),
      );
      expect(board.unacknowledged.map((a) => a.id), isNot(contains(6)));
      expect(board.snoozed.map((a) => a.id), [6]);
      expect(board.tile(1)!.alarms, 0, reason: 'snoozed alarms are set aside');
      board.apply(
        alarmEv('alarm.snoozed', 1, 6, 'tamper', extra: {'minutes': 0}),
      );
      expect(board.unacknowledged.map((a) => a.id), contains(6));
      expect(board.snoozed, isEmpty);

      board.apply(
        alarmEv('alarm.claimed', 1, 6, 'tamper', extra: {'by': 'alex'}),
      );
      board.apply(
        alarmEv(
          'alarm.forwarded',
          1,
          6,
          'tamper',
          extra: {'by': 'sam', 'to': 'alex', 'note': ''},
        ),
      );
      expect(board.alarm(6)!.forwardedTo, 'alex');
      expect(board.alarm(6)!.claimedBy, 'alex');
      expect(board.forwarded!.isFor('ALEX'), isTrue);
      expect(board.forwarded!.isFor('sam'), isFalse);
      expect(board.forwardedVersion, 1);
      board.apply(
        alarmEv('alarm.claimed', 1, 6, 'tamper', extra: {'by': 'op'}),
      );
      expect(board.alarm(6)!.forwardedTo, '', reason: 'taking it ends that');

      board.apply(
        alarmEv('alarm.escalated', 1, 6, 'tamper', extra: {'escalations': 3}),
      );
      expect(board.alarm(6)!.escalations, 3);

      final before = board.historyVersion(6);
      board.apply(
        alarmEv(
          'alarm.resolved',
          1,
          6,
          'tamper',
          extra: {'by': 'op', 'disposition': 'genuine', 'note': ''},
        ),
      );
      final r = board.alarm(6)!;
      expect(r.state, AlarmState.resolved);
      expect(r.disposition, 'genuine');
      expect(r.acked, isNotNull, reason: 'resolving acknowledges too');
      expect(board.historyVersion(6), greaterThan(before));
      expect(board.unacknowledged.map((a) => a.id), isNot(contains(6)));
    });

    test('a snoozed alarm comes back by itself when its time is up', () async {
      src.alarmList = [waitingAlarm(8)];
      await board.refresh();
      var heard = 0;
      board.addListener(() => heard++);
      board.apply(
        alarmEv(
          'alarm.snoozed',
          1,
          8,
          'tamper',
          extra: {
            'minutes': 1,
            'until': DateTime.now()
                .add(const Duration(milliseconds: 80))
                .toUtc()
                .toIso8601String(),
          },
        ),
      );
      expect(board.unacknowledged, isEmpty);
      final was = heard;
      await Future<void>.delayed(const Duration(milliseconds: 200));
      expect(heard, greaterThan(was), reason: 'the board says so');
      expect(board.unacknowledged.map((a) => a.id), [8]);
      expect(board.tile(1)!.alarms, 1);
    });

    test('acknowledging or resolving a snoozed alarm ends its snooze', () {
      VmsEvent snooze(int id) => alarmEv(
        'alarm.snoozed',
        1,
        id,
        'tamper',
        extra: {
          'by': 'op',
          'minutes': 15,
          'until': DateTime.now()
              .add(const Duration(minutes: 15))
              .toUtc()
              .toIso8601String(),
        },
      );
      for (final id in [11, 12]) {
        board.apply(
          alarmEv('alarm.started', 1, id, 'tamper', extra: {'priority': 3}),
        );
        board.apply(snooze(id));
      }
      expect(board.alarm(11)!.snoozed, isTrue);

      // As the server does: its answers then carry no snooze either.
      board.apply(
        alarmEv('alarm.acknowledged', 1, 11, 'tamper', extra: {'by': 'op'}),
      );
      board.apply(
        alarmEv(
          'alarm.resolved',
          1,
          12,
          'tamper',
          extra: {'by': 'op', 'disposition': 'genuine'},
        ),
      );
      for (final id in [11, 12]) {
        final a = board.alarm(id)!;
        expect(a.snoozedUntil, isNull);
        expect(a.snoozed, isFalse);
      }
      expect(board.alarm(11)!.state, AlarmState.acknowledged);
      expect(board.alarm(12)!.state, AlarmState.resolved);
    });

    test(
      'event choices hide alarms below the minimum by their own priority',
      () async {
        board.prefs = const EventPrefs(minPriority: 3, other: EventLevel.sound);
        board.apply(
          alarmEv('alarm.started', 1, 5, 'motion', extra: {'priority': 4}),
        );
        board.apply(
          alarmEv('alarm.started', 1, 7, 'fire', extra: {'priority': 2}),
        );
        expect(board.shows(board.alarm(5)!), isTrue);
        expect(board.shows(board.alarm(7)!), isFalse);
        expect(
          board.alert!.kind,
          'motion',
          reason: 'only the shown one sounds',
        );
      },
    );

    test('settings changed on the server are read again', () async {
      src.settings = const AlarmSettings(priorities: {'tamper': 4});
      board.apply(
        VmsEvent(
          id: 's',
          type: 'alarm_settings.changed',
          at: DateTime.now(),
          cameraId: 0,
          data: const {},
        ),
      );
      await Future<void>.delayed(Duration.zero);
      expect(board.priorityOf('tamper'), 4);
    });

    test('acknowledging many takes them off the queue at once', () async {
      src.alarmList = [waitingAlarm(1), waitingAlarm(2), waitingAlarm(3)];
      await board.refresh();
      await board.acknowledge(board.alarm(3)!);
      final r = await board.acknowledgeAll([1, 2, 3], note: 'Storm');
      expect(r.acknowledged, [1, 2]);
      expect(r.skipped, [3]);
      expect(board.unacknowledged, isEmpty);
      expect(src.calls.last, 'ack 1,2,3: Storm');
    });
  });

  group('in a fleet', () {
    test('each alarm goes to its own server', () async {
      final a = LifecycleSource(), b = LifecycleSource();
      a.alarmList = [waitingAlarm(1)];
      b.alarmList = [waitingAlarm(1), waitingAlarm(2)];
      b.settings = const AlarmSettings(
        dispositions: [Disposition('fox', 'Fox')],
      );
      final fleet = FleetSource(
        fleetSites([
          (slot: 0, name: 'Head office', source: a),
          (slot: 2, name: 'Depot', source: b),
        ]),
      );
      const far = 2 * siteStride;
      final r = await fleet.acknowledgeAlarms([1, far + 1, far + 2, far + 9]);
      expect(r.acknowledged, [1, far + 1, far + 2]);
      expect(r.skipped, [far + 9]);
      expect(a.calls, ['ack 1: ']);
      expect(b.calls, ['ack 1,2,9: ']);

      final s = await fleet.alarmSettings(alarmId: far + 1);
      expect(s.dispositions.single.code, 'fox');
      expect((await fleet.alarmSettings()).dispositions, standardOutcomes);

      final done = await fleet.resolveAlarm(far + 2, disposition: 'fox');
      expect(done.id, far + 2);
      expect(b.calls.last, 'resolve 2: fox: ');

      final list = await fleet.alarms(byPriority: true);
      expect(list, hasLength(3));
    });

    test('a server that fails counts its alarms as skipped', () async {
      final a = LifecycleSource()..alarmList = [waitingAlarm(1)];
      final fleet = FleetSource(
        fleetSites([
          (slot: 0, name: 'Head office', source: a),
          (slot: 1, name: 'Old', source: FakeSource()),
        ]),
      );
      final r = await fleet.acknowledgeAlarms([1, siteStride + 4]);
      expect(r.acknowledged, [1]);
      expect(r.skipped, [siteStride + 4]);
      await expectLater(
        fleet.acknowledgeAlarms([siteStride + 4]),
        throwsA(isA<ApiException>()),
      );
    });
  });
}
